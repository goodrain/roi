package mysql

import (
	"fmt"
	"path/filepath"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

// Service MySQL服务
type Service struct {
	cluster    *v1alpha1.Cluster
	config     *MySQLConfig
	helmClient *HelmClient
	chartPath  string
	useRbdDB   bool // 是否使用Rainbond内置数据库
}

// NewService 创建MySQL服务
func NewService(cluster *v1alpha1.Cluster) (*Service, error) {
	// 转换集群配置为MySQL配置
	mysqlConfig := ConvertClusterToMySQLConfig(cluster)

	// 判断是否使用rbd-db
	// 如果MySQL未启用或者是单机安装,使用rbd-db
	useRbdDB := !mysqlConfig.Enabled || isSingleNodeCluster(cluster)

	if useRbdDB {
		logger.Log.Info("Using Rainbond built-in database (rbd-db)")
		return &Service{
			cluster:  cluster,
			config:   mysqlConfig,
			useRbdDB: true,
		}, nil
	}

	// 使用外部MySQL集群
	logger.Log.Info("Using external MySQL cluster with replication")

	// 确定Chart路径 - 直接在offline-packages目录下
	chartPath := filepath.Join("offline-packages", fmt.Sprintf("%s-%s.tgz", ChartName, DefaultChartVersion))

	// 创建Helm客户端
	helmClient, err := NewHelmClient("", DefaultNamespace)
	if err != nil {
		return nil, fmt.Errorf("failed to create helm client: %w", err)
	}

	return &Service{
		cluster:    cluster,
		config:     mysqlConfig,
		helmClient: helmClient,
		chartPath:  chartPath,
		useRbdDB:   false,
	}, nil
}

// Install 安装MySQL
func (s *Service) Install() error {
	logger.Log.Info("Installing MySQL cluster...")

	// 如果使用rbd-db,跳过安装
	if s.useRbdDB {
		logger.Log.Info("  - Using Rainbond built-in database (rbd-db)")
		logger.Log.Infof("  - Database endpoint: %s.%s.svc.cluster.local:%d", RbdDBService, DefaultNamespace, RbdDBPort)
		return nil
	}

	// 检查是否已安装
	if s.helmClient.ReleaseExists(DefaultReleaseName) {
		logger.Log.Info("  - MySQL release already exists, skipping installation")
		return s.Verify()
	}

	// 执行Helm安装
	logger.Log.Infof("  - Installing MySQL with %d secondary replica(s)...", s.config.ReplicaCount)
	_, err := s.helmClient.InstallOrUpgrade(DefaultReleaseName, s.chartPath, s.config)
	if err != nil {
		return fmt.Errorf("failed to install MySQL: %w", err)
	}

	// 验证安装
	if err := s.Verify(); err != nil {
		return fmt.Errorf("installation verification failed: %w", err)
	}

	logger.Log.Info("  - ✓ MySQL cluster installed successfully")
	return nil
}

// Upgrade 升级MySQL
func (s *Service) Upgrade() error {
	logger.Log.Info("Upgrading MySQL cluster...")

	if s.useRbdDB {
		logger.Log.Info("  - Using rbd-db, no upgrade needed")
		return nil
	}

	// 执行Helm升级
	_, err := s.helmClient.InstallOrUpgrade(DefaultReleaseName, s.chartPath, s.config)
	if err != nil {
		return fmt.Errorf("failed to upgrade MySQL: %w", err)
	}

	// 验证升级
	if err := s.Verify(); err != nil {
		return fmt.Errorf("upgrade verification failed: %w", err)
	}

	logger.Log.Info("  - ✓ MySQL cluster upgraded successfully")
	return nil
}

// Uninstall 卸载MySQL
func (s *Service) Uninstall() error {
	logger.Log.Info("Uninstalling MySQL cluster...")

	if s.useRbdDB {
		logger.Log.Info("  - Using rbd-db, no uninstall needed")
		return nil
	}

	// 执行Helm卸载
	if err := s.helmClient.Uninstall(DefaultReleaseName); err != nil {
		return fmt.Errorf("failed to uninstall MySQL: %w", err)
	}

	logger.Log.Info("  - ✓ MySQL cluster uninstalled successfully")
	return nil
}

// Verify 验证部署
func (s *Service) Verify() error {
	if s.useRbdDB {
		logger.Log.Info("  - ✓ Using rbd-db")
		return nil
	}

	status, err := s.helmClient.GetReleaseStatus(DefaultReleaseName)
	if err != nil {
		return fmt.Errorf("failed to get deployment status: %w", err)
	}

	logger.Log.Info("  - MySQL Status:")
	logger.Log.Infof("    Namespace: %s", status.Namespace)
	logger.Log.Infof("    Release: %s", status.ReleaseName)
	logger.Log.Infof("    Status: %s", status.Status)
	logger.Log.Infof("    Chart Version: %s", status.ChartVersion)

	return nil
}

// GetStatus 获取状态
func (s *Service) GetStatus() (*DeploymentStatus, error) {
	if s.useRbdDB {
		return &DeploymentStatus{
			Namespace:   DefaultNamespace,
			ReleaseName: "rbd-db",
			Status:      "using built-in database",
			Message:     fmt.Sprintf("Endpoint: %s:%d", RbdDBService, RbdDBPort),
		}, nil
	}

	return s.helmClient.GetReleaseStatus(DefaultReleaseName)
}

// GetDatabaseEndpoint 获取数据库连接端点
func (s *Service) GetDatabaseEndpoint() string {
	if s.useRbdDB {
		return fmt.Sprintf("%s:%d", RbdDBService, RbdDBPort)
	}

	// 外部MySQL集群: mysql-primary.rbd-system.svc.cluster.local:3306
	return fmt.Sprintf("%s-primary.%s.svc.cluster.local:3306", DefaultReleaseName, DefaultNamespace)
}

// GetDatabaseConnectionInfo 获取数据库连接信息(用于Rainbond配置)
func (s *Service) GetDatabaseConnectionInfo() (host string, port int, password string, useExternal bool) {
	if s.useRbdDB {
		// 使用rbd-db(Rainbond内置数据库)
		return "", 0, "", false
	}

	// 使用外部MySQL集群
	host = fmt.Sprintf("%s-primary.%s.svc.cluster.local", DefaultReleaseName, DefaultNamespace)
	port = 3306
	password = s.config.MasterPassword
	useExternal = true
	return
}

// ConvertClusterToMySQLConfig 转换集群配置为MySQL配置
func ConvertClusterToMySQLConfig(cluster *v1alpha1.Cluster) *MySQLConfig {
	config := &MySQLConfig{
		Enabled:             cluster.Database.MySQL.Enabled,
		MasterPassword:      cluster.Database.MySQL.MasterPassword,
		ReplicationPassword: cluster.Database.MySQL.ReplicationPassword,
		ReplicaCount:        DefaultReplicaCount, // 默认1个secondary节点
	}

	// 允许用户自定义replicaCount
	if cluster.Database.MySQL.ReplicaCount > 0 {
		config.ReplicaCount = cluster.Database.MySQL.ReplicaCount
	}

	// 自动配置持久化
	// 如果MySQL启用,则自动启用持久化
	if config.Enabled {
		// 默认启用持久化
		config.Persistence.Enabled = true

		// 根据NFS配置自动选择StorageClass
		if cluster.Storage.NFS.Enabled {
			config.Persistence.StorageClass = "nfs-storage"
		} else {
			config.Persistence.StorageClass = "local-path"
		}

		// 默认存储大小
		config.Persistence.Size = "5Gi"

		// 允许用户覆盖persistence配置(如果有明确设置)
		if cluster.Database.MySQL.Persistence.StorageClass != "" {
			config.Persistence.StorageClass = cluster.Database.MySQL.Persistence.StorageClass
		}
		if cluster.Database.MySQL.Persistence.Size != "" {
			config.Persistence.Size = cluster.Database.MySQL.Persistence.Size
		}
		// 只有当用户显式设置为false时才禁用persistence (使用指针类型判断)
		if cluster.Database.MySQL.Persistence.Enabled != nil && !*cluster.Database.MySQL.Persistence.Enabled {
			config.Persistence.Enabled = false
		}
	} else {
		// MySQL未启用,不配置持久化
		config.Persistence.Enabled = false
	}

	// 设置默认密码
	if config.MasterPassword == "" {
		config.MasterPassword = DefaultRootPassword
	}
	if config.ReplicationPassword == "" {
		config.ReplicationPassword = DefaultReplicationPassword
	}

	return config
}

// isSingleNodeCluster 判断是否为单节点集群
func isSingleNodeCluster(cluster *v1alpha1.Cluster) bool {
	// 统计总节点数 (master + worker)
	totalNodes := len(cluster.RoleGroups.Master) + len(cluster.RoleGroups.Worker)

	// 单节点集群使用rbd-db
	return totalNodes == 1
}
