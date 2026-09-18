package preflight

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	minimumCPUCores      = 3
	recommendedCPUCores  = 4
	minimumMemoryKiB     = 6 * 1024 * 1024
	recommendedMemoryKiB = 8 * 1024 * 1024

	cpuCountCommand    = "nproc"
	memoryTotalCommand = "awk '/^MemTotal:/ {print $2}' /proc/meminfo"
)

// ResourceValidator checks host capacity before installing Kubernetes components.
// It does not estimate resources already reserved by workloads in a live cluster.
type ResourceValidator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
}

func NewResourceValidator(cluster *v1alpha1.Cluster, sshManager scope.SSHManager) *ResourceValidator {
	return &ResourceValidator{cluster: cluster, sshManager: sshManager}
}

func (v *ResourceValidator) Name() string { return "resources" }

func (v *ResourceValidator) Validate(report *Report) error {
	if v == nil || v.cluster == nil || v.sshManager == nil {
		return nil
	}
	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		if !v.cluster.HasKubernetesManagedRole(host.Name) {
			continue
		}
		conn, err := v.sshManager.Connect(host)
		if err != nil {
			report.AddBlocker("host.resources.connect_failed", host.Name, fmt.Sprintf("failed to inspect resources on %s: %v", host.Name, err))
			continue
		}

		cores, cpuOK := inspectResourceValue(conn, host.Name, "CPU cores", "host.cpu", cpuCountCommand, report)
		if cpuOK {
			switch {
			case cores < minimumCPUCores:
				report.AddBlocker("host.cpu.insufficient", host.Name, fmt.Sprintf("insufficient CPU: %d cores (minimum: %d cores; recommended: %d cores)", cores, minimumCPUCores, recommendedCPUCores))
			case cores < recommendedCPUCores:
				report.AddWarning("host.cpu.below_recommended", host.Name, fmt.Sprintf("CPU below recommended: %d cores (recommended: %d cores); installation will continue with limited resource headroom", cores, recommendedCPUCores))
			}
		}

		memoryKiB, memoryOK := inspectResourceValue(conn, host.Name, "total memory", "host.memory", memoryTotalCommand, report)
		if memoryOK {
			memoryGiB := float64(memoryKiB) / (1024 * 1024)
			switch {
			case memoryKiB < minimumMemoryKiB:
				report.AddBlocker("host.memory.insufficient", host.Name, fmt.Sprintf("insufficient memory: %.2f GiB (%d KiB; minimum: 6 GiB; recommended: 8 GiB)", memoryGiB, memoryKiB))
			case memoryKiB < recommendedMemoryKiB:
				report.AddWarning("host.memory.below_recommended", host.Name, fmt.Sprintf("memory below recommended: %.2f GiB (%d KiB; recommended: 8 GiB); installation will continue with limited resource headroom", memoryGiB, memoryKiB))
			}
		}
		if cpuOK && memoryOK {
			report.AddInfo("host.resources.detected", host.Name, fmt.Sprintf("host resources: %d CPU cores, %.2f GiB total memory; minimum 3 cores / 6 GiB, recommended 4 cores / 8 GiB", cores, float64(memoryKiB)/(1024*1024)))
		}
	}
	return nil
}

func inspectResourceValue(conn scope.SSHConnection, host, resource, code, command string, report *Report) (int64, bool) {
	stdout, stderr, err := conn.RunCommand(command)
	if err != nil {
		addHostInspectionBlocker(report, code+".inspect_failed", host, "failed to inspect "+resource, stderr, err)
		return 0, false
	}
	value, err := strconv.ParseInt(strings.TrimSpace(stdout), 10, 64)
	if err != nil || value <= 0 {
		report.AddBlocker(code+".invalid", host, fmt.Sprintf("failed to inspect %s: expected a positive integer, got %q", resource, strings.TrimSpace(stdout)))
		return 0, false
	}
	return value, true
}
