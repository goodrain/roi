package optimize

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	// AppArmorSysctlKey is the Linux sysctl key controlling Ubuntu's
	// unprivileged unconfined AppArmor profile stacking.
	AppArmorSysctlKey = "kernel.apparmor_restrict_unprivileged_unconfined"

	// AppArmorProcPath is the procfs path backing AppArmorSysctlKey.
	AppArmorProcPath = "/proc/sys/kernel/apparmor_restrict_unprivileged_unconfined"

	// AppArmorModuleEnabledPath reports whether the AppArmor LSM is enabled.
	AppArmorModuleEnabledPath = "/sys/module/apparmor/parameters/enabled"

	// AppArmorSysctlFileName is the managed sysctl drop-in filename.
	AppArmorSysctlFileName = "99-rainbond-apparmor.conf"

	// AppArmorSysctlFilePath is the full path to the ROI-managed sysctl drop-in.
	AppArmorSysctlFilePath = "/etc/sysctl.d/" + AppArmorSysctlFileName

	// AppArmorManagedMarker identifies sysctl drop-in files created by ROI.
	// File ownership checks always compare the complete canonical file content
	// and require a regular non-symlink file so customized admin files are
	// never overwritten or deleted.
	AppArmorManagedMarker = "# Managed by Rainbond ROI (apparmor-unprivileged-unconfined)"

	// AppArmorContainerdBinPath is RKE2's bundled containerd binary path.
	AppArmorContainerdBinPath = "/var/lib/rancher/rke2/bin/containerd"
)

type appArmorPaths struct {
	ProcFile          string
	ModuleEnabledFile string
	// BootSysctlDirs are persistent systemd-sysctl directories in descending
	// priority order. /run/sysctl.d is intentionally excluded because /run is
	// volatile tmpfs cleared across reboots.
	BootSysctlDirs []string
	RunSysctlDir   string
	RunRootDir     string
	SysctlConfFile string
	ManagedFile    string
	ContainerdBin  string
	SysctlBin      string
}

func defaultAppArmorPaths() appArmorPaths {
	return appArmorPaths{
		ProcFile:          AppArmorProcPath,
		ModuleEnabledFile: AppArmorModuleEnabledPath,
		BootSysctlDirs: []string{
			"/etc/sysctl.d",
			"/usr/local/lib/sysctl.d",
			"/usr/lib/sysctl.d",
			"/lib/sysctl.d",
		},
		RunSysctlDir:   "/run/sysctl.d",
		RunRootDir:     "/run",
		SysctlConfFile: "/etc/sysctl.conf",
		ManagedFile:    AppArmorSysctlFilePath,
		ContainerdBin:  AppArmorContainerdBinPath,
		SysctlBin:      "sysctl",
	}
}

// AppArmorHostStatus describes the inspected AppArmor sysctl, runtime, and
// persistence state on a Kubernetes node.
type AppArmorHostStatus struct {
	Knob              string // "absent", "0", "1", or unexpected value
	AppArmorEnabled   string // "Y", "N", "absent", or other
	ContainerdVersion string // raw version output or "absent"
	ManagedFile       string // "absent", "present_managed", "present_customized", "present_unmanaged", "present_symlink"
	BootPersisted     string // final effective boot-persistent systemd-sysctl value: "0", "1", "none", etc.
	BootSource        string // file path defining BootPersisted, if any
	BootConflict      string // "<path>:<value>" if files after 99-rainbond-apparmor.conf resolve to non-zero
	RunConflict       string // "<path>:<value>" if unshadowed /run/sysctl.d files after managed resolve to non-zero
	ProcpsConflict    string // "<path>:<value>" if /etc/sysctl.conf sets non-zero
}

// AppArmorManagedFileContent returns the exact canonical content written by ROI.
func AppArmorManagedFileContent() string {
	return strings.Join([]string{
		AppArmorManagedMarker,
		"# Workaround for Ubuntu high-kernel AppArmor stacking (//&unconfined) with bundled RKE2 containerd.",
		"# Rollback: remove this file and run 'sudo sysctl -w kernel.apparmor_restrict_unprivileged_unconfined=1'.",
		AppArmorSysctlKey + " = 0",
		"",
	}, "\n")
}

// ShouldManageAppArmorForHost reports whether hostName is a Kubernetes-managed
// node where RKE2 containerd workloads run. Pure NFS or auxiliary hosts are skipped.
func ShouldManageAppArmorForHost(cluster *v1alpha1.Cluster, hostName string) bool {
	if cluster == nil {
		return false
	}
	return cluster.HasKubernetesManagedRole(hostName)
}

// ShouldManageAppArmorForPhaseControl reports whether the requested phase plan
// includes RKE2 installation or explicit "roi up --prepare".
func ShouldManageAppArmorForPhaseControl(pc *options.PhaseControl) bool {
	if pc == nil || len(pc.Enabled) == 0 {
		return true
	}
	if pc.ExplicitPrepare {
		return true
	}
	for _, phase := range pc.Enabled {
		if phase == "rke2" {
			return true
		}
	}
	return false
}

