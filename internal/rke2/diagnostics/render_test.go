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
	reporter := NewStepProgressReporter(Context{Host: "master1"}, func(msg string) {
		outputs = append(outputs, msg)
	})

	reporter.Advance(StageWaitServiceActive, ProbeSnapshot{
		ServiceActive:     false,
		KubeconfigExists:  false,
		Port9345Listening: false,
	})
	reporter.Advance(StageWaitServiceActive, ProbeSnapshot{
		ServiceActive:     false,
		KubeconfigExists:  true,
		Port9345Listening: true,
	})
	reporter.Advance(StageWaitAPIReady, ProbeSnapshot{
		Port6443Listening: false,
		KubectlOK:         false,
	})

	joined := strings.Join(outputs, "\n")
	for _, want := range []string{
		"[systemd starting 1/4]",
		"service=inactive",
		"kubeconfig=missing",
		":9345=down",
		"kubeconfig=exists",
		":9345=up",
		"[api ready 2/4]",
		":6443=down",
		"kubectl=failed",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got output=%q, want substring %q", joined, want)
		}
	}
	if strings.Contains(joined, "Elapsed:") || strings.Contains(joined, "Host:") || strings.Contains(joined, "Stage:") {
		t.Fatalf("got output=%q, want step block format without verbose headers", joined)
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
		"RKE2 failed during step: Install first server",
		"Host: master1",
		"Stage: kube-system pods startup",
		"Key evidence:",
		"Possible causes:",
		"What to check:",
		"Detail logs:",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("got output=%q, want substring %q", out, want)
		}
	}
}
