package nfs

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestReadProvisionerStatusIncludesFailedMountEvent(t *testing.T) {
	t.Parallel()

	replicas := int32(1)
	reader := stubProvisionerReader{
		deployments: []appsv1.Deployment{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      DefaultReleaseName,
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Spec: appsv1.DeploymentSpec{Replicas: &replicas},
				Status: appsv1.DeploymentStatus{
					Replicas:      1,
					ReadyReplicas: 0,
				},
			},
		},
		pods: []corev1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-abc",
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Spec: corev1.PodSpec{
					NodeName: "worker-2",
					Containers: []corev1.Container{
						{Name: ChartName, Image: "nfs"},
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
				},
			},
		},
		events: []corev1.Event{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-abc.1",
					Namespace: DefaultNamespace,
				},
				InvolvedObject: corev1.ObjectReference{
					Kind:      "Pod",
					Name:      "nfs-subdir-external-provisioner-abc",
					Namespace: DefaultNamespace,
				},
				Reason:         "FailedMount",
				Message:        "MountVolume.SetUp failed: mount.nfs: access denied by server while mounting 192.168.77.120:/fs/1000/nfs/rainbond-nfs",
				LastTimestamp:  metav1.Time{Time: time.Now()},
				FirstTimestamp: metav1.Time{Time: time.Now()},
			},
		},
	}

	status, err := readProvisionerStatus(context.Background(), reader, DefaultNamespace)
	if err != nil {
		t.Fatalf("readProvisionerStatus() error = %v, want nil", err)
	}

	lines := renderProvisionerWaitLines(status)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"waiting for NFS provisioner (0/1 ready): nfs-subdir-external-provisioner-abc@worker-2(FailedMount)",
		"recent event: nfs-subdir-external-provisioner-abc: MountVolume.SetUp failed: mount.nfs: access denied by server while mounting 192.168.77.120:/fs/1000/nfs/rainbond-nfs",
		"possible cause: NFS server denied the mount request",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}

func TestWaitForProvisionerReadyReportsBlockingEventBeforeTimeout(t *testing.T) {
	t.Parallel()

	reader := stubProvisionerReader{
		pods: []corev1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-abc",
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Spec: corev1.PodSpec{NodeName: "worker-2"},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
				},
			},
		},
		events: []corev1.Event{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-abc.1",
					Namespace: DefaultNamespace,
				},
				InvolvedObject: corev1.ObjectReference{
					Kind:      "Pod",
					Name:      "nfs-subdir-external-provisioner-abc",
					Namespace: DefaultNamespace,
				},
				Reason:        "FailedMount",
				Message:       "MountVolume.SetUp failed: mount.nfs: access denied by server while mounting 192.168.77.120:/fs/1000/nfs/rainbond-nfs",
				LastTimestamp: metav1.Time{Time: time.Now()},
			},
		},
	}
	var outputs []string

	err := waitForProvisionerReadyWithReporter(
		context.Background(),
		reader,
		DefaultNamespace,
		2*time.Millisecond,
		time.Millisecond,
		func(msg string) {
			outputs = append(outputs, msg)
		},
	)
	if err == nil {
		t.Fatal("waitForProvisionerReadyWithReporter() error = nil, want timeout")
	}
	if !strings.Contains(err.Error(), "timeout waiting for NFS provisioner to be ready") {
		t.Fatalf("error = %v, want timeout waiting for NFS provisioner to be ready", err)
	}

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[InstallNFSProvisioner] Install NFS provisioner",
		"waiting for NFS provisioner",
		"recent event: nfs-subdir-external-provisioner-abc: MountVolume.SetUp failed: mount.nfs: access denied by server",
		"failed: [kube-system] Install NFS provisioner timed out",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got outputs=%q, want substring %q", joined, want)
		}
	}
}

