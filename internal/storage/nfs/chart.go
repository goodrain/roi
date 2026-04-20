package nfs

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
)

const (
	// Chart repository URL
	ChartRepoURL = "https://chart.rainbond.com"

	// Default chart version
	DefaultChartVersion = "4.0.18"

	// Chart name
	ChartName = "nfs-subdir-external-provisioner"
)

// ChartDownloader handles NFS provisioner chart download
type ChartDownloader struct {
	repoURL string
	version string
	destDir string
}

var locateNFSChart = func(chartName, chartVersion string) (string, error) {
	settings := cli.New()
	options := action.ChartPathOptions{
		RepoURL: ChartRepoURL,
		Version: chartVersion,
	}
	return options.LocateChart(chartName, settings)
}

// NewChartDownloader creates a new chart downloader
func NewChartDownloader(version, destDir string) *ChartDownloader {
	if version == "" {
		version = DefaultChartVersion
	}
	if destDir == "" {
		destDir = "."
	}
	return &ChartDownloader{
		repoURL: ChartRepoURL,
		version: version,
		destDir: destDir,
	}
}

// Download downloads the NFS provisioner chart
func (d *ChartDownloader) Download() (string, error) {
	// Build chart URL
	// Format: https://chart.rainbond.com/charts/nfs-subdir-external-provisioner-4.0.18.tgz
	chartFileName := fmt.Sprintf("%s-%s.tgz", ChartName, d.version)
	chartURL := fmt.Sprintf("%s/charts/%s", d.repoURL, chartFileName)

	// Destination file path
	destPath := filepath.Join(d.destDir, chartFileName)

	// Check if file already exists
	if _, err := os.Stat(destPath); err == nil {
		logger.Log.Infof("Chart file already exists: %s", destPath)
		return destPath, nil
	}

	logger.Log.Infof("Downloading NFS provisioner chart from %s...", chartURL)

	// Create temporary file
	tmpPath := destPath + ".tmp"

	// Download file
	if err := d.downloadFile(chartURL, tmpPath); err != nil {
		// Cleanup temporary file
		os.Remove(tmpPath)
		return "", fmt.Errorf("failed to download chart: %w", err)
	}

	// Rename to final file
	if err := os.Rename(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("failed to rename chart file: %w", err)
	}

	logger.Log.Infof("✓ Chart downloaded successfully: %s", destPath)
	return destPath, nil
}

// downloadFile downloads a file and shows progress
func (d *ChartDownloader) downloadFile(url, destPath string) error {
	// Create HTTP request
	client := &http.Client{
		Timeout: 30 * time.Minute,
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	// Execute request
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download: %w", err)
	}
	defer resp.Body.Close()

	// Check response status
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status: %d %s", resp.StatusCode, resp.Status)
	}

	// Create destination file
	out, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer out.Close()

	// Get file size
	totalSize := resp.ContentLength

	// Download and show progress
	downloaded := int64(0)
	buffer := make([]byte, 32*1024) // 32KB buffer
	lastPrint := time.Now()

	for {
		n, err := resp.Body.Read(buffer)
		if n > 0 {
			_, writeErr := out.Write(buffer[:n])
			if writeErr != nil {
				return fmt.Errorf("failed to write file: %w", writeErr)
			}

			downloaded += int64(n)

			// Update progress every 500ms
			now := time.Now()
			if now.Sub(lastPrint) > 500*time.Millisecond {
				if totalSize > 0 {
					percentage := float64(downloaded) / float64(totalSize) * 100
					logger.Log.Progress("  Downloading: %.1f%% (%.1f MB / %.1f MB)",
						percentage,
						float64(downloaded)/1024/1024,
						float64(totalSize)/1024/1024)
				} else {
					logger.Log.Progress("  Downloading: %.1f MB",
						float64(downloaded)/1024/1024)
				}
				lastPrint = now
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("failed to read response: %w", err)
		}
	}

	logger.Log.ProgressDone()
	return nil
}

// GetChartPath gets or downloads the chart file path
func GetChartPath(version, packageMode string) (string, error) {
	chartVersion := DefaultChartVersion
	if version != "" {
		chartVersion = version
	}
	chartFileName := fmt.Sprintf("%s-%s.tgz", ChartName, chartVersion)

	// 优先级1: 检查 offline-packages 目录
	offlinePath := filepath.Join("./offline-packages", chartFileName)
	if _, err := os.Stat(offlinePath); err == nil {
		logger.Log.Infof("Using offline package: %s", offlinePath)
		return offlinePath, nil
	}

	// 优先级2: 检查当前目录
	if _, err := os.Stat(chartFileName); err == nil {
		logger.Log.Infof("Using local chart: %s", chartFileName)
		return chartFileName, nil
	}

	if strings.EqualFold(strings.TrimSpace(packageMode), "online") {
		locatedPath, err := locateNFSChart(ChartName, chartVersion)
		if err != nil {
			return "", fmt.Errorf("failed to locate nfs chart from repo: %w", err)
		}
		logger.Log.Infof("Resolved NFS provisioner chart from Helm repo cache: %s", locatedPath)
		return locatedPath, nil
	}

	return "", fmt.Errorf("chart file not found locally: %s", chartFileName)
}
