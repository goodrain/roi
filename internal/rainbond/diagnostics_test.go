package rainbond

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type stubDeploymentDiagnosticReader struct {
	deployments  []appsv1.Deployment
	statefulSets []appsv1.StatefulSet
	daemonSets   []appsv1.DaemonSet
	jobs         []batchv1.Job
	pods         []corev1.Pod
	pvcs         []corev1.PersistentVolumeClaim
	events       []corev1.Event
	logs         map[string]string
	logCalls     []string
	errors       map[string]error
}

func (s *stubDeploymentDiagnosticReader) ListDeployments(context.Context, string) ([]appsv1.Deployment, error) {
	return s.deployments, s.errors["deployments"]
}

func (s *stubDeploymentDiagnosticReader) ListStatefulSets(context.Context, string) ([]appsv1.StatefulSet, error) {
	return s.statefulSets, s.errors["statefulsets"]
}

func (s *stubDeploymentDiagnosticReader) ListDaemonSets(context.Context, string) ([]appsv1.DaemonSet, error) {
	return s.daemonSets, s.errors["daemonsets"]
}

func (s *stubDeploymentDiagnosticReader) ListJobs(context.Context, string) ([]batchv1.Job, error) {
	return s.jobs, s.errors["jobs"]
}

func (s *stubDeploymentDiagnosticReader) ListPods(context.Context, string) ([]corev1.Pod, error) {
	return s.pods, s.errors["pods"]
}

func (s *stubDeploymentDiagnosticReader) ListPersistentVolumeClaims(context.Context, string) ([]corev1.PersistentVolumeClaim, error) {
	return s.pvcs, s.errors["pvcs"]
}

func (s *stubDeploymentDiagnosticReader) ListEvents(context.Context, string) ([]corev1.Event, error) {
	return s.events, s.errors["events"]
}

func (s *stubDeploymentDiagnosticReader) ReadPodLog(_ context.Context, _, pod, container string, previous bool, _, _ int64) (string, error) {
	key := fmt.Sprintf("%s/%s/%t", pod, container, previous)
	s.logCalls = append(s.logCalls, key)
	if err := s.errors["log:"+key]; err != nil {
		return "", err
	}
	return s.logs[key], nil
}

