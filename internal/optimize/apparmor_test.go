package optimize

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
)

type appArmorTestFixture struct {
	root          string
	paths         appArmorPaths
	etcSysctlDir  string
	runSysctlDir  string
	usrSysctlDir  string
	fakeSysctlLog string
}

func newAppArmorTestFixture(t *testing.T, initialKnob string, sysctlMode string) *appArmorTestFixture {
	t.Helper()
	root := t.TempDir()
	procFile := filepath.Join(root, "proc_apparmor_unconfined")
	modFile := filepath.Join(root, "mod_apparmor_enabled")
	etcDir := filepath.Join(root, "etc", "sysctl.d")
	runDir := filepath.Join(root, "run", "sysctl.d")
	usrDir := filepath.Join(root, "usr", "lib", "sysctl.d")
	sysctlConf := filepath.Join(root, "etc", "sysctl.conf")
	containerdBin := filepath.Join(root, "bin", "containerd")
	sysctlBin := filepath.Join(root, "bin", "sysctl")
	sysctlLog := filepath.Join(root, "sysctl.log")

	for _, d := range []string{etcDir, runDir, usrDir, filepath.Dir(sysctlBin)} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if initialKnob != "" {
		if err := os.WriteFile(procFile, []byte(initialKnob+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(modFile, []byte("Y\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var sysctlScript string
	switch sysctlMode {
	case "ok":
		sysctlScript = "#!/bin/sh\n" +
			"printf '%s\\n' \"$*\" >> " + shellQuote(sysctlLog) + "\n" +
			"if [ \"$1\" = \"-w\" ] && [ \"$2\" = \"" + AppArmorSysctlKey + "=0\" ]; then\n" +
			"  printf '0\\n' > " + shellQuote(procFile) + "\n" +
			"  exit 0\n" +
			"fi\n" +
			"exit 1\n"
	case "fail":
		sysctlScript = "#!/bin/sh\n" +
			"printf '%s\\n' \"$*\" >> " + shellQuote(sysctlLog) + "\n" +
			"echo 'sysctl: permission denied on key' >&2\n" +
			"exit 1\n"
	case "noop":
		sysctlScript = "#!/bin/sh\n" +
			"printf '%s\\n' \"$*\" >> " + shellQuote(sysctlLog) + "\n" +
			"exit 0\n"
	default:
		t.Fatalf("unknown sysctlMode %q", sysctlMode)
	}

	if err := os.WriteFile(sysctlBin, []byte(sysctlScript), 0755); err != nil {
		t.Fatal(err)
	}

	return &appArmorTestFixture{
		root: root,
		paths: appArmorPaths{
			ProcFile:          procFile,
			ModuleEnabledFile: modFile,
			BootSysctlDirs:    []string{etcDir, usrDir},
			RunSysctlDir:      runDir,
			RunRootDir:        filepath.Dir(runDir),
			SysctlConfFile:    sysctlConf,
			ManagedFile:       filepath.Join(etcDir, AppArmorSysctlFileName),
			ContainerdBin:     containerdBin,
			SysctlBin:         sysctlBin,
		},
		etcSysctlDir:  etcDir,
		runSysctlDir:  runDir,
		usrSysctlDir:  usrDir,
		fakeSysctlLog: sysctlLog,
	}
}

func runShell(t *testing.T, shell string, script string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(shell, "-c", script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func inspectFixture(t *testing.T, fx *appArmorTestFixture) AppArmorHostStatus {
	t.Helper()
	out, stderr, err := runShell(t, "/bin/sh", renderInspectAppArmorCommand(fx.paths))
	if err != nil {
		t.Fatalf("inspect failed: %v (stderr=%q)", err, stderr)
	}
	status, err := ParseAppArmorHostStatus(out)
	if err != nil {
		t.Fatalf("ParseAppArmorHostStatus failed: %v (out=%q)", err, out)
	}
	return status
}

func TestAppArmorScriptApplyAndVerifySuccess(t *testing.T) {
	fx := newAppArmorTestFixture(t, "1", "ok")

	stdout, stderr, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths))
	if err != nil {
		t.Fatalf("apply script failed: %v (stdout=%q stderr=%q)", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "STATUS=applied") {
		t.Fatalf("stdout = %q, want STATUS=applied", stdout)
	}

	status := inspectFixture(t, fx)
	if err := VerifyAppArmorAppliedState("node1", status); err != nil {
		t.Fatalf("VerifyAppArmorAppliedState() error = %v (status=%+v)", err, status)
	}
}

func TestAppArmorScriptPreservesAdminCustomizedFileWithMarker(t *testing.T) {
	fx := newAppArmorTestFixture(t, "1", "ok")
	// First apply creates canonical ROI file.
	if _, stderr, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths)); err != nil {
		t.Fatalf("initial apply failed: %v (%s)", err, stderr)
	}

	// Admin appends vm.swappiness=20 while keeping ROI marker, and runtime reverts to 1.
	customized := AppArmorManagedFileContent() + "vm.swappiness = 20\n"
	if err := os.WriteFile(fx.paths.ManagedFile, []byte(customized), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.paths.ProcFile, []byte("1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	status := inspectFixture(t, fx)
	if status.ManagedFile != "present_customized" {
		t.Fatalf("ManagedFile = %q, want present_customized", status.ManagedFile)
	}

	// Re-apply MUST refuse and preserve admin's custom content.
	_, stderr, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths))
	if err == nil {
		t.Fatal("expected re-apply to refuse overwriting admin-customized file")
	}
	if !strings.Contains(stderr, "customized by administrator") {
		t.Fatalf("stderr = %q, want customized conflict", stderr)
	}
	after, _ := os.ReadFile(fx.paths.ManagedFile)
	if string(after) != customized {
		t.Fatalf("admin-customized file was modified: %q", string(after))
	}
}

func TestAppArmorScriptPreservesCommentedOutAndSymlinkManagedFile(t *testing.T) {
	fx := newAppArmorTestFixture(t, "1", "ok")

	// Case A: marker present, setting commented out -> present_customized -> preserved by apply & cleanup.
	commented := AppArmorManagedMarker + "\n# kernel.apparmor_restrict_unprivileged_unconfined = 0\n"
	if err := os.WriteFile(fx.paths.ManagedFile, []byte(commented), 0644); err != nil {
		t.Fatal(err)
	}
	if status := inspectFixture(t, fx); status.ManagedFile != "present_customized" {
		t.Fatalf("commented file classified as %q, want present_customized", status.ManagedFile)
	}
	if _, _, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths)); err == nil {
		t.Fatal("apply should refuse overwriting commented-out file")
	}
	out, _, err := runShell(t, "/bin/sh", renderCleanupAppArmorCommand(fx.paths))
	if err != nil || !strings.Contains(out, "STATUS=customized_preserved") {
		t.Fatalf("cleanup commented file = (%q, %v), want STATUS=customized_preserved", out, err)
	}
	if _, statErr := os.Stat(fx.paths.ManagedFile); statErr != nil {
		t.Fatalf("commented file should not be deleted, statErr=%v", statErr)
	}

	// Case B: symlink -> present_symlink -> preserved by apply & cleanup.
	_ = os.Remove(fx.paths.ManagedFile)
	if err := os.Symlink("/dev/null", fx.paths.ManagedFile); err != nil {
		t.Fatal(err)
	}
	if status := inspectFixture(t, fx); status.ManagedFile != "present_symlink" {
		t.Fatalf("symlink classified as %q, want present_symlink", status.ManagedFile)
	}
	if _, _, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths)); err == nil {
		t.Fatal("apply should refuse overwriting symlink")
	}
	out, _, err = runShell(t, "/bin/sh", renderCleanupAppArmorCommand(fx.paths))
	if err != nil || !strings.Contains(out, "STATUS=symlink_preserved") {
		t.Fatalf("cleanup symlink = (%q, %v), want STATUS=symlink_preserved", out, err)
	}
	if _, lstatErr := os.Lstat(fx.paths.ManagedFile); lstatErr != nil {
		t.Fatalf("symlink should be preserved, lstatErr=%v", lstatErr)
	}
}

