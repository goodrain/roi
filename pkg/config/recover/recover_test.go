package recover

import (
	"context"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildClusterRecoversHostsAndBasicRolesFromNodes(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
		node("worker1", "10.0.0.11", nil),
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if len(result.Cluster.Hosts) != 2 {
		t.Fatalf("hosts = %d, want 2", len(result.Cluster.Hosts))
	}

	master := findHost(t, result, "master1")
	if master.Address != "10.0.0.10" || master.InternalAddress != "10.0.0.10" {
		t.Fatalf("master addresses = %q/%q, want 10.0.0.10", master.Address, master.InternalAddress)
	}
	if master.User != "root" {
		t.Fatalf("master user = %q, want root", master.User)
	}
	if master.Password != "changeme" {
		t.Fatalf("master password = %q, want changeme", master.Password)
	}

	worker := findHost(t, result, "worker1")
	if worker.Address != "10.0.0.11" || worker.InternalAddress != "10.0.0.11" {
		t.Fatalf("worker addresses = %q/%q, want 10.0.0.11", worker.Address, worker.InternalAddress)
	}

	assertStringSlice(t, result.Cluster.RoleGroups.Master, []string{"master1"})
	assertStringSlice(t, result.Cluster.RoleGroups.Etcd, []string{"master1"})
	assertStringSlice(t, result.Cluster.RoleGroups.Worker, []string{"worker1"})
	assertStringSlice(t, result.Cluster.RoleGroups.RbdGateway, []string{"master1"})
	assertStringSlice(t, result.Cluster.RoleGroups.RbdChaos, []string{"worker1"})
}

func TestBuildClusterKeepsWorkerRoleOnMixedControlPlaneNode(t *testing.T) {
	client := testReader(
		node("server1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
			"node-role.kubernetes.io/worker":        "true",
		}),
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	assertStringSlice(t, result.Cluster.RoleGroups.Master, []string{"server1"})
	assertStringSlice(t, result.Cluster.RoleGroups.Etcd, []string{"server1"})
	assertStringSlice(t, result.Cluster.RoleGroups.Worker, []string{"server1"})
}

func TestBuildClusterRecoversInternalNFSFromProvisionerDeployment(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
		node("worker1", "10.0.0.11", nil),
		deploymentWithEnv("kube-system", "nfs-subdir-external-provisioner", map[string]string{
			"NFS_SERVER": "10.0.0.11",
			"NFS_PATH":   "/nfs-data/k8s",
		}),
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if !result.Cluster.Storage.NFS.Enabled {
		t.Fatal("storage.nfs.enabled = false, want true")
	}
	if result.Cluster.Storage.NFS.SharePath != "/nfs-data/k8s" {
		t.Fatalf("storage.nfs.sharePath = %q, want /nfs-data/k8s", result.Cluster.Storage.NFS.SharePath)
	}
	if result.Cluster.Storage.NFS.Server != "" {
		t.Fatalf("storage.nfs.server = %q, want empty for internal NFS", result.Cluster.Storage.NFS.Server)
	}
	if !result.Cluster.Storage.NFS.StorageClass.Enabled {
		t.Fatal("storage.nfs.storageClass.enabled = false, want true")
	}
	assertStringSlice(t, result.Cluster.RoleGroups.NFSServer, []string{"worker1"})
}

func TestBuildClusterRecoversExternalNFSFromProvisionerDeployment(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
		deploymentWithEnv("kube-system", "nfs-subdir-external-provisioner", map[string]string{
			"NFS_SERVER": "10.0.0.99",
			"NFS_PATH":   "/exports/rainbond",
		}),
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if result.Cluster.Storage.NFS.Server != "10.0.0.99" {
		t.Fatalf("storage.nfs.server = %q, want 10.0.0.99", result.Cluster.Storage.NFS.Server)
	}
	if len(result.Cluster.RoleGroups.NFSServer) != 0 {
		t.Fatalf("roleGroups.nfs-server = %v, want empty for external NFS", result.Cluster.RoleGroups.NFSServer)
	}
}

func TestBuildClusterUsesDefaultStorageClassWhenNFSIsAbsent(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
		&storagev1.StorageClass{
			ObjectMeta: metav1.ObjectMeta{
				Name: "managed-nfs-client",
				Annotations: map[string]string{
					"storageclass.kubernetes.io/is-default-class": "true",
				},
			},
		},
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if !result.Cluster.Storage.ExistingStorageClass.Enabled {
		t.Fatal("storage.existingStorageClass.enabled = false, want true")
	}
	if result.Cluster.Storage.ExistingStorageClass.Name != "managed-nfs-client" {
		t.Fatalf("storage.existingStorageClass.name = %q, want managed-nfs-client", result.Cluster.Storage.ExistingStorageClass.Name)
	}
	if result.Cluster.Storage.NFS.Enabled {
		t.Fatal("storage.nfs.enabled = true, want false")
	}
}

func TestBuildClusterWarnsWhenNodeAddressIsMissing(t *testing.T) {
	client := testReader(
		&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "isolated",
				Labels: map[string]string{
					"node-role.kubernetes.io/control-plane": "true",
				},
			},
		},
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if !hasWarning(result.Warnings, "node isolated has no InternalIP or ExternalIP") {
		t.Fatalf("warnings = %v, want missing address warning", result.Warnings)
	}
}

