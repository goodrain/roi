package preflight

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const minimumAvailableBytes int64 = 20 * 1024 * 1024 * 1024

// StorageValidator validates install target paths.
type StorageValidator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

// NewStorageValidator creates a storage validator.
func NewStorageValidator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *StorageValidator {
	return &StorageValidator{
		cluster:    cluster,
		sshManager: sshManager,
	}
}

// Name returns the validator name.
func (v *StorageValidator) Name() string {
	return "storage"
}

// Validate validates install paths.
func (v *StorageValidator) Validate(report *Report) error {
	if v == nil || v.cluster == nil || v.sshManager == nil {
		return nil
	}

	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		conn, err := v.sshManager.Connect(host)
		if err != nil {
			report.AddBlocker("storage.connect.failed", host.Name, fmt.Sprintf("failed to connect to %s for storage validation: %v", host.Name, err))
			continue
		}

		if v.requiresKubernetesPaths(host.Name) {
			if err := v.checkPathAvailableSpace(conn, host.Name, "/var/lib/rancher/rke2", report); err != nil {
				return err
			}
			if err := v.checkPathAvailableSpace(conn, host.Name, "/opt/rainbond", report); err != nil {
				return err
			}
		}

		if v.cluster.Storage.NFS.Enabled && !v.cluster.Storage.NFS.IsExternalNFS() && v.cluster.HasRole(host.Name, "nfs-server") {
			if err := v.checkPathAvailableSpace(conn, host.Name, v.cluster.Storage.NFS.SharePath, report); err != nil {
				return err
			}
		}
	}

	return nil
}

func (v *StorageValidator) requiresKubernetesPaths(hostName string) bool {
	return v.cluster.HasRole(hostName, "etcd") ||
		v.cluster.HasRole(hostName, "master") ||
		v.cluster.HasRole(hostName, "worker") ||
		v.cluster.HasRole(hostName, "rbd-gateway") ||
		v.cluster.HasRole(hostName, "rbd-chaos")
}

func (v *StorageValidator) checkPathAvailableSpace(conn scope.SSHConnection, hostName, path string, report *Report) error {
	stdout, _, err := conn.RunCommand(availableSpaceCommand(path))
	if err != nil {
		return err
	}

	availableBytes, err := strconv.ParseInt(strings.TrimSpace(stdout), 10, 64)
	if err != nil {
		return fmt.Errorf("failed to parse available space for %s on %s: %w", path, hostName, err)
	}

	if availableBytes < 0 {
		return fmt.Errorf("invalid negative available space for %s on %s: %d bytes", path, hostName, availableBytes)
	}
	if availableBytes <= minimumAvailableBytes {
		report.AddBlocker("storage.path.capacity", hostName, fmt.Sprintf("insufficient available space on %s: %.2f GiB (%d bytes; required: more than 20 GiB)", path, float64(availableBytes)/(1024*1024*1024), availableBytes))
	}

	return nil
}

func availableSpaceCommand(path string) string {
	return fmt.Sprintf(`target='%s'; while [ ! -e "$target" ] && [ "$target" != "/" ]; do target=$(dirname -- "$target"); done; df -B1 --output=avail -- "$target" | tail -1`, strings.ReplaceAll(path, "'", "'\"'\"'"))
}
