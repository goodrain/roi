package packagescripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseSavesPulledPlatformVariant(t *testing.T) {
	log, _, err := runReleaseScript(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"linux/amd64", "linux/arm64"} {
		if !strings.Contains(log, "pull --platform "+platform+" ") {
			t.Fatalf("docker pull did not target %s:\n%s", platform, log)
		}
	}
	for _, command := range strings.Split(strings.TrimSpace(log), "\n") {
		if strings.HasPrefix(command, "save ") && strings.Contains(command, "--platform") {
			t.Fatalf("docker save must not include --platform:\n%s", command)
		}
	}
}

func TestReleaseVerifiesPublishedArchiveForEachArchitecture(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			log, output, err := runReleaseScript(t, "ARCH="+arch)
			if err != nil {
				t.Fatalf("release failed: %v\n%s", err, output)
			}
			name := "rainbond-images-6.12.0-" + arch + ".tar.zst"
			for _, want := range []string{
				"tos cp " + name + " tos://rainbond-pkg/roi/" + name,
				"https://pkg.rainbond.com/roi/" + name,
				"tos cp " + name + ".sha256 tos://rainbond-pkg/roi/" + name + ".sha256",
				"https://pkg.rainbond.com/roi/" + name + ".sha256",
			} {
				if !strings.Contains(log, want) {
					t.Fatalf("missing verified delivery operation %q:\n%s", want, log)
				}
			}
			if !strings.Contains(output, "Verified offline package: "+name) {
				t.Fatalf("verified completion missing: %s", output)
			}
		})
	}
}

func TestReleaseRejectsBadPublicReadback(t *testing.T) {
	for _, failure := range []string{"archive-mismatch", "checksum-mismatch", "network"} {
		t.Run(failure, func(t *testing.T) {
			_, output, err := runReleaseScript(t, "ARCH=arm64", "READBACK_FAILURE="+failure)
			if err == nil {
				t.Fatalf("release accepted %s", failure)
			}
			if strings.Contains(output, "Verified offline package:") {
				t.Fatalf("failed delivery reported success: %s", output)
			}
		})
	}
}

func TestReleaseToleratesStaleCDNReadbackOnlyWhenObjectPreexisted(t *testing.T) {
	_, output, err := runReleaseScript(t, "ARCH=arm64", "TOS_PREEXISTED=true", "READBACK_FAILURE=archive-mismatch")
	if err != nil {
		t.Fatalf("pre-existing object overwrite failed on stale CDN cache: %v\n%s", err, output)
	}
	if !strings.Contains(output, "WARN:") || !strings.Contains(output, "Verified offline package:") {
		t.Fatalf("expected stale-CDN warning and verified output, got:\n%s", output)
	}
}

func TestReleaseRejectsFailedUploads(t *testing.T) {
	for _, failure := range []string{"archive", "checksum"} {
		t.Run(failure, func(t *testing.T) {
			_, output, err := runReleaseScript(t, "ARCH=amd64", "UPLOAD_FAILURE="+failure)
			if err == nil || strings.Contains(output, "Verified offline package:") {
				t.Fatalf("failed %s upload accepted: %v\n%s", failure, err, output)
			}
		})
	}
}

func runReleaseScript(t *testing.T, extraEnv ...string) (string, string, error) {
	t.Helper()
	script, err := filepath.Abs("release.sh")
	if err != nil {
		t.Fatalf("resolve release.sh: %v", err)
	}

	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("create fake bin dir: %v", err)
	}

	dockerLog := filepath.Join(tmp, "docker.log")
	writeExecutable(t, filepath.Join(binDir, "docker"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$DOCKER_LOG"

case "$1" in
  pull)
    shift
    platform=""
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --platform)
          shift
          platform="${1:-}"
          ;;
        --platform=*)
          platform="${1#--platform=}"
          ;;
      esac
      shift || true
    done
    if [ -z "$platform" ]; then
      echo "docker pull missing --platform" >&2
      exit 40
    fi
    ;;
  save)
    shift
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --platform)
          echo "docker save must not include --platform" >&2
          exit 42
          ;;
        --platform=*)
          echo "docker save must not include --platform" >&2
          exit 42
          ;;
      esac
      shift || true
    done
    printf 'fake image archive'
    ;;
  rmi)
    ;;
  *)
    echo "unexpected docker command: $*" >&2
    exit 43
    ;;
esac
`)
	writeExecutable(t, filepath.Join(binDir, "zstd"), `#!/usr/bin/env bash
set -euo pipefail
out=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    shift
    out="${1:-}"
  fi
  shift || true
done
if [ -z "$out" ]; then
  echo "zstd missing -o" >&2
  exit 44
fi
cat > "$out"
`)
	writeExecutable(t, filepath.Join(tmp, "tosutil"), `#!/usr/bin/env bash
set -euo pipefail
if [ "$1" = stat ]; then
  if [ "${TOS_PREEXISTED:-}" = "true" ]; then
    exit 0
  fi
  exit 1
fi
if [ "$1" = cp ]; then
  printf 'tos %s\n' "$*" >> "$DOCKER_LOG"
  case "${UPLOAD_FAILURE:-}:$2" in
    archive:*.tar.zst|checksum:*.sha256) exit 6 ;;
  esac
fi
exit 0
`)
	writeExecutable(t, filepath.Join(binDir, "curl"), `#!/usr/bin/env bash
set -euo pipefail
printf 'curl %s\n' "$*" >> "$DOCKER_LOG"
url="${!#}"
case "${READBACK_FAILURE:-}:$url" in
  network:*) exit 22 ;;
  archive-mismatch:*.tar.zst) printf 'corrupt archive'; exit 0 ;;
  checksum-mismatch:*.sha256) printf 'wrong checksum'; exit 0 ;;
esac
case "$url" in
  *.sha256) cat "${url##*/}" ;;
  *.tar.zst) printf 'fake image archive' ;;
  *) exit 50 ;;
esac
`)

	cmd := exec.Command("bash", script)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DOCKER_LOG="+dockerLog,
		"TOS_ACCESS_KEY=test-access-key",
		"TOS_SECRET_KEY=test-secret-key",
		"VERSION=v6.12.0-release",
		"ARCH=all",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	output, releaseErr := cmd.CombinedOutput()

	logData, err := os.ReadFile(dockerLog)
	if err != nil {
		t.Fatalf("read docker log: %v", err)
	}
	return string(logData), string(output), releaseErr
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write executable %s: %v", path, err)
	}
}