// IsRKE2VersionKnownPatched reports whether the target RKE2 version is known to
// bundle a containerd build containing upstream PR #14487 (peer={{.Name}}//&unconfined).
// RKE2 v1.37.4+rke2r1+ bundles containerd >= 2.3.8 with the upstream fix;
// older RKE2 lines (including ROI's default v1.30.4+rke2r1) return false until
// verified backport releases are added explicitly.
func IsRKE2VersionKnownPatched(k8sVersion string) bool {
	raw := strings.TrimSpace(k8sVersion)
	if raw == "" {
		return false
	}
	token := strings.TrimPrefix(raw, "v")
	if idx := strings.IndexAny(token, "-+"); idx != -1 {
		token = token[:idx]
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if major > 1 {
		return true
	}
	if major == 1 && minor > 37 {
		return true
	}
	if major == 1 && minor == 37 && patch >= 4 {
		return true
	}
	return false
}

// IsContainerdPatchedForAppArmorStacking reports whether a containerd version
// string includes upstream PR #14487 (signal/ptrace peer={{.Name}}//&unconfined).
// Upstream fixes shipped in:
//   - 2.0.x: >= 2.0.15 (#14589)
//   - 2.3.x: >= 2.3.8  (#14487)
//   - 2.4.x: >= 2.4.3  (#14591)
//   - >= 2.5.0 / >= 3.0.0
//
// Pre-release tags (-alpha, -beta, -rc, -dev) on an exact fix boundary are
// conservatively treated as unpatched, while downstream packaging suffixes
// (-k3s1, +rke2r1) are accepted.
func IsContainerdPatchedForAppArmorStacking(rawVersion string) bool {
	for _, field := range strings.Fields(rawVersion) {
		token := strings.TrimPrefix(strings.TrimSpace(field), "v")
		suffix := ""
		if idx := strings.IndexAny(token, "-+"); idx != -1 {
			suffix = strings.ToLower(token[idx:])
			token = token[:idx]
		}
		parts := strings.Split(token, ".")
		if len(parts) != 3 {
			continue
		}
		major, err1 := strconv.Atoi(parts[0])
		minor, err2 := strconv.Atoi(parts[1])
		patch, err3 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		isPrerelease := strings.Contains(suffix, "-alpha") ||
			strings.Contains(suffix, "-beta") ||
			strings.Contains(suffix, "-rc") ||
			strings.Contains(suffix, "-dev")

		switch {
		case major > 2:
			return true
		case major == 2 && minor >= 5:
			return !isPrerelease || patch > 0 || minor > 5
		case major == 2 && minor == 4:
			if patch > 3 {
				return true
			}
			return patch == 3 && !isPrerelease
		case major == 2 && minor == 3:
			if patch > 8 {
				return true
			}
			return patch == 8 && !isPrerelease
		case major == 2 && minor == 0:
			if patch > 15 {
				return true
			}
			return patch == 15 && !isPrerelease
		default:
			return false
		}
	}
	return false
}

// ApplicableForInitialCheck reports whether an inspected host's kernel,
// AppArmor LSM, and containerd runtime may require the workaround during
// initial detection. Callers MUST NOT use this for post-apply verification.
func (s AppArmorHostStatus) ApplicableForInitialCheck(targetK8sVersion string) bool {
	if s.Knob == "absent" {
		return false
	}
	if strings.EqualFold(s.AppArmorEnabled, "N") {
		return false
	}
	if s.ContainerdVersion != "" && s.ContainerdVersion != "absent" {
		if IsContainerdPatchedForAppArmorStacking(s.ContainerdVersion) {
			return false
		}
	} else if targetK8sVersion != "" && IsRKE2VersionKnownPatched(targetK8sVersion) {
		return false
	}
	return true
}

// InspectAppArmorCommand is the read-only POSIX sh command executed on remote
// hosts to inspect runtime, file ownership, and systemd/procps persistence state.
var InspectAppArmorCommand = renderInspectAppArmorCommand(defaultAppArmorPaths())

// ApplyAppArmorScript is the strict remediation script executed on affected
// Kubernetes nodes. It shares the same ownership and systemd precedence checks
// as InspectAppArmorCommand, writes atomically, applies runtime sysctl without
// "|| true" or "sysctl --system", reads back 0, and rolls back on failure.
var ApplyAppArmorScript = renderApplyAppArmorScript(defaultAppArmorPaths())

// CleanupAppArmorCommand removes ROI's managed AppArmor sysctl drop-in during
// node/cluster uninstall ONLY if it is a regular non-symlink file matching
// ROI's exact canonical template, and verifies deletion actually succeeded.
var CleanupAppArmorCommand = renderCleanupAppArmorCommand(defaultAppArmorPaths())

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func renderOwnershipCheckSnippet() string {
	return fmt.Sprintf(`classify_managed_file() {
  if [ ! -e "$MANAGED_FILE" ] && [ ! -L "$MANAGED_FILE" ]; then
    echo "absent"
    return
  fi
  if [ -L "$MANAGED_FILE" ]; then
    echo "present_symlink"
    return
  fi
  if [ ! -f "$MANAGED_FILE" ]; then
    echo "present_unmanaged"
    return
  fi
  if cmp -s "$MANAGED_FILE" - <<'EOF_ROI_EXPECTED_APPARMOR'
%sEOF_ROI_EXPECTED_APPARMOR
  then
    echo "present_managed"
    return
  fi
  if grep -Fqx "$MANAGED_MARKER" "$MANAGED_FILE" 2>/dev/null; then
    echo "present_customized"
    return
  fi
  echo "present_unmanaged"
}
`, AppArmorManagedFileContent())
}

// renderSysctlScanSnippet emits shared POSIX sh functions that evaluate:
//  1. Persistent boot-time systemd-sysctl files across BootSysctlDirs
//     (honoring basename shadowing including /dev/null symlinks and resolving
//     final effective values in lexicographical order).
//  2. Volatile /run/sysctl.d overrides (never counted as boot-persistent).
//  3. /etc/sysctl.conf procps overrides (never counted as systemd boot-persistent).
func renderSysctlScanSnippet(p appArmorPaths) string {
	bootDirsQuoted := make([]string, 0, len(p.BootSysctlDirs))
	for _, d := range p.BootSysctlDirs {
		bootDirsQuoted = append(bootDirsQuoted, shellQuote(d))
	}
	runRoot := p.RunRootDir
	if runRoot == "" {
		runRoot = filepath.Dir(p.RunSysctlDir)
	}
	return fmt.Sprintf(`TAB=$(printf '\t')
RUN_SYSCTL_DIR=%s
RUN_ROOT_DIR=%s

resolve_real_path() {
  target="$1"
  if command -v readlink >/dev/null 2>&1; then
    resolved=$(readlink -f "$target" 2>/dev/null || true)
    if [ -n "$resolved" ]; then
      printf '%%s\n' "$resolved"
      return
    fi
  fi
  if [ -L "$target" ]; then
    link=$(readlink "$target" 2>/dev/null || true)
    case "$link" in
      /*) printf '%%s\n' "$link" ;;
      *) printf '%%s/%%s\n' "$(dirname "$target")" "$link" ;;
    esac
    return
  fi
  printf '%%s\n' "$target"
}

is_volatile_run_target() {
  f="$1"
  if [ ! -L "$f" ]; then
    return 1
  fi
  resolved=$(resolve_real_path "$f")
  run_real=$(resolve_real_path "$RUN_ROOT_DIR")
  case "$resolved" in
    "$RUN_ROOT_DIR"/*|"$run_real"/*)
      return 0
      ;;
  esac
  return 1
}

is_masked_sysctl_file() {
  f="$1"
  if [ -L "$f" ]; then
    target=$(readlink "$f" 2>/dev/null || true)
    if [ "$target" = "/dev/null" ]; then
      return 0
    fi
  fi
  if [ ! -f "$f" ]; then
    return 0
  fi
  return 1
}

extract_last_val() {
  if is_masked_sysctl_file "$1"; then
    return 0
  fi
  awk '
    {
      line=$0
      sub(/^[ \t]+/, "", line)
      if (line == "" || line ~ /^[#;]/) next
      sub(/[ \t]*[#;].*$/, "", line)
      if (line ~ /^-?kernel[.\/]apparmor_restrict_unprivileged_unconfined[ \t]*=/) {
        sub(/^[^=]*=[ \t]*/, "", line)
        sub(/[ \t\r]+$/, "", line)
        val=line
      }
    }
    END { if (val != "") print val }
  ' "$1"
}

scan_sysctl_state() {
  # 1. Boot-persistent systemd-sysctl directories (highest priority dir first).
  # Include symlinks (-L) so /etc/sysctl.d/<name> -> /dev/null properly shadows
  # lower-priority vendor files with the same basename. Symlinks pointing into
  # volatile /run are excluded from boot persistence (cleared across reboots).
  ordered_boot=$(
    for dir in %s; do
      [ -d "$dir" ] || continue
      for f in "$dir"/*.conf; do
        [ -e "$f" ] || [ -L "$f" ] || continue
        printf '%%s\t%%s\n' "$(basename "$f")" "$f"
      done
    done | awk -F'\t' 'NF==2 && !seen[$1]++ { print $1 "\t" $2 }' | LC_ALL=C sort -t "$TAB" -k1,1
  )

  boot_persisted="none"
  boot_source=""
  post_managed_boot_val=""
  post_managed_boot_src=""

  while IFS="$TAB" read -r base fpath; do
    [ -n "$fpath" ] || continue
    if is_volatile_run_target "$fpath"; then
      continue
    fi
    val=$(extract_last_val "$fpath")
    if [ -n "$val" ]; then
      boot_persisted="$val"
      boot_source="$fpath"
      if LC_ALL=C awk -v a="$base" -v b="$MANAGED_BASE" 'BEGIN { exit !(a > b) }'; then
        post_managed_boot_val="$val"
        post_managed_boot_src="$fpath"
      fi
    fi
  done <<EOF_BOOT
$ordered_boot
EOF_BOOT

  boot_conflict=""
  if [ -n "$post_managed_boot_val" ] && [ "$post_managed_boot_val" != "0" ]; then
    boot_conflict="${post_managed_boot_src}:${post_managed_boot_val}"
  fi

  # 2. Check volatile /run/sysctl.d for later non-zero overrides not shadowed by /etc/sysctl.d.
  ordered_runtime=$(
    for dir in %s "$RUN_SYSCTL_DIR" %s; do
      [ -d "$dir" ] || continue
      for f in "$dir"/*.conf; do
        [ -e "$f" ] || [ -L "$f" ] || continue
        printf '%%s\t%%s\n' "$(basename "$f")" "$f"
      done
    done | awk -F'\t' 'NF==2 && !seen[$1]++ { print $1 "\t" $2 }' | LC_ALL=C sort -t "$TAB" -k1,1
  )

  post_managed_run_val=""
  post_managed_run_src=""
  while IFS="$TAB" read -r base fpath; do
    [ -n "$fpath" ] || continue
    if LC_ALL=C awk -v a="$base" -v b="$MANAGED_BASE" 'BEGIN { exit !(a > b) }'; then
      val=$(extract_last_val "$fpath")
      if [ -n "$val" ]; then
        post_managed_run_val="$val"
        post_managed_run_src="$fpath"
      fi
    fi
  done <<EOF_RUN
$ordered_runtime
EOF_RUN

  run_conflict=""
  if [ -n "$post_managed_run_val" ] && [ "$post_managed_run_val" != "0" ] && [ "$post_managed_run_src" != "$post_managed_boot_src" ]; then
    run_conflict="${post_managed_run_src}:${post_managed_run_val}"
  fi

  # 3. Check /etc/sysctl.conf (procps sysctl --system reads it, but systemd-sysctl
  # on Ubuntu 26.04 ignores it unless symlinked into /etc/sysctl.d).
  procps_conflict=""
  if [ -f "$SYSCTL_CONF" ]; then
    val=$(extract_last_val "$SYSCTL_CONF")
    if [ -n "$val" ] && [ "$val" != "0" ]; then
      procps_conflict="${SYSCTL_CONF}:${val}"
    fi
  fi
}
`,
		shellQuote(p.RunSysctlDir),
		shellQuote(runRoot),
		strings.Join(bootDirsQuoted, " "),
		bootDirsQuoted[0],
		strings.Join(bootDirsQuoted[1:], " "),
	)
}

func renderInspectAppArmorCommand(p appArmorPaths) string {
	managedBase := filepath.Base(p.ManagedFile)
	return fmt.Sprintf(`set -eu
PROC_FILE=%s
MOD_FILE=%s
MANAGED_FILE=%s
MANAGED_BASE=%s
MANAGED_MARKER=%s
SYSCTL_CONF=%s
CONTAINERD_BIN=%s

%s
%s

if [ -f "$PROC_FILE" ]; then
  knob=$(tr -d ' \t\r\n' < "$PROC_FILE" 2>/dev/null || echo unreadable)
else
  knob=absent
fi
printf 'knob=%%s\n' "${knob:-empty}"

if [ -f "$MOD_FILE" ]; then
  aa_en=$(tr -d ' \t\r\n' < "$MOD_FILE" 2>/dev/null || echo unreadable)
else
  aa_en=absent
fi
printf 'apparmor_enabled=%%s\n' "${aa_en:-empty}"

if [ -x "$CONTAINERD_BIN" ]; then
  cd_ver=$("$CONTAINERD_BIN" --version 2>/dev/null | head -n 1 || true)
  printf 'containerd_version=%%s\n' "${cd_ver:-absent}"
else
  printf 'containerd_version=absent\n'
fi

printf 'managed_file=%%s\n' "$(classify_managed_file)"

scan_sysctl_state
printf 'boot_persisted=%%s\n' "$boot_persisted"
printf 'boot_source=%%s\n' "$boot_source"
printf 'boot_conflict=%%s\n' "$boot_conflict"
printf 'run_conflict=%%s\n' "$run_conflict"
printf 'procps_conflict=%%s\n' "$procps_conflict"
`,
		shellQuote(p.ProcFile),
		shellQuote(p.ModuleEnabledFile),
		shellQuote(p.ManagedFile),
		shellQuote(managedBase),
		shellQuote(AppArmorManagedMarker),
		shellQuote(p.SysctlConfFile),
		shellQuote(p.ContainerdBin),
		renderOwnershipCheckSnippet(),
		renderSysctlScanSnippet(p),
	)
}

func renderApplyAppArmorScript(p appArmorPaths) string {
	managedDir := filepath.Dir(p.ManagedFile)
	managedBase := filepath.Base(p.ManagedFile)

	return fmt.Sprintf(`set -euo pipefail

PROC_FILE=%s
MANAGED_DIR=%s
MANAGED_FILE=%s
MANAGED_BASE=%s
MANAGED_MARKER=%s
SYSCTL_CONF=%s
SYSCTL_BIN=%s
SYSCTL_KEY=%s

%s
%s

if [ ! -f "$PROC_FILE" ]; then
  echo "STATUS=absent"
  exit 0
fi

current_val=$(tr -d ' \t\r\n' < "$PROC_FILE")
if [ "$current_val" = "0" ]; then
  echo "STATUS=already_zero"
  exit 0
fi
if [ "$current_val" != "1" ]; then
  echo "unexpected value in $PROC_FILE: ${current_val:-empty}" >&2
  exit 1
fi

ownership=$(classify_managed_file)
case "$ownership" in
  absent|present_managed)
    ;;
  present_customized)
    echo "conflict: $MANAGED_FILE contains ROI marker but was customized by administrator; refusing to overwrite" >&2
    exit 1
    ;;
  present_symlink)
    echo "conflict: $MANAGED_FILE is a symbolic link; refusing to overwrite" >&2
    exit 1
    ;;
  *)
    echo "conflict: unmanaged sysctl file already exists at $MANAGED_FILE; refusing to overwrite" >&2
    exit 1
    ;;
esac

scan_sysctl_state
if [ -n "$boot_conflict" ]; then
  echo "conflict: higher-priority boot sysctl config ($boot_conflict) overrides $SYSCTL_KEY" >&2
  exit 1
fi
if [ -n "$run_conflict" ]; then
  echo "conflict: runtime sysctl config ($run_conflict) overrides $SYSCTL_KEY" >&2
  exit 1
fi
if [ -n "$procps_conflict" ]; then
  echo "conflict: $procps_conflict overrides $SYSCTL_KEY for sysctl --system" >&2
  exit 1
fi

mkdir -p "$MANAGED_DIR"

backup_file=""
had_managed=0
if [ "$ownership" = "present_managed" ]; then
  had_managed=1
  backup_file=$(mktemp "${MANAGED_DIR}/.${MANAGED_BASE}.bak.XXXXXX")
  cp -p "$MANAGED_FILE" "$backup_file"
fi

tmp_file=$(mktemp "${MANAGED_DIR}/.${MANAGED_BASE}.tmp.XXXXXX")
cleanup_temps() {
  rm -f -- "$tmp_file"
  if [ -n "$backup_file" ]; then
    rm -f -- "$backup_file"
  fi
}
trap cleanup_temps EXIT

cat > "$tmp_file" <<'EOF_APPARMOR_CONF'
%sEOF_APPARMOR_CONF
chmod 0644 "$tmp_file"
mv -f "$tmp_file" "$MANAGED_FILE"

rollback_file() {
  if [ "$had_managed" = "1" ] && [ -n "$backup_file" ] && [ -f "$backup_file" ]; then
    mv -f "$backup_file" "$MANAGED_FILE" 2>/dev/null || true
    backup_file=""
  else
    rm -f -- "$MANAGED_FILE" 2>/dev/null || true
  fi
}

if ! "$SYSCTL_BIN" -w "${SYSCTL_KEY}=0" >/dev/null; then
  rollback_file
  echo "failed to apply runtime sysctl ${SYSCTL_KEY}=0" >&2
  exit 1
fi

after_val=$(tr -d ' \t\r\n' < "$PROC_FILE" 2>/dev/null || echo unreadable)
if [ "$after_val" != "0" ]; then
  rollback_file
  echo "runtime verification failed: $PROC_FILE is ${after_val:-empty} (expected 0)" >&2
  exit 1
fi

echo "STATUS=applied"
`,
		shellQuote(p.ProcFile),
		shellQuote(managedDir),
		shellQuote(p.ManagedFile),
		shellQuote(managedBase),
		shellQuote(AppArmorManagedMarker),
		shellQuote(p.SysctlConfFile),
		shellQuote(p.SysctlBin),
		shellQuote(AppArmorSysctlKey),
		renderOwnershipCheckSnippet(),
		renderSysctlScanSnippet(p),
		AppArmorManagedFileContent(),
	)
}

func renderCleanupAppArmorCommand(p appArmorPaths) string {
	return fmt.Sprintf(`set -eu
MANAGED_FILE=%s
MANAGED_MARKER=%s

%s

ownership=$(classify_managed_file)
case "$ownership" in
  absent)
    echo "STATUS=absent"
    exit 0
    ;;
  present_symlink)
    echo "STATUS=symlink_preserved"
    exit 0
    ;;
  present_customized)
    echo "STATUS=customized_preserved"
    exit 0
    ;;
  present_unmanaged)
    echo "STATUS=unmanaged_preserved"
    exit 0
    ;;
  present_managed)
    if ! rm -f -- "$MANAGED_FILE"; then
      echo "failed to remove $MANAGED_FILE" >&2
      exit 1
    fi
    if [ -e "$MANAGED_FILE" ] || [ -L "$MANAGED_FILE" ]; then
      echo "failed to verify removal of $MANAGED_FILE: file still exists" >&2
      exit 1
    fi
    echo "STATUS=removed"
    ;;
esac
`, shellQuote(p.ManagedFile), shellQuote(AppArmorManagedMarker), renderOwnershipCheckSnippet())
}

// ParseAppArmorHostStatus parses stdout from InspectAppArmorCommand and rejects
// empty or incomplete inspection output so silent passes cannot happen.
func ParseAppArmorHostStatus(output string) (AppArmorHostStatus, error) {
	var status AppArmorHostStatus
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		seen[key] = true
		switch key {
		case "knob":
			status.Knob = val
		case "apparmor_enabled":
			status.AppArmorEnabled = val
		case "containerd_version":
			status.ContainerdVersion = val
		case "managed_file":
			status.ManagedFile = val
		case "boot_persisted":
			status.BootPersisted = val
		case "boot_source":
			status.BootSource = val
		case "boot_conflict":
			status.BootConflict = val
		case "run_conflict":
			status.RunConflict = val
		case "procps_conflict":
			status.ProcpsConflict = val
		}
	}

	required := []string{
		"knob",
		"apparmor_enabled",
		"containerd_version",
		"managed_file",
		"boot_persisted",
		"boot_source",
		"boot_conflict",
		"run_conflict",
		"procps_conflict",
	}
	for _, key := range required {
		if !seen[key] {
			return AppArmorHostStatus{}, fmt.Errorf("incomplete AppArmor inspection output: missing %q", key)
		}
	}
	if status.Knob == "" || status.Knob == "empty" || status.Knob == "unreadable" {
		return AppArmorHostStatus{}, fmt.Errorf("invalid AppArmor knob output: %q", status.Knob)
	}
	return status, nil
}

