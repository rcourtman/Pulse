package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/agentbinding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Rerunning the install command gives the same agent a new token. Everything
// keyed by the host's ID, such as container IDs, schedules and open alerts,
// must survive that and the next Pulse restart. A copy of the agent's IDs must
// not take over a host that still reports.
func TestDockerHostKeepsItsIDWhenItsTokenIsReplaced(t *testing.T) {
	monitor := newTestMonitor(t)
	base := time.Now().UTC()
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: base.Add(-24 * time.Hour)}
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: base}

	for range 3 {
		if host := reportAgent1(t, monitor, oldToken); host.ID != "agent-1" || host.TokenID != oldToken.ID {
			t.Fatalf("the reporting host moved to %q, token %q", host.ID, host.TokenID)
		}
		if host := reportAgent1(t, monitor, newToken); host.ID == "agent-1" {
			t.Fatal("a fresh token took over a host that still reports")
		}
	}

	silenceDockerHost(t, monitor, "agent-1", dockerAgentHealthWindow(30)+time.Second)
	for range 2 {
		if host := reportAgent1(t, monitor, newToken); host.ID != "agent-1" || host.TokenID != newToken.ID {
			t.Fatalf("after the silence: id %q, token %q", host.ID, host.TokenID)
		}
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 {
		t.Fatalf("got %d hosts, want 1", len(hosts))
	}

	if host := reportAgent1(t, newTestMonitor(t), newToken); host.ID != "agent-1" {
		t.Fatalf("after a restart: id %q", host.ID)
	}
}

func reportAgent1(t *testing.T, monitor *Monitor, token *config.APITokenRecord) models.DockerHost {
	t.Helper()
	host, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", time.Now().UTC()), token)
	if err != nil {
		t.Fatal(err)
	}
	return host
}

var installerToken = map[string]string{"install_type": "host", "issued_via": agentbinding.IssuedViaConfig}

// lateReinstall sets up a host whose agent was still reporting well after the
// new token was minted, and gives the reinstalled agent its first report.
func lateReinstall(t *testing.T, newToken *config.APITokenRecord, oldCreated time.Time) (*Monitor, *config.APITokenRecord) {
	t.Helper()
	monitor := newTestMonitor(t)
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: oldCreated}
	now := time.Now().UTC()
	if _, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", now), oldToken); err != nil {
		t.Fatal(err)
	}
	host, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", now), newToken)
	if err != nil {
		t.Fatal(err)
	}
	if host.ID == "agent-1" {
		t.Fatal("a new token took over a host that still reports")
	}
	return monitor, oldToken
}

func silenceDockerHost(t *testing.T, monitor *Monitor, id string, since time.Duration) {
	t.Helper()
	host, ok := monitor.GetDockerHost(id)
	if !ok {
		t.Fatalf("no host %q", id)
	}
	host.LastSeen = time.Now().UTC().Add(-since)
	monitor.state.UpsertDockerHost(host)
}

func TestReinstalledDockerAgentContinuesItsRecordOnceTheOldOneIsSilent(t *testing.T) {
	now := time.Now().UTC()
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}
	monitor, oldToken := lateReinstall(t, newToken, now.Add(-24*time.Hour))
	report := func(token *config.APITokenRecord) models.DockerHost {
		t.Helper()
		return reportAgent1(t, monitor, token)
	}

	window := dockerAgentHealthWindow(30)
	silenceDockerHost(t, monitor, "agent-1", 2*window)
	if host := report(newToken); host.ID == "agent-1" {
		t.Fatal("took over a host that was only briefly silent")
	}

	stale, err := monitor.QueueDockerCheckUpdatesCommand("agent-1")
	if err != nil {
		t.Fatal(err)
	}
	silenceDockerHost(t, monitor, "agent-1", 4*window)
	for range 2 {
		if host := report(newToken); host.ID != "agent-1" || host.TokenID != newToken.ID {
			t.Fatalf("got id %q, token %q", host.ID, host.TokenID)
		}
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].Command != nil {
		t.Fatalf("got %d hosts, command %v", len(hosts), hosts[0].Command)
	}
	if payload, _ := monitor.FetchDockerCommandForHost("agent-1"); payload != nil {
		t.Fatal("the new agent was given the old agent's command")
	}
	if _, ok := monitor.GetDockerCommandStatus(stale.ID); ok {
		t.Fatal("the old command is still indexed")
	}

	// The old agent comes back: it gets its own record and neither moves again,
	// not even when the new agent goes silent.
	returned := report(oldToken)
	if returned.ID == "agent-1" {
		t.Fatal("the old agent took its record back")
	}
	silenceDockerHost(t, monitor, "agent-1", 4*window)
	if host := report(oldToken); host.ID != returned.ID {
		t.Fatalf("the old agent moved from %q to %q", returned.ID, host.ID)
	}
	if host := report(newToken); host.ID != "agent-1" {
		t.Fatalf("the new agent moved to %q", host.ID)
	}
}

