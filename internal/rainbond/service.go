package rainbond

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Service Rainbond安装服务
type Service struct {
	cluster      *v1alpha1.Cluster
	sshManager   scope.SSHManager
	config       *InstallConfig
	kubeClient   kubernetes.Interface
	kubeconfigPath string
}

// NewService 创建Rainbond安装服务
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) (*Service, error) {
	config := ConvertClusterToInstallConfig(cluster)
	SetDefaults(config)

	// 初始化Kubernetes客户端
	// 使用RKE2的kubeconfig路径
	kubeconfigPath := "/etc/rancher/rke2/rke2.yaml"
	kubeClient, err := initKubeClient(kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize kubernetes client: %w", err)
	}

	return &Service{
		cluster:        cluster,
		sshManager:     sshManager,
		config:         config,
		kubeClient:     kubeClient,
		kubeconfigPath: kubeconfigPath,
	}, nil
}

// Install 安装Rainbond
func (s *Service) Install() error {
	logger.Log.Info("=== 开始安装Rainbond ===")

	// 1. 获取或下载Chart
	chartPath, err := GetChartPath(s.config)
	if err != nil {
		return fmt.Errorf("failed to get chart: %w", err)
	}
	s.config.ChartPath = chartPath

	// 2. 验证配置
	if err := ValidateConfig(s.config); err != nil {
		return fmt.Errorf("configuration validation failed: %w", err)
	}

	// 3. 检查Kubernetes集群
	if err := s.checkKubernetesReady(); err != nil {
		return fmt.Errorf("kubernetes cluster not ready: %w", err)
	}

	// 4. 同步节点名称（确保配置中的节点名与K8s中一致）
	if err := s.getActualNodeNames(); err != nil {
		logger.Log.Warnf("Failed to sync node names: %v (continuing with configured names)", err)
	}

	// 5. 检查现有部署
	exists, err := s.checkExistingDeployment()
	if err != nil {
		return fmt.Errorf("failed to check existing deployment: %w", err)
	}

	if exists {
		logger.Log.Info("Rainbond已存在,跳过安装")
		return s.verifyDeployment()
	}

	// 6. 创建命名空间
	if err := s.createNamespace(); err != nil {
		return fmt.Errorf("failed to create namespace: %w", err)
	}

	// 7. 生成Helm Values
	values := GenerateHelmValues(s.config, s.cluster)

	// Debug: 打印Helm Values
	s.printValuesIfDebug(values)

	// 8. 安装Helm Chart
	if err := s.installHelmChart(values); err != nil {
		return fmt.Errorf("failed to install helm chart: %w", err)
	}

	// 9. 等待部署就绪
	if err := s.waitForDeployment(); err != nil {
		return fmt.Errorf("deployment not ready: %w", err)
	}

	// 10. 验证部署
	if err := s.verifyDeployment(); err != nil {
		return fmt.Errorf("deployment verification failed: %w", err)
	}

	logger.Log.Info("=== Rainbond安装完成 ===")
	return nil
}

// checkKubernetesReady 检查Kubernetes集群是否就绪
func (s *Service) checkKubernetesReady() error {
	logger.Log.Info("检查Kubernetes集群状态...")

	// 获取节点列表
	nodes, err := s.kubeClient.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list nodes: %w", err)
	}

	if len(nodes.Items) == 0 {
		return fmt.Errorf("no nodes found in cluster")
	}

	// 检查节点状态
	readyNodes := 0
	for _, node := range nodes.Items {
		for _, condition := range node.Status.Conditions {
			if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
				readyNodes++
				break
			}
		}
	}

	logger.Log.Infof("集群节点: %d个 (就绪: %d个)", len(nodes.Items), readyNodes)

	if readyNodes == 0 {
		return fmt.Errorf("no ready nodes in cluster")
	}

	return nil
}

