package rainbond

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

func TestChartFileNameNormalizesVersion(t *testing.T) {
	got := chartFileName("v6.7.0-release")
	want := "rainbond-6.7.0.tgz"
	if got != want {
		t.Fatalf("chartFileName() = %s, want %s", got, want)
	}
}

func TestGetChartPathUsesRepoLocatorInOnlineMode(t *testing.T) {
	logger.InitForTest()

	originalLocate := locateRainbondChart
	defer func() {
		locateRainbondChart = originalLocate
	}()

	called := false
	locateRainbondChart = func(chartName, chartVersion string) (string, error) {
		called = true
		if chartName != DefaultChartName {
			t.Fatalf("chartName = %q, want %q", chartName, DefaultChartName)
		}
		if chartVersion != "6.7.0" {
			t.Fatalf("chartVersion = %q, want %q", chartVersion, "6.7.0")
		}
		return "/tmp/rainbond-6.7.0.tgz", nil
	}

	path, err := GetChartPath(&InstallConfig{Version: "v6.7.0-release"}, "online")
	if err != nil {
		t.Fatalf("GetChartPath() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("GetChartPath() did not use repo locator in online mode")
	}
	if path != "/tmp/rainbond-6.7.0.tgz" {
		t.Fatalf("GetChartPath() = %q, want %q", path, "/tmp/rainbond-6.7.0.tgz")
	}
}

func TestGetChartPathUsesExplicitLocalChartWhenProvided(t *testing.T) {
	logger.InitForTest()

	tempDir := t.TempDir()
	chartPath := filepath.Join(tempDir, "custom-rainbond.tgz")
	if err := os.WriteFile(chartPath, []byte("chart"), 0644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}

	path, err := GetChartPath(&InstallConfig{ChartPath: chartPath}, "online")
	if err != nil {
		t.Fatalf("GetChartPath() error = %v, want nil", err)
	}
	if path != chartPath {
		t.Fatalf("GetChartPath() = %q, want %q", path, chartPath)
	}
}

func TestGetChartPathIgnoresDefaultOfflinePathInOnlineMode(t *testing.T) {
	logger.InitForTest()

	originalLocate := locateRainbondChart
	defer func() {
		locateRainbondChart = originalLocate
	}()

	called := false
	locateRainbondChart = func(chartName, chartVersion string) (string, error) {
		called = true
		return "/tmp/rainbond-online.tgz", nil
	}

	path, err := GetChartPath(&InstallConfig{
		Version:   "v6.7.0-release",
		ChartPath: DefaultChartPath,
	}, "online")
	if err != nil {
		t.Fatalf("GetChartPath() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("GetChartPath() did not use repo locator when ChartPath was the default offline path")
	}
	if path != "/tmp/rainbond-online.tgz" {
		t.Fatalf("GetChartPath() = %q, want %q", path, "/tmp/rainbond-online.tgz")
	}
}
