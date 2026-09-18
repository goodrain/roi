package nfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/telemetry"
)

type exportTestConnection struct {
	scope.SSHConnection
	exportErr     error
	exportStderr  string
	probeErr      error
	probeOutput   string
	probeCommands []string
}

func (c *exportTestConnection) RunCommand(command string) (string, string, error) {
	if strings.Contains(command, "roi-nfs-diagnostic:") {
		c.probeCommands = append(c.probeCommands, command)
		if c.probeErr != nil {
			return "", "diagnostic tool unavailable", c.probeErr
		}
		if c.probeOutput != "" {
			return c.probeOutput, "", nil
		}
		switch {
		case strings.Contains(command, "roi-nfs-diagnostic:kernel"):
			return "5.15.0\n", "", nil
		case strings.Contains(command, "roi-nfs-diagnostic:nfs_version"):
			return "nfs-utils 2.6.2\n", "", nil
		case strings.Contains(command, "roi-nfs-diagnostic:mount"):
			return `{"filesystems":[{"target":"/k8s","source":"/dev/vdb1","fstype":"xfs"}]}`, "", nil
		case strings.Contains(command, "roi-nfs-diagnostic:export_entries"):
			return "/etc/exports:4\n", "", nil
		default:
			return "directory mode=755 uid=0 gid=0\n", "", nil
		}
	}
	switch {
	case strings.Contains(command, "systemctl is-active nfs-server"):
		return "inactive\n", "", nil
	case command == "systemctl is-active rpcbind":
		return "active\n", "", nil
	case command == "systemctl start rpcbind && systemctl enable rpcbind", command == "sleep 2", strings.HasPrefix(command, "mkdir -p "):
		return "", "", nil
	default:
		return "", "", fmt.Errorf("unexpected command: %s", command)
	}
}

func (c *exportTestConnection) RunScript(script string) (string, string, error) {
	if strings.Contains(script, "exportfs -ra") {
		return "Export added\n", c.exportStderr, c.exportErr
	}
	return "ok\n", "", nil
}

func captureExportLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger.InitForTest()
	old := logger.Log.Out
	buffer := new(bytes.Buffer)
	logger.Log.SetOutput(buffer)
	t.Cleanup(func() { logger.Log.SetOutput(old) })
	return buffer
}

func exportPayload(t *testing.T, err error) map[string]interface{} {
	t.Helper()
	var provider interface{ TelemetryPayload() map[string]interface{} }
	if !errors.As(err, &provider) {
		t.Fatal("NFS export failures must retain structured diagnostics through wrapped errors")
	}
	return provider.TelemetryPayload()
}

func TestInstallServerCollectsExportFailureContext(t *testing.T) {
	logs := captureExportLogs(t)
	for _, tc := range []struct{ share, failed, scope string }{
		{"/k8s/test", "/k8s/test", "configured_path"},
		{"/nfs-data/k8s", "/k8s/test", "different_path"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			cause := errors.New("exit status 1")
			conn := &exportTestConnection{exportErr: cause, exportStderr: "exportfs: " + tc.failed + " does not support NFS export\n"}
			service := &Service{config: &Config{SharePath: tc.share}}
			err := service.InstallServer(conn)
			if !errors.Is(err, cause) {
				t.Fatalf("original export error was lost: %v", err)
			}
			payload := exportPayload(t, fmt.Errorf("phase nfs failed: %w", err))
			if payload["schema_version"] != "nfs-export-diagnostic/v1" || payload["configured_path"] != tc.share || payload["failure_scope"] != tc.scope {
				t.Fatalf("unexpected diagnostic identity: %+v", payload)
			}
			encoded, _ := json.Marshal(payload)
			for _, want := range []string{tc.failed, "does not support NFS export", "5.15.0", "nfs-utils 2.6.2", "xfs", "/dev/vdb1", "/etc/exports:4"} {
				if !strings.Contains(string(encoded), want) || !strings.Contains(logs.String(), want) {
					t.Fatalf("missing %q in structured payload or terminal diagnostics", want)
				}
			}
			if !strings.Contains(err.Error(), tc.failed) {
				t.Fatalf("final error omits failed path: %v", err)
			}
		})
	}
}

func TestExportDiagnosticCollectionFailurePreservesExportError(t *testing.T) {
	captureExportLogs(t)
	cause := errors.New("exit status 1")
	conn := &exportTestConnection{exportErr: cause, exportStderr: "exportfs: unrelated configuration error", probeErr: errors.New("exit status 127")}
	err := (&Service{config: &Config{SharePath: "/nfs-data/k8s"}}).InstallServer(conn)
	payload := exportPayload(t, err)
	if !errors.Is(err, cause) || payload["failure_scope"] != "unknown" {
		t.Fatalf("must preserve the original failure and avoid guessing a path: %v, %+v", err, payload)
	}
	if errors, ok := payload["collection_errors"].([]interface{}); !ok || len(errors) == 0 {
		t.Fatalf("missing diagnostic collection errors: %+v", payload)
	}
}

func TestSuccessfulNFSExportDoesNotRunDiagnosticProbes(t *testing.T) {
	captureExportLogs(t)
	conn := &exportTestConnection{}
	err := (&Service{config: &Config{SharePath: "/nfs-data/k8s"}}).InstallServer(conn)
	if err != nil || len(conn.probeCommands) != 0 {
		t.Fatalf("successful export must not run failure probes: err=%v commands=%v", err, conn.probeCommands)
	}
}

