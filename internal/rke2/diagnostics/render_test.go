package diagnostics

import (
	"strings"
	"testing"
	"time"
)

func TestBuildDetailCommandsRemoteServer(t *testing.T) {
	t.Parallel()

	cmds := BuildDetailCommands(Context{
		Role:    RoleServer,
		User:    "root",
		Address: "192.168.1.10",
		Host:    "master1",
	}, "rke2-server")

	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, `ssh root@192.168.1.10 "systemctl status rke2-server --no-pager -l"`) {
		t.Fatalf("got commands=%v, want remote systemctl status command", cmds)
	}
	if !strings.Contains(joined, `journalctl -u rke2-server -f`) {
		t.Fatalf("got commands=%v, want remote follow journal command", cmds)
	}
}

func TestBuildDetailCommandsLocalAgent(t *testing.T) {
	t.Parallel()

	cmds := BuildDetailCommands(Context{
		Role:    RoleAgent,
		Address: "127.0.0.1",
		Host:    "localhost",
	}, "rke2-agent")

	joined := strings.Join(cmds, "\n")
	if strings.Contains(joined, "ssh ") {
		t.Fatalf("got commands=%v, want local commands without ssh", cmds)
	}
	if !strings.Contains(joined, "journalctl -u rke2-agent -n 200 --no-pager") {
		t.Fatalf("got commands=%v, want local agent journal command", cmds)
	}
}

func TestRenderProgressWaitAPIReady(t *testing.T) {
	t.Parallel()

	out := RenderProgress(Context{Host: "master1"}, StageWaitAPIReady, ProbeSnapshot{
		ServiceActive:     true,
		KubeconfigExists:  true,
		Port9345Listening: true,
		Port6443Listening: false,
		KubectlOK:         false,
	}, 40*time.Second)

	if !strings.Contains(out, "Host: master1") {
		t.Fatalf("got output=%q, want host header", out)
	}
	if !strings.Contains(out, "Stage: wait api-server") {
		t.Fatalf("got output=%q, want api stage", out)
	}
	if !strings.Contains(out, "service=active") || !strings.Contains(out, "port_6443=not_listening") {
		t.Fatalf("got output=%q, want service and port state", out)
	}
}

func TestRenderProgressWaitKubeSystemPods(t *testing.T) {
	t.Parallel()

	out := RenderProgress(Context{Host: "master1"}, StageWaitKubeSystemPods, ProbeSnapshot{
		KubeSystemTotalPods: 4,
		KubeSystemReadyPods: 2,
		NotReadyPods: []PodStatus{
			{Name: "coredns-abc", Reason: "ImagePullBackOff"},
			{Name: "metrics-server-abc", Reason: "CrashLoopBackOff"},
		},
		ReasonCounts: map[string]int{
			"ImagePullBackOff": 1,
			"CrashLoopBackOff": 1,
		},
	}, 90*time.Second)

	if !strings.Contains(out, "kube-system pods: 2/4 ready") {
		t.Fatalf("got output=%q, want kube-system readiness summary", out)
	}
	if !strings.Contains(out, "coredns-abc") || !strings.Contains(out, "CrashLoopBackOff") {
		t.Fatalf("got output=%q, want not ready pod names and reasons", out)
	}
}

func TestStepProgressReporterEmitsHeadersAndOnlyChangedLines(t *testing.T) {
	t.Parallel()

	var outputs []string
	reporter := NewStepProgressReporter(Context{Host: "master1", StepTitle: "Install first server"}, func(msg string) {
		outputs = append(outputs, msg)
	})

	reporter.Advance(StageWaitServiceActive, ProbeSnapshot{
		ServiceActive:     false,
		KubeconfigExists:  false,
		Port9345Listening: false,
		ServiceStatusLines: []string{
			"Active: activating (auto-restart) since Mon 2026-03-23 22:00:00 CST; 2s ago",
		},
	})
	reporter.Advance(StageWaitServiceActive, ProbeSnapshot{
		ServiceActive:     false,
		KubeconfigExists:  true,
		Port9345Listening: true,
		ServiceStatusLines: []string{
			"Active: activating (start) since Mon 2026-03-23 22:00:04 CST; 1s ago",
		},
	})
	reporter.Advance(StageWaitAPIReady, ProbeSnapshot{
		Port6443Listening: false,
		KubectlOK:         false,
		JournalHighlights: []string{
			"Waiting for API server to become available",
		},
	})

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[InstallFirstServer] Install first server",
		"message: [master1] waiting for rke2-server startup: service inactive, kubeconfig missing, supervisor port :9345 down",
		"stdout: [master1] Active: activating (auto-restart) since Mon 2026-03-23 22:00:00 CST; 2s ago",
		"message: [master1] waiting for rke2-server startup: service inactive, kubeconfig exists, supervisor port :9345 up",
		"stdout: [master1] Active: activating (start) since Mon 2026-03-23 22:00:04 CST; 1s ago",
		"message: [master1] waiting for Kubernetes API: port :6443 down, kubectl failed",
		"stdout: [master1] Waiting for API server to become available",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
	if strings.Contains(joined, "Elapsed:") || strings.Contains(joined, "Host:") || strings.Contains(joined, "Stage:") || strings.Contains(joined, "done") {
		t.Fatalf("got output=%q, want Kubekey-style event output", joined)
	}
}

