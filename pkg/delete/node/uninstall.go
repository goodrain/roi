package node

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// StopRKE2Service stops the RKE2 service (server or agent)
func StopRKE2Service(conn scope.SSHConnection) error {
	logger.Log.Info("Stopping RKE2 service...")

	// Try to stop both server and agent (one will fail, that's ok)
	conn.RunCommand("systemctl stop rke2-server 2>/dev/null || systemctl stop rke2-agent 2>/dev/null || true")

	logger.Log.Info("✓ RKE2 service stopped")
	return nil
}

// UninstallRKE2 runs the RKE2 uninstall script and cleans up data
func UninstallRKE2(conn scope.SSHConnection, nodeType string) error {
	logger.Log.Info("Uninstalling RKE2...")

	var script string
	if nodeType == "server" {
		script = "/usr/local/bin/rke2-uninstall.sh"
	} else {
		script = "/usr/local/bin/rke2-agent-uninstall.sh"
	}

	stdout, stderr, err := conn.RunCommand(script)
	if err != nil {
		logger.Log.Warnf("Uninstall script failed (continuing anyway): %s", stderr)
		logger.Log.Debugf("Uninstall stdout: %s", stdout)
		// Not fatal - script might not exist or already run
	}

	// Clean up NFS data directory if it exists
	logger.Log.Info("Cleaning up NFS data directory...")
	_, stderr, err = conn.RunCommand("rm -rf /nfs-data/k8s 2>/dev/null || true")
	if err != nil {
		logger.Log.Warnf("Failed to clean NFS data directory: %s (continuing anyway)", stderr)
	} else {
		logger.Log.Info("✓ NFS data directory cleaned")
	}

	logger.Log.Info("✓ RKE2 uninstalled")
	return nil
}
