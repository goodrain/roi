package node

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	stopRKE2ServicesCommand = `for service in rke2-server rke2-agent; do
  if systemctl is-active --quiet "$service"; then
    systemctl stop "$service" || exit 1
  fi
done`
	verifyRKE2ServicesStoppedCommand = `for service in rke2-server rke2-agent; do
  if systemctl is-active --quiet "$service"; then
    echo "$service is still active" >&2
    exit 1
  fi
done`
	restoreAgentServiceStateCommand = `systemctl unmask rke2-server && systemctl daemon-reload`
	uninstallRKE2Command            = `if [ -x /usr/local/bin/rke2-uninstall.sh ]; then
  /usr/local/bin/rke2-uninstall.sh
elif [ -e /usr/local/bin/rke2-uninstall.sh ]; then
  echo "/usr/local/bin/rke2-uninstall.sh is not executable" >&2
  exit 1
fi`
)

// StopRKE2Service stops the RKE2 service (server or agent)
func StopRKE2Service(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Debugf("[%s] stopping RKE2 service", nodeName)

	_, stderr, err := conn.RunCommand(stopRKE2ServicesCommand)
	if err != nil {
		return commandError("failed to stop RKE2 service", stderr, err)
	}
	if err := verifyRKE2ServicesStopped(conn); err != nil {
		return err
	}

	logger.Log.Debugf("[%s] RKE2 service stopped", nodeName)
	return nil
}

// UninstallRKE2 runs the RKE2 uninstall script and cleans up data
func UninstallRKE2(conn scope.SSHConnection, nodeName, nodeType string) error {
	logger.Log.Infof("[%s] running uninstall script", nodeName)
	logger.Log.Debugf("[%s] uninstalling RKE2 (node type: %s)", nodeName, nodeType)

	stdout, stderr, err := conn.RunCommand(uninstallRKE2Command)
	if err != nil {
		logger.Log.Debugf("Uninstall stdout: %s", stdout)
		return commandError("failed to run RKE2 uninstall script", stderr, err)
	}
	if err := verifyRKE2ServicesStopped(conn); err != nil {
		return fmt.Errorf("failed to verify RKE2 uninstall: %w", err)
	}
	if nodeType == "agent" {
		_, stderr, err := conn.RunCommand(restoreAgentServiceStateCommand)
		if err != nil {
			return commandError("failed to restore RKE2 service state", stderr, err)
		}
	}

	// Clean up ROI-managed AppArmor sysctl drop-in only if unmodified by the admin.
	// Propagate actual deletion errors so callers (such as DeleteNode) do not
	// silently continue with stale sysctl files left behind.
	stdout, stderr, err = conn.RunCommand(optimize.CleanupAppArmorCommand)
	if err != nil {
		return commandError("failed to clean up ROI-managed AppArmor sysctl configuration", stderr, err)
	}
	if strings.Contains(stdout, "STATUS=removed") {
		logger.Log.Infof(
			"[%s] removed ROI-managed %s (runtime %s stays at its current value until reboot or 'sudo sysctl -w %s=1')",
			nodeName, optimize.AppArmorSysctlFilePath, optimize.AppArmorSysctlKey, optimize.AppArmorSysctlKey,
		)
	} else if strings.Contains(stdout, "STATUS=customized_preserved") || strings.Contains(stdout, "STATUS=symlink_preserved") || strings.Contains(stdout, "STATUS=unmanaged_preserved") {
		logger.Log.Infof("[%s] preserved administrator-managed %s (%s)", nodeName, optimize.AppArmorSysctlFilePath, strings.TrimSpace(stdout))
	}

	// Note: We don't delete NFS data directory (/nfs-data/k8s) to preserve data
	// If you need to clean it up, manually run: rm -rf /nfs-data/k8s

	logger.Log.Infof("[%s] uninstall completed", nodeName)
	return nil
}

func verifyRKE2ServicesStopped(conn scope.SSHConnection) error {
	_, stderr, err := conn.RunCommand(verifyRKE2ServicesStoppedCommand)
	if err != nil {
		return commandError("RKE2 service is still active", stderr, err)
	}
	return nil
}
