package kubernetesagent

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestNodePressureListsOnlyConditionsThatHold(t *testing.T) {
	var node corev1.Node
	node.Status.Conditions = []corev1.NodeCondition{
		{Type: corev1.NodePIDPressure, Status: corev1.ConditionTrue},
		{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionUnknown},
		{Type: corev1.NodeDiskPressure, Status: corev1.ConditionTrue},
		{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
	}
	if got := nodePressure(node); !slices.Equal(got, []string{"disk", "pid"}) {
		t.Fatalf("pressure = %v", got)
	}
	if got := nodePressure(corev1.Node{}); len(got) != 0 {
		t.Fatalf("a node without conditions = %v", got)
	}
}
