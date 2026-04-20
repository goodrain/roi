package mysql

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
)

const ChartRepoURL = "https://chart.rainbond.com"

var locateMySQLChart = func(chartName, chartVersion string) (string, error) {
	settings := cli.New()
	options := action.ChartPathOptions{
		RepoURL: ChartRepoURL,
		Version: chartVersion,
	}
	return options.LocateChart(chartName, settings)
}

func ResolveChartPath(packageMode string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(packageMode), "online") {
		return locateMySQLChart(ChartName, DefaultChartVersion)
	}

	chartPath := filepath.Join("offline-packages", fmt.Sprintf("%s-%s.tgz", ChartName, DefaultChartVersion))
	if _, err := os.Stat(chartPath); err != nil {
		return "", fmt.Errorf("mysql chart file not found at %s: %w", chartPath, err)
	}

	return chartPath, nil
}