// InspectAppArmorHost runs the read-only AppArmor sysctl inspection on conn.
func InspectAppArmorHost(conn scope.SSHConnection) (AppArmorHostStatus, error) {
	if conn == nil {
		return AppArmorHostStatus{}, fmt.Errorf("SSH connection is nil")
	}
	stdout, stderr, err := conn.RunCommand(InspectAppArmorCommand)
	if err != nil {
		if msg := strings.TrimSpace(stderr); msg != "" {
			return AppArmorHostStatus{}, fmt.Errorf("failed to inspect AppArmor sysctl state: %w (stderr: %s)", err, msg)
		}
		return AppArmorHostStatus{}, fmt.Errorf("failed to inspect AppArmor sysctl state: %w", err)
	}
	status, parseErr := ParseAppArmorHostStatus(stdout)
	if parseErr != nil {
		return AppArmorHostStatus{}, parseErr
	}
	return status, nil
}

// ValidateAppArmorExistingZeroState validates a host whose runtime value is
// already 0 without overwriting administrator policy.
// Returns (warningMessage, blockingError).
func ValidateAppArmorExistingZeroState(hostName string, status AppArmorHostStatus) (string, error) {
	if status.BootConflict != "" {
		return "", fmt.Errorf(
			"host %s: higher-priority boot sysctl config (%s) overrides %s back to non-zero; reboot would revert the setting",
			hostName, status.BootConflict, AppArmorSysctlKey,
		)
	}
	if status.RunConflict != "" {
		return "", fmt.Errorf(
			"host %s: runtime sysctl config (%s) overrides %s back to non-zero",
			hostName, status.RunConflict, AppArmorSysctlKey,
		)
	}
	if status.ProcpsConflict != "" {
		return "", fmt.Errorf(
			"host %s: %s overrides %s back to non-zero for sysctl --system",
			hostName, status.ProcpsConflict, AppArmorSysctlKey,
		)
	}
	if status.BootPersisted != "" && status.BootPersisted != "0" && status.BootPersisted != "none" {
		return "", fmt.Errorf(
			"host %s: boot-persistent sysctl config %s sets %s=%s; reboot would revert the runtime value to %s",
			hostName, status.BootSource, AppArmorSysctlKey, status.BootPersisted, status.BootPersisted,
		)
	}
	if status.BootPersisted == "" || status.BootPersisted == "none" {
		return fmt.Sprintf(
			"%s is 0 at runtime but not persisted under /etc/sysctl.d (note: systemd-sysctl on Ubuntu 26.04 does not load /etc/sysctl.conf directly and /run/sysctl.d is cleared on reboot); to persist across reboots, create a drop-in under /etc/sysctl.d/ setting '%s = 0'",
			AppArmorSysctlKey, AppArmorSysctlKey,
		), nil
	}
	return "", nil
}

