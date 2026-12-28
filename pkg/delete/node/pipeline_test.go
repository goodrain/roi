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
		"DEBUG: [worker1][4/7] Stopping RKE2 Service",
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
	workerConn := successfulDeleteNodeWorkerConnection()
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

func TestDeleteNodeCleansRemoteBeforeClusterDeleteFailure(t *testing.T) {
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
	if !containsCommandPart(workerConn.commands, "systemctl") || !containsCommandPart(workerConn.commands, "rke2-uninstall.sh") {
		t.Fatalf("worker commands=%v, want remote cleanup before deleting the Kubernetes node", workerConn.commands)
	}
}

func TestStopRKE2ServiceReturnsCommandFailure(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(string) (string, string, error) {
			return "", "permission denied", fmt.Errorf("exit status 1")
		},
	}

	err := StopRKE2Service(conn, "worker1")
	if err == nil {
		t.Fatal("StopRKE2Service() error = nil, want stop failure")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("StopRKE2Service() error = %v, want command stderr", err)
	}
}

func TestStopRKE2ServiceReturnsVerificationFailure(t *testing.T) {
	logger.InitForTest()

	commandCount := 0
	conn := &fakeSSHConnection{
		runCommand: func(string) (string, string, error) {
			commandCount++
			if commandCount == 1 {
				return "", "", nil
			}
			return "", "rke2-agent is still active", fmt.Errorf("exit status 1")
		},
	}

	err := StopRKE2Service(conn, "worker1")
	if err == nil {
		t.Fatal("StopRKE2Service() error = nil, want verification failure")
	}
	if !strings.Contains(err.Error(), "rke2-agent is still active") {
		t.Fatalf("StopRKE2Service() error = %v, want active service details", err)
	}
}

func TestUninstallRKE2ReturnsScriptFailure(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(cmd string) (string, string, error) {
			if strings.Contains(cmd, "rke2-uninstall.sh") {
				return "partial cleanup", "filesystem busy", fmt.Errorf("exit status 1")
			}
			return "", "", nil
		},
	}

	err := UninstallRKE2(conn, "worker1", "agent")
	if err == nil {
		t.Fatal("UninstallRKE2() error = nil, want uninstall failure")
	}
	if !strings.Contains(err.Error(), "filesystem busy") {
		t.Fatalf("UninstallRKE2() error = %v, want command stderr", err)
	}
}

func TestUninstallRKE2AllowsAlreadyUninstalledNodeAndVerifiesService(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(string) (string, string, error) {
			return "", "", nil
		},
	}

	if err := UninstallRKE2(conn, "worker1", "agent"); err != nil {
		t.Fatalf("UninstallRKE2() error = %v, want already-uninstalled node to succeed", err)
	}
	if !containsCommandPart(conn.commands, "if [ -x /usr/local/bin/rke2-uninstall.sh ]") {
		t.Fatalf("commands=%v, want missing uninstall script to be treated as already uninstalled", conn.commands)
	}
	if got := countCommandPart(conn.commands, "systemctl is-active"); got == 0 {
		t.Fatalf("commands=%v, want post-uninstall service verification", conn.commands)
	}
	if !containsCommandPart(conn.commands, "99-rainbond-apparmor.conf") {
		t.Fatalf("commands=%v, want ROI-managed AppArmor sysctl cleanup during uninstall", conn.commands)
	}
}

func TestUninstallRKE2UnmasksServerServiceForAgent(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(string) (string, string, error) {
			return "", "", nil
		},
	}

	if err := UninstallRKE2(conn, "worker1", "agent"); err != nil {
		t.Fatalf("UninstallRKE2() error = %v, want nil", err)
	}
	for _, want := range []string{
		"systemctl unmask rke2-server",
		"systemctl daemon-reload",
	} {
		if !containsCommandPart(conn.commands, want) {
			t.Fatalf("commands=%v, want %q after agent uninstall", conn.commands, want)
		}
	}
}

func TestUninstallRKE2ReportsServerServiceUnmaskFailure(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(cmd string) (string, string, error) {
			if strings.Contains(cmd, "systemctl unmask rke2-server") {
				return "", "permission denied", fmt.Errorf("exit status 1")
			}
			return "", "", nil
		},
	}

	err := UninstallRKE2(conn, "worker1", "agent")
	if err == nil {
		t.Fatal("UninstallRKE2() error = nil, want unmask failure")
	}
	for _, want := range []string{"failed to restore RKE2 service state", "permission denied"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("UninstallRKE2() error = %v, want substring %q", err, want)
		}
	}
}

func TestUninstallRKE2FailsWhenServiceRemainsActive(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(cmd string) (string, string, error) {
			if strings.Contains(cmd, "rke2-uninstall.sh") {
				return "cleanup complete", "", nil
			}
			return "", "rke2-agent is still active", fmt.Errorf("exit status 1")
		},
	}

	err := UninstallRKE2(conn, "worker1", "agent")
	if err == nil {
		t.Fatal("UninstallRKE2() error = nil, want active service verification failure")
	}
	for _, want := range []string{"failed to verify RKE2 uninstall", "rke2-agent is still active"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("UninstallRKE2() error = %v, want substring %q", err, want)
		}
	}
}

