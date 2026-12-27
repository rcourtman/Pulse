package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// When Pulse loses the Proxmox API or a Docker agent, it keeps the last report
// of everything behind it. None of that says how things are now.
func TestPatrolRoundDoesNotCallOldReportsFine(t *testing.T) {
	look := func(reported time.Time) (*PatrolService, map[string]PatrolRoundResource) {
		t.Helper()
		now := time.Now().UTC()
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestSnapshot(models.StateSnapshot{
			LastUpdate: now,
			Nodes: []models.Node{{
				ID: "home-pve1", Name: "pve1", Instance: "home", Status: "online", ConnectionHealth: "healthy", LastSeen: now,
			}},
			VMs: []models.VM{{
				ID: "home:pve1:100", VMID: 100, Name: "nas", Node: "pve1", Instance: "home", Status: "running", Type: "qemu",
				Disk: models.Disk{Total: 100, Used: 40, Free: 60, Usage: 40}, LastBackup: now.Add(-3 * time.Hour), LastSeen: reported,
			}},
			Storage: []models.Storage{{
				ID: "home-pve1-local", Name: "local", Node: "pve1", Instance: "home", Type: "dir", Status: "available", Enabled: true, Active: true,
				Total: 100, Used: 95, Free: 5, Usage: 95, LastSeen: reported,
			}},
			DockerHosts: []models.DockerHost{{
				ID: "docker-1", AgentID: "docker-1", Hostname: "apps", Status: "online", LastSeen: reported, IntervalSeconds: 30,
				Containers: []models.DockerContainer{{ID: "abc", Name: "immich", State: "running", Status: "Up 3 days", Health: "healthy"}},
			}},
		})
		patrol := NewPatrolService(nil, nil)
		patrol.SetUnifiedResourceProvider(unifiedresources.NewUnifiedAIAdapter(registry))
		patrol.makeRound(now)
		found := make(map[string]PatrolRoundResource)
		for _, looked := range patrol.LatestRound().Resources {
			found[looked.Name] = looked
		}
		return patrol, found
	}
	state := func(looked PatrolRoundResource, id PatrolRoundCheckID) PatrolRoundState {
		t.Helper()
		for _, check := range looked.Checks {
			if check.ID == id {
				return check.State
			}
		}
		t.Fatalf("%s was not checked for %s", looked.Name, id)
		return ""
	}

	_, fresh := look(time.Now().UTC())
	_, old := look(time.Now().UTC().Add(-20 * time.Minute))
	for _, test := range []struct {
		name       string
		check      PatrolRoundCheckID
		fresh, old PatrolRoundState
	}{
		{"nas", PatrolRoundRunning, PatrolRoundOK, PatrolRoundUnknown},
		{"nas", PatrolRoundDisk, PatrolRoundOK, PatrolRoundUnknown},
		{"nas", PatrolRoundBackup, PatrolRoundOK, PatrolRoundOK},
		{"immich", PatrolRoundRunning, PatrolRoundOK, PatrolRoundUnknown},
		{"local", PatrolRoundHealth, PatrolRoundOK, PatrolRoundUnknown},
		// A full disk does not empty itself because Pulse can't look.
		{"local", PatrolRoundDisk, PatrolRoundAttention, PatrolRoundAttention},
		{"pve1", PatrolRoundRunning, PatrolRoundOK, PatrolRoundOK},
	} {
		if got := state(fresh[test.name], test.check); got != test.fresh {
			t.Errorf("%s %s with a fresh report: %s, want %s", test.name, test.check, got, test.fresh)
		}
		if got := state(old[test.name], test.check); got != test.old {
			t.Errorf("%s %s with an old report: %s, want %s", test.name, test.check, got, test.old)
		}
	}
}

// The agent inside a guest still says how it is when the Proxmox API is gone.
func TestPatrolRoundBelievesTheSourceThatStillAnswers(t *testing.T) {
	stale := unifiedresources.SourceStatus{Status: "stale", LastSeen: time.Now().Add(-time.Hour)}
	online := unifiedresources.SourceStatus{Status: "online", LastSeen: time.Now()}
	resource := func(sources map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
		return unifiedresources.Resource{Status: unifiedresources.StatusWarning, SourceStatus: sources}
	}
	quiet := resource(map[unifiedresources.DataSource]unifiedresources.SourceStatus{unifiedresources.SourceProxmox: stale})
	both := resource(map[unifiedresources.DataSource]unifiedresources.SourceStatus{unifiedresources.SourceProxmox: stale, unifiedresources.SourceAgent: online})
	agent := resource(map[unifiedresources.DataSource]unifiedresources.SourceStatus{unifiedresources.SourceAgent: online})
	reachable := quiet
	reachable.Status = unifiedresources.StatusOnline
	for name, test := range map[string]struct {
		resource unifiedresources.Resource
		inside   *unifiedresources.Resource
		want     PatrolRoundState
	}{
		"nothing answers":                  {quiet, nil, PatrolRoundUnknown},
		"its agent is part of it":          {both, nil, PatrolRoundOK},
		"its agent is listed itself":       {quiet, &agent, PatrolRoundOK},
		"that agent is quiet too":          {quiet, &quiet, PatrolRoundUnknown},
		"an availability check reaches it": {reachable, nil, PatrolRoundOK},
	} {
		checks := []PatrolRoundCheck{{ID: PatrolRoundRunning, State: PatrolRoundOK}}
		patrolRoundWithoutNews(test.resource, test.inside, checks)
		if checks[0].State != test.want {
			t.Errorf("%s: %s, want %s", name, checks[0].State, test.want)
		}
	}
}
