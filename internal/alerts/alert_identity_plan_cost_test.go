package alerts

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func alertIdentityPlanFixture(guests int) []unifiedresources.Resource {
	resources := make([]unifiedresources.Resource, 0, guests+guests/10)
	for i := range guests {
		resources = append(resources, unifiedresources.Resource{
			ID:   fmt.Sprintf("vm-%016x", i),
			Type: unifiedresources.ResourceTypeVM,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "cluster-a", NodeName: "node-1", VMID: 100 + i,
			},
		})
	}
	for i := range guests / 10 {
		id := fmt.Sprintf("datastore-%d", i)
		resources = append(resources, unifiedresources.Resource{
			ID:   fmt.Sprintf("storage-%016x", i),
			Type: unifiedresources.ResourceTypeStorage,
			MetricsTarget: &unifiedresources.MetricsTarget{
				ResourceType: "storage", ResourceID: id,
			},
			Storage: &unifiedresources.StorageMeta{AliasIDs: []string{"cluster-a-node-1-" + id}},
		})
	}
	return resources
}

func TestPlanAlertIdentityMigrationWithoutOverrides(t *testing.T) {
	resources := alertIdentityPlanFixture(2000)
	for _, tt := range []struct {
		name      string
		overrides map[string]ThresholdConfig
	}{
		{name: "unset"},
		{name: "empty", overrides: map[string]ThresholdConfig{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := AlertConfig{Overrides: tt.overrides}
			plan := PlanAlertIdentityMigration(config, resources)
			if !plan.Changed() || plan.FromVersion != 0 || plan.ToVersion != CurrentAlertIdentitySchemaVersion ||
				len(plan.AddedOverrideKeys)+len(plan.RemovedOverrideKeys)+len(plan.Deferred) != 0 {
				t.Fatalf("expected only a version upgrade, got %+v", plan)
			}
			if !ApplyAlertIdentityMigration(&config, plan) ||
				config.IdentitySchemaVersion != CurrentAlertIdentitySchemaVersion ||
				!reflect.DeepEqual(config.Overrides, tt.overrides) {
				t.Fatalf("version-only upgrade did not preserve the override map's shape: %+v", config)
			}

			// On subsequent refreshes, work with no keys to migrate should not
			// allocate alias indexes proportional to the number of resources.
			empty := testing.AllocsPerRun(5, func() {
				plan = PlanAlertIdentityMigration(config, nil)
			})
			large := testing.AllocsPerRun(5, func() {
				plan = PlanAlertIdentityMigration(config, resources)
			})
			t.Logf("allocations: no resources %.0f; %d resources %.0f", empty, len(resources), large)
			if plan.Changed() || large > empty+4 {
				t.Fatalf("current schema and no overrides should not index the estate: changed=%t, allocations %.0f vs %.0f", plan.Changed(), large, empty)
			}
		})
	}
}

func TestPlanAlertIdentityMigrationRetriesAtCurrentSchema(t *testing.T) {
	t.Parallel()
	config := AlertConfig{Overrides: map[string]ThresholdConfig{
		"cluster-a-node-1-100": {Disabled: true},
	}}
	if plan := PlanAlertIdentityMigration(config, nil); !ApplyAlertIdentityMigration(&config, plan) ||
		config.IdentitySchemaVersion != CurrentAlertIdentitySchemaVersion || !config.Overrides["cluster-a-node-1-100"].Disabled {
		t.Fatalf("schema upgrade did not retain the override for the unseen VM: %+v", config)
	}
	plan := PlanAlertIdentityMigration(config, alertIdentityPlanFixture(1))
	if !ApplyAlertIdentityMigration(&config, plan) ||
		len(config.Overrides) != 1 || !config.Overrides["guest:cluster-a:100"].Disabled {
		t.Fatalf("the legacy override did not migrate when its VM appeared: %+v", config)
	}
}

func BenchmarkPlanAlertIdentityMigrationWithoutOverrides(b *testing.B) {
	for _, guests := range []int{100, 4000} {
		resources := alertIdentityPlanFixture(guests)
		b.Run(fmt.Sprintf("resources-%d", len(resources)), func(b *testing.B) {
			config := AlertConfig{IdentitySchemaVersion: CurrentAlertIdentitySchemaVersion}
			b.ReportAllocs()
			for b.Loop() {
				PlanAlertIdentityMigration(config, resources)
			}
		})
	}
}
