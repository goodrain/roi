package packagescripts

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRKE2PackagingScriptSupportsArchitectureArgument(t *testing.T) {
	tests := []struct {
		arch       string
		outputName string
		wantPull   string
		wantExport string
	}{
		{
			arch:       "amd64",
			outputName: "rke2-images.linux-amd64.tar.zst",
			wantPull:   "images pull --platform linux/amd64",
			wantExport: "images export --platform linux/amd64",
		},
		{
			arch:       "arm64",
			outputName: "rke2-images.linux-arm64.tar.zst",
			wantPull:   "images pull --platform linux/arm64",
			wantExport: "images export --platform linux/arm64",
		},
		{
			arch:       "all",
			outputName: "rke2-images-multiarch.tar.zst",
			wantPull:   "images pull --all-platforms",
			wantExport: "images export --all-platforms --skip-manifest-json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.arch, func(t *testing.T) {
			logs := runPackagingScript(t, "package-rke2-images-multiarch.sh", tt.arch, tt.outputName)
			if !strings.Contains(logs.ctr, tt.wantPull) {
				t.Fatalf("ctr log missing pull command %q:\n%s", tt.wantPull, logs.ctr)
			}
			if !strings.Contains(logs.ctr, tt.wantExport) {
				t.Fatalf("ctr log missing export command %q:\n%s", tt.wantExport, logs.ctr)
			}
		})
	}
}

func TestRKE2PackagingScriptRejectsInvalidArchitecture(t *testing.T) {
	script, err := filepath.Abs("package-rke2-images-multiarch.sh")
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}

	for _, args := range [][]string{nil, {"s390x"}, {"amd64", "arm64"}} {
		cmdArgs := append([]string{script}, args...)
		cmd := exec.Command("bash", cmdArgs...)
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("args %v succeeded, want usage error", args)
		}
		if !strings.Contains(string(output), "Usage:") || !strings.Contains(string(output), "amd64|arm64|all") {
			t.Fatalf("args %v output = %q, want usage", args, output)
		}
	}
}

func TestRainbondPackagingScriptSupportsArchitectureArgumentAndUploadsTOS(t *testing.T) {
	tests := []struct {
		arch       string
		outputName string
		wantPull   string
		wantExport string
	}{
		{
			arch:       "amd64",
			outputName: "rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-amd64.tar.zst",
			wantPull:   "images pull --platform linux/amd64",
			wantExport: "images export --platform linux/amd64",
		},
		{
			arch:       "arm64",
			outputName: "rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-arm64.tar.zst",
			wantPull:   "images pull --platform linux/arm64",
			wantExport: "images export --platform linux/arm64",
		},
		{
			arch:       "all",
			outputName: "rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-multiarch.tar.zst",
			wantPull:   "images pull --all-platforms",
			wantExport: "images export --all-platforms --skip-manifest-json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.arch, func(t *testing.T) {
			logs := runPackagingScript(t, "package-rainbond-images-multiarch.sh", tt.arch, tt.outputName)
			if got := strings.Count(logs.ctr, "images pull "); got != 18 {
				t.Fatalf("Rainbond image pull count = %d, want 18:\n%s", got, logs.ctr)
			}
			for _, want := range []string{tt.wantPull, tt.wantExport, "images remove --sync"} {
				if !strings.Contains(logs.ctr, want) {
					t.Fatalf("ctr log missing %q:\n%s", want, logs.ctr)
				}
			}
			wantUpload := "cp " + tt.outputName + " tos://rainbond-pkg/roi/" + tt.outputName
			if !strings.Contains(logs.tos, wantUpload) {
				t.Fatalf("tosutil log missing %q:\n%s", wantUpload, logs.tos)
			}
		})
	}
}

