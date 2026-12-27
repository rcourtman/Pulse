package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

// restartedMonitor is a new Pulse process on the saved files in dir.
func restartedMonitor(t *testing.T, dir string, tokens ...*config.APITokenRecord) *Monitor {
	t.Helper()
	monitor := newTestMonitor(t)
	monitor.config = &config.Config{}
	for _, token := range tokens {
		monitor.config.APITokens = append(monitor.config.APITokens, *token)
	}
	monitor.startTime = time.Now()
	monitor.removedKubernetesClusters = make(map[string]time.Time)
	monitor.kubernetesTokenBindings = make(map[string]string)
	monitor.dockerReportOrderStore = config.NewDockerReportOrderStore(dir, nil)
	monitor.kubernetesReportOwnerStore = config.NewKubernetesReportOwnerStore(dir, nil)
	return monitor
}

// ageSavedOwner moves the last report of agent-1 back, with another host heard
// until just now, so the silence was not Pulse's.
func ageSavedOwner(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	store := config.NewDockerReportOrderStore(dir, nil)
	saved, ok := store.Get("agent-1")
	if !ok {
		t.Fatal("no saved entry for agent-1")
	}
	saved.LastReceivedAt = time.Now().Add(-age)
	for _, entry := range []config.DockerReportOrderEntry{saved, {HostID: "other", LastReceivedAt: time.Now()}} {
		if err := store.Upsert(entry); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRestartKeepsADockerHostWithItsOwnAgent(t *testing.T) {
	now := time.Now().UTC()
	expired := now.Add(-time.Minute)
	window := dockerAgentHealthWindow(30)
	for name, test := range map[string]struct {
		other   config.APITokenRecord
		age     time.Duration
		change  func(owner *config.APITokenRecord)
		revoked bool
		takes   bool
	}{
		"another agent's older token":        {other: config.APITokenRecord{CreatedAt: now.Add(-48 * time.Hour)}},
		"another agent's undated token":      {},
		"still so after a day":               {other: config.APITokenRecord{CreatedAt: now.Add(-48 * time.Hour)}, age: 24 * time.Hour},
		"a later token, owner heard lately":  {other: config.APITokenRecord{CreatedAt: now.Add(-time.Hour), Metadata: installerToken}},
		"a later token not from the install": {other: config.APITokenRecord{CreatedAt: now.Add(-24 * time.Hour)}, age: 5 * window},
		"reinstalled, old token silent":      {other: config.APITokenRecord{CreatedAt: now.Add(-time.Hour), Metadata: installerToken}, age: 5 * window, takes: true},
		"reinstalled after the last report":  {other: config.APITokenRecord{CreatedAt: now}, age: 2 * window, takes: true},
		"owner's token revoked":              {revoked: true, takes: true},
		"owner's token expired":              {change: func(owner *config.APITokenRecord) { owner.ExpiresAt = &expired }, takes: true},
		"owner silent for good":              {age: unreportedDockerHostRetention + time.Hour, takes: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			owner := &config.APITokenRecord{ID: "token-owner", CreatedAt: now.Add(-36 * time.Hour)}
			other := test.other
			other.ID = "token-other"
			if host := reportAgent1(t, restartedMonitor(t, dir, owner, &other), owner); host.ID != "agent-1" {
				t.Fatalf("owner got %q", host.ID)
			}
			if test.age > 0 {
				ageSavedOwner(t, dir, test.age)
			}
			if test.change != nil {
				test.change(owner)
			}
			tokens := []*config.APITokenRecord{&other, owner}
			if test.revoked {
				tokens = tokens[:1]
			}

			monitor := restartedMonitor(t, dir, tokens...)
			if host := reportAgent1(t, monitor, &other); (host.ID == "agent-1") != test.takes {
				t.Fatalf("the other agent got %q after the restart", host.ID)
			}
			if test.takes {
				return
			}
			for range 2 {
				if host := reportAgent1(t, monitor, owner); host.ID != "agent-1" || host.TokenID != owner.ID {
					t.Fatalf("the owner got %q, token %q", host.ID, host.TokenID)
				}
				if host := reportAgent1(t, monitor, &other); host.ID == "agent-1" {
					t.Fatal("the other agent took the record")
				}
			}
		})
	}
}

// A machine reinstalled just as Pulse restarts gets a separate record at first,
// and its own one back when the old token stays silent.
func TestReinstalledDockerAgentGetsItsRecordBackAfterARestart(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: now.Add(-24 * time.Hour)}
	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}
	reportAgent1(t, restartedMonitor(t, dir, oldToken, newToken), oldToken)

	monitor := restartedMonitor(t, dir, oldToken, newToken)
	if host := reportAgent1(t, monitor, newToken); host.ID == "agent-1" {
		t.Fatal("took over a host that reported a moment ago")
	}
	ageSavedOwner(t, dir, 5*dockerAgentHealthWindow(30))
	monitor.dockerReportOrderStore = config.NewDockerReportOrderStore(dir, nil)
	for range 2 {
		if host := reportAgent1(t, monitor, newToken); host.ID != "agent-1" || host.TokenID != newToken.ID {
			t.Fatalf("got %q, token %q", host.ID, host.TokenID)
		}
	}
	if hosts := monitor.state.GetDockerHosts(); len(hosts) != 1 {
		t.Fatalf("%d hosts, want 1", len(hosts))
	}
}

