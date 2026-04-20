package nfs

import (
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
)

func TestGetChartPathUsesRepoLocatorInOnlineMode(t *testing.T) {
	logger.InitForTest()

	originalLocate := locateNFSChart
	defer func() {
		locateNFSChart = originalLocate
	}()

	called := false
	locateNFSChart = func(chartName, chartVersion string) (string, error) {
		called = true
		if chartName != ChartName {
			t.Fatalf("chartName = %q, want %q", chartName, ChartName)
		}
		if chartVersion != DefaultChartVersion {
			t.Fatalf("chartVersion = %q, want %q", chartVersion, DefaultChartVersion)
		}
		return "/tmp/nfs-chart.tgz", nil
	}

	path, err := GetChartPath("", "online")
	if err != nil {
		t.Fatalf("GetChartPath() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("GetChartPath() did not use repo locator in online mode")
	}
	if path != "/tmp/nfs-chart.tgz" {
		t.Fatalf("GetChartPath() = %q, want %q", path, "/tmp/nfs-chart.tgz")
	}
}
