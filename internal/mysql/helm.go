package mysql

import (
	"fmt"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
)

// HelmClient Helm客户端封装
type HelmClient struct {
	actionConfig *action.Configuration
	namespace    string
	kubeconfig   string
}

// NewHelmClient 创建Helm客户端
func NewHelmClient(kubeconfig, namespace string) (*HelmClient, error) {
	if kubeconfig == "" {
		kubeconfig = "/etc/rancher/rke2/rke2.yaml"
	}

	settings := cli.New()
	settings.KubeConfig = kubeconfig

	actionConfig := new(action.Configuration)

	// 初始化action配置
	if err := actionConfig.Init(settings.RESTClientGetter(), namespace, "secret", debugLog); err != nil {
		return nil, fmt.Errorf("failed to initialize helm action config: %w", err)
	}

	return &HelmClient{
		actionConfig: actionConfig,
		namespace:    namespace,
		kubeconfig:   kubeconfig,
	}, nil
}

// InstallOrUpgrade 安装或升级MySQL
func (c *HelmClient) InstallOrUpgrade(releaseName, chartPath string, config *MySQLConfig) (*release.Release, error) {
	logger.Log.Infof("Installing/Upgrading Helm chart: %s", releaseName)
	logger.Log.Infof("  Chart path: %s", chartPath)
	logger.Log.Infof("  Namespace: %s", c.namespace)

	// 生成values
	values := generateHelmValues(config)

	// 检查Release是否已存在
	histClient := action.NewHistory(c.actionConfig)
	histClient.Max = 1
	if _, err := histClient.Run(releaseName); err != nil {
		// Release不存在，执行安装
		return c.install(releaseName, chartPath, values)
	}

	// Release已存在，执行升级
	logger.Log.Infof("Release %s already exists, upgrading...", releaseName)
	return c.upgrade(releaseName, chartPath, values)
}

// install 执行Helm安装
func (c *HelmClient) install(releaseName, chartPath string, values map[string]interface{}) (*release.Release, error) {
	logger.Log.Infof("Installing new release: %s", releaseName)

	// DEBUG: 打印MySQL Helm Values
	logger.Log.Debug("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	logger.Log.Debug("DEBUG: MySQL Helm Values (values.yaml)")
	logger.Log.Debug("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	if valuesYAML, err := yaml.Marshal(values); err == nil {
		logger.Log.Debug(string(valuesYAML))
	} else {
		logger.Log.Debugf("Failed to marshal values to YAML: %v", err)
		logger.Log.Debugf("Raw values: %+v", values)
	}
	logger.Log.Debug("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")

	client := action.NewInstall(c.actionConfig)
	client.Namespace = c.namespace
	client.ReleaseName = releaseName
	client.CreateNamespace = true
	client.Wait = false
	client.Timeout = DeploymentTimeout * time.Minute
	client.WaitForJobs = false

	// 加载Chart
	chart, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart from %s: %w", chartPath, err)
	}

	logger.Log.Infof("Loaded chart: %s-%s", chart.Metadata.Name, chart.Metadata.Version)

	// 执行安装
	logger.Log.Infof("Installing release: %s", releaseName)
	rel, err := client.Run(chart, values)
	if err != nil {
		return nil, fmt.Errorf("helm install failed: %w", err)
	}

	logger.Log.Infof("✓ Successfully installed release: %s", releaseName)
	printReleaseInfo(rel)

	return rel, nil
}

// upgrade 执行Helm升级
func (c *HelmClient) upgrade(releaseName, chartPath string, values map[string]interface{}) (*release.Release, error) {
	client := action.NewUpgrade(c.actionConfig)
	client.Namespace = c.namespace
	client.Wait = false
	client.Timeout = DeploymentTimeout * time.Minute
	client.WaitForJobs = false

	// 加载Chart
	chart, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart from %s: %w", chartPath, err)
	}

	logger.Log.Infof("Loaded chart: %s-%s", chart.Metadata.Name, chart.Metadata.Version)

	// 执行升级
	logger.Log.Infof("Upgrading release: %s", releaseName)
	rel, err := client.Run(releaseName, chart, values)
	if err != nil {
		return nil, fmt.Errorf("helm upgrade failed: %w", err)
	}

	logger.Log.Infof("✓ Successfully upgraded release: %s", releaseName)
	printReleaseInfo(rel)

	return rel, nil
}

