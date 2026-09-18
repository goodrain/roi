package nfs

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	exportDiagnosticTimeout  = 8 * time.Second
	exportDiagnosticMaxText  = 2048
	exportDiagnosticMaxPaths = 3
	exportDiagnosticMaxBytes = 64 * 1024
)

var (
	exportFailedPathPattern    = regexp.MustCompile(`(?m)^exportfs:\s+(/[^\r\n]+?)\s+(?:does not support NFS export|requires fsid= for NFS export)\s*$`)
	exportCredentialPattern    = regexp.MustCompile(`(?i)((?:password|passwd|token|secret|api[_-]?key|credentials)\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
	exportAuthorizationPattern = regexp.MustCompile(`(?im)(authorization\s*:\s*)[^\r\n]+`)
	exportURLCredentialPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://|//)[^/\s@]+@`)
	exportPrivateKeyPattern    = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
)

type exportDiagnosticCheck struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type exportDiagnosticBundle struct {
	SchemaVersion    string                  `json:"schema_version"`
	CollectedAt      time.Time               `json:"collected_at"`
	Node             string                  `json:"node,omitempty"`
	ConfiguredPath   string                  `json:"configured_path"`
	ReportedPaths    []string                `json:"reported_paths,omitempty"`
	FailureScope     string                  `json:"failure_scope"`
	Stdout           string                  `json:"stdout,omitempty"`
	Stderr           string                  `json:"stderr,omitempty"`
	Checks           []exportDiagnosticCheck `json:"checks,omitempty"`
	CollectionErrors []string                `json:"collection_errors,omitempty"`
	Truncated        bool                    `json:"truncated"`
}

type exportDiagnosticError struct {
	err    error
	bundle exportDiagnosticBundle
}

func (e *exportDiagnosticError) Error() string {
	detail := e.bundle.Stderr
	if detail == "" {
		detail = e.bundle.Stdout
	}
	return fmt.Sprintf("failed to configure NFS exports for %q: %s; failure scope: %s; export output: %s", e.bundle.ConfiguredPath, sanitizeExportDiagnostic(e.err.Error(), 512), e.bundle.FailureScope, sanitizeExportDiagnostic(detail, 512))
}

func (e *exportDiagnosticError) Unwrap() error { return e.err }

// TelemetryPayload is discovered by the existing step_failed error handler.
func (e *exportDiagnosticError) TelemetryPayload() map[string]interface{} {
	encoded, _ := json.Marshal(e.bundle)
	var payload map[string]interface{}
	_ = json.Unmarshal(encoded, &payload)
	return payload
}

func (s *Service) diagnoseExportFailure(conn scope.SSHConnection, stdout, stderr string, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), exportDiagnosticTimeout)
	defer cancel()
	bundle := collectExportDiagnostics(ctx, conn, s.config.SharePath, stdout, stderr)
	if s.cluster != nil {
		if host := s.cluster.GetNFSServerHost(); host != nil {
			bundle.Node = sanitizeExportDiagnostic(host.Name, 256)
		}
	}
	bundle = boundExportDiagnostics(bundle)
	diagnosticErr := &exportDiagnosticError{err: cause, bundle: bundle}
	logger.Log.Error(diagnosticErr.Error())
	logger.Log.Errorf("NFS export output: stdout=%q stderr=%q", bundle.Stdout, bundle.Stderr)
	for _, check := range bundle.Checks {
		logger.Log.Errorf("NFS export diagnostic [%s] path=%q output=%s error=%q", check.Name, check.Path, check.Output, check.Error)
	}
	if len(bundle.CollectionErrors) > 0 {
		logger.Log.Warnf("NFS export diagnostic incomplete: %s", strings.Join(bundle.CollectionErrors, "; "))
	}
	return diagnosticErr
}

