package packagescripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseSavesPulledPlatformVariant(t *testing.T) {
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
cat >/dev/null
: > "$out"
`)
	writeExecutable(t, filepath.Join(tmp, "tosutil"), `#!/usr/bin/env bash
set -euo pipefail
exit 0
`)

	cmd := exec.Command("bash", script)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DOCKER_LOG="+dockerLog,
		"TOS_ACCESS_KEY=test-access-key",
		"TOS_SECRET_KEY=test-secret-key",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("release.sh failed: %v\n%s", err, output)
	}

	logData, err := os.ReadFile(dockerLog)
	if err != nil {
		t.Fatalf("read docker log: %v", err)
	}
	log := string(logData)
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

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write executable %s: %v", path, err)
	}
}
