package hostagent

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

func TestAgentSendReport_V5RollbackAndReupgrade(t *testing.T) {
	t.Parallel()
	var restored atomic.Bool
	var missed, legacy, unified, probes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			probes.Add(1)
			if restored.Load() {
				_, _ = io.WriteString(w, `{"version":"6.11.0"}`)
			} else {
				_, _ = io.WriteString(w, `{"version":"5.1.36"}`)
			}
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer retained-token" || r.Header.Get("X-API-Token") != "retained-token" {
			t.Error("credential or report method changed")
		}
		var report agentshost.Report
		switch r.URL.Path {
		case "/api/agents/agent/report":
			if !restored.Load() {
				missed.Add(1)
				http.NotFound(w, r)
				return
			}
			unified.Add(1)
			reader, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			defer reader.Close()
			if json.NewDecoder(reader).Decode(&report) != nil || len(report.ActivePeers) != 1 || report.Agent.ID != "installed" {
				t.Error("modern report lost its inventory")
			}
			_, _ = io.WriteString(w, `{"success":true,"agentId":"installed","serverVersion":"6.11.0"}`)
		case "/api/agents/host/report":
			legacy.Add(1)
			if restored.Load() || r.Header.Get("Content-Encoding") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&report) != nil {
				t.Error("expected a plain v5 report only during rollback")
			}
			if report.Agent.ID != "installed" || report.Host.Hostname != "node" || report.SequenceID != "sample" || report.Metrics.CPUUsagePercent != 42 || len(report.ActivePeers) != 0 {
				t.Error("v5 report did not preserve identity and readings")
			}
			_, _ = io.WriteString(w, `{"success":true,"hostId":"installed","agentId":"other","commandAgentId":"other","serverVersion":"9.9.9"}`)
		default:
			t.Error("unexpected route")
			w.WriteHeader(500)
		}
	}))
	defer server.Close()

	var id, version string
	client := server.Client()
	client.Transport.(*http.Transport).MaxConnsPerHost = 1
	agent := &Agent{
		agentID: "installed", hostname: "node", stateDir: t.TempDir(),
		cfg:    Config{APIToken: "retained-token", OnServerVersion: func(v string) { version = v }},
		logger: zerolog.Nop(), trimmedPulseURL: server.URL, httpClient: client,
		collector: &mockCollector{writeFileFn: func(_ string, data []byte, _ os.FileMode) error { id = string(data); return nil }},
	}
	report := agentshost.Report{
		Agent:      agentshost.AgentInfo{ID: "installed"},
		Host:       agentshost.HostInfo{Hostname: "node"},
		Metrics:    agentshost.Metrics{CPUUsagePercent: 42},
		SequenceID: "sample", ActivePeers: []agentshost.NetworkPeer{{RemoteIP: strings.Repeat("x", 300*1024)}},
	}
	for range 2 {
		if err := agent.sendReport(context.Background(), report); err != nil {
			t.Fatal(err)
		}
		if id != "installed" || agent.commandIdentity != "" || version != "" {
			t.Fatalf("unexpected v5 acknowledgement id=%q command=%q version=%q", id, agent.commandIdentity, version)
		}
	}
	// Another destination on a different version must never influence the primary.
	observerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentReportEndpoint || r.Header.Get("X-API-Token") != "observer" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("observer inherited primary protocol")
		}
		_, _ = io.WriteString(w, `{"success":true,"agentId":"observer","serverVersion":"9.9.9"}`)
	}))
	defer observerServer.Close()
	observer := &observerReporter{target: ObserverTarget{PulseURL: observerServer.URL, APIToken: "observer"}, httpClient: observerServer.Client()}
	if err := agent.sendReportToDestination(context.Background(), report, observer); err != nil {
		t.Fatal(err)
	}
	if version != "" || id != "installed" {
		t.Fatal("observer changed primary state")
	}

	restored.Store(true)
	for range 2 {
		if err := agent.sendReport(context.Background(), report); err != nil {
			t.Fatal(err)
		}
	}
	if id != "installed" || version != "6.11.0" || missed.Load() != 1 || legacy.Load() != 2 || unified.Load() != 2 || probes.Load() != 3 {
		t.Fatalf("id=%q version=%q 404=%d v5=%d unified=%d probes=%d", id, version, missed.Load(), legacy.Load(), unified.Load(), probes.Load())
	}
}
