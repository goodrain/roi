package service

import "fmt"

func renderComponentHeader(module, title string) string {
	return fmt.Sprintf("[%s] %s", module, title)
}

func renderComponentMessage(module, message string) string {
	return fmt.Sprintf("message: [%s] %s", module, message)
}

func renderComponentSuccess(module, message string) string {
	return fmt.Sprintf("success: [%s] %s", module, message)
}

func renderKubernetesWaitLine(host string, current, total int) string {
	return fmt.Sprintf("message: [%s] waiting for Kubernetes to be ready (%d/%d checks elapsed)", host, current, total)
}
