package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func toolText(t *testing.T, executor *PulseToolExecutor, name string, args map[string]interface{}) string {
	t.Helper()
	result, err := executor.ExecuteTool(context.Background(), name, args)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("%s %v failed: %s", name, args, result.Content[0].Text)
	}
	return result.Content[0].Text
}

type connectionListingState struct {
	snapshotProviderStub
	connections []alerts.ConnectionSnapshot
}

func (s connectionListingState) PlatformConnections() []alerts.ConnectionSnapshot {
	return s.connections
}

func TestConnectionHealthIncludesUnreachableTrueNAS(t *testing.T) {
	state := connectionListingState{
		snapshotProviderStub: snapshotProviderStub{snap: models.StateSnapshot{ConnectionHealth: map[string]bool{"lab": true}}},
		connections: []alerts.ConnectionSnapshot{
			{Name: "lab", Type: alerts.ConnectionTypePVE, State: alerts.ConnectionStateActive, Enabled: true},
			{Name: "homenas", Type: alerts.ConnectionTypeTrueNAS, State: alerts.ConnectionStateUnreachable, Enabled: true},
			{Name: "vcenter", Type: alerts.ConnectionTypeVMware, State: alerts.ConnectionStateActive, Enabled: true},
			{Name: "paused", Type: alerts.ConnectionTypeVMware, State: alerts.ConnectionStatePaused, Enabled: true},
		},
	}
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: state})

	var got ConnectionHealthResponse
	if err := json.Unmarshal([]byte(toolText(t, executor, "pulse_query", map[string]interface{}{"action": "health"})), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 3 || got.Connected != 2 || got.Disconnected != 1 {
		t.Fatalf("counts = %+v, want 2 of 3 connected", got)
	}
	for _, conn := range got.Connections {
		if conn.InstanceID == "truenas-homenas" {
			if conn.Connected || conn.State != "unreachable" {
				t.Fatalf("unreachable TrueNAS reported as %+v", conn)
			}
			return
		}
	}
	t.Fatalf("TrueNAS is missing: %+v", got.Connections)
}

type activeAlertsStub []ActiveAlert

func (s activeAlertsStub) GetActiveAlerts() []ActiveAlert                 { return s }
func (s activeAlertsStub) GetRecentlyResolved(int) []models.ResolvedAlert { return nil }

func TestListedAlertNamesAResourceOtherToolsCanRead(t *testing.T) {
	now := time.Now().UTC()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		DockerHosts: []models.DockerHost{{ID: "dock1", AgentID: "dock1", Hostname: "dock1", Status: "online", LastSeen: now, IntervalSeconds: 30,
			Containers: []models.DockerContainer{{ID: strings.Repeat("ab", 32), Name: "db", State: "running", Status: "Up"}}}},
	})
	container := registry.ListByType(unifiedresources.ResourceTypeAppContainer)[0]
	alertID := alerts.DockerHostResourceID("dock1") + "/" + strings.Repeat("ab", 32)
	executor := NewPulseToolExecutor(ExecutorConfig{
		ReadState: registry, UnifiedResourceProvider: resolvingProvider{&registryUnifiedQueryProvider{registry}, registry},
		AlertProvider: activeAlertsStub{
			{ID: "w", ResourceID: "gone", Severity: "warning"},
			{ID: "c", ResourceID: alertID, Severity: "critical"},
		},
	})

	var got AlertsResponse
	text := toolText(t, executor, "pulse_alerts", map[string]interface{}{"action": "list", "severity": "critical", "limit": 1})
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Alerts) != 1 || got.Alerts[0].ResourceID != container.ID || got.Pagination != nil {
		t.Fatalf("critical alerts = %s, want one page with resource %s", text, container.ID)
	}
	if text := toolText(t, executor, "pulse_alerts", map[string]interface{}{"action": "list", "severity": "warning"}); !strings.Contains(text, `"resource_id":"gone"`) {
		t.Fatalf("an alert on a removed resource lost its ID: %s", text)
	}
}

type resolvingProvider struct {
	UnifiedResourceProvider
	unifiedresources.AlertResourceReferenceResolver
}

func TestTrueNASAnswersDescribeWhatWasMeasured(t *testing.T) {
	provider := newTrueNASUnifiedQueryProvider(t)
	executor := NewPulseToolExecutor(ExecutorConfig{ReadState: provider.ResourceRegistry, UnifiedResourceProvider: provider})
	system := provider.ListByType(unifiedresources.ResourceTypeAgent)[0]

	temps := toolText(t, executor, "pulse_metrics", map[string]interface{}{"type": "temperatures", "resource_id": system.ID})
	if !strings.Contains(temps, `"disk_temps"`) || !strings.Contains(temps, system.ID) {
		t.Errorf("disk temperatures are missing from %s", temps)
	}
}

