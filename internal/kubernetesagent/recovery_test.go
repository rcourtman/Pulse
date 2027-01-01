package kubernetesagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// newRecoveryAPIServer serves count daily records in name order, a page at a
// time, the way the Kubernetes API lists custom resources.
func newRecoveryAPIServer(t *testing.T, count int) *httptest.Server {
	t.Helper()
	day := func(i int) string {
		return time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(time.RFC3339)
	}
	record := func(path string, i int) map[string]any {
		namespace := "velero"
		status := map[string]any{"phase": "Completed", "startTimestamp": day(i), "completionTimestamp": day(i)}
		if path == "/apis/snapshot.storage.k8s.io/v1/volumesnapshots" {
			namespace = "app"
			status = map[string]any{"readyToUse": true, "creationTime": day(i)}
		}
		return map[string]any{
			"metadata": map[string]any{"name": fmt.Sprintf("daily-%04d", i), "namespace": namespace, "creationTimestamp": day(i)},
			"status":   status,
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/velero.io/v1/backups", "/apis/snapshot.storage.k8s.io/v1/volumesnapshots":
		default:
			http.NotFound(w, r)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = count
		}
		start, _ := strconv.Atoi(r.URL.Query().Get("continue"))
		end := min(start+limit, count)
		items := make([]map[string]any, 0, end-start)
		for i := start; i < end; i++ {
			items = append(items, record(r.URL.Path, i))
		}
		metadata := map[string]any{}
		if end < count {
			metadata["continue"] = strconv.Itoa(end)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"metadata": metadata, "items": items})
	}))
	t.Cleanup(server.Close)
	return server
}

func newRecoveryTestAgent(t *testing.T, serverURL string) *Agent {
	t.Helper()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: serverURL})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return &Agent{kubeClient: client}
}

func TestCollectRecoveryReportsNewestRecordsOfLongLists(t *testing.T) {
	server := newRecoveryAPIServer(t, 250)
	report, err := newRecoveryTestAgent(t, server.URL).collectRecovery(context.Background())
	if err != nil {
		t.Fatalf("collectRecovery: %v", err)
	}
	if report == nil {
		t.Fatal("no recovery records were reported")
	}
	if len(report.VeleroBackups) != 200 || report.VeleroBackups[0].Name != "daily-0249" {
		t.Fatalf("got %d backups, want the newest 200", len(report.VeleroBackups))
	}
	if len(report.VolumeSnapshots) != 200 || report.VolumeSnapshots[0].Name != "daily-0249" {
		t.Fatalf("got %d snapshots, want the newest 200", len(report.VolumeSnapshots))
	}
}

func TestCollectRecoveryLeavesOutSnapshotsOfExcludedNamespaces(t *testing.T) {
	server := newRecoveryAPIServer(t, 3)
	agent := newRecoveryTestAgent(t, server.URL)
	agent.excludeNamespaces = []string{"app"}
	report, err := agent.collectRecovery(context.Background())
	if err != nil {
		t.Fatalf("collectRecovery: %v", err)
	}
	if report == nil || len(report.VeleroBackups) != 3 {
		t.Fatalf("expected the 3 backups, got %+v", report)
	}
	if len(report.VolumeSnapshots) != 0 {
		t.Fatalf("snapshots of an excluded namespace were reported: %+v", report.VolumeSnapshots)
	}
}
