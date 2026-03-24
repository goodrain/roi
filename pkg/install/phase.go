package install

import "fmt"

type phaseDescriptor struct {
	Module string
	Title  string
}

func describePhase(phase string) phaseDescriptor {
	switch phase {
	case "check":
		return phaseDescriptor{Module: "CheckEnvironment", Title: "Check environment"}
	case "lvm":
		return phaseDescriptor{Module: "ConfigureLVM", Title: "Configure LVM"}
	case "optimize":
		return phaseDescriptor{Module: "OptimizeSystem", Title: "Optimize system"}
	case "rke2":
		return phaseDescriptor{Module: "InstallRKE2", Title: "Install Kubernetes"}
	case "nfs":
		return phaseDescriptor{Module: "InstallNFS", Title: "Install shared storage"}
	case "mysql":
		return phaseDescriptor{Module: "InstallMySQL", Title: "Install MySQL"}
	case "rainbond":
		return phaseDescriptor{Module: "InstallRainbond", Title: "Install Rainbond"}
	case "storage-lvm":
		return phaseDescriptor{Module: "ConfigureLVMStorage", Title: "Configure LVM storage"}
	case "storage-nfs":
		return phaseDescriptor{Module: "InstallNFSServer", Title: "Install NFS server"}
	case "storage-nfs-provisioner":
		return phaseDescriptor{Module: "InstallNFSProvisioner", Title: "Install NFS provisioner"}
	default:
		return phaseDescriptor{Module: phase, Title: phase}
	}
}

func renderPhaseHeader(current, total int, phase string) string {
	d := describePhase(phase)
	return fmt.Sprintf("[Phase %d/%d | %s] %s", current, total, d.Module, d.Title)
}

func renderPhaseSuccess(current, total int, phase string) string {
	d := describePhase(phase)
	return fmt.Sprintf("success: [Phase %d/%d | %s] %s completed", current, total, d.Module, d.Title)
}

func renderPhaseFailure(current, total int, phase, errMsg string) string {
	d := describePhase(phase)
	return fmt.Sprintf("failed: [Phase %d/%d | %s] %s failed: %s", current, total, d.Module, d.Title, errMsg)
}
