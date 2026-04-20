package mysql

import "testing"

func TestResolveChartPathUsesRepoLocatorInOnlineMode(t *testing.T) {
	originalLocate := locateMySQLChart
	defer func() {
		locateMySQLChart = originalLocate
	}()

	called := false
	locateMySQLChart = func(chartName, chartVersion string) (string, error) {
		called = true
		if chartName != ChartName {
			t.Fatalf("chartName = %q, want %q", chartName, ChartName)
		}
		if chartVersion != DefaultChartVersion {
			t.Fatalf("chartVersion = %q, want %q", chartVersion, DefaultChartVersion)
		}
		return "/tmp/mysql-chart.tgz", nil
	}

	path, err := ResolveChartPath("online")
	if err != nil {
		t.Fatalf("ResolveChartPath() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("ResolveChartPath() did not use repo locator in online mode")
	}
	if path != "/tmp/mysql-chart.tgz" {
		t.Fatalf("ResolveChartPath() = %q, want %q", path, "/tmp/mysql-chart.tgz")
	}
}
