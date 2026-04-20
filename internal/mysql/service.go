package mysql

import (
	"context"
	"fmt"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Service MySQL服务
type Service struct {
	cluster     *v1alpha1.Cluster
	config      *MySQLConfig
	helmClient  *HelmClient
	kubeClient  kubernetes.Interface
	kubeconfig  string
	chartPath   string
	useRbdDB    bool // 是否使用Rainbond内置数据库
	packageMode string
}

// NewService 创建MySQL服务
func NewService(cluster *v1alpha1.Cluster, packageMode string) (*Service, error) {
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

	// 创建Helm客户端
	helmClient, err := NewHelmClient("", DefaultNamespace)
	if err != nil {
		return nil, fmt.Errorf("failed to create helm client: %w", err)
	}
	kubeconfig := "/etc/rancher/rke2/rke2.yaml"
	kubeClient, err := initKubeClient(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return &Service{
		cluster:     cluster,
		config:      mysqlConfig,
		helmClient:  helmClient,
		kubeClient:  kubeClient,
		kubeconfig:  kubeconfig,
		useRbdDB:    false,
		packageMode: packageMode,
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

	if s.chartPath == "" {
		chartPath, err := ResolveChartPath(s.packageMode)
		if err != nil {
			return fmt.Errorf("failed to resolve mysql chart: %w", err)
		}
		s.chartPath = chartPath
	}

	// 执行Helm安装
	logger.Log.Infof("  - Installing MySQL with %d secondary replica(s)...", s.config.ReplicaCount)
	_, err := s.helmClient.InstallOrUpgrade(DefaultReleaseName, s.chartPath, s.config)
	if err != nil {
		return fmt.Errorf("failed to install MySQL: %w", err)
	}
	if err := s.waitForReady(); err != nil {
		return fmt.Errorf("deployment not ready: %w", err)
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

	if s.chartPath == "" {
		chartPath, err := ResolveChartPath(s.packageMode)
		if err != nil {
			return fmt.Errorf("failed to resolve mysql chart: %w", err)
		}
		s.chartPath = chartPath
	}

	// 执行Helm升级
	_, err := s.helmClient.InstallOrUpgrade(DefaultReleaseName, s.chartPath, s.config)
	if err != nil {
		return fmt.Errorf("failed to upgrade MySQL: %w", err)
	}
	if err := s.waitForReady(); err != nil {
		return fmt.Errorf("deployment not ready after upgrade: %w", err)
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

	status, err := s.getDeploymentStatus()
	if err != nil {
		return fmt.Errorf("failed to get deployment status: %w", err)
	}

	logger.Log.Info("  - MySQL Status:")
	logger.Log.Infof("    Namespace: %s", status.Namespace)
	logger.Log.Infof("    Pods Ready: %d/%d", status.ReadyPods, status.ExpectedPods)
	logger.Log.Infof("    Endpoint: %s", s.GetDatabaseEndpoint())
	if len(status.Pods) > 0 {
		for _, pod := range status.Pods {
			ready := "no"
			if pod.Ready {
				ready = "yes"
			}
			logger.Log.Infof("    Pod %s: ready=%s status=%s reason=%s restarts=%d", pod.Name, ready, pod.Status, mysqlPodReasonLabel(pod), pod.Restarts)
		}
	}
	if !status.Ready {
		return fmt.Errorf("mysql is not ready: %s", status.Message)
	}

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

func (s *Service) waitForReady() error {
	reporter := logger.NewEventReporter("[InstallMySQL] Install MySQL cluster", func(msg string) {
		fmt.Println("  " + msg)
	})

	return s.waitForReadyWithReporter(DeploymentTimeout*time.Minute, 10*time.Second, reporter)
}

func (s *Service) waitForReadyWithReporter(timeout, interval time.Duration, reporter *logger.EventReporter) error {
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		status, err := s.getDeploymentStatus()
		if err != nil {
			if reporter != nil {
				reporter.Update("mysql", []string{
					fmt.Sprintf("message: [%s] waiting for MySQL resources to appear", DefaultNamespace),
				})
			}
			time.Sleep(interval)
			continue
		}
		if status.Ready {
			if reporter != nil {
				reporter.Success(fmt.Sprintf("success: [%s] MySQL cluster is ready", status.Namespace))
			}
			return nil
		}
		if reporter != nil {
			reporter.Update("mysql", renderMySQLWaitLines(status))
		}

		time.Sleep(interval)
	}

	if reporter != nil {
		reporter.Failure(fmt.Sprintf("failed: [%s] Install MySQL cluster timed out", DefaultNamespace))
	}
	return fmt.Errorf("timeout waiting for MySQL cluster to be ready")
}

func (s *Service) getDeploymentStatus() (*DeploymentStatus, error) {
	podList, err := s.kubeClient.CoreV1().Pods(DefaultNamespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/instance=mysql,app.kubernetes.io/part-of=mysql",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list mysql pods: %w", err)
	}

	status := &DeploymentStatus{
		Namespace:    DefaultNamespace,
		ReleaseName:  DefaultReleaseName,
		ChartVersion: DefaultChartVersion,
		Status:       "deploying",
		ExpectedPods: 1 + s.config.ReplicaCount,
	}

	for _, pod := range podList.Items {
		podStatus := buildMySQLPodStatus(pod)
		if podStatus.Ready {
			status.ReadyPods++
		}
		status.Pods = append(status.Pods, podStatus)
	}

	status.Ready = status.ReadyPods >= status.ExpectedPods && status.ExpectedPods > 0
	if status.Ready {
		status.Status = "deployed"
		status.Message = fmt.Sprintf("%d/%d pods are ready", status.ReadyPods, status.ExpectedPods)
		return status, nil
	}

	if len(status.Pods) == 0 {
		status.Message = "waiting for mysql pods to appear"
		return status, nil
	}

	if ready, expected, err := s.readMySQLStatefulSetReadiness(); err == nil && expected > 0 {
		status.Message = fmt.Sprintf("%d/%d pods are ready", ready, expected)
	} else {
		status.Message = fmt.Sprintf("%d/%d pods are ready", status.ReadyPods, status.ExpectedPods)
	}

	return status, nil
}

func (s *Service) readMySQLStatefulSetReadiness() (ready, expected int, err error) {
	stsList, err := s.kubeClient.AppsV1().StatefulSets(DefaultNamespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/instance=mysql,app.kubernetes.io/part-of=mysql",
	})
	if err != nil {
		return 0, 0, err
	}

	for _, sts := range stsList.Items {
		expected += statefulSetReplicas(sts)
		ready += int(sts.Status.ReadyReplicas)
	}
	return ready, expected, nil
}

func statefulSetReplicas(sts appsv1.StatefulSet) int {
	if sts.Spec.Replicas == nil {
		return 1
	}
	return int(*sts.Spec.Replicas)
}

func buildMySQLPodStatus(pod corev1.Pod) PodStatus {
	status := PodStatus{
		Name:   pod.Name,
		Status: string(pod.Status.Phase),
		Reason: mysqlPodReason(pod),
	}

	readyContainers := 0
	for _, cs := range pod.Status.ContainerStatuses {
		status.Restarts += cs.RestartCount
		if cs.Ready {
			readyContainers++
		}
	}
	if len(pod.Status.ContainerStatuses) > 0 && readyContainers == len(pod.Status.ContainerStatuses) {
		status.Ready = true
	}

	return status
}

func mysqlPodReason(pod corev1.Pod) string {
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return cs.State.Waiting.Reason
		}
		if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" && cs.State.Terminated.ExitCode != 0 {
			return cs.State.Terminated.Reason
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return cs.State.Waiting.Reason
		}
		if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" && cs.State.Terminated.ExitCode != 0 {
			return cs.State.Terminated.Reason
		}
	}
	if pod.Status.Reason != "" {
		return pod.Status.Reason
	}
	return string(pod.Status.Phase)
}

func initKubeClient(kubeconfigPath string) (kubernetes.Interface, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return clientset, nil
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

		config.Persistence.StorageClass = cluster.DefaultStorageClassName()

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
