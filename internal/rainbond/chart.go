package rainbond

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
)

const (
	// Chart 仓库地址
	ChartRepoURL = "https://chart.rainbond.com"

	// 默认 Chart 版本
	DefaultChartVersion = "1.0.0"
)

var locateRainbondChart = func(chartName, chartVersion string) (string, error) {
	settings := cli.New()
	options := action.ChartPathOptions{
		RepoURL: ChartRepoURL,
		Version: chartVersion,
	}
	return options.LocateChart(chartName, settings)
}

// ChartDownloader Chart下载器
type ChartDownloader struct {
	repoURL string
	version string
	destDir string
}

// NewChartDownloader 创建Chart下载器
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

// Download 下载Rainbond Chart
func (d *ChartDownloader) Download() (string, error) {
	// 构建Chart URL
	// 格式: https://chart.rainbond.com/charts/rainbond-{version}.tgz
	chartFileName := chartFileName(d.version)
	chartURL := fmt.Sprintf("%s/charts/%s", d.repoURL, chartFileName)

	// 目标文件路径
	destPath := filepath.Join(d.destDir, chartFileName)

	// 检查文件是否已存在
	if _, err := os.Stat(destPath); err == nil {
		logger.Log.Infof("Chart file already exists: %s", destPath)
		return destPath, nil
	}

	logger.Log.Infof("Downloading Rainbond Chart from %s...", chartURL)

	// 创建临时文件
	tmpPath := destPath + ".tmp"

	// 下载文件
	if err := d.downloadFile(chartURL, tmpPath); err != nil {
		// 清理临时文件
		os.Remove(tmpPath)
		return "", fmt.Errorf("failed to download chart: %w", err)
	}

	// 重命名为最终文件
	if err := os.Rename(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("failed to rename chart file: %w", err)
	}

	logger.Log.Infof("✓ Chart downloaded successfully: %s", destPath)
	return destPath, nil
}

// downloadFile 下载文件并显示进度
func (d *ChartDownloader) downloadFile(url, destPath string) error {
	// 创建HTTP请求
	client := &http.Client{
		Timeout: 30 * time.Minute,
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	// 执行请求
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download: %w", err)
	}
	defer resp.Body.Close()

	// 检查响应状态
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed with status: %d %s", resp.StatusCode, resp.Status)
	}

	// 创建目标文件
	out, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer out.Close()

	// 获取文件大小
	totalSize := resp.ContentLength

	// 下载并显示进度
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

			// 每500ms更新一次进度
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

func chartFileName(ver string) string {
	return fmt.Sprintf("rainbond-%s.tgz", version.NormalizeRainbondArtifactVersion(ver))
}

// GetChartPath 获取Chart文件路径（从本地离线包）
func GetChartPath(config *InstallConfig, packageMode string) (string, error) {
	// 使用配置的Chart路径
	chartPath := config.ChartPath
	isOnline := strings.EqualFold(strings.TrimSpace(packageMode), "online")
	if chartPath != "" && (!isOnline || chartPath != DefaultChartPath) {
		if _, err := os.Stat(chartPath); err == nil {
			logger.Log.Infof("Using Rainbond chart: %s", chartPath)
			return chartPath, nil
		}
		return "", fmt.Errorf("chart file not found at %s", chartPath)
	}

	if isOnline {
		chartVersion := version.NormalizeRainbondArtifactVersion(config.Version)
		if chartVersion == "" {
			chartVersion = version.NormalizeRainbondArtifactVersion(DefaultVersion)
		}
		locatedPath, err := locateRainbondChart(DefaultChartName, chartVersion)
		if err != nil {
			return "", fmt.Errorf("failed to locate rainbond chart from repo: %w", err)
		}
		logger.Log.Infof("Resolved Rainbond chart from Helm repo cache: %s", locatedPath)
		return locatedPath, nil
	}

	if chartPath == "" {
		chartPath = DefaultChartPath
	}

	// 检查文件是否存在
	if _, err := os.Stat(chartPath); err == nil {
		logger.Log.Infof("Using Rainbond chart: %s", chartPath)
		return chartPath, nil
	}

	// Chart 文件未找到，提示用户下载
	logger.Log.Error("")
	logger.Log.Error("Rainbond Chart file not found")
	logger.Log.Error("")
	logger.Log.Error("Expected location:")
	logger.Log.Errorf("  %s", chartPath)
	logger.Log.Error("")
	logger.Log.Error("Please download offline packages first by running:")
	logger.Log.Error("  roi download")
	logger.Log.Error("")

	return "", fmt.Errorf("chart file not found at %s, please run 'roi download' first", chartPath)
}
