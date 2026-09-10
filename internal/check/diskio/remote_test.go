package diskio

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	fiobinary "github.com/rainbond/rainbond-offline-installer/fio-linux-static"
)

type fakeConnection struct {
	arch                   string
	outputs                []string
	commands               []string
	uploaded               []byte
	localPath              string
	fail                   string
	measureCalls, cleanups int
}

func (c *fakeConnection) RunCommand(cmd string) (string, string, error) {
	c.commands = append(c.commands, cmd)
	stage := ""
	switch {
	case strings.Contains(cmd, "uname -m"):
		stage = "arch"
	case strings.Contains(cmd, "# roi-diskio:prepare"):
		stage = "prepare"
	case strings.Contains(cmd, "# roi-diskio:measure"):
		stage = "measure"
	case strings.Contains(cmd, "sha256sum -c"):
		stage = "checksum"
	case strings.HasPrefix(cmd, "timeout") && strings.Contains(cmd, "rm -rf"):
		stage = "cleanup"
		c.cleanups++
	default:
		return "", "", errors.New("unexpected command")
	}
	if stage == c.fail {
		return "", "test failure", errors.New(stage + " failed")
	}
	switch stage {
	case "arch":
		return c.arch, "", nil
	case "prepare":
		return "/data\n/var/tmp/roi-fio.ABC123xy\n", "", nil
	case "measure":
		index := c.measureCalls
		c.measureCalls++
		if index >= len(c.outputs) {
			return "", "", errors.New("unexpected extra measure")
		}
		return c.outputs[index], "", nil
	}
	return "", "", nil
}
func (c *fakeConnection) RunCommandStream(string, io.Writer, io.Writer) error {
	return errors.New("unexpected streaming")
}
func (c *fakeConnection) RunScript(string) (string, string, error) {
	return "", "", errors.New("unexpected unbounded script")
}
func (c *fakeConnection) Upload(localPath, remotePath string) error {
	c.localPath = localPath
	if remotePath != "/var/tmp/roi-fio.ABC123xy/fio" {
		return errors.New("invalid upload path")
	}
	if c.fail == "upload" {
		return errors.New("upload failed")
	}
	var err error
	c.uploaded, err = os.ReadFile(localPath)
	return err
}
func (*fakeConnection) Download(string, string) error { return errors.New("unexpected download") }
func (*fakeConnection) Close() error                  { return nil }
func (*fakeConnection) IsAlive() bool                 { return true }

func TestCheckUsesRemoteArchitectureAndCleansPrivateFiles(t *testing.T) {
	for _, tc := range []struct{ uname, arch string }{{"x86_64\n", "amd64"}, {"aarch64\n", "arm64"}} {
		t.Run(tc.arch, func(t *testing.T) {
			conn := &fakeConnection{arch: tc.uname, outputs: []string{fioJSON(2, 1000, 5001)}}
			result, err := Check(conn, EtcdWALPath)
			if err != nil {
				t.Fatal(err)
			}
			want, _, _ := fiobinary.Binary(tc.arch)
			if !bytes.Equal(conn.uploaded, want) {
				t.Fatal("wrong target binary uploaded")
			}
			if !result.Pass || result.TestDirectory != "/data" || result.Path != EtcdWALPath || conn.cleanups != 1 {
				t.Fatalf("result=%+v, cleanups=%d", result, conn.cleanups)
			}
			if _, err := os.Stat(conn.localPath); !os.IsNotExist(err) {
				t.Fatalf("local temporary binary remains: %v", err)
			}
			measure := strings.Join(conn.commands, "\n")
			for _, want := range []string{"mktemp -d", ".roi-diskio.", "--fdatasync=1", "--runtime=5", "--kill-after=2s", "trap", "sha256sum -c"} {
				if !strings.Contains(measure, want) {
					t.Errorf("missing %q", want)
				}
			}
		})
	}
}

func TestCheckBlocksErrorsAndAlwaysCleansStaging(t *testing.T) {
	for _, stage := range []string{"upload", "checksum", "measure", "cleanup", "invalid-json", "short-run"} {
		t.Run(stage, func(t *testing.T) {
			conn := &fakeConnection{arch: "x86_64", fail: stage, outputs: []string{fioJSON(2, 1000, 5001)}}
			if stage == "invalid-json" {
				conn.outputs = []string{`{}`}
			}
			if stage == "short-run" {
				conn.outputs = []string{fioJSON(2, 1000, 10)}
			}
			result, err := Check(conn, EtcdWALPath)
			if err == nil || result.Pass {
				t.Fatalf("result=%+v, err=%v", result, err)
			}
			if conn.cleanups != 1 {
				t.Fatalf("cleanup calls=%d", conn.cleanups)
			}
			if conn.localPath != "" {
				if _, err := os.Stat(conn.localPath); !os.IsNotExist(err) {
					t.Fatalf("local file remains: %v", err)
				}
			}
		})
	}
}

func TestCheckRetestsWithoutReuploading(t *testing.T) {
	conn := &fakeConnection{arch: "aarch64", outputs: []string{fioJSON(19, 1000, 5001), fioJSON(51, 3000, 15001)}}
	result, err := Check(conn, EtcdWALPath)
	if err != nil || result.Pass || !result.Retested || conn.measureCalls != 2 {
		t.Fatalf("result=%+v, err=%v", result, err)
	}
	if !strings.Contains(strings.Join(conn.commands, "\n"), "--runtime=15") {
		t.Fatal("missing 15-second retest")
	}
}

func TestCheckRejectsUnsafePathsBeforeRemoteWrites(t *testing.T) {
	for _, path := range []string{"", "relative/path", "/dev/sda", "/tmp/a\nb"} {
		conn := &fakeConnection{arch: "x86_64"}
		if _, err := Check(conn, path); err == nil {
			t.Fatalf("accepted path %q", path)
		}
		if len(conn.commands) != 0 {
			t.Fatalf("path %q caused remote commands", path)
		}
	}
}
