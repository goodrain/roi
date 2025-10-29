package nfs

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// InstallProvisioner installs NFS provisioner in Kubernetes
func (s *Service) InstallProvisioner(conn scope.SSHConnection) error {
	logger.Log.Info("Installing NFS provisioner...")

	// Get NFS server configuration
	nfsServerIP := s.cluster.GetNFSServerIP()
	if nfsServerIP == "" {
		return fmt.Errorf("NFS server IP not found")
	}

	sharePath := s.config.SharePath
	storageClassName := s.config.StorageClassName

	// Check if Helm is available
	_, _, err := conn.RunCommand("helm version")
	if err != nil {
		return fmt.Errorf("helm is not available, install Helm first")
	}

	// Add NFS provisioner Helm repository
	logger.Log.Info("Adding NFS provisioner Helm repository...")
	conn.RunCommand("helm repo add nfs-subdir-external-provisioner https://kubernetes-sigs.github.io/nfs-subdir-external-provisioner/")
	conn.RunCommand("helm repo update")

	// Create namespace
	namespace := "nfs-provisioner"
	logger.Log.Infof("Creating namespace: %s", namespace)
	conn.RunCommand(fmt.Sprintf("kubectl create namespace %s 2>/dev/null || true", namespace))

	// Prepare values
	values := fmt.Sprintf(`
nfs:
  server: %s
  path: %s

storageClass:
  name: %s
  defaultClass: %t
  reclaimPolicy: %s
  archiveOnDelete: %t
`,
		nfsServerIP,
		sharePath,
		storageClassName,
		s.config.IsDefaultSC,
		s.config.ReclaimPolicy,
		s.config.ArchiveOnDelete,
	)

	// Write values to file
	valuesPath := "/tmp/nfs-provisioner-values.yaml"
	if sshConn, ok := conn.(*scope.SSHConnectionImpl); ok {
		if err := sshConn.WriteFile(valuesPath, values, 0644); err != nil {
			return fmt.Errorf("failed to write NFS provisioner values: %w", err)
		}
	} else {
		return fmt.Errorf("unsupported connection type")
	}

	// Install NFS provisioner
	logger.Log.Info("Installing NFS provisioner via Helm...")
	installCmd := fmt.Sprintf(
		"helm upgrade --install nfs-provisioner nfs-subdir-external-provisioner/nfs-subdir-external-provisioner "+
			"--namespace %s "+
			"--values %s "+
			"--wait "+
			"--timeout 10m",
		namespace,
		valuesPath,
	)

	_, stderr, err := conn.RunCommand(installCmd)
	if err != nil {
		return fmt.Errorf("failed to install NFS provisioner (stderr: %s): %w", stderr, err)
	}

	logger.Log.Infof("✓ NFS provisioner installed (StorageClass: %s)", storageClassName)

	// Cleanup
	conn.RunCommand(fmt.Sprintf("rm -f %s", valuesPath))

	return nil
}

// VerifyProvisioner checks if NFS provisioner is running
func (s *Service) VerifyProvisioner(conn scope.SSHConnection) error {
	namespace := "nfs-provisioner"

	logger.Log.Info("Verifying NFS provisioner...")

	// Check if deployment exists and is ready
	cmd := fmt.Sprintf("kubectl get deployment -n %s -o jsonpath='{.items[0].status.readyReplicas}' 2>/dev/null || echo '0'", namespace)
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil || stdout == "0" || stdout == "" {
		return fmt.Errorf("NFS provisioner deployment is not ready")
	}

	// Check if StorageClass exists
	storageClassName := s.config.StorageClassName
	cmd = fmt.Sprintf("kubectl get storageclass %s 2>/dev/null && echo 'ok' || echo 'not found'", storageClassName)
	stdout, _, err = conn.RunCommand(cmd)
	if err != nil || stdout != "ok\n" {
		return fmt.Errorf("StorageClass %s not found", storageClassName)
	}

	logger.Log.Info("✓ NFS provisioner verification passed")
	return nil
}
