package node

import (
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// StopRKE2Service stops the RKE2 service (server or agent)
func StopRKE2Service(conn scope.SSHConnection, nodeName string) error {
	logger.Log.Debugf("[%s] stopping RKE2 service", nodeName)

	// Try to stop both server and agent (one will fail, that's ok)
	conn.RunCommand("systemctl stop rke2-server 2>/dev/null || systemctl stop rke2-agent 2>/dev/null || true")

	logger.Log.Debugf("[%s] RKE2 service stopped", nodeName)
	return nil
}

// UninstallRKE2 runs the RKE2 uninstall script and cleans up data
func UninstallRKE2(conn scope.SSHConnection, nodeName, nodeType string) error {
	logger.Log.Infof("[%s] running uninstall script", nodeName)
	logger.Log.Debugf("[%s] uninstalling RKE2 (node type: %s)", nodeName, nodeType)

	stdout, stderr, err := conn.RunCommand("/usr/local/bin/rke2-uninstall.sh")
	if err != nil {
		logger.Log.Warnf("Uninstall script failed (continuing anyway): %s", stderr)
		logger.Log.Debugf("Uninstall stdout: %s", stdout)
		// Not fatal - script might not exist or already run
	}

	// Note: We don't delete NFS data directory (/nfs-data/k8s) to preserve data
	// If you need to clean it up, manually run: rm -rf /nfs-data/k8s

	logger.Log.Infof("[%s] uninstall completed", nodeName)
	return nil
}
