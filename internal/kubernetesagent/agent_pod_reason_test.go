package kubernetesagent

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"

	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func collectOnePod(t *testing.T, pod corev1.Pod) agentsk8s.Pod {
	t.Helper()
	pod.Namespace, pod.Name = "apps", "app"
	a := &Agent{cfg: Config{IncludeAllPods: true}, kubeClient: fake.NewSimpleClientset(&pod)}
	pods, err := a.collectPods(context.Background())
	if err != nil || len(pods) != 1 {
		t.Fatalf("collectPods = %+v, %v", pods, err)
	}
	return pods[0]
}

func TestCollectPodsSaysWhyAPodIsStuck(t *testing.T) {
	initializing := []corev1.ContainerStatus{{
		Name:  "app",
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
	}}
	running := []corev1.ContainerStatus{{
		Name: "app", Ready: true,
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	overdue := metav1.NewTime(time.Now().Add(-time.Minute))
	shuttingDown := metav1.NewTime(time.Now().Add(time.Minute))

	tests := []struct {
		name     string
		pod      corev1.Pod
		reason   string
		message  string
		restarts int
	}{
		{
			name: "init container crash loop",
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name: "migrate", RestartCount: 9,
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
						Reason: "CrashLoopBackOff", Message: "back-off 5m0s",
					}},
				}},
				ContainerStatuses: initializing,
			}},
			reason: "Init:CrashLoopBackOff", message: "back-off 5m0s", restarts: 9,
		},
		{
			name: "init container still working",
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name: "migrate", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
				ContainerStatuses: initializing,
			}},
		},
		{
			name: "no node can take it",
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				Conditions: []corev1.PodCondition{{
					Type: corev1.PodScheduled, Status: corev1.ConditionFalse,
					Reason: "Unschedulable", Message: "0/1 nodes are available: 1 Insufficient memory.",
				}},
			}},
			reason: "Unschedulable", message: "0/1 nodes are available: 1 Insufficient memory.",
		},
		{
			name: "shutting down normally",
			pod: corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &shuttingDown, Finalizers: []string{"example.com/hold"}},
				Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: running},
			},
		},
		{
			name: "stuck being deleted",
			pod: corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &overdue, Finalizers: []string{"example.com/hold"}},
				Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: running},
			},
			reason: "Terminating",
		},
		{
			name:   "healthy",
			pod:    corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: running}},
			reason: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := collectOnePod(t, tt.pod)
			if got.Reason != tt.reason || got.Message != tt.message || got.Restarts != tt.restarts {
				t.Fatalf("got reason %q, message %q, restarts %d, want %q, %q, %d",
					got.Reason, got.Message, got.Restarts, tt.reason, tt.message, tt.restarts)
			}
		})
	}
}

func TestIsProblemPodStuckTerminating(t *testing.T) {
	pod := corev1.Pod{Status: corev1.PodStatus{
		Phase:             corev1.PodRunning,
		ContainerStatuses: []corev1.ContainerStatus{{Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}},
	}}
	within := metav1.NewTime(time.Now().Add(time.Minute))
	pod.DeletionTimestamp = &within
	if isProblemPod(pod) {
		t.Fatal("a pod inside its shutdown grace period is not a problem")
	}
	overdue := metav1.NewTime(time.Now().Add(-time.Minute))
	pod.DeletionTimestamp = &overdue
	if !isProblemPod(pod) {
		t.Fatal("a pod past its deletion time is stuck")
	}
}

func TestCollectPodsLimitDropsTheLeastUsefulPods(t *testing.T) {
	ready := corev1.PodStatus{
		Phase:             corev1.PodRunning,
		ContainerStatuses: []corev1.ContainerStatus{{Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}},
	}
	crashing := corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
	}}}
	evicted := corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}

	collect := func(healthy, evictedPods int) map[string]int {
		clientset := fake.NewSimpleClientset()
		add := func(namespace string, count int, status corev1.PodStatus) {
			for i := range count {
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: fmt.Sprintf("pod-%02d", i)}, Status: status}
				if err := clientset.Tracker().Add(pod); err != nil {
					t.Fatal(err)
				}
			}
		}
		add("apps", healthy, ready)
		add("media", evictedPods, evicted)
		add("web", 1, crashing)
		a := &Agent{cfg: Config{MaxPods: 20, IncludeAllPods: true}, kubeClient: clientset}
		pods, err := a.collectPods(context.Background())
		if err != nil {
			t.Fatalf("collectPods: %v", err)
		}
		got := map[string]int{}
		for _, pod := range pods {
			got[pod.Namespace]++
		}
		return got
	}

	for _, tt := range []struct {
		name             string
		healthy, evicted int
		want             map[string]int
	}{
		{"many healthy pods", 30, 2, map[string]int{"apps": 17, "media": 2, "web": 1}},
		{"many evicted pods", 10, 40, map[string]int{"apps": 10, "media": 9, "web": 1}},
		{"too many of both", 30, 40, map[string]int{"apps": 14, "media": 5, "web": 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := collect(tt.healthy, tt.evicted); !maps.Equal(got, tt.want) {
				t.Fatalf("pods by namespace = %v, want %v", got, tt.want)
			}
		})
	}
}
