package kubernetesagent

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestReportFollowsControlPlaneUpgrade(t *testing.T) {
	var version atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		if version.Load() == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writePodFixtureResponse(t, w, `{"gitVersion":"`+version.Load().(string)+`"}`)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[]}`)
	})
	agent := recoveryAgent(t, mux)
	for _, step := range []struct{ serves, want string }{{"v1.33.4", "v1.33.4"}, {"v1.34.1", "v1.34.1"}, {"", "v1.34.1"}} {
		version.Store(step.serves)
		report, err := agent.collectReport(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if report.Cluster.Version != step.want {
			t.Errorf("server at %q: reported version %q, want %q", step.serves, report.Cluster.Version, step.want)
		}
	}
}
