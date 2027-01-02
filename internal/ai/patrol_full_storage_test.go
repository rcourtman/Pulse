package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestPatrolRoundReportsAFullDatastoreOnce(t *testing.T) {
	t.Parallel()
	const gib = int64(1) << 30
	now := time.Now()
	for name, tc := range map[string]struct {
		failure string
		health  PatrolRoundState
	}{"full": {"", PatrolRoundOK}, "full and failing": {"input/output error", PatrolRoundAttention}} {
		t.Run(name, func(t *testing.T) {
			registry := unifiedresources.NewRegistry(nil)
			registry.IngestSnapshot(models.StateSnapshot{PBSInstances: []models.PBSInstance{{
				ID: "pbs-main", Name: "main", Host: "https://pbs:8007", Status: "online", LastSeen: now,
				Datastores: []models.PBSDatastore{{Name: "backups", Total: 100 * gib, Used: 96 * gib, Usage: 96, Status: "available", Error: tc.failure}},
			}}})
			ps := NewPatrolService(nil, nil)
			ps.SetUnifiedResourceProvider(&mockUnifiedResourceProvider{getAllFunc: registry.List})
			ps.makeRound(now)
			seen := false
			for _, resource := range ps.LatestRound().Resources {
				for _, check := range resource.Checks {
					switch {
					case resource.Name != "backups":
					case check.ID == PatrolRoundDisk && check.State != PatrolRoundAttention:
						t.Errorf("disk: got %+v", check)
					case check.ID == PatrolRoundHealth:
						seen = true
						if check.State != tc.health || !strings.Contains(check.Summary, tc.failure) || strings.Contains(check.Summary, "full") {
							t.Errorf("health: got %+v", check)
						}
					}
				}
			}
			if !seen {
				t.Fatal("the datastore was not checked")
			}
		})
	}
}

func TestPatrolTriageKeepsTheForecastOfADiskThatIsAlreadyHigh(t *testing.T) {
	t.Parallel()
	level := TriageFlag{ResourceID: "nas", Category: "capacity", Metric: "usage", Severity: "critical", Reason: "Usage at 92% (threshold: 90%)"}
	when := TriageFlag{ResourceID: "nas", Category: "capacity", Metric: "usage", Severity: "watch", Reason: "Usage will be full in 8 days (+1.0%/day)", forecast: true}
	for _, flags := range [][]TriageFlag{{level, when}, {when, level}} {
		got := deduplicateTriageFlags(flags)
		if len(got) != 1 || got[0].Severity != "critical" || got[0].Reason != level.Reason+"; "+when.Reason {
			t.Fatalf("got %+v", got)
		}
	}
}

func TestPatrolTriageSeesAFullFilesystemInALargerGuest(t *testing.T) {
	t.Parallel()
	const gib = int64(1) << 30
	now := time.Now()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{VMs: []models.VM{{
		ID: "pve:pve1:100", VMID: 100, Name: "db", Node: "pve1", Instance: "pve", Status: "running", Type: "qemu", LastSeen: now, LastBackup: now,
		Disk: models.Disk{Total: 520 * gib, Used: 70 * gib, Usage: 13},
		Disks: []models.Disk{
			{Mountpoint: "/", Total: 20 * gib, Used: 19 * gib, Usage: 95},
			{Mountpoint: "/data", Total: 500 * gib, Used: 51 * gib, Usage: 10},
		},
	}}})
	ps := NewPatrolService(nil, nil)
	state := newPatrolRuntimeState(models.StateSnapshot{})
	state.readState = registry
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	if len(triage.Flags) != 1 || !strings.HasPrefix(triage.Flags[0].Reason, "Disk at 95% on / ") {
		t.Fatalf("got %+v", triage.Flags)
	}
	if seed, _ := ps.buildTriageSeedContextState(triage, state, nil, nil); !strings.Contains(seed, "| 13% (/ 95%) |") {
		t.Fatalf("got:\n%s", seed)
	}
}
