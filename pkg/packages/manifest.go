package packages

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// PackageManifest 包清单，记录所有需要下载的包
type PackageManifest struct {
	Version  string    `yaml:"version"`  // 清单版本
	Packages []Package `yaml:"packages"` // 包列表
}

// Package 定义单个离线包
type Package struct {
	Name      string   `yaml:"name"`      // 包名称，例如: docker-24.0.9.tgz
	Component string   `yaml:"component"` // 所属组件: rke2, storage, mysql, rainbond, sourcebuild
	Version   string   `yaml:"version"`   // 版本号
	Arch      string   `yaml:"arch"`      // 架构: amd64, arm64
	URLs      []string `yaml:"urls"`      // 下载地址列表（镜像源）
	SHA256    string   `yaml:"sha256"`    // SHA256 校验值
	LocalPath string   `yaml:"localPath"` // 本地存储路径
	Size      int64    `yaml:"size"`      // 文件大小（字节）
	Required  bool     `yaml:"required"`  // 是否必需
}

// NewManifest 创建新的包清单
func NewManifest() *PackageManifest {
	return &PackageManifest{
		Version:  "v1",
		Packages: []Package{},
	}
}

// AddPackage 添加包到清单
func (m *PackageManifest) AddPackage(pkg Package) {
	m.Packages = append(m.Packages, pkg)
}

// AddPackages 批量添加包 (自动去重)
func (m *PackageManifest) AddPackages(pkgs []Package) {
	for _, pkg := range pkgs {
		// 检查是否已存在相同的包 (component + name + arch)
		exists := false
		for _, existingPkg := range m.Packages {
			if existingPkg.Component == pkg.Component &&
				existingPkg.Name == pkg.Name &&
				existingPkg.Arch == pkg.Arch {
				exists = true
				break
			}
		}
		if !exists {
			m.Packages = append(m.Packages, pkg)
		}
	}
}

// GetPackage 根据名称和组件查找包
func (m *PackageManifest) GetPackage(component, name string) *Package {
	for i := range m.Packages {
		if m.Packages[i].Component == component && m.Packages[i].Name == name {
			return &m.Packages[i]
		}
	}
	return nil
}

// GetPackagesByComponent 获取指定组件的所有包
func (m *PackageManifest) GetPackagesByComponent(component string) []Package {
	var pkgs []Package
	for _, pkg := range m.Packages {
		if pkg.Component == component {
			pkgs = append(pkgs, pkg)
		}
	}
	return pkgs
}

// TotalSize 计算总大小
func (m *PackageManifest) TotalSize() int64 {
	var total int64
	for _, pkg := range m.Packages {
		total += pkg.Size
	}
	return total
}

// Save 保存清单到文件
func (m *PackageManifest) Save(path string) error {
	// 确保目录存在
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to marshal manifest: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}

	return nil
}

// LoadManifest 从文件加载清单
func LoadManifest(path string) (*PackageManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read manifest: %w", err)
	}

	manifest := &PackageManifest{}
	if err := yaml.Unmarshal(data, manifest); err != nil {
		return nil, fmt.Errorf("failed to unmarshal manifest: %w", err)
	}

	return manifest, nil
}

// VerifyFile 验证文件的 SHA256 值
func (p *Package) VerifyFile(filePath string) error {
	if p.SHA256 == "" {
		// 没有校验值，跳过验证
		return nil
	}

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("failed to calculate hash: %w", err)
	}

	actualHash := fmt.Sprintf("%x", hash.Sum(nil))
	if actualHash != p.SHA256 {
		return fmt.Errorf("SHA256 mismatch: expected %s, got %s", p.SHA256, actualHash)
	}

	return nil
}

// Exists 检查包文件是否存在
func (p *Package) Exists() bool {
	if p.LocalPath == "" {
		return false
	}

	info, err := os.Stat(p.LocalPath)
	if err != nil {
		return false
	}

	// 检查文件大小是否匹配
	if p.Size > 0 && info.Size() != p.Size {
		return false
	}

	return true
}

// NeedsDownload 判断是否需要下载
func (p *Package) NeedsDownload() bool {
	if !p.Exists() {
		return true
	}

	// 文件存在，验证校验值
	if p.SHA256 != "" {
		if err := p.VerifyFile(p.LocalPath); err != nil {
			return true
		}
	}

	return false
}
