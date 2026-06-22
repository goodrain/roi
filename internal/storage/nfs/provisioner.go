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
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	// Default namespace for NFS provisioner
	DefaultNamespace = "kube-system"

	// Default release name (use chart name to avoid long pod names)
	DefaultReleaseName = "nfs-subdir-external-provisioner"

	// Kubeconfig path
	DefaultKubeconfigPath = "/etc/rancher/rke2/rke2.yaml"

	provisionerLabelSelector = "app=nfs-subdir-external-provisioner,release=nfs-subdir-external-provisioner"
	provisionerRootPVName    = "pv-" + DefaultReleaseName
	provisionerRootPVCName   = "pvc-" + DefaultReleaseName

	provisionerRecoveryDeleteTimeout  = 2 * time.Minute
	provisionerRecoveryDeleteInterval = 2 * time.Second
)

type provisionerReader interface {
	ListDeployments(ctx context.Context, namespace, selector string) ([]appsv1.Deployment, error)
	ListPods(ctx context.Context, namespace, selector string) ([]corev1.Pod, error)
	ListEvents(ctx context.Context, namespace string) ([]corev1.Event, error)
}

type kubernetesProvisionerReader struct {
	client kubernetes.Interface
}

func (r kubernetesProvisionerReader) ListDeployments(ctx context.Context, namespace, selector string) ([]appsv1.Deployment, error) {
	deployments, err := r.client.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err
	}
	return deployments.Items, nil
}

func (r kubernetesProvisionerReader) ListPods(ctx context.Context, namespace, selector string) ([]corev1.Pod, error) {
	pods, err := r.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err
	}
	return pods.Items, nil
}

func (r kubernetesProvisionerReader) ListEvents(ctx context.Context, namespace string) ([]corev1.Event, error) {
	events, err := r.client.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return events.Items, nil
}

func (r kubernetesProvisionerReader) GetPersistentVolume(ctx context.Context, name string) (*corev1.PersistentVolume, error) {
	return r.client.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
}

func (r kubernetesProvisionerReader) DeletePersistentVolume(ctx context.Context, name string) error {
	return r.client.CoreV1().PersistentVolumes().Delete(ctx, name, metav1.DeleteOptions{})
}

func (r kubernetesProvisionerReader) GetPersistentVolumeClaim(ctx context.Context, namespace, name string) (*corev1.PersistentVolumeClaim, error) {
	return r.client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
}

