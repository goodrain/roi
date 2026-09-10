package scope

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"golang.org/x/crypto/ssh"
)

// SSHManagerImpl implements SSHManager
type SSHManagerImpl struct {
	mu          sync.Mutex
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if host == nil {
		return nil, fmt.Errorf("host configuration is required")
	}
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
	m.mu.Lock()
	defer m.mu.Unlock()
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
	host    *v1alpha1.HostConfig
	client  *ssh.Client
	useSudo bool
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
		if err := requireLocalRoot(os.Geteuid()); err != nil {
			return nil, err
		}
		// For localhost, create a fake connection that executes commands locally
		return &SSHConnectionImpl{
			host:   host,
			client: nil, // nil client indicates local execution
		}, nil
	}

	return newRemoteSSHConnection(host, connectAddr)
}

func newRemoteSSHConnection(host *v1alpha1.HostConfig, connectAddr string) (*SSHConnectionImpl, error) {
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
	address := net.JoinHostPort(connectAddr, strconv.Itoa(port))

	client, err := ssh.Dial("tcp", address, config)
	if err != nil {
		return nil, fmt.Errorf("failed to dial SSH to %s: %w", connectAddr, err)
	}

	conn := &SSHConnectionImpl{host: host, client: client}
	// Bound permission checks before exposing this connection to installers.
	timer := time.AfterFunc(sudoAuthTimeout, func() { client.Close() })
	defer timer.Stop()
	stdout, _, err := conn.RunCommand("id -u")
	uid, parseErr := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil || parseErr != nil || uid < 0 {
		client.Close()
		return nil, fmt.Errorf("failed to determine remote execution UID")
	}
	conn.useSudo = uid != 0
	if conn.useSudo {
		stdout, _, err = conn.RunCommand("id -u")
		if err != nil || strings.TrimSpace(stdout) != "0" {
			client.Close()
			if err != nil {
				return nil, err
			}
			return nil, conn.sudoError("effective UID is not root")
		}
	}
	return conn, nil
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

// RunCommand executes a command with node administration privileges.
func (c *SSHConnectionImpl) RunCommand(cmd string) (stdout, stderr string, err error) {
	var out, errors strings.Builder
	err = c.RunCommandWithInput(cmd, nil, &out, &errors)
	return out.String(), errors.String(), err
}

// RunCommandStream preserves stdout/stderr while applying the same privilege
// policy as buffered commands and file transfers.
func (c *SSHConnectionImpl) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	return c.RunCommandWithInput(cmd, nil, stdout, stderr)
}

// RunCommandWithInput streams input only after sudo has authenticated. Keeping
// authentication separate prevents a password from becoming uploaded file data.
func (c *SSHConnectionImpl) RunCommandWithInput(cmd string, input io.Reader, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if c.client != nil {
		return c.runRemoteCommand(cmd, input, stdout, stderr, sudoAuthTimeout)
	}
	command := exec.Command("bash", "-c", cmd)
	command.Stdin, command.Stdout, command.Stderr = input, stdout, stderr
	return command.Run()
}

// RunScript stages stdin in a private, unique file so child processes cannot
// consume the remaining script source. The root shell removes it on exit.
func (c *SSHConnectionImpl) RunScript(script string) (stdout, stderr string, err error) {
	var out, errors strings.Builder
	cmd := "tmp=$(mktemp /tmp/roi-script.XXXXXX) || exit 1\n" +
		"trap 'rm -f -- \"$tmp\"' EXIT\n" +
		"cat > \"$tmp\" && /bin/bash \"$tmp\" < /dev/null"
	err = c.RunCommandWithInput(cmd, strings.NewReader(script), &out, &errors)
	return out.String(), errors.String(), err
}

// Upload uploads a file to the remote host
func (c *SSHConnectionImpl) Upload(localPath, remotePath string) error {
	file, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("failed to open local file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("failed to stat local file: %w", err)
	}
	return c.writeFile(remotePath, file, int(info.Mode().Perm()), info.Size())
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
	return c.writeFile(path, strings.NewReader(content), mode, int64(len(content)))
}

func (c *SSHConnectionImpl) writeFile(path string, content io.Reader, mode int, size int64) error {
	// A private sibling temporary file prevents exposing partial data or following
	// an existing destination symlink. The rename preserves the requested mode.
	cmd := "mkdir -p -- " + shellQuote(filepath.Dir(path)) +
		" && tmp=$(mktemp " + shellQuote(filepath.Join(filepath.Dir(path), ".roi-upload.XXXXXX")) + ") || exit 1\n" +
		"trap 'rm -f -- \"$tmp\"' EXIT\n" +
		fmt.Sprintf("cat > \"$tmp\" && [ \"$(wc -c < \"$tmp\")\" -eq %d ] && chmod %o \"$tmp\" && mv -f -- \"$tmp\" %s", size, mode&0777, shellQuote(path))
	var stderr strings.Builder
	if err := c.RunCommandWithInput(cmd, content, io.Discard, &stderr); err != nil {
		return fmt.Errorf("failed to write file (stderr: %s): %w", stderr.String(), err)
	}
	return nil
}

// ReadFile reads content from a file on the remote host
func (c *SSHConnectionImpl) ReadFile(path string) (string, error) {
	stdout, stderr, err := c.RunCommand("cat -- " + shellQuote(path))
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
