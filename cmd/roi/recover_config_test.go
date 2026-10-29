package roi

import (
	"context"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"os"
	"path/filepath"
	"strings"
	"testing"

	configrecover "github.com/rainbond/rainbond-offline-installer/pkg/config/recover"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestNewRootCommandRegistersRecoverConfigCommand(t *testing.T) {
	rootCmd := NewRootCommand()

	if got := findSubcommand(rootCmd, "recover-config"); got == nil {
		t.Fatal("recover-config command not registered")
	}
}

func TestRunRecoverConfigRefusesToOverwriteExistingOutput(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := os.WriteFile(outputPath, []byte("existing\n"), 0644); err != nil {
		t.Fatalf("write existing output: %v", err)
	}

	called := false
	reset := stubRecoverConfigBuild(t, func(context.Context, string, string) (*configrecover.Result, error) {
		called = true
		return nil, nil
	})
	defer reset()

	err := runRecoverConfig(recoverConfigOptions{
		KubeconfigPath: "/tmp/rke2.yaml",
		OutputPath:     outputPath,
		SSHUser:        "root",
		Overwrite:      false,
	})
	if err == nil {
		t.Fatal("runRecoverConfig() error = nil, want existing file error")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("runRecoverConfig() error = %v, want already exists", err)
	}
	if called {
		t.Fatal("recover build should not be called when output exists without overwrite")
	}
}

func TestRunRecoverConfigWritesYAMLWhenOverwriteAllowed(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "cluster.yaml")
	cluster := v1alpha1.GenerateSingleNodeConfig("10.0.0.10", "root", "ignored")
	cluster.Rainbond.Version = version.RainbondVersion

	reset := stubRecoverConfigBuild(t, func(_ context.Context, kubeconfigPath, sshUser string) (*configrecover.Result, error) {
		if kubeconfigPath != "/tmp/rke2.yaml" {
			t.Fatalf("kubeconfigPath = %q, want /tmp/rke2.yaml", kubeconfigPath)
		}
		if sshUser != "rainbond" {
			t.Fatalf("sshUser = %q, want rainbond", sshUser)
		}
		return &configrecover.Result{
			Cluster:  cluster,
			Warnings: []string{"review generated passwords"},
		}, nil
	})
	defer reset()

	if err := runRecoverConfig(recoverConfigOptions{
		KubeconfigPath: "/tmp/rke2.yaml",
		OutputPath:     outputPath,
		SSHUser:        "rainbond",
		Overwrite:      true,
	}); err != nil {
		t.Fatalf("runRecoverConfig() error = %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !strings.Contains(string(data), "rainbond:") {
		t.Fatalf("output YAML missing rainbond section:\n%s", data)
	}
	if !strings.Contains(string(data), version.RainbondVersion) {
		t.Fatalf("output YAML missing recovered Rainbond version:\n%s", data)
	}
}

func stubRecoverConfigBuild(t *testing.T, fn func(context.Context, string, string) (*configrecover.Result, error)) func() {
	t.Helper()
	original := recoverConfigBuild
	recoverConfigBuild = fn
	return func() {
		recoverConfigBuild = original
	}
}
