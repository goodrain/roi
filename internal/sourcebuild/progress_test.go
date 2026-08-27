package sourcebuild

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRenderStepHeader(t *testing.T) {
	t.Parallel()

	got := renderStepHeader(1, 5, "check-cluster")
	want := "[Step 1/5 | CheckCluster] Check cluster status"
	if got != want {
		t.Fatalf("renderStepHeader() = %q, want %q", got, want)
	}
}

func TestDescribeStepLegacyStepsFallbackToDefault(t *testing.T) {
	t.Parallel()

	got := describeStep("deploy-resource-proxy")
	want := stepDescriptor{
		Module: "deploy-resource-proxy",
		Title:  "deploy-resource-proxy",
	}
	if got != want {
		t.Fatalf("describeStep() = %#v, want %#v", got, want)
	}
}

func TestRenderStepSuccess(t *testing.T) {
	t.Parallel()

	got := renderStepSuccess(5, 5, "verify-cnb")
	want := "success: [Step 5/5 | VerifyCNBSetup] Verify CNB setup completed"
	if got != want {
		t.Fatalf("renderStepSuccess() = %q, want %q", got, want)
	}
}

func TestFormatByteProgressIncludesPercentSpeedAndETA(t *testing.T) {
	t.Parallel()

	got := formatByteProgress("Uploading package", 512, 1024, 2*time.Second)
	for _, want := range []string{
		"Uploading package",
		"50.0%",
		"512 B/1.0 KB",
		"256 B/s",
		"ETA: 2s",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatByteProgress() = %q, want %q", got, want)
		}
	}
}

func TestByteProgressCompleteRendersOneHundredPercent(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	progress := newByteProgress("Importing images", 1024, &output)
	progress.interval = time.Hour
	progress.Start()
	progress.Add(512)
	progress.Complete()

	got := output.String()
	if !strings.Contains(got, "Importing images") || !strings.Contains(got, "100.0%") {
		t.Fatalf("progress output = %q, want label and completion", got)
	}
}

func TestByteProgressAbortKeepsLastKnownPosition(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	progress := newByteProgress("Uploading images", 1024, &output)
	progress.interval = time.Hour
	progress.Start()
	progress.Set(256)
	progress.Abort()

	got := output.String()
	if !strings.Contains(got, "25.0%") || strings.Contains(got, "100.0%") {
		t.Fatalf("progress output = %q, want aborted position without completion", got)
	}
}

func TestProgressCountingWriterTracksBytes(t *testing.T) {
	t.Parallel()

	progress := newByteProgress("Copying", 1024, nil)
	writer := progressCountingWriter{progress: progress}
	n, err := writer.Write(make([]byte, 256))
	if err != nil || n != 256 {
		t.Fatalf("Write() = (%d, %v), want (256, nil)", n, err)
	}
	if got := progress.written.Load(); got != 256 {
		t.Fatalf("written = %d, want 256", got)
	}
}

func TestCommandProgressWriterParsesChunkedDDOutputAndPreservesErrors(t *testing.T) {
	t.Parallel()

	progress := newByteProgress("Importing images", 2048, nil)
	writer := newCommandProgressWriter(progress)
	_, _ = writer.Write([]byte("10"))
	_, _ = writer.Write([]byte("24 bytes copied, 1 s\r"))
	_, _ = writer.Write([]byte("1+0 records in\n"))
	_, _ = writer.Write([]byte("ctr: content digest mismatch\n"))
	_, _ = writer.Write([]byte("dd: short read"))
	writer.Flush()

	if got := progress.written.Load(); got != 1024 {
		t.Fatalf("parsed progress = %d, want 1024", got)
	}
	wantError := "ctr: content digest mismatch\ndd: short read"
	if got := writer.ErrorOutput(); got != wantError {
		t.Fatalf("ErrorOutput() = %q, want %q", got, wantError)
	}
}

func TestCommandProgressWriterParsesRawDDCarriageReturnImmediately(t *testing.T) {
	t.Parallel()

	progress := newByteProgress("Uploading package", 4096, nil)
	writer := newCommandProgressWriter(progress)
	_, _ = writer.Write([]byte("2048 bytes copied, 1 s, 2.0 kB/s\r"))

	if got := progress.written.Load(); got != 2048 {
		t.Fatalf("parsed progress = %d, want 2048 before Flush", got)
	}
	if got := writer.ErrorOutput(); got != "" {
		t.Fatalf("ErrorOutput() = %q, raw dd progress must not be treated as an error", got)
	}
}
