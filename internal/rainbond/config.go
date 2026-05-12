package rainbond

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
)

// ConvertClusterToInstallConfig 从集群配置转换为Rainbond安装配置
func ConvertClusterToInstallConfig(cluster *v1alpha1.Cluster) *InstallConfig {
	config := &InstallConfig{
		Version:        cluster.Rainbond.Version,
		Namespace:      "rbd-system", // Hardcoded namespace
		ChartPath:      "",           // Empty, will be resolved by GetChartPath
		ImageRegistry:  DefaultImageRegistry,
		ImageNamespace: DefaultImageNamespace,
		Values:         cluster.Rainbond.Values,
	}

	// 设置默认值
	if config.Version == "" {
		config.Version = DefaultVersion
	}
	if config.Namespace == "" {
		config.Namespace = DefaultNamespace
	}

	// 配置数据库
	config.Database = convertDatabaseConfig(cluster)

	// 配置存储
	config.Storage = convertStorageConfig(cluster)

	// 配置网关
	config.Gateway = convertGatewayConfig(cluster)

	// 高可用配置
	config.EnableHA = len(cluster.GetMasterHosts()) >= 3

	return config
}

// convertDatabaseConfig 转换数据库配置
func convertDatabaseConfig(cluster *v1alpha1.Cluster) DatabaseConfig {
	dbConfig := DatabaseConfig{
		External: cluster.Database.MySQL.Enabled,
	}

	if dbConfig.External {
		// 如果启用了外部MySQL,获取连接信息
		// 使用新的MySQL模块实现:
		// - 多节点集群: mysql-primary.rbd-system.svc.cluster.local
		// - 单节点集群: 自动使用rbd-db(内置数据库,不需要配置externalDatabase)

		// 检查是否为单节点集群
		totalNodes := len(cluster.RoleGroups.Master) + len(cluster.RoleGroups.Worker)
		if totalNodes == 1 {
			// 单节点使用rbd-db,不设置external database
			dbConfig.External = false
			return dbConfig
		}

		// 多节点集群使用外部MySQL
		dbConfig.Host = "mysql-primary.rbd-system.svc.cluster.local"
		dbConfig.Port = 3306
		dbConfig.Username = "root"
		dbConfig.Password = cluster.Database.MySQL.MasterPassword

		// console和region数据库已通过initdbScripts自动创建
		// Rainbond会根据需要连接到这两个数据库
		dbConfig.Database = "console"
	}

	return dbConfig
}

// convertStorageConfig 转换存储配置
func convertStorageConfig(cluster *v1alpha1.Cluster) StorageConfig {
	storageConfig := StorageConfig{}

	if cluster.Storage.ExistingStorageClass.Enabled {
		storageConfig.StorageClass = cluster.DefaultStorageClassName()
	} else if cluster.Storage.NFS.Enabled {
		if cluster.Storage.NFS.StorageClass.Enabled {
			storageConfig.StorageClass = cluster.DefaultStorageClassName()
		}

		storageConfig.NFS = NFSConfig{
			Enabled: true,
			Server:  cluster.GetNFSServerIP(),
			Path:    cluster.Storage.NFS.SharePath,
		}
	} else {
		// 使用本地存储
		storageConfig.StorageClass = "local-path"
		storageConfig.LocalPath = "/opt/rainbond"
	}

	return storageConfig
}

// convertGatewayConfig 转换网关配置
func convertGatewayConfig(cluster *v1alpha1.Cluster) GatewayConfig {
	gatewayConfig := GatewayConfig{
		HTTPPort:  80,
		HTTPSPort: 443,
	}

	// 获取第一个Master节点IP作为网关IP
	masters := cluster.GetMasterHosts()
	if len(masters) > 0 {
		gatewayConfig.IngressIP = masters[0].Address
	}

	return gatewayConfig
}