func TestCollectDeploymentDiagnosticsCapturesBlockingEvidenceAndRedactsLogs(t *testing.T) {
	t.Parallel()

	replicas := int32(1)
	reader := &stubDeploymentDiagnosticReader{
		deployments: []appsv1.Deployment{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-app-ui", Namespace: "rbd-system"},
			Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
			Status:     appsv1.DeploymentStatus{ReadyReplicas: 0, AvailableReplicas: 0},
		}},
		statefulSets: []appsv1.StatefulSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-db", Namespace: "rbd-system"},
			Spec:       appsv1.StatefulSetSpec{Replicas: &replicas},
			Status:     appsv1.StatefulSetStatus{ReadyReplicas: 0},
		}},
		pods: []corev1.Pod{{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "rbd-db-0",
				Namespace: "rbd-system",
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "apps/v1", Kind: "StatefulSet", Name: "rbd-db", Controller: boolPtr(true),
				}},
			},
			Spec: corev1.PodSpec{NodeName: "node1", Containers: []corev1.Container{{Name: "db"}}},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{{
					Name: "db", Ready: false, RestartCount: 2,
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
					LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
						Reason: "OOMKilled", ExitCode: 137,
					}},
				}},
			},
		}},
		pvcs: []corev1.PersistentVolumeClaim{{
			ObjectMeta: metav1.ObjectMeta{Name: "data-rbd-db-0", Namespace: "rbd-system"},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: stringPtr("rainbond-nfs")},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		}},
		events: []corev1.Event{
			{
				ObjectMeta:     metav1.ObjectMeta{Name: "event-1", Namespace: "rbd-system", CreationTimestamp: metav1.NewTime(time.Now())},
				Type:           corev1.EventTypeWarning,
				Reason:         "FailedScheduling",
				Message:        "pod has unbound immediate PersistentVolumeClaims token=event-secret",
				InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "rbd-db-0", Namespace: "rbd-system"},
				Count:          3,
			},
			{
				ObjectMeta:     metav1.ObjectMeta{Name: "unrelated", Namespace: "rbd-system", CreationTimestamp: metav1.NewTime(time.Now().Add(time.Second))},
				Type:           corev1.EventTypeWarning,
				Reason:         "UnrelatedFailure",
				Message:        "old unrelated workload failed",
				InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "unrelated-old-pod", Namespace: "rbd-system"},
			},
		},
		logs: map[string]string{
			"rbd-db-0/db/false": "database startup failed password=db-secret Authorization: Bearer bearer-secret",
			"rbd-db-0/db/true":  "previous crash token=previous-secret",
		},
		errors: map[string]error{},
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "deployment_readiness_timeout")

	if bundle.Summary.PrimaryReason != diagnosticReasonPVCUnbound {
		t.Fatalf("primary reason = %q, want %q", bundle.Summary.PrimaryReason, diagnosticReasonPVCUnbound)
	}
	if len(bundle.Workloads) != 2 {
		t.Fatalf("workloads = %d, want 2", len(bundle.Workloads))
	}
	if len(bundle.Pods) != 1 || bundle.Pods[0].Owner.Kind != "StatefulSet" || bundle.Pods[0].Owner.Name != "rbd-db" {
		t.Fatalf("pods = %#v, want rbd-db-0 owned by StatefulSet/rbd-db", bundle.Pods)
	}
	if len(bundle.PVCs) != 1 || bundle.PVCs[0].Phase != string(corev1.ClaimPending) {
		t.Fatalf("pvcs = %#v, want one pending PVC", bundle.PVCs)
	}
	if len(bundle.Events) != 1 || bundle.Events[0].Reason != "FailedScheduling" {
		t.Fatalf("events = %#v, want FailedScheduling", bundle.Events)
	}
	if len(bundle.Logs) != 2 {
		t.Fatalf("logs = %d, want current and previous", len(bundle.Logs))
	}

	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	text := string(encoded)
	for _, secret := range []string{"db-secret", "bearer-secret", "event-secret", "previous-secret"} {
		if strings.Contains(text, secret) {
			t.Fatalf("bundle contains unredacted secret %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "redacted") {
		t.Fatalf("bundle = %s, want redaction marker", text)
	}
	if len(encoded) > maxDeploymentDiagnosticPayloadBytes {
		t.Fatalf("bundle bytes = %d, want <= %d", len(encoded), maxDeploymentDiagnosticPayloadBytes)
	}
}

func TestCollectDeploymentDiagnosticsEnforcesPayloadAndObjectLimits(t *testing.T) {
	t.Parallel()

	reader := &stubDeploymentDiagnosticReader{logs: map[string]string{}, errors: map[string]error{}}
	for i := 0; i < 12; i++ {
		podName := fmt.Sprintf("blocking-pod-%02d", i)
		containerStatuses := make([]corev1.ContainerStatus, 0, maxDeploymentDiagnosticContainers)
		for containerIndex := 0; containerIndex < maxDeploymentDiagnosticContainers; containerIndex++ {
			containerName := fmt.Sprintf("main-%d", containerIndex)
			containerStatuses = append(containerStatuses, corev1.ContainerStatus{
				Name: containerName, Ready: false,
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			})
			reader.logs[fmt.Sprintf("%s/%s/false", podName, containerName)] = strings.Repeat("large diagnostic log line\n", 5000)
		}
		reader.pods = append(reader.pods, corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: "rbd-system"},
			Spec: corev1.PodSpec{Containers: []corev1.Container{
				{Name: "main-0"}, {Name: "main-1"}, {Name: "main-2"},
			}},
			Status: corev1.PodStatus{
				Phase:             corev1.PodRunning,
				Reason:            "CrashLoopBackOff",
				ContainerStatuses: containerStatuses,
			},
		})
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "deployment_readiness_timeout")
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	if len(bundle.Pods) > maxDeploymentDiagnosticPods {
		t.Fatalf("pods = %d, want <= %d", len(bundle.Pods), maxDeploymentDiagnosticPods)
	}
	if len(encoded) > maxDeploymentDiagnosticPayloadBytes {
		t.Fatalf("bundle bytes = %d, want <= %d", len(encoded), maxDeploymentDiagnosticPayloadBytes)
	}
	if !bundle.Limits.Truncated {
		t.Fatal("limits.truncated = false, want true")
	}
}

