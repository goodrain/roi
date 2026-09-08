package rainbond

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var (
	diagnosticCredentialPattern = regexp.MustCompile(`(?i)((?:password|passwd|token|secret|api[_-]?key|access[_-]?key(?:[_-]?id)?|secret[_-]?access[_-]?key)\s*[=:]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
	diagnosticAuthorizationLine = regexp.MustCompile(`(?im)(authorization\s*:\s*)[^\r\n]+`)
	diagnosticURLUserPattern    = regexp.MustCompile(`(https?://)[^/\s:@]+:[^@\s/]+@`)
	diagnosticPasswordFlag      = regexp.MustCompile(`(?i)(--password(?:=|\s+)|\s-p)([^\s]+)`)
	diagnosticPrivateKeyPattern = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`)
)

type deploymentDiagnosticReader interface {
	ListDeployments(ctx context.Context, namespace string) ([]appsv1.Deployment, error)
	ListStatefulSets(ctx context.Context, namespace string) ([]appsv1.StatefulSet, error)
	ListDaemonSets(ctx context.Context, namespace string) ([]appsv1.DaemonSet, error)
	ListJobs(ctx context.Context, namespace string) ([]batchv1.Job, error)
	ListPods(ctx context.Context, namespace string) ([]corev1.Pod, error)
	ListPersistentVolumeClaims(ctx context.Context, namespace string) ([]corev1.PersistentVolumeClaim, error)
	ListEvents(ctx context.Context, namespace string) ([]corev1.Event, error)
	ReadPodLog(ctx context.Context, namespace, pod, container string, previous bool, tailLines, limitBytes int64) (string, error)
}

type kubernetesDeploymentDiagnosticReader struct {
	client kubernetes.Interface
}

func (r kubernetesDeploymentDiagnosticReader) ListDeployments(ctx context.Context, namespace string) ([]appsv1.Deployment, error) {
	items, err := r.client.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListStatefulSets(ctx context.Context, namespace string) ([]appsv1.StatefulSet, error) {
	items, err := r.client.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListDaemonSets(ctx context.Context, namespace string) ([]appsv1.DaemonSet, error) {
	items, err := r.client.AppsV1().DaemonSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListJobs(ctx context.Context, namespace string) ([]batchv1.Job, error) {
	items, err := r.client.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListPods(ctx context.Context, namespace string) ([]corev1.Pod, error) {
	items, err := r.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListPersistentVolumeClaims(ctx context.Context, namespace string) ([]corev1.PersistentVolumeClaim, error) {
	items, err := r.client.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ListEvents(ctx context.Context, namespace string) ([]corev1.Event, error) {
	items, err := r.client.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return items.Items, nil
}

func (r kubernetesDeploymentDiagnosticReader) ReadPodLog(ctx context.Context, namespace, pod, container string, previous bool, tailLines, limitBytes int64) (string, error) {
	options := &corev1.PodLogOptions{
		Container:  container,
		Previous:   previous,
		Timestamps: true,
		TailLines:  &tailLines,
		LimitBytes: &limitBytes,
	}
	data, err := r.client.CoreV1().Pods(namespace).GetLogs(pod, options).DoRaw(ctx)
	return string(data), err
}

func collectDeploymentDiagnostics(ctx context.Context, reader deploymentDiagnosticReader, namespace, diagnosisType string) DeploymentDiagnosticBundle {
	bundle := DeploymentDiagnosticBundle{
		SchemaVersion: deploymentDiagnosticSchemaVersion,
		DiagnosisType: strings.TrimSpace(diagnosisType),
		CollectedAt:   time.Now(),
		Namespace:     strings.TrimSpace(namespace),
		Summary: DeploymentDiagnosticSummary{
			PrimaryReason: diagnosticReasonUnknown,
			ReasonCounts:  make(map[string]int),
		},
		Limits: DiagnosticLimits{MaxBytes: maxDeploymentDiagnosticPayloadBytes},
	}
	if reader == nil {
		bundle.CollectionErrors = append(bundle.CollectionErrors, "diagnostic reader is not configured")
		return finalizeDeploymentDiagnosticBundle(bundle)
	}

	collectDiagnosticWorkloads(ctx, reader, namespace, &bundle)
	collectDiagnosticPodsAndLogs(ctx, reader, namespace, &bundle)
	collectDiagnosticPVCs(ctx, reader, namespace, &bundle)
	collectDiagnosticEvents(ctx, reader, namespace, &bundle)
	bundle.Summary.PrimaryReason = classifyDeploymentDiagnostic(bundle)
	return finalizeDeploymentDiagnosticBundle(bundle)
}

func collectDiagnosticWorkloads(ctx context.Context, reader deploymentDiagnosticReader, namespace string, bundle *DeploymentDiagnosticBundle) {
	deployments, err := reader.ListDeployments(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list deployments", err)
	} else {
		for _, item := range deployments {
			desired := int32(1)
			if item.Spec.Replicas != nil {
				desired = *item.Spec.Replicas
			}
			if item.Status.ReadyReplicas >= desired && item.Status.AvailableReplicas >= desired {
				continue
			}
			bundle.Workloads = append(bundle.Workloads, DiagnosticWorkload{
				Kind: "Deployment", Name: item.Name, Desired: desired, Ready: item.Status.ReadyReplicas,
				Available: item.Status.AvailableReplicas, Conditions: deploymentConditions(item.Status.Conditions),
			})
		}
	}

	statefulSets, err := reader.ListStatefulSets(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list statefulsets", err)
	} else {
		for _, item := range statefulSets {
			desired := int32(1)
			if item.Spec.Replicas != nil {
				desired = *item.Spec.Replicas
			}
			if item.Status.ReadyReplicas >= desired {
				continue
			}
			bundle.Workloads = append(bundle.Workloads, DiagnosticWorkload{
				Kind: "StatefulSet", Name: item.Name, Desired: desired, Ready: item.Status.ReadyReplicas,
				Available: item.Status.AvailableReplicas,
			})
		}
	}

	daemonSets, err := reader.ListDaemonSets(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list daemonsets", err)
	} else {
		for _, item := range daemonSets {
			if item.Status.NumberReady >= item.Status.DesiredNumberScheduled {
				continue
			}
			bundle.Workloads = append(bundle.Workloads, DiagnosticWorkload{
				Kind: "DaemonSet", Name: item.Name, Desired: item.Status.DesiredNumberScheduled,
				Ready: item.Status.NumberReady, Available: item.Status.NumberAvailable,
			})
		}
	}

	jobs, err := reader.ListJobs(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list jobs", err)
	} else {
		for _, item := range jobs {
			desired := int32(1)
			if item.Spec.Completions != nil {
				desired = *item.Spec.Completions
			}
			if item.Status.Succeeded >= desired {
				continue
			}
			bundle.Workloads = append(bundle.Workloads, DiagnosticWorkload{
				Kind: "Job", Name: item.Name, Desired: desired, Ready: item.Status.Succeeded,
				Available: item.Status.Active, Conditions: jobConditions(item.Status.Conditions),
			})
		}
	}

	if len(bundle.Workloads) > maxDeploymentDiagnosticWorkloads {
		bundle.Workloads = bundle.Workloads[:maxDeploymentDiagnosticWorkloads]
		bundle.Limits.Truncated = true
	}
}

func collectDiagnosticPodsAndLogs(ctx context.Context, reader deploymentDiagnosticReader, namespace string, bundle *DeploymentDiagnosticBundle) {
	pods, err := reader.ListPods(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list pods", err)
		return
	}
	bundle.Summary.TotalPods = len(pods)

	for _, pod := range pods {
		status := buildRainbondPodStatus(pod)
		if status.Ready {
			bundle.Summary.ReadyPods++
			continue
		}
		bundle.Summary.ReasonCounts[podReasonLabel(status)]++
		if len(bundle.Pods) >= maxDeploymentDiagnosticPods {
			bundle.Limits.Truncated = true
			continue
		}

		diagnosticPod := DiagnosticPod{
			Name: pod.Name, Node: pod.Spec.NodeName, Phase: string(pod.Status.Phase),
			Reason:          sanitizeDiagnosticText(status.Reason, maxDeploymentDiagnosticTextBytes),
			TotalContainers: len(pod.Status.InitContainerStatuses) + len(pod.Status.ContainerStatuses),
		}
		if owner := metav1.GetControllerOf(&pod); owner != nil {
			diagnosticPod.Owner = DiagnosticOwner{Kind: owner.Kind, Name: owner.Name}
		}

		remainingContainers := maxDeploymentDiagnosticContainers
		for _, container := range pod.Status.InitContainerStatuses {
			if remainingContainers == 0 {
				bundle.Limits.Truncated = true
				break
			}
			diagnosticPod.InitContainers = append(diagnosticPod.InitContainers, buildDiagnosticContainer(container))
			collectDiagnosticContainerLogs(ctx, reader, namespace, pod.Name, container, bundle)
			remainingContainers--
		}
		for _, container := range pod.Status.ContainerStatuses {
			if container.Ready {
				diagnosticPod.ReadyContainers++
			}
			diagnosticPod.Restarts += container.RestartCount
			if remainingContainers == 0 {
				bundle.Limits.Truncated = true
				continue
			}
			diagnosticPod.Containers = append(diagnosticPod.Containers, buildDiagnosticContainer(container))
			if !container.Ready || container.RestartCount > 0 {
				collectDiagnosticContainerLogs(ctx, reader, namespace, pod.Name, container, bundle)
			}
			remainingContainers--
		}
		bundle.Pods = append(bundle.Pods, diagnosticPod)
	}
}

func collectDiagnosticContainerLogs(ctx context.Context, reader deploymentDiagnosticReader, namespace, pod string, container corev1.ContainerStatus, bundle *DeploymentDiagnosticBundle) {
	if container.State.Running != nil || container.State.Terminated != nil {
		current, err := reader.ReadPodLog(ctx, namespace, pod, container.Name, false, maxDeploymentDiagnosticLogLines, maxDeploymentDiagnosticLogBytes)
		if err != nil {
			appendDiagnosticCollectionError(bundle, fmt.Sprintf("read current log %s/%s", pod, container.Name), err)
		} else if strings.TrimSpace(current) != "" {
			content, truncated := sanitizeDiagnosticLog(current)
			bundle.Logs = append(bundle.Logs, DiagnosticLog{Pod: pod, Container: container.Name, Stream: "current", Content: content, Truncated: truncated})
			bundle.Limits.Truncated = bundle.Limits.Truncated || truncated
		}
	}

	if container.RestartCount == 0 && container.LastTerminationState.Terminated == nil {
		return
	}
	previous, err := reader.ReadPodLog(ctx, namespace, pod, container.Name, true, maxDeploymentDiagnosticLogLines, maxDeploymentDiagnosticLogBytes)
	if err != nil {
		appendDiagnosticCollectionError(bundle, fmt.Sprintf("read previous log %s/%s", pod, container.Name), err)
	} else if strings.TrimSpace(previous) != "" {
		content, truncated := sanitizeDiagnosticLog(previous)
		bundle.Logs = append(bundle.Logs, DiagnosticLog{Pod: pod, Container: container.Name, Stream: "previous", Content: content, Truncated: truncated})
		bundle.Limits.Truncated = bundle.Limits.Truncated || truncated
	}
}

func collectDiagnosticPVCs(ctx context.Context, reader deploymentDiagnosticReader, namespace string, bundle *DeploymentDiagnosticBundle) {
	pvcs, err := reader.ListPersistentVolumeClaims(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list persistent volume claims", err)
		return
	}
	for _, pvc := range pvcs {
		if pvc.Status.Phase != corev1.ClaimPending {
			continue
		}
		if len(bundle.PVCs) >= maxDeploymentDiagnosticPVCs {
			bundle.Limits.Truncated = true
			break
		}
		storageClass := ""
		if pvc.Spec.StorageClassName != nil {
			storageClass = *pvc.Spec.StorageClassName
		}
		bundle.PVCs = append(bundle.PVCs, DiagnosticPVC{
			Name: pvc.Name, Phase: string(pvc.Status.Phase), StorageClass: storageClass, VolumeName: pvc.Spec.VolumeName,
		})
	}
}

func collectDiagnosticEvents(ctx context.Context, reader deploymentDiagnosticReader, namespace string, bundle *DeploymentDiagnosticBundle) {
	events, err := reader.ListEvents(ctx, namespace)
	if err != nil {
		appendDiagnosticCollectionError(bundle, "list events", err)
		return
	}
	sort.SliceStable(events, func(i, j int) bool {
		return diagnosticEventTime(events[i]).After(diagnosticEventTime(events[j]))
	})
	relevantObjects := diagnosticRelevantObjectNames(*bundle)
	for _, event := range events {
		if event.Type != corev1.EventTypeWarning {
			continue
		}
		if _, ok := relevantObjects[event.InvolvedObject.Name]; !ok {
			continue
		}
		if len(bundle.Events) >= maxDeploymentDiagnosticEvents {
			bundle.Limits.Truncated = true
			break
		}
		bundle.Events = append(bundle.Events, DiagnosticEvent{
			ObjectKind: event.InvolvedObject.Kind,
			ObjectName: event.InvolvedObject.Name,
			Reason:     sanitizeDiagnosticText(event.Reason, maxDeploymentDiagnosticTextBytes),
			Message:    sanitizeDiagnosticText(event.Message, maxDeploymentDiagnosticTextBytes),
			Count:      event.Count,
			LastSeen:   diagnosticEventTime(event),
		})
	}
}

func diagnosticRelevantObjectNames(bundle DeploymentDiagnosticBundle) map[string]struct{} {
	names := make(map[string]struct{})
	for _, workload := range bundle.Workloads {
		names[workload.Name] = struct{}{}
	}
	for _, pod := range bundle.Pods {
		names[pod.Name] = struct{}{}
		if pod.Owner.Name != "" {
			names[pod.Owner.Name] = struct{}{}
		}
	}
	for _, pvc := range bundle.PVCs {
		names[pvc.Name] = struct{}{}
	}
	return names
}

func buildDiagnosticContainer(status corev1.ContainerStatus) DiagnosticContainer {
	result := DiagnosticContainer{Name: status.Name, Ready: status.Ready, RestartCount: status.RestartCount}
	switch {
	case status.State.Waiting != nil:
		result.State = "waiting"
		result.Reason = status.State.Waiting.Reason
		result.Message = sanitizeDiagnosticText(status.State.Waiting.Message, maxDeploymentDiagnosticTextBytes)
	case status.State.Running != nil:
		result.State = "running"
	case status.State.Terminated != nil:
		result.State = "terminated"
		result.Reason = status.State.Terminated.Reason
		result.Message = sanitizeDiagnosticText(status.State.Terminated.Message, maxDeploymentDiagnosticTextBytes)
		result.ExitCode = status.State.Terminated.ExitCode
		result.Signal = status.State.Terminated.Signal
		result.OOMKilled = strings.EqualFold(status.State.Terminated.Reason, "OOMKilled")
	}
	if last := status.LastTerminationState.Terminated; last != nil {
		result.LastTerminationReason = last.Reason
		result.LastExitCode = last.ExitCode
		result.OOMKilled = result.OOMKilled || strings.EqualFold(last.Reason, "OOMKilled")
	}
	return result
}

func deploymentConditions(conditions []appsv1.DeploymentCondition) []DiagnosticCondition {
	result := make([]DiagnosticCondition, 0, len(conditions))
	for _, condition := range conditions {
		if condition.Status == corev1.ConditionTrue && condition.Type == appsv1.DeploymentAvailable {
			continue
		}
		result = append(result, DiagnosticCondition{
			Type: string(condition.Type), Status: string(condition.Status), Reason: condition.Reason,
			Message: sanitizeDiagnosticText(condition.Message, maxDeploymentDiagnosticTextBytes),
		})
	}
	return result
}

func jobConditions(conditions []batchv1.JobCondition) []DiagnosticCondition {
	result := make([]DiagnosticCondition, 0, len(conditions))
	for _, condition := range conditions {
		result = append(result, DiagnosticCondition{
			Type: string(condition.Type), Status: string(condition.Status), Reason: condition.Reason,
			Message: sanitizeDiagnosticText(condition.Message, maxDeploymentDiagnosticTextBytes),
		})
	}
	return result
}

func classifyDeploymentDiagnostic(bundle DeploymentDiagnosticBundle) string {
	if strings.Contains(bundle.DiagnosisType, "operator") {
		return diagnosticReasonOperatorNotReady
	}
	joined := strings.ToLower(diagnosticBundleSearchText(bundle))
	for _, pvc := range bundle.PVCs {
		if pvc.Phase == string(corev1.ClaimPending) {
			return diagnosticReasonPVCUnbound
		}
	}
	if strings.Contains(joined, "unbound immediate persistentvolumeclaim") || strings.Contains(joined, "pvc") && strings.Contains(joined, "pending") {
		return diagnosticReasonPVCUnbound
	}
	if strings.Contains(joined, "imagepullbackoff") || strings.Contains(joined, "errimagepull") || strings.Contains(joined, "failed to pull image") {
		return diagnosticReasonImagePullFailed
	}
	if strings.Contains(joined, "oomkilled") {
		return diagnosticReasonOOMKilled
	}
	if strings.Contains(joined, "crashloopbackoff") || strings.Contains(joined, "back-off restarting failed container") {
		return diagnosticReasonContainerCrashLoop
	}
	if strings.Contains(joined, "failedmount") || strings.Contains(joined, "mountvolume") {
		return diagnosticReasonMountFailed
	}
	if strings.Contains(joined, "failedscheduling") || strings.Contains(joined, "nodes are available") {
		return diagnosticReasonSchedulingFailed
	}
	if strings.Contains(joined, "probe failed") || strings.Contains(joined, "unhealthy") {
		return diagnosticReasonProbeFailed
	}
	for _, pod := range bundle.Pods {
		for _, container := range append(append([]DiagnosticContainer{}, pod.InitContainers...), pod.Containers...) {
			if container.ExitCode != 0 || container.LastExitCode != 0 {
				return diagnosticReasonContainerExit
			}
		}
	}
	return diagnosticReasonUnknown
}

func diagnosticBundleSearchText(bundle DeploymentDiagnosticBundle) string {
	var parts []string
	for reason, count := range bundle.Summary.ReasonCounts {
		if count > 0 {
			parts = append(parts, reason)
		}
	}
	for _, workload := range bundle.Workloads {
		for _, condition := range workload.Conditions {
			parts = append(parts, condition.Reason, condition.Message)
		}
	}
	for _, pod := range bundle.Pods {
		parts = append(parts, pod.Reason)
		for _, container := range append(append([]DiagnosticContainer{}, pod.InitContainers...), pod.Containers...) {
			parts = append(parts, container.Reason, container.Message, container.LastTerminationReason)
		}
	}
	for _, event := range bundle.Events {
		parts = append(parts, event.Reason, event.Message)
	}
	return strings.Join(parts, "\n")
}

func diagnosticEventTime(event corev1.Event) time.Time {
	if !event.EventTime.IsZero() {
		return event.EventTime.Time
	}
	if !event.LastTimestamp.IsZero() {
		return event.LastTimestamp.Time
	}
	if !event.FirstTimestamp.IsZero() {
		return event.FirstTimestamp.Time
	}
	return event.CreationTimestamp.Time
}

func appendDiagnosticCollectionError(bundle *DeploymentDiagnosticBundle, operation string, err error) {
	if bundle == nil || err == nil {
		return
	}
	bundle.CollectionErrors = append(bundle.CollectionErrors,
		sanitizeDiagnosticText(fmt.Sprintf("%s: %v", operation, err), maxDeploymentDiagnosticTextBytes))
}

func sanitizeDiagnosticLog(value string) (string, bool) {
	redacted := redactDiagnosticText(value)
	truncated := len(redacted) > maxDeploymentDiagnosticLogBytes
	return truncateDiagnosticText(redacted, maxDeploymentDiagnosticLogBytes), truncated
}

func sanitizeDiagnosticText(value string, maxBytes int) string {
	return truncateDiagnosticText(redactDiagnosticText(value), maxBytes)
}

func redactDiagnosticText(value string) string {
	value = diagnosticPrivateKeyPattern.ReplaceAllString(value, diagnosticRedactedValue)
	value = diagnosticAuthorizationLine.ReplaceAllString(value, "$1"+diagnosticRedactedValue)
	value = diagnosticCredentialPattern.ReplaceAllString(value, "$1"+diagnosticRedactedValue)
	value = diagnosticURLUserPattern.ReplaceAllString(value, "$1"+diagnosticRedactedValue+"@")
	value = diagnosticPasswordFlag.ReplaceAllString(value, "$1"+diagnosticRedactedValue)
	return value
}

func truncateDiagnosticText(value string, maxBytes int) string {
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value
	}
	value = value[:maxBytes]
	for !utf8.ValidString(value) && len(value) > 0 {
		value = value[:len(value)-1]
	}
	return value
}

func finalizeDeploymentDiagnosticBundle(bundle DeploymentDiagnosticBundle) DeploymentDiagnosticBundle {
	bundle.Limits.MaxBytes = maxDeploymentDiagnosticPayloadBytes
	for {
		encoded, err := json.Marshal(bundle)
		if err != nil {
			bundle.CollectionErrors = append(bundle.CollectionErrors, "marshal diagnostic bundle failed")
			bundle.Limits.Truncated = true
			return bundle
		}
		bundle.Limits.Bytes = len(encoded)
		encoded, _ = json.Marshal(bundle)
		if len(encoded) <= maxDeploymentDiagnosticPayloadBytes {
			bundle.Limits.Bytes = len(encoded)
			return bundle
		}

		bundle.Limits.Truncated = true
		switch {
		case len(bundle.Logs) > 0:
			bundle.Logs = bundle.Logs[:len(bundle.Logs)-1]
		case len(bundle.Events) > 0:
			bundle.Events = bundle.Events[:len(bundle.Events)-1]
		case len(bundle.Workloads) > 0:
			bundle.Workloads = bundle.Workloads[:len(bundle.Workloads)-1]
		case len(bundle.Pods) > 1:
			bundle.Pods = bundle.Pods[:len(bundle.Pods)-1]
		case len(bundle.PVCs) > 0:
			bundle.PVCs = bundle.PVCs[:len(bundle.PVCs)-1]
		case len(bundle.CollectionErrors) > 0:
			bundle.CollectionErrors = bundle.CollectionErrors[:len(bundle.CollectionErrors)-1]
		default:
			return bundle
		}
	}
}
