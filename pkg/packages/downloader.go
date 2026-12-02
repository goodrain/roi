package packages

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

// Downloader 包下载器
type Downloader struct {
	outputDir string // 输出目录
	retries   int    // 重试次数
	timeout   time.Duration
}

// DownloadResult 下载结果
type DownloadResult struct {
	Package *Package
	Error   error
}

// NewDownloader 创建下载器
func NewDownloader(outputDir string) *Downloader {
	return &Downloader{
		outputDir: outputDir,
		retries:   3,                // 默认重试3次
		timeout:   30 * time.Minute, // 默认超时30分钟
	}
}

// SetRetries 设置重试次数
func (d *Downloader) SetRetries(n int) {
	d.retries = n
}

// DownloadPackage 下载单个包
func (d *Downloader) DownloadPackage(pkg *Package) error {
	// 确定下载目标路径（不修改 pkg.LocalPath）
	var destPath string
	if pkg.LocalPath == "" {
		destPath = filepath.Join(d.outputDir, pkg.Component, pkg.Name)
	} else if !filepath.IsAbs(pkg.LocalPath) {
		destPath = filepath.Join(d.outputDir, pkg.LocalPath)
	} else {
		destPath = pkg.LocalPath
	}

	// 检查文件是否已存在
	if info, err := os.Stat(destPath); err == nil {
		// 文件存在，检查是否需要重新下载
		if pkg.SHA256 != "" {
			// 有 SHA256，验证文件
			if err := pkg.VerifyFile(destPath); err == nil {
				fmt.Printf("✓ %s (already downloaded)\n\n", pkg.Name)
				return nil
			}
			fmt.Printf("%s (verification failed, re-downloading)\n", pkg.Name)
		} else {
			// 没有 SHA256，只要文件存在就跳过
			fmt.Printf("✓ %s (%s, already downloaded)\n\n", pkg.Name, humanizeBytes(info.Size()))
			return nil
		}
	}

	// 创建目录
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// 尝试从多个 URL 下载
	var lastErr error
	for _, url := range pkg.URLs {
		fmt.Printf("%s\n", pkg.Name)

		err := d.downloadWithRetry(url, destPath, pkg.Component == "sourcebuild" && pkg.SHA256 != "")
		if err == nil {
			// 下载成功，验证文件
			if pkg.SHA256 != "" {
				fmt.Print("  Verifying...\n")
				if err := pkg.VerifyFile(destPath); err != nil {
					logger.Log.Warnf("SHA256 verification failed: %v, trying next URL", err)
					os.Remove(destPath)
					lastErr = err
					continue
				}
				fmt.Printf("  ✓ Downloaded and verified\n\n")
			} else {
				fmt.Printf("  ✓ Downloaded successfully\n\n")
			}

			// 更新文件大小
			if info, err := os.Stat(destPath); err == nil {
				pkg.Size = info.Size()
			}

			return nil
		}

		logger.Log.Warnf("Download failed from %s: %v", url, err)
		lastErr = err
	}

	return fmt.Errorf("failed to download from all URLs: %w", lastErr)
}

// downloadWithRetry 带重试的下载
func (d *Downloader) downloadWithRetry(url, dest string, fixedCNB ...bool) error {
	var lastErr error

	for i := 0; i < d.retries; i++ {
		if i > 0 {
			fmt.Printf("  Retrying (attempt %d/%d)...\n", i+1, d.retries)
			time.Sleep(time.Second * time.Duration(i)) // 退避重试
		}

		err := d.download(url, dest, fixedCNB...)
		if err == nil {
			return nil
		}

		lastErr = err
	}

	return lastErr
}

// download 执行实际下载
func (d *Downloader) download(url, dest string, fixedCNB ...bool) error {
	// 先尝试使用 HTTP/2（默认行为）
	err := d.downloadWithHTTPVersion(url, dest, false, fixedCNB...)
	if err != nil {
		// 如果是 stream error，尝试降级到 HTTP/1.1
		errStr := err.Error()
		if strings.Contains(errStr, "stream error") || strings.Contains(errStr, "INTERNAL_ERROR") {
			logger.Log.Warnf("HTTP/2 stream error detected, falling back to HTTP/1.1")
			return d.downloadWithHTTPVersion(url, dest, true, fixedCNB...)
		}
		return err
	}
	return nil
}

