package telemetry

import (
	"errors"
	"fmt"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"sync"
	"testing"
	"time"
)

type fakeSender struct {
	mu      sync.Mutex
	upserts []InstallationUpsert
	events  []EventBatch
}

func (f *fakeSender) UpsertInstallation(req InstallationUpsert) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, req)
	return nil
}

func (f *fakeSender) SendEvents(req EventBatch) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, req)
	return nil
}

func TestSessionTracksFailureLifecycle(t *testing.T) {
	sender := &fakeSender{}
	session := NewSession(sender, Options{
		EID:             "1234567890abcdef1234567890abcdef",
		ROIVersion:      "v1.0.0",
		RainbondVersion: version.RainbondVersion,
		InstallMode:     "single",
		PackageMode:     "offline",
		BootstrapHost:   "node1",
		BootstrapIP:     "172.16.0.169",
		NodeCount:       1,
	})

	session.StartInstall()
	session.StartPhase("prepare", 1, 3)
	session.ReportLog("error", "prepare validation failed")
	session.FailPhase("prepare", errors.New("validation failed"))
	session.FailInstall(errors.New("installation failed"))

	waitForTelemetry(t, func() bool { return sender.upsertCount() >= 3 && sender.eventCount() >= 5 })

	last := sender.lastUpsert()
	if last.Status != StatusFailure {
		t.Fatalf("last upsert status = %q, want %q", last.Status, StatusFailure)
	}
	if last.ErrorStep != "prepare" {
		t.Fatalf("last upsert error step = %q, want %q", last.ErrorStep, "prepare")
	}
	if last.EID != "1234567890abcdef1234567890abcdef" {
		t.Fatalf("last upsert eid = %q, want stable eid", last.EID)
	}

	var eventTypes []string
	var stepStarted bool
	for _, batch := range sender.eventBatches() {
		for _, event := range batch.Events {
			eventTypes = append(eventTypes, event.EventType)
			if event.EventType == EventTypeStepStarted && event.StepCode == "prepare" {
				stepStarted = true
			}
		}
	}

	want := []string{
		EventTypeInstallStarted,
		EventTypeInstallFailed,
		EventTypeStepStarted,
		EventTypeLog,
		EventTypeStepFailed,
	}
	if len(eventTypes) != len(want) {
		t.Fatalf("event types length = %d, want %d (%v)", len(eventTypes), len(want), eventTypes)
	}
	for _, expected := range want {
		if !containsEventType(eventTypes, expected) {
			t.Fatalf("expected event type %q in %v", expected, eventTypes)
		}
	}
	if !stepStarted {
		t.Fatalf("expected step_started event for prepare in %v", sender.eventBatches())
	}
}

type testTelemetryPayloadError struct {
	err     error
	payload map[string]interface{}
}

func (e *testTelemetryPayloadError) Error() string { return e.err.Error() }
func (e *testTelemetryPayloadError) Unwrap() error { return e.err }
func (e *testTelemetryPayloadError) TelemetryPayload() map[string]interface{} {
	return e.payload
}

func TestSessionFailPhaseExtractsDiagnosticPayloadFromWrappedError(t *testing.T) {
	sender := &fakeSender{}
	session := NewSession(sender, Options{EID: "1234567890abcdef1234567890abcdef"})
	session.StartInstall()
	session.StartPhase("rainbond", 1, 1)

	diagnosticErr := &testTelemetryPayloadError{
		err: errors.New("timeout waiting for deployment to be ready"),
		payload: map[string]interface{}{
			"schema_version": "rainbond-deployment-diagnostic/v1",
			"summary": map[string]interface{}{
				"primary_reason": "pvc_unbound",
			},
		},
	}
	wrapped := fmt.Errorf("Rainbond installation failed: %w", diagnosticErr)
	session.FailPhase("rainbond", wrapped)
	session.FailInstall(fmt.Errorf("phase rainbond failed: %w", wrapped))

	var stepPayload map[string]interface{}
	var installPayload map[string]interface{}
	for _, batch := range sender.eventBatches() {
		for _, event := range batch.Events {
			switch event.EventType {
			case EventTypeStepFailed:
				stepPayload = event.Payload
			case EventTypeInstallFailed:
				installPayload = event.Payload
			}
		}
	}

	if stepPayload["schema_version"] != "rainbond-deployment-diagnostic/v1" {
		t.Fatalf("step_failed payload = %#v, want diagnostic payload", stepPayload)
	}
	if installPayload != nil {
		t.Fatalf("install_failed payload = %#v, want nil to avoid duplicate bundle", installPayload)
	}
}