// checkExistingDeployment 检查是否已有部署
func (s *Service) checkExistingDeployment() (bool, error) {
	logger.Log.Info("检查现有Rainbond部署...")

	// 检查命名空间是否存在
	_, err := s.kubeClient.CoreV1().Namespaces().Get(context.TODO(), s.config.Namespace, metav1.GetOptions{})
	if err != nil {
		return false, nil
	}

	// 检查关键Pod是否存在
	pods, err := s.kubeClient.CoreV1().Pods(s.config.Namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/name=rainbond",
	})
	if err != nil {
		return false, nil
	}

	return len(pods.Items) > 0, nil
}

// createNamespace 创建命名空间
func (s *Service) createNamespace() error {
	logger.Log.Infof("创建命名空间: %s", s.config.Namespace)

	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: s.config.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":    "rainbond",
				"app.kubernetes.io/version": s.config.Version,
			},
		},
	}

	_, err := s.kubeClient.CoreV1().Namespaces().Create(context.TODO(), ns, metav1.CreateOptions{})
	if err != nil {
		// 命名空间可能已存在
		logger.Log.Debugf("Namespace creation: %v", err)
	}

	logger.Log.Infof("✓ 命名空间 %s 已就绪", s.config.Namespace)
	return nil
}

// installHelmChart 安装Helm Chart
func (s *Service) installHelmChart(values map[string]interface{}) error {
	logger.Log.Info("安装Rainbond Helm Chart...")

	// 创建Helm客户端
	helmClient, err := NewHelmClient(s.kubeconfigPath, s.config.Namespace)
	if err != nil {
		return fmt.Errorf("failed to create helm client: %w", err)
	}

	// 检查Chart文件是否存在
	chartPath := s.config.ChartPath
	if chartPath == "" {
		chartPath = DefaultChartPath
	}

	if _, err := os.Stat(chartPath); err != nil {
		return fmt.Errorf("chart file not found at %s: %w", chartPath, err)
	}

	logger.Log.Infof("Using chart: %s", chartPath)

	// 执行安装或升级
	timeout := time.Duration(InstallTimeout) * time.Second
	rel, err := helmClient.InstallOrUpgrade(
		DefaultReleaseName,
		chartPath,
		values,
		true,  // wait
		timeout,
	)
	if err != nil {
		return fmt.Errorf("failed to install/upgrade chart: %w", err)
	}

	logger.Log.Infof("✓ Helm Chart安装完成 (Release: %s, Status: %s)", rel.Name, rel.Info.Status.String())
	return nil
}

// waitForDeployment 等待部署就绪
func (s *Service) waitForDeployment() error {
	logger.Log.Info("等待Rainbond部署就绪...")

	deadline := time.Now().Add(time.Duration(CheckTimeout) * time.Second)

	for time.Now().Before(deadline) {
		status, err := s.getDeploymentStatus()
		if err != nil {
			logger.Log.Debugf("Get deployment status: %v", err)
			time.Sleep(10 * time.Second)
			continue
		}

		if status.Ready {
			logger.Log.Info("✓ Rainbond部署已就绪")
			return nil
		}

		logger.Log.Infof("等待中... (%s)", status.Message)
		time.Sleep(15 * time.Second)
	}

	return fmt.Errorf("timeout waiting for deployment to be ready")
}

// verifyDeployment 验证部署
func (s *Service) verifyDeployment() error {
	logger.Log.Info("验证Rainbond部署...")

	status, err := s.getDeploymentStatus()
	if err != nil {
		return fmt.Errorf("failed to get deployment status: %w", err)
	}

	PrintDeploymentStatus(status)

	if !status.Ready {
		return fmt.Errorf("deployment not ready: %s", status.Message)
	}

	logger.Log.Info("✓ Rainbond部署验证成功")
	return nil
}

