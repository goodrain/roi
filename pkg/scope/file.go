package scope

import (
	"fmt"
)

// FileManagerImpl implements FileManager
type FileManagerImpl struct{}

// NewFileManager creates a new file manager
func NewFileManager() FileManager {
	return &FileManagerImpl{}
}

// WriteFile writes content to a file on the remote host
func (f *FileManagerImpl) WriteFile(conn SSHConnection, path, content string, mode int) error {
	if sshConn, ok := conn.(*SSHConnectionImpl); ok {
		return sshConn.WriteFile(path, content, mode)
	}
	return fmt.Errorf("invalid SSH connection type")
}

// ReadFile reads content from a file on the remote host
func (f *FileManagerImpl) ReadFile(conn SSHConnection, path string) (string, error) {
	if sshConn, ok := conn.(*SSHConnectionImpl); ok {
		return sshConn.ReadFile(path)
	}
	return "", fmt.Errorf("invalid SSH connection type")
}

// FileExists checks if a file exists on the remote host
func (f *FileManagerImpl) FileExists(conn SSHConnection, path string) (bool, error) {
	cmd := fmt.Sprintf("test -f %s && echo yes || echo no", shellQuote(path))
	stdout, _, err := conn.RunCommand(cmd)
	if err != nil {
		return false, err
	}
	return stdout == "yes\n", nil
}

// CreateDirectory creates a directory on the remote host
func (f *FileManagerImpl) CreateDirectory(conn SSHConnection, path string, mode int) error {
	cmd := fmt.Sprintf("mkdir -p -- %s && chmod -- %o %s", shellQuote(path), mode, shellQuote(path))
	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to create directory (stderr: %s): %w", stderr, err)
	}
	return nil
}

// RemoveFile removes a file from the remote host
func (f *FileManagerImpl) RemoveFile(conn SSHConnection, path string) error {
	cmd := fmt.Sprintf("rm -f -- %s", shellQuote(path))
	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to remove file (stderr: %s): %w", stderr, err)
	}
	return nil
}

// CopyFile copies a file on the remote host
func (f *FileManagerImpl) CopyFile(conn SSHConnection, src, dst string) error {
	cmd := fmt.Sprintf("cp -f -- %s %s", shellQuote(src), shellQuote(dst))
	_, stderr, err := conn.RunCommand(cmd)
	if err != nil {
		return fmt.Errorf("failed to copy file (stderr: %s): %w", stderr, err)
	}
	return nil
}
