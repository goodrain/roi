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
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Service Rainbond安装服务
type Service struct {
	cluster          *v1alpha1.Cluster
	sshManager       scope.SSHManager
	config           *InstallConfig
	kubeClient       kubernetes.Interface
	diagnosticReader deploymentDiagnosticReader
	kubeconfigPath   string
	packageMode      string
}

// NewService 创建Rainbond安装服务
func NewService(cluster *v1alpha1.Cluster, sshManager scope.SSHManager, packageMode string) (*Service, error) {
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
		cluster:          cluster,
		sshManager:       sshManager,
		config:           config,
		kubeClient:       kubeClient,
		diagnosticReader: kubernetesDeploymentDiagnosticReader{client: kubeClient},
		kubeconfigPath:   kubeconfigPath,
		packageMode:      packageMode,
	}, nil
}

// Install 安装Rainbond
func (s *Service) Install() error {
	logger.Log.Info("Preparing Rainbond installation...")

	// 1. 获取或下载Chart
	chartPath, err := GetChartPath(s.config, s.packageMode)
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
		logger.Log.Info("Rainbond already exists, skipping installation")
		return s.verifyDeployment()
	}

	// 6. 创建命名空间
	if err := s.createNamespace(); err != nil {
		return fmt.Errorf("failed to create namespace: %w", err)
	}

	// 7. 加载 Helm Chart
	chart, err := s.loadChart()
	if err != nil {
		return fmt.Errorf("failed to load chart: %w", err)
	}

	// 8. 生成Helm Values（基于 chart 的默认值）
	values := generateHelmValuesForInstall(chart, s.config, s.cluster, s.packageMode)

	// Debug: 打印Helm Values
	s.printValuesIfDebug(values)

	// 9. 安装Helm Chart
	if err := s.installHelmChart(chart, values); err != nil {
		return fmt.Errorf("failed to install helm chart: %w", err)
	}

	// 10. 等待部署就绪
	if err := s.waitForDeployment(); err != nil {
		return fmt.Errorf("deployment not ready: %w", err)
	}

	// 11. 验证部署
	if err := s.verifyDeployment(); err != nil {
		return fmt.Errorf("deployment verification failed: %w", err)
	}

	logger.Log.Info("Rainbond installation flow completed")
	return nil
}

// checkKubernetesReady 检查Kubernetes集群是否就绪
func (s *Service) checkKubernetesReady() error {
	logger.Log.Debug("Checking Kubernetes cluster status...")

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

	logger.Log.Debugf("Cluster nodes: %d (ready: %d)", len(nodes.Items), readyNodes)

	if readyNodes == 0 {
		return fmt.Errorf("no ready nodes in cluster")
	}

	return nil
}

// checkExistingDeployment 检查是否已有部署
func (s *Service) checkExistingDeployment() (bool, error) {
	logger.Log.Debug("Checking existing Rainbond deployment...")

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
	logger.Log.Debugf("Ensuring namespace exists: %s", s.config.Namespace)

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

	logger.Log.Debugf("Namespace %s is ready", s.config.Namespace)
	return nil
}

// loadChart 加载 Helm Chart
func (s *Service) loadChart() (*chart.Chart, error) {
	chartPath := s.config.ChartPath
	if chartPath == "" {
		chartPath = DefaultChartPath
	}

	if _, err := os.Stat(chartPath); err != nil {
		return nil, fmt.Errorf("chart file not found at %s: %w", chartPath, err)
	}

	logger.Log.Debugf("Loading chart: %s", chartPath)

	// 使用 helm loader 加载 chart
	loadedChart, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart: %w", err)
	}

	logger.Log.Debugf("Chart loaded: %s-%s", loadedChart.Metadata.Name, loadedChart.Metadata.Version)
	return loadedChart, nil
}

// installHelmChart 安装Helm Chart
func (s *Service) installHelmChart(_ *chart.Chart, values map[string]interface{}) error {
	logger.Log.Info("Installing Rainbond Helm release...")

	// 创建Helm客户端
	helmClient, err := NewHelmClient(s.kubeconfigPath, s.config.Namespace)
	if err != nil {
		return fmt.Errorf("failed to create helm client: %w", err)
	}

	chartPath := s.config.ChartPath
	if chartPath == "" {
		chartPath = DefaultChartPath
	}

	logger.Log.Debugf("Installing chart from: %s", chartPath)

	// 执行安装或升级
	// 注意：不要在 Helm 安装时等待（wait=false）
	// 因为资源创建可能有顺序问题（如 ServiceAccount 在 Deployment 之后创建）
	// 我们在后续步骤中会使用自己的逻辑等待组件就绪
	timeout := time.Duration(InstallTimeout) * time.Second
	rel, err := helmClient.InstallOrUpgrade(
		DefaultReleaseName,
		chartPath,
		values,
		false, // wait=false，不等待资源就绪
		timeout,
	)
	if err != nil {
		return fmt.Errorf("failed to install/upgrade chart: %w", err)
	}

	logger.Log.Infof("✓ Rainbond Helm release deployed (release: %s, status: %s)", rel.Name, rel.Info.Status.String())
	return nil
}