func TestRecoverNFSProvisionerInstallStateDeletesStaleRootVolumeAndFailedPod(t *testing.T) {
	t.Parallel()

	kubeClient := &stubProvisionerRecoveryClient{
		persistentVolumes: map[string]corev1.PersistentVolume{
			provisionerRootPVName: {
				ObjectMeta: metav1.ObjectMeta{
					Name: provisionerRootPVName,
					Labels: map[string]string{
						"nfs-subdir-external-provisioner": DefaultReleaseName,
					},
				},
				Spec: corev1.PersistentVolumeSpec{
					PersistentVolumeSource: corev1.PersistentVolumeSource{
						NFS: &corev1.NFSVolumeSource{
							Server: "172.16.0.10",
							Path:   "/old-path",
						},
					},
				},
			},
		},
		persistentVolumeClaims: map[string]corev1.PersistentVolumeClaim{
			DefaultNamespace + "/" + provisionerRootPVCName: {
				ObjectMeta: metav1.ObjectMeta{
					Name:      provisionerRootPVCName,
					Namespace: DefaultNamespace,
				},
			},
		},
		pods: map[string]corev1.Pod{
			DefaultNamespace + "/nfs-subdir-external-provisioner-failed": {
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-failed",
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Spec: corev1.PodSpec{NodeName: "worker-1"},
				Status: corev1.PodStatus{
					Phase: corev1.PodPending,
				},
			},
		},
		events: []corev1.Event{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-failed.1",
					Namespace: DefaultNamespace,
				},
				InvolvedObject: corev1.ObjectReference{
					Kind:      "Pod",
					Name:      "nfs-subdir-external-provisioner-failed",
					Namespace: DefaultNamespace,
				},
				Reason:        "FailedMount",
				Message:       "MountVolume.SetUp failed: mount.nfs: access denied by server while mounting 172.16.0.10:/old-path",
				LastTimestamp: metav1.Time{Time: time.Now()},
			},
		},
	}

	result, err := recoverNFSProvisionerInstallState(context.Background(), kubeClient, DefaultNamespace, "172.16.0.237", "/nfs-data/k8s")
	if err != nil {
		t.Fatalf("recoverNFSProvisionerInstallState() error = %v, want nil", err)
	}

	if !result.ReapplyRequired {
		t.Fatal("result.ReapplyRequired = false, want true for stale root PV")
	}
	if !result.DeletedRootPV || !result.DeletedRootPVC {
		t.Fatalf("deleted root volume = pv:%v pvc:%v, want both true", result.DeletedRootPV, result.DeletedRootPVC)
	}
	if result.DeletedPods != 1 {
		t.Fatalf("result.DeletedPods = %d, want 1", result.DeletedPods)
	}

	if _, ok := kubeClient.pods[DefaultNamespace+"/nfs-subdir-external-provisioner-failed"]; ok {
		t.Fatal("failed pod still exists")
	}
	if _, ok := kubeClient.persistentVolumeClaims[DefaultNamespace+"/"+provisionerRootPVCName]; ok {
		t.Fatal("root PVC still exists")
	}
	if _, ok := kubeClient.persistentVolumes[provisionerRootPVName]; ok {
		t.Fatal("root PV still exists")
	}
}

func TestRecoverNFSProvisionerInstallStatePreservesMatchingRootVolume(t *testing.T) {
	t.Parallel()

	kubeClient := &stubProvisionerRecoveryClient{
		persistentVolumes: map[string]corev1.PersistentVolume{
			provisionerRootPVName: {
				ObjectMeta: metav1.ObjectMeta{Name: provisionerRootPVName},
				Spec: corev1.PersistentVolumeSpec{
					PersistentVolumeSource: corev1.PersistentVolumeSource{
						NFS: &corev1.NFSVolumeSource{
							Server: "172.16.0.237",
							Path:   "/nfs-data/k8s",
						},
					},
				},
			},
		},
		persistentVolumeClaims: map[string]corev1.PersistentVolumeClaim{
			DefaultNamespace + "/" + provisionerRootPVCName: {
				ObjectMeta: metav1.ObjectMeta{
					Name:      provisionerRootPVCName,
					Namespace: DefaultNamespace,
				},
			},
		},
		pods: map[string]corev1.Pod{},
	}

	result, err := recoverNFSProvisionerInstallState(context.Background(), kubeClient, DefaultNamespace, "172.16.0.237", "/nfs-data/k8s")
	if err != nil {
		t.Fatalf("recoverNFSProvisionerInstallState() error = %v, want nil", err)
	}

	if result.ReapplyRequired || result.DeletedRootPV || result.DeletedRootPVC || result.DeletedPods != 0 {
		t.Fatalf("result = %+v, want no recovery actions", result)
	}
	if _, ok := kubeClient.persistentVolumes[provisionerRootPVName]; !ok {
		t.Fatal("root PV should be preserved")
	}
}