func TestAppArmorCleanupReportsFailureWhenRemoveFails(t *testing.T) {
	fx := newAppArmorTestFixture(t, "1", "ok")
	if _, stderr, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths)); err != nil {
		t.Fatalf("apply failed: %v (%s)", err, stderr)
	}
	// Make directory read-only so rm fails.
	if err := os.Chmod(fx.etcSysctlDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fx.etcSysctlDir, 0755) })

	out, _, err := runShell(t, "/bin/sh", renderCleanupAppArmorCommand(fx.paths))
	if err == nil {
		t.Fatalf("expected cleanup to fail when file cannot be removed, got stdout=%q", out)
	}
	if strings.Contains(out, "STATUS=removed") {
		t.Fatalf("cleanup must not emit STATUS=removed on failure, got %q", out)
	}
}

func TestAppArmorSystemdPersistenceAndMaskingSemantics(t *testing.T) {
	t.Run("vendor 1 with only /etc/sysctl.conf 0 is NOT boot-persisted", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "0", "ok")
		_ = os.WriteFile(filepath.Join(fx.usrSysctlDir, "10-apparmor.conf"), []byte(AppArmorSysctlKey+" = 1\n"), 0644)
		_ = os.WriteFile(fx.paths.SysctlConfFile, []byte(AppArmorSysctlKey+" = 0\n"), 0644)

		status := inspectFixture(t, fx)
		if status.BootPersisted != "1" {
			t.Fatalf("BootPersisted = %q, want 1 (systemd-sysctl ignores /etc/sysctl.conf)", status.BootPersisted)
		}
		if _, err := ValidateAppArmorExistingZeroState("node1", status); err == nil {
			t.Fatal("expected blocking error when vendor boot config is 1 and only /etc/sysctl.conf has 0")
		}
	})

	t.Run("vendor 1 with only /run/sysctl.d 0 is NOT boot-persisted", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "0", "ok")
		_ = os.WriteFile(filepath.Join(fx.usrSysctlDir, "10-apparmor.conf"), []byte(AppArmorSysctlKey+" = 1\n"), 0644)
		_ = os.WriteFile(filepath.Join(fx.runSysctlDir, "99-temp.conf"), []byte(AppArmorSysctlKey+" = 0\n"), 0644)

		status := inspectFixture(t, fx)
		if status.BootPersisted != "1" {
			t.Fatalf("BootPersisted = %q, want 1 (/run/sysctl.d is volatile across reboots)", status.BootPersisted)
		}
		if _, err := ValidateAppArmorExistingZeroState("node1", status); err == nil {
			t.Fatal("expected blocking error when only volatile /run/sysctl.d overrides vendor 1 to 0")
		}
	})

	t.Run("99-z.conf sets 1 then 99-zz.conf sets 0 -> no conflict", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "0", "ok")
		_ = os.WriteFile(filepath.Join(fx.etcSysctlDir, "99-z.conf"), []byte(AppArmorSysctlKey+" = 1\n"), 0644)
		_ = os.WriteFile(filepath.Join(fx.etcSysctlDir, "99-zz.conf"), []byte(AppArmorSysctlKey+" = 0\n"), 0644)

		status := inspectFixture(t, fx)
		if status.BootConflict != "" {
			t.Fatalf("BootConflict = %q, want empty when 99-zz.conf resolves final value to 0", status.BootConflict)
		}
		if status.BootPersisted != "0" {
			t.Fatalf("BootPersisted = %q, want 0", status.BootPersisted)
		}
		if warn, err := ValidateAppArmorExistingZeroState("node1", status); warn != "" || err != nil {
			t.Fatalf("ValidateAppArmorExistingZeroState() = (%q, %v), want clean pass", warn, err)
		}
	})

	t.Run("/etc/sysctl.d symlink to /dev/null masks vendor 99-z.conf=1", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "1", "ok")
		_ = os.WriteFile(filepath.Join(fx.usrSysctlDir, "99-z.conf"), []byte(AppArmorSysctlKey+" = 1\n"), 0644)
		if err := os.Symlink("/dev/null", filepath.Join(fx.etcSysctlDir, "99-z.conf")); err != nil {
			t.Fatal(err)
		}

		status := inspectFixture(t, fx)
		if status.BootConflict != "" {
			t.Fatalf("BootConflict = %q, want empty when /etc/sysctl.d/99-z.conf masks vendor file via /dev/null", status.BootConflict)
		}
		if _, stderr, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths)); err != nil {
			t.Fatalf("apply should succeed when vendor conflict is masked by /dev/null: %v (%s)", err, stderr)
		}
	})

	t.Run("/etc/sysctl.d symlink to /run file is NOT boot-persisted", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "0", "ok")
		_ = os.WriteFile(filepath.Join(fx.usrSysctlDir, "10-apparmor.conf"), []byte(AppArmorSysctlKey+" = 1\n"), 0644)
		runFile := filepath.Join(fx.runSysctlDir, "99-temp.conf")
		_ = os.WriteFile(runFile, []byte(AppArmorSysctlKey+" = 0\n"), 0644)
		if err := os.Symlink(runFile, filepath.Join(fx.etcSysctlDir, "99-link-to-run.conf")); err != nil {
			t.Fatal(err)
		}

		status := inspectFixture(t, fx)
		if status.BootPersisted != "1" {
			t.Fatalf("BootPersisted = %q, want 1 (symlink into volatile /run must not count as boot-persisted)", status.BootPersisted)
		}
		if _, err := ValidateAppArmorExistingZeroState("node1", status); err == nil {
			t.Fatal("expected blocking error when /etc/sysctl.d symlink points into volatile /run")
		}
	})
}