// VerifyAppArmorAppliedState strictly verifies a host AFTER ROI applied the
// AppArmor workaround. Unlike initial detection, it NEVER skips on knob=absent
// or empty/incomplete state, and requires the ROI-managed drop-in file itself
// to be present, unmodified, and effective at boot.
func VerifyAppArmorAppliedState(hostName string, status AppArmorHostStatus) error {
	if status.Knob != "0" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: %s is %q (expected 0)",
			hostName, AppArmorSysctlKey, status.Knob,
		)
	}
	if status.ManagedFile != "present_managed" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: managed file %s state is %q (expected present_managed)",
			hostName, AppArmorSysctlFilePath, status.ManagedFile,
		)
	}
	if status.BootConflict != "" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: higher-priority boot sysctl config (%s) overrides %s",
			hostName, status.BootConflict, AppArmorSysctlKey,
		)
	}
	if status.RunConflict != "" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: runtime sysctl config (%s) overrides %s",
			hostName, status.RunConflict, AppArmorSysctlKey,
		)
	}
	if status.ProcpsConflict != "" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: %s overrides %s for sysctl --system",
			hostName, status.ProcpsConflict, AppArmorSysctlKey,
		)
	}
	if status.BootPersisted != "0" {
		return fmt.Errorf(
			"host %s: post-apply verification failed: boot-persistent systemd-sysctl value is %q (source=%q, expected 0)",
			hostName, status.BootPersisted, status.BootSource,
		)
	}
	return nil
}