type blockingSender struct {
	block chan struct{}
}

func (b *blockingSender) UpsertInstallation(InstallationUpsert) error {
	<-b.block
	return nil
}

func (b *blockingSender) SendEvents(EventBatch) error {
	<-b.block
	return nil
}

func TestSessionStartInstallDoesNotBlockOnSlowSender(t *testing.T) {
	sender := &blockingSender{block: make(chan struct{})}
	session := NewSession(sender, Options{
		EID: "1234567890abcdef1234567890abcdef",
	})

	done := make(chan struct{})
	go func() {
		session.StartInstall()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("StartInstall() blocked on telemetry sender")
	}

	close(sender.block)
}

func TestSessionFlushWaitsForPendingTelemetry(t *testing.T) {
	sender := &blockingSender{block: make(chan struct{})}
	session := NewSession(sender, Options{
		EID: "1234567890abcdef1234567890abcdef",
	})

	session.StartInstall()

	resultCh := make(chan bool, 1)
	go func() {
		resultCh <- session.Flush(300 * time.Millisecond)
	}()

	time.Sleep(50 * time.Millisecond)
	close(sender.block)

	select {
	case ok := <-resultCh:
		if !ok {
			t.Fatal("Flush() = false, want true after telemetry completes")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Flush() did not return after telemetry completed")
	}
}

func TestCompleteInstallWaitsForTerminalTelemetryDispatch(t *testing.T) {
	sender := &blockingSender{block: make(chan struct{})}
	session := NewSession(sender, Options{
		EID: "1234567890abcdef1234567890abcdef",
	})

	go func() {
		time.Sleep(80 * time.Millisecond)
		close(sender.block)
	}()

	start := time.Now()
	session.CompleteInstall()
	if time.Since(start) < 80*time.Millisecond {
		t.Fatal("CompleteInstall() returned before terminal telemetry finished")
	}
}

type delayedRunningUpsertSender struct {
	mu      sync.Mutex
	upserts []InstallationUpsert
	delay   time.Duration
}

func (d *delayedRunningUpsertSender) UpsertInstallation(req InstallationUpsert) error {
	if req.Status == StatusRunning {
		time.Sleep(d.delay)
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.upserts = append(d.upserts, req)
	return nil
}

func (d *delayedRunningUpsertSender) SendEvents(EventBatch) error { return nil }

func (d *delayedRunningUpsertSender) lastUpsert() InstallationUpsert {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.upserts[len(d.upserts)-1]
}

func TestFailInstallKeepsTerminalFailureAfterPendingAsyncUpserts(t *testing.T) {
	sender := &delayedRunningUpsertSender{delay: 50 * time.Millisecond}
	session := NewSession(sender, Options{
		EID: "1234567890abcdef1234567890abcdef",
	})

	session.StartInstall()
	session.FailInstall(errors.New("installation failed"))

	if ok := session.Flush(500 * time.Millisecond); !ok {
		t.Fatal("Flush() = false, want true after pending telemetry completes")
	}

	last := sender.lastUpsert()
	if last.Status != StatusFailure {
		t.Fatalf("last upsert status = %q, want %q", last.Status, StatusFailure)
	}
}

func TestCompleteInstallKeepsTerminalSuccessAfterPendingAsyncUpserts(t *testing.T) {
	sender := &delayedRunningUpsertSender{delay: 50 * time.Millisecond}
	session := NewSession(sender, Options{
		EID: "1234567890abcdef1234567890abcdef",
	})

	session.StartInstall()
	session.CompleteInstall()

	if ok := session.Flush(500 * time.Millisecond); !ok {
		t.Fatal("Flush() = false, want true after pending telemetry completes")
	}

	last := sender.lastUpsert()
	if last.Status != StatusSuccess {
		t.Fatalf("last upsert status = %q, want %q", last.Status, StatusSuccess)
	}
}

func (f *fakeSender) upsertCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.upserts)
}

func (f *fakeSender) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, batch := range f.events {
		count += len(batch.Events)
	}
	return count
}

func (f *fakeSender) lastUpsert() InstallationUpsert {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.upserts[len(f.upserts)-1]
}

func (f *fakeSender) eventBatches() []EventBatch {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := make([]EventBatch, len(f.events))
	copy(result, f.events)
	return result
}

func waitForTelemetry(t *testing.T, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for asynchronous telemetry")
}

func containsEventType(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
