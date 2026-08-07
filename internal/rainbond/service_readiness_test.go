package rainbond

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildRainbondPodStatusTreatsSucceededPodAsReady(t *testing.T) {
	t.Parallel()

	podStatus := buildRainbondPodStatus(corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "hosts-job", Namespace: "rbd-system"},
		Status: corev1.PodStatus{
			Phase: corev1.PodSucceeded,
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: "hosts-job",
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 0, Reason: "Completed"},
					},
				},
			},
		},
	})

	if !podStatus.Ready {
		t.Fatal("buildRainbondPodStatus() Ready = false for succeeded pod, want true")
	}
}

func TestBuildRainbondPodStatusKeepsFailedPodBlocking(t *testing.T) {
	t.Parallel()

	podStatus := buildRainbondPodStatus(corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "hosts-job", Namespace: "rbd-system"},
		Status: corev1.PodStatus{
			Phase: corev1.PodFailed,
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "hosts-job", Ready: true},
			},
		},
	})

	if podStatus.Ready {
		t.Fatal("buildRainbondPodStatus() Ready = true for failed pod, want false")
	}
}
