package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/agenttokens"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestConnectionsHandleListIncludesContinuityBackedHostAgents(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir}
	now := time.Now().UTC()

	seedMonitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New seed monitor: %v", err)
	}
	t.Cleanup(seedMonitor.Stop)

	seedHost, err := seedMonitor.ApplyHostReport(agentshost.Report{
		Agent: agentshost.AgentInfo{
			ID:              "agent-1",
			Version:         "6.0.0-rc.1",
			IntervalSeconds: 30,
		},
		Host: agentshost.HostInfo{
			ID:        "machine-1",
			MachineID: "machine-1",
			Hostname:  "host-1.local",
			Platform:  "linux",
		},
		Timestamp: now,
	}, &config.APITokenRecord{ID: "token-1", Name: "Token One"})
	if err != nil {
		t.Fatalf("ApplyHostReport seed continuity: %v", err)
	}

	reloadedMonitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New reloaded monitor: %v", err)
	}
	t.Cleanup(reloadedMonitor.Stop)

	handler := NewConnectionsHandlers(
		func(context.Context) *config.Config { return cfg },
		func(context.Context) *config.ConfigPersistence { return nil },
		func(context.Context) *monitoring.Monitor { return reloadedMonitor },
	)

	req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp ConnectionsListResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode connections response: %v", err)
	}
	if len(resp.Connections) != 1 {
		t.Fatalf("expected 1 continuity-backed connection, got %d", len(resp.Connections))
	}

	conn := resp.Connections[0]
	if conn.ID != "agent:machine-1" {
		t.Fatalf("connection id = %q, want %q", conn.ID, "agent:machine-1")
	}
	if conn.Type != ConnectionTypeAgent {
		t.Fatalf("connection type = %q, want %q", conn.Type, ConnectionTypeAgent)
	}
	if conn.Name != "host-1.local" || conn.Address != "host-1.local" {
		t.Fatalf("unexpected continuity-backed connection identity: name=%q address=%q", conn.Name, conn.Address)
	}
	if conn.State != ConnectionStatePending || conn.StateReason != "Waiting for first report after server restart" {
		t.Fatalf("restarted connection = %q (%q), want pending first report", conn.State, conn.StateReason)
	}
	if conn.Source != ConnectionSourceAgent {
		t.Fatalf("connection source = %q, want %q", conn.Source, ConnectionSourceAgent)
	}
	if conn.LastSeen == nil || !conn.LastSeen.Equal(seedHost.LastSeen) {
		t.Fatalf("expected continuity-backed connection to preserve lastSeen %s, got %#v", seedHost.LastSeen, conn.LastSeen)
	}
}

