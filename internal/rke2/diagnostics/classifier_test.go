package diagnostics

import (
	"strings"
	"testing"
)

func TestClassifyFailureImagePull(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{"failed to pull image goodrain.me/foo:bar"},
		ReasonCounts:      map[string]int{"ImagePullBackOff": 1},
	}

	diag := ClassifyFailure(StageWaitKubeSystemPods, Context{Role: RoleServer, Host: "master1"}, snap)
	if diag == nil {
		t.Fatal("expected diagnosis")
	}
	if !containsAny(diag.PossibleCauses, "Offline images are missing", "offline images are missing") {
		t.Fatalf("got causes=%v, want image pull cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureTLS(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{"x509: certificate signed by unknown authority"},
	}

	diag := ClassifyFailure(StageWaitAPIReady, Context{Role: RoleServer, Host: "master1"}, snap)
	if !containsAny(diag.PossibleCauses, "certificate", "TLS") {
		t.Fatalf("got causes=%v, want TLS/certificate cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureDNS(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{"lookup registry.internal on 10.0.0.2:53: no such host"},
	}

	diag := ClassifyFailure(StageWaitAPIReady, Context{Role: RoleServer, Host: "master1"}, snap)
	if !containsAny(diag.PossibleCauses, "DNS", "resolution") {
		t.Fatalf("got causes=%v, want DNS cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureDiskFull(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{"write /var/lib/rancher/rke2/agent/images: no space left on device"},
	}

	diag := ClassifyFailure(StageWaitAPIReady, Context{Role: RoleServer, Host: "master1"}, snap)
	if !containsAny(diag.PossibleCauses, "disk", "space") {
		t.Fatalf("got causes=%v, want disk cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureMemory(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		AvailableMemoryMB: 128,
	}

	diag := ClassifyFailure(StageWaitKubeSystemPods, Context{Role: RoleServer, Host: "master1"}, snap)
	if !containsAny(diag.PossibleCauses, "memory") {
		t.Fatalf("got causes=%v, want memory cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureEtcdTimeout(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{"etcdserver: request timed out", "context deadline exceeded"},
	}

	diag := ClassifyFailure(StageWaitAPIReady, Context{Role: RoleServer, Host: "master1"}, snap)
	if !containsAny(diag.PossibleCauses, "etcd") {
		t.Fatalf("got causes=%v, want etcd cause", diag.PossibleCauses)
	}
}

func TestClassifyFailureRemoteDialerProxyTimeout(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		JournalHighlights: []string{
			`time="2026-06-03T17:02:06+08:00" level=error msg="Remotedialer proxy error; reconnecting..." error="dial tcp 180.184.172.25:9345: connect: connection timed out" url="wss://180.184.172.25:9345/v1-rke2/connect"`,
			`time="2026-06-03T17:04:21+08:00" level=error msg="Failed to connect to proxy. Empty dialer response" error="dial tcp 180.184.172.25:9345: connect: connection timed out"`,
			`WARN dht/RtRefreshManager failed when refreshing routing table`,
		},
		ReasonCounts: map[string]int{"Pending": 6},
	}

	diag := ClassifyFailure(StageWaitKubeSystemPods, Context{Role: RoleServer, Host: "master1"}, snap)
	if diag == nil {
		t.Fatal("expected diagnosis")
	}
	if !containsAny(diag.PossibleCauses, "server endpoint", "9345", "proxy") {
		t.Fatalf("got causes=%v, want server endpoint/proxy cause", diag.PossibleCauses)
	}
	if containsAny(diag.PossibleCauses, "etcd") {
		t.Fatalf("got causes=%v, did not want misleading etcd cause", diag.PossibleCauses)
	}
	if !containsAny(diag.WhatToCheck, "/etc/rancher/rke2/config.yaml", "server:", "9345") {
		t.Fatalf("got checks=%v, want config/server/9345 checks", diag.WhatToCheck)
	}
	if len(diag.EvidenceLines) == 0 || !strings.Contains(strings.ToLower(diag.EvidenceLines[0]), "remotedialer") {
		t.Fatalf("got evidence=%v, want remotedialer evidence first", diag.EvidenceLines)
	}
}

func TestClassifyFailureNodeRegisteredButNotReady(t *testing.T) {
	t.Parallel()

	snap := ProbeSnapshot{
		NodeRegistered: true,
		NodeReady:      false,
	}

	diag := ClassifyFailure(StageWaitNodeReady, Context{Role: RoleAgent, Host: "worker2"}, snap)
	if !containsAny(diag.PossibleCauses, "NotReady", "node") {
		t.Fatalf("got causes=%v, want node ready cause", diag.PossibleCauses)
	}
}

func containsAny(values []string, needles ...string) bool {
	for _, value := range values {
		lower := strings.ToLower(value)
		for _, needle := range needles {
			if strings.Contains(lower, strings.ToLower(needle)) {
				return true
			}
		}
	}
	return false
}