func TestCollectDeploymentDiagnosticsPrioritizesOperatorTimeout(t *testing.T) {
	t.Parallel()

	reader := &stubDeploymentDiagnosticReader{
		pvcs: []corev1.PersistentVolumeClaim{{
			ObjectMeta: metav1.ObjectMeta{Name: "old-pending-pvc", Namespace: "rbd-system"},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		}},
		logs:   map[string]string{},
		errors: map[string]error{},
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "operator_readiness_timeout")
	if bundle.Summary.PrimaryReason != diagnosticReasonOperatorNotReady {
		t.Fatalf("primary reason = %q, want %q", bundle.Summary.PrimaryReason, diagnosticReasonOperatorNotReady)
	}
}

func TestRedactDiagnosticTextRemovesCredentialForms(t *testing.T) {
	t.Parallel()

	input := strings.Join([]string{
		"token=plain-secret",
		"Authorization: Bearer bearer-secret",
		"Authorization: Basic basic-secret",
		"api_key=api-secret",
		"https://user:url-secret@example.com/path",
		"mysql --password flag-secret",
		"-----BEGIN PRIVATE KEY-----\nprivate-key-secret\n-----END PRIVATE KEY-----",
	}, "\n")
	got := redactDiagnosticText(input)

	for _, secret := range []string{"plain-secret", "bearer-secret", "basic-secret", "api-secret", "url-secret", "flag-secret", "private-key-secret"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redacted text contains %q: %s", secret, got)
		}
	}
}

func TestCollectDeploymentDiagnosticsKeepsPartialResultsWhenCollectionFails(t *testing.T) {
	t.Parallel()

	reader := &stubDeploymentDiagnosticReader{
		pods: []corev1.Pod{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-api", Namespace: "rbd-system"},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "api"}}},
			Status: corev1.PodStatus{
				Phase:  corev1.PodPending,
				Reason: "ImagePullBackOff",
				ContainerStatuses: []corev1.ContainerStatus{{
					Name: "api", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
			},
		}},
		logs: map[string]string{},
		errors: map[string]error{
			"events":                errors.New("events API unavailable"),
			"log:rbd-api/api/false": errors.New("current log unavailable"),
			"statefulsets":          errors.New("statefulsets forbidden"),
		},
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "deployment_readiness_timeout")

	if bundle.Summary.PrimaryReason != diagnosticReasonImagePullFailed {
		t.Fatalf("primary reason = %q, want %q", bundle.Summary.PrimaryReason, diagnosticReasonImagePullFailed)
	}
	if len(bundle.Pods) != 1 {
		t.Fatalf("pods = %d, want partial pod result", len(bundle.Pods))
	}
	joined := strings.Join(bundle.CollectionErrors, "\n")
	for _, want := range []string{"events", "statefulsets", "current log"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("collection errors = %q, want %q", joined, want)
		}
	}
}

func TestCollectDeploymentDiagnosticsSkipsCurrentLogForContainerThatNeverStarted(t *testing.T) {
	t.Parallel()

	reader := &stubDeploymentDiagnosticReader{
		pods: []corev1.Pod{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-api", Namespace: "rbd-system"},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{{
					Name: "api", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
				}},
			},
		}},
		logs:   map[string]string{},
		errors: map[string]error{},
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "deployment_readiness_timeout")
	if len(reader.logCalls) != 0 {
		t.Fatalf("log calls = %#v, want none for a container that never started", reader.logCalls)
	}
	if bundle.Summary.PrimaryReason != diagnosticReasonImagePullFailed {
		t.Fatalf("primary reason = %q, want %q", bundle.Summary.PrimaryReason, diagnosticReasonImagePullFailed)
	}
}

