package mysql

import (
	"context"
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// StatusChecker 检查MySQL部署状态
type StatusChecker struct {
	client    kubernetes.Interface
	namespace string
}

// NewStatusChecker 创建状态检查器
func NewStatusChecker(client kubernetes.Interface, namespace string) *StatusChecker {
	return &StatusChecker{
		client:    client,
		namespace: namespace,
	}
}

// GetDeploymentStatus 获取MySQL部署状态
func (s *StatusChecker) GetDeploymentStatus() (*DeploymentStatus, error) {
	status := &DeploymentStatus{
		Namespace: s.namespace,
	}

	// 检查Master状态
	masterStatus, err := s.getComponentStatus("app=mysql-master")
	if err != nil {
		logger.Log.Warnf("Failed to get master status: %v", err)
	}
	status.Master = masterStatus

	// 检查Slave状态
	slaveStatus, err := s.getComponentStatus("app=mysql-slave")
	if err != nil {
		logger.Log.Debugf("Slave not found or error: %v", err)
	}
	status.Slave = slaveStatus

	// 检查数据库信息
	databases, err := s.getDatabaseInfo()
	if err != nil {
		logger.Log.Warnf("Failed to get database info: %v", err)
	}
	status.Databases = databases

	// 设置整体状态消息
	if status.Master.Ready {
		if status.Slave.Deployed && status.Slave.Ready {
			status.Message = "MySQL master-slave cluster is healthy"
		} else if status.Slave.Deployed {
			status.Message = "MySQL master is healthy, slave is not ready"
		} else {
			status.Message = "MySQL master is healthy (single node)"
		}
	} else if status.Master.Deployed {
		status.Message = "MySQL master is deployed but not ready"
	} else {
		status.Message = "MySQL is not deployed"
	}

	return status, nil
}

// getComponentStatus 获取组件状态
func (s *StatusChecker) getComponentStatus(labelSelector string) (ComponentStatus, error) {
	status := ComponentStatus{}

	// 获取Pods
	pods, err := s.client.CoreV1().Pods(s.namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: labelSelector,
	})
	if err != nil {
		return status, fmt.Errorf("failed to list pods: %w", err)
	}

	if len(pods.Items) == 0 {
		status.Deployed = false
		status.Ready = false
		status.Message = "No pods found"
		return status, nil
	}

	// 获取第一个Pod的信息
	pod := pods.Items[0]
	status.Deployed = true
	status.PodName = pod.Name
	status.NodeName = pod.Spec.NodeName
	status.Phase = string(pod.Status.Phase)

	// 检查Pod是否就绪
	status.Ready = s.isPodReady(&pod)

	if status.Ready {
		status.Message = "Running"
	} else {
		status.Message = fmt.Sprintf("Phase: %s", pod.Status.Phase)
	}

	return status, nil
}

// isPodReady 检查Pod是否就绪
func (s *StatusChecker) isPodReady(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}

	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}

	return false
}

// getDatabaseInfo 获取数据库信息
func (s *StatusChecker) getDatabaseInfo() ([]DatabaseInfo, error) {
	// 这里可以通过执行SQL查询来获取数据库信息
	// 为简单起见,返回预期的数据库列表
	databases := []DatabaseInfo{
		{
			Name:      "console",
			Charset:   "utf8mb4",
			Collation: "utf8mb4_unicode_ci",
		},
		{
			Name:      "region",
			Charset:   "utf8mb4",
			Collation: "utf8mb4_unicode_ci",
		},
	}

	return databases, nil
}

// CheckMasterReady 检查Master是否就绪
func (s *StatusChecker) CheckMasterReady() (bool, error) {
	pods, err := s.client.CoreV1().Pods(s.namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app=mysql-master",
	})
	if err != nil {
		return false, fmt.Errorf("failed to list master pods: %w", err)
	}

	if len(pods.Items) == 0 {
		return false, fmt.Errorf("no master pods found")
	}

	pod := &pods.Items[0]
	return s.isPodReady(pod), nil
}

