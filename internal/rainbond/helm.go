package rainbond

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
)

// HelmClient Helm客户端封装
type HelmClient struct {
	settings     *cli.EnvSettings
	actionConfig *action.Configuration
	namespace    string
	kubeconfig   string
}

// NewHelmClient 创建Helm客户端
func NewHelmClient(kubeconfig, namespace string) (*HelmClient, error) {
	if kubeconfig == "" {
		kubeconfig = "/etc/rancher/rke2/rke2.yaml"
	}

	// 检查kubeconfig文件是否存在
	if _, err := os.Stat(kubeconfig); err != nil {
		return nil, fmt.Errorf("kubeconfig not found at %s: %w", kubeconfig, err)
	}

	settings := cli.New()
	settings.KubeConfig = kubeconfig
	settings.SetNamespace(namespace)

	actionConfig := new(action.Configuration)

	// 初始化action配置
	// 使用secret作为存储驱动（Helm release信息存储在Kubernetes Secret中）
	if err := actionConfig.Init(settings.RESTClientGetter(), namespace, "secret", debugLog); err != nil {
		return nil, fmt.Errorf("failed to initialize helm action config: %w", err)
	}

	return &HelmClient{
		settings:     settings,
		actionConfig: actionConfig,
		namespace:    namespace,
		kubeconfig:   kubeconfig,
	}, nil
}

// InstallOrUpgrade 安装或升级Chart
func (c *HelmClient) InstallOrUpgrade(releaseName, chartPath string, values map[string]interface{}, wait bool, timeout time.Duration) (*release.Release, error) {
	logger.Log.Infof("Installing/Upgrading Helm chart: %s", releaseName)
	logger.Log.Infof("  Chart path: %s", chartPath)
	logger.Log.Infof("  Namespace: %s", c.namespace)
	logger.Log.Infof("  Wait: %v, Timeout: %s", wait, timeout)

	// 检查Release是否已存在
	histClient := action.NewHistory(c.actionConfig)
	histClient.Max = 1
	releases, err := histClient.Run(releaseName)
	if err != nil {
		// Release不存在，执行安装
		return c.install(releaseName, chartPath, values, wait, timeout)
	}

	// Release已存在，检查状态
	if len(releases) > 0 {
		lastRelease := releases[len(releases)-1]
		status := lastRelease.Info.Status

		// 如果状态是 pending-install, pending-upgrade, pending-rollback, failed 等异常状态
		// 需要先清理再重新安装
		if status == release.StatusPendingInstall ||
			status == release.StatusPendingUpgrade ||
			status == release.StatusPendingRollback ||
			status == release.StatusFailed ||
			status == release.StatusUninstalling {

			logger.Log.Warnf("Release %s is in abnormal state: %s, cleaning up before reinstall...", releaseName, status.String())

			// 尝试卸载（使用 --no-hooks 避免 hook 失败）
			uninstallClient := action.NewUninstall(c.actionConfig)
			uninstallClient.DisableHooks = true
			uninstallClient.Wait = false
			uninstallClient.Timeout = 2 * time.Minute

			if _, uninstallErr := uninstallClient.Run(releaseName); uninstallErr != nil {
				logger.Log.Warnf("Failed to uninstall release %s: %v (continuing with install anyway)", releaseName, uninstallErr)
			} else {
				logger.Log.Infof("✓ Cleaned up release %s", releaseName)
			}

			// 清理残留的 PV 和 PVC（某些 chart 使用静态 PV/PVC，Helm uninstall 不会删除）
			c.cleanupOrphanedPVCs(releaseName)

			// 执行全新安装
			return c.install(releaseName, chartPath, values, wait, timeout)
		}

		// 如果已经是 deployed 状态，执行升级
		if status == release.StatusDeployed {
			logger.Log.Infof("Release %s already deployed, upgrading...", releaseName)
			return c.upgrade(releaseName, chartPath, values, wait, timeout)
		}

		// 其他状态（如 superseded, uninstalled），尝试全新安装
		logger.Log.Infof("Release %s has status %s, attempting fresh install...", releaseName, status.String())
		return c.install(releaseName, chartPath, values, wait, timeout)
	}

	// Release已存在，执行升级
	logger.Log.Infof("Release %s already exists, upgrading...", releaseName)
	return c.upgrade(releaseName, chartPath, values, wait, timeout)
}