func TestDeploymentDiagnosticErrorProvidesPayload(t *testing.T) {
	t.Parallel()

	cause := errors.New("timeout waiting for deployment to be ready")
	diagnosticErr := &DeploymentDiagnosticError{
		Err: cause,
		Bundle: DeploymentDiagnosticBundle{
			SchemaVersion: deploymentDiagnosticSchemaVersion,
			DiagnosisType: "deployment_readiness_timeout",
			Summary: DeploymentDiagnosticSummary{
				PrimaryReason: diagnosticReasonProbeFailed,
			},
		},
	}

	if !errors.Is(diagnosticErr, cause) {
		t.Fatal("diagnostic error does not unwrap to cause")
	}
	payload := diagnosticErr.TelemetryPayload()
	if payload["schema_version"] != deploymentDiagnosticSchemaVersion {
		t.Fatalf("payload schema_version = %#v", payload["schema_version"])
	}
	summary, ok := payload["summary"].(map[string]interface{})
	if !ok || summary["primary_reason"] != diagnosticReasonProbeFailed {
		t.Fatalf("payload summary = %#v", payload["summary"])
	}
}

func TestCollectDeploymentDiagnosticsCapturesEveryWorkloadKind(t *testing.T) {
	t.Parallel()

	replicas := int32(2)
	completions := int32(1)
	reader := &stubDeploymentDiagnosticReader{
		deployments: []appsv1.Deployment{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-api"},
			Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
			Status: appsv1.DeploymentStatus{ReadyReplicas: 1, AvailableReplicas: 1, Conditions: []appsv1.DeploymentCondition{{
				Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "deployment stalled",
			}}},
		}},
		statefulSets: []appsv1.StatefulSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-db"},
			Spec:       appsv1.StatefulSetSpec{Replicas: &replicas},
			Status:     appsv1.StatefulSetStatus{ReadyReplicas: 1, AvailableReplicas: 1},
		}},
		daemonSets: []appsv1.DaemonSet{{
			ObjectMeta: metav1.ObjectMeta{Name: "rbd-chaos"},
			Status:     appsv1.DaemonSetStatus{DesiredNumberScheduled: 2, NumberReady: 1, NumberAvailable: 1},
		}},
		jobs: []batchv1.Job{{
			ObjectMeta: metav1.ObjectMeta{Name: "hosts-job"},
			Spec:       batchv1.JobSpec{Completions: &completions},
			Status: batchv1.JobStatus{Active: 1, Conditions: []batchv1.JobCondition{{
				Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded", Message: "job did not finish",
			}}},
		}},
		logs:   map[string]string{},
		errors: map[string]error{},
	}

	bundle := collectDeploymentDiagnostics(context.Background(), reader, "rbd-system", "deployment_readiness_timeout")
	if len(bundle.Workloads) != 4 {
		t.Fatalf("workloads = %#v, want four unready workload kinds", bundle.Workloads)
	}
	gotKinds := make(map[string]bool)
	for _, workload := range bundle.Workloads {
		gotKinds[workload.Kind] = true
	}
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet", "Job"} {
		if !gotKinds[kind] {
			t.Fatalf("workload kinds = %#v, want %s", gotKinds, kind)
		}
	}
}

func TestBuildDiagnosticContainerCapturesRuntimeStates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		status     corev1.ContainerStatus
		wantState  string
		wantReason string
		wantExit   int32
		wantOOM    bool
	}{
		{
			name: "waiting",
			status: corev1.ContainerStatus{Name: "waiting", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
				Reason: "ImagePullBackOff", Message: "pull failed",
			}}},
			wantState: "waiting", wantReason: "ImagePullBackOff",
		},
		{
			name: "running",
			status: corev1.ContainerStatus{Name: "running", Ready: true, State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{},
			}},
			wantState: "running",
		},
		{
			name: "terminated",
			status: corev1.ContainerStatus{Name: "terminated", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Reason: "Error", Message: "process exited", ExitCode: 2,
			}}},
			wantState: "terminated", wantReason: "Error", wantExit: 2,
		},
		{
			name: "previous OOM",
			status: corev1.ContainerStatus{Name: "oom", LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Reason: "OOMKilled", ExitCode: 137,
			}}},
			wantReason: "", wantOOM: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildDiagnosticContainer(tt.status)
			if got.State != tt.wantState || got.Reason != tt.wantReason || got.ExitCode != tt.wantExit || got.OOMKilled != tt.wantOOM {
				t.Fatalf("container = %#v", got)
			}
		})
	}
}