func TestSilentDockerHostIsNotTakenOver(t *testing.T) {
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		token      config.APITokenRecord
		oldCreated time.Time
	}{
		"token older than the host's own": {config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-48 * time.Hour), Metadata: installerToken}, now.Add(-24 * time.Hour)},
		"token made by a person":          {config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour)}, now.Add(-24 * time.Hour)},
		"own token's age unknown":         {config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			monitor, _ := lateReinstall(t, &tc.token, tc.oldCreated)
			silenceDockerHost(t, monitor, "agent-1", 4*dockerAgentHealthWindow(30))
			host, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", time.Now().UTC()), &tc.token)
			if err != nil {
				t.Fatal(err)
			}
			if host.ID == "agent-1" {
				t.Fatal("the silent host was taken over")
			}
		})
	}
}

// A cloned VM reports the same agent ID, machine ID and hostname, but its
// network cards are its own.
func TestClonedDockerHostWithFreshTokenDoesNotTakeOver(t *testing.T) {
	monitor := newTestMonitor(t)
	now := time.Now().UTC()
	report := func(mac string, token *config.APITokenRecord) models.DockerHost {
		t.Helper()
		r := supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())
		r.Host.Network = []agentshost.NetworkInterface{{Name: "virbr0", MAC: "52:54:00:00:00:01"}, {Name: "eth0", MAC: mac}}
		host, err := monitor.ApplyDockerReport(r, token)
		if err != nil {
			t.Fatal(err)
		}
		return host
	}
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: now.Add(-24 * time.Hour)}
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now, Metadata: installerToken}
	report("bc:24:11:00:00:01", oldToken)
	// Shortly after its last report the original may only be restarting.
	silenceDockerHost(t, monitor, "agent-1", dockerAgentHealthWindow(30)/2)
	if clone := report("bc:24:11:00:00:02", newToken); clone.ID == "agent-1" {
		t.Fatal("the clone took over the original's record")
	}
	if original, ok := monitor.GetDockerHost("agent-1"); !ok || original.TokenID != oldToken.ID {
		t.Fatal("the clone's report removed the original")
	}
	if original := report("bc:24:11:00:00:01", oldToken); original.ID != "agent-1" {
		t.Fatalf("the original moved to %q", original.ID)
	}

	silenceDockerHost(t, monitor, "agent-1", 4*dockerAgentHealthWindow(30))
	incomplete := false
	status := supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())
	status.InventoryComplete = &incomplete
	for _, r := range []agentsdocker.Report{status, supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())} {
		if host, err := monitor.ApplyDockerReport(r, newToken); err != nil || host.ID == "agent-1" {
			t.Fatalf("a report without network cards took over: %q, %v", host.ID, err)
		}
	}
	report("bc:24:11:00:00:02", newToken)
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].ID == "agent-1" {
		t.Fatalf("a long-silent record with other cards must go: %d hosts", len(hosts))
	}
}

func TestReplacedTokenDoesNotReviveARemovedDockerHost(t *testing.T) {
	now := time.Now().UTC()
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}
	monitor, _ := lateReinstall(t, newToken, now.Add(-24*time.Hour))
	silenceDockerHost(t, monitor, "agent-1", 4*dockerAgentHealthWindow(30))
	monitor.mu.Lock()
	monitor.removedDockerHosts["agent-1"] = now
	monitor.mu.Unlock()
	if _, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", time.Now().UTC()), newToken); err == nil {
		t.Fatal("a removed host was revived")
	}
}

// Reinstalling twice before the first record went silent leaves two earlier
// records. The plain ID is the one to keep.
func TestDockerAgentReinstalledTwiceKeepsThePlainID(t *testing.T) {
	now := time.Now().UTC()
	monitor, _ := lateReinstall(t, &config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}, now.Add(-24*time.Hour))
	third := &config.APITokenRecord{ID: "token-third", CreatedAt: now, Metadata: installerToken}
	silenceDockerHost(t, monitor, "agent-1", 4*dockerAgentHealthWindow(30))
	if host := reportAgent1(t, monitor, third); host.ID == "agent-1" {
		t.Fatal("took over while another record of the agent still reports")
	}
	silenceDockerHost(t, monitor, "agent-1::token-token-new", 2*dockerAgentHealthWindow(30))
	if host := reportAgent1(t, monitor, third); host.ID != "agent-1" {
		t.Fatalf("got id %q", host.ID)
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 {
		t.Fatalf("got %d hosts, want 1", len(hosts))
	}
}

