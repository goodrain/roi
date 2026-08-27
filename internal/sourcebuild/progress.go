package sourcebuild

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const commandProgressPrefix = "__ROI_BYTE_PROGRESS__"

type stepDescriptor struct {
	Module string
	Title  string
}

func describeStep(step string) stepDescriptor {
	switch step {
	case "check-cluster":
		return stepDescriptor{Module: "CheckCluster", Title: "Check cluster status"}
	case "setup-cnb":
		return stepDescriptor{Module: "SetupCNBPackages", Title: "Set up CNB offline packages"}
	case "distribute-cnb-images":
		return stepDescriptor{Module: "DistributeCNBImages", Title: "Distribute CNB images to chaos nodes"}
	case "load-cnb-images":
		return stepDescriptor{Module: "LoadCNBImages", Title: "Load CNB images on chaos nodes"}
	case "verify-cnb":
		return stepDescriptor{Module: "VerifyCNBSetup", Title: "Verify CNB setup"}
	default:
		return stepDescriptor{Module: step, Title: step}
	}
}

func renderStepHeader(current, total int, step string) string {
	d := describeStep(step)
	return fmt.Sprintf("[Step %d/%d | %s] %s", current, total, d.Module, d.Title)
}

func renderStepSuccess(current, total int, step string) string {
	d := describeStep(step)
	return fmt.Sprintf("success: [Step %d/%d | %s] %s completed", current, total, d.Module, d.Title)
}

func renderStepFailure(current, total int, step, errMsg string) string {
	d := describeStep(step)
	return fmt.Sprintf("failed: [Step %d/%d | %s] %s failed: %s", current, total, d.Module, d.Title, errMsg)
}

type byteProgress struct {
	label    string
	total    int64
	output   io.Writer
	interval time.Duration
	written  atomic.Int64
	started  time.Time
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func newByteProgress(label string, total int64, output io.Writer) *byteProgress {
	if output == nil {
		output = io.Discard
	}
	return &byteProgress{
		label:    label,
		total:    total,
		output:   output,
		interval: time.Second,
	}
}

func (p *byteProgress) Start() {
	p.started = time.Now()
	p.stopCh = make(chan struct{})
	p.doneCh = make(chan struct{})
	p.render(false)

	go func() {
		defer close(p.doneCh)
		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				p.render(false)
			case <-p.stopCh:
				return
			}
		}
	}()
}

func (p *byteProgress) Add(n int64) {
	if n > 0 {
		p.written.Add(n)
	}
}

func (p *byteProgress) Set(n int64) {
	if n < 0 {
		n = 0
	}
	p.written.Store(n)
}

func (p *byteProgress) Complete() {
	if p.total > 0 {
		p.written.Store(p.total)
	}
	p.stop()
}

func (p *byteProgress) Abort() {
	p.stop()
}

func (p *byteProgress) stop() {
	close(p.stopCh)
	<-p.doneCh
	p.render(true)
}

func (p *byteProgress) render(final bool) {
	line := formatByteProgress(p.label, p.written.Load(), p.total, time.Since(p.started))
	if final {
		fmt.Fprintf(p.output, "\r\033[K%s\n", line)
		return
	}
	fmt.Fprintf(p.output, "\r\033[K%s", line)
}

func formatByteProgress(label string, written, total int64, elapsed time.Duration) string {
	if written < 0 {
		written = 0
	}
	if total > 0 && written > total {
		written = total
	}

	seconds := elapsed.Seconds()
	var speed float64
	if seconds > 0 {
		speed = float64(written) / seconds
	}

	if total <= 0 {
		return fmt.Sprintf("    %s: %s transferred, %s/s, ETA ...",
			label, humanizeBytes(written), humanizeBytes(int64(speed)))
	}

	percent := float64(written) / float64(total) * 100
	barWidth := 30
	filled := int(percent / 100 * float64(barWidth))
	if filled > barWidth {
		filled = barWidth
	}
	bar := strings.Repeat("=", filled) + strings.Repeat(" ", barWidth-filled)

	eta := "..."
	if speed > 0 && written < total {
		remaining := time.Duration(float64(total-written) / speed * float64(time.Second))
		if remaining < time.Minute {
			eta = fmt.Sprintf("%.0fs", remaining.Seconds())
		} else {
			eta = fmt.Sprintf("%.1fm", remaining.Minutes())
		}
	} else if written >= total {
		eta = "0s"
	}

	return fmt.Sprintf("    %s: [%s] %.1f%% %s/%s %s/s ETA: %s",
		label, bar, percent, humanizeBytes(written), humanizeBytes(total), humanizeBytes(int64(speed)), eta)
}

type progressCountingWriter struct {
	progress *byteProgress
}

func (w progressCountingWriter) Write(data []byte) (int, error) {
	w.progress.Add(int64(len(data)))
	return len(data), nil
}

type commandProgressWriter struct {
	progress *byteProgress
	pending  string
	errors   strings.Builder
}

func newCommandProgressWriter(progress *byteProgress) *commandProgressWriter {
	return &commandProgressWriter{progress: progress}
}

func (w *commandProgressWriter) Write(data []byte) (int, error) {
	w.pending += strings.ReplaceAll(string(data), "\r", "\n")
	for {
		idx := strings.IndexByte(w.pending, '\n')
		if idx == -1 {
			break
		}
		w.consumeLine(w.pending[:idx])
		w.pending = w.pending[idx+1:]
	}
	return len(data), nil
}

func (w *commandProgressWriter) Flush() {
	if w.pending != "" {
		w.consumeLine(w.pending)
		w.pending = ""
	}
}

func (w *commandProgressWriter) ErrorOutput() string {
	return strings.TrimSpace(w.errors.String())
}

func (w *commandProgressWriter) consumeLine(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if !strings.HasPrefix(line, commandProgressPrefix) {
		fmt.Fprintln(&w.errors, line)
		return
	}

	payload := strings.TrimSpace(strings.TrimPrefix(line, commandProgressPrefix))
	fields := strings.Fields(payload)
	if len(fields) >= 2 && fields[1] == "bytes" {
		if value, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			w.progress.Set(value)
			return
		}
	}
	if len(fields) >= 3 && fields[1] == "records" && (fields[2] == "in" || fields[2] == "out") {
		return
	}
	if payload != "" {
		fmt.Fprintln(&w.errors, payload)
	}
}