func checkAppArmorPreApplyConflicts(hostName string, status AppArmorHostStatus) error {
	switch status.ManagedFile {
	case "absent", "present_managed":
	case "present_customized":
		return fmt.Errorf(
			"host %s: %s contains ROI marker but was customized by administrator; preserve your changes and set %s = 0 manually",
			hostName, AppArmorSysctlFilePath, AppArmorSysctlKey,
		)
	case "present_symlink":
		return fmt.Errorf(
			"host %s: %s is a symbolic link; refusing to overwrite administrator symlink",
			hostName, AppArmorSysctlFilePath,
		)
	default:
		return fmt.Errorf(
			"host %s: unmanaged file %s already exists; update or remove it manually to set %s = 0",
			hostName, AppArmorSysctlFilePath, AppArmorSysctlKey,
		)
	}
	if status.BootConflict != "" {
		return fmt.Errorf(
			"host %s: higher-priority boot sysctl config (%s) overrides %s; resolve the conflict before installing RKE2",
			hostName, status.BootConflict, AppArmorSysctlKey,
		)
	}
	if status.RunConflict != "" {
		return fmt.Errorf(
			"host %s: runtime sysctl config (%s) overrides %s; resolve the conflict before installing RKE2",
			hostName, status.RunConflict, AppArmorSysctlKey,
		)
	}
	if status.ProcpsConflict != "" {
		return fmt.Errorf(
			"host %s: %s overrides %s for sysctl --system; resolve the conflict before installing RKE2",
			hostName, status.ProcpsConflict, AppArmorSysctlKey,
		)
	}
	return nil
}

