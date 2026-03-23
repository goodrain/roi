package diagnostics

import "fmt"

type Stage string

const (
	StageInstallScript      Stage = "install_script"
	StageStartService       Stage = "start_service"
	StageWaitServiceActive  Stage = "wait_service_active"
	StageWaitAPIReady       Stage = "wait_api_ready"
	StageWaitKubeSystemPods Stage = "wait_kube_system_pods"
	StageWaitNodeRegistered Stage = "wait_node_registered"
	StageWaitNodeReady      Stage = "wait_node_ready"
	StageWaitClusterReady   Stage = "wait_cluster_ready"
)

func (s Stage) DisplayName() string {
	switch s {
	case StageInstallScript:
		return "install script"
	case StageStartService:
		return "start service"
	case StageWaitServiceActive:
		return "wait service active"
	case StageWaitAPIReady:
		return "wait api-server"
	case StageWaitKubeSystemPods:
		return "kube-system pods startup"
	case StageWaitNodeRegistered:
		return "wait node registered"
	case StageWaitNodeReady:
		return "wait node ready"
	case StageWaitClusterReady:
		return "wait cluster ready"
	default:
		return string(s)
	}
}

type Operation string

const (
	OperationUp      Operation = "up"
	OperationAddNode Operation = "add-node"
)

type Role string

const (
	RoleServer Role = "server"
	RoleAgent  Role = "agent"
)

type Context struct {
	Operation Operation
	Role      Role
	Host      string
	User      string
	Address   string
	StepTitle string
}

func (c Context) StepName() string {
	if c.StepTitle != "" {
		return c.StepTitle
	}
	return "RKE2"
}

type ProbeSnapshot struct {
	ServiceActive      bool
	ServiceStatusLines []string

	KubeconfigExists bool
	KubectlOK        bool

	Port9345Listening  bool
	Port6443Listening  bool
	Port10250Listening bool

	RegisteredCount int
	ReadyCount      int
	ExpectedNodes   int
	NotReadyNodes   []string

	NodeRegistered bool
	NodeReady      bool

	KubeSystemTotalPods int
	KubeSystemReadyPods int
	NotReadyPods        []PodStatus
	ReasonCounts        map[string]int

	DiskAvailableKB   int64
	AvailableMemoryMB int64

	RegistryConfigPresent bool
	JournalHighlights     []string
}

type PodStatus struct {
	Name   string
	Ready  bool
	Status string
	Reason string
}

type Diagnosis struct {
	Stage          Stage
	EvidenceLines  []string
	PossibleCauses []string
	WhatToCheck    []string
	DetailCommands []string
}

type DiagnosticError struct {
	Err       error
	Stage     Stage
	Context   Context
	Diagnosis *Diagnosis
}

func (e *DiagnosticError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %v", e.Stage.DisplayName(), e.Err)
}

func (e *DiagnosticError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func Wrap(err error, stage Stage, ctx Context, diag *Diagnosis) error {
	if err == nil {
		return nil
	}
	return &DiagnosticError{
		Err:       err,
		Stage:     stage,
		Context:   ctx,
		Diagnosis: diag,
	}
}