func TestClassifyDeploymentDiagnosticReasons(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		bundle DeploymentDiagnosticBundle
		want   string
	}{
		{name: "crash loop", bundle: bundleWithPodReason("CrashLoopBackOff"), want: diagnosticReasonContainerCrashLoop},
		{name: "mount", bundle: bundleWithEvent("FailedMount", "MountVolume failed"), want: diagnosticReasonMountFailed},
		{name: "scheduling", bundle: bundleWithEvent("FailedScheduling", "0/1 nodes are available"), want: diagnosticReasonSchedulingFailed},
		{name: "probe", bundle: bundleWithEvent("Unhealthy", "Readiness probe failed"), want: diagnosticReasonProbeFailed},
		{name: "exit", bundle: DeploymentDiagnosticBundle{Pods: []DiagnosticPod{{Containers: []DiagnosticContainer{{ExitCode: 2}}}}}, want: diagnosticReasonContainerExit},
		{name: "unknown", bundle: DeploymentDiagnosticBundle{}, want: diagnosticReasonUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyDeploymentDiagnostic(tt.bundle); got != tt.want {
				t.Fatalf("classify = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCollectDeploymentDiagnosticsHandlesMissingReader(t *testing.T) {
	t.Parallel()

	bundle := collectDeploymentDiagnostics(context.Background(), nil, "rbd-system", "deployment_readiness_timeout")
	if len(bundle.CollectionErrors) != 1 || !strings.Contains(bundle.CollectionErrors[0], "not configured") {
		t.Fatalf("collection errors = %#v", bundle.CollectionErrors)
	}
}

func TestKubernetesDeploymentDiagnosticReaderListsResources(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		responses := map[string]string{
			"deployments":            `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"deploy","namespace":"rbd-system"}}]}`,
			"statefulsets":           `{"apiVersion":"apps/v1","kind":"StatefulSetList","items":[{"metadata":{"name":"sts","namespace":"rbd-system"}}]}`,
			"daemonsets":             `{"apiVersion":"apps/v1","kind":"DaemonSetList","items":[{"metadata":{"name":"ds","namespace":"rbd-system"}}]}`,
			"jobs":                   `{"apiVersion":"batch/v1","kind":"JobList","items":[{"metadata":{"name":"job","namespace":"rbd-system"}}]}`,
			"pods":                   `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"pod","namespace":"rbd-system"}}]}`,
			"persistentvolumeclaims": `{"apiVersion":"v1","kind":"PersistentVolumeClaimList","items":[{"metadata":{"name":"pvc","namespace":"rbd-system"}}]}`,
			"events":                 `{"apiVersion":"v1","kind":"EventList","items":[{"metadata":{"name":"event","namespace":"rbd-system"}}]}`,
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		resource := parts[len(parts)-1]
		body, ok := responses[resource]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	reader := kubernetesDeploymentDiagnosticReader{client: client}
	ctx := context.Background()

	checks := []struct {
		name string
		call func() (int, error)
	}{
		{name: "deployments", call: func() (int, error) { items, err := reader.ListDeployments(ctx, "rbd-system"); return len(items), err }},
		{name: "statefulsets", call: func() (int, error) { items, err := reader.ListStatefulSets(ctx, "rbd-system"); return len(items), err }},
		{name: "daemonsets", call: func() (int, error) { items, err := reader.ListDaemonSets(ctx, "rbd-system"); return len(items), err }},
		{name: "jobs", call: func() (int, error) { items, err := reader.ListJobs(ctx, "rbd-system"); return len(items), err }},
		{name: "pods", call: func() (int, error) { items, err := reader.ListPods(ctx, "rbd-system"); return len(items), err }},
		{name: "pvcs", call: func() (int, error) {
			items, err := reader.ListPersistentVolumeClaims(ctx, "rbd-system")
			return len(items), err
		}},
		{name: "events", call: func() (int, error) { items, err := reader.ListEvents(ctx, "rbd-system"); return len(items), err }},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			count, err := check.call()
			if err != nil || count != 1 {
				t.Fatalf("count=%d err=%v, want 1 nil", count, err)
			}
		})
	}
}

func TestKubernetesDeploymentDiagnosticReaderReadsBoundedPodLog(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		for key, want := range map[string]string{
			"container": "api", "previous": "true", "tailLines": "80", "limitBytes": "16384", "timestamps": "true",
		} {
			if got := query.Get(key); got != want {
				t.Errorf("query %s = %q, want %q", key, got, want)
			}
		}
		_, _ = w.Write([]byte("bounded pod log"))
	}))
	defer server.Close()

	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	reader := kubernetesDeploymentDiagnosticReader{client: client}
	got, err := reader.ReadPodLog(context.Background(), "rbd-system", "rbd-api", "api", true, 80, 16384)
	if err != nil || got != "bounded pod log" {
		t.Fatalf("log=%q err=%v", got, err)
	}
}

