package kubernetesagent

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// A sidecar is an init container with restartPolicy Always. It runs beside the
// app, so one that keeps crashing or fails its readiness check is a problem in
// a pod whose phase and app container both look fine.
func TestCollectPodsIncludesSidecars(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	pod := func(phase corev1.PodPhase, sidecar corev1.ContainerStatus) corev1.Pod {
		sidecar.Name = "proxy"
		return corev1.Pod{
			Spec: corev1.PodSpec{
				InitContainers: []corev1.Container{{Name: "migrate"}, {Name: "proxy", RestartPolicy: &always}},
				Containers:     []corev1.Container{{Name: "app"}},
			},
			Status: corev1.PodStatus{
				Phase: phase,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name: "migrate", Ready: true, RestartCount: 2,
					State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}},
				}, sidecar},
				ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Image: "app:1", Ready: true, RestartCount: 1, State: running}},
			},
		}
	}

	crashing := pod(corev1.PodRunning, corev1.ContainerStatus{
		RestartCount: 7,
		State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
	})
	got := collectOnePod(t, crashing)
	if len(got.Containers) != 2 || got.Containers[0].Name != "app" ||
		got.Containers[1].Name != "proxy" || got.Containers[1].Ready || got.Containers[1].Reason != "CrashLoopBackOff" {
		t.Errorf("containers = %+v, want the app then its crashing sidecar", got.Containers)
	}
	if got.Restarts != 10 {
		t.Errorf("restarts = %d, want the app's 1, the init container's 2 and the sidecar's 7", got.Restarts)
	}

	if got := collectOnePod(t, pod(corev1.PodPending, corev1.ContainerStatus{RestartCount: 7, State: running})); got.Restarts != 10 {
		t.Errorf("restarts while pending = %d, want every container counted once", got.Restarts)
	}
	if !isProblemPod(pod(corev1.PodRunning, corev1.ContainerStatus{State: running})) {
		t.Error("a pod whose sidecar is not ready is not ready")
	}
	if isProblemPod(pod(corev1.PodRunning, corev1.ContainerStatus{Ready: true, State: running})) {
		t.Error("a pod whose sidecar is ready is healthy")
	}
}
