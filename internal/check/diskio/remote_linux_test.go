//go:build linux

package diskio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests run real embedded fio against disposable directories only.
type localConnection struct {
	staging       string
	corruptUpload bool
}

func (*localConnection) RunCommand(command string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}
func (*localConnection) RunCommandStream(string, io.Writer, io.Writer) error {
	return errors.New("unexpected stream")
}
func (*localConnection) RunScript(string) (string, string, error) {
	return "", "", errors.New("unexpected script")
}
func (c *localConnection) Upload(local, remote string) error {
	c.staging = filepath.Dir(remote)
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	if c.corruptUpload {
		data = []byte("corrupt upload")
	}
	return os.WriteFile(remote, data, 0700)
}
func (*localConnection) Download(string, string) error { return errors.New("unexpected download") }
func (*localConnection) Close() error                  { return nil }
func (*localConnection) IsAlive() bool                 { return true }

func TestLinuxRealFioUsesTargetFilesystemAndPreservesExistingFiles(t *testing.T) {
	root := t.TempDir()
	// Exercise spaces, quotes and shell substitutions in a real path.
	base := filepath.Join(root, "data ' $(touch INJECTED)")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(base, "existing-data")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "data-link")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	conn := &localConnection{}
	result, err := Check(conn, filepath.Join(link, "not-created", "member", "wal"))
	if err != nil {
		t.Fatal(err)
	}
	if result.TestDirectory != base || result.Samples < minimumSamples || result.P99Millis <= 0 {
		t.Fatalf("result=%+v", result)
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing data changed: %q, %v", data, err)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 1 {
		t.Fatalf("probe files remain: %v, %v", entries, err)
	}
	if _, err := os.Stat(conn.staging); !os.IsNotExist(err) {
		t.Fatalf("fio staging remains: %v", err)
	}
	if _, err := os.Stat("INJECTED"); !os.IsNotExist(err) {
		t.Fatal("shell substitution was executed")
	}
}

func TestLinuxCorruptUploadBlocksAndCleansStaging(t *testing.T) {
	conn := &localConnection{corruptUpload: true}
	result, err := Check(conn, t.TempDir())
	if err == nil || result.Pass || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := os.Stat(conn.staging); !os.IsNotExist(err) {
		t.Fatalf("staging remains: %v", err)
	}
}

func TestLinuxProbeTimeoutRemovesItsData(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "slow-fio")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nsleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err := (&localConnection{}).RunCommand(boundedScript(measureScript(root, binary, 1), 11))
	if err == nil {
		t.Fatal("hung fio was accepted")
	}
	if time.Since(start) > 12*time.Second {
		t.Fatal("fio timeout did not bound the probe")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("timed-out probe left files: %v, %v", entries, err)
	}
}

func TestLinuxRegularFileIsNeverOverwritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "existing")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Check(&localConnection{}, file)
	if err == nil {
		t.Fatal("regular file accepted as test directory")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "keep" {
		t.Fatalf("file changed: %q %v", data, err)
	}
}