func TestUninstallRKE2PropagatesAppArmorCleanupFailure(t *testing.T) {
	logger.InitForTest()

	conn := &fakeSSHConnection{
		runCommand: func(cmd string) (string, string, error) {
			if strings.Contains(cmd, "99-rainbond-apparmor.conf") {
				return "", "failed to remove /etc/sysctl.d/99-rainbond-apparmor.conf", fmt.Errorf("exit status 1")
			}
			return "", "", nil
		},
	}

	err := UninstallRKE2(conn, "worker1", "agent")
	if err == nil {
		t.Fatal("UninstallRKE2() error = nil, want cleanup error propagated")
	}
	if !strings.Contains(err.Error(), "failed to clean up ROI-managed AppArmor sysctl configuration") {
		t.Fatalf("UninstallRKE2() error = %v, want AppArmor cleanup error", err)
	}
}

func TestDeleteNodeDoesNotDeleteClusterResourcesWhenStopFails(t *testing.T) {
	logger.InitForTest()

	clusterScope := newDeleteNodeClusterScope()
	manager := clusterScope.SSHManager.(*fakeSSHManager)
	masterConn := manager.connections["master1"]
	workerConn := manager.connections["worker1"]
	workerConn.runCommand = func(cmd string) (string, string, error) {
		if strings.Contains(cmd, "systemctl") {
			return "", "stop denied", fmt.Errorf("exit status 1")
		}
		return "", "", nil
	}

	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	err := DeleteNode(clusterScope, "worker1")
	if err == nil || !strings.Contains(err.Error(), "failed to stop RKE2 service") {
		t.Fatalf("DeleteNode() error = %v, want stop failure", err)
	}
	assertRetryGuidance(t, err)
	assertClusterDeleteCommandsAbsent(t, masterConn.commands)
}

func TestDeleteNodeDoesNotDeleteClusterResourcesWhenUninstallFails(t *testing.T) {
	logger.InitForTest()

	clusterScope := newDeleteNodeClusterScope()
	manager := clusterScope.SSHManager.(*fakeSSHManager)
	masterConn := manager.connections["master1"]
	workerConn := manager.connections["worker1"]
	workerConn.runCommand = func(cmd string) (string, string, error) {
		if strings.Contains(cmd, "rke2-uninstall.sh") {
			return "", "uninstall failed", fmt.Errorf("exit status 1")
		}
		return "", "", nil
	}

	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	err := DeleteNode(clusterScope, "worker1")
	if err == nil || !strings.Contains(err.Error(), "failed to uninstall RKE2") {
		t.Fatalf("DeleteNode() error = %v, want uninstall failure", err)
	}
	assertRetryGuidance(t, err)
	assertClusterDeleteCommandsAbsent(t, masterConn.commands)
}

func TestDeleteNodeCompletesRemoteCleanupBeforeDeletingClusterResources(t *testing.T) {
	logger.InitForTest()

	clusterScope := newDeleteNodeClusterScope()
	manager := clusterScope.SSHManager.(*fakeSSHManager)
	masterConn := manager.connections["master1"]
	workerConn := manager.connections["worker1"]
	remoteCleanupComplete := false
	uninstallStarted := false
	workerConn.runCommand = func(cmd string) (string, string, error) {
		if strings.Contains(cmd, "rke2-uninstall.sh") {
			uninstallStarted = true
			return "cleanup\n", "", nil
		}
		if uninstallStarted && strings.Contains(cmd, "systemctl is-active") {
			remoteCleanupComplete = true
		}
		return "", "", nil
	}
	masterConn.runCommand = func(cmd string) (string, string, error) {
		if strings.Contains(cmd, "delete secret") && !remoteCleanupComplete {
			return "", "remote cleanup is incomplete", fmt.Errorf("cluster cleanup started too early")
		}
		result, ok := masterConn.results[cmd]
		if !ok {
			return "", "", fmt.Errorf("unexpected command: %s", cmd)
		}
		return result.stdout, result.stderr, result.err
	}

	stdinFile := writeDeleteNodeInput(t, "y\n")
	oldStdin := os.Stdin
	os.Stdin = stdinFile
	defer func() {
		os.Stdin = oldStdin
		_ = stdinFile.Close()
	}()

	if err := DeleteNode(clusterScope, "worker1"); err != nil {
		t.Fatalf("DeleteNode() error = %v, want strict remote-first cleanup", err)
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
			"worker1": successfulDeleteNodeWorkerConnection(),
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

func successfulDeleteNodeWorkerConnection() *fakeSSHConnection {
	return &fakeSSHConnection{
		runCommand: func(cmd string) (string, string, error) {
			if strings.Contains(cmd, "rke2-uninstall.sh") {
				return "cleanup\n", "", nil
			}
			return "", "", nil
		},
	}
}

func containsCommandPart(commands []string, part string) bool {
	return countCommandPart(commands, part) > 0
}

func countCommandPart(commands []string, part string) int {
	count := 0
	for _, command := range commands {
		if strings.Contains(command, part) {
			count++
		}
	}
	return count
}

func assertClusterDeleteCommandsAbsent(t *testing.T, commands []string) {
	t.Helper()
	for _, part := range []string{"delete secret", "delete node worker1"} {
		if containsCommandPart(commands, part) {
			t.Fatalf("cluster commands=%v, did not want %q after remote cleanup failure", commands, part)
		}
	}
}

func assertRetryGuidance(t *testing.T, err error) {
	t.Helper()
	for _, want := range []string{"remains cordoned", "configuration is unchanged", "retry prune", "systemctl start rke2-agent", "kubectl uncordon"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want retry guidance substring %q", err, want)
		}
	}
}
