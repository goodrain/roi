package nfs

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/rainbond"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"helm.sh/helm/v3/pkg/chart/loader"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	// Default namespace for NFS provisioner (use default to avoid permission issues)
	DefaultNamespace = "default"

	// Default release name (use chart name to avoid long pod names)
	DefaultReleaseName = "nfs-subdir-external-provisioner"

	// Kubeconfig path
	DefaultKubeconfigPath = "/etc/rancher/rke2/rke2.yaml"
)

// InstallProvisioner installs NFS provisioner in Kubernetes using Helm SDK
func (s *Service) InstallProvisioner(conn scope.SSHConnection) error {
	// Check if StorageClass creation is enabled
	if !s.config.SCEnabled {
		logger.Log.Info("NFS StorageClass creation is disabled, skipping provisioner installation")
		return nil
	}

	logger.Log.Info("Installing NFS provisioner...")

	// Get NFS server configuration
	nfsServerIP := s.cluster.GetNFSServerIP()
	if nfsServerIP == "" {
		return fmt.Errorf("NFS server IP not found")
	}

	sharePath := s.config.SharePath
	storageClassName := s.config.StorageClassName

	// Step 1: Get or download chart
	logger.Log.Info("Getting NFS provisioner chart...")
	chartPath, err := GetChartPath("")
	if err != nil {
		return fmt.Errorf("failed to get chart: %w", err)
	}

	// Step 2: Verify chart can be loaded
	logger.Log.Infof("Loading chart: %s", chartPath)
	chartObj, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("failed to load chart: %w", err)
	}
	logger.Log.Infof("✓ Chart loaded: %s-%s", chartObj.Metadata.Name, chartObj.Metadata.Version)

	// Step 3: Initialize Kubernetes client
	kubeClient, err := initKubeClient(DefaultKubeconfigPath)
	if err != nil {
		return fmt.Errorf("failed to initialize kubernetes client: %w", err)
	}

	// Step 4: Create namespace
	namespace := DefaultNamespace
	logger.Log.Infof("Creating namespace: %s", namespace)
	if err := createNamespace(kubeClient, namespace); err != nil {
		logger.Log.Debugf("Namespace creation: %v", err)
	}

	// Step 5: Prepare Helm values
	// Start with chart's default values
	values := copyMap(chartObj.Values)

	// Override with our specific configurations
	if nfsConfig, ok := values["nfs"].(map[string]interface{}); ok {
		nfsConfig["server"] = nfsServerIP
		nfsConfig["path"] = sharePath
	} else {
		values["nfs"] = map[string]interface{}{
			"server": nfsServerIP,
			"path":   sharePath,
		}
	}

	if scConfig, ok := values["storageClass"].(map[string]interface{}); ok {
		scConfig["name"] = storageClassName
		scConfig["defaultClass"] = true
	} else {
		values["storageClass"] = map[string]interface{}{
			"name":         storageClassName,
			"defaultClass": true,
		}
	}

	// Step 6: Create Helm client and install
	logger.Log.Info("Installing NFS provisioner via Helm SDK...")
	helmClient, err := rainbond.NewHelmClient(DefaultKubeconfigPath, namespace)
	if err != nil {
		return fmt.Errorf("failed to create helm client: %w", err)
	}

	// Install or upgrade the chart
	// Increased timeout to 20 minutes to allow for slow image pulls
	timeout := 20 * time.Minute
	logger.Log.Infof("Installing with timeout: %v (this may take a while if pulling images)...", timeout)

	rel, err := helmClient.InstallOrUpgrade(
		DefaultReleaseName,
		chartPath,
		values,
		true, // wait for resources to be ready
		timeout,
	)
	if err != nil {
		// Provide helpful error message with debugging commands
		return fmt.Errorf("failed to install NFS provisioner: %w\n\n"+
			"This usually happens due to:\n"+
			"  1. Slow image pulling (check: kubectl get pods -n %s)\n"+
			"  2. Network issues (check: kubectl describe pod -n %s)\n"+
			"  3. Insufficient resources (check: kubectl get nodes)\n\n"+
			"To debug further, run:\n"+
			"  kubectl get pods -n %s -o wide\n"+
			"  kubectl describe pod -l app=nfs-subdir-external-provisioner -n %s\n"+
			"  kubectl logs -l app=nfs-subdir-external-provisioner -n %s\n",
			err, namespace, namespace, namespace, namespace, namespace)
	}

	logger.Log.Infof("✓ NFS provisioner installed (Release: %s, Status: %s)", rel.Name, rel.Info.Status.String())
	logger.Log.Infof("✓ StorageClass: %s", storageClassName)

	return nil
}

// VerifyProvisioner checks if NFS provisioner is running
func (s *Service) VerifyProvisioner(conn scope.SSHConnection) error {
	logger.Log.Info("Verifying NFS provisioner...")

	// Initialize Kubernetes client
	kubeClient, err := initKubeClient(DefaultKubeconfigPath)
	if err != nil {
		return fmt.Errorf("failed to initialize kubernetes client: %w", err)
	}

	namespace := DefaultNamespace
	storageClassName := s.config.StorageClassName

	// Check if deployment exists and is ready
	deployments, err := kubeClient.AppsV1().Deployments(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list deployments: %w", err)
	}

	if len(deployments.Items) == 0 {
		return fmt.Errorf("no deployments found in namespace %s", namespace)
	}

	// Check if at least one deployment is ready
	allReady := false
	for _, deploy := range deployments.Items {
		if deploy.Status.ReadyReplicas > 0 && deploy.Status.ReadyReplicas == deploy.Status.Replicas {
			allReady = true
			break
		}
	}

	if !allReady {
		return fmt.Errorf("NFS provisioner deployment is not ready")
	}

	// Check if StorageClass exists
	_, err = kubeClient.StorageV1().StorageClasses().Get(context.TODO(), storageClassName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("StorageClass %s not found: %w", storageClassName, err)
	}

	logger.Log.Info("✓ NFS provisioner verification passed")
	return nil
}

// initKubeClient initializes Kubernetes client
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

// createNamespace creates a namespace if it doesn't exist
func createNamespace(kubeClient kubernetes.Interface, namespace string) error {
	// Check if namespace already exists
	_, err := kubeClient.CoreV1().Namespaces().Get(context.TODO(), namespace, metav1.GetOptions{})
	if err == nil {
		logger.Log.Infof("Namespace %s already exists", namespace)
		return nil
	}

	// Create namespace
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name": "nfs-provisioner",
			},
		},
	}

	_, err = kubeClient.CoreV1().Namespaces().Create(context.TODO(), ns, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create namespace: %w", err)
	}

	logger.Log.Infof("✓ Namespace %s created", namespace)
	return nil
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