func TestConnectionsLedgerSeparatesTelemetryHealthFromCommandAdmission(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir}
	now := time.Now().UTC()
	monitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(monitor.Stop)

	for _, report := range []agentshost.Report{
		{
			Agent:     agentshost.AgentInfo{ID: "agent-enabled", Version: "6.1.1", IntervalSeconds: 30, CommandsEnabled: true},
			Host:      agentshost.HostInfo{ID: "machine-enabled", MachineID: "machine-enabled", Hostname: "docker-host", Platform: "linux"},
			Timestamp: now,
		},
		{
			Agent:     agentshost.AgentInfo{ID: "agent-disabled", Version: "6.1.1", IntervalSeconds: 30, CommandsEnabled: false},
			Host:      agentshost.HostInfo{ID: "machine-disabled", MachineID: "machine-disabled", Hostname: "policy-disabled", Platform: "linux"},
			Timestamp: now,
		},
	} {
		tokenID := "token-enabled"
		if report.Agent.ID == "agent-disabled" {
			tokenID = "token-disabled"
		}
		if _, err := monitor.ApplyHostReport(report, &config.APITokenRecord{ID: tokenID, Name: tokenID}); err != nil {
			t.Fatalf("ApplyHostReport(%s): %v", report.Agent.ID, err)
		}
	}

	handler := NewConnectionsHandlers(
		func(context.Context) *config.Config { return cfg },
		func(context.Context) *config.ConfigPersistence { return nil },
		func(context.Context) *monitoring.Monitor { return monitor },
	)
	handler.SetAgentCommandSessionProvider(func(_, tokenID, _ string) bool {
		return tokenID == "token-connected"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var response ConnectionsListResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	byID := make(map[string]Connection, len(response.Connections))
	for _, connection := range response.Connections {
		byID[connection.ID] = connection
	}

	enabled := byID["agent:machine-enabled"]
	if enabled.State != ConnectionStateActive || enabled.Fleet.AdapterHealth != fleetStateHealthy {
		t.Fatalf("telemetry health changed when command channel was absent: %+v", enabled.Fleet)
	}
	if enabled.Fleet.RemoteControl != fleetStateDisconnected ||
		enabled.Fleet.CommandPolicy == nil ||
		enabled.Fleet.CommandPolicy.Status != fleetStateBlocked {
		t.Fatalf("enabled report without admitted socket must be disconnected/blocked: %+v", enabled.Fleet)
	}

	disabled := byID["agent:machine-disabled"]
	if disabled.Fleet.RemoteControl != fleetStateDisabled ||
		disabled.Fleet.CommandPolicy == nil ||
		disabled.Fleet.CommandPolicy.Status != fleetStateDisabled {
		t.Fatalf("disabled command policy must not be misreported as a transport failure: %+v", disabled.Fleet)
	}
}

func TestConnectionsLedgerExplainsCommandBindingAfterUpgrade(t *testing.T) {
	now := time.Now().UTC()
	cfg := &config.Config{DataPath: t.TempDir()}
	monitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(monitor.Stop)

	current := config.APITokenRecord{
		ID: "reporting-private-id", Name: "reporting-private-name", OrgID: "default",
		Scopes: []string{config.ScopeAgentExec},
		Metadata: map[string]string{
			"bound_agent_id": "machine", agenttokens.RuntimeRoleMetadataKey: agenttokens.CredentialKindLegacyFullTrust,
		},
	}
	other := config.APITokenRecord{
		ID: "previous-private-id", Name: "previous-private-name", OrgID: "default",
		Scopes:   []string{config.ScopeAgentExec},
		Metadata: map[string]string{"bound_agent_id": "machine"},
	}
	report := agentshost.Report{
		Agent:     agentshost.AgentInfo{ID: "machine", Version: "6.11.0", IntervalSeconds: 30, CommandsEnabled: true},
		Host:      agentshost.HostInfo{ID: "machine", MachineID: "machine", Hostname: "docker-host", Platform: "linux"},
		Timestamp: now,
	}
	if _, err := monitor.ApplyHostReport(report, &current); err != nil {
		t.Fatal(err)
	}
	handler := NewConnectionsHandlers(
		func(context.Context) *config.Config { return cfg },
		func(context.Context) *config.ConfigPersistence { return nil },
		func(context.Context) *monitoring.Monitor { return monitor },
	)
	connected := false
	handler.SetAgentCommandSessionProvider(func(_, tokenID, agentID string) bool {
		return connected && tokenID == current.ID && agentID == "machine"
	})

	check := func(t *testing.T, wantAdvice bool, tokens ...config.APITokenRecord) {
		t.Helper()
		config.Mu.Lock()
		cfg.APITokens = tokens
		config.Mu.Unlock()
		rec := httptest.NewRecorder()
		handler.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/connections", nil))
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "private-") {
			t.Fatalf("unexpected status %d or token details in connection response", rec.Code)
		}
		var result ConnectionsListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Connections) != 1 || result.Connections[0].State != ConnectionStateActive {
			t.Fatal("expected one reporting agent")
		}
		fleet := result.Connections[0].Fleet
		if fleet.CommandPolicy == nil || (fleet.RemoteControl == fleetStateEnabled) != connected {
			t.Fatalf("unexpected command state: %+v", fleet)
		}
		reason := fleet.CommandPolicy.Reason
		if strings.Contains(reason, "Settings > Security > API Access") != wantAdvice {
			t.Fatalf("binding advice = %q, want recovery guidance %t", reason, wantAdvice)
		}
	}
	check(t, true, other, current)
	check(t, true, current, other)
	connected = true
	check(t, false, current, other)
	connected = false
	check(t, false, current)
	check(t, false, other)
	check(t, false, current, current)
	check(t, false)
	expired := now.Add(-time.Hour)
	for _, test := range []struct {
		name string
		edit func(*config.APITokenRecord)
	}{
		{"expired", func(r *config.APITokenRecord) { r.ExpiresAt = &expired }},
		{"unbound", func(r *config.APITokenRecord) { delete(r.Metadata, "bound_agent_id") }},
		{"different agent", func(r *config.APITokenRecord) { r.Metadata["bound_agent_id"] = "another" }},
		{"different organization", func(r *config.APITokenRecord) { r.OrgID = "tenant" }},
		{"multiple organizations", func(r *config.APITokenRecord) { r.OrgIDs = []string{"default", "tenant"} }},
		{"report only", func(r *config.APITokenRecord) { r.Scopes = []string{"agent:report"} }},
		{"collector", func(r *config.APITokenRecord) {
			r.Metadata[agenttokens.RuntimeRoleMetadataKey] = agenttokens.CredentialKindMonitoringCollector
		}},
		{"pending runner", func(r *config.APITokenRecord) {
			r.Metadata[agenttokens.RuntimeRoleMetadataKey] = agenttokens.CredentialKindActionRunner
			r.Metadata[agenttokens.ActionRunnerActivationPendingMetadataKey] = "true"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, b := current.Clone(), other.Clone()
			test.edit(&a)
			test.edit(&b)
			check(t, false, a, other)
			check(t, false, current, b)
		})
	}
	report.Agent.CommandsEnabled = false
	report.Timestamp = time.Now().UTC()
	if _, err := monitor.ApplyHostReport(report, &current); err != nil {
		t.Fatal(err)
	}
	check(t, false, current, other)
}

