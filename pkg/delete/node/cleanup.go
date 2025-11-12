package node

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// CleanupPaths defines the directories and files to clean up
var CleanupPaths = []string{
	"/etc/rancher/rke2",
	"/var/lib/rancher/rke2",
	"/etc/rancher/node",
	"/var/lib/kubelet",
	"/etc/cni",
	"/opt/cni",
	"/var/lib/cni",
	"/var/run/calico",
	"/etc/NetworkManager/conf.d/rke2-canal.conf",
}

// CleanupSystem removes all RKE2 related files and configurations
func CleanupSystem(conn scope.SSHConnection) error {
	logger.Log.Info("Cleaning up system...")

	// 1. Remove directories
	for _, path := range CleanupPaths {
		cmd := fmt.Sprintf("rm -rf %s", path)
		conn.RunCommand(cmd)
	}

	// 2. Clean iptables rules
	conn.RunCommand("iptables -F 2>/dev/null || true")
	conn.RunCommand("iptables -t nat -F 2>/dev/null || true")

	logger.Log.Info("✓ System cleaned")
	return nil
}
