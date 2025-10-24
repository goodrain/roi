package mysql

import (
	"fmt"
	"os"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Service MySQL服务编排
type Service struct {
	cluster       *v1alpha1.Cluster
	config        *MySQLConfig
	kubeClient    kubernetes.Interface
	deployer      *Deployer
	statusChecker *StatusChecker
	sshManager    scope.SSHManager
}

// NewService 创建MySQL服务
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) (*Service, error) {
	// 转换集群配置为MySQL配置
	mysqlConfig := convertClusterToMySQLConfig(cluster)

	// 初始化Kubernetes客户端
	kubeClient, err := initKubeClient()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize kubernetes client: %w", err)
	}

	// 创建部署器和状态检查器
	deployer := NewDeployer(kubeClient, mysqlConfig.Namespace)
	statusChecker := NewStatusChecker(kubeClient, mysqlConfig.Namespace)

	return &Service{
		cluster:       cluster,
		config:        mysqlConfig,
		kubeClient:    kubeClient,
		deployer:      deployer,
		statusChecker: statusChecker,
		sshManager:    sshManager,
	}, nil
}

// InstallCluster 安装MySQL集群
func (s *Service) InstallCluster() error {
	logger.Log.Info("=== Starting MySQL Cluster Installation ===")

	// 检查是否启用
	if !s.config.Enabled {
		logger.Log.Info("MySQL deployment is disabled, skipping")
		return nil
	}

	// 设置默认值
	s.config.SetDefaults()

	// 验证配置
	if err := s.config.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// 检查现有部署
	if exists, err := s.checkExisting(); err != nil {
		return fmt.Errorf("failed to check existing deployment: %w", err)
	} else if exists {
		logger.Log.Info("MySQL cluster already exists, skipping deployment")
		return s.VerifyDeployment()
	}

	// 1. 创建数据目录
	if err := s.prepareDataDirectories(); err != nil {
		return fmt.Errorf("failed to prepare data directories: %w", err)
	}

	// 2. 确保命名空间存在
	if err := s.deployer.EnsureNamespace(); err != nil {
		return fmt.Errorf("failed to ensure namespace: %w", err)
	}

	// 3. 部署Master
	logger.Log.Info("=== Deploying MySQL Master ===")
	if err := s.deployMaster(); err != nil {
		return fmt.Errorf("failed to deploy master: %w", err)
	}

	// 4. 等待Master就绪
	if err := s.deployer.WaitForStatefulSetReady(
		MasterStatefulSet, time.Duration(DeploymentTimeout)*time.Second); err != nil {
		return fmt.Errorf("master not ready: %w", err)
	}
	logger.Log.Info("✓ MySQL Master is ready")

	// 5. 部署Slave(如果配置了)
	if s.config.SlaveNode != "" {
		logger.Log.Info("=== Deploying MySQL Slave ===")
		if err := s.deploySlave(); err != nil {
			return fmt.Errorf("failed to deploy slave: %w", err)
		}

		// 等待Slave就绪
		if err := s.deployer.WaitForStatefulSetReady(
			SlaveStatefulSet, time.Duration(DeploymentTimeout)*time.Second); err != nil {
			return fmt.Errorf("slave not ready: %w", err)
		}
		logger.Log.Info("✓ MySQL Slave is ready")
	}

	// 6. 初始化数据库
	logger.Log.Info("=== Initializing Databases ===")
	if err := s.initializeDatabases(); err != nil {
		return fmt.Errorf("failed to initialize databases: %w", err)
	}

	// 7. 验证部署
	if err := s.VerifyDeployment(); err != nil {
		return fmt.Errorf("deployment verification failed: %w", err)
	}

	logger.Log.Info("=== MySQL Cluster Installation Completed ===")
	return nil
}