// install 执行Helm安装
func (c *HelmClient) install(releaseName, chartPath string, values map[string]interface{}, wait bool, timeout time.Duration) (*release.Release, error) {
	logger.Log.Infof("Installing new release: %s", releaseName)

	client := action.NewInstall(c.actionConfig)
	client.Namespace = c.namespace
	client.ReleaseName = releaseName
	client.CreateNamespace = true
	client.Wait = wait
	client.Timeout = timeout
	client.WaitForJobs = true
	// SkipCRDs 设置为 false，确保安装 CRDs
	client.SkipCRDs = false
	// DisableHooks 设置为 false，执行 Helm hooks
	client.DisableHooks = false
	// 如果 wait=true，启用 Atomic 模式：失败时自动回滚
	// client.Atomic = wait

	// 加载Chart
	chart, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart from %s: %w", chartPath, err)
	}

	logger.Log.Infof("Loaded chart: %s-%s", chart.Metadata.Name, chart.Metadata.Version)

	// 检查Chart是否可安装
	if err := checkChartInstallable(chart); err != nil {
		return nil, err
	}

	// 执行安装
	logger.Log.Infof("Installing release: %s", releaseName)
	rel, err := client.Run(chart, values)
	if err != nil {
		return nil, fmt.Errorf("helm install failed: %w", err)
	}

	logger.Log.Infof("✓ Successfully installed release: %s", releaseName)
	printReleaseInfo(rel)

	return rel, nil
}

// upgrade 执行Helm升级
func (c *HelmClient) upgrade(releaseName, chartPath string, values map[string]interface{}, wait bool, timeout time.Duration) (*release.Release, error) {
	client := action.NewUpgrade(c.actionConfig)
	client.Namespace = c.namespace
	client.Wait = wait
	client.Timeout = timeout
	client.WaitForJobs = true
	client.Install = false // 不自动安装，因为我们已经检查过了

	// 加载Chart
	chart, err := loader.Load(chartPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chart from %s: %w", chartPath, err)
	}

	logger.Log.Infof("Loaded chart: %s-%s", chart.Metadata.Name, chart.Metadata.Version)

	// 执行升级
	logger.Log.Infof("Upgrading release: %s", releaseName)
	rel, err := client.Run(releaseName, chart, values)
	if err != nil {
		return nil, fmt.Errorf("helm upgrade failed: %w", err)
	}

	logger.Log.Infof("✓ Successfully upgraded release: %s", releaseName)
	printReleaseInfo(rel)

	return rel, nil
}

// Uninstall 卸载Release
func (c *HelmClient) Uninstall(releaseName string) error {
	logger.Log.Infof("Uninstalling release: %s", releaseName)

	client := action.NewUninstall(c.actionConfig)
	client.Wait = true
	client.Timeout = 5 * time.Minute

	_, err := client.Run(releaseName)
	if err != nil {
		return fmt.Errorf("failed to uninstall release: %w", err)
	}

	logger.Log.Infof("Successfully uninstalled release: %s", releaseName)
	return nil
}

// GetRelease 获取Release信息
func (c *HelmClient) GetRelease(releaseName string) (*release.Release, error) {
	client := action.NewGet(c.actionConfig)
	return client.Run(releaseName)
}

// ListReleases 列出所有Release
func (c *HelmClient) ListReleases() ([]*release.Release, error) {
	client := action.NewList(c.actionConfig)
	return client.Run()
}

