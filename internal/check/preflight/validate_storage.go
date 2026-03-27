package preflight

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	minAvailableRKE2GB   = 40
	minAvailableRainbond = 40
	minAvailableHarborGB = 50
	minAvailableNFSGB    = 50
)

// StorageValidator validates install target paths and LVM devices.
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

// Validate validates install paths and configured LVM devices.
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
			if err := v.checkPathAvailableSpace(conn, host.Name, "/var/lib/rancher/rke2", minAvailableRKE2GB, report); err != nil {
				return err
			}
			if err := v.checkPathAvailableSpace(conn, host.Name, "/opt/rainbond", minAvailableRainbond, report); err != nil {
				return err
			}
		}

		if v.cluster.Storage.NFS.Enabled && !v.cluster.Storage.NFS.IsExternalNFS() && v.cluster.HasRole(host.Name, "nfs-server") {
			if err := v.checkPathAvailableSpace(conn, host.Name, v.cluster.Storage.NFS.SharePath, minAvailableNFSGB, report); err != nil {
				return err
			}
		}

		if v.cluster.Registry.Harbor.Enabled && v.cluster.HasRole(host.Name, "registry") {
			dataDir := v.cluster.Registry.Harbor.DataDir
			if dataDir == "" {
				dataDir = "/mnt/registry"
			}
			if err := v.checkPathAvailableSpace(conn, host.Name, dataDir, minAvailableHarborGB, report); err != nil {
				return err
			}
		}

		if v.cluster.Storage.LVM.Enabled {
			if err := v.validateLVMDevices(conn, host.Name, report); err != nil {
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

func (v *StorageValidator) checkPathAvailableSpace(conn scope.SSHConnection, hostName, path string, minGB int, report *Report) error {
	stdout, _, err := conn.RunCommand(availableSpaceCommand(path))
	if err != nil {
		return err
	}

	availableGB, err := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil {
		return fmt.Errorf("failed to parse available space for %s on %s: %w", path, hostName, err)
	}

	if availableGB < minGB {
		report.AddBlocker("storage.path.capacity", hostName, fmt.Sprintf("insufficient available space on %s: %dGB (minimum required: %dGB)", path, availableGB, minGB))
	}

	return nil
}

func (v *StorageValidator) validateLVMDevices(conn scope.SSHConnection, hostName string, report *Report) error {
	devices := v.cluster.Storage.LVM.NodeDevices[hostName]
	for _, device := range devices {
		stdout, _, err := conn.RunCommand(fmt.Sprintf("test -e %s && echo 'exists' || echo 'missing'", device))
		if err != nil {
			return err
		}
		if strings.TrimSpace(stdout) != "exists" {
			report.AddBlocker("storage.lvm.device.missing", hostName, fmt.Sprintf("LVM device %s not found", device))
			continue
		}

		stdout, _, err = conn.RunCommand(fmt.Sprintf("test -b %s && echo 'block' || echo 'not-block'", device))
		if err != nil {
			return err
		}
		if strings.TrimSpace(stdout) != "block" {
			report.AddBlocker("storage.lvm.device.invalid", hostName, fmt.Sprintf("LVM device %s is not a block device", device))
		}
	}

	return nil
}

func availableSpaceCommand(path string) string {
	return fmt.Sprintf(`path="%s"; target="$path"; while [ ! -e "$target" ] && [ "$target" != "/" ]; do target=$(dirname "$target"); done; df -BG --output=avail "$target" | tail -1 | tr -d ' G'`, path)
}