// deployMaster 部署Master节点
func (s *Service) deployMaster() error {
	// 准备部署参数
	params := MasterDeploymentParams{
		Namespace:       s.config.Namespace,
		ServiceName:     MasterServiceName,
		StatefulSetName: MasterStatefulSet,
		NodeName:        s.config.MasterNode,
		Image:           MySQLImage,
		Port:            MySQLPort,
		RootPassword:    s.config.RootPassword,
		ReplUser:        s.config.ReplUser,
		ReplPassword:    s.config.ReplPassword,
		DataPath:        s.config.DataPath,
		Resources:       s.config.Resources,
	}

	// 生成清单
	manifest, err := GenerateMasterManifest(params)
	if err != nil {
		return fmt.Errorf("failed to generate master manifest: %w", err)
	}

	// 部署
	return s.deployer.DeployManifest(manifest, "MySQL Master")
}

// deploySlave 部署Slave节点
func (s *Service) deploySlave() error {
	// 准备部署参数
	masterHost := fmt.Sprintf("%s-0.%s.%s.svc.cluster.local",
		MasterStatefulSet, MasterServiceName, s.config.Namespace)

	params := SlaveDeploymentParams{
		Namespace:       s.config.Namespace,
		ServiceName:     SlaveServiceName,
		StatefulSetName: SlaveStatefulSet,
		NodeName:        s.config.SlaveNode,
		MasterHost:      masterHost,
		Image:           MySQLImage,
		Port:            MySQLPort,
		RootPassword:    s.config.RootPassword,
		ReplUser:        s.config.ReplUser,
		ReplPassword:    s.config.ReplPassword,
		DataPath:        s.config.DataPath,
		Resources:       s.config.Resources,
	}

	// 生成清单
	manifest, err := GenerateSlaveManifest(params)
	if err != nil {
		return fmt.Errorf("failed to generate slave manifest: %w", err)
	}

	// 部署
	return s.deployer.DeployManifest(manifest, "MySQL Slave")
}

// initializeDatabases 初始化数据库
func (s *Service) initializeDatabases() error {
	masterHost := fmt.Sprintf("%s-0.%s.%s.svc.cluster.local",
		MasterStatefulSet, MasterServiceName, s.config.Namespace)
	slaveHost := fmt.Sprintf("%s-0.%s.%s.svc.cluster.local",
		SlaveStatefulSet, SlaveServiceName, s.config.Namespace)

	params := InitJobParams{
		JobName:      InitJobName,
		Namespace:    s.config.Namespace,
		Image:        MySQLImage,
		MasterHost:   masterHost,
		SlaveHost:    slaveHost,
		SlaveEnabled: s.config.SlaveNode != "",
		RootPassword: s.config.RootPassword,
	}

	// 生成清单
	manifest, err := GenerateInitJobManifest(params)
	if err != nil {
		return fmt.Errorf("failed to generate init job manifest: %w", err)
	}

	// 部署Job
	if err := s.deployer.DeployManifest(manifest, "MySQL Init Job"); err != nil {
		return fmt.Errorf("failed to deploy init job: %w", err)
	}

	// 等待Job完成
	if err := s.deployer.WaitForJobComplete(
		InitJobName, time.Duration(InitTimeout)*time.Second); err != nil {
		return fmt.Errorf("init job failed: %w", err)
	}

	logger.Log.Info("✓ Database initialization completed")
	return nil
}

// prepareDataDirectories 准备数据目录
func (s *Service) prepareDataDirectories() error {
	logger.Log.Info("Preparing MySQL data directories...")

	// 获取Master节点主机配置
	masterHost := getHostByName(s.cluster, s.config.MasterNode)
	if masterHost == nil {
		return fmt.Errorf("master node %s not found in cluster configuration", s.config.MasterNode)
	}

	// 创建Master数据目录
	masterPath := fmt.Sprintf("%s/master", s.config.DataPath)
	if err := s.createDataDirectory(masterHost, masterPath); err != nil {
		return fmt.Errorf("failed to create master data directory: %w", err)
	}

	// 如果有Slave节点,创建Slave数据目录
	if s.config.SlaveNode != "" {
		slaveHost := getHostByName(s.cluster, s.config.SlaveNode)
		if slaveHost == nil {
			return fmt.Errorf("slave node %s not found in cluster configuration", s.config.SlaveNode)
		}

		slavePath := fmt.Sprintf("%s/slave", s.config.DataPath)
		if err := s.createDataDirectory(slaveHost, slavePath); err != nil {
			return fmt.Errorf("failed to create slave data directory: %w", err)
		}
	}

	return nil
}