func TestNFSExportDiagnosticsRedactAndBoundOutput(t *testing.T) {
	logs := captureExportLogs(t)
	conn := &exportTestConnection{
		exportErr:    errors.New("exit status 1"),
		exportStderr: "exportfs: /k8s/test does not support NFS export\npassword=$TEST_PASSWORD\n",
		probeOutput:  "token=$TEST_TOKEN https://user:$TEST_URL_PASSWORD@example.invalid/share\n" + strings.Repeat("details ", 2000),
	}
	err := (&Service{config: &Config{SharePath: "/k8s/test"}}).InstallServer(conn)
	payload := exportPayload(t, err)
	encoded, _ := json.Marshal(payload)
	for _, text := range []string{logs.String(), string(encoded), err.Error()} {
		for _, value := range []string{"$TEST_PASSWORD", "$TEST_TOKEN", "$TEST_URL_PASSWORD"} {
			if strings.Contains(text, value) {
				t.Fatalf("diagnostic output contains an unredacted credential placeholder")
			}
		}
	}
	if len(encoded) > 64*1024 || payload["truncated"] != true {
		t.Fatalf("diagnostic output must be bounded and mark truncation: bytes=%d", len(encoded))
	}
}

type nfsDiagnosticSender struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (*nfsDiagnosticSender) UpsertInstallation(telemetry.InstallationUpsert) error { return nil }
func (s *nfsDiagnosticSender) SendEvents(batch telemetry.EventBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, batch.Events...)
	return nil
}

func TestNFSExportDiagnosticsReachExistingStepFailureTelemetry(t *testing.T) {
	captureExportLogs(t)
	conn := &exportTestConnection{exportErr: errors.New("exit status 1"), exportStderr: "exportfs: /k8s/test does not support NFS export"}
	err := (&Service{config: &Config{SharePath: "/k8s/test"}}).InstallServer(conn)
	sender := &nfsDiagnosticSender{}
	session := telemetry.NewSession(sender, telemetry.Options{EID: "test-enterprise"})
	session.FailPhase("nfs", fmt.Errorf("failed to setup NFS server: %w", err))
	if !session.Flush(time.Second) {
		t.Fatal("telemetry did not flush")
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.events) != 1 || sender.events[0].Payload["schema_version"] != "nfs-export-diagnostic/v1" {
		t.Fatalf("NFS step_failed event must contain the diagnostic bundle: %+v", sender.events)
	}
}

func TestExportDiagnosticsBoundEncodedPayload(t *testing.T) {
	captureExportLogs(t)
	conn := &exportTestConnection{exportErr: errors.New("exit status 1"), exportStderr: "exportfs: /k8s/test does not support NFS export", probeOutput: strings.Repeat("<", 5000)}
	err := (&Service{config: &Config{SharePath: "/nfs-data/k8s"}}).InstallServer(conn)
	encoded, _ := json.Marshal(exportPayload(t, err))
	if len(encoded) > 64*1024 {
		t.Fatalf("encoded diagnostic payload too large: %d bytes", len(encoded))
	}
}

type stalledExportConnection struct {
	scope.SSHConnection
	release chan struct{}
	calls   atomic.Int32
}

func (c *stalledExportConnection) RunCommand(string) (string, string, error) {
	c.calls.Add(1)
	<-c.release
	return "", "", nil
}

func TestExportDiagnosticsStopWaitingWhenSSHStalls(t *testing.T) {
	conn := &stalledExportConnection{release: make(chan struct{})}
	defer close(conn.release)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	bundle := collectExportDiagnostics(ctx, conn, "/k8s/test", "", "exportfs: /k8s/test does not support NFS export")
	if time.Since(started) > time.Second || conn.calls.Load() != 1 || len(bundle.CollectionErrors) == 0 {
		t.Fatalf("stalled SSH must stop collection with partial diagnostics: %+v", bundle)
	}
	if bundle.FailureScope != "configured_path" || !strings.Contains(bundle.Stderr, "does not support") {
		t.Fatal("timeout lost original export evidence")
	}
}

func TestExportDiagnosticPathsAreShellQuoted(t *testing.T) {
	directory := t.TempDir()
	target := "/data/a ' $(touch INJECTED) `touch INJECTED`"
	command := exec.Command("bash", "-c", "printf '%s' "+quoteExportDiagnosticArg(target))
	command.Dir = directory
	out, err := command.Output()
	if err != nil || string(out) != target {
		t.Fatalf("path was not preserved as a literal: %q, %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(directory, "INJECTED")); !os.IsNotExist(err) {
		t.Fatal("path executed a shell substitution")
	}
}

func TestExportEntryCollectionOnlyEmitsMatchingFileReferences(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "exports")
	contents := "# unrelated comment\n/other/path *(rw)\n/k8s/test *(rw,sync)\n/k8s/test-old *(rw)\n\"/k8s/test\" *(ro)\n"
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(matchingExportEntriesCommand("/k8s/test"), "/etc/exports /etc/exports.d/*.exports", quoteExportDiagnosticArg(file), 1)
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("export reference collection failed: %s, %v", out, err)
	}
	want := file + ":3\n" + file + ":5\n"
	if string(out) != want {
		t.Fatalf("got %q, want file/line references only: %q", out, want)
	}
}

func TestExportDiagnosticMixedAndMissingPathsRemainExplicit(t *testing.T) {
	ctx := context.Background()
	conn := &exportTestConnection{}
	bundle := collectExportDiagnostics(ctx, conn, "/k8s/test", "", "exportfs: /k8s/test does not support NFS export\nexportfs: /other/share does not support NFS export\n")
	if bundle.FailureScope != "multiple_paths" || len(bundle.ReportedPaths) != 2 {
		t.Fatalf("unexpected path classification: %+v", bundle)
	}
	bundle = collectExportDiagnostics(ctx, conn, "invalid\npath", "", "unrecognized exportfs error")
	if bundle.FailureScope != "unknown" || len(bundle.CollectionErrors) == 0 {
		t.Fatalf("must not guess unknown/invalid paths: %+v", bundle)
	}
}
