package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/stretchr/testify/require"
)

func pagedPVEPoints(idPrefix string, kind recovery.Kind, count int) RecoveryPointsProvider {
	points := make([]recovery.RecoveryPoint, count)
	for i := range points {
		points[i] = recovery.RecoveryPoint{ID: fmt.Sprintf("%s%04d", idPrefix, i), Kind: kind, Outcome: recovery.OutcomeFailed}
	}
	return inventoryPointsProviderFunc(func(_ context.Context, opts recovery.ListPointsOptions) ([]recovery.RecoveryPoint, int, error) {
		return recovery.PaginatePoints(points, opts.Page, opts.Limit), len(points), nil
	})
}

func TestPulseStorageBackupTasksCountsEveryMatch(t *testing.T) {
	exec := NewPulseToolExecutor(ExecutorConfig{RecoveryPointsProvider: pagedPVEPoints("pve-task:", recovery.KindOther, 450)})
	var response BackupTasksListResponse
	runListTool(t, exec, "pulse_storage", map[string]interface{}{"type": "backup_tasks", "status": "error", "limit": 50, "offset": 425}, &response)
	require.Equal(t, 450, response.Filtered)
	require.Equal(t, 450, response.Total)
	require.Len(t, response.Tasks, 25)
	require.Equal(t, "0425", response.Tasks[0].ID)
}

func TestPulseStorageSnapshotsCountsEveryMatch(t *testing.T) {
	exec := NewPulseToolExecutor(ExecutorConfig{RecoveryPointsProvider: pagedPVEPoints("pve-snapshot:", recovery.KindSnapshot, 450)})
	var response SnapshotsResponse
	runListTool(t, exec, "pulse_storage", map[string]interface{}{"type": "snapshots", "limit": 50}, &response)
	require.Len(t, response.Snapshots, 50)
	require.Equal(t, 450, response.Filtered)
}

func TestKubernetesDeploymentsCountsEveryMatch(t *testing.T) {
	cluster := models.KubernetesCluster{ID: "c1", Name: "cluster-1"}
	for i := 0; i < 10; i++ {
		cluster.Deployments = append(cluster.Deployments, models.KubernetesDeployment{UID: fmt.Sprintf("d%d", i), Name: fmt.Sprintf("app-%d", i), Namespace: "default"})
	}
	exec := newKubernetesExecutor(models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{cluster}})
	result, err := exec.executeGetKubernetesDeployments(context.Background(), map[string]interface{}{"cluster": "cluster-1", "limit": 2})
	require.NoError(t, err)
	var response KubernetesDeploymentsResponse
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].Text), &response))
	require.Len(t, response.Deployments, 2)
	require.Equal(t, 10, response.Filtered)
}
