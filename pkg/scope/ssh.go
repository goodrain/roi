package scope

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"golang.org/x/crypto/ssh"
)

// SSHManagerImpl implements SSHManager
type SSHManagerImpl struct {
	connections map[string]SSHConnection
}

// NewSSHManager creates a new SSH manager
func NewSSHManager() SSHManager {
	return &SSHManagerImpl{
		connections: make(map[string]SSHConnection),
	}
}

// Connect creates a new SSH connection to a host
func (m *SSHManagerImpl) Connect(host *v1alpha1.HostConfig) (SSHConnection, error) {
	// Check if connection already exists
	key := host.Name
	if conn, exists := m.connections[key]; exists && conn.IsAlive() {
		return conn, nil
	}

	// Create new connection
	conn, err := newSSHConnection(host)
	if err != nil {
		return nil, fmt.Errorf("failed to create SSH connection to %s: %w", host.Address, err)
	}

	m.connections[key] = conn
	return conn, nil
}

// Close closes all managed connections
func (m *SSHManagerImpl) Close() error {
	var errors []string
	for name, conn := range m.connections {
		if err := conn.Close(); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", name, err))
		}
	}
	if len(errors) > 0 {
		return fmt.Errorf("failed to close connections: %s", strings.Join(errors, "; "))
	}
	return nil
}

// SSHConnectionImpl implements SSHConnection
type SSHConnectionImpl struct {
	host   *v1alpha1.HostConfig
	client *ssh.Client
}

// newSSHConnection creates a new SSH connection or local connection
func newSSHConnection(host *v1alpha1.HostConfig) (*SSHConnectionImpl, error) {
	// Determine which address to use for SSH connection
	// Priority: internalAddress > address
	connectAddr := host.Address
	if host.InternalAddress != "" {
		connectAddr = host.InternalAddress
	}

	// Check if this is a local connection (localhost/127.0.0.1)
	if isLocalhost(connectAddr) {
		// For localhost, create a fake connection that executes commands locally
		return &SSHConnectionImpl{
			host:   host,
			client: nil, // nil client indicates local execution
		}, nil
	}

	// Remote connection requires password
	if host.Password == "" {
		return nil, fmt.Errorf("password is required for SSH authentication")
	}

	// SSH client configuration with password authentication
	config := &ssh.ClientConfig{
		User:            host.User,
		Auth:            []ssh.AuthMethod{ssh.Password(host.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	}

	// Connect
	port := host.Port
	if port == 0 {
		port = 22
	}
	address := fmt.Sprintf("%s:%d", connectAddr, port)

	client, err := ssh.Dial("tcp", address, config)
	if err != nil {
		return nil, fmt.Errorf("failed to dial SSH to %s: %w", connectAddr, err)
	}

	return &SSHConnectionImpl{
		host:   host,
		client: client,
	}, nil
}

// isLocalhost checks if the address is localhost
func isLocalhost(address string) bool {
	// Check common localhost addresses
	if address == "127.0.0.1" || address == "localhost" || address == "::1" {
		return true
	}

	// Check if address matches current system hostname
	currentHostname, err := os.Hostname()
	if err == nil && address == currentHostname {
		return true
	}

	// Check if address is one of the local machine's IP addresses
	if isLocalIP(address) {
		return true
	}

	return false
}

// isLocalIP checks if the given IP address belongs to the local machine
func isLocalIP(address string) bool {
	// Parse the address as IP
	targetIP := net.ParseIP(address)
	if targetIP == nil {
		return false
	}

	// Get all local IP addresses
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}

	// Check if target IP matches any local IP
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok {
			if ipNet.IP.Equal(targetIP) {
				return true
			}
		}
	}

	return false
}

// RunCommand executes a command on the remote host or locally
func (c *SSHConnectionImpl) RunCommand(cmd string) (stdout, stderr string, err error) {
	// Local execution (localhost)
	if c.client == nil {
		return c.runLocalCommand(cmd)
	}

	// Remote execution via SSH
	session, err := c.client.NewSession()
	if err != nil {
		return "", "", fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Capture stdout and stderr
	var stdoutBuf, stderrBuf strings.Builder
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf

	// Run command
	if err := session.Run(cmd); err != nil {
		return stdoutBuf.String(), stderrBuf.String(), err
	}

	return stdoutBuf.String(), stderrBuf.String(), nil
}

// runLocalCommand executes a command locally using os/exec
func (c *SSHConnectionImpl) runLocalCommand(cmd string) (stdout, stderr string, err error) {
	// Use bash to execute the command
	exec := exec.Command("bash", "-c", cmd)

	var stdoutBuf, stderrBuf strings.Builder
	exec.Stdout = &stdoutBuf
	exec.Stderr = &stderrBuf

	err = exec.Run()
	return stdoutBuf.String(), stderrBuf.String(), err
}

// RunCommandStream executes a command and streams output in real-time
func (c *SSHConnectionImpl) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	// Local execution (localhost)
	if c.client == nil {
		return c.runLocalCommandStream(cmd, stdout, stderr)
	}

	// Remote execution via SSH
	session, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Set up streaming output
	session.Stdout = stdout
	session.Stderr = stderr

	// Run command
	return session.Run(cmd)
}

