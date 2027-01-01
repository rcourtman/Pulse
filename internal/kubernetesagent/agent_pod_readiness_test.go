package kubernetesagent

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Kubernetes sends no traffic to a pod whose Ready condition is False, even
// when every container in it is ready.
func TestCollectPodsReportsAPodThatIsNotReady(t *testing.T) {
	pod := func(ready corev1.PodCondition, containerReady bool) corev1.Pod {
		ready.Type = corev1.PodReady
		return corev1.Pod{Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{ready},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: "app", Ready: containerReady, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}},
		}}
	}
	gate := corev1.PodCondition{
		Status: corev1.ConditionFalse, Reason: "ReadinessGatesNotReady",
		Message: `corresponding condition of pod readiness gate "example.com/lb" does not exist.`,
	}
	leaving := pod(gate, true)
	soon := metav1.NewTime(time.Now().Add(time.Minute))
	leaving.DeletionTimestamp, leaving.Finalizers = &soon, []string{"example.com/hold"}

	tests := []struct {
		name            string
		pod             corev1.Pod
		reason, message string
		problem         bool
	}{
		{"readiness gate", pod(gate, true), gate.Reason, gate.Message, true},
		// The node controller only turns the condition to False.
		{"node stopped responding", pod(corev1.PodCondition{Status: corev1.ConditionFalse}, true), "NotReady", "", true},
		{"container not ready", pod(corev1.PodCondition{Status: corev1.ConditionFalse, Reason: "ContainersNotReady"}, false), "", "", true},
		{"ready", pod(corev1.PodCondition{Status: corev1.ConditionTrue}, true), "", "", false},
		{"shutting down normally", leaving, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isProblemPod(tt.pod); got != tt.problem {
				t.Errorf("problem = %v, want %v", got, tt.problem)
			}
			if got := collectOnePod(t, tt.pod); got.Reason != tt.reason || got.Message != tt.message {
				t.Errorf("reason %q, message %q, want %q, %q", got.Reason, got.Message, tt.reason, tt.message)
			}
		})
	}
}