// ReleaseExists 检查Release是否存在
func (c *HelmClient) ReleaseExists(releaseName string) bool {
	histClient := action.NewHistory(c.actionConfig)
	histClient.Max = 1
	_, err := histClient.Run(releaseName)
	return err == nil
}

// GetReleaseStatus 获取Release状态
func (c *HelmClient) GetReleaseStatus(releaseName string) (string, error) {
	client := action.NewStatus(c.actionConfig)
	rel, err := client.Run(releaseName)
	if err != nil {
		return "", fmt.Errorf("failed to get release status: %w", err)
	}
	return rel.Info.Status.String(), nil
}

// checkChartInstallable 检查Chart是否可安装
func checkChartInstallable(ch *chart.Chart) error {
	switch ch.Metadata.Type {
	case "", "application":
		return nil
	}
	return fmt.Errorf("chart type '%s' is not installable", ch.Metadata.Type)
}

// printReleaseInfo 打印Release信息
func printReleaseInfo(rel *release.Release) {
	logger.Log.Info("=== Helm Release Info ===")
	logger.Log.Infof("  Name: %s", rel.Name)
	logger.Log.Infof("  Namespace: %s", rel.Namespace)
	logger.Log.Infof("  Status: %s", rel.Info.Status.String())
	logger.Log.Infof("  Revision: %d", rel.Version)
	logger.Log.Infof("  Chart: %s-%s", rel.Chart.Metadata.Name, rel.Chart.Metadata.Version)
	if !rel.Info.LastDeployed.IsZero() {
		logger.Log.Infof("  Last Deployed: %s", rel.Info.LastDeployed.Format(time.RFC3339))
	}
	logger.Log.Info("========================")
}

// debugLog Helm调试日志函数
func debugLog(format string, v ...interface{}) {
	logger.Log.Debugf("[Helm] "+format, v...)
}

// cleanupOrphanedPVCs cleans up PVCs and PVs that may have been left behind after a failed release
func (c *HelmClient) cleanupOrphanedPVCs(releaseName string) {
	logger.Log.Debugf("Cleaning up orphaned PVCs/PVs for release %s...", releaseName)

	// 使用 kubectl 清理残留的 PVC 和 PV（比直接使用 k8s client 更简单）
	// PVC 名称通常是 pvc-<release-name>
	pvcName := fmt.Sprintf("pvc-%s", releaseName)
	pvName := fmt.Sprintf("pv-%s", releaseName)

	// 尝试删除 PVC
	deleteCmd := fmt.Sprintf("kubectl delete pvc %s -n %s --ignore-not-found=true 2>/dev/null", pvcName, c.namespace)
	if err := runKubectl(deleteCmd); err != nil {
		logger.Log.Debugf("Failed to delete PVC %s: %v", pvcName, err)
	}

	// 尝试删除 PV（PV 是集群级资源，不需要指定 namespace）
	deleteCmd = fmt.Sprintf("kubectl delete pv %s --ignore-not-found=true 2>/dev/null", pvName)
	if err := runKubectl(deleteCmd); err != nil {
		logger.Log.Debugf("Failed to delete PV %s: %v", pvName, err)
	}

	logger.Log.Debugf("✓ Orphaned PVCs/PVs cleanup completed")
}

// runKubectl runs a kubectl command
func runKubectl(cmd string) error {
	// 使用 os/exec 执行 kubectl 命令
	return runCommand("sh", "-c", cmd)
}

// runCommand runs a shell command
func runCommand(name string, args ...string) error {
	command := exec.Command(name, args...)
	command.Env = append(os.Environ(), fmt.Sprintf("KUBECONFIG=%s", "/etc/rancher/rke2/rke2.yaml"))
	output, err := command.CombinedOutput()
	if err != nil {
		logger.Log.Debugf("Command failed: %s %v, output: %s", name, args, string(output))
		return err
	}
	return nil
}