func TestRemovedDockerHostHasNoSavedOwner(t *testing.T) {
	dir := t.TempDir()
	owner := &config.APITokenRecord{ID: "token-owner"}
	other := &config.APITokenRecord{ID: "token-other"}
	monitor := restartedMonitor(t, dir, owner, other)
	reportAgent1(t, monitor, owner)
	monitor.state.UpsertHost(models.Host{ID: "same-token", TokenID: owner.ID}) // keeps the token from being revoked
	if _, err := monitor.RemoveDockerHost("agent-1"); err != nil {
		t.Fatal(err)
	}
	if err := monitor.AllowDockerHostReenroll("agent-1"); err != nil {
		t.Fatal(err)
	}
	if host := reportAgent1(t, monitor, other); host.ID != "agent-1" {
		t.Fatalf("the replacement got %q", host.ID)
	}
}

func TestRestartKeepsAKubernetesClusterWithItsOwnAgent(t *testing.T) {
	dir := t.TempDir()
	owner := &config.APITokenRecord{ID: "token-owner"}
	other := &config.APITokenRecord{ID: "token-other"}
	report := func(monitor *Monitor, agentID string, token *config.APITokenRecord) string {
		t.Helper()
		cluster, err := monitor.ApplyKubernetesReport(agentsk8s.Report{
			Agent:   agentsk8s.AgentInfo{ID: agentID, IntervalSeconds: 30},
			Cluster: agentsk8s.ClusterInfo{ID: "cluster-1", Name: "prod"},
		}, token)
		if err != nil {
			t.Fatal(err)
		}
		return cluster.ID
	}
	report(restartedMonitor(t, dir, owner, other), "prod", owner)

	monitor := restartedMonitor(t, dir, owner, other)
	own := report(monitor, "laptop", other)
	if own == "cluster-1" {
		t.Fatal("another agent took the cluster after a restart")
	}
	if got := report(monitor, "prod", owner); got != "cluster-1" {
		t.Fatalf("the owner got %q", got)
	}
	if got := report(monitor, "laptop", other); got != own {
		t.Fatalf("the other agent moved from %q to %q", own, got)
	}

	if got := report(restartedMonitor(t, dir, other), "laptop", other); got != "cluster-1" {
		t.Fatalf("with the owner's token revoked the other agent got %q", got)
	}

	// A Docker host may choose the cluster's ID. It does not own the cluster.
	store := config.NewDockerReportOrderStore(dir, nil)
	entry := config.DockerReportOrderEntry{HostID: "cluster-2", LastReceivedAt: time.Now()}
	entry.SetOwner(owner)
	if err := store.Upsert(entry); err != nil {
		t.Fatal(err)
	}
	if restartedMonitor(t, dir, owner).savedOwnerKeepsRecord(config.NewKubernetesReportOwnerStore(dir, nil), "cluster-2", other, nil, time.Now()) {
		t.Fatal("a Docker host owns a cluster")
	}
}

// Pulse being down is not the owner being silent, however new the other token.
func TestPulseDowntimeDoesNotMoveADockerHost(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	owner := &config.APITokenRecord{ID: "token-owner", CreatedAt: now.Add(-24 * time.Hour)}
	other := &config.APITokenRecord{ID: "token-other", CreatedAt: now.Add(-6 * time.Minute), Metadata: installerToken}
	reportAgent1(t, restartedMonitor(t, dir, owner, other), owner)
	store := config.NewDockerReportOrderStore(dir, nil)
	saved, _ := store.Get("agent-1")
	saved.LastReceivedAt = now.Add(-5 * time.Minute) // the last thing Pulse heard at all
	if err := store.Upsert(saved); err != nil {
		t.Fatal(err)
	}
	if host := reportAgent1(t, restartedMonitor(t, dir, owner, other), other); host.ID == "agent-1" {
		t.Fatal("the other agent took the record because Pulse was down")
	}
}

func TestClonedDockerHostDoesNotTakeTheRecordAfterARestart(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	owner := &config.APITokenRecord{ID: "token-owner", CreatedAt: now.Add(-24 * time.Hour)}
	clone := &config.APITokenRecord{ID: "token-clone", CreatedAt: now.Add(-time.Hour), Metadata: installerToken}
	report := func(monitor *Monitor, token *config.APITokenRecord, mac string) string {
		t.Helper()
		r := supersedeTestReport("agent-1", "6.1.0", time.Now().UTC())
		if mac != "" {
			r.Host.Network = []agentshost.NetworkInterface{{Name: "eth0", MAC: mac}}
		}
		host, err := monitor.ApplyDockerReport(r, token)
		if err != nil {
			t.Fatal(err)
		}
		return host.ID
	}
	report(restartedMonitor(t, dir, owner, clone), owner, "aa:aa:aa:aa:aa:01")
	ageSavedOwner(t, dir, 5*dockerAgentHealthWindow(30))
	monitor := restartedMonitor(t, dir, owner, clone)
	for _, mac := range []string{"", "aa:aa:aa:aa:aa:02", "aa:aa:aa:aa:aa:02"} {
		if id := report(monitor, clone, mac); id == "agent-1" {
			t.Fatal("the clone took the record")
		}
	}
	if id := report(monitor, owner, "aa:aa:aa:aa:aa:01"); id != "agent-1" {
		t.Fatalf("the owner got %q", id)
	}
}
