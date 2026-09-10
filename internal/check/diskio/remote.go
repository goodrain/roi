package diskio

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	fiobinary "github.com/rainbond/rainbond-offline-installer/fio-linux-static"
	"github.com/rainbond/rainbond-offline-installer/internal/check/architecture"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

var stagingDirectoryPattern = regexp.MustCompile(`^/var/tmp/roi-fio\.[A-Za-z0-9]{8}$`)

// Check measures a private file on the filesystem that will hold target's data.
// No existing data files, raw devices, or system-installed fio are used.
func Check(conn scope.SSHConnection, target string) (result Result, err error) {
	defer func() {
		if err != nil {
			result.Pass = false
			result.Warning = false
		}
	}()
	if conn == nil {
		return result, fmt.Errorf("disk IO check requires a connection")
	}
	if err := validateTarget(target); err != nil {
		return result, err
	}
	stdout, stderr, err := conn.RunCommand("timeout --kill-after=2s 5s uname -m")
	if err != nil {
		return result, commandError("inspect node architecture (requires timeout)", stderr, err)
	}
	arch, err := architecture.Normalize(strings.TrimSpace(stdout))
	if err != nil {
		return result, err
	}
	data, digest, err := fiobinary.Binary(arch)
	if err != nil {
		return result, err
	}

	stdout, stderr, err = conn.RunCommand(boundedScript(prepareScript(target), 10))
	if err != nil {
		return result, commandError("prepare disk IO check", stderr, err)
	}
	parts := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(parts) != 2 || !stagingDirectoryPattern.MatchString(parts[1]) {
		return result, fmt.Errorf("invalid disk IO preparation response")
	}
	base, staging := parts[0], parts[1]
	defer func() {
		_, stderr, cleanupErr := conn.RunCommand(boundedScript("rm -rf -- "+shellQuote(staging), 5))
		if cleanupErr != nil {
			err = errors.Join(err, commandError("remove temporary fio", stderr, cleanupErr))
		}
	}()
	if err := validateTarget(base); err != nil {
		return result, err
	}

	local, err := os.CreateTemp("", "roi-fio-*")
	if err != nil {
		return result, err
	}
	defer os.Remove(local.Name())
	if _, err := local.Write(data); err != nil {
		local.Close()
		return result, err
	}
	if err := local.Chmod(0700); err != nil {
		local.Close()
		return result, err
	}
	if err := local.Close(); err != nil {
		return result, err
	}
	binary := path.Join(staging, "fio")
	if err := conn.Upload(local.Name(), binary); err != nil {
		return result, fmt.Errorf("upload embedded fio: %w", err)
	}
	checksum := "printf '%s\\n' " + shellQuote(digest+"  "+binary) + " | sha256sum -c -"
	if _, stderr, err := conn.RunCommand(boundedScript(checksum, 5)); err != nil {
		return result, commandError("verify uploaded fio checksum", stderr, err)
	}

	result, err = evaluateProbe(func(seconds int) (Measurement, error) {
		stdout, stderr, err := conn.RunCommand(boundedScript(measureScript(base, binary, seconds), seconds+10))
		if err != nil {
			return Measurement{}, commandError("run fio synchronous-write test", stderr, err)
		}
		m, err := parseFio(stdout)
		if err == nil && m.RuntimeMillis < int64(seconds)*1000 {
			err = fmt.Errorf("fio stopped early: %d ms (expected at least %d ms)", m.RuntimeMillis, seconds*1000)
		}
		return m, err
	})
	result.Path, result.TestDirectory = target, base
	return result, err
}

func validateTarget(target string) error {
	clean := path.Clean(target)
	if !path.IsAbs(target) || strings.ContainsAny(target, "\x00\r\n") {
		return fmt.Errorf("disk IO target must be an absolute directory path without line breaks")
	}
	for _, reserved := range []string{"/dev", "/proc", "/sys"} {
		if clean == reserved || strings.HasPrefix(clean, reserved+"/") {
			return fmt.Errorf("disk IO target cannot be a device or virtual filesystem: %s", target)
		}
	}
	return nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func boundedScript(script string, seconds int) string {
	return fmt.Sprintf("timeout --kill-after=2s %ds /bin/bash -c %s", seconds, shellQuote(script))
}

func prepareScript(target string) string {
	return `# roi-diskio:prepare
set -eu
command -v sha256sum >/dev/null
target=` + shellQuote(target) + `
while [ ! -e "$target" ]; do
    if [ -L "$target" ]; then echo "broken target symlink: $target" >&2; exit 1; fi
    [ "$target" != / ] || exit 1
    target=$(dirname -- "$target")
done
[ -d "$target" ] || { echo "target is not a directory: $target" >&2; exit 1; }
base=$(cd -- "$target" && pwd -P)
case "$base" in /dev|/dev/*|/proc|/proc/*|/sys|/sys/*) echo 'virtual target is not a data disk' >&2; exit 1;; esac
fstype=$(stat -f -c %T -- "$base")
case "$fstype" in tmpfs|ramfs) echo 'target is memory-backed, not a data disk' >&2; exit 1;; esac
available=$(df -Pk -- "$base" | awk 'NR == 2 {print $4}')
case "$available" in ''|*[!0-9]*) echo 'cannot determine available disk space' >&2; exit 1;; esac
[ "$available" -ge 65536 ] || { echo 'disk IO check requires 64 MiB of available space' >&2; exit 1; }
staging=$(mktemp -d /var/tmp/roi-fio.XXXXXXXX)
printf '%s\n%s\n' "$base" "$staging"
`
}

func measureScript(base, binary string, seconds int) string {
	return fmt.Sprintf(`# roi-diskio:measure
set -eu
probe=$(mktemp -d -- %s)
cleanup() { rm -rf -- "$probe" || { echo 'failed to remove disk IO test file' >&2; exit 1; }; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
timeout --kill-after=2s %ds %s --name=roi-diskio --filename="$probe/data" \
    --ioengine=sync --rw=write --bs=4k --size=16m --numjobs=1 --iodepth=1 \
    --fdatasync=1 --runtime=%d --time_based=1 --eta=never --output-format=json
`, shellQuote(path.Join(base, ".roi-diskio.XXXXXXXX")), seconds+5, shellQuote(binary), seconds)
}

func commandError(operation, stderr string, err error) error {
	detail := strings.TrimSpace(stderr)
	if len(detail) > 1024 {
		detail = detail[:1024]
	}
	if detail == "" {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return fmt.Errorf("%s: %w (%s)", operation, err, detail)
}
