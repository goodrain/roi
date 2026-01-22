package sourcebuild

import (
	"context"
	"fmt"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	// Namespace for Rainbond components
	rbdNamespace = "rbd-system"

	// Resource proxy deployment name
	resourceProxyName = "rbd-resource-proxy"
)

// Deployer handles deployment of source build components
type Deployer struct {
	kubeconfigPath string
	clientset      *kubernetes.Clientset
	dynamicClient  dynamic.Interface
}

// NewDeployer creates a new deployer
func NewDeployer(kubeconfigPath string) *Deployer {
	return &Deployer{
		kubeconfigPath: kubeconfigPath,
	}
}

// getClients returns the kubernetes clients, creating them if necessary
func (d *Deployer) getClients() (*kubernetes.Clientset, dynamic.Interface, error) {
	if d.clientset != nil && d.dynamicClient != nil {
		return d.clientset, d.dynamicClient, nil
	}

	config, err := clientcmd.BuildConfigFromFlags("", d.kubeconfigPath)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create clientset: %w", err)
	}

	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	d.clientset = clientset
	d.dynamicClient = dynamicClient
	return clientset, dynamicClient, nil
}

// DeployResourceProxy deploys the rbd-resource-proxy deployment and service
func (d *Deployer) DeployResourceProxy(chaosNodeNames []string) error {
	clientset, _, err := d.getClients()
	if err != nil {
		return err
	}

	ctx := context.Background()

	// Create deployment with node affinity for chaos nodes
	deployment := d.buildResourceProxyDeployment(chaosNodeNames)
	_, err = clientset.AppsV1().Deployments(rbdNamespace).Create(ctx, deployment, metav1.CreateOptions{})
	if err != nil {
		if errors.IsAlreadyExists(err) {
			logger.Log.Info("  Deployment already exists, updating...")
			_, err = clientset.AppsV1().Deployments(rbdNamespace).Update(ctx, deployment, metav1.UpdateOptions{})
			if err != nil {
				return fmt.Errorf("failed to update deployment: %w", err)
			}
		} else {
			return fmt.Errorf("failed to create deployment: %w", err)
		}
	}
	logger.Log.Info("  ✓ Deployment created")

	// Create service (ClusterIP)
	service := d.buildResourceProxyService()
	_, err = clientset.CoreV1().Services(rbdNamespace).Create(ctx, service, metav1.CreateOptions{})
	if err != nil {
		if errors.IsAlreadyExists(err) {
			logger.Log.Info("  Service already exists")
		} else {
			return fmt.Errorf("failed to create service: %w", err)
		}
	} else {
		logger.Log.Info("  ✓ Service created")
	}

	// Wait for deployment to be ready
	logger.Log.Info("  Waiting for deployment to be ready...")
	if err := d.waitForDeployment(ctx, resourceProxyName, 2*time.Minute); err != nil {
		return fmt.Errorf("deployment not ready: %w", err)
	}

	logger.Log.Infof("  ✓ Service ready (%s.%s.svc.cluster.local)", resourceProxyName, rbdNamespace)
	return nil
}

// buildResourceProxyDeployment creates the deployment spec with node affinity for chaos nodes
func (d *Deployer) buildResourceProxyDeployment(chaosNodeNames []string) *appsv1.Deployment {
	labels := map[string]string{
		"name": resourceProxyName,
	}

	replicas := int32(1)

	// Use the original image from the imported tar (not pushed to goodrain.me)
	image := packages.GetResourceProxyImage()

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      resourceProxyName,
			Namespace: rbdNamespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Name:   resourceProxyName,
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:            resourceProxyName,
							Image:           image,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: 80,
									Protocol:      corev1.ProtocolTCP,
								},
							},
						},
					},
				},
			},
		},
	}

	// Add node affinity to schedule on chaos nodes
	if len(chaosNodeNames) > 0 {
		deployment.Spec.Template.Spec.Affinity = &corev1.Affinity{
			NodeAffinity: &corev1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{
							MatchExpressions: []corev1.NodeSelectorRequirement{
								{
									Key:      "kubernetes.io/hostname",
									Operator: corev1.NodeSelectorOpIn,
									Values:   chaosNodeNames,
								},
							},
						},
					},
				},
			},
		}
	}

	return deployment
}

