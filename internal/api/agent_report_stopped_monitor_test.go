package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

// While a settings change replaces the monitor, requests still reach the one
// that was stopped. Its reports must be refused as temporarily unavailable, so
// that the agent keeps them, rather than acknowledged and lost.
func TestAgentReportsToStoppedMonitorReturn503(t *testing.T) {
	dir := t.TempDir()
	monitor, err := monitoring.New(&config.Config{DataPath: dir, ConfigPath: dir})
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	monitor.Stop()
	now := time.Now().UTC()

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		report  any
	}{
		{"host", NewUnifiedAgentHandlers(nil, monitor, nil).HandleReport, agentshost.Report{
			Host:      agentshost.HostInfo{ID: "late-host", MachineID: "late-host", Hostname: "late-host", Platform: "linux"},
			Agent:     agentshost.AgentInfo{ID: "late-host"},
			Timestamp: now,
		}},
		{"docker", NewDockerAgentHandlers(nil, monitor, nil, nil).HandleReport, agentsdocker.Report{
			Agent:     agentsdocker.AgentInfo{ID: "late-docker"},
			Host:      agentsdocker.HostInfo{Hostname: "late-docker"},
			Timestamp: now,
		}},
		{"kubernetes", NewKubernetesAgentHandlers(nil, monitor, nil).HandleReport, agentsk8s.Report{
			Agent:     agentsk8s.AgentInfo{ID: "late-cluster"},
			Cluster:   agentsk8s.ClusterInfo{ID: "late-cluster"},
			Timestamp: now,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(tc.report)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodPost, "/report", bytes.NewReader(body)))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"tenant_unavailable"`) {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