// EnsureAppArmorForRKE2Node inspects, applies (when needed), and strictly
// verifies the AppArmor sysctl compatibility workaround on a single Kubernetes
// node. Used by both optimize.Service and addnode.PrepareNodeSystem so initial
// installation and node expansion share identical safety guarantees.
func EnsureAppArmorForRKE2Node(conn scope.SSHConnection, hostName string, targetK8sVersion string) (stepMsg string, skipped bool, err error) {
	status, err := InspectAppArmorHost(conn)
	if err != nil {
		return "", false, fmt.Errorf("host %s: %w", hostName, err)
	}
	if !status.ApplicableForInitialCheck(targetK8sVersion) {
		if status.ContainerdVersion != "" && status.ContainerdVersion != "absent" && IsContainerdPatchedForAppArmorStacking(status.ContainerdVersion) {
			return fmt.Sprintf("Skipped (patched containerd %s)", status.ContainerdVersion), true, nil
		}
		return "Skipped (AppArmor unprivileged unconfined restriction not applicable)", true, nil
	}

	switch status.Knob {
	case "0":
		warn, vErr := ValidateAppArmorExistingZeroState(hostName, status)
		if vErr != nil {
			return "", false, vErr
		}
		if warn != "" {
			logger.Log.Warnf("  [%s] %s", hostName, warn)
			return "Already 0 at runtime (not persisted under /etc/sysctl.d; admin policy preserved)", true, nil
		}
		return fmt.Sprintf("Already 0 and boot-persisted (%s); preserved", status.BootSource), true, nil

	case "1":
		if cErr := checkAppArmorPreApplyConflicts(hostName, status); cErr != nil {
			return "", false, cErr
		}

		logger.Log.Warnf(
			"  [%s] Detected %s=1 with bundled RKE2 (%s): applying workaround (%s -> 0; relaxes host unprivileged unconfined restriction while keeping container enforce mode and userns restriction intact; manual rollback: remove %s and run 'sudo sysctl -w %s=1')",
			hostName, AppArmorSysctlKey, targetK8sVersion, AppArmorSysctlFilePath, AppArmorSysctlFilePath, AppArmorSysctlKey,
		)

		if _, stderr, applyErr := conn.RunScript(ApplyAppArmorScript); applyErr != nil {
			if msg := strings.TrimSpace(stderr); msg != "" {
				return "", false, fmt.Errorf("host %s: failed to apply AppArmor workaround: %w (stderr: %s)", hostName, applyErr, msg)
			}
			return "", false, fmt.Errorf("host %s: failed to apply AppArmor workaround: %w", hostName, applyErr)
		}

		after, verifyErr := InspectAppArmorHost(conn)
		if verifyErr != nil {
			rollbackNote := bestEffortRollbackManagedFile(conn, status.ManagedFile == "absent")
			return "", false, fmt.Errorf("host %s: post-apply verification failed: %w (%s)", hostName, verifyErr, rollbackNote)
		}
		if vErr := VerifyAppArmorAppliedState(hostName, after); vErr != nil {
			rollbackNote := bestEffortRollbackManagedFile(conn, status.ManagedFile == "absent")
			return "", false, fmt.Errorf("%w (%s)", vErr, rollbackNote)
		}
		return fmt.Sprintf("Set %s=0 and persisted to %s", AppArmorSysctlKey, AppArmorSysctlFilePath), false, nil

	default:
		return "", false, fmt.Errorf("host %s: unexpected value %q for %s", hostName, status.Knob, AppArmorProcPath)
	}
}

