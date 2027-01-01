package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
)

func TestReportingRuntimeSnapshotUsesMonitorUnifiedResources(t *testing.T) {
	total := int64(1000)
	used := int64(250)

	state := models.NewState()
	state.Nodes = []models.Node{{ID: "node-1", Name: "node-a"}}

	monitor := newReportingMonitorForTest(t, state, []unifiedresources.Resource{
		{
			ID:         "storage-1",
			Type:       unifiedresources.ResourceTypeStorage,
			Name:       "tank",
			Status:     unifiedresources.StatusOnline,
			ParentName: "node-a",
			Identity: unifiedresources.ResourceIdentity{
				Hostnames: []string{"node-a"},
			},
			Metrics: &unifiedresources.ResourceMetrics{
				Disk: &unifiedresources.MetricValue{
					Total: &total,
					Used:  &used,
				},
			},
			Storage: &unifiedresources.StorageMeta{
				Type:    "zfs",
				Content: "images",
			},
		},
		{
			ID:         "disk-1",
			Type:       unifiedresources.ResourceTypePhysicalDisk,
			Name:       "sda",
			ParentName: "node-a",
			Identity: unifiedresources.ResourceIdentity{
				Hostnames: []string{"node-a"},
			},
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
				DevPath:     "/dev/sda",
				Model:       "Seagate",
				Serial:      "SER123",
				DiskType:    "hdd",
				SizeBytes:   1000,
				Health:      "PASSED",
				Temperature: 31,
				Wearout:     2,
			},
		},
	})

	handlers := NewReportingHandlers(newReportingMTMForTest(t, monitor), nil)
	snapshot, ok := handlers.getRuntimeStateSnapshot(context.Background(), "default")
	if !ok {
		t.Fatal("expected runtime snapshot to be available")
	}
	if len(snapshot.Storage) != 1 {
		t.Fatalf("expected 1 storage snapshot, got %d", len(snapshot.Storage))
	}
	if len(snapshot.Disks) != 1 {
		t.Fatalf("expected 1 disk snapshot, got %d", len(snapshot.Disks))
	}

	storage := snapshot.Storage[0]
	if storage.Name != "tank" || storage.Node != "node-a" || storage.Type != "zfs" {
		t.Fatalf("unexpected storage snapshot: %#v", storage)
	}
	if storage.Total != 1000 || storage.Used != 250 || storage.Available != 750 || storage.UsagePerc != 25 {
		t.Fatalf("unexpected storage metrics: %#v", storage)
	}

	disk := snapshot.Disks[0]
	if disk.Node != "node-a" || disk.Device != "/dev/sda" || disk.Serial != "SER123" {
		t.Fatalf("unexpected disk snapshot: %#v", disk)
	}
}

func TestReportingGenerateReportEnrichesNodeFromMonitorUnifiedResources(t *testing.T) {
	engine := &stubReportingEngine{data: []byte("report"), contentType: "application/pdf"}
	original := reporting.GetEngine()
	reporting.SetEngine(engine)
	t.Cleanup(func() { reporting.SetEngine(original) })

	total := int64(2048)
	used := int64(1024)

	state := models.NewState()
	state.Nodes = []models.Node{{ID: "node-1", Name: "node-a", Status: "online"}}

	monitor := newReportingMonitorForTest(t, state, []unifiedresources.Resource{
		{
			ID:         "storage-1",
			Type:       unifiedresources.ResourceTypeStorage,
			Name:       "pool-a",
			Status:     unifiedresources.StatusOnline,
			ParentName: "node-a",
			Identity: unifiedresources.ResourceIdentity{
				Hostnames: []string{"node-a"},
			},
			Metrics: &unifiedresources.ResourceMetrics{
				Disk: &unifiedresources.MetricValue{
					Total: &total,
					Used:  &used,
				},
			},
		},
		{
			ID:         "disk-1",
			Type:       unifiedresources.ResourceTypePhysicalDisk,
			Name:       "nvme0n1",
			ParentName: "node-a",
			Identity: unifiedresources.ResourceIdentity{
				Hostnames: []string{"node-a"},
			},
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
				DevPath:   "/dev/nvme0n1",
				DiskType:  "nvme",
				SizeBytes: 2048,
				Health:    "PASSED",
			},
		},
	})

	handler := NewReportingHandlers(newReportingMTMForTest(t, monitor), nil)
	req := httptest.NewRequest(http.MethodGet, "/api/reporting?format=pdf&resourceType=node&resourceId=node-1", nil)
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "default"))
	rr := httptest.NewRecorder()

	handler.HandleGenerateReport(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rr.Code)
	}
	if len(engine.lastReq.Storage) != 1 {
		t.Fatalf("expected node report storage enrichment, got %#v", engine.lastReq.Storage)
	}
	if len(engine.lastReq.Disks) != 1 {
		t.Fatalf("expected node report disk enrichment, got %#v", engine.lastReq.Disks)
	}
}

