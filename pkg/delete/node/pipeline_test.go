package node

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDeleteNodeLogsEffectiveInfoByDefault(t *testing.T) {
	logger.InitForTest()

	clusterScope := newDeleteNodeClusterScope()
	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	if err := DeleteNode(clusterScope, "worker1"); err != nil {
		t.Fatalf("DeleteNode() error = %v, want nil", err)
	}

	output := buf.String()
	for _, want := range []string{
		"[worker1] evicting pods from node",
		"[worker1] pods to evict:",
		"[worker1]   - kube-system/kube-proxy-worker1",
		"[worker1] cleaning cluster resources",
		"[worker1] removed node password secret",
		"[worker1] removed Kubernetes node object",
		"[worker1] running uninstall script",
		"[worker1] uninstall completed",
		"[worker1] prune completed",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("DeleteNode() log output = %q, want substring %q", output, want)
		}
	}

	for _, unwanted := range []string{
		"[worker1][1/7]",
		"Phase completed",
		"Deleting node password secret...",
		"Stopping RKE2 service...",
		"Uninstalling RKE2...",
		"WARNING: The following pods will be evicted:",
	} {
		if strings.Contains(output, unwanted) {
			t.Fatalf("DeleteNode() log output = %q, want to omit low-value default log %q", output, unwanted)
		}
	}
}

func TestDeleteNodeShowsDetailedStepsInDebugMode(t *testing.T) {
	logger.Init(logger.Config{
		Debug:   true,
		NoColor: true,
	})

	clusterScope := newDeleteNodeClusterScope()
	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	if err := DeleteNode(clusterScope, "worker1"); err != nil {
		t.Fatalf("DeleteNode() error = %v, want nil", err)
	}

	output := buf.String()
	for _, want := range []string{
		"DEBUG: [worker1][1/7] Validating Node",
		"DEBUG: [worker1][6/7] Stopping RKE2 Service",
		"DEBUG: Deleting node password secret...",
		"DEBUG: [worker1] stopping RKE2 service",
		"DEBUG: [worker1] uninstalling RKE2 (node type: agent)",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("DeleteNode() debug log output = %q, want substring %q", output, want)
		}
	}
}

func TestDrainNodeWithConfirmationDoesNotLogEmptyInfoLines(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		results: map[string]commandResult{
			deleteNodeKubectlCommand("cordon worker1"): {stdout: "node/worker1 cordoned\n"},
			deleteNodePodsCheckCommand("worker1"):      {stdout: "kube-system/kube-proxy-worker1\napp/app-0\n"},
			deleteNodeKubectlCommand("drain worker1 --ignore-daemonsets --delete-emptydir-data --timeout=2m --force"): {stdout: "drained\n"},
		},
	}

	inputFile, err := os.CreateTemp(t.TempDir(), "drain-input-*")
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	if _, err := inputFile.WriteString("y\n"); err != nil {
		t.Fatalf("WriteString() error = %v", err)
	}
	if _, err := inputFile.Seek(0, 0); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	oldStdin := os.Stdin
	os.Stdin = inputFile
	defer func() {
		os.Stdin = oldStdin
		_ = inputFile.Close()
	}()

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	if err := DrainNodeWithConfirmation(conn, "worker1"); err != nil {
		t.Fatalf("DrainNodeWithConfirmation() error = %v, want nil", err)
	}

	output := buf.String()
	if strings.Contains(output, "INFO: \n") {
		t.Fatalf("DrainNodeWithConfirmation() log output = %q, want no empty info log lines", output)
	}
	for _, want := range []string{
		"[worker1] evicting pods from node",
		"[worker1] pods to evict:",
		"[worker1]   - kube-system/kube-proxy-worker1",
		"[worker1]   - app/app-0",
		"[worker1] pod eviction completed",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("DrainNodeWithConfirmation() log output = %q, want substring %q", output, want)
		}
	}
}

func TestDeleteNodeUsesBootstrapServerForClusterCommands(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master2", Address: "10.0.0.12", InternalAddress: "10.0.0.12", User: "root", Password: "secret"},
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret", Bootstrap: true},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master2", "master1"},
			Worker: []string{"worker1"},
		},
	}

	bootstrapConn := &fakeSSHConnection{
		results: map[string]commandResult{
			kubectlGetPersistentVolumesJSONCmd: {stdout: `{"items":[]}`},
			deleteNodeKubectlCommand("delete secret -n kube-system worker1.node-password.rke2 --ignore-not-found"): {stdout: "deleted\n"},
			deleteNodeKubectlCommand("cordon worker1"):                                                             {stdout: "node/worker1 cordoned\n"},
			deleteNodePodsCheckCommand("worker1"):                                                                  {stdout: ""},
			deleteNodeKubectlCommand("delete node worker1 --ignore-not-found --timeout=30s"):                       {stdout: "node \"worker1\" deleted\n"},
		},
	}
	workerConn := &fakeSSHConnection{
		results: map[string]commandResult{
			"systemctl stop rke2-server 2>/dev/null || systemctl stop rke2-agent 2>/dev/null || true": {stdout: ""},
			"/usr/local/bin/rke2-uninstall.sh": {stdout: "cleanup\n"},
		},
	}
	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master1": bootstrapConn,
			"worker1": workerConn,
		},
	}

	if err := DeleteNode(&scope.ClusterScope{Cluster: cluster, SSHManager: manager}, "worker1"); err != nil {
		t.Fatalf("DeleteNode() error = %v, want nil", err)
	}

	if !containsString(manager.connectCalls, "master1") {
		t.Fatalf("connectCalls=%v, want bootstrap server master1", manager.connectCalls)
	}
	if containsString(manager.connectCalls, "master2") {
		t.Fatalf("connectCalls=%v, did not want kubectl commands on first master master2", manager.connectCalls)
	}
	if len(bootstrapConn.commands) == 0 {
		t.Fatal("bootstrap server received no cluster commands")
	}
}

