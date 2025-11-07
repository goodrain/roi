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
)

const (
	// Chart 仓库地址
	ChartRepoURL = "https://chart.rainbond.com"

	// 默认 Chart 版本
	DefaultChartVersion = "1.0.0"
)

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
	chartFileName := fmt.Sprintf("rainbond-%s.tgz", d.version)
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

// GetChartPath 获取Chart文件路径（从本地离线包）
func GetChartPath(config *InstallConfig) (string, error) {
	// 如果配置了Chart路径且文件存在，直接使用
	if config.ChartPath != "" {
		if _, err := os.Stat(config.ChartPath); err == nil {
			logger.Log.Infof("Using configured chart: %s", config.ChartPath)
			return config.ChartPath, nil
		}
		logger.Log.Warnf("Configured chart path not found: %s", config.ChartPath)
	}

	// 检查默认路径
	defaultPath := DefaultChartPath
	if _, err := os.Stat(defaultPath); err == nil {
		logger.Log.Infof("Using default chart: %s", defaultPath)
		return defaultPath, nil
	}

	// 检查 offline-packages 目录
	chartVersion := extractChartVersion(config.Version)
	chartFileName := fmt.Sprintf("rainbond-%s.tgz", chartVersion)
	offlineChartPath := filepath.Join("./offline-packages", chartFileName)

	if _, err := os.Stat(offlineChartPath); err == nil {
		logger.Log.Infof("Using chart from offline packages: %s", offlineChartPath)
		return offlineChartPath, nil
	}

	// Chart 文件未找到，提示用户下载
	logger.Log.Error("")
	logger.Log.Errorf("Rainbond Chart file not found: %s", chartFileName)
	logger.Log.Error("")
	logger.Log.Error("Expected locations:")
	logger.Log.Errorf("  1. %s", defaultPath)
	logger.Log.Errorf("  2. %s", offlineChartPath)
	logger.Log.Error("")
	logger.Log.Error("Please download offline packages first by running:")
	logger.Log.Error("  roi download")
	logger.Log.Error("")

	return "", fmt.Errorf("chart file not found, please run 'roi download' first")
}

// extractChartVersion 从Rainbond版本中提取Chart版本
// 例如: v6.3.4-release -> 6.3.4
func extractChartVersion(version string) string {
	// 移除 'v' 前缀
	version = strings.TrimPrefix(version, "v")

	// 移除 '-release' 等后缀
	version = strings.TrimSuffix(version, "-release")
	version = strings.TrimSuffix(version, "-alpha")
	version = strings.TrimSuffix(version, "-beta")

	// 如果为空，使用默认版本
	if version == "" {
		return DefaultChartVersion
	}

	return version
}

// DownloadChart 下载指定版本的Chart（辅助函数）
func DownloadChart(version, destDir string) (string, error) {
	downloader := NewChartDownloader(version, destDir)
	return downloader.Download()
}
