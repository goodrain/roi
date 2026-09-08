package telemetry

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	StatusRunning = "running"
	StatusSuccess = "success"
	StatusFailure = "failure"

	EventTypeInstallStarted = "install_started"
	EventTypeStepStarted    = "step_started"
	EventTypeStepSucceeded  = "step_succeeded"
	EventTypeStepFailed     = "step_failed"
	EventTypeInstallFailed  = "install_failed"
	EventTypeInstallSuccess = "install_succeeded"
	EventTypeLog            = "log"
)

type Sender interface {
	UpsertInstallation(req InstallationUpsert) error
	SendEvents(req EventBatch) error
}

type Options struct {
	EID             string
	EnterpriseName  string
	ROIVersion      string
	RainbondVersion string
	InstallMode     string
	PackageMode     string
	BootstrapHost   string
	BootstrapIP     string
	NodeCount       int
	MasterCount     int
	WorkerCount     int
}

type InstallationUpsert struct {
	InstallID       string     `json:"install_id,omitempty"`
	EID             string     `json:"eid"`
	EnterpriseName  string     `json:"enterprise_name,omitempty"`
	Status          string     `json:"status"`
	CurrentStep     string     `json:"current_step,omitempty"`
	ErrorStep       string     `json:"error_step,omitempty"`
	ErrorMessage    string     `json:"error_message,omitempty"`
	ROIVersion      string     `json:"roi_version,omitempty"`
	RainbondVersion string     `json:"rainbond_version,omitempty"`
	InstallMode     string     `json:"install_mode,omitempty"`
	PackageMode     string     `json:"package_mode,omitempty"`
	BootstrapHost   string     `json:"bootstrap_host,omitempty"`
	BootstrapIP     string     `json:"bootstrap_ip,omitempty"`
	NodeCount       int        `json:"node_count,omitempty"`
	MasterCount     int        `json:"master_count,omitempty"`
	WorkerCount     int        `json:"worker_count,omitempty"`
	StartedAt       time.Time  `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	LastReportedAt  time.Time  `json:"last_reported_at,omitempty"`
}

type EventBatch struct {
	InstallID string  `json:"install_id"`
	EID       string  `json:"eid"`
	Events    []Event `json:"events"`
}

type Event struct {
	EventID    string                 `json:"event_id"`
	EventType  string                 `json:"event_type"`
	StepCode   string                 `json:"step_code,omitempty"`
	Level      string                 `json:"level,omitempty"`
	Message    string                 `json:"message,omitempty"`
	IsError    bool                   `json:"is_error,omitempty"`
	OccurredAt time.Time              `json:"occurred_at"`
	Payload    map[string]interface{} `json:"payload,omitempty"`
}

type noopSender struct{}

func (noopSender) UpsertInstallation(InstallationUpsert) error { return nil }
func (noopSender) SendEvents(EventBatch) error                 { return nil }

type telemetryPayloadProvider interface {
	TelemetryPayload() map[string]interface{}
}

type Session struct {
	mu             sync.Mutex
	sender         Sender
	install        InstallationUpsert
	installID      string
	currentStep    string
	currentStepAt  time.Time
	eventSequence  int
	installStarted bool
	pending        sync.WaitGroup
}

func NewSession(sender Sender, opts Options) *Session {
	if sender == nil {
		sender = noopSender{}
	}

	return &Session{
		sender:    sender,
		installID: strings.ReplaceAll(uuid.New().String(), "-", ""),
		install: InstallationUpsert{
			EID:             strings.TrimSpace(opts.EID),
			EnterpriseName:  strings.TrimSpace(opts.EnterpriseName),
			Status:          StatusRunning,
			ROIVersion:      strings.TrimSpace(opts.ROIVersion),
			RainbondVersion: strings.TrimSpace(opts.RainbondVersion),
			InstallMode:     strings.TrimSpace(opts.InstallMode),
			PackageMode:     strings.TrimSpace(opts.PackageMode),
			BootstrapHost:   strings.TrimSpace(opts.BootstrapHost),
			BootstrapIP:     strings.TrimSpace(opts.BootstrapIP),
			NodeCount:       opts.NodeCount,
			MasterCount:     opts.MasterCount,
			WorkerCount:     opts.WorkerCount,
		},
	}
}

func (s *Session) InstallID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installID
}

func (s *Session) StartInstall() {
	s.mu.Lock()
	if s.installStarted {
		s.mu.Unlock()
		return
	}
	now := time.Now()
	s.installStarted = true
	s.install.Status = StatusRunning
	s.install.StartedAt = now
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeInstallStarted, "", "", "installation started", false, nil)
	s.mu.Unlock()

	s.dispatch(upsert, event)
}

func (s *Session) StartPhase(step string, current, total int) {
	s.mu.Lock()
	now := time.Now()
	s.currentStep = step
	s.currentStepAt = now
	s.install.Status = StatusRunning
	s.install.CurrentStep = step
	s.install.ErrorStep = ""
	s.install.ErrorMessage = ""
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeStepStarted, step, "info", fmt.Sprintf("phase %d/%d started", current, total), false, map[string]interface{}{
		"index": current,
		"total": total,
	})
	s.mu.Unlock()

	s.dispatch(upsert, event)
}

func (s *Session) CompletePhase(step string, duration time.Duration) {
	s.mu.Lock()
	now := time.Now()
	if step != "" {
		s.currentStep = step
	}
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeStepSucceeded, step, "info", "phase completed", false, map[string]interface{}{
		"duration_ms": duration.Milliseconds(),
	})
	s.mu.Unlock()

	s.dispatch(upsert, event)
}

func (s *Session) FailPhase(step string, err error) {
	s.mu.Lock()
	now := time.Now()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.currentStep = step
	s.install.Status = StatusFailure
	s.install.CurrentStep = step
	s.install.ErrorStep = step
	s.install.ErrorMessage = msg
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeStepFailed, step, "error", msg, true, telemetryPayloadFromError(err))
	s.mu.Unlock()

	s.dispatch(upsert, event)
}

func telemetryPayloadFromError(err error) map[string]interface{} {
	if err == nil {
		return nil
	}
	var provider telemetryPayloadProvider
	if !errors.As(err, &provider) || provider == nil {
		return nil
	}
	return provider.TelemetryPayload()
}

func (s *Session) CompleteInstall() {
	s.mu.Lock()
	now := time.Now()
	s.install.Status = StatusSuccess
	s.install.ErrorStep = ""
	s.install.ErrorMessage = ""
	s.install.FinishedAt = &now
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeInstallSuccess, s.currentStep, "info", "installation completed", false, nil)
	s.mu.Unlock()

	s.dispatchSync(upsert, event)
}

func (s *Session) FailInstall(err error) {
	s.mu.Lock()
	now := time.Now()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.install.Status = StatusFailure
	if s.install.ErrorStep == "" {
		s.install.ErrorStep = s.currentStep
	}
	if s.install.ErrorMessage == "" {
		s.install.ErrorMessage = msg
	}
	s.install.FinishedAt = &now
	upsert := s.snapshotLocked(now)
	event := s.newEventLocked(EventTypeInstallFailed, s.currentStep, "error", msg, true, nil)
	s.mu.Unlock()

	s.dispatchSync(upsert, event)
}

func (s *Session) ReportLog(level, message string) {
	s.mu.Lock()
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" || strings.TrimSpace(message) == "" {
		s.mu.Unlock()
		return
	}

	batch := EventBatch{
		InstallID: s.installID,
		EID:       s.install.EID,
		Events: []Event{
			s.newEventLocked(EventTypeLog, s.currentStep, level, message, level == "error" || level == "fatal" || level == "panic", nil),
		},
	}
	s.mu.Unlock()

	s.sendAsync(func() {
		_ = s.sender.SendEvents(batch)
	})
}

func (s *Session) snapshotLocked(now time.Time) InstallationUpsert {
	upsert := s.install
	upsert.InstallID = s.installID
	upsert.LastReportedAt = now
	s.install.LastReportedAt = now
	return upsert
}

func (s *Session) newEventLocked(eventType, step, level, message string, isError bool, payload map[string]interface{}) Event {
	s.eventSequence++
	return Event{
		EventID:    fmt.Sprintf("%s-%06d", s.installID, s.eventSequence),
		EventType:  eventType,
		StepCode:   strings.TrimSpace(step),
		Level:      strings.TrimSpace(level),
		Message:    strings.TrimSpace(message),
		IsError:    isError,
		OccurredAt: time.Now(),
		Payload:    payload,
	}
}

func (s *Session) dispatch(upsert InstallationUpsert, event Event) {
	batch := EventBatch{
		InstallID: s.installID,
		EID:       upsert.EID,
		Events:    []Event{event},
	}
	s.sendAsync(func() {
		_ = s.sender.UpsertInstallation(upsert)
		_ = s.sender.SendEvents(batch)
	})
}

func (s *Session) dispatchSync(upsert InstallationUpsert, event Event) {
	// Preserve telemetry ordering for terminal states. Any earlier async upserts
	// must finish first, otherwise a delayed "running" upsert can overwrite the
	// last observed installation status after we report success/failure.
	s.pending.Wait()

	batch := EventBatch{
		InstallID: s.installID,
		EID:       upsert.EID,
		Events:    []Event{event},
	}
	_ = s.sender.UpsertInstallation(upsert)
	_ = s.sender.SendEvents(batch)
}

func ValidateOptions(opts Options) error {
	if strings.TrimSpace(opts.EID) == "" {
		return errors.New("eid is required")
	}
	return nil
}

func (s *Session) sendAsync(fn func()) {
	if fn == nil {
		return
	}
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		fn()
	}()
}

func (s *Session) Flush(timeout time.Duration) bool {
	if timeout <= 0 {
		s.pending.Wait()
		return true
	}

	done := make(chan struct{})
	go func() {
		s.pending.Wait()
		close(done)
	}()

	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
