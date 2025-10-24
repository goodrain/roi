package rainbond

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

// ConvertClusterToInstallConfig 从集群配置转换为Rainbond安装配置
func ConvertClusterToInstallConfig(cluster *v1alpha1.Cluster) *InstallConfig {
	config := &InstallConfig{
		Version:        cluster.Rainbond.Version,
		Namespace:      cluster.Rainbond.Namespace,
		ChartPath:      DefaultChartPath,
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
		// 默认使用集群内的MySQL服务
		dbConfig.Host = "mysql-master.rbd-system.svc.cluster.local"
		dbConfig.Port = 3306
		dbConfig.Username = "root"
		dbConfig.Password = cluster.Database.MySQL.MasterPassword
		dbConfig.Database = "region"
	}

	return dbConfig
}

// convertStorageConfig 转换存储配置
func convertStorageConfig(cluster *v1alpha1.Cluster) StorageConfig {
	storageConfig := StorageConfig{}

	if cluster.Storage.NFS.Enabled {
		storageConfig.StorageClass = cluster.Storage.NFS.StorageClass.Name
		if storageConfig.StorageClass == "" {
			storageConfig.StorageClass = "nfs-storage"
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

// GenerateHelmValues 生成Helm Values
func GenerateHelmValues(config *InstallConfig, cluster *v1alpha1.Cluster) map[string]interface{} {
	values := make(map[string]interface{})

	// 如果有自定义values,先加载
	if config.Values != nil {
		values = config.Values
	}

	// 镜像配置
	values["imageRegistry"] = config.ImageRegistry
	values["imageNamespace"] = config.ImageNamespace

	// 数据库配置
	if config.Database.External {
		values["externalDatabase"] = map[string]interface{}{
			"enabled":  true,
			"host":     config.Database.Host,
			"port":     config.Database.Port,
			"username": config.Database.Username,
			"password": config.Database.Password,
			"database": config.Database.Database,
		}
	}

	// 存储配置
	values["persistence"] = map[string]interface{}{
		"enabled":      true,
		"storageClass": config.Storage.StorageClass,
	}

	// 网关配置
	values["gateway"] = map[string]interface{}{
		"ingressIP": config.Gateway.IngressIP,
		"http": map[string]interface{}{
			"port": config.Gateway.HTTPPort,
		},
		"https": map[string]interface{}{
			"port": config.Gateway.HTTPSPort,
		},
	}

	// 高可用配置
	if config.EnableHA {
		values["replicaCount"] = 3
	}

	// Cluster 配置（Rainbond特定）
	clusterConfig := generateClusterConfig(cluster)
	values["Cluster"] = clusterConfig

	return values
}

// generateClusterConfig 生成Cluster配置
func generateClusterConfig(cluster *v1alpha1.Cluster) map[string]interface{} {
	config := make(map[string]interface{})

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