func TestConnectionsHandleListUsesTrueNASPollerRuntimeSummary(t *testing.T) {
	f := newTrueNASPollEvidenceFixture(t)
	persistence, connection, poller := f.persistence, f.connection, f.poller
	poller.Start(context.Background())
	waitForTrueNASPollEvidence(t, f, func(s monitoring.TrueNASConnectionSummary) bool { return s.Poll.LastSuccessAt != nil })
	poller.Stop()
	successAt := *f.summary().Poll.LastSuccessAt

	handler := NewConnectionsHandlers(
		func(context.Context) *config.Config { return nil },
		func(context.Context) *config.ConfigPersistence { return persistence },
		func(context.Context) *monitoring.Monitor { return nil },
	)
	handler.SetPlatformPollers(
		func(context.Context) *monitoring.TrueNASPoller { return poller },
		nil,
	)

	req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	rec := httptest.NewRecorder()
	handler.HandleList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp ConnectionsListResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode connections response: %v", err)
	}

	var tn *Connection
	for i := range resp.Connections {
		if resp.Connections[i].ID == "truenas:"+connection.ID {
			tn = &resp.Connections[i]
			break
		}
	}
	if tn == nil {
		t.Fatalf("expected TrueNAS connection, got %+v", resp.Connections)
	}
	if tn.State != ConnectionStateActive {
		t.Fatalf("state = %q, want active", tn.State)
	}
	if tn.LastSeen == nil || !tn.LastSeen.Equal(successAt) {
		t.Fatalf("lastSeen = %+v, want %s", tn.LastSeen, successAt)
	}
	if tn.Fleet.CredentialStatus != fleetStateVerified ||
		tn.Fleet.CredentialHealth == nil ||
		tn.Fleet.CredentialHealth.Status != fleetStateVerified {
		t.Fatalf("credential governance = %+v", tn.Fleet)
	}
}