func (r kubernetesProvisionerReader) DeletePersistentVolumeClaim(ctx context.Context, namespace, name string) error {
	return r.client.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func (r kubernetesProvisionerReader) DeletePod(ctx context.Context, namespace, name string) error {
	return r.client.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// InstallProvisioner installs NFS provisioner in Kubernetes using Helm SDK
func (s *Service) InstallProvisioner(conn scope.SSHConnection) error {
	// Check if StorageClass creation is enabled
	if !s.config.SCEnabled {
		logger.Log.Info("NFS StorageClass creation is disabled, skipping provisioner installation")
		return nil
	}

	logger.Log.Info("Deploying NFS provisioner...")

	// Get NFS server configuration
	nfsServerIP := s.cluster.GetNFSServerIP()
	if nfsServerIP == "" {
		return fmt.Errorf("NFS server IP not found")
	}

	sharePath := s.config.SharePath
	storageClassName := s.config.StorageClassName

	// Step 1: Get or download chart
	logger.Log.Info("Resolving NFS provisioner chart...")
	chartPath, err := GetChartPath("", s.packageMode)
	if err != nil {
		return fmt.Errorf("failed to get chart: %w", err)
	}

	// Step 2: Verify chart can be loaded
	logger.Log.Debugf("Loading chart: %s", chartPath)
	chartObj, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("failed to load chart: %w", err)
	}
	logger.Log.Debugf("Chart loaded: %s-%s", chartObj.Metadata.Name, chartObj.Metadata.Version)

	// Step 3: Initialize Kubernetes client
	kubeClient, err := initKubeClient(DefaultKubeconfigPath)
	if err != nil {
		return fmt.Errorf("failed to initialize kubernetes client: %w", err)
	}

	// Step 4: Create namespace
	namespace := DefaultNamespace
	logger.Log.Debugf("Ensuring namespace exists: %s", namespace)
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

	recovery, err := recoverNFSProvisionerInstallState(
		context.Background(),
		kubernetesProvisionerReader{client: kubeClient},
		namespace,
		nfsServerIP,
		sharePath,
	)
	if err != nil {
		return fmt.Errorf("failed to recover NFS provisioner install state: %w", err)
	}
	logProvisionerRecovery(recovery)

	// Step 6: Create Helm client and install
	logger.Log.Info("Installing NFS provisioner Helm release...")
	helmClient, err := rainbond.NewHelmClient(DefaultKubeconfigPath, namespace)
	if err != nil {
		return fmt.Errorf("failed to create helm client: %w", err)
	}

	// Install or upgrade the chart
	// Increased timeout to 20 minutes to allow for slow image pulls
	timeout := 20 * time.Minute
	logger.Log.Debugf("Installing with timeout: %v", timeout)

	rel, err := helmClient.InstallOrUpgrade(
		DefaultReleaseName,
		chartPath,
		values,
		false, // wait in ROI so we can report Kubernetes events while pods start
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

	logger.Log.Infof("✓ NFS provisioner Helm release deployed (release: %s, status: %s)", rel.Name, rel.Info.Status.String())

	if err := waitForProvisionerReady(context.Background(), kubeClient, namespace, timeout, 10*time.Second); err != nil {
		return fmt.Errorf("NFS provisioner deployment not ready: %w\n\n"+
			"To debug further, run:\n"+
			"  kubectl get pods -n %s -l app=nfs-subdir-external-provisioner -o wide\n"+
			"  kubectl describe pod -l app=nfs-subdir-external-provisioner -n %s\n"+
			"  kubectl logs -l app=nfs-subdir-external-provisioner -n %s\n",
			err, namespace, namespace, namespace)
	}

	logger.Log.Infof("✓ NFS provisioner deployed (release: %s, storageClass: %s)", rel.Name, storageClassName)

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
		logger.Log.Debugf("Namespace %s already exists", namespace)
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

	logger.Log.Debugf("Namespace %s created", namespace)
	return nil
}

func getProvisionerStatus(ctx context.Context, kubeClient kubernetes.Interface, namespace string) (*ProvisionerStatus, error) {
	return readProvisionerStatus(ctx, kubernetesProvisionerReader{client: kubeClient}, namespace)
}

type provisionerRecoveryClient interface {
	GetPersistentVolume(ctx context.Context, name string) (*corev1.PersistentVolume, error)
	DeletePersistentVolume(ctx context.Context, name string) error
	GetPersistentVolumeClaim(ctx context.Context, namespace, name string) (*corev1.PersistentVolumeClaim, error)
	DeletePersistentVolumeClaim(ctx context.Context, namespace, name string) error
	ListPods(ctx context.Context, namespace, selector string) ([]corev1.Pod, error)
	DeletePod(ctx context.Context, namespace, name string) error
	ListEvents(ctx context.Context, namespace string) ([]corev1.Event, error)
}

type provisionerRecoveryResult struct {
	DeletedPods     int
	DeletedRootPV   bool
	DeletedRootPVC  bool
	ReapplyRequired bool
}

func recoverNFSProvisionerInstallState(ctx context.Context, client provisionerRecoveryClient, namespace, expectedServer, expectedPath string) (provisionerRecoveryResult, error) {
	result := provisionerRecoveryResult{}

	rootPVStale, err := provisionerRootPVStale(ctx, client, expectedServer, expectedPath)
	if err != nil {
		return result, err
	}

	pods, events, err := readProvisionerPodsAndEvents(ctx, client, namespace)
	if err != nil {
		return result, err
	}

	podStatuses := buildProvisionerPodStatuses(pods, events)
	if rootPVStale || hasRecoverableProvisionerMountFailure(podStatuses) {
		deletedPods, err := deleteProvisionerPods(ctx, client, namespace, podStatuses, rootPVStale)
		if err != nil {
			return result, err
		}
		result.DeletedPods = deletedPods
	}

	if rootPVStale {
		deletedPVC, err := deleteProvisionerRootPVC(ctx, client, namespace)
		if err != nil {
			return result, err
		}
		deletedPV, err := deleteProvisionerRootPV(ctx, client)
		if err != nil {
			return result, err
		}
		result.DeletedRootPVC = deletedPVC
		result.DeletedRootPV = deletedPV
		result.ReapplyRequired = true
		if deletedPVC || deletedPV {
			if err := waitForProvisionerRootVolumeDeleted(ctx, client, namespace, provisionerRecoveryDeleteTimeout, provisionerRecoveryDeleteInterval); err != nil {
				return result, err
			}
		}
	}

	return result, nil
}

func provisionerRootPVStale(ctx context.Context, client provisionerRecoveryClient, expectedServer, expectedPath string) (bool, error) {
	pv, err := client.GetPersistentVolume(ctx, provisionerRootPVName)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to get NFS provisioner root PV %s: %w", provisionerRootPVName, err)
	}
	if pv.Spec.NFS == nil {
		return true, nil
	}
	return pv.Spec.NFS.Server != expectedServer || pv.Spec.NFS.Path != expectedPath, nil
}

func readProvisionerPodsAndEvents(ctx context.Context, client provisionerRecoveryClient, namespace string) ([]corev1.Pod, []corev1.Event, error) {
	pods, err := client.ListPods(ctx, namespace, provisionerLabelSelector)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list NFS provisioner pods for recovery: %w", err)
	}
	events, err := client.ListEvents(ctx, namespace)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list NFS provisioner events for recovery: %w", err)
	}
	return pods, events, nil
}

