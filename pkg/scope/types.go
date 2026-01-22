package scope

import (
	"io"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
)

// ClusterScope represents the global cluster context and shared resources
// This is the main dependency injection container for the entire installation
type ClusterScope struct {
	// Cluster configuration
	Cluster *v1alpha1.Cluster

	// Installation options
	Options *options.InstallOptions

	// Base directory for storing installation files, scripts, and resources
	BaseDir string

	// SSH manager for creating connections to remote hosts
	SSHManager SSHManager

	// File manager for remote file operations
	FileManager FileManager

	// Template engine for rendering configuration files
	TemplateEngine TemplateEngine

	// Runtime data directory (for storing state, logs, etc.)
	RuntimeDir string

	// Package directory (for offline packages)
	PackageDir string
}

// MachineScope represents the context for a single machine/host
// It provides access to the cluster scope and machine-specific resources
type MachineScope struct {
	// Parent cluster scope
	ClusterScope *ClusterScope

	// Host configuration
	Host *v1alpha1.HostConfig

	// SSH connection to this host
	Connection SSHConnection

	// Hostname of the machine
	Hostname string

	// Roles assigned to this machine
	Roles []string
}

// SSHManager manages SSH connections to remote hosts
type SSHManager interface {
	// Connect creates a new SSH connection to a host
	Connect(host *v1alpha1.HostConfig) (SSHConnection, error)

	// Close closes all managed connections
	Close() error
}

// SSHConnection represents an active SSH connection to a remote host
type SSHConnection interface {
	// RunCommand executes a command on the remote host
	RunCommand(cmd string) (stdout, stderr string, err error)

	// RunCommandStream executes a command and streams output in real-time
	RunCommandStream(cmd string, stdout, stderr io.Writer) error

	// RunScript executes a script on the remote host
	RunScript(script string) (stdout, stderr string, err error)

	// Upload uploads a file to the remote host
	Upload(localPath, remotePath string) error

	// Download downloads a file from the remote host
	Download(remotePath, localPath string) error

	// Close closes the connection
	Close() error

	// IsAlive checks if the connection is still alive
	IsAlive() bool
}

// FileManager manages file operations on remote hosts
type FileManager interface {
	// WriteFile writes content to a file on the remote host
	WriteFile(conn SSHConnection, path, content string, mode int) error

	// ReadFile reads content from a file on the remote host
	ReadFile(conn SSHConnection, path string) (string, error)

	// FileExists checks if a file exists on the remote host
	FileExists(conn SSHConnection, path string) (bool, error)

	// CreateDirectory creates a directory on the remote host
	CreateDirectory(conn SSHConnection, path string, mode int) error

	// RemoveFile removes a file from the remote host
	RemoveFile(conn SSHConnection, path string) error

	// CopyFile copies a file on the remote host
	CopyFile(conn SSHConnection, src, dst string) error
}

// TemplateEngine renders template files with data
type TemplateEngine interface {
	// Render renders a template with the given data
	Render(templatePath string, data interface{}) (string, error)

	// RenderString renders a template string with the given data
	RenderString(templateContent string, data interface{}) (string, error)
}

// NewClusterScope creates a new cluster scope
func NewClusterScope(cluster *v1alpha1.Cluster, opts *options.InstallOptions) (*ClusterScope, error) {
	baseDir := "/opt/rainbond-installer"
	if opts.ConfigPath != "" {
		// Could customize base directory based on config
	}

	return &ClusterScope{
		Cluster:    cluster,
		Options:    opts,
		BaseDir:    baseDir,
		RuntimeDir: baseDir + "/runtime",
		PackageDir: baseDir + "/packages",
	}, nil
}

// NewMachineScope creates a new machine scope for a specific host
func NewMachineScope(clusterScope *ClusterScope, host *v1alpha1.HostConfig) (*MachineScope, error) {
	// Determine roles for this host
	roles := clusterScope.Cluster.GetHostRoles(host.Name)

	return &MachineScope{
		ClusterScope: clusterScope,
		Host:         host,
		Roles:        roles,
	}, nil
}

// GetMasterNodes returns all master nodes
func (cs *ClusterScope) GetMasterNodes() []*v1alpha1.HostConfig {
	return cs.Cluster.GetHostsByRole("master")
}

// GetWorkerNodes returns all worker nodes
func (cs *ClusterScope) GetWorkerNodes() []*v1alpha1.HostConfig {
	return cs.Cluster.GetHostsByRole("worker")
}

// GetEtcdNodes returns all etcd nodes
func (cs *ClusterScope) GetEtcdNodes() []*v1alpha1.HostConfig {
	return cs.Cluster.GetHostsByRole("etcd")
}

// IsMaster checks if this machine is a master node
func (ms *MachineScope) IsMaster() bool {
	for _, role := range ms.Roles {
		if role == "master" {
			return true
		}
	}
	return false
}

// IsWorker checks if this machine is a worker node
func (ms *MachineScope) IsWorker() bool {
	for _, role := range ms.Roles {
		if role == "worker" {
			return true
		}
	}
	return false
}

// IsEtcd checks if this machine is an etcd node
func (ms *MachineScope) IsEtcd() bool {
	for _, role := range ms.Roles {
		if role == "etcd" {
			return true
		}
	}
	return false
}

// HasRole checks if this machine has a specific role
func (ms *MachineScope) HasRole(role string) bool {
	for _, r := range ms.Roles {
		if r == role {
			return true
		}
	}
	return false
}
