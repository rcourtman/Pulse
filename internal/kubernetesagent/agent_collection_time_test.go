package kubernetesagent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// With client-go's own limit of 5 requests a second, this takes over 10
// seconds, and 40 namespaces take longer than a report may.
func TestCollectReportWithManyNamespacesIsNotThrottled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writePodFixtureResponse(t, w, `{"items":[]}`)
	}))
	t.Cleanup(server.Close)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(kubeconfig, []byte(`{"apiVersion":"v1","kind":"Config","current-context":"c",
		"clusters":[{"name":"c","cluster":{"server":"`+server.URL+`"}}],
		"contexts":[{"name":"c","context":{"cluster":"c","user":"u"}}],"users":[{"name":"u","user":{}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var namespaces []string
	for i := range 10 {
		namespaces = append(namespaces, fmt.Sprintf("team-%d", i))
	}
	logger := zerolog.Nop()
	agent, err := New(Config{APIToken: "token", KubeconfigPath: kubeconfig, IncludeNamespaces: namespaces, Logger: &logger})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := agent.collectReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("collection took %v", took)
	}
}

// The API server waits for a node that is powered off. That must cost neither
// the other nodes' readings nor what is collected after them.
func TestCollectReportSurvivesUnreachableNode(t *testing.T) {
	previous := nodeSummaryTimeout
	nodeSummaryTimeout = 200 * time.Millisecond
	t.Cleanup(func() { nodeSummaryTimeout = previous })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/nodes", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"name":"down"}},{"metadata":{"name":"up"}}]}`)
	})
	mux.HandleFunc("GET /api/v1/nodes/down/proxy/stats/summary", func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /api/v1/nodes/up/proxy/stats/summary", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"pods":[{"podRef":{"namespace":"apps","name":"api"},"network":{"rxBytes":7}}]}`)
	})
	mux.HandleFunc("GET /api/v1/pods", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"namespace":"apps","name":"api"},"status":{"phase":"Running"}}]}`)
	})
	mux.HandleFunc("GET /apis/velero.io/v1/backups", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"name":"daily","namespace":"velero"}}]}`)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[]}`)
	})
	agent := recoveryAgent(t, mux)
	agent.cfg.IncludeAllPods = true

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	report, err := agent.collectReport(ctx)
	if err != nil || ctx.Err() != nil {
		t.Fatalf("collectReport used up its time: %v, %v", err, ctx.Err())
	}
	if len(report.Pods) != 1 || report.Pods[0].Usage == nil || report.Pods[0].Usage.NetworkRxBytes != 7 {
		t.Errorf("reading from the reachable node is missing: %+v", report.Pods)
	}
	if report.Recovery == nil || len(report.Recovery.VeleroBackups) != 1 {
		t.Errorf("recovery items are missing: %+v", report.Recovery)
	}
}
