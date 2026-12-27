package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newKubernetesExecutor(snapshot models.StateSnapshot) *PulseToolExecutor {
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(snapshot)
	return NewPulseToolExecutor(ExecutorConfig{UnifiedResourceProvider: adapter})
}

func TestExecuteGetKubernetesClusters(t *testing.T) {
	ctx := context.Background()
	exec := NewPulseToolExecutor(ExecutorConfig{})
	result, err := exec.executeGetKubernetesClusters(ctx)
	require.NoError(t, err)
	assert.Equal(t, "read state not available", result.Content[0].Text)

	exec = newKubernetesExecutor(models.StateSnapshot{})
	result, err = exec.executeGetKubernetesClusters(ctx)
	require.NoError(t, err)
	assert.Equal(t, "No Kubernetes clusters found. Kubernetes monitoring may not be configured.", result.Content[0].Text)

	state := models.StateSnapshot{
		KubernetesClusters: []models.KubernetesCluster{
			{
				ID:                "c1",
				Name:              "cluster-1",
				DisplayName:       "Cluster One",
				CustomDisplayName: "Custom One",
				Status:            "online",
				Version:           "1.28",
				Nodes: []models.KubernetesNode{
					{Name: "node1", Ready: true},
					{Name: "node2", Ready: false},
				},
			},
		},
	}
	exec = newKubernetesExecutor(state)
	result, err = exec.executeGetKubernetesClusters(ctx)
	require.NoError(t, err)

	var resp KubernetesClustersResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &resp))
	require.Len(t, resp.Clusters, 1)
	assert.Equal(t, "Custom One", resp.Clusters[0].DisplayName)
	assert.Equal(t, 1, resp.Clusters[0].ReadyNodes)
}

func TestExecuteGetKubernetesNodes(t *testing.T) {
	ctx := context.Background()
	exec := newKubernetesExecutor(models.StateSnapshot{})
	result, err := exec.executeGetKubernetesNodes(ctx, map[string]interface{}{})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content[0].Text, "cluster is required")

	result, err = exec.executeGetKubernetesNodes(ctx, map[string]interface{}{
		"cluster": "missing",
	})
	require.NoError(t, err)
	assert.Equal(t, "Kubernetes cluster 'missing' not found.", result.Content[0].Text)

	state := models.StateSnapshot{
		KubernetesClusters: []models.KubernetesCluster{
			{
				ID:                "c1",
				Name:              "cluster-1",
				DisplayName:       "Cluster One",
				CustomDisplayName: "Custom One",
				Nodes: []models.KubernetesNode{
					{Name: "node1", Ready: true, CapacityCPU: 4, CapacityMemoryBytes: 8},
				},
			},
		},
	}
	exec = newKubernetesExecutor(state)
	result, err = exec.executeGetKubernetesNodes(ctx, map[string]interface{}{
		"cluster": "Custom One",
	})
	require.NoError(t, err)

	var resp KubernetesNodesResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &resp))
	require.Len(t, resp.Nodes, 1)
	assert.Equal(t, "node1", resp.Nodes[0].Name)
}

func TestExecuteGetKubernetesPods(t *testing.T) {
	ctx := context.Background()
	exec := newKubernetesExecutor(models.StateSnapshot{})
	result, err := exec.executeGetKubernetesPods(ctx, map[string]interface{}{})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content[0].Text, "cluster is required")

	state := models.StateSnapshot{
		KubernetesClusters: []models.KubernetesCluster{
			{
				ID:          "c1",
				Name:        "cluster-1",
				DisplayName: "Cluster One",
				Pods: []models.KubernetesPod{
					{
						Name:      "pod-a",
						Namespace: "default",
						Phase:     "Running",
						Containers: []models.KubernetesPodContainer{
							{Name: "c1", Ready: true, State: "Running"},
						},
					},
					{
						Name:      "pod-b",
						Namespace: "kube-system",
						Phase:     "Pending",
					},
				},
			},
		},
	}
	exec = newKubernetesExecutor(state)
	result, err = exec.executeGetKubernetesPods(ctx, map[string]interface{}{
		"cluster":   "cluster-1",
		"namespace": "default",
		"status":    "running",
	})
	require.NoError(t, err)

	var resp KubernetesPodsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &resp))
	require.Len(t, resp.Pods, 1)
	assert.Equal(t, "pod-a", resp.Pods[0].Name)
	assert.Equal(t, 2, resp.Total)
	assert.Equal(t, 1, resp.Filtered)
}

