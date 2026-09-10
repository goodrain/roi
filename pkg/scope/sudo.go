package scope

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
)

const sudoAuthTimeout = 30 * time.Second

// shellQuote protects an entire argument, including newlines and substitutions,
// from the login shell. Credentials are never included in shell arguments.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func requireLocalRoot(euid int) error {
	if euid != 0 {
		return fmt.Errorf("local node operations require root: start ROI with sudo (for example, sudo ./roi up -f cluster.yaml); hosts.user/password only authenticate remote SSH connections")
	}
	return nil
}

// sudoExchange removes authentication traffic from stderr. Only the SSH stderr
// copy goroutine writes to it; ready is also observed by the command goroutine.
// Password and ready markers are unique to one SSH exec request.
type sudoExchange struct {
	prompt  string
	marker  string
	pending string
	events  chan bool // false: password requested; true: root command ready
	ready   atomic.Bool
	output  io.Writer
}

func newSudoExchange(output io.Writer) (*sudoExchange, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("create sudo handshake: %w", err)
	}
	id := hex.EncodeToString(nonce)
	return &sudoExchange{
		prompt: "[roi-sudo-password-" + id + "]",
		marker: "[roi-sudo-ready-" + id + "]",
		events: make(chan bool, 3), output: output,
	}, nil
}

func (x *sudoExchange) Write(data []byte) (int, error) {
	if x.ready.Load() {
		return x.output.Write(data)
	}
	x.pending += string(data)
	for {
		promptAt := strings.Index(x.pending, x.prompt)
		readyAt := strings.Index(x.pending, x.marker)
		if readyAt >= 0 && (promptAt < 0 || readyAt < promptAt) {
			rest := x.pending[readyAt+len(x.marker):]
			x.pending = ""
			x.ready.Store(true)
			select {
			case x.events <- true:
			default:
			}
			if _, err := io.WriteString(x.output, rest); err != nil {
				return 0, err
			}
			return len(data), nil
		}
		if promptAt >= 0 {
			x.pending = x.pending[promptAt+len(x.prompt):]
			select {
			case x.events <- false:
			default:
			}
			continue
		}
		// Discard pre-authentication diagnostics (including PAM messages) instead of
		// forwarding possible credential echoes. Keep enough for fragmented markers.
		keep := len(x.prompt) + len(x.marker)
		if len(x.pending) > keep {
			x.pending = x.pending[len(x.pending)-keep:]
		}
		return len(data), nil
	}
}

func (x *sudoExchange) command(cmd string) string {
	// Each session authenticates independently: no timestamp cache or PTY needed.
	// The ready marker is emitted by the root shell, before it consumes any input.
	script := "printf '%s' " + shellQuote(x.marker) + " >&2; exec /bin/bash -c " + shellQuote(cmd)
	return "sudo -k -S -H -p " + shellQuote(x.prompt) + " -u root -- /bin/bash -c " + shellQuote(script)
}

func (c *SSHConnectionImpl) runRemoteCommand(cmd string, input io.Reader, stdout, stderr io.Writer, authTimeout time.Duration) error {
	session, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("failed to create SSH session: %w", err)
	}
	defer session.Close()
	session.Stdout = stdout
	session.Stderr = stderr
	var exchange *sudoExchange
	if c.useSudo {
		if strings.ContainsAny(c.host.Password, "\r\n") {
			return fmt.Errorf("sudo authentication does not support passwords containing line breaks")
		}
		exchange, err = newSudoExchange(stderr)
		if err != nil {
			return err
		}
		session.Stderr = exchange
		cmd = exchange.command(cmd)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to open SSH stdin: %w", err)
	}
	if err := session.Start(cmd); err != nil {
		return fmt.Errorf("failed to start SSH command: %w", err)
	}
	done := make(chan struct{})
	var commandErr error
	go func() { commandErr = session.Wait(); close(done) }()
	// Join the SSH copy goroutines even on authentication failure, before callers
	// read their output buffers or reuse stream writers.
	defer func() { session.Close(); <-done }()
	if exchange != nil {
		timer := time.NewTimer(authTimeout)
		defer timer.Stop()
		sentPassword := false
	authentication:
		for {
			select {
			case ready := <-exchange.events:
				if ready {
					break authentication
				}
				if sentPassword {
					return c.sudoError("password rejected")
				}
				sentPassword = true
				if _, err := io.WriteString(stdin, c.host.Password+"\n"); err != nil {
					return c.sudoError("could not send authentication input")
				}
			case <-done:
				// A fast command may exit before the ready event is selected.
				if exchange.ready.Load() {
					return commandErr
				}
				return c.sudoError("authentication or policy rejected (check the password, sudo installation, root shell permission and non-TTY policy)")
			case <-timer.C:
				return c.sudoError("authentication timed out")
			}
		}
	}
	copied := make(chan error, 1)
	go func() {
		var copyErr error
		if input != nil {
			_, copyErr = io.Copy(stdin, input)
		}
		closeErr := stdin.Close()
		// The peer may close a successful command before receiving our EOF.
		// A write error while sending actual payload bytes still remains an error.
		if copyErr == nil && !errors.Is(closeErr, io.EOF) {
			copyErr = closeErr
		}
		copied <- copyErr
	}()
	<-done
	// Closing the channel unblocks a writer when the remote command exits early.
	session.Close()
	copyErr := <-copied
	if commandErr != nil {
		return commandErr
	}
	if copyErr != nil {
		return fmt.Errorf("failed to send command input: %w", copyErr)
	}
	return nil
}

func (c *SSHConnectionImpl) sudoError(reason string) error {
	return fmt.Errorf("sudo elevation failed for host %s (user %s): %s; ROI uses hosts.password for both SSH and sudo", c.host.Name, c.host.User, reason)
}
