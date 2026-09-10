package scope

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"golang.org/x/crypto/ssh"
)

// This SSH server runs real shells with a test-only sudo executable. No system
// sudo configuration, users, or privileges are changed by these tests.
func testSSHHost(t *testing.T, mode, uid string) *v1alpha1.HostConfig {
	t.Helper()
	dir := t.TempDir()
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	password := hex.EncodeToString(secret) + " '$`\\"
	sudoScript := `#!/bin/bash
while [ "$#" -gt 0 ]; do
 case "$1" in
 -p) prompt=$2; shift 2;;
 -u) shift 2;;
 --) shift; break;;
 *) shift;;
 esac
done
case "$ROI_TEST_MODE" in
 stall) IFS= read -r ignored; exit 1;;
 denied) echo 'user is not allowed to execute sudo' >&2; exit 1;;
 missing) echo 'sudo: command not found' >&2; exit 127;;
 tty) echo 'sudo: a terminal is required' >&2; exit 1;;
 password|wrong)
   printf '%s' "$prompt" >&2
   IFS= read -r supplied || exit 1
   if [ "$ROI_TEST_MODE" = wrong ] || [ "$supplied" != "$ROI_TEST_AUTH" ]; then
     printf '%s' "$prompt" >&2
     exit 1
   fi;;
 nopass) ;;
esac
export ROI_TEST_UID=0
exec "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudoScript), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "id"), []byte("#!/bin/bash\nprintf '%s\\n' \"$ROI_TEST_UID\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, supplied []byte) (*ssh.Permissions, error) {
		if string(supplied) != password {
			return nil, fmt.Errorf("SSH authentication rejected")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	var mu sync.Mutex
	var connections []net.Conn
	acceptDone := make(chan struct{})
	workers.Add(1)
	go func() {
		defer close(acceptDone)
		defer workers.Done()
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, raw)
			mu.Unlock()
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer raw.Close()
				server, channels, requests, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						incoming.Reject(ssh.UnknownChannelType, "sessions only")
						continue
					}
					channel, requests, err := incoming.Accept()
					if err != nil {
						return
					}
					workers.Add(1)
					go func() {
						defer workers.Done()
						defer channel.Close()
						for request := range requests {
							if request.Type != "exec" {
								request.Reply(false, nil)
								continue
							}
							var payload struct{ Command string }
							if ssh.Unmarshal(request.Payload, &payload) != nil {
								request.Reply(false, nil)
								return
							}
							// The password must never appear in the SSH exec request.
							if strings.Contains(payload.Command, password) {
								t.Error("credential leaked into SSH command")
								request.Reply(false, nil)
								return
							}
							request.Reply(true, nil)
							if mode == "early-exit" && payload.Command == "true" {
								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
								return
							}
							command := exec.Command("bash", "-c", payload.Command)
							command.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "ROI_TEST_MODE="+mode, "ROI_TEST_AUTH="+password, "ROI_TEST_UID="+uid)
							input, err := command.StdinPipe()
							if err != nil {
								return
							}
							command.Stdout = channel
							command.Stderr = channel.Stderr()
							if err := command.Start(); err != nil {
								return
							}
							go func() { io.Copy(input, channel); input.Close() }()
							code := uint32(0)
							if err := command.Wait(); err != nil {
								code = 1
								if exit, ok := err.(*exec.ExitError); ok {
									code = uint32(exit.ExitCode())
								}
							}
							channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
							return
						}
					}()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-acceptDone
		mu.Lock()
		for _, conn := range connections {
			conn.Close()
		}
		mu.Unlock()
		workers.Wait()
	})
	address := listener.Addr().(*net.TCPAddr)
	return &v1alpha1.HostConfig{Name: "test-node", Address: "127.0.0.1", Port: address.Port, User: "operator", Password: password}
}

func connectTestHost(t *testing.T, host *v1alpha1.HostConfig) *SSHConnectionImpl {
	t.Helper()
	conn, err := newRemoteSSHConnection(host, host.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestSSHRootAndSudoCommandExecution(t *testing.T) {
	for _, tc := range []struct{ name, mode, uid string }{
		{"root-without-sudo", "missing", "0"}, {"password-sudo", "password", "1000"}, {"nopass-sudo", "nopass", "1000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := testSSHHost(t, tc.mode, tc.uid)
			conn := connectTestHost(t, host)
			out, stderr, err := conn.RunCommand("VALUE='a $b `literal`'; printf '%s' \"$VALUE\" | cat; printf 'business error' >&2; exit 7")
			if out != "a $b `literal`" || stderr != "business error" {
				t.Fatalf("command streams were altered: %q / %q", out, stderr)
			}
			exit, ok := err.(*ssh.ExitError)
			if !ok || exit.ExitStatus() != 7 {
				t.Fatalf("exit status not preserved: %v", err)
			}
			out, _, err = conn.RunCommand("id -u")
			if err != nil || out != "0\n" {
				t.Fatalf("effective UID is not root: %q, %v", out, err)
			}
		})
	}
}

func TestSSHSudoRejectsAuthenticationBeforeOperations(t *testing.T) {
	for _, mode := range []string{"wrong", "denied", "tty", "missing"} {
		t.Run(mode, func(t *testing.T) {
			host := testSSHHost(t, mode, "1000")
			start := time.Now()
			conn, err := newRemoteSSHConnection(host, host.Address)
			if conn != nil {
				conn.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "sudo") {
				t.Fatalf("expected sudo permission error, got %v", err)
			}
			if strings.Contains(err.Error(), host.Password) {
				t.Fatal("credential leaked in error")
			}
			if time.Since(start) > 5*time.Second {
				t.Fatal("authentication failure waited for interactive input")
			}
		})
	}
}

func TestSSHSudoBinaryInputAndFiles(t *testing.T) {
	for _, mode := range []string{"password", "nopass"} {
		t.Run(mode, func(t *testing.T) {
			conn := connectTestHost(t, testSSHHost(t, mode, "1000"))
			data := bytes.Repeat([]byte{0, 1, 10, 13, 39, 36, 255}, 100000)
			var out, stderr bytes.Buffer
			if err := conn.RunCommandWithInput("cat", bytes.NewReader(data), &out, &stderr); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), data) || stderr.Len() != 0 {
				t.Fatal("authentication corrupted binary stdin or stderr")
			}
			path := filepath.Join(t.TempDir(), "nested", "file ' $HOME `literal`")
			if err := conn.WriteFile(path, string(data), 0600); err != nil {
				t.Fatal(err)
			}
			actual, err := conn.ReadFile(path)
			if err != nil || !bytes.Equal([]byte(actual), data) {
				t.Fatal("file contents changed", err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("file permissions incorrect", err)
			}
			local := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(local, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := conn.Upload(local, path); err != nil {
				t.Fatal(err)
			}
			downloaded := filepath.Join(t.TempDir(), "download")
			if err := conn.Download(path, downloaded); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(downloaded)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("upload/download changed bytes", err)
			}
			if err := conn.WriteFile(path, "short", 0640); err != nil {
				t.Fatal(err)
			}
			info, err = os.Stat(path)
			if err != nil || info.Mode().Perm() != 0640 {
				t.Fatal("replacement mode incorrect", err)
			}
		})
	}
}

func TestSSHSudoConcurrentStreamsAndScripts(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "password", "1000"))
	var group sync.WaitGroup
	for i := 0; i < 6; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			out, stderr, err := conn.RunScript("cat <<'DATA'\n'quoted' $literal\nDATA\n")
			if err != nil || out != "'quoted' $literal\n" || stderr != "" {
				t.Errorf("script failed: %v", err)
			}
			var streamed bytes.Buffer
			if err := conn.RunCommandStream("printf streamed", &streamed, io.Discard); err != nil || streamed.String() != "streamed" {
				t.Errorf("stream failed: %v", err)
			}
		}()
	}
	group.Wait()
}

func TestLocalRootRequirement(t *testing.T) {
	if err := requireLocalRoot(0); err != nil {
		t.Fatal(err)
	}
	if err := requireLocalRoot(1000); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("missing local sudo guidance: %v", err)
	}
}

func TestFileManagerQuotedPaths(t *testing.T) {
	conn := &SSHConnectionImpl{}
	manager := NewFileManager()
	directory := filepath.Join(t.TempDir(), "a 'quoted' $literal")
	if err := manager.CreateDirectory(conn, directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "source")
	if err := manager.WriteFile(conn, path, "data", 0600); err != nil {
		t.Fatal(err)
	}
	if exists, err := manager.FileExists(conn, path); err != nil || !exists {
		t.Fatalf("missing file: %v", err)
	}
	copyPath := filepath.Join(directory, "copy")
	if err := manager.CopyFile(conn, path, copyPath); err != nil {
		t.Fatal(err)
	}
	if data, err := manager.ReadFile(conn, copyPath); err != nil || data != "data" {
		t.Fatalf("incorrect copy: %v", err)
	}
	if err := manager.RemoveFile(conn, copyPath); err != nil {
		t.Fatal(err)
	}
	if exists, err := manager.FileExists(conn, copyPath); err != nil || exists {
		t.Fatalf("file was not removed: %v", err)
	}
}

func TestRunScriptDoesNotLetChildrenConsumeScriptSource(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "password", "1000"))
	out, _, err := conn.RunScript("read ignored || true\nprintf 'still executed'\n")
	if err != nil || out != "still executed" {
		t.Fatalf("child consumed script source: %q, %v", out, err)
	}
}

func TestSudoExchangeHandlesFragmentedMarkers(t *testing.T) {
	var output bytes.Buffer
	exchange, err := newSudoExchange(&output)
	if err != nil {
		t.Fatal(err)
	}
	traffic := strings.Repeat("authentication notice\n", 100) + exchange.prompt + exchange.marker + "business stderr"
	for _, value := range []byte(traffic) {
		if _, err := exchange.Write([]byte{value}); err != nil {
			t.Fatal(err)
		}
	}
	if !exchange.ready.Load() || output.String() != "business stderr" {
		t.Fatal("fragmented authentication corrupted stderr")
	}
	if event := <-exchange.events; event {
		t.Fatal("ready arrived before password prompt")
	}
	if event := <-exchange.events; !event {
		t.Fatal("ready not delivered")
	}
}

func TestSudoReauthenticatesEachCommand(t *testing.T) {
	host := testSSHHost(t, "password", "1000")
	conn := connectTestHost(t, host)
	// Change only the client's in-memory credential after the successful probe.
	// The test server still requires the original value.
	host.Password = host.Password + "changed"
	data := bytes.NewReader([]byte("must not be sent"))
	var stdout, stderr bytes.Buffer
	err := conn.RunCommandWithInput("cat", data, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatal("command bypassed authentication")
	}
	if data.Len() != len("must not be sent") || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatal("business input/output exposed during failed authentication")
	}
}

type failingInput struct{}

func (failingInput) Read([]byte) (int, error) { return 0, fmt.Errorf("source interrupted") }

func TestSSHUploadReportsInterruptedInput(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "password", "1000"))
	err := conn.RunCommandWithInput("cat >/dev/null", failingInput{}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "source interrupted") {
		t.Fatalf("input failure lost: %v", err)
	}
}

func TestSSHWriteDoesNotFollowDestinationSymlink(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "password", "1000"))
	directory := t.TempDir()
	original, target := filepath.Join(directory, "original"), filepath.Join(directory, "target")
	if err := os.WriteFile(original, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, target); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteFile(target, "replacement", 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil || string(data) != "unchanged" {
		t.Fatal("followed destination symlink")
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("did not replace destination")
	}
	entries, err := filepath.Glob(filepath.Join(directory, ".roi-upload.*"))
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary files left behind")
	}
}

func TestSSHTruncatedWritePreservesDestination(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "password", "1000"))
	directory := t.TempDir()
	path := filepath.Join(directory, "destination")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	err := conn.writeFile(path, strings.NewReader("short"), 0600, 100)
	if err == nil {
		t.Fatal("truncated upload succeeded")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original" {
		t.Fatal("truncated upload replaced destination")
	}
	entries, err := filepath.Glob(filepath.Join(directory, ".roi-upload.*"))
	if err != nil || len(entries) != 0 {
		t.Fatal("failed upload left temporary files")
	}
}

func TestSSHSudoAuthenticationTimeout(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "stall", "0"))
	conn.useSudo = true
	start := time.Now()
	err := conn.runRemoteCommand("cat", nil, io.Discard, io.Discard, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("unexpected timeout result: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("timeout did not terminate session")
	}
}

func TestSSHFastCommandDoesNotFailOnStdinEOF(t *testing.T) {
	conn := connectTestHost(t, testSSHHost(t, "early-exit", "0"))
	for i := 0; i < 100; i++ {
		if _, _, err := conn.RunCommand("true"); err != nil {
			t.Fatalf("successful command reported failure: %v", err)
		}
	}
}
