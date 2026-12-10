package sourcebuild

import (
	"context"
	"fmt"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"strings"
	"testing"
	"time"
)

func apiDeployment() *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "rbd-api", Namespace: "rbd-system", Generation: 2}, Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"name": "rbd-api"}}}}
}

func TestFixedCNBPreflightDoesNotWaitForAPIOrChaosReady(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "rbd-system"}}, apiDeployment())
	checker := &Checker{clientset: client}
	if err := checker.CheckRainbondInstalled(); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "pods" {
			t.Fatal("CNB preflight depends on Pod readiness")
		}
	}
}

func TestFixedCNBPreflightRequiresInstalledAPI(t *testing.T) {
	checker := &Checker{clientset: fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "rbd-system"}})}
	if err := checker.CheckRainbondInstalled(); err == nil {
		t.Fatal("missing API deployment accepted")
	}
}

func apiPod(uid string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "rbd-api-" + uid, Namespace: "rbd-system", UID: types.UID(uid), Labels: map[string]string{"name": "rbd-api"}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
}
func TestCNBRestartDeletesCurrentAPIUIDOnceAndWaitsForReplacement(t *testing.T) {
	checker := readyAPIChecker(t)
	client := checker.clientset.(*fake.Clientset)
	if err := restartAPIForCNB(context.Background(), client, strings.Repeat("a", 64), time.Millisecond, time.Second); err != nil {
		t.Fatal(err)
	}
	deletes := 0
	for _, a := range client.Actions() {
		if a.GetVerb() == "patch" {
			t.Fatal("restart template can be reverted by operator")
		}
		if a.GetVerb() == "delete" {
			deletes++
			action := a.(ktesting.DeleteAction)
			if action.GetDeleteOptions().Preconditions == nil || *action.GetDeleteOptions().Preconditions.UID != "old" {
				t.Fatal("API restart lacks UID precondition")
			}
		}
	}
	if deletes != 1 {
		t.Fatalf("restarts=%d", deletes)
	}
}
func TestCNBRestartFailureOrOldReadyPodDoesNotReportSuccess(t *testing.T) {
	for _, mode := range []string{"delete-error", "stale-ready", "scaled-zero", "empty-selector", "no-pods", "replacement-unready"} {
		t.Run(mode, func(t *testing.T) {
			deployment := apiDeployment()
			if mode == "scaled-zero" {
				zero := int32(0)
				deployment.Spec.Replicas = &zero
			}
			if mode == "empty-selector" {
				deployment.Spec.Selector = &metav1.LabelSelector{}
			}
			client := fake.NewSimpleClientset(deployment)
			if mode != "no-pods" {
				if _, err := client.CoreV1().Pods("rbd-system").Create(context.Background(), apiPod("old"), metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			client.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
				if mode == "delete-error" {
					return true, nil, fmt.Errorf("denied")
				}
				if mode == "replacement-unready" {
					pod := apiPod("new")
					pod.Status.Conditions = nil
					if err := client.Tracker().Add(pod); err != nil {
						t.Fatal(err)
					}
					return false, nil, nil
				}
				return true, nil, nil
			})
			if err := restartAPIForCNB(context.Background(), client, strings.Repeat("a", 64), time.Millisecond, 5*time.Millisecond); err == nil {
				t.Fatal("failed initialization reported success")
			}
		})
	}
}
func readyAPIChecker(t *testing.T) *Checker {
	t.Helper()
	client := fake.NewSimpleClientset(apiDeployment(), apiPod("old"))
	client.PrependReactor("delete", "pods", func(a ktesting.Action) (bool, runtime.Object, error) {
		if err := client.Tracker().Add(apiPod("new")); err != nil {
			t.Fatal(err)
		}
		return false, nil, nil
	})
	return &Checker{clientset: client}
}

func TestMissingFixedReleaseNeverFallsBackToLegacyCNBConstants(t *testing.T) {
	service, _, manager := newTestService(t)
	service.cnbReleaseDir = t.TempDir()
	if err := service.Setup(); err == nil || !strings.Contains(err.Error(), "cnb-release.json") {
		t.Fatalf("missing fixed resources accepted: %v", err)
	}
	for _, conn := range manager.connections {
		if len(conn.commands) != 0 {
			t.Fatal("missing descriptor entered node preparation")
		}
	}
}