func TestManualRecoverySnippetFullLifecycle(t *testing.T) {
	runRecovery := func(t *testing.T, fx *appArmorTestFixture) (string, string, error) {
		t.Helper()
		snippet := strings.TrimPrefix(renderManualRecoverySnippet(fx.paths), "sudo ")
		return runShell(t, "/bin/sh", snippet)
	}

	t.Run("fresh recovery creates canonical managed file and cleans up cleanly", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "1", "ok")
		if _, stderr, err := runRecovery(t, fx); err != nil {
			t.Fatalf("manual recovery failed: %v (%s)", err, stderr)
		}
		status := inspectFixture(t, fx)
		if err := VerifyAppArmorAppliedState("node1", status); err != nil {
			t.Fatalf("post-recovery VerifyAppArmorAppliedState() error = %v (status=%+v)", err, status)
		}
		out, _, err := runShell(t, "/bin/sh", renderCleanupAppArmorCommand(fx.paths))
		if err != nil || !strings.Contains(out, "STATUS=removed") {
			t.Fatalf("cleanup after manual recovery = (%q, %v), want STATUS=removed", out, err)
		}
	})

	t.Run("recovery rolls back newly created file when sysctl apply fails", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "1", "fail")
		if _, _, err := runRecovery(t, fx); err == nil {
			t.Fatal("expected recovery failure when sysctl fails")
		}
		if _, statErr := os.Stat(fx.paths.ManagedFile); !os.IsNotExist(statErr) {
			t.Fatalf("expected newly created file rolled back on sysctl failure, statErr=%v", statErr)
		}
	})

	t.Run("recovery succeeds when canonical managed file already exists and runtime reverted to 1", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "1", "ok")
		if err := os.WriteFile(fx.paths.ManagedFile, []byte(AppArmorManagedFileContent()), 0644); err != nil {
			t.Fatal(err)
		}
		if _, stderr, err := runRecovery(t, fx); err != nil {
			t.Fatalf("recovery with existing canonical file failed: %v (%s)", err, stderr)
		}
		status := inspectFixture(t, fx)
		if status.Knob != "0" || status.ManagedFile != "present_managed" {
			t.Fatalf("unexpected status after recovery: %+v", status)
		}
	})

	t.Run("recovery refuses to overwrite customized admin file", func(t *testing.T) {
		fx := newAppArmorTestFixture(t, "1", "ok")
		custom := AppArmorManagedFileContent() + "vm.swappiness = 20\n"
		if err := os.WriteFile(fx.paths.ManagedFile, []byte(custom), 0644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := runRecovery(t, fx); err == nil {
			t.Fatal("expected recovery to refuse overwriting customized file")
		}
		after, _ := os.ReadFile(fx.paths.ManagedFile)
		if string(after) != custom {
			t.Fatalf("custom file modified: %q", string(after))
		}
	})
}

