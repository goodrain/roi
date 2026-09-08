package rainbond

import (
	"encoding/json"
	"time"
)

const (
	deploymentDiagnosticSchemaVersion   = "rainbond-deployment-diagnostic/v1"
	diagnosticRedactedValue             = "<redacted>"
	maxDeploymentDiagnosticPayloadBytes = 256 * 1024
	maxDeploymentDiagnosticPods         = 8
	maxDeploymentDiagnosticContainers   = 3
	maxDeploymentDiagnosticWorkloads    = 24
	maxDeploymentDiagnosticPVCs         = 24
	maxDeploymentDiagnosticEvents       = 30
	maxDeploymentDiagnosticLogBytes     = 16 * 1024
	maxDeploymentDiagnosticLogLines     = 80
	maxDeploymentDiagnosticTextBytes    = 512
	deploymentDiagnosticTimeout         = 10 * time.Second

	diagnosticReasonPVCUnbound         = "pvc_unbound"
	diagnosticReasonImagePullFailed    = "image_pull_failed"
	diagnosticReasonContainerCrashLoop = "container_crash_loop"
	diagnosticReasonProbeFailed        = "probe_failed"
	diagnosticReasonSchedulingFailed   = "scheduling_failed"
	diagnosticReasonMountFailed        = "mount_failed"
	diagnosticReasonOOMKilled          = "oom_killed"
	diagnosticReasonContainerExit      = "container_exit_nonzero"
	diagnosticReasonOperatorNotReady   = "operator_not_ready"
	diagnosticReasonUnknown            = "unknown"
)

type DeploymentDiagnosticBundle struct {
	SchemaVersion    string                      `json:"schema_version"`
	DiagnosisType    string                      `json:"diagnosis_type"`
	CollectedAt      time.Time                   `json:"collected_at"`
	Namespace        string                      `json:"namespace"`
	Summary          DeploymentDiagnosticSummary `json:"summary"`
	Workloads        []DiagnosticWorkload        `json:"workloads,omitempty"`
	Pods             []DiagnosticPod             `json:"pods,omitempty"`
	PVCs             []DiagnosticPVC             `json:"pvcs,omitempty"`
	Events           []DiagnosticEvent           `json:"events,omitempty"`
	Logs             []DiagnosticLog             `json:"logs,omitempty"`
	CollectionErrors []string                    `json:"collection_errors,omitempty"`
	Limits           DiagnosticLimits            `json:"limits"`
}

type DeploymentDiagnosticSummary struct {
	ReadyPods     int            `json:"ready_pods"`
	TotalPods     int            `json:"total_pods"`
	PrimaryReason string         `json:"primary_reason"`
	ReasonCounts  map[string]int `json:"reason_counts,omitempty"`
}

type DiagnosticCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type DiagnosticWorkload struct {
	Kind       string                `json:"kind"`
	Name       string                `json:"name"`
	Desired    int32                 `json:"desired"`
	Ready      int32                 `json:"ready"`
	Available  int32                 `json:"available,omitempty"`
	Conditions []DiagnosticCondition `json:"conditions,omitempty"`
}

type DiagnosticOwner struct {
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
}

type DiagnosticPod struct {
	Name            string                `json:"name"`
	Node            string                `json:"node,omitempty"`
	Phase           string                `json:"phase"`
	Reason          string                `json:"reason,omitempty"`
	ReadyContainers int                   `json:"ready_containers"`
	TotalContainers int                   `json:"total_containers"`
	Restarts        int32                 `json:"restarts"`
	Owner           DiagnosticOwner       `json:"owner,omitempty"`
	InitContainers  []DiagnosticContainer `json:"init_containers,omitempty"`
	Containers      []DiagnosticContainer `json:"containers,omitempty"`
}

type DiagnosticContainer struct {
	Name                  string `json:"name"`
	Ready                 bool   `json:"ready"`
	RestartCount          int32  `json:"restart_count"`
	State                 string `json:"state,omitempty"`
	Reason                string `json:"reason,omitempty"`
	Message               string `json:"message,omitempty"`
	ExitCode              int32  `json:"exit_code,omitempty"`
	Signal                int32  `json:"signal,omitempty"`
	LastTerminationReason string `json:"last_termination_reason,omitempty"`
	LastExitCode          int32  `json:"last_exit_code,omitempty"`
	OOMKilled             bool   `json:"oom_killed,omitempty"`
}

type DiagnosticPVC struct {
	Name         string `json:"name"`
	Phase        string `json:"phase"`
	StorageClass string `json:"storage_class,omitempty"`
	VolumeName   string `json:"volume_name,omitempty"`
}

type DiagnosticEvent struct {
	ObjectKind string    `json:"object_kind,omitempty"`
	ObjectName string    `json:"object_name,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Message    string    `json:"message,omitempty"`
	Count      int32     `json:"count,omitempty"`
	LastSeen   time.Time `json:"last_seen,omitempty"`
}

type DiagnosticLog struct {
	Pod       string `json:"pod"`
	Container string `json:"container"`
	Stream    string `json:"stream"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated,omitempty"`
}

type DiagnosticLimits struct {
	MaxBytes  int  `json:"max_bytes"`
	Bytes     int  `json:"bytes"`
	Truncated bool `json:"truncated"`
}

type DeploymentDiagnosticError struct {
	Err    error
	Bundle DeploymentDiagnosticBundle
}

func (e *DeploymentDiagnosticError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *DeploymentDiagnosticError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *DeploymentDiagnosticError) TelemetryPayload() map[string]interface{} {
	if e == nil {
		return nil
	}
	encoded, err := json.Marshal(e.Bundle)
	if err != nil {
		return nil
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return nil
	}
	return payload
}