// A stream that an ID refused before the handover must not stay refused, and a
// command under way on the agent's separate record must finish first.
func TestDockerHandoverKeepsReportsAndCommandsFlowing(t *testing.T) {
	now := time.Now().UTC()
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}
	monitor, _ := lateReinstall(t, newToken, now.Add(-24*time.Hour))
	const stream = "11111111-1111-4111-8111-111111111111"
	monitor.hostReportOrders["docker:agent-1"] = hostReportOrder{RetiredStreamIDs: []string{stream}}
	separate := "agent-1::token-token-new"
	command, err := monitor.QueueDockerCheckUpdatesCommand(separate)
	if err != nil {
		t.Fatal(err)
	}
	monitor.FetchDockerCommandForHost(separate)
	// Neither agent was heard for a while, so the silence proves nothing.
	silenceDockerHost(t, monitor, "agent-1", 4*dockerAgentHealthWindow(30))
	silenceDockerHost(t, monitor, separate, 4*dockerAgentHealthWindow(30))
	for range 2 {
		if host := reportAgent1(t, monitor, newToken); host.ID != separate {
			t.Fatalf("moved to %q too early", host.ID)
		}
	}
	if _, _, _, err := monitor.AcknowledgeDockerHostCommandWithToken(command.ID, "agent-1", DockerCommandStatusCompleted, "", newToken.ID); err != nil {
		t.Fatal(err)
	}
	report := supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())
	report.SequenceID = agentshost.FormatReportSequenceID(stream, 1)
	if _, err := monitor.ApplyDockerReport(report, newToken); err != nil {
		t.Fatal(err)
	}
	if host, ok := monitor.GetDockerHost("agent-1"); !ok || host.TokenID != newToken.ID {
		t.Fatalf("the handover was refused: token %q", host.TokenID)
	}
}

// After a restart Pulse lists no hosts, but it still has their report order. An
// agent process that lost the ID to another one before must be heard again.
func TestDockerAgentIsHeardAfterARestartThatRetiredItsStream(t *testing.T) {
	monitor := newTestMonitor(t)
	monitor.hostReportOrders = map[string]hostReportOrder{"docker:agent-1": {StreamID: "old", Sequence: 3, RetiredStreamIDs: []string{"new"}}}
	report := supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())
	report.SequenceID = agentshost.FormatReportSequenceID("new", 9)
	if _, err := monitor.ApplyDockerReport(report, &config.APITokenRecord{ID: "token-new", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, ok := monitor.GetDockerHost("agent-1"); !ok {
		t.Fatal("the report was dropped")
	}
}

// A report still being applied while the handover runs can put the separate
// record back. The agent's next report removes it.
func TestDockerAgentDropsItsLeftoverSeparateRecord(t *testing.T) {
	monitor := newTestMonitor(t)
	token := &config.APITokenRecord{ID: "token-new", CreatedAt: time.Now()}
	leftover := reportAgent1(t, monitor, token)
	plain := leftover
	leftover.ID = "agent-1::token-token-new"
	monitor.state.RemoveDockerHost(plain.ID)
	monitor.state.UpsertDockerHost(leftover) // First, so that it is found first.
	monitor.state.UpsertDockerHost(plain)
	reportAgent1(t, monitor, token)
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].ID != "agent-1" {
		t.Fatalf("got %d hosts", len(hosts))
	}
}

// Pulse restarts during a reinstall: the new agent reports first and gets the
// plain ID, then the old one sends its last report.
func TestDockerRecordOfTheOldAgentGoesAfterARestart(t *testing.T) {
	monitor := newTestMonitor(t)
	now := time.Now().UTC()
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: now.Add(-24 * time.Hour)}
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now, Metadata: installerToken}
	reportAgent1(t, monitor, newToken)
	old := reportAgent1(t, monitor, oldToken)
	reportAgent1(t, monitor, newToken)
	if _, ok := monitor.GetDockerHost(old.ID); !ok {
		t.Fatal("removed an agent that still reports")
	}
	silenceDockerHost(t, monitor, old.ID, 2*dockerAgentHealthWindow(30))
	reportAgent1(t, monitor, newToken)
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].ID != "agent-1" {
		t.Fatalf("got %d hosts", len(hosts))
	}
}

func TestReinstalledDockerHostIsNotCalledOfflineBeforeTheHandover(t *testing.T) {
	now := time.Now().UTC()
	window := dockerAgentHealthWindow(30)
	old := models.DockerHost{ID: "agent-1", AgentID: "agent-1", MachineID: "m", Hostname: "nuc", IntervalSeconds: 30, LastSeen: now.Add(-window - time.Second), TokenCreatedAt: now.Add(-24 * time.Hour)}
	reinstalled := old
	reinstalled.ID, reinstalled.LastSeen, reinstalled.TokenCreatedAt = "agent-1::token-new", now, now.Add(-window)
	hosts := []models.DockerHost{old, reinstalled}
	if !dockerHostAwaitingHandover(old, hosts, now) {
		t.Fatal("a reinstall would raise an offline alert")
	}
	if dockerHostAwaitingHandover(old, hosts[:1], now) || dockerHostAwaitingHandover(old, hosts, now.Add(4*window)) {
		t.Fatal("a real outage would stay hidden")
	}
}