func TestIsRKE2VersionKnownPatched(t *testing.T) {
	cases := []struct {
		ver  string
		want bool
	}{
		{"", false},
		{"v1.30.4+rke2r1", false},
		{"v1.36.2+rke2r1", false},
		{"v1.37.3+rke2r1", false},
		{"v1.37.4+rke2r1", true},
		{"v1.38.0+rke2r1", true},
		{"v2.0.0+rke2r1", true},
	}
	for _, tc := range cases {
		if got := IsRKE2VersionKnownPatched(tc.ver); got != tc.want {
			t.Errorf("IsRKE2VersionKnownPatched(%q) = %v, want %v", tc.ver, got, tc.want)
		}
	}
}

func TestAppArmorScriptFailsOnWriteErrorWithoutMutatingRuntime(t *testing.T) {
	fx := newAppArmorTestFixture(t, "1", "ok")
	if err := os.Chmod(fx.etcSysctlDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fx.etcSysctlDir, 0755) })

	_, _, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths))
	if err == nil {
		t.Fatal("expected apply script to fail when /etc/sysctl.d is read-only")
	}
	knobData, _ := os.ReadFile(fx.paths.ProcFile)
	if strings.TrimSpace(string(knobData)) != "1" {
		t.Fatalf("proc knob = %q, want unchanged 1 after write failure", string(knobData))
	}
}