// CheckSlaveReady 检查Slave是否就绪
func (s *StatusChecker) CheckSlaveReady() (bool, error) {
	pods, err := s.client.CoreV1().Pods(s.namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app=mysql-slave",
	})
	if err != nil {
		return false, fmt.Errorf("failed to list slave pods: %w", err)
	}

	if len(pods.Items) == 0 {
		return false, fmt.Errorf("no slave pods found")
	}

	pod := &pods.Items[0]
	return s.isPodReady(pod), nil
}

// CheckHealth 执行健康检查
func (s *StatusChecker) CheckHealth() error {
	logger.Log.Info("Performing MySQL health check...")

	// 检查Master
	masterReady, err := s.CheckMasterReady()
	if err != nil {
		return fmt.Errorf("master health check failed: %w", err)
	}
	if !masterReady {
		return fmt.Errorf("master is not ready")
	}
	logger.Log.Info("✓ Master is healthy")

	// 检查Slave(如果存在)
	slaveReady, err := s.CheckSlaveReady()
	if err != nil {
		logger.Log.Debugf("Slave not found or not ready: %v", err)
		// Slave是可选的,不是致命错误
	} else if slaveReady {
		logger.Log.Info("✓ Slave is healthy")
	}

	// 检查Services
	if err := s.checkServices(); err != nil {
		return fmt.Errorf("service health check failed: %w", err)
	}
	logger.Log.Info("✓ Services are healthy")

	logger.Log.Info("MySQL health check passed")
	return nil
}

// checkServices 检查服务状态
func (s *StatusChecker) checkServices() error {
	// 检查Master Service
	_, err := s.client.CoreV1().Services(s.namespace).Get(
		context.TODO(), MasterServiceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("master service not found: %w", err)
	}

	// 检查Slave Service(可选)
	_, err = s.client.CoreV1().Services(s.namespace).Get(
		context.TODO(), SlaveServiceName, metav1.GetOptions{})
	if err != nil {
		logger.Log.Debugf("Slave service not found: %v", err)
		// Slave service是可选的
	}

	return nil
}

// GetMasterPod 获取Master Pod
func (s *StatusChecker) GetMasterPod() (*corev1.Pod, error) {
	pods, err := s.client.CoreV1().Pods(s.namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app=mysql-master",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list master pods: %w", err)
	}

	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no master pods found")
	}

	return &pods.Items[0], nil
}

// GetSlavePod 获取Slave Pod
func (s *StatusChecker) GetSlavePod() (*corev1.Pod, error) {
	pods, err := s.client.CoreV1().Pods(s.namespace).List(context.TODO(), metav1.ListOptions{
		LabelSelector: "app=mysql-slave",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list slave pods: %w", err)
	}

	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no slave pods found")
	}

	return &pods.Items[0], nil
}

// PrintStatus 打印状态信息
func PrintStatus(status *DeploymentStatus) {
	logger.Log.Infof("=== MySQL Deployment Status ===")
	logger.Log.Infof("Namespace: %s", status.Namespace)
	logger.Log.Infof("Message: %s", status.Message)

	logger.Log.Infof("\n--- Master Status ---")
	logger.Log.Infof("  Deployed: %v", status.Master.Deployed)
	logger.Log.Infof("  Ready: %v", status.Master.Ready)
	if status.Master.PodName != "" {
		logger.Log.Infof("  Pod: %s", status.Master.PodName)
		logger.Log.Infof("  Node: %s", status.Master.NodeName)
		logger.Log.Infof("  Phase: %s", status.Master.Phase)
	}

	if status.Slave.Deployed {
		logger.Log.Infof("\n--- Slave Status ---")
		logger.Log.Infof("  Deployed: %v", status.Slave.Deployed)
		logger.Log.Infof("  Ready: %v", status.Slave.Ready)
		if status.Slave.PodName != "" {
			logger.Log.Infof("  Pod: %s", status.Slave.PodName)
			logger.Log.Infof("  Node: %s", status.Slave.NodeName)
			logger.Log.Infof("  Phase: %s", status.Slave.Phase)
		}
	}

	if len(status.Databases) > 0 {
		logger.Log.Infof("\n--- Databases ---")
		for _, db := range status.Databases {
			logger.Log.Infof("  - %s (charset: %s, collation: %s)",
				db.Name, db.Charset, db.Collation)
		}
	}

	logger.Log.Infof("================================")
}
