package kubernetesagent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func recoveryAgent(t *testing.T, mux *http.ServeMux) *Agent {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	return &Agent{logger: zerolog.Nop(), kubeClient: client}
}

// The API lists by name, so with dated names the newest backup comes last.
func TestCollectRecoveryReadsEveryPage(t *testing.T) {
	const total, perPage = 250, 200
	mux := http.NewServeMux()
	mux.HandleFunc("GET /apis/velero.io/v1/backups", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("limit"); got != "200" {
			t.Errorf("limit = %q", got)
		}
		start, next := 0, `"page2"`
		if r.URL.Query().Get("continue") == "page2" {
			start, next = perPage, `""`
		}
		var items []string
		for i := start; i < min(start+perPage, total); i++ {
			items = append(items, fmt.Sprintf(`{"metadata":{"name":"daily-%03d","namespace":"velero","uid":"b%d"},
				"status":{"phase":"Completed","completionTimestamp":"2026-01-01T%02d:%02d:00Z"}}`, i, i, i/60, i%60))
		}
		writePodFixtureResponse(t, w, `{"metadata":{"continue":`+next+`},"items":[`+strings.Join(items, ",")+`]}`)
	})
	mux.HandleFunc("GET /apis/snapshot.storage.k8s.io/v1/volumesnapshots", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[
			{"metadata":{"name":"db","namespace":"apps","uid":"s1"},"status":{"readyToUse":true}},
			{"metadata":{"name":"db","namespace":"private","uid":"s2"},"status":{"readyToUse":true}}]}`)
	})
	agent := recoveryAgent(t, mux)
	agent.excludeNamespaces = []string{"private"}

	report, err := agent.collectRecovery(t.Context())
	if err != nil || report == nil {
		t.Fatalf("collectRecovery = %v, %v", report, err)
	}
	if len(report.VeleroBackups) != 200 || report.VeleroBackups[0].Name != "daily-249" {
		t.Fatalf("got %d backups, want the newest 200 with daily-249 first", len(report.VeleroBackups))
	}
	if len(report.VolumeSnapshots) != 1 || report.VolumeSnapshots[0].Namespace != "apps" {
		t.Fatalf("unexpected snapshots: %+v", report.VolumeSnapshots)
	}
}

// CSI snapshots have no completion time. Past the limit, the oldest go first.
func TestCollectRecoveryKeepsNewestSnapshots(t *testing.T) {
	var items []string
	for i := range 210 {
		items = append(items, fmt.Sprintf(`{"metadata":{"name":"snap-%03d","namespace":"apps","uid":"s%d"},
			"status":{"readyToUse":true,"creationTime":"2026-01-01T%02d:%02d:00Z"}}`, 999-i, i, i/60, i%60))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /apis/snapshot.storage.k8s.io/v1/volumesnapshots", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[`+strings.Join(items, ",")+`]}`)
	})
	report, err := recoveryAgent(t, mux).collectRecovery(t.Context())
	if err != nil || report == nil {
		t.Fatalf("collectRecovery = %v, %v", report, err)
	}
	if got := report.VolumeSnapshots; len(got) != 200 || got[0].Name != "snap-790" || got[199].Name != "snap-989" {
		t.Fatalf("got %d snapshots from %s to %s, want the newest 200", len(got), got[0].Name, got[len(got)-1].Name)
	}
}

func TestCollectRecoveryWithoutTheAPIs(t *testing.T) {
	agent := recoveryAgent(t, http.NewServeMux())
	if report, err := agent.collectRecovery(t.Context()); err != nil || report != nil {
		t.Fatalf("collectRecovery = %v, %v", report, err)
	}
}
