package sourcebuild

import "fmt"

type stepDescriptor struct {
	Module string
	Title  string
}

func describeStep(step string) stepDescriptor {
	switch step {
	case "check-cluster":
		return stepDescriptor{Module: "CheckCluster", Title: "Check cluster status"}
	case "check-package":
		return stepDescriptor{Module: "CheckSourceBuildPackage", Title: "Check sourcebuild package"}
	case "distribute-package":
		return stepDescriptor{Module: "DistributeSourceBuildPackage", Title: "Distribute package to chaos nodes"}
	case "load-images":
		return stepDescriptor{Module: "LoadSourceBuildImages", Title: "Load images on chaos nodes"}
	case "push-images":
		return stepDescriptor{Module: "PushSourceBuildImages", Title: "Push images to goodrain.me"}
	case "setup-cnb":
		return stepDescriptor{Module: "SetupCNBPackages", Title: "Set up CNB offline packages"}
	case "distribute-cnb-images":
		return stepDescriptor{Module: "DistributeCNBImages", Title: "Distribute CNB images to chaos nodes"}
	case "load-cnb-images":
		return stepDescriptor{Module: "LoadCNBImages", Title: "Load CNB images on chaos nodes"}
	case "deploy-resource-proxy":
		return stepDescriptor{Module: "DeployResourceProxy", Title: "Deploy rbd-resource-proxy"}
	case "configure-apisix":
		return stepDescriptor{Module: "ConfigureAPISIX", Title: "Configure APISIX routes"}
	case "verify-cnb":
		return stepDescriptor{Module: "VerifyCNBSetup", Title: "Verify CNB setup"}
	default:
		return stepDescriptor{Module: step, Title: step}
	}
}

func renderStepHeader(current, total int, step string) string {
	d := describeStep(step)
	return fmt.Sprintf("[Step %d/%d | %s] %s", current, total, d.Module, d.Title)
}

func renderStepSuccess(current, total int, step string) string {
	d := describeStep(step)
	return fmt.Sprintf("success: [Step %d/%d | %s] %s completed", current, total, d.Module, d.Title)
}

func renderStepFailure(current, total int, step, errMsg string) string {
	d := describeStep(step)
	return fmt.Sprintf("failed: [Step %d/%d | %s] %s failed: %s", current, total, d.Module, d.Title, errMsg)
}