func TestRecoverNFSProvisionerInstallStateDeletesFailedPodWithMatchingRootVolume(t *testing.T) {
	t.Parallel()

	kubeClient := &stubProvisionerRecoveryClient{
		persistentVolumes: map[string]corev1.PersistentVolume{
			provisionerRootPVName: {
				ObjectMeta: metav1.ObjectMeta{Name: provisionerRootPVName},
				Spec: corev1.PersistentVolumeSpec{
					PersistentVolumeSource: corev1.PersistentVolumeSource{
						NFS: &corev1.NFSVolumeSource{
							Server: "172.16.0.237",
							Path:   "/nfs-data/k8s",
						},
					},
				},
			},
		},
		persistentVolumeClaims: map[string]corev1.PersistentVolumeClaim{
			DefaultNamespace + "/" + provisionerRootPVCName: {
				ObjectMeta: metav1.ObjectMeta{
					Name:      provisionerRootPVCName,
					Namespace: DefaultNamespace,
				},
			},
		},
		pods: map[string]corev1.Pod{
			DefaultNamespace + "/nfs-subdir-external-provisioner-failed": {
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-failed",
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Status: corev1.PodStatus{Phase: corev1.PodPending},
			},
		},
		events: []corev1.Event{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-failed.1",
					Namespace: DefaultNamespace,
				},
				InvolvedObject: corev1.ObjectReference{
					Kind:      "Pod",
					Name:      "nfs-subdir-external-provisioner-failed",
					Namespace: DefaultNamespace,
				},
				Reason:        "FailedMount",
				Message:       "MountVolume.SetUp failed for volume \"pv-nfs-subdir-external-provisioner\": mount.nfs: access denied by server",
				LastTimestamp: metav1.Time{Time: time.Now()},
			},
		},
	}

	result, err := recoverNFSProvisionerInstallState(context.Background(), kubeClient, DefaultNamespace, "172.16.0.237", "/nfs-data/k8s")
	if err != nil {
		t.Fatalf("recoverNFSProvisionerInstallState() error = %v, want nil", err)
	}

	if result.ReapplyRequired || result.DeletedRootPV || result.DeletedRootPVC {
		t.Fatalf("result = %+v, want pod-only recovery", result)
	}
	if result.DeletedPods != 1 {
		t.Fatalf("result.DeletedPods = %d, want 1", result.DeletedPods)
	}
	if _, ok := kubeClient.pods[DefaultNamespace+"/nfs-subdir-external-provisioner-failed"]; ok {
		t.Fatal("failed pod still exists")
	}
	if _, ok := kubeClient.persistentVolumes[provisionerRootPVName]; !ok {
		t.Fatal("matching root PV should be preserved")
	}
	if _, ok := kubeClient.persistentVolumeClaims[DefaultNamespace+"/"+provisionerRootPVCName]; !ok {
		t.Fatal("matching root PVC should be preserved")
	}
}

func TestRecoverNFSProvisionerInstallStateDeletesReadyPodWhenRootVolumeIsStale(t *testing.T) {
	t.Parallel()

	kubeClient := &stubProvisionerRecoveryClient{
		persistentVolumes: map[string]corev1.PersistentVolume{
			provisionerRootPVName: {
				ObjectMeta: metav1.ObjectMeta{Name: provisionerRootPVName},
				Spec: corev1.PersistentVolumeSpec{
					PersistentVolumeSource: corev1.PersistentVolumeSource{
						NFS: &corev1.NFSVolumeSource{
							Server: "172.16.0.10",
							Path:   "/old-path",
						},
					},
				},
			},
		},
		persistentVolumeClaims: map[string]corev1.PersistentVolumeClaim{
			DefaultNamespace + "/" + provisionerRootPVCName: {
				ObjectMeta: metav1.ObjectMeta{
					Name:      provisionerRootPVCName,
					Namespace: DefaultNamespace,
				},
			},
		},
		pods: map[string]corev1.Pod{
			DefaultNamespace + "/nfs-subdir-external-provisioner-ready": {
				ObjectMeta: metav1.ObjectMeta{
					Name:      "nfs-subdir-external-provisioner-ready",
					Namespace: DefaultNamespace,
					Labels: map[string]string{
						"app":     ChartName,
						"release": DefaultReleaseName,
					},
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					ContainerStatuses: []corev1.ContainerStatus{
						{Name: ChartName, Ready: true},
					},
				},
			},
		},
	}

	result, err := recoverNFSProvisionerInstallState(context.Background(), kubeClient, DefaultNamespace, "172.16.0.237", "/nfs-data/k8s")
	if err != nil {
		t.Fatalf("recoverNFSProvisionerInstallState() error = %v, want nil", err)
	}

	if result.DeletedPods != 1 {
		t.Fatalf("result.DeletedPods = %d, want 1", result.DeletedPods)
	}
	if _, ok := kubeClient.pods[DefaultNamespace+"/nfs-subdir-external-provisioner-ready"]; ok {
		t.Fatal("ready provisioner pod should be deleted when root volume is stale")
	}
}