// GenerateHelmValuesFromChart 基于 Chart 默认值生成 Helm Values
func GenerateHelmValuesFromChart(chartObj *chart.Chart, config *InstallConfig, cluster *v1alpha1.Cluster) map[string]interface{} {
	// 1. 先复制 chart 的默认 values（自动包含 serviceAccount、operator 等所有配置）
	// 注意：必须深拷贝，避免修改原始 chart 对象
	values := copyMap(chartObj.Values)

	// 2. 如果有用户自定义 values，进行合并
	// CoalesceTables(dst, src): dst 是权威的，只有 dst 中不存在的 key 才从 src 取值
	// 所以我们要把 values (chart defaults) 作为 dst，config.Values 作为 src
	if config.Values != nil && len(config.Values) > 0 {
		values = chartutil.CoalesceTables(values, config.Values)
	}

	// 3. 只覆盖必要的自定义配置
	// 注意：不要覆盖 imageRegistry、imageNamespace、persistence、gateway 等
	// 这些应该使用 chart 的默认值

	// 高可用配置
	if config.EnableHA {
		values["replicaCount"] = 3
	}

	// Cluster 配置（Rainbond 特定 - 包含节点信息）
	// 需要合并而不是完全覆盖，保留 chart 中的其他 Cluster 配置
	clusterConfig := generateClusterConfig(cluster)

	// 获取现有的 Cluster 配置（如果有）
	if existingCluster, ok := values["Cluster"].(map[string]interface{}); ok {
		// 合并配置：用户配置覆盖默认配置
		for k, v := range clusterConfig {
			existingCluster[k] = v
		}
		values["Cluster"] = existingCluster
	} else {
		// 没有现有配置，直接设置
		values["Cluster"] = clusterConfig
	}

	// Operator 环境变量配置
	// 获取或创建 operator 配置
	operatorConfig, ok := values["operator"].(map[string]interface{})
	if !ok {
		operatorConfig = make(map[string]interface{})
		values["operator"] = operatorConfig
	}

	// 添加固定环境变量
	envVars := []map[string]interface{}{
		{
			"name":  "DEPLOY_VERSION",
			"value": "roi",
		},
	}

	if enterpriseID := strings.TrimSpace(cluster.ROI.EnterpriseID); enterpriseID != "" {
		envVars = append(envVars, map[string]interface{}{
			"name":  "ENTERPRISE_ID",
			"value": enterpriseID,
		})
	}

	// 如果启用了共享存储，添加 StorageClass 环境变量
	if cluster.HasSharedStorageClass() {
		envVars = append(envVars, map[string]interface{}{
			"name":  "STORAGE_CLASS_NAME",
			"value": cluster.DefaultStorageClassName(),
		})
	}

	// 如果已有 env 配置，合并
	if existingEnv, ok := operatorConfig["env"].([]interface{}); ok {
		// 检查已存在的环境变量
		existingVars := make(map[string]bool)
		for _, e := range existingEnv {
			if envMap, ok := e.(map[string]interface{}); ok {
				if name, ok := envMap["name"].(string); ok {
					existingVars[name] = true
				}
			}
		}
		// 只添加不存在的环境变量
		for _, env := range envVars {
			if name, ok := env["name"].(string); ok {
				if !existingVars[name] {
					existingEnv = append(existingEnv, env)
				}
			}
		}
		operatorConfig["env"] = existingEnv
	} else {
		// 没有现有 env，直接设置
		operatorConfig["env"] = envVars
	}

	return values
}

func generateHelmValuesForInstall(chartObj *chart.Chart, config *InstallConfig, cluster *v1alpha1.Cluster, packageMode string) map[string]interface{} {
	values := GenerateHelmValuesFromChart(chartObj, config, cluster)
	if strings.EqualFold(strings.TrimSpace(packageMode), "offline") {
		ensureRbdAppUIDefaultEnv(values)
	}
	return values
}