func bestEffortRollbackManagedFile(conn scope.SSHConnection, createdNew bool) string {
	if !createdNew {
		return fmt.Sprintf("existing managed file %s retained; verify host state manually", AppArmorSysctlFilePath)
	}
	if out, _, err := conn.RunCommand(CleanupAppArmorCommand); err == nil && strings.Contains(out, "STATUS=removed") {
		return fmt.Sprintf("rolled back newly created %s; runtime sysctl value may still be 0 — restore with 'sudo sysctl -w %s=1' if needed", AppArmorSysctlFilePath, AppArmorSysctlKey)
	}
	return fmt.Sprintf("automatic rollback of %s did not confirm removal; inspect %s and runtime %s manually", AppArmorSysctlFilePath, AppArmorSysctlFilePath, AppArmorSysctlKey)
}

// FormatAppArmorPlanNotice renders the pre-confirmation security policy notice
// shown before installation or node addition when Kubernetes nodes have
// kernel.apparmor_restrict_unprivileged_unconfined=1.
func FormatAppArmorPlanNotice(affectedHosts []string) string {
	if len(affectedHosts) == 0 {
		return ""
	}
	return fmt.Sprintf(
		"⚠️  Host Security Policy Notice (Ubuntu AppArmor Compatibility):\n"+
			"  Detected %s=1 on Kubernetes node(s): %s\n"+
			"  On Ubuntu kernels with AppArmor profile stacking (//&unconfined), bundled RKE2 containerd profiles\n"+
			"  may block intra-container signals (e.g., gosu / CNB creator / Go runtime).\n"+
			"  Continuing will apply the following change on affected Kubernetes node(s):\n"+
			"    - Persist: %s (%s = 0)\n"+
			"    - Runtime: sysctl -w %s=0\n"+
			"  Security impact: relaxes host-wide AppArmor restriction on unprivileged unconfined profile transitions\n"+
			"    (container profiles stay in enforce mode and userns restriction remains unchanged).\n"+
			"  Manual rollback: remove %s and run 'sudo sysctl -w %s=1'.\n"+
			"    (Node/cluster removal automatically deletes unmodified %s; runtime value resets on reboot or via sysctl -w.)\n\n",
		AppArmorSysctlKey,
		strings.Join(affectedHosts, ", "),
		AppArmorSysctlFilePath,
		AppArmorSysctlKey,
		AppArmorSysctlKey,
		AppArmorSysctlFilePath,
		AppArmorSysctlKey,
		AppArmorSysctlFilePath,
	)
}