// createDataDirectory 创建数据目录
func (s *Service) createDataDirectory(host *v1alpha1.HostConfig, path string) error {
	conn, err := s.sshManager.Connect(host)
	if err != nil {
		return fmt.Errorf("failed to connect to host %s: %w", host.Address, err)
	}

	// 创建目录并设置权限(1001:1001是bitnami mysql用户)
	cmd := fmt.Sprintf("rm -rf %s && mkdir -p %s && chown -R 1001:1001 %s && chmod -R 755 %s",
		path, path, path, path)

	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to create directory on %s: %v (stderr: %s)",
			host.Address, err, stderr)
	}

	logger.Log.Infof("✓ Data directory created on %s: %s", host.Address, path)
	return nil
}

// checkExisting 检查是否已存在部署
func (s *Service) checkExisting() (bool, error) {
	status, err := s.statusChecker.GetDeploymentStatus()
	if err != nil {
		return false, err
	}

	return status.Master.Deployed, nil
}

// VerifyDeployment 验证部署
func (s *Service) VerifyDeployment() error {
	logger.Log.Info("Verifying MySQL deployment...")

	// 获取部署状态
	status, err := s.statusChecker.GetDeploymentStatus()
	if err != nil {
		return fmt.Errorf("failed to get deployment status: %w", err)
	}

	// 打印状态
	PrintStatus(status)

	// 执行健康检查
	if err := s.statusChecker.CheckHealth(); err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}

	logger.Log.Info("✓ MySQL deployment verified successfully")
	return nil
}

// GetStatus 获取状态
func (s *Service) GetStatus() (*DeploymentStatus, error) {
	return s.statusChecker.GetDeploymentStatus()
}

// CheckHealth 健康检查
func (s *Service) CheckHealth() error {
	return s.statusChecker.CheckHealth()
}

// Helper functions

// initKubeClient 初始化Kubernetes客户端
func initKubeClient() (kubernetes.Interface, error) {
	kubeconfigPath := "./kubeconfig"

	// 检查kubeconfig文件是否存在
	if _, err := os.Stat(kubeconfigPath); err != nil {
		return nil, fmt.Errorf("kubeconfig not found at %s: %w", kubeconfigPath, err)
	}

	// 创建配置
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	// 创建客户端
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return clientset, nil
}

// convertClusterToMySQLConfig 转换集群配置为MySQL配置
func convertClusterToMySQLConfig(cluster *v1alpha1.Cluster) *MySQLConfig {
	config := NewDefaultMySQLConfig()

	// 从集群配置中提取MySQL相关配置
	if cluster.Database.MySQL.Enabled {
		config.Enabled = true
		if cluster.Database.MySQL.MasterPassword != "" {
			config.RootPassword = cluster.Database.MySQL.MasterPassword
		}
		if cluster.Database.MySQL.ReplicationPassword != "" {
			config.ReplPassword = cluster.Database.MySQL.ReplicationPassword
		}
	}

	// 从主机配置中查找MySQL节点
	// 这里需要根据实际的集群配置结构来确定Master和Slave节点
	// 假设使用labels或roles来标识
	for _, host := range cluster.Hosts {
		// 检查主机是否被标记为MySQL Master
		if hasLabel(host.Labels, "mysql", "master") {
			config.MasterNode = host.Name
		}
		// 检查主机是否被标记为MySQL Slave
		if hasLabel(host.Labels, "mysql", "slave") {
			config.SlaveNode = host.Name
		}
	}

	return config
}

// getHostByName 根据名称查找主机
func getHostByName(cluster *v1alpha1.Cluster, name string) *v1alpha1.HostConfig {
	for i := range cluster.Hosts {
		if cluster.Hosts[i].Name == name {
			return &cluster.Hosts[i]
		}
	}
	return nil
}

// hasLabel 检查主机是否有指定标签
func hasLabel(labels map[string]string, key, value string) bool {
	if labels == nil {
		return false
	}
	v, ok := labels[key]
	return ok && v == value
}