func TestUnmeasuredResourceIsNotReportedAsIdle(t *testing.T) {
	response := canonicalAgentResponse(unifiedresources.Resource{ID: "agent-1", Name: "homenas", Type: unifiedresources.ResourceTypeAgent}, newGovernedQueryMetadataResolver(nil))
	if response.CPU.Percent != nil || response.Memory.Percent != nil || response.Memory.UsedGB != nil {
		t.Fatalf("no reading was reported as a value: cpu %v memory %+v", response.CPU, response.Memory)
	}
}

func TestTopologyPutsATrueNASVMUnderItsSystem(t *testing.T) {
	registry := unifiedresources.NewRegistry(nil)
	parent := "nas"
	registry.IngestRecords(unifiedresources.SourceTrueNAS, []unifiedresources.IngestRecord{
		{SourceID: parent, Resource: unifiedresources.Resource{Type: unifiedresources.ResourceTypeAgent, Name: "homenas", Status: unifiedresources.StatusOnline, LastSeen: time.Now(), Agent: &unifiedresources.AgentData{Hostname: "homenas"}, TrueNAS: &unifiedresources.TrueNASData{Hostname: "homenas"}}},
		{SourceID: "vm", ParentSourceID: parent, Resource: unifiedresources.Resource{Type: unifiedresources.ResourceTypeVM, Name: "debian", Status: unifiedresources.StatusOnline, LastSeen: time.Now()}},
	})
	topology := BuildTopologyResponseFromReadState(registry, TopologyBuildOptions{})
	if len(topology.Proxmox.Nodes) != 1 || topology.Proxmox.Nodes[0].Name != "homenas" || topology.Proxmox.Nodes[0].Status != "online" {
		t.Fatalf("nodes = %+v, want the VM under homenas", topology.Proxmox.Nodes)
	}
}

func TestSearchPutsTheNamedResourceFirstAndIgnoresHashes(t *testing.T) {
	now := time.Now().UTC()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		DockerHosts: []models.DockerHost{{ID: "dock1", AgentID: "dock1", Hostname: "dock1", Status: "online", LastSeen: now, IntervalSeconds: 30,
			Containers: []models.DockerContainer{
				{ID: strings.Repeat("db", 32), Name: "web", State: "running"},
				{ID: strings.Repeat("11", 32), Name: "a-db-exporter", State: "running"},
				{ID: strings.Repeat("22", 32), Name: "db", State: "running"},
			}}},
	})
	executor := NewPulseToolExecutor(ExecutorConfig{ReadState: registry, UnifiedResourceProvider: &registryUnifiedQueryProvider{registry}})
	search := func(query string) ResourceSearchResponse {
		var got ResourceSearchResponse
		if err := json.Unmarshal([]byte(toolText(t, executor, "pulse_query", map[string]interface{}{"action": "search", "query": query, "limit": 1})), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := search("db"); got.Total != 2 || len(got.Matches) != 1 || got.Matches[0].Name != "db" {
		t.Errorf("search db = %+v, want db first of 2", got)
	}
	if got := search("dbdbdbdbdbdb"); got.Total != 1 || got.Matches[0].Name != "web" {
		t.Errorf("search by short container ID = %+v, want web", got)
	}
}

func TestListedPoolSaysWhichSystemItIsOnAndWhatIsWrong(t *testing.T) {
	got := storagePoolSummaryFromResource(unifiedresources.Resource{
		ID: "storage-1", Name: "tank", ParentName: "homenas", Status: unifiedresources.StatusWarning,
		Storage: &unifiedresources.StorageMeta{
			Type: "zfs-pool", Enabled: true, Active: true, IsZFS: true, RiskSummary: "ZFS pool tank is DEGRADED",
			ZFSPool: &models.ZFSPool{Name: "tank", State: "DEGRADED", ReadErrors: 3},
		},
	})
	if got.Node != "homenas" || got.Problem != "ZFS pool tank is DEGRADED" || got.ZFS == nil || got.ZFS.State != "DEGRADED" || got.ZFS.ReadErrors != 3 {
		t.Fatalf("degraded pool listed as %+v", got)
	}

	dataset := storagePoolSummaryFromResource(unifiedresources.Resource{
		Name: "media", ParentName: "tank", Identity: unifiedresources.ResourceIdentity{Hostnames: []string{"homenas", "media"}},
		Storage: &unifiedresources.StorageMeta{Topology: "dataset"},
	})
	if dataset.Node != "homenas" {
		t.Fatalf("dataset node = %q, want its system", dataset.Node)
	}
}
