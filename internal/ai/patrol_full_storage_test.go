package ai

import (
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"strings"
	"testing"
	"time"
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
