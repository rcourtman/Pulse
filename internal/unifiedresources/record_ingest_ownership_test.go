package unifiedresources

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func sharedAvailabilityRecords(now time.Time) []IngestRecord {
	return []IngestRecord{{
		SourceID: "probe-1",
		Resource: Resource{
			Type:     ResourceTypeNetworkEndpoint,
			Name:     "NAS web page",
			Status:   StatusOnline,
			LastSeen: now,
			Availability: &AvailabilityData{
				TargetID: "probe-1",
				Address:  "192.0.2.10",
				Protocol: "http",
			},
		},
	}}
}

func sharedStorageRecords(now time.Time) []IngestRecord {
	return []IngestRecord{{
		SourceID: "pool:tank",
		Resource: Resource{
			Type:     ResourceTypeStorage,
			Name:     "tank",
			Status:   StatusOnline,
			LastSeen: now,
			Incidents: []ResourceIncident{{
				Provider: string(SourceTrueNAS),
				NativeID: "alert-1",
				Code:     "zfs_pool_state",
				Severity: "warning",
				Summary:  "Pool is degraded",
			}},
			Storage: &StorageMeta{
				Type:          "zfs-pool",
				Platform:      "truenas",
				ConsumerCount: 1,
				ConsumerTypes: []string{"vm"},
				TopConsumers:  []StorageConsumerMeta{{ResourceType: ResourceTypeVM, Name: "media"}},
				Risk: &StorageRisk{
					Level:   "warning",
					Reasons: []StorageRiskReason{{Code: "zfs_pool_state", Severity: "warning", Summary: "Pool is degraded"}},
				},
			},
		},
		Identity: ResourceIdentity{Hostnames: []string{"nas"}},
	}}
}

// The TrueNAS and vSphere pollers hand every rebuild the same cached records,
// and readers are still cloning the registry being replaced, so a rebuild must
// not write into what the two share.
func TestIngestRecordsDoesNotWriteIntoSharedRecords(t *testing.T) {
	now := time.Now().UTC()
	records := sharedStorageRecords(now)
	checks := sharedAvailabilityRecords(now)

	live := NewRegistry(nil)
	live.IngestRecords(SourceTrueNAS, records)
	live.IngestRecords(SourceAvailability, checks)
	if !reflect.DeepEqual(records, sharedStorageRecords(now)) {
		t.Fatalf("ingest changed the caller's cached storage: %+v", records[0].Resource.Storage)
	}

	if !reflect.DeepEqual(checks, sharedAvailabilityRecords(now)) {
		t.Fatalf("ingest changed the caller's availability check: %+v", checks[0].Resource.Availability)
	}

	id := live.sourceResourceID(SourceTrueNAS, "pool:tank")
	resource, ok := live.Get(id)
	if !ok || resource.Storage == nil {
		t.Fatalf("storage %q missing from the registry", id)
	}
	if resource.Storage.PostureSummary == "" || resource.Storage.RiskSummary == "" {
		t.Fatalf("registry storage has no summaries: %+v", resource.Storage)
	}

	// Under -race this also catches a shared field no assertion names.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			live.Get(id)
		}
	}()
	for i := 0; i < 50; i++ {
		next := NewRegistry(nil)
		next.IngestRecords(SourceTrueNAS, records)
		next.IngestRecords(SourceAvailability, checks)
	}
	wg.Wait()
}