func ensureRbdAppUIDefaultEnv(values map[string]interface{}) {
	componentConfig := ensureMap(values, "Component")
	rbdAppUIConfig := ensureMap(componentConfig, "rbd_app_ui")
	if _, exists := rbdAppUIConfig["enable"]; !exists {
		rbdAppUIConfig["enable"] = true
	}

	defaultEnv := map[string]interface{}{
		"name":  "DISABLE_DEFAULT_APP_MARKET",
		"value": "true",
	}
	rbdAppUIConfig["env"] = appendMissingEnv(rbdAppUIConfig["env"], defaultEnv)
}

func ensureMap(parent map[string]interface{}, key string) map[string]interface{} {
	child, ok := parent[key].(map[string]interface{})
	if !ok {
		child = make(map[string]interface{})
		parent[key] = child
	}
	return child
}

func appendMissingEnv(existing interface{}, env map[string]interface{}) []interface{} {
	envName, _ := env["name"].(string)

	switch existingEnv := existing.(type) {
	case []interface{}:
		for _, item := range existingEnv {
			if envMap, ok := item.(map[string]interface{}); ok {
				if name, _ := envMap["name"].(string); name == envName {
					return existingEnv
				}
			}
		}
		return append(existingEnv, env)
	case []map[string]interface{}:
		envList := make([]interface{}, 0, len(existingEnv)+1)
		for _, envMap := range existingEnv {
			if name, _ := envMap["name"].(string); name == envName {
				for _, item := range existingEnv {
					envList = append(envList, item)
				}
				return envList
			}
			envList = append(envList, envMap)
		}
		return append(envList, env)
	default:
		return []interface{}{env}
	}
}

// copyMap 深拷贝 map
func copyMap(src map[string]interface{}) map[string]interface{} {
	if src == nil {
		return make(map[string]interface{})
	}

	dst := make(map[string]interface{}, len(src))
	for k, v := range src {
		// 如果值也是 map，递归拷贝
		if vm, ok := v.(map[string]interface{}); ok {
			dst[k] = copyMap(vm)
		} else {
			dst[k] = v
		}
	}
	return dst
}