func buildProvisionerPodStatuses(pods []corev1.Pod, events []corev1.Event) []ProvisionerPodStatus {
	eventsByPod := latestEventsByPod(events)
	statuses := make([]ProvisionerPodStatus, 0, len(pods))
	for _, pod := range pods {
		statuses = append(statuses, buildProvisionerPodStatus(pod, eventsByPod[pod.Name]))
	}
	return statuses
}

func hasRecoverableProvisionerMountFailure(pods []ProvisionerPodStatus) bool {
	for _, pod := range pods {
		if pod.Ready {
			continue
		}
		if pod.Reason == "FailedMount" {
			return true
		}
		if hasProvisionerAccessDeniedEvent([]ProvisionerPodStatus{pod}) {
			return true
		}
	}
	return false
}

func deleteProvisionerPods(ctx context.Context, client provisionerRecoveryClient, namespace string, pods []ProvisionerPodStatus, includeReady bool) (int, error) {
	deleted := 0
	for _, pod := range pods {
		if pod.Name == "" || (pod.Ready && !includeReady) {
			continue
		}
		if err := client.DeletePod(ctx, namespace, pod.Name); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return deleted, fmt.Errorf("failed to delete NFS provisioner pod %s: %w", pod.Name, err)
		}
		deleted++
	}
	return deleted, nil
}

func deleteProvisionerRootPVC(ctx context.Context, client provisionerRecoveryClient, namespace string) (bool, error) {
	if _, err := client.GetPersistentVolumeClaim(ctx, namespace, provisionerRootPVCName); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to get NFS provisioner root PVC %s/%s: %w", namespace, provisionerRootPVCName, err)
	}
	if err := client.DeletePersistentVolumeClaim(ctx, namespace, provisionerRootPVCName); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to delete NFS provisioner root PVC %s/%s: %w", namespace, provisionerRootPVCName, err)
	}
	return true, nil
}

func deleteProvisionerRootPV(ctx context.Context, client provisionerRecoveryClient) (bool, error) {
	if err := client.DeletePersistentVolume(ctx, provisionerRootPVName); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to delete NFS provisioner root PV %s: %w", provisionerRootPVName, err)
	}
	return true, nil
}

func waitForProvisionerRootVolumeDeleted(ctx context.Context, client provisionerRecoveryClient, namespace string, timeout, interval time.Duration) error {
	if interval <= 0 {
		interval = time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		pvcGone, err := provisionerRootPVCGone(ctx, client, namespace)
		if err != nil {
			return err
		}
		pvGone, err := provisionerRootPVGone(ctx, client)
		if err != nil {
			return err
		}
		if pvcGone && pvGone {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for NFS provisioner root PV/PVC deletion")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func provisionerRootPVCGone(ctx context.Context, client provisionerRecoveryClient, namespace string) (bool, error) {
	if _, err := client.GetPersistentVolumeClaim(ctx, namespace, provisionerRootPVCName); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("failed to check NFS provisioner root PVC %s/%s deletion: %w", namespace, provisionerRootPVCName, err)
	}
	return false, nil
}

func provisionerRootPVGone(ctx context.Context, client provisionerRecoveryClient) (bool, error) {
	if _, err := client.GetPersistentVolume(ctx, provisionerRootPVName); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("failed to check NFS provisioner root PV %s deletion: %w", provisionerRootPVName, err)
	}
	return false, nil
}

func logProvisionerRecovery(result provisionerRecoveryResult) {
	if result.DeletedPods == 0 && !result.DeletedRootPV && !result.DeletedRootPVC {
		return
	}
	logger.Log.Infof(
		"Recovered NFS provisioner install state (deletedPods=%d, deletedRootPVC=%t, deletedRootPV=%t)",
		result.DeletedPods,
		result.DeletedRootPVC,
		result.DeletedRootPV,
	)
}

func waitForProvisionerReady(ctx context.Context, kubeClient kubernetes.Interface, namespace string, timeout, interval time.Duration) error {
	return waitForProvisionerReadyWithReporter(
		ctx,
		kubernetesProvisionerReader{client: kubeClient},
		namespace,
		timeout,
		interval,
		func(msg string) {
			fmt.Println("  " + msg)
		},
	)
}