// downloadWithHTTPVersion 使用指定 HTTP 版本执行下载（支持断点续传）
func (d *Downloader) downloadWithHTTPVersion(url, dest string, forceHTTP1 bool, fixedCNB ...bool) error {
	tmpFile := dest + ".tmp"

	// 检查是否有未完成的下载，获取已下载的字节数
	var resumeOffset int64 = 0
	if info, err := os.Stat(tmpFile); err == nil {
		resumeOffset = info.Size()
	}

	// 创建 HTTP 客户端
	client := &http.Client{
		Timeout: d.timeout,
	}

	// 如果需要强制使用 HTTP/1.1，禁用 HTTP/2
	if forceHTTP1 {
		client.Transport = &http.Transport{
			ForceAttemptHTTP2: false,
			DisableKeepAlives: false,
		}
	}

	if len(fixedCNB) > 0 && fixedCNB[0] {
		if err := validateCNBDownloadURL(url); err != nil {
			return err
		}
		client = newCNBHTTPClient(d.timeout)
		if forceHTTP1 {
			client.Transport.(*http.Transport).ForceAttemptHTTP2 = false
		}
	}

	// 发起请求
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	// 设置 User-Agent 避免被反爬虫机制拦截
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	// 如果有已下载的部分，设置 Range 头进行断点续传
	if resumeOffset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeOffset))
		logger.Log.Infof("  Resuming download from %s...", humanizeBytes(resumeOffset))
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download: %w", err)
	}
	defer resp.Body.Close()

	var out *os.File
	var totalSize int64

	switch resp.StatusCode {
	case http.StatusOK:
		// 服务器返回完整文件（不支持断点续传或文件已变更）
		// 需要从头开始下载
		if resumeOffset > 0 {
			logger.Log.Warnf("  Server does not support resume, restarting download...")
		}
		resumeOffset = 0
		totalSize = resp.ContentLength
		out, err = os.Create(tmpFile)
		if err != nil {
			return fmt.Errorf("failed to create file: %w", err)
		}
	case http.StatusPartialContent:
		// 服务器支持断点续传，返回部分内容
		// 从 Content-Range 头解析真实的文件总大小
		// 格式: bytes start-end/total (例如: bytes 1000-5000/10000)
		contentRange := resp.Header.Get("Content-Range")
		if contentRange != "" {
			var start, end, total int64
			if _, err := fmt.Sscanf(contentRange, "bytes %d-%d/%d", &start, &end, &total); err == nil {
				totalSize = total
			} else {
				// 解析失败，使用计算值
				totalSize = resumeOffset + resp.ContentLength
			}
		} else {
			totalSize = resumeOffset + resp.ContentLength
		}
		out, err = os.OpenFile(tmpFile, os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return fmt.Errorf("failed to open file for append: %w", err)
		}
	default:
		return fmt.Errorf("bad status: %s", resp.Status)
	}
	defer out.Close()

	// 使用进度条复制数据
	progress := &progressWriter{
		total:     totalSize,
		written:   resumeOffset, // 从已下载的位置开始计算
		startTime: time.Now(),
		filename:  filepath.Base(dest),
	}

	writer := io.MultiWriter(out, progress)
	_, err = io.Copy(writer, resp.Body)

	// 清除进度条（打印换行）
	fmt.Print("\r" + strings.Repeat(" ", 100) + "\r")

	if err != nil {
		// 下载失败，保留临时文件以便下次续传
		return fmt.Errorf("failed to write file: %w", err)
	}

	// 下载成功，重命名临时文件
	if err := os.Rename(tmpFile, dest); err != nil {
		return fmt.Errorf("failed to rename file: %w", err)
	}

	return nil
}