// waitForDeployment 等待部署就绪
func (s *Service) waitForDeployment() error {
	logger.Log.Info("Waiting for Rainbond deployment to be ready...")
	reporter := logger.NewEventReporter("[InstallRainbond] Install Rainbond platform", func(msg string) {
		fmt.Println("  " + msg)
	})

	// 1. 先等待 operator 就绪
	if err := s.waitForOperator(reporter); err != nil {
		reporter.Failure(fmt.Sprintf("failed: [%s] Install Rainbond platform timed out", s.config.Namespace))
		return err
	}

	// 2. operator 就绪后，等待几秒让它开始创建资源
	reporter.Emit(fmt.Sprintf("message: [%s] rainbond-operator is ready", s.config.Namespace))
	reporter.Emit(fmt.Sprintf("message: [%s] waiting for operator to create Rainbond components", s.config.Namespace))
	time.Sleep(10 * time.Second)

	// 3. 使用原有逻辑等待所有 pods 就绪
	deadline := time.Now().Add(time.Duration(CheckTimeout) * time.Second)

	for time.Now().Before(deadline) {
		status, err := s.getDeploymentStatus()
		if err != nil {
			logger.Log.Debugf("Get deployment status: %v", err)
			reporter.Update("deployment", []string{
				fmt.Sprintf("message: [%s] waiting for Rainbond resources to appear", s.config.Namespace),
			})
			time.Sleep(10 * time.Second)
			continue
		}

		if status.Ready {
			reporter.Success(fmt.Sprintf("success: [%s] Rainbond deployment is ready", s.config.Namespace))
			return nil
		}

		reporter.Update("deployment", renderDeploymentWaitLines(status))
		time.Sleep(15 * time.Second)
	}

	reporter.Failure(fmt.Sprintf("failed: [%s] Install Rainbond platform timed out", s.config.Namespace))
	return s.withDeploymentDiagnostics(fmt.Errorf("timeout waiting for deployment to be ready"), "deployment_readiness_timeout")
}

// waitForOperator 等待 operator 就绪
func (s *Service) waitForOperator(reporter *logger.EventReporter) error {
	logger.Log.Info("Waiting for rainbond-operator to be ready...")
	deadline := time.Now().Add(5 * time.Minute)

	for time.Now().Before(deadline) {
		// 检查 operator deployment
		deploy, err := s.kubeClient.AppsV1().Deployments(s.config.Namespace).Get(
			context.TODO(),
			"rainbond-operator",
			metav1.GetOptions{},
		)
		if err != nil {
			logger.Log.Debugf("Waiting for operator deployment: %v", err)
			if reporter != nil {
				reporter.Update("operator", []string{
					fmt.Sprintf("message: [%s] waiting for rainbond-operator deployment to appear", s.config.Namespace),
				})
			}
			time.Sleep(5 * time.Second)
			continue
		}

		// 检查 deployment 是否就绪
		if deploy.Status.ReadyReplicas > 0 && deploy.Status.ReadyReplicas == deploy.Status.Replicas {
			return nil
		}

		if reporter != nil {
			reporter.Update("operator", renderOperatorWaitLines(s.config.Namespace, deploy.Status.ReadyReplicas, deploy.Status.Replicas))
		}
		time.Sleep(5 * time.Second)
	}

	return s.withDeploymentDiagnostics(fmt.Errorf("timeout waiting for operator to be ready"), "operator_readiness_timeout")
}

// verifyDeployment 验证部署
func (s *Service) verifyDeployment() error {
	logger.Log.Info("Verifying Rainbond deployment...")

	status, err := s.getDeploymentStatus()
	if err != nil {
		return fmt.Errorf("failed to get deployment status: %w", err)
	}

	PrintDeploymentStatus(status)

	if !status.Ready {
		return s.withDeploymentDiagnostics(fmt.Errorf("deployment not ready: %s", status.Message), "deployment_verification_failed")
	}

	logger.Log.Info("✓ Rainbond deployment verified successfully")
	return nil
}

func (s *Service) withDeploymentDiagnostics(err error, diagnosisType string) error {
	if err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), deploymentDiagnosticTimeout)
	defer cancel()
	bundle := collectDeploymentDiagnostics(ctx, s.diagnosticReader, s.config.Namespace, diagnosisType)
	return &DeploymentDiagnosticError{Err: err, Bundle: bundle}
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
	for _, pod := range pods.Items {
		podStatus := buildRainbondPodStatus(pod)
		status.Pods = append(status.Pods, podStatus)
	}
	readyPods, totalPods := deploymentPodCounts(status.Pods)

	// 判断整体状态
	if readyPods == totalPods {
		status.Ready = true
		status.Message = fmt.Sprintf("All %d pods are ready", totalPods)
	} else {
		status.Message = fmt.Sprintf("%d/%d pods are ready", readyPods, totalPods)
	}

	return status, nil
}

