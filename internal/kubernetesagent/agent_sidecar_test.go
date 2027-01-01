package kubernetesagent

import (
	"testing"

	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// Kubernetes lists a native sidecar with the init containers. A pod whose
// sidecar fails is not ready, although its phase is Running and its app is up.
func TestCollectPodsReportsFailingNativeSidecar(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	pod := func(name string, sidecar corev1.ContainerStatus) *corev1.Pod {
		sidecar.Name = "proxy"
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: name},
			Spec: corev1.PodSpec{InitContainers: []corev1.Container{
				{Name: "setup"}, {Name: "proxy", RestartPolicy: &always},
			}},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "setup", Ready: true, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
					sidecar,
				},
				ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Ready: true, State: running}},
			},
		}
	}
	agent := &Agent{logger: zerolog.Nop(), kubeClient: fake.NewSimpleClientset(
		pod("crashing", corev1.ContainerStatus{RestartCount: 7, State: corev1.ContainerState{
			Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}),
		pod("healthy", corev1.ContainerStatus{Ready: true, State: running}),
		pod("unready", corev1.ContainerStatus{State: running}),
	)}

	pods, err := agent.collectPods(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pods) != 2 || pods[0].Name != "crashing" || pods[1].Name != "unready" {
		t.Fatalf("want the two pods with a failing sidecar, got %+v", pods)
	}
	for _, pod := range pods {
		if len(pod.Containers) != 2 || pod.Containers[1].Name != "proxy" || pod.Containers[1].Ready {
			t.Errorf("%s: sidecar missing from containers: %+v", pod.Name, pod.Containers)
		}
	}
	if pods[0].Containers[1].Reason != "CrashLoopBackOff" || pods[0].Restarts != 7 {
		t.Errorf("unexpected reason or restarts: %+v", pods[0])
	}
}