// renderManualRecoverySnippet renders a standalone POSIX sh command that
// shares ROI's canonical 4-line managed file template and safely handles
// absent, canonical managed, and custom/symlink files with rollback on
// runtime sysctl failure.
func renderManualRecoverySnippet(p appArmorPaths) string {
	return fmt.Sprintf(`sudo sh -eu <<'EOF_RECOVER'
PROC_FILE=%s
MANAGED_FILE=%s
SYSCTL_BIN=%s
SYSCTL_KEY=%s
created_new=0
if [ ! -e "$MANAGED_FILE" ] && [ ! -L "$MANAGED_FILE" ]; then
  mkdir -p "$(dirname "$MANAGED_FILE")"
  tmp=$(mktemp "$(dirname "$MANAGED_FILE")/.99-rainbond-apparmor.conf.XXXXXX")
  cat > "$tmp" <<'EOF_ROI_CONF'
%sEOF_ROI_CONF
  chmod 0644 "$tmp"
  mv -f "$tmp" "$MANAGED_FILE"
  created_new=1
elif [ -L "$MANAGED_FILE" ] || [ ! -f "$MANAGED_FILE" ] || ! cmp -s "$MANAGED_FILE" - <<'EOF_ROI_CONF'
%sEOF_ROI_CONF
then
  echo "Refusing to overwrite existing custom/symlink file: $MANAGED_FILE" >&2
  exit 1
fi
if ! "$SYSCTL_BIN" -w "${SYSCTL_KEY}=0" >/dev/null || [ "$(tr -d ' \t\r\n' < "$PROC_FILE")" != "0" ]; then
  [ "$created_new" = "1" ] && rm -f -- "$MANAGED_FILE"
  echo "Failed to apply runtime ${SYSCTL_KEY}=0" >&2
  exit 1
fi
EOF_RECOVER`,
		shellQuote(p.ProcFile),
		shellQuote(p.ManagedFile),
		shellQuote(p.SysctlBin),
		shellQuote(AppArmorSysctlKey),
		AppArmorManagedFileContent(),
		AppArmorManagedFileContent(),
	)
}

// AppArmorManualRecoveryHint returns standalone node-side recovery guidance
// for broken clusters where Kubernetes API is unreachable while affected nodes
// have kernel.apparmor_restrict_unprivileged_unconfined=1.
func AppArmorManualRecoveryHint(affectedHosts []string) string {
	return fmt.Sprintf(
		"Note: Detected %s=1 on Kubernetes node(s): %s.\n"+
			"API unreachability can have other causes; first confirm whether AppArmor signal denials occurred on affected nodes:\n"+
			"  sudo dmesg | grep 'apparmor=\"DENIED\"'\n"+
			"If signal denials on stacked profiles (//&unconfined) are present, inspect all sysctl locations (including /run/sysctl.d) for conflicts before changing anything:\n"+
			"  grep -rn apparmor_restrict_unprivileged_unconfined /etc/sysctl.d /run/sysctl.d /usr/local/lib/sysctl.d /usr/lib/sysctl.d /lib/sysctl.d /etc/sysctl.conf 2>/dev/null\n"+
			"If no higher-priority file overrides it to 1, apply the canonical ROI-managed drop-in safely (preserves custom/symlink files and rolls back on failure):\n"+
			"%s\n"+
			"Recover control-plane nodes one by one (restart rke2-server / rke2-agent or reboot, verifying node/API health before moving to the next node), then re-run 'roi up'.",
		AppArmorSysctlKey,
		strings.Join(affectedHosts, ", "),
		renderManualRecoverySnippet(defaultAppArmorPaths()),
	)
}
