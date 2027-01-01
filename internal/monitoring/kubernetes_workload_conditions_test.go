package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestKubernetesWorkloadConditionsReachResources(t *testing.T) {
	t.Parallel()
	monitor := newKubernetesTestMonitor()
	cluster, err := monitor.ApplyKubernetesReport(agentsk8s.Report{
		Agent:   agentsk8s.AgentInfo{ID: "agent-1", IntervalSeconds: 10},
		Cluster: agentsk8s.ClusterInfo{ID: "cluster-1", Name: "cluster"},
		Deployments: []agentsk8s.Deployment{{
			UID: "dep-1", Name: "web", Namespace: "app", DesiredReplicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1,
			Reason: "ProgressDeadlineExceeded", Message: "timed out progressing",
		}},
		HorizontalPodAutoscalers: []agentsk8s.HorizontalPodAutoscaler{{
			UID: "hpa-1", Name: "web-hpa", Namespace: "app", MaxReplicas: 3, CurrentReplicas: 1,
			Reason: "FailedGetResourceMetric", Message: "no metrics",
		}},
		Jobs: []agentsk8s.Job{{UID: "job-1", Name: "load", Namespace: "app", Phase: "Running", Failed: 1}},
		PersistentVolumeClaims: []agentsk8s.PersistentVolumeClaim{{
			UID: "pvc-1", Name: "spare", Namespace: "app", Phase: "Pending", Reason: "WaitForFirstConsumer",
		}},
		Timestamp: time.Now().UTC(),
	}, nil)
	if err != nil {
		t.Fatalf("ApplyKubernetesReport: %v", err)
	}

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{cluster}})
	want := map[string]struct {
		status                 unifiedresources.ResourceStatus
		phase, reason, message string
	}{
		"web":     {unifiedresources.StatusWarning, "", "ProgressDeadlineExceeded", "timed out progressing"},
		"web-hpa": {unifiedresources.StatusWarning, "", "FailedGetResourceMetric", "no metrics"},
		"load":    {unifiedresources.StatusWarning, "Running", "", ""},
		"spare":   {unifiedresources.StatusUnknown, "Pending", "WaitForFirstConsumer", ""},
	}
	seen := 0
	for _, resource := range registry.List() {
		expected, ok := want[resource.Name]
		if !ok || resource.Kubernetes == nil {
			continue
		}
		seen++
		k := resource.Kubernetes
		if resource.Status != expected.status || k.Phase != expected.phase || k.Reason != expected.reason || k.Message != expected.message {
			t.Errorf("%s = %s phase=%q reason=%q message=%q, want %+v", resource.Name, resource.Status, k.Phase, k.Reason, k.Message, expected)
		}
	}
	if seen != len(want) {
		t.Fatalf("found %d of %d resources", seen, len(want))
	}
}