// generateClusterConfig 生成Cluster配置
func generateClusterConfig(cluster *v1alpha1.Cluster) map[string]interface{} {
	config := make(map[string]interface{})

	if cluster.Registry.External.Enabled {
		config["imageHub"] = map[string]interface{}{
			"enable":    true,
			"domain":    cluster.Registry.External.Domain,
			"namespace": cluster.Registry.External.Namespace,
			"username":  cluster.Registry.External.Username,
			"password":  cluster.Registry.External.Password,
		}
	}

	// 获取网关节点（优先使用配置的Gateway节点，否则使用Master节点）
	gatewayHosts := cluster.GetGatewayHosts()
	if len(gatewayHosts) == 0 {
		// 如果没有专门的Gateway节点，使用Master节点
		gatewayHosts = cluster.GetMasterHosts()
	}

	// 获取Chaos节点（优先使用配置的Chaos节点，否则使用Master节点）
	chaosHosts := cluster.GetChaosHosts()
	if len(chaosHosts) == 0 {
		// 如果没有专门的Chaos节点，使用Master节点
		chaosHosts = cluster.GetMasterHosts()
	}

	// 集群入口IP（使用第一个Gateway节点的IP）
	if len(gatewayHosts) > 0 {
		config["gatewayIngressIPs"] = gatewayHosts[0].Address
	}

	// 网关节点配置
	nodesForGateway := make([]map[string]interface{}, 0)
	for _, host := range gatewayHosts {
		node := map[string]interface{}{
			"externalIP": host.Address,
			"internalIP": host.InternalAddress,
			"name":       host.Name,
		}
		nodesForGateway = append(nodesForGateway, node)
	}
	config["nodesForGateway"] = nodesForGateway

	// Chaos节点配置
	nodesForChaos := make([]map[string]interface{}, 0)
	for _, host := range chaosHosts {
		node := map[string]interface{}{
			"name": host.Name,
		}
		nodesForChaos = append(nodesForChaos, node)
	}
	config["nodesForChaos"] = nodesForChaos

	// Containerd运行时路径（RKE2使用不同的路径）
	// RKE2 和 K3S 使用: /run/k3s/containerd/containerd.sock
	// 标准 containerd 使用: /var/run/containerd/containerd.sock
	config["containerdRuntimePath"] = "/run/k3s/containerd"

	// 安装版本（Rainbond版本）
	config["installVersion"] = cluster.Rainbond.Version

	// 数据库配置
	// 检查是否为单节点集群
	totalNodes := len(cluster.RoleGroups.Master) + len(cluster.RoleGroups.Worker)
	isSingleNode := totalNodes == 1

	// 优先检查自定义数据库配置
	if cluster.Database.Custom.Enabled {
		// 使用用户自定义的外部数据库
		consoleDB := cluster.Database.Custom.Console
		regionDB := cluster.Database.Custom.Region

		// Region数据库配置
		config["regionDatabase"] = map[string]interface{}{
			"enable":   true,
			"host":     regionDB.Host,
			"port":     regionDB.Port,
			"username": regionDB.Username,
			"password": regionDB.Password,
			"name":     regionDB.Database,
		}

		// UI数据库配置 (console库)
		config["uiDatabase"] = map[string]interface{}{
			"enable":   true,
			"host":     consoleDB.Host,
			"port":     consoleDB.Port,
			"username": consoleDB.Username,
			"password": consoleDB.Password,
			"name":     consoleDB.Database,
		}
	} else if cluster.Database.MySQL.Enabled && !isSingleNode {
		// 多节点集群且启用MySQL时，配置自动安装的MySQL
		mysqlHost := "mysql-primary.rbd-system.svc.cluster.local"
		mysqlPort := 3306
		mysqlUser := "root"
		mysqlPassword := cluster.Database.MySQL.MasterPassword

		// Region数据库配置
		config["regionDatabase"] = map[string]interface{}{
			"enable":   true,
			"host":     mysqlHost,
			"port":     mysqlPort,
			"username": mysqlUser,
			"password": mysqlPassword,
			"name":     "region",
		}

		// UI数据库配置 (console库)
		config["uiDatabase"] = map[string]interface{}{
			"enable":   true,
			"host":     mysqlHost,
			"port":     mysqlPort,
			"username": mysqlUser,
			"password": mysqlPassword,
			"name":     "console",
		}
	} else {
		// 单节点或未启用任何外部数据库时，使用rbd-db内置数据库
		// 不设置regionDatabase和uiDatabase，使用chart默认值（enable: false）
	}

	return config
}

// ValidateConfig 验证配置
func ValidateConfig(config *InstallConfig) error {
	if config.Version == "" {
		return fmt.Errorf("version cannot be empty")
	}

	if config.Namespace == "" {
		return fmt.Errorf("namespace cannot be empty")
	}

	if config.ChartPath == "" {
		return fmt.Errorf("chart path cannot be empty")
	}

	if config.Gateway.IngressIP == "" {
		return fmt.Errorf("gateway ingress IP cannot be empty")
	}

	return nil
}

// SetDefaults 设置默认值
func SetDefaults(config *InstallConfig) {
	if config.Version == "" {
		config.Version = DefaultVersion
	}

	if config.Namespace == "" {
		config.Namespace = DefaultNamespace
	}

	if config.ChartPath == "" {
		config.ChartPath = DefaultChartPath
	}

	if config.ImageRegistry == "" {
		config.ImageRegistry = DefaultImageRegistry
	}

	if config.ImageNamespace == "" {
		config.ImageNamespace = DefaultImageNamespace
	}

	if config.Gateway.HTTPPort == 0 {
		config.Gateway.HTTPPort = 80
	}

	if config.Gateway.HTTPSPort == 0 {
		config.Gateway.HTTPSPort = 443
	}
}