// buildResourceProxyService creates the service spec (ClusterIP)
func (d *Deployer) buildResourceProxyService() *corev1.Service {
	labels := map[string]string{
		"name": resourceProxyName,
	}

	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      resourceProxyName,
			Namespace: rbdNamespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: labels,
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       80,
					TargetPort: intstr.FromInt(80),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
}

// waitForDeployment waits for a deployment to be ready
func (d *Deployer) waitForDeployment(ctx context.Context, name string, timeout time.Duration) error {
	clientset, _, err := d.getClients()
	if err != nil {
		return err
	}

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		deployment, err := clientset.AppsV1().Deployments(rbdNamespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}

		if deployment.Status.ReadyReplicas >= 1 {
			return nil
		}

		time.Sleep(5 * time.Second)
	}

	return fmt.Errorf("timeout waiting for deployment %s", name)
}

// ConfigureAPISIX configures the APISIX routes for source build
func (d *Deployer) ConfigureAPISIX() error {
	_, dynamicClient, err := d.getClients()
	if err != nil {
		return err
	}

	ctx := context.Background()

	// Patch ApisixRoute lang-proxy to use the service directly
	// Remove upstreams reference (buildpack-upstream is managed by rainbond-operator)
	if err := d.patchApisixRoute(ctx, dynamicClient); err != nil {
		return fmt.Errorf("failed to patch ApisixRoute: %w", err)
	}
	logger.Log.Info("  ✓ lang-proxy route configured")

	return nil
}

// patchApisixRoute patches the lang-proxy ApisixRoute
func (d *Deployer) patchApisixRoute(ctx context.Context, dynamicClient dynamic.Interface) error {
	gvr := schema.GroupVersionResource{
		Group:    "apisix.apache.org",
		Version:  "v2",
		Resource: "apisixroutes",
	}

	// Get current resource
	current, err := dynamicClient.Resource(gvr).Namespace(rbdNamespace).Get(ctx, "lang-proxy", metav1.GetOptions{})
	if err != nil {
		if errors.IsNotFound(err) {
			logger.Log.Warn("  ApisixRoute lang-proxy not found, skipping...")
			return nil
		}
		return err
	}

	// Get spec.http array
	spec, found, err := unstructured.NestedMap(current.Object, "spec")
	if err != nil || !found {
		return fmt.Errorf("failed to get spec from ApisixRoute")
	}

	httpRoutes, found, err := unstructured.NestedSlice(spec, "http")
	if err != nil || !found || len(httpRoutes) == 0 {
		return fmt.Errorf("failed to get spec.http from ApisixRoute")
	}

	// Update the first http route's backends to use the service
	firstRoute, ok := httpRoutes[0].(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid http route format")
	}

	// Set backends to use Kubernetes service directly
	backends := []interface{}{
		map[string]interface{}{
			"serviceName": resourceProxyName,
			"servicePort": int64(80),
		},
	}
	firstRoute["backends"] = backends

	// Remove upstreams (conflicts with backends, and buildpack-upstream has no matching service)
	delete(firstRoute, "upstreams")

	// Remove plugins if any (we don't need proxy-rewrite anymore)
	delete(firstRoute, "plugins")

	httpRoutes[0] = firstRoute

	// Update the resource
	if err := unstructured.SetNestedSlice(current.Object, httpRoutes, "spec", "http"); err != nil {
		return fmt.Errorf("failed to set spec.http: %w", err)
	}

	_, err = dynamicClient.Resource(gvr).Namespace(rbdNamespace).Update(ctx, current, metav1.UpdateOptions{})
	return err
}

// CheckResourceProxyExists checks if rbd-resource-proxy is already deployed
func (d *Deployer) CheckResourceProxyExists() (bool, error) {
	clientset, _, err := d.getClients()
	if err != nil {
		return false, err
	}

	ctx := context.Background()
	_, err = clientset.AppsV1().Deployments(rbdNamespace).Get(ctx, resourceProxyName, metav1.GetOptions{})
	if err != nil {
		if errors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}