// getDeploymentStatus 获取部署状态
func (s *Service) getDeploymentStatus() (*DeploymentStatus, error) {
	status := &DeploymentStatus{
		Namespace: s.config.Namespace,
		Version:   s.config.Version,
	}

	// 检查Pods
	pods, err := s.kubeClient.CoreV1().Pods(s.config.Namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return status, err
	}

	if len(pods.Items) == 0 {
		status.Message = "No pods found"
		return status, nil
	}

	status.Deployed = true

	// 统计Pod状态
	totalPods := len(pods.Items)
	readyPods := 0

	for _, pod := range pods.Items {
		podStatus := PodStatus{
			Name:      pod.Name,
			Namespace: pod.Namespace,
			Status:    string(pod.Status.Phase),
		}

		// 检查容器状态
		for _, cs := range pod.Status.ContainerStatuses {
			podStatus.Restarts += cs.RestartCount
			if cs.Ready {
				podStatus.Ready = true
			}
		}

		if podStatus.Ready && pod.Status.Phase == corev1.PodRunning {
			readyPods++
		}

		status.Pods = append(status.Pods, podStatus)
	}

	// 判断整体状态
	if readyPods == totalPods {
		status.Ready = true
		status.Message = fmt.Sprintf("All %d pods are ready", totalPods)
	} else {
		status.Message = fmt.Sprintf("%d/%d pods are ready", readyPods, totalPods)
	}

	return status, nil
}

// initKubeClient 初始化Kubernetes客户端
func initKubeClient(kubeconfigPath string) (kubernetes.Interface, error) {
	if _, err := os.Stat(kubeconfigPath); err != nil {
		return nil, fmt.Errorf("kubeconfig not found: %w", err)
	}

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

// getActualNodeNames 从Kubernetes获取实际的节点名称
// 用于单机模式下同步节点名称与Kubernetes中的实际节点名
func (s *Service) getActualNodeNames() error {
	logger.Log.Info("Syncing node names from Kubernetes...")

	// 获取Kubernetes节点列表
	nodes, err := s.kubeClient.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list nodes: %w", err)
	}

	if len(nodes.Items) == 0 {
		return fmt.Errorf("no nodes found in cluster")
	}

	// 创建节点名称映射（IP -> 节点名）
	nodeNameMap := make(map[string]string)
	for _, node := range nodes.Items {
		// 获取节点的内网IP
		for _, addr := range node.Status.Addresses {
			if addr.Type == corev1.NodeInternalIP {
				nodeNameMap[addr.Address] = node.Name
				logger.Log.Debugf("Node mapping: %s -> %s", addr.Address, node.Name)
				break
			}
		}
	}

	// 更新配置中的节点名称为Kubernetes中的实际名称
	for i := range s.cluster.Hosts {
		host := &s.cluster.Hosts[i]
		if actualName, ok := nodeNameMap[host.InternalAddress]; ok {
			if host.Name != actualName {
				logger.Log.Infof("Updating node name: %s -> %s", host.Name, actualName)
				host.Name = actualName
			}
		}
	}

	return nil
}

// PrintDeploymentStatus 打印部署状态
func PrintDeploymentStatus(status *DeploymentStatus) {
	logger.Log.Info("=== Rainbond部署状态 ===")
	logger.Log.Infof("命名空间: %s", status.Namespace)
	logger.Log.Infof("版本: %s", status.Version)
	logger.Log.Infof("状态: %s", status.Message)

	if len(status.Pods) > 0 {
		logger.Log.Info("\nPods状态:")
		for _, pod := range status.Pods {
			statusStr := "✗"
			if pod.Ready {
				statusStr = "✓"
			}
			logger.Log.Infof("  %s %s: %s (重启: %d次)",
				statusStr, pod.Name, pod.Status, pod.Restarts)
		}
	}

	logger.Log.Info("=======================")
}

// printValuesIfDebug 在debug模式下打印Helm Values
func (s *Service) printValuesIfDebug(values map[string]interface{}) {
	// 只在debug模式下打印
	if !logger.Log.IsDebug() {
		return
	}

	// 将values转换为YAML字符串
	yamlData, err := yaml.Marshal(values)
	if err != nil {
		logger.Log.Debugf("Failed to marshal values to YAML: %v", err)
		return
	}

	logger.Log.Debug("=== Generated Helm Values ===")
	logger.Log.Debug(string(yamlData))
	logger.Log.Debug("=============================")
}