func TestRainbondPackagingScriptUploadOptions(t *testing.T) {
	name := "rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-amd64.tar.zst"
	script := "package-rainbond-images-multiarch.sh"

	skipped := runPackagingScript(t, script, "amd64", name, "SKIP_UPLOAD=true")
	if skipped.tos != "" {
		t.Fatalf("SKIP_UPLOAD still called tosutil:\n%s", skipped.tos)
	}

	internal := runPackagingScript(t, script, "amd64", name, "TOS_ENDPOINT=tos-cn-beijing.ivolces.com")
	if !strings.Contains(internal.tos, "-e tos-cn-beijing.ivolces.com") {
		t.Fatalf("tosutil log missing the endpoint override:\n%s", internal.tos)
	}

	noKeys := runPackagingScript(t, script, "amd64", name, "TOS_ACCESS_KEY=", "TOS_SECRET_KEY=")
	if strings.Contains(noKeys.tos, "config") {
		t.Fatalf("tosutil was reconfigured without keys:\n%s", noKeys.tos)
	}
	if !strings.Contains(noKeys.tos, "cp "+name) {
		t.Fatalf("tosutil log missing the upload:\n%s", noKeys.tos)
	}
}

func TestRainbondPackagingScriptRejectsInvalidArchitecture(t *testing.T) {
	script, err := filepath.Abs("package-rainbond-images-multiarch.sh")
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}

	for _, args := range [][]string{nil, {"s390x"}, {"amd64", "arm64"}} {
		cmdArgs := append([]string{script}, args...)
		cmd := exec.Command("bash", cmdArgs...)
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("args %v succeeded, want usage error", args)
		}
		if !strings.Contains(string(output), "Usage:") || !strings.Contains(string(output), "amd64|arm64|all") {
			t.Fatalf("args %v output = %q, want usage", args, output)
		}
	}
}

func TestRainbondPackagingScriptDoesNotCheckHostPlatformAfterPlatformPull(t *testing.T) {
	logs := runPackagingScript(t, "package-rainbond-images-multiarch.sh", "arm64", "rainbond-images-"+version.NormalizeRainbondArtifactVersion(version.RainbondVersion)+"-arm64.tar.zst")
	if strings.Contains(logs.ctr, "images check ") {
		t.Fatalf("Rainbond packaging checks the host platform after an arm64 pull:\n%s", logs.ctr)
	}
}

func TestCalicoPackagingScriptSupportsArchitectureArgument(t *testing.T) {
	tests := []struct {
		arch       string
		outputName string
		wantPull   string
		wantExport string
	}{
		{
			arch:       "amd64",
			outputName: "rke2-images-calico.linux-amd64.tar.zst",
			wantPull:   "images pull --platform linux/amd64",
			wantExport: "images export --platform linux/amd64",
		},
		{
			arch:       "arm64",
			outputName: "rke2-images-calico.linux-arm64.tar.zst",
			wantPull:   "images pull --platform linux/arm64",
			wantExport: "images export --platform linux/arm64",
		},
		{
			arch:       "all",
			outputName: "rke2-images-calico-multiarch.tar.zst",
			wantPull:   "images pull --all-platforms",
			wantExport: "images export --all-platforms --skip-manifest-json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.arch, func(t *testing.T) {
			logs := runPackagingScript(t, "package-calico-images-multiarch.sh", tt.arch, tt.outputName)
			if got := strings.Count(logs.ctr, "images pull "); got != 18 {
				t.Fatalf("Calico image pull count = %d, want 18:\n%s", got, logs.ctr)
			}
			for _, want := range []string{
				tt.wantPull,
				tt.wantExport,
				"docker.io/rancher/mirrored-calico-node:v3.28.1",
				"docker.io/rancher/mirrored-calico-operator:v1.30.7",
				"images remove --sync",
			} {
				if !strings.Contains(logs.ctr, want) {
					t.Fatalf("ctr log missing %q:\n%s", want, logs.ctr)
				}
			}
			for _, component := range []string{"ctl", "kube-controllers", "typha", "node", "pod2daemon-flexvol", "cni", "apiserver"} {
				prefix := "docker.io/rancher/mirrored-calico-"
				if !strings.Contains(logs.ctr, prefix+component+":v3.26.3") {
					t.Fatalf("missing legacy component %s", component)
				}
			}
			for _, component := range []string{"csi", "node-driver-registrar"} {
				if strings.Contains(logs.ctr, "mirrored-calico-"+component+":v3.26.3") {
					t.Fatalf("disabled CSI component %s must not be packaged for v3.26.3", component)
				}
			}
		})
	}
}