func TestAppArmorScriptRollsBackManagedFileWhenSysctlApplyOrReadbackFails(t *testing.T) {
	for _, mode := range []string{"fail", "noop"} {
		t.Run(mode, func(t *testing.T) {
			fx := newAppArmorTestFixture(t, "1", mode)
			_, _, err := runShell(t, "/bin/bash", renderApplyAppArmorScript(fx.paths))
			if err == nil {
				t.Fatalf("expected apply script to fail in mode %q", mode)
			}
			if _, statErr := os.Stat(fx.paths.ManagedFile); !os.IsNotExist(statErr) {
				t.Fatalf("expected managed file rolled back on %s failure, statErr=%v", mode, statErr)
			}
		})
	}
}

func TestParseAndVerifyAppArmorRejectIncompleteOrMissingManagedFile(t *testing.T) {
	if _, err := ParseAppArmorHostStatus(""); err == nil {
		t.Fatal("ParseAppArmorHostStatus(\"\") = nil error, want error")
	}
	if _, err := ParseAppArmorHostStatus("knob=0\n"); err == nil {
		t.Fatal("ParseAppArmorHostStatus(partial) = nil error, want missing-field error")
	}
	// Truncated output with only first 5 fields (missing boot_source and 3 conflict fields) must fail.
	if _, err := ParseAppArmorHostStatus("knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=present_managed\nboot_persisted=0\n"); err == nil {
		t.Fatal("ParseAppArmorHostStatus(truncated 5 fields) = nil error, want missing conflict fields error")
	}

	// Post-apply verifier MUST reject knob=absent and missing managed file even when boot_persisted=0.
	if err := VerifyAppArmorAppliedState("node1", AppArmorHostStatus{
		Knob: "absent", AppArmorEnabled: "Y", ManagedFile: "present_managed", BootPersisted: "0",
	}); err == nil {
		t.Fatal("VerifyAppArmorAppliedState accepted knob=absent")
	}
	if err := VerifyAppArmorAppliedState("node1", AppArmorHostStatus{
		Knob: "0", AppArmorEnabled: "Y", ManagedFile: "absent", BootPersisted: "0", BootSource: "/etc/sysctl.d/90-other.conf",
	}); err == nil {
		t.Fatal("VerifyAppArmorAppliedState accepted missing managed file")
	}
}