type stubProvisionerReader struct {
	deployments []appsv1.Deployment
	pods        []corev1.Pod
	events      []corev1.Event
	deployErr   error
	podErr      error
	eventErr    error
}

func (r stubProvisionerReader) ListDeployments(context.Context, string, string) ([]appsv1.Deployment, error) {
	if r.deployErr != nil {
		return nil, r.deployErr
	}
	return r.deployments, nil
}

func (r stubProvisionerReader) ListPods(context.Context, string, string) ([]corev1.Pod, error) {
	if r.podErr != nil {
		return nil, r.podErr
	}
	return r.pods, nil
}

func (r stubProvisionerReader) ListEvents(context.Context, string) ([]corev1.Event, error) {
	if r.eventErr != nil {
		return nil, r.eventErr
	}
	return r.events, nil
}

type stubProvisionerRecoveryClient struct {
	persistentVolumes      map[string]corev1.PersistentVolume
	persistentVolumeClaims map[string]corev1.PersistentVolumeClaim
	pods                   map[string]corev1.Pod
	events                 []corev1.Event
}

func (c *stubProvisionerRecoveryClient) GetPersistentVolume(_ context.Context, name string) (*corev1.PersistentVolume, error) {
	if pv, ok := c.persistentVolumes[name]; ok {
		return pv.DeepCopy(), nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "persistentvolumes"}, name)
}

func (c *stubProvisionerRecoveryClient) DeletePersistentVolume(_ context.Context, name string) error {
	if _, ok := c.persistentVolumes[name]; !ok {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "persistentvolumes"}, name)
	}
	delete(c.persistentVolumes, name)
	return nil
}

func (c *stubProvisionerRecoveryClient) GetPersistentVolumeClaim(_ context.Context, namespace, name string) (*corev1.PersistentVolumeClaim, error) {
	key := namespace + "/" + name
	if pvc, ok := c.persistentVolumeClaims[key]; ok {
		return pvc.DeepCopy(), nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "persistentvolumeclaims"}, name)
}

func (c *stubProvisionerRecoveryClient) DeletePersistentVolumeClaim(_ context.Context, namespace, name string) error {
	key := namespace + "/" + name
	if _, ok := c.persistentVolumeClaims[key]; !ok {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "persistentvolumeclaims"}, name)
	}
	delete(c.persistentVolumeClaims, key)
	return nil
}

func (c *stubProvisionerRecoveryClient) ListPods(_ context.Context, namespace, _ string) ([]corev1.Pod, error) {
	pods := make([]corev1.Pod, 0, len(c.pods))
	for _, pod := range c.pods {
		if pod.Namespace == namespace {
			pods = append(pods, *pod.DeepCopy())
		}
	}
	return pods, nil
}

func (c *stubProvisionerRecoveryClient) DeletePod(_ context.Context, namespace, name string) error {
	key := namespace + "/" + name
	if _, ok := c.pods[key]; !ok {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}
	delete(c.pods, key)
	return nil
}

func (c *stubProvisionerRecoveryClient) ListEvents(_ context.Context, namespace string) ([]corev1.Event, error) {
	events := make([]corev1.Event, 0, len(c.events))
	for _, event := range c.events {
		if event.Namespace == namespace {
			events = append(events, *event.DeepCopy())
		}
	}
	return events, nil
}