// Uninstall 卸载Release
func (c *HelmClient) Uninstall(releaseName string) error {
	logger.Log.Infof("Uninstalling MySQL release: %s", releaseName)

	client := action.NewUninstall(c.actionConfig)
	client.Wait = true
	client.Timeout = 5 * time.Minute

	_, err := client.Run(releaseName)
	if err != nil {
		return fmt.Errorf("failed to uninstall release: %w", err)
	}

	logger.Log.Infof("✓ Successfully uninstalled MySQL release: %s", releaseName)
	return nil
}

// ReleaseExists 检查Release是否存在
func (c *HelmClient) ReleaseExists(releaseName string) bool {
	histClient := action.NewHistory(c.actionConfig)
	histClient.Max = 1
	_, err := histClient.Run(releaseName)
	return err == nil
}

// GetReleaseStatus 获取Release状态
func (c *HelmClient) GetReleaseStatus(releaseName string) (*DeploymentStatus, error) {
	client := action.NewStatus(c.actionConfig)
	rel, err := client.Run(releaseName)
	if err != nil {
		return nil, fmt.Errorf("failed to get release status: %w", err)
	}

	status := &DeploymentStatus{
		Namespace:    rel.Namespace,
		ReleaseName:  rel.Name,
		ChartVersion: rel.Chart.Metadata.Version,
		Status:       rel.Info.Status.String(),
		Message:      rel.Info.Notes,
	}

	return status, nil
}

// generateHelmValues 生成Helm values
func generateHelmValues(config *MySQLConfig) map[string]interface{} {
	values := map[string]interface{}{
		"architecture": "replication", // 固定使用主从复制模式
		"auth": map[string]interface{}{
			"rootPassword":        config.MasterPassword,
			"replicationPassword": config.ReplicationPassword,
		},
		// 允许使用自定义镜像（阿里云镜像加速）
		"global": map[string]interface{}{
			"security": map[string]interface{}{
				"allowInsecureImages": true,
			},
		},
		"primary": map[string]interface{}{
			"persistence": map[string]interface{}{
				"enabled":      config.Persistence.Enabled,
				"storageClass": config.Persistence.StorageClass,
				"size":         config.Persistence.Size,
			},
		},
		"secondary": map[string]interface{}{
			"replicaCount": config.ReplicaCount,
			"persistence": map[string]interface{}{
				"enabled":      config.Persistence.Enabled,
				"storageClass": config.Persistence.StorageClass,
				"size":         config.Persistence.Size,
			},
		},
		// 初始化脚本: 创建Rainbond所需的数据库
		"initdbScripts": map[string]interface{}{
			"init-rainbond-databases.sh": `#!/bin/bash
# 初始化Rainbond数据库
# 只在primary节点执行

if [[ $(hostname) == *primary* ]]; then
  echo "Primary node - Initializing Rainbond databases..."

  # 获取root密码
  password_aux="${MYSQL_ROOT_PASSWORD:-}"
  if [[ -f "${MYSQL_ROOT_PASSWORD_FILE:-}" ]]; then
      password_aux=$(cat "$MYSQL_ROOT_PASSWORD_FILE")
  fi

  # 创建console数据库
  echo "Creating console database..."
  mysql -P 3306 -uroot -p"$password_aux" -e "CREATE DATABASE IF NOT EXISTS console CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

  # 创建region数据库
  echo "Creating region database..."
  mysql -P 3306 -uroot -p"$password_aux" -e "CREATE DATABASE IF NOT EXISTS region CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

  echo "✓ Rainbond databases created successfully"
else
  echo "Secondary node - Skipping database initialization"
fi
`,
		},
	}

	return values
}

// printReleaseInfo 打印Release信息
func printReleaseInfo(rel *release.Release) {
	logger.Log.Info("  - Helm Release Info:")
	logger.Log.Infof("    Name: %s", rel.Name)
	logger.Log.Infof("    Namespace: %s", rel.Namespace)
	logger.Log.Infof("    Status: %s", rel.Info.Status.String())
	logger.Log.Infof("    Revision: %d", rel.Version)
	logger.Log.Infof("    Chart: %s-%s", rel.Chart.Metadata.Name, rel.Chart.Metadata.Version)
	if !rel.Info.LastDeployed.IsZero() {
		logger.Log.Infof("    Last Deployed: %s", rel.Info.LastDeployed.Format(time.RFC3339))
	}
}

// debugLog Helm调试日志函数
func debugLog(format string, v ...interface{}) {
	// 不输出 Helm SDK 的内部 debug 日志
	// logger.Log.Debugf("[Helm] "+format, v...)
}