func collectExportDiagnostics(ctx context.Context, conn scope.SSHConnection, configuredPath, stdout, stderr string) exportDiagnosticBundle {
	bundle := exportDiagnosticBundle{
		SchemaVersion:  "nfs-export-diagnostic/v1",
		CollectedAt:    time.Now(),
		ConfiguredPath: sanitizeExportDiagnostic(configuredPath, exportDiagnosticMaxText),
		FailureScope:   "unknown",
		Stdout:         sanitizeExportDiagnostic(stdout, exportDiagnosticMaxText),
		Stderr:         sanitizeExportDiagnostic(stderr, exportDiagnosticMaxText),
		Truncated:      len(stdout) > exportDiagnosticMaxText || len(stderr) > exportDiagnosticMaxText || len(configuredPath) > exportDiagnosticMaxText,
	}

	paths := []string{configuredPath}
	current, different := false, false
	// Only recognized exportfs errors identify a failed path. Other errors stay
	// unknown; filesystem names alone do not establish the root cause.
	for _, match := range exportFailedPathPattern.FindAllStringSubmatch(bundle.Stderr, -1) {
		failedPath := match[1]
		if !validExportDiagnosticPath(failedPath) {
			continue
		}
		if len(bundle.ReportedPaths) == exportDiagnosticMaxPaths {
			bundle.Truncated = true
			break
		}
		bundle.ReportedPaths = append(bundle.ReportedPaths, failedPath)
		if path.Clean(failedPath) == path.Clean(configuredPath) {
			current = true
		} else {
			different = true
		}
		if !containsExportPath(paths, failedPath) {
			if len(paths) < exportDiagnosticMaxPaths {
				paths = append(paths, failedPath)
			} else {
				bundle.Truncated = true
			}
		}
	}
	switch {
	case current && different:
		bundle.FailureScope = "multiple_paths"
	case current:
		bundle.FailureScope = "configured_path"
	case different:
		// A different spelling may also be a symlink. Keep the observation
		// neutral instead of attributing it to a historical/user configuration.
		bundle.FailureScope = "different_path"
	}

	type probe struct{ name, target, command string }
	probes := []probe{
		{name: "kernel", command: "uname -r"},
		{name: "nfs_version", command: `if command -v rpm >/dev/null 2>&1; then rpm -q nfs-utils; elif command -v dpkg-query >/dev/null 2>&1; then dpkg-query -W -f='${Package} ${Version}\n' nfs-kernel-server nfs-common; else echo 'NFS package query unavailable' >&2; exit 127; fi`},
	}
	for _, target := range paths {
		if !validExportDiagnosticPath(target) {
			bundle.CollectionErrors = append(bundle.CollectionErrors, "invalid diagnostic path; skipped inspection")
			continue
		}
		quoted := quoteExportDiagnosticArg(target)
		probes = append(probes,
			probe{"path_metadata", target, "readlink -f -- " + quoted + " && stat -L -c 'type=%F mode=%a uid=%u gid=%g' -- " + quoted},
			probe{"mount", target, "findmnt --json --target " + quoted + " --output TARGET,SOURCE,FSTYPE"},
			probe{"export_entries", target, matchingExportEntriesCommand(target)},
		)
	}
	for _, probe := range probes {
		if ctx.Err() != nil {
			bundle.CollectionErrors = append(bundle.CollectionErrors, "diagnostic collection deadline exceeded; remaining checks skipped")
			break
		}
		output, err := runExportDiagnosticProbe(ctx, conn, probe.name, probe.command)
		check := exportDiagnosticCheck{Name: probe.name, Path: sanitizeExportDiagnostic(probe.target, exportDiagnosticMaxText), Output: sanitizeExportDiagnostic(output, exportDiagnosticMaxText)}
		bundle.Truncated = bundle.Truncated || len(output) > exportDiagnosticMaxText
		if err != nil {
			check.Error = sanitizeExportDiagnostic(err.Error(), 256)
			bundle.CollectionErrors = append(bundle.CollectionErrors, probe.name+": "+check.Error)
		}
		bundle.Checks = append(bundle.Checks, check)
	}
	return boundExportDiagnostics(bundle)
}

func boundExportDiagnostics(bundle exportDiagnosticBundle) exportDiagnosticBundle {
	for {
		encoded, _ := json.Marshal(bundle)
		if len(encoded) <= exportDiagnosticMaxBytes {
			return bundle
		}
		bundle.Truncated = true
		switch {
		case len(bundle.Checks) > 0:
			bundle.Checks = bundle.Checks[:len(bundle.Checks)-1]
		case len(bundle.CollectionErrors) > 0:
			bundle.CollectionErrors = bundle.CollectionErrors[:len(bundle.CollectionErrors)-1]
		default:
			// Fixed-size identity/output fields fit below the budget on their own.
			return bundle
		}
	}
}

func runExportDiagnosticProbe(ctx context.Context, conn scope.SSHConnection, name, command string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Bound remote execution/output, and the caller's wait if SSH itself stalls.
	script := "# roi-nfs-diagnostic:" + name + "\nset -o pipefail\n{ " + command + "; } 2>&1 | head -c 4096"
	bounded := "timeout --kill-after=1s 2s /bin/bash -c " + quoteExportDiagnosticArg(script)
	type result struct {
		output string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		stdout, stderr, err := conn.RunCommand(bounded)
		done <- result{strings.TrimSpace(stdout + "\n" + stderr), err}
	}()
	select {
	case result := <-done:
		return result.output, result.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func matchingExportEntriesCommand(target string) string {
	// Emit only matching file/line references, not whole exports files, client
	// lists, mount options, or unrelated configuration contents.
	return `for file in /etc/exports /etc/exports.d/*.exports; do
  [ -r "$file" ] || continue
  ROI_NFS_DIAGNOSTIC_PATH=` + quoteExportDiagnosticArg(target) + ` awk '
    BEGIN { wanted=ENVIRON["ROI_NFS_DIAGNOSTIC_PATH"] }
    { line=$0; sub(/^[ \t]+/, "", line)
      if ((index(line,wanted)==1 && substr(line,length(wanted)+1,1) ~ /[ \t]/) ||
          (index(line,"\"" wanted "\"")==1 && substr(line,length(wanted)+3,1) ~ /[ \t]/))
        print FILENAME ":" FNR
    }' "$file"
done`
}

func containsExportPath(paths []string, target string) bool {
	for _, existing := range paths {
		if existing == target {
			return true
		}
	}
	return false
}

func validExportDiagnosticPath(value string) bool {
	return path.IsAbs(value) && len(value) <= 4096 && !strings.ContainsAny(value, "\x00\r\n")
}

func quoteExportDiagnosticArg(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func sanitizeExportDiagnostic(value string, limit int) string {
	value = exportPrivateKeyPattern.ReplaceAllString(value, "[redacted]")
	value = exportAuthorizationPattern.ReplaceAllString(value, "$1[redacted]")
	value = exportCredentialPattern.ReplaceAllString(value, "$1[redacted]")
	value = exportURLCredentialPattern.ReplaceAllString(value, "$1[redacted]@")
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value)
	if len(value) > limit {
		value = value[:limit]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
	}
	return strings.TrimSpace(value)
}
