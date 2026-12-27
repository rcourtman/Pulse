package ai

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// An alert run takes the type of the resource its alert resolved to and then
// filters the collected state by it. A type the filter spells differently
// ("truenas" for a TrueNAS system the inventory holds as an agent,
// "physical-disk" for "physical_disk") removed the resource again, and the run
// ended "No resources matched requested Patrol scope".
func TestPatrolAlertRunKeepsTheResourceItsTypeCameFrom(t *testing.T) {
	t.Parallel()
	now := time.Now()
	resources := []unifiedresources.Resource{
		{ID: "agent-truenas", Type: unifiedresources.ResourceTypeAgent, Technology: "truenas", Name: "truenas",
			Status: unifiedresources.StatusOffline, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			TrueNAS: &unifiedresources.TrueNASData{}, Agent: &unifiedresources.AgentData{Hostname: "truenas", Platform: "truenas"}},
		{ID: "disk-truenas", Type: unifiedresources.ResourceTypePhysicalDisk, Name: "da0",
			Status: unifiedresources.StatusWarning, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: "/dev/da0", Serial: "TN-1"}},
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestResources(resources)
	for _, resource := range resources {
		alert := models.Alert{ID: resource.ID + "::incident", Type: "offline", Level: "critical", ResourceID: resource.ID, ResourceName: resource.Name, StartTime: now}
		state := newPatrolRuntimeStateWithProviders(models.StateSnapshot{ActiveAlerts: []models.Alert{alert}}, registry, unifiedresources.NewUnifiedAIAdapter(registry))
		for _, scope := range []PatrolScope{
			AlertTriggeredPatrolScope(alert.ID, alert.ResourceID, string(resource.Type), alert.Type),
			AlertClearedPatrolScope(alert.ID, alert.ResourceID, string(resource.Type)),
		} {
			resolved, resolution := resolvePatrolScopeState(state, scope)
			filtered := filterPatrolStateByScopeState(state, resolved)
			if patrolRuntimeCountResources(filtered).total() == 0 || !containsScopeID(resolution.EffectiveResourceIDs, resource.ID) {
				t.Errorf("%s run on %s holds no resource: types=%v effective=%v", scope.Reason, resource.Name, resolved.ResourceTypes, resolution.EffectiveResourceIDs)
			}
		}
	}
}