func waitForProvisionerReadyWithReporter(ctx context.Context, reader provisionerReader, namespace string, timeout, interval time.Duration, report func(string)) error {
	reporter := logger.NewEventReporter("[InstallNFSProvisioner] Install NFS provisioner", report)
	if interval <= 0 {
		interval = 10 * time.Second
	}
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		status, err := readProvisionerStatus(ctx, reader, namespace)
		if err != nil {
			reporter.Update("provisioner", []string{
				fmt.Sprintf("message: [%s] waiting for NFS provisioner resources to appear", namespace),
			})
			logger.Log.Debugf("Get NFS provisioner status: %v", err)
		} else if status.Ready {
			reporter.Success(fmt.Sprintf("success: [%s] NFS provisioner is ready", namespace))
			return nil
		} else {
			reporter.Update("provisioner", renderProvisionerWaitLines(status))
		}

		select {
		case <-ctx.Done():
			reporter.Failure(fmt.Sprintf("failed: [%s] Install NFS provisioner interrupted", namespace))
			return ctx.Err()
		case <-time.After(interval):
		}
	}

	reporter.Failure(fmt.Sprintf("failed: [%s] Install NFS provisioner timed out", namespace))
	return fmt.Errorf("timeout waiting for NFS provisioner to be ready")
}

func readProvisionerStatus(ctx context.Context, reader provisionerReader, namespace string) (*ProvisionerStatus, error) {
	status := &ProvisionerStatus{
		Namespace:        namespace,
		ExpectedReplicas: 1,
	}

	deployments, err := reader.ListDeployments(ctx, namespace, provisionerLabelSelector)
	if err != nil {
		return nil, fmt.Errorf("failed to list NFS provisioner deployments: %w", err)
	}
	if len(deployments) > 0 {
		status.ExpectedReplicas = 0
		for _, deploy := range deployments {
			status.ReadyReplicas += deploy.Status.ReadyReplicas
			if deploy.Spec.Replicas != nil {
				status.ExpectedReplicas += *deploy.Spec.Replicas
				continue
			}
			if deploy.Status.Replicas > 0 {
				status.ExpectedReplicas += deploy.Status.Replicas
				continue
			}
			status.ExpectedReplicas++
		}
	}

	pods, err := reader.ListPods(ctx, namespace, provisionerLabelSelector)
	if err != nil {
		return nil, fmt.Errorf("failed to list NFS provisioner pods: %w", err)
	}
	events, err := reader.ListEvents(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("failed to list NFS provisioner events: %w", err)
	}

	eventsByPod := latestEventsByPod(events)
	readyPods := int32(0)
	for _, pod := range pods {
		podStatus := buildProvisionerPodStatus(pod, eventsByPod[pod.Name])
		if podStatus.Ready {
			readyPods++
		}
		status.Pods = append(status.Pods, podStatus)
	}
	if len(deployments) == 0 {
		status.ReadyReplicas = readyPods
	}
	status.Ready = status.ExpectedReplicas > 0 && status.ReadyReplicas >= status.ExpectedReplicas
	return status, nil
}

func buildProvisionerPodStatus(pod corev1.Pod, event *corev1.Event) ProvisionerPodStatus {
	status := ProvisionerPodStatus{
		Name:   pod.Name,
		Node:   pod.Spec.NodeName,
		Status: string(pod.Status.Phase),
		Reason: provisionerPodReason(pod),
	}

	readyContainers := 0
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Ready {
			readyContainers++
		}
	}
	if len(pod.Status.ContainerStatuses) > 0 && readyContainers == len(pod.Status.ContainerStatuses) && pod.Status.Phase == corev1.PodRunning {
		status.Ready = true
	}

	if event != nil {
		if event.Reason != "" {
			status.Reason = event.Reason
		}
		status.Message = event.Message
	}

	return status
}

func provisionerPodReason(pod corev1.Pod) string {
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

func latestEventsByPod(events []corev1.Event) map[string]*corev1.Event {
	latest := make(map[string]*corev1.Event)
	for i := range events {
		event := &events[i]
		if event.InvolvedObject.Kind != "Pod" || event.InvolvedObject.Name == "" {
			continue
		}
		if current, ok := latest[event.InvolvedObject.Name]; ok && !eventIsAfter(event, current) {
			continue
		}
		latest[event.InvolvedObject.Name] = event
	}
	return latest
}

func eventIsAfter(a, b *corev1.Event) bool {
	aTime := eventTime(a)
	bTime := eventTime(b)
	return aTime.After(bTime)
}

func eventTime(event *corev1.Event) time.Time {
	if event == nil {
		return time.Time{}
	}
	if !event.EventTime.IsZero() {
		return event.EventTime.Time
	}
	if !event.LastTimestamp.IsZero() {
		return event.LastTimestamp.Time
	}
	return event.FirstTimestamp.Time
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