func TestCalicoPackagingScriptRejectsInvalidArchitecture(t *testing.T) {
	script, err := filepath.Abs("package-calico-images-multiarch.sh")
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}

	for _, args := range [][]string{nil, {"s390x"}, {"amd64", "arm64"}} {
		cmdArgs := append([]string{script}, args...)
		cmd := exec.Command("bash", cmdArgs...)
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("args %v succeeded, want usage error", args)
		}
		if !strings.Contains(string(output), "Usage:") || !strings.Contains(string(output), "amd64|arm64|all") {
			t.Fatalf("args %v output = %q, want usage", args, output)
		}
	}
}

type packagingLogs struct {
	ctr string
	tos string
}

func runPackagingScript(t *testing.T, scriptName, arch, outputName string, extraEnv ...string) packagingLogs {
	t.Helper()

	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("mkdir fake bin: %v", err)
	}

	ctrLog := filepath.Join(tmp, "ctr.log")
	tosLog := filepath.Join(tmp, "tos.log")
	writeExecutable(t, filepath.Join(binDir, "ctr"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CTR_LOG"
case " $* " in
  *" images export "*) printf '%s' 'oci archive' ;;
esac
`)
	writeExecutable(t, filepath.Join(binDir, "sudo"), `#!/usr/bin/env bash
set -euo pipefail
exec "$@"
`)
	writeExecutable(t, filepath.Join(binDir, "zstd"), `#!/usr/bin/env bash
set -euo pipefail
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
	writeExecutable(t, filepath.Join(binDir, "tosutil"), `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$TOS_LOG"
`)

	script, err := filepath.Abs(scriptName)
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}
	cmd := exec.Command("bash", script, arch)
	cmd.Dir = tmp
	cmd.Env = []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"CTR_LOG=" + ctrLog,
		"TOS_LOG=" + tosLog,
		"TOSUTIL_BIN=" + filepath.Join(binDir, "tosutil"),
		"TOS_ACCESS_KEY=test-access-key",
		"TOS_SECRET_KEY=test-secret-key",
		"VERSION=" + version.RainbondVersion,
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v\n%s", err, output)
	}

	if _, err := os.Stat(filepath.Join(tmp, outputName)); err != nil {
		t.Fatalf("expected output %s: %v", outputName, err)
	}
	ctrData, err := os.ReadFile(ctrLog)
	if err != nil {
		t.Fatalf("read ctr log: %v", err)
	}
	tosData, err := os.ReadFile(tosLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read tosutil log: %v", err)
	}
	return packagingLogs{ctr: string(ctrData), tos: string(tosData)}
}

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
	writeExecutable(t, filepath.Join(binDir, "sudo"), `#!/usr/bin/env bash
set -euo pipefail
exec "$@"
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
	writeExecutable(t, filepath.Join(tmp, "tosutil"), `#!/usr/bin/env bash
set -euo pipefail
exit 0
`)

	scripts := []struct {
		name            string
		args            []string
		env             []string
		want            string
		outputInWorkDir bool
	}{
		{
			name:            "package-rke2-images-multiarch.sh",
			args:            []string{"all"},
			want:            "rke2-images-multiarch.tar.zst",
			outputInWorkDir: true,
		},
		{
			name: "package-rainbond-images-multiarch.sh",
			args: []string{"all"},
			env:  []string{"VERSION=" + version.RainbondVersion},
			want: "rainbond-images-" + version.NormalizeRainbondArtifactVersion(version.RainbondVersion) + "-multiarch.tar.zst",
		},
		{
			name: "package-cnb-images-multiarch.sh",
			want: "cnb-images-multiarch.tar.zst",
		},
	}

	for _, tc := range scripts {
		t.Run(tc.name, func(t *testing.T) {
			scriptContent, err := os.ReadFile(tc.name)
			if err != nil {
				t.Fatalf("read script: %v", err)
			}
			isolatedDir := filepath.Join(tmp, "isolated", tc.name)
			if err := os.MkdirAll(isolatedDir, 0755); err != nil {
				t.Fatalf("mkdir isolated script dir: %v", err)
			}
			script := filepath.Join(isolatedDir, tc.name)
			writeExecutable(t, script, string(scriptContent))
			cmdArgs := append([]string{script}, tc.args...)
			cmd := exec.Command("bash", cmdArgs...)
			cmd.Dir = tmp
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"CTR_BIN="+filepath.Join(binDir, "ctr"),
				"ZSTD_BIN="+filepath.Join(binDir, "zstd"),
				"CTR_LOG="+ctrLog,
				"OUTPUT_DIR="+outputDir,
				"UPLOAD_MULTIARCH=false",
				"TOS_ACCESS_KEY=test",
				"TOS_SECRET_KEY=test",
			)
			cmd.Env = append(cmd.Env, tc.env...)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s failed: %v\n%s", tc.name, err, output)
			}
			wantDir := outputDir
			if tc.outputInWorkDir {
				wantDir = tmp
			}
			if _, err := os.Stat(filepath.Join(wantDir, tc.want)); err != nil {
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
	if !strings.Contains(log, "images export --all-platforms --skip-manifest-json") {
		t.Fatalf("RKE2 export is not architecture-neutral:\n%s", log)
	}
	for _, want := range []string{
		"docker.io/rancher/rke2-runtime:v1.30.4-rke2r1",
		"docker.io/rancher/hardened-kubernetes:v1.30.4-rke2r1-build20240815",
		"docker.io/rancher/hardened-flannel:v0.25.5-build20240801",
	} {
		if !strings.Contains(log, "images pull --all-platforms "+want) {
			t.Fatalf("ctr log missing embedded RKE2 image %q:\n%s", want, log)
		}
	}
	if got := strings.Count(log, "images pull --all-platforms docker.io/rancher/rke2-runtime:v1.30.4-rke2r1"); got != 1 {
		t.Fatalf("RKE2 runtime pull count = %d, want 1:\n%s", got, log)
	}
	if got := strings.Count(log, "images remove --sync"); got != len(scripts) {
		t.Fatalf("synchronous image cleanup count = %d, want %d:\n%s", got, len(scripts), log)
	}
}

func TestMultiArchScriptsAreSelfContained(t *testing.T) {
	for _, name := range []string{
		"package-rke2-images-multiarch.sh",
		"package-calico-images-multiarch.sh",
		"package-rainbond-images-multiarch.sh",
		"package-cnb-images-multiarch.sh",
	} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		content := string(data)
		if strings.Contains(content, "source ") || strings.Contains(content, "multiarch-images.sh") {
			t.Fatalf("%s depends on a shared shell library", name)
		}
		if strings.Contains(content, "docker save") {
			t.Fatalf("%s uses docker save for a multiarch archive", name)
		}
		for _, want := range []string{"images remove --sync"} {
			if !strings.Contains(content, want) {
				t.Fatalf("%s missing standalone command %q", name, want)
			}
		}
		if name == "package-rke2-images-multiarch.sh" || name == "package-calico-images-multiarch.sh" || name == "package-rainbond-images-multiarch.sh" {
			for _, want := range []string{"pull_args=(--all-platforms)", "export_args=(--all-platforms --skip-manifest-json)"} {
				if !strings.Contains(content, want) {
					t.Fatalf("%s missing multiarch option %q", name, want)
				}
			}
			continue
		}
		for _, want := range []string{"images pull --all-platforms", "images export --all-platforms"} {
			if !strings.Contains(content, want) {
				t.Fatalf("%s missing standalone command %q", name, want)
			}
		}
	}

	if _, err := os.Stat("lib/multiarch-images.sh"); !os.IsNotExist(err) {
		t.Fatalf("shared multiarch library still exists: %v", err)
	}
}

func TestRKE2MultiArchScriptEmbedsReleaseImageList(t *testing.T) {
	data, err := os.ReadFile("package-rke2-images-multiarch.sh")
	if err != nil {
		t.Fatalf("read RKE2 script: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "curl") || strings.Contains(content, "RKE2_AMD64_IMAGE_LIST") || strings.Contains(content, "RKE2_ARM64_IMAGE_LIST") {
		t.Fatal("RKE2 script downloads or reads external image lists")
	}
	if got := strings.Count(content, `  "docker.io/rancher/`); got != 18 {
		t.Fatalf("embedded RKE2 image count = %d, want 18", got)
	}
	for _, image := range []string{
		"docker.io/rancher/rke2-runtime:v1.30.4-rke2r1",
		"docker.io/rancher/hardened-kubernetes:v1.30.4-rke2r1-build20240815",
		"docker.io/rancher/hardened-flannel:v0.25.5-build20240801",
	} {
		if !strings.Contains(content, image) {
			t.Fatalf("RKE2 script missing embedded image %q", image)
		}
	}
}