func buildRainbondPodStatus(pod corev1.Pod) PodStatus {
	podStatus := PodStatus{
		Name:      pod.Name,
		Namespace: pod.Namespace,
		Status:    string(pod.Status.Phase),
		Reason:    rainbondPodReason(pod),
	}

	readyContainers := 0
	for _, cs := range pod.Status.ContainerStatuses {
		podStatus.Restarts += cs.RestartCount
		if cs.Ready {
			readyContainers++
		}
	}
	podStatus.Ready = pod.Status.Phase == corev1.PodSucceeded ||
		(pod.Status.Phase == corev1.PodRunning &&
			len(pod.Status.ContainerStatuses) > 0 &&
			readyContainers == len(pod.Status.ContainerStatuses))

	return podStatus
}

func rainbondPodReason(pod corev1.Pod) string {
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

// getActualNodeNames 从Kubernetes获取实际的节点名称和IP
// 用于单机模式下同步节点信息与Kubernetes中的实际节点
func (s *Service) getActualNodeNames() error {
	logger.Log.Info("Syncing node info from Kubernetes...")

	// 获取Kubernetes节点列表
	nodes, err := s.kubeClient.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list nodes: %w", err)
	}

	if len(nodes.Items) == 0 {
		return fmt.Errorf("no nodes found in cluster")
	}

	// 为单机模式：直接使用 K8s 节点信息更新配置
	// 如果集群配置中没有正确的 IP 信息，从 K8s 节点获取
	if len(s.cluster.Hosts) > 0 {
		// 检查第一个 host 的地址是否是节点名（而不是 IP）
		firstHost := &s.cluster.Hosts[0]

		// 如果 Address 看起来像节点名而不是 IP，则从 K8s 更新所有节点信息
		if !isIPAddress(firstHost.Address) {
			logger.Log.Info("Detected node name instead of IP, updating from Kubernetes...")

			// 为每个 K8s 节点更新配置
			for i, node := range nodes.Items {
				var internalIP string
				for _, addr := range node.Status.Addresses {
					if addr.Type == corev1.NodeInternalIP {
						internalIP = addr.Address
						logger.Log.Debugf("Node %s -> IP: %s", node.Name, internalIP)
						break
					}
				}

				if internalIP != "" && i < len(s.cluster.Hosts) {
					host := &s.cluster.Hosts[i]
					logger.Log.Infof("Updating host[%d]: name=%s, ip=%s", i, node.Name, internalIP)
					host.Name = node.Name
					host.Address = internalIP
					host.InternalAddress = internalIP
				}
			}
		} else {
			// IP 地址正确，只更新节点名称
			nodeNameMap := make(map[string]string)
			for _, node := range nodes.Items {
				for _, addr := range node.Status.Addresses {
					if addr.Type == corev1.NodeInternalIP {
						nodeNameMap[addr.Address] = node.Name
						break
					}
				}
			}

			for i := range s.cluster.Hosts {
				host := &s.cluster.Hosts[i]
				if actualName, ok := nodeNameMap[host.InternalAddress]; ok {
					if host.Name != actualName {
						logger.Log.Infof("Updating node name: %s -> %s", host.Name, actualName)
						host.Name = actualName
					}
				}
			}
		}
	}

	return nil
}

// isIPAddress 检查字符串是否是 IP 地址
func isIPAddress(s string) bool {
	// 简单检查：IP 地址应该包含点号
	// 更严格的检查可以用 net.ParseIP
	return len(s) > 0 && (s[0] >= '0' && s[0] <= '9') && contains(s, ".")
}

// contains 检查字符串是否包含子串
func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// PrintDeploymentStatus 打印部署状态
func PrintDeploymentStatus(status *DeploymentStatus) {
	logger.Log.Info("=== Rainbond Deployment Status ===")
	logger.Log.Infof("Namespace: %s", status.Namespace)
	logger.Log.Infof("Version: %s", status.Version)
	logger.Log.Infof("Status: %s", status.Message)

	if len(status.Pods) > 0 && (!status.Ready || logger.Log.IsDebug()) {
		logger.Log.Info("\nPods Status:")
		for _, pod := range status.Pods {
			statusStr := "✗"
			if pod.Ready {
				statusStr = "✓"
			}
			logger.Log.Infof("  %s %s: %s (restarts: %d)",
				statusStr, pod.Name, pod.Status, pod.Restarts)
		}
	}

	logger.Log.Info("===================================")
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