func TestExecuteGetKubernetesDeployments(t *testing.T) {
	ctx := context.Background()
	exec := newKubernetesExecutor(models.StateSnapshot{})
	result, err := exec.executeGetKubernetesDeployments(ctx, map[string]interface{}{})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Contains(t, result.Content[0].Text, "cluster is required")

	state := models.StateSnapshot{
		KubernetesClusters: []models.KubernetesCluster{
			{
				ID:          "c1",
				Name:        "cluster-1",
				DisplayName: "Cluster One",
				Deployments: []models.KubernetesDeployment{
					{Name: "web", Namespace: "default", DesiredReplicas: 2, ReadyReplicas: 2},
					{Name: "db", Namespace: "prod", DesiredReplicas: 1, ReadyReplicas: 0},
				},
			},
		},
	}
	exec = newKubernetesExecutor(state)
	result, err = exec.executeGetKubernetesDeployments(ctx, map[string]interface{}{
		"cluster":   "cluster-1",
		"namespace": "default",
	})
	require.NoError(t, err)

	var resp KubernetesDeploymentsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &resp))
	require.Len(t, resp.Deployments, 1)
	assert.Equal(t, "web", resp.Deployments[0].Name)
	assert.Equal(t, 2, resp.Total)
}

func TestKubernetesResponsesUseCanonicalEmptyCollections(t *testing.T) {
	tests := []struct {
		name string
		raw  any
		keys []string
	}{
		{name: "clusters", raw: EmptyKubernetesClustersResponse(), keys: []string{"clusters"}},
		{name: "nodes", raw: EmptyKubernetesNodesResponse(), keys: []string{"nodes"}},
		{name: "pods", raw: EmptyKubernetesPodsResponse(), keys: []string{"pods"}},
		{name: "deployments", raw: EmptyKubernetesDeploymentsResponse(), keys: []string{"deployments"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.raw)
			require.NoError(t, err)

			var decoded map[string]any
			require.NoError(t, json.Unmarshal(payload, &decoded))

			for _, key := range tc.keys {
				values, ok := decoded[key].([]any)
				if !ok || len(values) != 0 {
					t.Fatalf("expected %s.%s to be an empty array, got %T (%v)", tc.name, key, decoded[key], decoded[key])
				}
			}
		})
	}

	payload, err := json.Marshal(KubernetesNodesResponse{
		Nodes: []KubernetesNodeSummary{{
			Name: "node1",
		}},
	}.NormalizeCollections())
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(payload, &decoded))

	nodes := decoded["nodes"].([]any)
	node := nodes[0].(map[string]any)
	roles, ok := node["roles"].([]any)
	if !ok || len(roles) != 0 {
		t.Fatalf("expected nodes[0].roles to be an empty array, got %T (%v)", node["roles"], node["roles"])
	}

	payload, err = json.Marshal(KubernetesPodsResponse{
		Pods: []KubernetesPodSummary{{
			Name:      "pod-a",
			Namespace: "default",
		}},
	}.NormalizeCollections())
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(payload, &decoded))

	pods := decoded["pods"].([]any)
	pod := pods[0].(map[string]any)
	containers, ok := pod["containers"].([]any)
	if !ok || len(containers) != 0 {
		t.Fatalf("expected pods[0].containers to be an empty array, got %T (%v)", pod["containers"], pod["containers"])
	}
}

// A crash-looping pod is in phase Running, so without the container states and
// reasons the tool showed it as a healthy pod with no containers.
func TestExecuteGetKubernetesPodsSaysWhyAPodIsNotRunning(t *testing.T) {
	exec := newKubernetesExecutor(models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{{
		ID: "c1", Name: "cluster-1",
		Pods: []models.KubernetesPod{
			{UID: "1", Name: "api", Namespace: "shop", NodeName: "w1", Phase: "Running", Restarts: 41, Containers: []models.KubernetesPodContainer{
				{Name: "api", State: "waiting", Reason: "CrashLoopBackOff", RestartCount: 41},
			}},
			{UID: "2", Name: "web", Namespace: "shop", Phase: "Pending", Reason: "Unschedulable", Message: "0/4 nodes are available: 3 Insufficient memory."},
		},
	}}})
	result, err := exec.ExecuteTool(context.Background(), "pulse_kubernetes", map[string]interface{}{"type": "pods", "cluster": "cluster-1"})
	require.NoError(t, err)

	var resp KubernetesPodsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &resp))
	require.Len(t, resp.Pods, 2)
	pods := map[string]KubernetesPodSummary{}
	for _, pod := range resp.Pods {
		pods[pod.Name] = pod
	}
	assert.Equal(t, "w1", pods["api"].NodeName)
	assert.Equal(t, []KubernetesPodContainerSummary{{Name: "api", State: "waiting", Reason: "CrashLoopBackOff", RestartCount: 41}}, pods["api"].Containers)
	assert.Equal(t, "Unschedulable", pods["web"].Reason)
	assert.Equal(t, "0/4 nodes are available: 3 Insufficient memory.", pods["web"].Message)
}