func TestIsContainerdPatchedForAppArmorStacking(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"containerd github.com/k3s-io/containerd v1.7.20-k3s1 deadbeef", false},
		{"containerd containerd.io v2.0.14 deadbeef", false},
		{"containerd containerd.io v2.0.15-rc.1 deadbeef", false},
		{"containerd containerd.io v2.0.15 deadbeef", true},
		{"containerd github.com/k3s-io/containerd v2.0.15-k3s1 deadbeef", true},
		{"containerd containerd.io v2.1.5 deadbeef", false},
		{"containerd containerd.io v2.2.1 deadbeef", false},
		{"containerd containerd.io 2.3.7 deadbeef", false},
		{"containerd containerd.io v2.3.8-rc.1 deadbeef", false},
		{"containerd containerd.io v2.3.8 deadbeef", true},
		{"containerd github.com/k3s-io/containerd v2.3.9-k3s1 abc123", true},
		{"containerd containerd.io 2.4.0 abc123", false},
		{"containerd containerd.io v2.4.2 abc123", false},
		{"containerd containerd.io v2.4.3-rc.1 abc123", false},
		{"containerd containerd.io v2.4.3 abc123", true},
		{"containerd github.com/k3s-io/containerd v2.4.3-k3s1 abc123", true},
		{"containerd containerd.io 2.5.0 abc123", true},
		{"containerd containerd.io 3.0.0 abc123", true},
		{"absent", false},
	}
	for _, tc := range cases {
		if got := IsContainerdPatchedForAppArmorStacking(tc.raw); got != tc.want {
			t.Errorf("IsContainerdPatchedForAppArmorStacking(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestShouldManageAppArmorScoping(t *testing.T) {
	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1"},
			{Name: "worker1"},
			{Name: "nfs1"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master:    []string{"master1"},
			Worker:    []string{"worker1"},
			NFSServer: []string{"nfs1"},
		},
	}
	if !ShouldManageAppArmorForHost(cluster, "master1") {
		t.Fatal("expected master1 to be managed")
	}
	if !ShouldManageAppArmorForHost(cluster, "worker1") {
		t.Fatal("expected worker1 to be managed")
	}
	if ShouldManageAppArmorForHost(cluster, "nfs1") {
		t.Fatal("expected pure NFS host nfs1 to be skipped")
	}

	if !ShouldManageAppArmorForPhaseControl(nil) {
		t.Fatal("nil PhaseControl should default to managed")
	}
	if !ShouldManageAppArmorForPhaseControl(&options.PhaseControl{Enabled: []string{"prepare"}, ExplicitPrepare: true}) {
		t.Fatal("explicit --prepare should manage AppArmor")
	}
	if ShouldManageAppArmorForPhaseControl(&options.PhaseControl{Enabled: []string{"prepare"}, ExplicitPrepare: false}) {
		t.Fatal("non-explicit [prepare] (e.g. from skipped --stage) must NOT manage AppArmor")
	}
	if !ShouldManageAppArmorForPhaseControl(&options.PhaseControl{Enabled: []string{"prepare", "rke2", "rainbond"}}) {
		t.Fatal("phases including rke2 should manage AppArmor")
	}
	if ShouldManageAppArmorForPhaseControl(&options.PhaseControl{Enabled: []string{"prepare", "nfs"}}) {
		t.Fatal("--stage nfs should not manage AppArmor")
	}
}
