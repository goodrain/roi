package recover

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	defaultSSHUser     = "root"
	defaultSSHPassword = "changeme"
	kubeSystemNS       = "kube-system"
	rbdSystemNS        = "rbd-system"
)

// Options controls how a live cluster is converted into a cluster.yaml draft.
type Options struct {
	SSHUser string
}

// Result contains the recovered cluster configuration and non-fatal warnings.
type Result struct {
	Cluster  *v1alpha1.Cluster
	Warnings []string
}

// BuildCluster inspects the live Kubernetes cluster and builds a cluster.yaml draft.
func BuildCluster(ctx context.Context, client kubernetes.Interface, opts Options) (*Result, error) {
	if client == nil {
		return nil, fmt.Errorf("kubernetes client is nil")
	}

	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list Kubernetes nodes: %w", err)
	}
	if len(nodes.Items) == 0 {
		return nil, fmt.Errorf("no Kubernetes nodes found")
	}

	sshUser := strings.TrimSpace(opts.SSHUser)
	if sshUser == "" {
		sshUser = defaultSSHUser
	}

	sort.Slice(nodes.Items, func(i, j int) bool {
		return nodes.Items[i].Name < nodes.Items[j].Name
	})

	cluster := &v1alpha1.Cluster{
		Hosts:    make([]v1alpha1.HostConfig, 0, len(nodes.Items)),
		Rainbond: v1alpha1.RainbondConfig{},
	}
	warnings := []string{
		"hosts[].password was set to changeme because SSH credentials cannot be recovered from Kubernetes",
		"roleGroups.etcd was inferred from control-plane nodes; review it before changing cluster topology",
	}

	for _, node := range nodes.Items {
		address := nodeAddress(node, corev1.NodeInternalIP)
		if address == "" {
			address = nodeAddress(node, corev1.NodeExternalIP)
		}
		if address == "" {
			warnings = append(warnings, fmt.Sprintf("node %s has no InternalIP or ExternalIP", node.Name))
		}

		cluster.Hosts = append(cluster.Hosts, v1alpha1.HostConfig{
			Name:            node.Name,
			Address:         address,
			InternalAddress: address,
			User:            sshUser,
			Password:        defaultSSHPassword,
			Port:            22,
		})

		if isControlPlaneNode(node) {
			cluster.RoleGroups.Master = append(cluster.RoleGroups.Master, node.Name)
			cluster.RoleGroups.Etcd = append(cluster.RoleGroups.Etcd, node.Name)
		}

		if isWorkerNode(node) {
			cluster.RoleGroups.Worker = append(cluster.RoleGroups.Worker, node.Name)
		}
	}

	if err := recoverNFS(ctx, client, cluster); err != nil {
		warnings = append(warnings, err.Error())
	}
	if err := recoverDefaultStorageClass(ctx, client, cluster); err != nil {
		warnings = append(warnings, err.Error())
	}
	rainbondVersionRecovered, err := recoverRainbondMetadata(ctx, client, cluster)
	if err != nil {
		warnings = append(warnings, err.Error())
	}

	cluster.AutoInfer()
	cluster.ApplyDefaults()
	if !rainbondVersionRecovered {
		warnings = append(warnings, fmt.Sprintf("rainbond.version was not recovered from live cluster; using ROI default %s", cluster.Rainbond.Version))
	}

	return &Result{Cluster: cluster, Warnings: warnings}, nil
}

func nodeAddress(node corev1.Node, addressType corev1.NodeAddressType) string {
	for _, address := range node.Status.Addresses {
		if address.Type == addressType && strings.TrimSpace(address.Address) != "" {
			return strings.TrimSpace(address.Address)
		}
	}
	return ""
}

func isControlPlaneNode(node corev1.Node) bool {
	_, hasControlPlane := node.Labels["node-role.kubernetes.io/control-plane"]
	_, hasMaster := node.Labels["node-role.kubernetes.io/master"]
	return hasControlPlane || hasMaster
}

func isWorkerNode(node corev1.Node) bool {
	_, hasWorker := node.Labels["node-role.kubernetes.io/worker"]
	return hasWorker || !isControlPlaneNode(node)
}

