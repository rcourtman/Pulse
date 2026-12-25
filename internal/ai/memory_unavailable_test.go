package ai

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A guest whose hypervisor gives only its memory size cannot be watched for
// memory use, so Patrol must say so when asked and not accept the request.
func TestPatrolMemoryWatchNeedsAReading(t *testing.T) {
	total := int64(4 << 30)
	vm := unifiedresources.Resource{Type: unifiedresources.ResourceTypeVM, Metrics: &unifiedresources.ResourceMetrics{
		Memory: &unifiedresources.MetricValue{Total: &total, Observation: models.MemoryObservation{State: "unavailable"}},
	}}
	spec := PatrolWatchSpec{Kind: PatrolWatchMemory}
	if gap := patrolWatchGap(vm, spec); gap == "" {
		t.Fatal("a VM without a memory reading was accepted for a memory watch")
	}
	vm.Metrics.Memory.Observation.State = ""
	vm.Metrics.Memory.Percent = 25
	if gap := patrolWatchGap(vm, spec); gap != "" {
		t.Fatalf("a VM with a memory reading was refused: %s", gap)
	}
}