func TestReportingRuntimeSnapshotNormalizesEmptyCollections(t *testing.T) {
	state := models.NewState()
	monitor := newReportingMonitorForTest(t, state, nil)

	handlers := NewReportingHandlers(newReportingMTMForTest(t, monitor), nil)
	snapshot, ok := handlers.getRuntimeStateSnapshot(context.Background(), "default")
	if !ok {
		t.Fatal("expected runtime snapshot to be available")
	}
	if snapshot.Nodes == nil {
		t.Fatal("expected nodes slice to be normalized")
	}
	if snapshot.VMs == nil {
		t.Fatal("expected VMs slice to be normalized")
	}
	if snapshot.Containers == nil {
		t.Fatal("expected containers slice to be normalized")
	}
	if snapshot.ActiveAlerts == nil {
		t.Fatal("expected active alerts slice to be normalized")
	}
	if snapshot.ResolvedAlerts == nil {
		t.Fatal("expected resolved alerts slice to be normalized")
	}
	if snapshot.Storage == nil {
		t.Fatal("expected storage slice to be normalized")
	}
	if snapshot.Disks == nil {
		t.Fatal("expected disks slice to be normalized")
	}
	if snapshot.LegacyBackups == nil {
		t.Fatal("expected legacy backups slice to be normalized")
	}
}

func TestReportingEnrichmentSnapshotNormalizesEmptyCollections(t *testing.T) {
	state := models.NewState()
	monitor := newReportingMonitorForTest(t, state, nil)

	handlers := NewReportingHandlers(newReportingMTMForTest(t, monitor), nil)
	snapshot, ok := handlers.getReportingEnrichmentSnapshot(context.Background(), "default")
	if !ok {
		t.Fatal("expected enrichment snapshot to be available")
	}
	if snapshot.Nodes == nil {
		t.Fatal("expected nodes slice to be normalized")
	}
	if snapshot.VMs == nil {
		t.Fatal("expected VMs slice to be normalized")
	}
	if snapshot.Containers == nil {
		t.Fatal("expected containers slice to be normalized")
	}
	if snapshot.ActiveAlerts == nil {
		t.Fatal("expected active alerts slice to be normalized")
	}
	if snapshot.RecentlyResolved == nil {
		t.Fatal("expected recently resolved slice to be normalized")
	}
	if snapshot.LegacyBackups.StorageBackups == nil {
		t.Fatal("expected legacy backup storage snapshots to be normalized")
	}
	if snapshot.Resources == nil {
		t.Fatal("expected resources slice to be normalized")
	}
}

type reportingFixtureRecords []unifiedresources.IngestRecord

func (records reportingFixtureRecords) SupplementalRecords(*monitoring.Monitor, string) []unifiedresources.IngestRecord {
	return records
}

func newReportingMonitorForTest(t *testing.T, state *models.State, resources []unifiedresources.Resource) *monitoring.Monitor {
	t.Helper()

	registry := unifiedresources.NewRegistry(nil)
	records := make([]unifiedresources.IngestRecord, 0, len(resources))
	for i, resource := range resources {
		sourceID := resource.ID
		if sourceID == "" {
			sourceID = "resource"
		}
		records = append(records, unifiedresources.IngestRecord{
			SourceID: sourceID + "-" + string(rune('a'+i)),
			Resource: resource,
			Identity: resource.Identity,
		})
	}
	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", state)
	// Use the real provider boundary so read-driven publications retain these
	// supplemental fixtures as well as live snapshot resources.
	monitor.SetResourceStoreAndProviders(unifiedresources.NewMonitorAdapter(registry),
		map[unifiedresources.DataSource]monitoring.MonitorSupplementalRecordsProvider{
			unifiedresources.SourceTrueNAS: reportingFixtureRecords(records),
		})
	return monitor
}

func newReportingMTMForTest(t *testing.T, monitor *monitoring.Monitor) *monitoring.MultiTenantMonitor {
	t.Helper()

	mtm := monitoring.NewMultiTenantMonitor(&config.Config{}, nil, nil)
	setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{
		"default": monitor,
	})
	return mtm
}

// newReportingHandlersWithInventoryForTest returns handlers whose orgID
// organization holds nodes with the given IDs, so report requests for them
// pass the check that a reported resource belongs to the requesting
// organization.
func newReportingHandlersWithInventoryForTest(t *testing.T, orgID string, resourceIDs ...string) *ReportingHandlers {
	t.Helper()

	state := models.NewState()
	for _, id := range resourceIDs {
		state.Nodes = append(state.Nodes, models.Node{ID: id, Name: id})
	}
	mtm := monitoring.NewMultiTenantMonitor(&config.Config{}, nil, nil)
	setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{
		orgID: newReportingMonitorForTest(t, state, nil),
	})
	return NewReportingHandlers(mtm, nil)
}

// A PBS datastore can hold blocks back for root, which PBS counts in the total
// but not in what is available.
func TestReportsShowPBSAvailableSpaceForDatastores(t *testing.T) {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{PBSInstances: []models.PBSInstance{{
		ID: "pbs-1", Name: "pbs", Status: "online", LastSeen: time.Now(),
		Datastores: []models.PBSDatastore{{Name: "tank", Status: "available", Total: 1000, Used: 760, Free: 190, Usage: 80}},
	}}})
	resources := registry.List()
	handler := NewReportingHandlers(newReportingMTMForTest(t, newReportingMonitorForTest(t, models.NewState(), resources)), nil)
	snapshot, ok := handler.getRuntimeStateSnapshot(context.Background(), "default")
	if !ok {
		t.Fatal("no report snapshot")
	}
	if len(snapshot.Storage) != 1 || snapshot.Storage[0].Available != 190 || snapshot.Storage[0].UsagePerc != 80 {
		t.Errorf("node report storage = %+v, want 190 available and 80%%", snapshot.Storage)
	}
	for _, resource := range resources {
		if resource.Type != unifiedresources.ResourceTypeStorage {
			continue
		}
		if got := reportStorageInfo(resource); got.Available != 190 || got.UsagePerc != 80 {
			t.Errorf("storage report = %+v, want 190 available and 80%%", got)
		}
	}
}
