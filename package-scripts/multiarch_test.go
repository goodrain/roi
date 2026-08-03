package packagescripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMultiArchPackagingScriptsUseFullPlatformContainerdExport(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	outputDir := filepath.Join(tmp, "output")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("mkdir fake bin: %v", err)
	}
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		t.Fatalf("mkdir output: %v", err)
	}

	ctrLog := filepath.Join(tmp, "ctr.log")
	curlLog := filepath.Join(tmp, "curl.log")
	writeExecutable(t, filepath.Join(binDir, "ctr"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CTR_LOG"
case " $* " in
  *" images check --all-platforms "*)
    echo "ctr images check does not support --all-platforms" >&2
    exit 64
    ;;
esac
case " $* " in
  *" images import "*) cat >/dev/null ;;
  *" images list -q "*)
    printf '%s\n' 'registry.example.invalid/rke2-system:v1' 'registry.example.invalid/rke2-runtime:v1'
    ;;
  *" images export "*) printf '%s' 'oci archive' ;;
esac
`)
	writeExecutable(t, filepath.Join(binDir, "curl"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CURL_LOG"
url=""
output=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    http://*|https://*) url="$1" ;;
    -o)
      shift
      output="${1:-}"
      ;;
  esac
  shift || true
done
test -n "$output"
case "$url" in
  *rke2-images.linux-amd64.txt)
    printf '%s\n' \
      'registry.example.invalid/rke2-shared:v1' \
      'registry.example.invalid/rke2-amd64-only:v1' > "$output"
    ;;
  *rke2-images.linux-arm64.txt)
    printf '%s\n' \
      'registry.example.invalid/rke2-shared:v1' \
      'registry.example.invalid/rke2-arm64-only:v1' > "$output"
    ;;
  *)
    echo "unexpected curl URL: $url" >&2
    exit 65
    ;;
esac
`)
	writeExecutable(t, filepath.Join(binDir, "zstd"), `#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "-d" ]; then
  input="${@: -1}"
  cat "$input"
  exit 0
fi
output=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    shift
    output="${1:-}"
  fi
  shift || true
done
test -n "$output"
cat > "$output"
`)

	scripts := []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "package-rke2-images-multiarch.sh",
			env:  []string{"VERSION=v1.30.4+rke2r1"},
			want: "rke2-images-multiarch.tar.zst",
		},
		{
			name: "package-rainbond-images-multiarch.sh",
			env:  []string{"VERSION=v6.9.6-release"},
			want: "rainbond-images-6.9.6-multiarch.tar.zst",
		},
		{
			name: "package-cnb-images-multiarch.sh",
			want: "cnb-images-multiarch.tar.zst",
		},
	}

	for _, tc := range scripts {
		t.Run(tc.name, func(t *testing.T) {
			script, err := filepath.Abs(tc.name)
			if err != nil {
				t.Fatalf("resolve script: %v", err)
			}
			cmd := exec.Command("bash", script)
			cmd.Dir = tmp
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"CTR_BIN="+filepath.Join(binDir, "ctr"),
				"ZSTD_BIN="+filepath.Join(binDir, "zstd"),
				"CURL_BIN="+filepath.Join(binDir, "curl"),
				"CTR_LOG="+ctrLog,
				"CURL_LOG="+curlLog,
				"OUTPUT_DIR="+outputDir,
				"UPLOAD_MULTIARCH=false",
			)
			cmd.Env = append(cmd.Env, tc.env...)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s failed: %v\n%s", tc.name, err, output)
			}
			if _, err := os.Stat(filepath.Join(outputDir, tc.want)); err != nil {
				t.Fatalf("expected output %s: %v", tc.want, err)
			}
		})
	}

	data, err := os.ReadFile(ctrLog)
	if err != nil {
		t.Fatalf("read ctr log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"images pull --all-platforms",
		"images check name==registry.",
		"images export --all-platforms",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("ctr log missing %q:\n%s", want, log)
		}
	}
	for _, want := range []string{
		"v1.30.4%2Brke2r1/rke2-images.linux-amd64.txt",
		"v1.30.4%2Brke2r1/rke2-images.linux-arm64.txt",
	} {
		data, err := os.ReadFile(curlLog)
		if err != nil {
			t.Fatalf("read curl log: %v", err)
		}
		if !strings.Contains(string(data), want) {
			t.Fatalf("curl log missing %q:\n%s", want, data)
		}
	}
	for _, want := range []string{
		"registry.example.invalid/rke2-amd64-only:v1",
		"registry.example.invalid/rke2-arm64-only:v1",
	} {
		if !strings.Contains(log, "images pull --all-platforms "+want) {
			t.Fatalf("ctr log missing architecture-specific RKE2 image %q:\n%s", want, log)
		}
	}
	if got := strings.Count(log, "images pull --all-platforms registry.example.invalid/rke2-shared:v1"); got != 1 {
		t.Fatalf("shared RKE2 image pull count = %d, want 1:\n%s", got, log)
	}
}

func TestMultiArchScriptsDoNotUseDockerSave(t *testing.T) {
	for _, name := range []string{
		"lib/multiarch-images.sh",
		"package-rke2-images-multiarch.sh",
		"package-rainbond-images-multiarch.sh",
		"package-cnb-images-multiarch.sh",
	} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if strings.Contains(string(data), "docker save") {
			t.Fatalf("%s uses docker save for a multiarch archive", name)
		}
	}
}
