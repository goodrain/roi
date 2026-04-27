package rke2

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Connection defines the interface for SSH operations needed by RKE2 installer
type Connection interface {
	// RunCommand executes a command and returns stdout, stderr, and error
	RunCommand(cmd string) (stdout, stderr string, err error)

	// Upload uploads a local file to remote host
	Upload(localPath, remotePath string) error

	// WriteFile writes content to a file on remote host
	WriteFile(path, content string, mode int) error

	// ReadFile reads a file from remote host
	ReadFile(path string) (string, error)

	// GetHost returns the host address
	GetHost() string

	// IsLocal reports whether commands execute on the current machine without SSH.
	IsLocal() bool
}

// ScopeConnectionAdapter adapts scope.SSHConnectionImpl to Connection interface
type ScopeConnectionAdapter struct {
	conn *scope.SSHConnectionImpl
	host string
}

// NewConnection creates a new connection adapter from scope.SSHConnectionImpl
func NewConnection(conn *scope.SSHConnectionImpl, host string) Connection {
	return &ScopeConnectionAdapter{
		conn: conn,
		host: host,
	}
}

// RunCommand executes a command on the remote host
func (a *ScopeConnectionAdapter) RunCommand(cmd string) (string, string, error) {
	return a.conn.RunCommand(cmd)
}

// Upload uploads a file to the remote host
func (a *ScopeConnectionAdapter) Upload(localPath, remotePath string) error {
	return a.conn.Upload(localPath, remotePath)
}

// WriteFile writes content to a file on the remote host
func (a *ScopeConnectionAdapter) WriteFile(path, content string, mode int) error {
	return a.conn.WriteFile(path, content, mode)
}

// ReadFile reads a file from the remote host
func (a *ScopeConnectionAdapter) ReadFile(path string) (string, error) {
	return a.conn.ReadFile(path)
}

// GetHost returns the host address
func (a *ScopeConnectionAdapter) GetHost() string {
	return a.host
}

// IsLocal reports whether the underlying scope connection executes locally.
func (a *ScopeConnectionAdapter) IsLocal() bool {
	return a.conn.IsLocal()
}

// Helper functions for common operations

// RunCommandSimple runs a command and only returns stdout and error
func RunCommandSimple(conn Connection, cmd string) (string, error) {
	stdout, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		if stderr != "" {
			return stdout, fmt.Errorf("%w: %s", err, stderr)
		}
		return stdout, err
	}
	return stdout, nil
}

// RunCommandQuiet runs a command and discards output
func RunCommandQuiet(conn Connection, cmd string) error {
	_, _, err := conn.RunCommand(cmd)
	return err
}

// FileExists checks if a file exists on remote host
func FileExists(conn Connection, path string) bool {
	cmd := fmt.Sprintf("test -f %s", path)
	_, _, err := conn.RunCommand(cmd)
	return err == nil
}

// DirExists checks if a directory exists on remote host
func DirExists(conn Connection, path string) bool {
	cmd := fmt.Sprintf("[ -d %s ]", path)
	_, _, err := conn.RunCommand(cmd)
	return err == nil
}

// CreateDir creates a directory on remote host
func CreateDir(conn Connection, path string) error {
	cmd := fmt.Sprintf("mkdir -p %s", path)
	return RunCommandQuiet(conn, cmd)
}

// RemoveFile removes a file on remote host
func RemoveFile(conn Connection, path string) error {
	cmd := fmt.Sprintf("rm -f %s", path)
	return RunCommandQuiet(conn, cmd)
}

// Chmod changes file permissions on remote host
func Chmod(conn Connection, path string, mode int) error {
	cmd := fmt.Sprintf("chmod %o %s", mode, path)
	return RunCommandQuiet(conn, cmd)
}