func TestBuildClusterWarnsWhenRainbondVersionFallsBackToDefault(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if result.Cluster.Rainbond.Version == "" {
		t.Fatal("rainbond.version = empty, want fallback default")
	}
	if !hasWarning(result.Warnings, "rainbond.version was not recovered from live cluster; using ROI default "+result.Cluster.Rainbond.Version) {
		t.Fatalf("warnings = %v, want Rainbond version fallback warning", result.Warnings)
	}
}

func TestBuildClusterRecoversRainbondEnterpriseIDAndVersion(t *testing.T) {
	client := testReader(
		node("master1", "10.0.0.10", map[string]string{
			"node-role.kubernetes.io/control-plane": "true",
		}),
		deploymentWithEnv("rbd-system", "rainbond-operator", map[string]string{
			"ENTERPRISE_ID": "eid-existing",
		}),
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "rbd-api-abc",
				Namespace: "rbd-system",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					{Image: "registry.cn-hangzhou.aliyuncs.com/goodrain/rbd-api:" + version.RainbondVersion},
				},
			},
		},
	)

	result, err := BuildCluster(context.Background(), client, Options{SSHUser: "root"})
	if err != nil {
		t.Fatalf("BuildCluster() error = %v", err)
	}

	if result.Cluster.ROI.EnterpriseID != "eid-existing" {
		t.Fatalf("roi.enterpriseID = %q, want eid-existing", result.Cluster.ROI.EnterpriseID)
	}
	if result.Cluster.Rainbond.Version != version.RainbondVersion {
		t.Fatalf("rainbond.version = %q, want %s", result.Cluster.Rainbond.Version, version.RainbondVersion)
	}
}

func hasWarning(warnings []string, want string) bool {
	for _, warning := range warnings {
		if warning == want {
			return true
		}
	}
	return false
}

func node(name, internalIP string, labels map[string]string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: labels,
		},
		Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeInternalIP, Address: internalIP},
			},
		},
	}
}

func deploymentWithEnv(namespace, name string, env map[string]string) *appsv1.Deployment {
	envVars := make([]corev1.EnvVar, 0, len(env))
	for key, value := range env {
		envVars = append(envVars, corev1.EnvVar{Name: key, Value: value})
	}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  name,
							Image: "example.invalid/" + name + ":latest",
							Env:   envVars,
						},
					},
				},
			},
		},
	}
}

func findHost(t *testing.T, result *Result, name string) HostView {
	t.Helper()
	for _, host := range result.Cluster.Hosts {
		if host.Name == name {
			return HostView{
				Address:         host.Address,
				InternalAddress: host.InternalAddress,
				User:            host.User,
				Password:        host.Password,
			}
		}
	}
	t.Fatalf("host %q not found", name)
	return HostView{}
}

type HostView struct {
	Address         string
	InternalAddress string
	User            string
	Password        string
}

func assertStringSlice(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("slice = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("slice = %v, want %v", got, want)
		}
	}
}

type memoryReader struct {
	nodes          []corev1.Node
	deployments    map[string][]appsv1.Deployment
	storageClasses []storagev1.StorageClass
	pods           map[string][]corev1.Pod
}

func testReader(objects ...interface{}) Reader {
	reader := &memoryReader{
		deployments: make(map[string][]appsv1.Deployment),
		pods:        make(map[string][]corev1.Pod),
	}
	for _, object := range objects {
		switch value := object.(type) {
		case *corev1.Node:
			reader.nodes = append(reader.nodes, *value)
		case *appsv1.Deployment:
			reader.deployments[value.Namespace] = append(reader.deployments[value.Namespace], *value)
		case *storagev1.StorageClass:
			reader.storageClasses = append(reader.storageClasses, *value)
		case *corev1.Pod:
			reader.pods[value.Namespace] = append(reader.pods[value.Namespace], *value)
		}
	}
	return reader
}

func (r *memoryReader) ListNodes(context.Context) ([]corev1.Node, error) {
	return append([]corev1.Node(nil), r.nodes...), nil
}

func (r *memoryReader) ListDeployments(_ context.Context, namespace string) ([]appsv1.Deployment, error) {
	return append([]appsv1.Deployment(nil), r.deployments[namespace]...), nil
}

func (r *memoryReader) ListStorageClasses(context.Context) ([]storagev1.StorageClass, error) {
	return append([]storagev1.StorageClass(nil), r.storageClasses...), nil
}

func (r *memoryReader) ListPods(_ context.Context, namespace string) ([]corev1.Pod, error) {
	return append([]corev1.Pod(nil), r.pods[namespace]...), nil
}