func TestKubernetesDeploymentDiagnosticReaderSurfacesAPIErrors(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	reader := kubernetesDeploymentDiagnosticReader{client: client}
	ctx := context.Background()

	checks := []struct {
		name string
		call func() error
	}{
		{name: "deployments", call: func() error { _, err := reader.ListDeployments(ctx, "rbd-system"); return err }},
		{name: "statefulsets", call: func() error { _, err := reader.ListStatefulSets(ctx, "rbd-system"); return err }},
		{name: "daemonsets", call: func() error { _, err := reader.ListDaemonSets(ctx, "rbd-system"); return err }},
		{name: "jobs", call: func() error { _, err := reader.ListJobs(ctx, "rbd-system"); return err }},
		{name: "pods", call: func() error { _, err := reader.ListPods(ctx, "rbd-system"); return err }},
		{name: "pvcs", call: func() error { _, err := reader.ListPersistentVolumeClaims(ctx, "rbd-system"); return err }},
		{name: "events", call: func() error { _, err := reader.ListEvents(ctx, "rbd-system"); return err }},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if err := check.call(); err == nil {
				t.Fatal("error = nil, want API error")
			}
		})
	}
}

func TestNilDeploymentDiagnosticErrorIsSafe(t *testing.T) {
	t.Parallel()

	var diagnosticErr *DeploymentDiagnosticError
	if diagnosticErr.Error() != "" || diagnosticErr.Unwrap() != nil || diagnosticErr.TelemetryPayload() != nil {
		t.Fatal("nil diagnostic error should return zero values")
	}
}

func TestServiceWithDeploymentDiagnosticsWrapsOriginalError(t *testing.T) {
	t.Parallel()

	cause := errors.New("deployment timed out")
	service := &Service{
		config:           &InstallConfig{Namespace: "rbd-system"},
		diagnosticReader: &stubDeploymentDiagnosticReader{logs: map[string]string{}, errors: map[string]error{}},
	}

	got := service.withDeploymentDiagnostics(cause, "deployment_readiness_timeout")
	if !errors.Is(got, cause) {
		t.Fatalf("wrapped error = %v, want original cause", got)
	}
	var provider interface{ TelemetryPayload() map[string]interface{} }
	if !errors.As(got, &provider) || provider.TelemetryPayload()["schema_version"] != deploymentDiagnosticSchemaVersion {
		t.Fatalf("wrapped error = %#v, want telemetry payload provider", got)
	}
}

func bundleWithPodReason(reason string) DeploymentDiagnosticBundle {
	return DeploymentDiagnosticBundle{Pods: []DiagnosticPod{{Reason: reason}}}
}

func bundleWithEvent(reason, message string) DeploymentDiagnosticBundle {
	return DeploymentDiagnosticBundle{Events: []DiagnosticEvent{{Reason: reason, Message: message}}}
}

func boolPtr(value bool) *bool       { return &value }
func stringPtr(value string) *string { return &value }
