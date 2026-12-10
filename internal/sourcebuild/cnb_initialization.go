package sourcebuild

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// CheckRainbondInstalled avoids a resource/readiness cycle during initial CNB
// preparation. API startup must remain independent of the build catalog.
func (c *Checker) CheckRainbondInstalled() error {
	client, err := c.getClientset()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Namespaces().Get(ctx, "rbd-system", metav1.GetOptions{}); err != nil {
		return fmt.Errorf("rbd-system namespace: %w", err)
	}
	if _, err := client.AppsV1().Deployments("rbd-system").Get(ctx, "rbd-api", metav1.GetOptions{}); err != nil {
		return fmt.Errorf("rbd-api deployment: %w", err)
	}
	return nil
}

// RestartAPIForCNB runs once after every node and both registry images have
// completed preparation. A failed restart is retryable with the same release.
func (c *Checker) RestartAPIForCNB(manifestSHA string) error {
	client, err := c.getClientset()
	if err != nil {
		return err
	}
	return restartAPIForCNB(context.Background(), client, manifestSHA, time.Second, 3*time.Minute)
}

func restartAPIForCNB(ctx context.Context, client kubernetes.Interface, manifestSHA string, interval, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deployment, err := client.AppsV1().Deployments("rbd-system").Get(ctx, "rbd-api", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get rbd-api for CNB initialization: %w", err)
	}
	if deployment.Spec.Replicas != nil && *deployment.Spec.Replicas < 1 {
		return fmt.Errorf("rbd-api must have at least one replica for CNB initialization")
	}
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil || selector.Empty() {
		return fmt.Errorf("rbd-api requires a nonempty deployment selector for restart")
	}
	options := metav1.ListOptions{LabelSelector: selector.String()}
	pods, err := client.CoreV1().Pods("rbd-system").List(ctx, options)
	if err != nil {
		return fmt.Errorf("list rbd-api pods for restart: %w", err)
	}
	if len(pods.Items) == 0 {
		return fmt.Errorf("no rbd-api pods to restart; rerun sourcebuild when the workload is installed")
	}
	old := map[types.UID]bool{}
	for _, pod := range pods.Items {
		if pod.UID == "" {
			return fmt.Errorf("rbd-api pod UID is absent")
		}
		old[pod.UID] = true
	}
	// Delete only the observed Pod UIDs once. The existing Deployment recreates
	// them; no template annotation can be erased or retriggered by the operator.
	for _, pod := range pods.Items {
		uid := pod.UID
		err := client.CoreV1().Pods("rbd-system").Delete(ctx, pod.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("restart rbd-api after CNB preparation: %w", err)
		}
	}
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	// Check replacement Pod identity and readiness, never catalog or chaos
	// availability. Old Ready Pods cannot make an unsuccessful restart pass.
	err = wait.PollUntilContextCancel(ctx, interval, true, func(ctx context.Context) (bool, error) {
		current, err := client.CoreV1().Pods("rbd-system").List(ctx, options)
		if err != nil {
			return false, err
		}
		if len(current.Items) != int(desired) {
			return false, nil
		}
		for _, pod := range current.Items {
			if pod.UID == "" || old[pod.UID] || pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning {
				return false, nil
			}
			ready := false
			for _, condition := range pod.Status.Conditions {
				if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
					ready = true
					break
				}
			}
			if !ready {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("wait for restarted rbd-api after CNB release %s (assets remain prepared; rerun sourcebuild): %w", manifestSHA, err)
	}
	return nil
}