func TestRenderStepBlockShowsBlockingPodsAndRecentLog(t *testing.T) {
	t.Parallel()

	lines := renderStepLines(Context{Host: "master1"}, StageWaitKubeSystemPods, ProbeSnapshot{
		KubeSystemReadyPods: 2,
		KubeSystemTotalPods: 5,
		NotReadyPods: []PodStatus{
			{Name: "rke2-coredns-abc", Status: "Pending", Reason: "Pending"},
			{Name: "rke2-metrics-server-abc", Status: "ContainerCreating", Reason: "ContainerCreating"},
			{Name: "rke2-snapshot-controller-abc", Status: "ContainerCreating", Reason: "ContainerCreating"},
			{Name: "rke2-canal-abc", Status: "Init:0/2", Reason: "Init:0/2"},
			{Name: "cloud-controller-manager-abc", Status: "Pending", Reason: "Pending"},
			{Name: "kube-proxy-abc", Status: "Running", Reason: "Running"},
		},
		ReasonCounts: map[string]int{
			"ContainerCreating": 2,
			"Init:0/2":          1,
			"Pending":           2,
			"Running":           1,
		},
		JournalHighlights: []string{
			"failed to pull image goodrain.me/rke2-coredns:v1",
		},
	})

	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"message: [master1] waiting for kube-system pods (2/5 ready): rke2-coredns-abc(Pending), rke2-metrics-server-abc(ContainerCreating), rke2-snapshot-controller-abc(ContainerCreating), rke2-canal-abc(Init:0/2), cloud-controller-manager-abc(Pending), +1 more",
		"message: [master1] blocking states: ContainerCreating(2), Init:0/2(1), Pending(2), Running(1)",
		"stdout: [master1] failed to pull image goodrain.me/rke2-coredns:v1",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}

func TestRenderStepLinesPrefersRemoteDialerLog(t *testing.T) {
	t.Parallel()

	lines := renderStepLines(Context{Host: "master1"}, StageWaitKubeSystemPods, ProbeSnapshot{
		KubeSystemReadyPods: 8,
		KubeSystemTotalPods: 15,
		NotReadyPods: []PodStatus{
			{Name: "rke2-canal-abc", Status: "Init:CrashLoopBackOff", Reason: "Init:CrashLoopBackOff"},
		},
		ReasonCounts: map[string]int{"Init:CrashLoopBackOff": 1},
		JournalHighlights: []string{
			`time="2026-06-03T17:02:06+08:00" level=error msg="Remotedialer proxy error; reconnecting..." error="dial tcp 180.184.172.25:9345: connect: connection timed out" url="wss://180.184.172.25:9345/v1-rke2/connect"`,
			"later noisy failed line",
		},
	})

	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Remotedialer proxy error") {
		t.Fatalf("got lines=%q, want remotedialer log", joined)
	}
	if strings.Contains(joined, "stdout: [master1] later noisy failed line") {
		t.Fatalf("got lines=%q, did not want noisy line preferred", joined)
	}
}

func TestRenderFailureSummary(t *testing.T) {
	t.Parallel()

	diag := &Diagnosis{
		Stage:          StageWaitKubeSystemPods,
		EvidenceLines:  []string{"kube-system ready=9/14", "coredns-abc: ImagePullBackOff"},
		PossibleCauses: []string{"Offline images are missing or failed to import."},
		WhatToCheck:    []string{"Confirm required offline images exist."},
		DetailCommands: []string{"journalctl -u rke2-server -n 200 --no-pager"},
	}

	out := RenderFailureSummary(Context{
		Host:      "master1",
		StepTitle: "Install first server",
	}, diag)

	for _, want := range []string{
		"failed: [master1] Install first server timed out",
		"message: [master1] stage: kube-system pods startup",
		"message: [master1] evidence: kube-system ready=9/14",
		"message: [master1] possible cause: Offline images are missing or failed to import.",
		"message: [master1] check: Confirm required offline images exist.",
		"command: [master1] journalctl -u rke2-server -n 200 --no-pager",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("got output=%q, want substring %q", out, want)
		}
	}
}