func recoverNFS(ctx context.Context, client kubernetes.Interface, cluster *v1alpha1.Cluster) error {
	deployments, err := client.AppsV1().Deployments(kubeSystemNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to inspect NFS provisioner deployment: %w", err)
	}

	for _, deployment := range deployments.Items {
		if deployment.Name != "nfs-subdir-external-provisioner" {
			continue
		}
		env := deploymentEnv(deployment)
		server := strings.TrimSpace(env["NFS_SERVER"])
		path := strings.TrimSpace(env["NFS_PATH"])
		if server == "" || path == "" {
			return fmt.Errorf("NFS provisioner was found but NFS_SERVER or NFS_PATH is empty")
		}

		cluster.Storage.NFS.Enabled = true
		cluster.Storage.NFS.SharePath = path
		cluster.Storage.NFS.StorageClass.Enabled = true
		if hostName := findHostNameByAddress(cluster, server); hostName != "" {
			cluster.RoleGroups.NFSServer = []string{hostName}
			cluster.Storage.NFS.Server = ""
		} else {
			cluster.RoleGroups.NFSServer = nil
			cluster.Storage.NFS.Server = server
		}
		return nil
	}

	return nil
}

func recoverDefaultStorageClass(ctx context.Context, client kubernetes.Interface, cluster *v1alpha1.Cluster) error {
	if cluster.Storage.NFS.Enabled {
		return nil
	}

	storageClasses, err := client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to inspect StorageClasses: %w", err)
	}

	sort.Slice(storageClasses.Items, func(i, j int) bool {
		return storageClasses.Items[i].Name < storageClasses.Items[j].Name
	})
	for _, storageClass := range storageClasses.Items {
		if !isDefaultStorageClass(storageClass.Annotations) {
			continue
		}
		cluster.Storage.ExistingStorageClass.Enabled = true
		cluster.Storage.ExistingStorageClass.Name = storageClass.Name
		return nil
	}

	return nil
}

func recoverRainbondMetadata(ctx context.Context, client kubernetes.Interface, cluster *v1alpha1.Cluster) (bool, error) {
	deployments, err := client.AppsV1().Deployments(rbdSystemNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("failed to inspect Rainbond deployments: %w", err)
	}
	for _, deployment := range deployments.Items {
		if deployment.Name != "rainbond-operator" {
			continue
		}
		env := deploymentEnv(deployment)
		if enterpriseID := strings.TrimSpace(env["ENTERPRISE_ID"]); enterpriseID != "" {
			cluster.ROI.EnterpriseID = enterpriseID
		}
		break
	}

	pods, err := client.CoreV1().Pods(rbdSystemNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("failed to inspect Rainbond pods: %w", err)
	}
	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			if version := rainbondVersionFromImage(container.Image); version != "" {
				cluster.Rainbond.Version = version
				return true, nil
			}
		}
	}

	return false, nil
}

func deploymentEnv(deployment appsv1.Deployment) map[string]string {
	env := make(map[string]string)
	for _, container := range deployment.Spec.Template.Spec.Containers {
		for _, item := range container.Env {
			env[item.Name] = item.Value
		}
	}
	return env
}

func findHostNameByAddress(cluster *v1alpha1.Cluster, address string) string {
	address = strings.TrimSpace(address)
	for _, host := range cluster.Hosts {
		if host.Address == address || host.InternalAddress == address {
			return host.Name
		}
	}
	return ""
}

func isDefaultStorageClass(annotations map[string]string) bool {
	return strings.EqualFold(annotations["storageclass.kubernetes.io/is-default-class"], "true") ||
		strings.EqualFold(annotations["storageclass.beta.kubernetes.io/is-default-class"], "true")
}

func rainbondVersionFromImage(image string) string {
	if !strings.Contains(image, "/rbd-") && !strings.Contains(image, "/rainbond") {
		return ""
	}

	slash := strings.LastIndex(image, "/")
	colon := strings.LastIndex(image, ":")
	if colon <= slash || colon == len(image)-1 {
		return ""
	}

	tag := image[colon+1:]
	if !strings.HasPrefix(tag, "v") {
		return ""
	}
	return tag
}
