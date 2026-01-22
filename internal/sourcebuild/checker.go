package sourcebuild

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// Checker handles cluster status checks
type Checker struct {
	kubeconfigPath string
	clientset      *kubernetes.Clientset
}

// NewChecker creates a new cluster checker
func NewChecker(kubeconfigPath string) *Checker {
	return &Checker{
		kubeconfigPath: kubeconfigPath,
	}
}

// getClientset returns the kubernetes clientset, creating it if necessary
func (c *Checker) getClientset() (*kubernetes.Clientset, error) {
	if c.clientset != nil {
		return c.clientset, nil
	}

	config, err := clientcmd.BuildConfigFromFlags("", c.kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create clientset: %w", err)
	}

	c.clientset = clientset
	return clientset, nil
}

// CheckKubernetes checks if the Kubernetes cluster is ready
func (c *Checker) CheckKubernetes() error {
	clientset, err := c.getClientset()
	if err != nil {
		return fmt.Errorf("failed to get kubernetes client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Check if we can list nodes
	nodes, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list nodes: %w", err)
	}

	if len(nodes.Items) == 0 {
		return fmt.Errorf("no nodes found in cluster")
	}

	// Check if nodes are ready
	readyCount := 0
	for _, node := range nodes.Items {
		for _, condition := range node.Status.Conditions {
			if condition.Type == "Ready" && condition.Status == "True" {
				readyCount++
				break
			}
		}
	}

	if readyCount == 0 {
		return fmt.Errorf("no ready nodes found in cluster")
	}

	return nil
}

// CheckRainbond checks if Rainbond is deployed and returns the number of ready pods
func (c *Checker) CheckRainbond() (int, error) {
	clientset, err := c.getClientset()
	if err != nil {
		return 0, fmt.Errorf("failed to get kubernetes client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Check if rbd-system namespace exists
	_, err = clientset.CoreV1().Namespaces().Get(ctx, "rbd-system", metav1.GetOptions{})
	if err != nil {
		return 0, fmt.Errorf("rbd-system namespace not found: %w", err)
	}

	// List pods in rbd-system namespace
	pods, err := clientset.CoreV1().Pods("rbd-system").List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, fmt.Errorf("failed to list pods: %w", err)
	}

	if len(pods.Items) == 0 {
		return 0, fmt.Errorf("no pods found in rbd-system namespace")
	}

	// Count ready pods
	readyCount := 0
	for _, pod := range pods.Items {
		if pod.Status.Phase == "Running" {
			allReady := true
			for _, containerStatus := range pod.Status.ContainerStatuses {
				if !containerStatus.Ready {
					allReady = false
					break
				}
			}
			if allReady {
				readyCount++
			}
		}
	}

	if readyCount == 0 {
		return 0, fmt.Errorf("no ready pods found in rbd-system namespace")
	}

	return readyCount, nil
}

// CheckAPISIX checks if APISIX is deployed
func (c *Checker) CheckAPISIX() error {
	clientset, err := c.getClientset()
	if err != nil {
		return fmt.Errorf("failed to get kubernetes client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Check if apisix deployment exists
	_, err = clientset.AppsV1().Deployments("rbd-system").Get(ctx, "apisix", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("apisix deployment not found: %w", err)
	}

	return nil
}