// progressWriter 实现进度条显示
type progressWriter struct {
	total     int64
	written   int64
	startTime time.Time
	lastPrint time.Time
	filename  string
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	pw.written += int64(n)

	// 每 100ms 更新一次显示，避免闪烁
	now := time.Now()
	if now.Sub(pw.lastPrint) < 100*time.Millisecond && pw.written < pw.total {
		return n, nil
	}
	pw.lastPrint = now

	// 计算进度
	var percent float64
	if pw.total > 0 {
		percent = float64(pw.written) / float64(pw.total) * 100
	}

	// 计算速度
	elapsed := now.Sub(pw.startTime).Seconds()
	var speed float64
	if elapsed > 0 {
		speed = float64(pw.written) / elapsed
	}

	// 构建进度条
	barWidth := 30
	filled := int(percent / 100 * float64(barWidth))
	if filled > barWidth {
		filled = barWidth
	}
	bar := strings.Repeat("=", filled) + strings.Repeat(" ", barWidth-filled)

	// 格式化输出
	if pw.total > 0 {
		fmt.Printf("\r  Downloading %s: [%s] %.1f%% (%s/%s) %s/s",
			pw.filename,
			bar,
			percent,
			humanizeBytes(pw.written),
			humanizeBytes(pw.total),
			humanizeBytes(int64(speed)))
	} else {
		// 未知大小
		fmt.Printf("\r  Downloading %s: %s %s/s",
			pw.filename,
			humanizeBytes(pw.written),
			humanizeBytes(int64(speed)))
	}

	return n, nil
}

// humanizeBytes 将字节数转换为可读格式
func humanizeBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}

	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}

	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}

// GetRemoteFileSize 获取远程文件大小（优先 HEAD 请求，失败则尝试 GET）
func (d *Downloader) GetRemoteFileSize(url string) (int64, error) {
	return d.getRemoteFileSize(url, false)
}

func (d *Downloader) getRemoteFileSize(url string, fixedCNB bool) (int64, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	if fixedCNB {
		if err := validateCNBDownloadURL(url); err != nil {
			return 0, err
		}
		client = newCNBHTTPClient(10 * time.Second)
	}

	// 先尝试 HEAD 请求
	req, err := http.NewRequest("HEAD", url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
			return resp.ContentLength, nil
		}
	}

	// HEAD 失败，尝试 GET 请求获取 Content-Length
	req, err = http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err = client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("bad status: %s", resp.Status)
	}

	return resp.ContentLength, nil
}

// FetchPackageSizes 批量获取包的真实大小
func (d *Downloader) FetchPackageSizes(packages []Package) {
	for i := range packages {
		pkg := &packages[i]

		// 如果文件已存在，使用本地文件大小
		if info, err := os.Stat(filepath.Join(d.outputDir, pkg.LocalPath)); err == nil {
			pkg.Size = info.Size()
			continue
		}

		// 否则获取远程文件大小
		if len(pkg.URLs) > 0 {
			if size, err := d.getRemoteFileSize(pkg.URLs[0], pkg.Component == "sourcebuild" && pkg.SHA256 != ""); err == nil && size > 0 {
				pkg.Size = size
			}
		}
	}
}

// DownloadAll 批量下载所有包
func (d *Downloader) DownloadAll(manifest *PackageManifest) error {
	// 创建输出目录
	if err := os.MkdirAll(d.outputDir, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	// 顺序下载所有包（避免进度条闪烁）
	fmt.Printf("\nChecking %d packages...\n\n", len(manifest.Packages))

	var failed []string
	for i := range manifest.Packages {
		pkg := &manifest.Packages[i]

		// 显示当前进度
		fmt.Printf("[%d/%d] ", i+1, len(manifest.Packages))

		err := d.DownloadPackage(pkg)
		if err != nil {
			failed = append(failed, pkg.Name)
			logger.Log.Errorf("Failed to download %s: %v", pkg.Name, err)
		}
	}

	if len(failed) > 0 {
		return fmt.Errorf("failed to download %d packages: %v", len(failed), failed)
	}

	fmt.Printf("\n✓ All packages downloaded successfully\n")
	return nil
}
