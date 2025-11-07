package packages

import (
	"fmt"
	"os"
	"path/filepath"
)

// Manager 包管理器，用于在安装时加载和查找离线包
type Manager struct {
	manifest   *PackageManifest
	packageDir string // 离线包目录
}

// NewManager 创建包管理器
// packageDir: 离线包目录，默认为 ./offline-packages
func NewManager(packageDir string) (*Manager, error) {
	if packageDir == "" {
		packageDir = "./offline-packages"
	}

	manager := &Manager{
		packageDir: packageDir,
	}

	// 尝试加载清单
	if err := manager.loadManifest(); err != nil {
		// 清单不存在或加载失败，创建空清单
		manager.manifest = NewManifest()
	}

	return manager, nil
}

// loadManifest 加载包清单
func (m *Manager) loadManifest() error {
	manifestPath := filepath.Join(m.packageDir, "manifest.yaml")

	// 检查清单文件是否存在
	if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
		return fmt.Errorf("manifest not found: %s", manifestPath)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		return err
	}

	m.manifest = manifest
	return nil
}

// GetPackage 根据组件和名称查找包
func (m *Manager) GetPackage(component, name string) *Package {
	return m.manifest.GetPackage(component, name)
}

// GetPackagePath 获取包的完整路径
func (m *Manager) GetPackagePath(component, name string) (string, error) {
	pkg := m.GetPackage(component, name)
	if pkg != nil {
		// 从 manifest 中找到包定义
		if filepath.IsAbs(pkg.LocalPath) {
			return pkg.LocalPath, nil
		}
		return filepath.Join(m.packageDir, pkg.LocalPath), nil
	}

	// 降级：manifest 中没有包定义，直接在目录中查找文件
	// 支持手动下载包的场景（没有运行 roi download）
	directPath := filepath.Join(m.packageDir, name)
	if _, err := os.Stat(directPath); err == nil {
		return directPath, nil
	}

	return "", fmt.Errorf("package not found: %s/%s", component, name)
}

// HasPackage 检查包是否存在
func (m *Manager) HasPackage(component, name string) bool {
	path, err := m.GetPackagePath(component, name)
	if err != nil {
		return false
	}

	_, err = os.Stat(path)
	return err == nil
}

// ListPackages 列出所有包
func (m *Manager) ListPackages() []Package {
	return m.manifest.Packages
}

// GetPackagesByComponent 获取指定组件的所有包
func (m *Manager) GetPackagesByComponent(component string) []Package {
	return m.manifest.GetPackagesByComponent(component)
}

// GetPackageDir 获取离线包目录
func (m *Manager) GetPackageDir() string {
	return m.packageDir
}