func TestDeleteNodeStopsBeforeUninstallWhenClusterDeleteFails(t *testing.T) {
	logger.InitForTest()

	clusterScope := newDeleteNodeClusterScope()
	masterConn := clusterScope.SSHManager.(*fakeSSHManager).connections["master1"]
	workerConn := clusterScope.SSHManager.(*fakeSSHManager).connections["worker1"]
	masterConn.results[deleteNodeKubectlCommand("delete node worker1 --ignore-not-found --timeout=30s")] = commandResult{
		stderr: "delete failed",
		err:    fmt.Errorf("delete failed"),
	}

	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	err := DeleteNode(clusterScope, "worker1")
	if err == nil {
		t.Fatal("DeleteNode() error = nil, want Kubernetes node delete failure")
	}
	if !strings.Contains(err.Error(), "failed to delete node from cluster") {
		t.Fatalf("DeleteNode() error = %v, want cluster delete failure", err)
	}
	if containsString(workerConn.commands, "systemctl stop rke2-server 2>/dev/null || systemctl stop rke2-agent 2>/dev/null || true") {
		t.Fatalf("worker commands=%v, want to stop before uninstalling target node", workerConn.commands)
	}
}

func newDeleteNodeClusterScope() *scope.ClusterScope {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master1": {
				results: map[string]commandResult{
					kubectlGetPersistentVolumesJSONCmd: {stdout: `{"items":[]}`},
					deleteNodeKubectlCommand("delete secret -n kube-system worker1.node-password.rke2 --ignore-not-found"): {stdout: "deleted\n"},
					deleteNodeKubectlCommand("cordon worker1"):                                                             {stdout: "node/worker1 cordoned\n"},
					deleteNodePodsCheckCommand("worker1"):                                                                  {stdout: "kube-system/kube-proxy-worker1\n"},
					deleteNodeKubectlCommand("drain worker1 --ignore-daemonsets --delete-emptydir-data --timeout=2m --force"): {
						stdout: "node/worker1 drained\n",
					},
					deleteNodeKubectlCommand("delete node worker1 --ignore-not-found --timeout=30s"): {stdout: "node \"worker1\" deleted\n"},
				},
			},
			"worker1": {
				results: map[string]commandResult{
					"systemctl stop rke2-server 2>/dev/null || systemctl stop rke2-agent 2>/dev/null || true": {stdout: ""},
					"/usr/local/bin/rke2-uninstall.sh": {stdout: "cleanup\n"},
				},
			},
		},
	}

	return &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: manager,
	}
}

func deleteNodeKubectlCommand(args string) string {
	return fmt.Sprintf("/var/lib/rancher/rke2/bin/kubectl --kubeconfig /etc/rancher/rke2/rke2.yaml %s", args)
}

func writeDeleteNodeInput(t *testing.T, content string) *os.File {
	t.Helper()

	inputFile, err := os.CreateTemp(t.TempDir(), "delete-node-input-*")
	if err != nil {
		t.Fatalf("CreateTemp() error = %v", err)
	}
	if _, err := inputFile.WriteString(content); err != nil {
		t.Fatalf("WriteString() error = %v", err)
	}
	if _, err := inputFile.Seek(0, 0); err != nil {
		t.Fatalf("Seek() error = %v", err)
	}
	return inputFile
}

func deleteNodePodsCheckCommand(nodeName string) string {
	return fmt.Sprintf(
		"%s | "+
			"%s | "+
			"while read name ns; do "+
			"  owner=$(%s); "+
			"  if [ \"$owner\" != \"DaemonSet\" ]; then echo \"$ns/$name\"; fi; "+
			"done",
		deleteNodeKubectlCommand(fmt.Sprintf("get pods --all-namespaces --field-selector spec.nodeName=%s -o json", nodeName)),
		deleteNodeKubectlCommand(fmt.Sprintf("get pods --all-namespaces --field-selector spec.nodeName=%s -o custom-columns=NAME:.metadata.name,NAMESPACE:.metadata.namespace --no-headers", nodeName)),
		deleteNodeKubectlCommand("get pod $name -n $ns -o jsonpath='{.metadata.ownerReferences[0].kind}'"),
	)
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