// runLocalCommandStream executes a command locally with streaming output
func (c *SSHConnectionImpl) runLocalCommandStream(cmd string, stdout, stderr io.Writer) error {
	execCmd := exec.Command("bash", "-c", cmd)
	execCmd.Stdout = stdout
	execCmd.Stderr = stderr
	return execCmd.Run()
}

// RunScript executes a script on the remote host
func (c *SSHConnectionImpl) RunScript(script string) (stdout, stderr string, err error) {
	// Upload script to temporary file
	tmpFile := fmt.Sprintf("/tmp/roi-script-%d.sh", time.Now().Unix())
	if err := c.WriteFile(tmpFile, script, 0755); err != nil {
		return "", "", fmt.Errorf("failed to upload script: %w", err)
	}

	// Execute script
	stdout, stderr, err = c.RunCommand(fmt.Sprintf("bash %s", tmpFile))

	// Clean up
	c.RunCommand(fmt.Sprintf("rm -f %s", tmpFile))

	return stdout, stderr, err
}

// Upload uploads a file to the remote host
func (c *SSHConnectionImpl) Upload(localPath, remotePath string) error {
	// Read local file
	data, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("failed to read local file: %w", err)
	}

	// Get file mode
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("failed to stat local file: %w", err)
	}

	// Write to remote
	return c.WriteFile(remotePath, string(data), int(info.Mode()))
}

// Download downloads a file from the remote host
func (c *SSHConnectionImpl) Download(remotePath, localPath string) error {
	// Read remote file
	content, err := c.ReadFile(remotePath)
	if err != nil {
		return fmt.Errorf("failed to read remote file: %w", err)
	}

	// Ensure local directory exists
	dir := filepath.Dir(localPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create local directory: %w", err)
	}

	// Write to local file
	if err := os.WriteFile(localPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("failed to write local file: %w", err)
	}

	return nil
}

// WriteFile writes content to a file on the remote host or locally
func (c *SSHConnectionImpl) WriteFile(path, content string, mode int) error {
	// Local execution
	if c.client == nil {
		// Ensure directory exists
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create directory: %w", err)
		}

		// Write file
		if err := os.WriteFile(path, []byte(content), os.FileMode(mode)); err != nil {
			return fmt.Errorf("failed to write file: %w", err)
		}
		return nil
	}

	// Remote execution via SSH
	session, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Use cat to write file
	cmd := fmt.Sprintf("cat > %s && chmod %o %s", path, mode, path)
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	if err := session.Start(cmd); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	if _, err := io.WriteString(stdin, content); err != nil {
		return fmt.Errorf("failed to write content: %w", err)
	}

	stdin.Close()

	if err := session.Wait(); err != nil {
		return fmt.Errorf("command failed: %w", err)
	}

	return nil
}

// ReadFile reads content from a file on the remote host
func (c *SSHConnectionImpl) ReadFile(path string) (string, error) {
	stdout, stderr, err := c.RunCommand(fmt.Sprintf("cat %s", path))
	if err != nil {
		return "", fmt.Errorf("failed to read file (stderr: %s): %w", stderr, err)
	}
	return stdout, nil
}

// Close closes the connection
func (c *SSHConnectionImpl) Close() error {
	if c.client != nil {
		return c.client.Close()
	}
	// Local connection, nothing to close
	return nil
}

// IsAlive checks if the connection is still alive
func (c *SSHConnectionImpl) IsAlive() bool {
	// Local connection is always alive
	if c.client == nil {
		return true
	}

	// Remote connection, test with echo
	_, _, err := c.RunCommand("echo test")
	return err == nil
}

// IsLocal returns true if this is a local connection (no SSH client)
func (c *SSHConnectionImpl) IsLocal() bool {
	return c.client == nil
}

// GetClient returns the underlying SSH client (nil for local connections)
func (c *SSHConnectionImpl) GetClient() *ssh.Client {
	return c.client
}

