package monitoring

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// These deliberately use named nil collections: a nil slice/map can still
// have a custom wire representation, unlike a nil pointer marshaler.
type projectionNilSlice []string

func (projectionNilSlice) MarshalJSON() ([]byte, error) { return []byte(`["custom"]`), nil }

type projectionNilMap map[string]string

func (projectionNilMap) MarshalJSON() ([]byte, error) { return []byte(`{"custom":true}`), nil }

type projectionNilTextSlice []string

func (projectionNilTextSlice) MarshalText() ([]byte, error) { return []byte("custom-text"), nil }

type projectionNilTextMap map[string]string

func (projectionNilTextMap) MarshalText() ([]byte, error) { return []byte("custom-text"), nil }

type projectionInvalidJSON struct{}

func (projectionInvalidJSON) MarshalJSON() ([]byte, error) { return []byte(`{broken`), nil }

type projectionFailedJSON struct{}

func (projectionFailedJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New("synthetic encode failure")
}

func projectionRawJSONReference(value any) json.RawMessage {
	if value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil || string(encoded) == "null" {
		return nil
	}
	return encoded
}

func TestBroadcastRawJSONPreservesAbsentEmptyAndFailureSemantics(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		value any
	}{
		{"untyped-nil", nil}, {"nil-facet", (*unifiedresources.K8sData)(nil)},
		{"nil-slice", []string(nil)}, {"nil-map", map[string]string(nil)},
		{"empty-slice", []string{}}, {"empty-map", map[string]string{}},
		{"named-nil-slice-marshaler", projectionNilSlice(nil)},
		{"named-nil-map-marshaler", projectionNilMap(nil)},
		{"named-nil-slice-text-marshaler", projectionNilTextSlice(nil)},
		{"named-nil-map-text-marshaler", projectionNilTextMap(nil)},
		{"nil-pointer-marshaler", (*projectionNilSlice)(nil)},
		{"invalid-json", projectionInvalidJSON{}}, {"encode-failure", projectionFailedJSON{}},
		{"invalid-float", math.NaN()}, {"raw-null", json.RawMessage(`null`)},
		{"unicode-html", map[string]string{"label": "<synthetic> & café \u2028"}},
		{"facet", &unifiedresources.K8sData{ClusterID: "synthetic", Labels: map[string]string{"env": "test"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, want := monitorRawJSON(tc.value), projectionRawJSONReference(tc.value)
			if !bytes.Equal(got, want) || (got == nil) != (want == nil) {
				t.Fatalf("raw JSON changed: got %q, want %q", got, want)
			}
		})
	}
}

func TestBroadcastAbsentFacetsDoNotAllocateNull(t *testing.T) {
	for _, value := range []any{(*unifiedresources.K8sData)(nil), (*unifiedresources.StorageMeta)(nil), []unifiedresources.ResourceIncident(nil)} {
		allocations := testing.AllocsPerRun(100, func() {
			if monitorRawJSON(value) != nil {
				panic("absent facet became present")
			}
		})
		if allocations != 0 {
			t.Fatalf("absent %T allocated discarded JSON: %.0f", value, allocations)
		}
	}
}

func TestBroadcastConversionBorrowedHelpersKeepOutputOwned(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	temperature := 42.5
	total, used := int64(1000), int64(250)
	resource := unifiedresources.Resource{ID: "pod:synthetic", Type: unifiedresources.ResourceTypePod, Name: "synthetic", LastSeen: now,
		Sources: []unifiedresources.DataSource{unifiedresources.SourceK8s}, Tags: []string{"public"},
		Identity:   unifiedresources.ResourceIdentity{Hostnames: []string{"synthetic"}, IPAddresses: []string{"192.0.2.1"}},
		Metrics:    &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 0.25}, Memory: &unifiedresources.MetricValue{Total: &total, Used: &used}},
		Kubernetes: &unifiedresources.K8sData{ClusterID: "synthetic", PodPhase: "Running", Labels: map[string]string{"env": "synthetic"}, Temperature: &temperature, UptimeSeconds: 60},
	}
	before, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	projected := models.ConvertResourceToFrontend(monitorResourceToConvertInput(resource))
	projected.Tags[0] = "caller-change"
	projected.Sources[0] = "caller-change"
	projected.Labels["env"] = "caller-change"
	projected.Identity.IPs[0] = "caller-change"
	*projected.Temperature = 100
	*projected.Uptime = 100
	*projected.Memory.Total = 2000
	*projected.Memory.Used = 1000
	for _, raw := range []json.RawMessage{projected.Canonical, projected.Kubernetes, projected.MetricsTarget, projected.DiscoveryTarget, projected.Capabilities} {
		if len(raw) > 0 {
			raw[0] = 'x'
		}
	}
	after, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("converter or output caller mutated source resource")
	}
}

func TestBroadcastConversionPropagatesRateObservedAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	rxObs := now.Add(-10 * time.Minute)
	txObs := now
	readObs := now.Add(-4 * time.Minute)
	writeObs := now
	resource := unifiedresources.Resource{
		ID:       "agent:pve-stale-rates",
		Type:     unifiedresources.ResourceTypeAgent,
		Name:     "pve-stale-rates",
		LastSeen: now,
		Sources:  []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAgent},
		Metrics: &unifiedresources.ResourceMetrics{
			NetIn:               &unifiedresources.MetricValue{Value: 84_000_000},
			NetOut:              &unifiedresources.MetricValue{Value: 2_048},
			NetInObservedAt:     &rxObs,
			NetOutObservedAt:    &txObs,
			DiskRead:            &unifiedresources.MetricValue{Value: 12_000_000},
			DiskWrite:           &unifiedresources.MetricValue{Value: 1_024},
			DiskReadObservedAt:  &readObs,
			DiskWriteObservedAt: &writeObs,
		},
	}

	projected := models.ConvertResourceToFrontend(monitorResourceToConvertInput(resource))
	if projected.Network == nil || projected.Network.RXObservedAt != rxObs.UnixMilli() || projected.Network.TXObservedAt != txObs.UnixMilli() {
		t.Fatalf("expected network rxObservedAt=%d txObservedAt=%d, got %+v", rxObs.UnixMilli(), txObs.UnixMilli(), projected.Network)
	}
	if projected.DiskIO == nil || projected.DiskIO.ReadObservedAt != readObs.UnixMilli() || projected.DiskIO.WriteObservedAt != writeObs.UnixMilli() {
		t.Fatalf("expected diskIO readObservedAt=%d writeObservedAt=%d, got %+v", readObs.UnixMilli(), writeObs.UnixMilli(), projected.DiskIO)
	}
}

func TestPreserveDockerInventorySnapshotRetainsInventoryObservedAt(t *testing.T) {
	t.Parallel()
	oldTime := time.Date(2026, 11, 27, 11, 50, 0, 0, time.UTC)
	firstHeartbeat := oldTime.Add(5 * time.Minute)
	secondHeartbeat := oldTime.Add(10 * time.Minute)

	previous := models.DockerHost{
		ID:        "docker-1",
		LastSeen:  oldTime,
		NetInRate: 80_000_000,
		Containers: []models.DockerContainer{
			{ID: "ctr-1", Name: "jellyfin", State: "running", NetInRate: 80_000_000},
		},
	}
	first := models.DockerHost{ID: "docker-1", LastSeen: firstHeartbeat}
	preserveDockerInventorySnapshot(&first, previous)
	if !first.InventoryObservedAt.Equal(oldTime) {
		t.Fatalf("expected first preserved InventoryObservedAt=%v, got %v", oldTime, first.InventoryObservedAt)
	}

	second := models.DockerHost{ID: "docker-1", LastSeen: secondHeartbeat}
	preserveDockerInventorySnapshot(&second, first)
	if !second.InventoryObservedAt.Equal(oldTime) {
		t.Fatalf("expected second preserved InventoryObservedAt=%v, got %v", oldTime, second.InventoryObservedAt)
	}
}

func TestConvertPresentationResourcesForBroadcastMatchesReferenceAllTypes(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	temp := 48.5
	tot, used := int64(8192), int64(2048)
	parentNode := "node-1"
	all := []unifiedresources.Resource{
		{
			ID: "pve-node-1", Type: unifiedresources.ResourceTypeAgent, Name: "pve1", LastSeen: now,
			Sources:      []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAgent},
			SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{unifiedresources.SourceProxmox: {Status: "ok"}},
			Proxmox:      &unifiedresources.ProxmoxData{Instance: "pve-cluster", NodeName: "pve1", ClusterName: "homelab", PVEVersion: "8.2", KernelVersion: "6.8", Temperature: &temp},
		},
		{
			ID: "pve-vm-100", Type: unifiedresources.ResourceTypeVM, Name: "app-vm", LastSeen: now, ParentID: &parentNode,
			Sources:   []unifiedresources.DataSource{unifiedresources.SourceProxmox},
			Identity:  unifiedresources.ResourceIdentity{IPAddresses: []string{"192.0.2.10"}},
			Proxmox:   &unifiedresources.ProxmoxData{Instance: "pve-cluster", NodeName: "pve1", VMID: 100, CPUs: 4},
			Metrics:   &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 0.42}, Memory: &unifiedresources.MetricValue{Total: &tot, Used: &used}},
			Canonical: &unifiedresources.CanonicalIdentity{PrimaryID: "pve-vm-100", Aliases: []string{"pve-vm-100", "alias-a"}, SupersededIDs: []string{"old-id"}},
		},
		{
			ID: "agent-host-1", Type: unifiedresources.ResourceTypeAgent, Name: "worker-1", LastSeen: now,
			Sources: []unifiedresources.DataSource{unifiedresources.SourceAgent},
			Agent:   &unifiedresources.AgentData{AgentID: "a1", Hostname: "worker-1", Platform: "linux", OSName: "Debian", OSVersion: "12", KernelVersion: "6.1", Architecture: "amd64", AgentVersion: "6.0.0"},
		},
		{
			ID: "docker-host-1", Type: unifiedresources.ResourceType("docker-host"), Name: "dh1", LastSeen: now,
			Sources: []unifiedresources.DataSource{unifiedresources.SourceDocker},
			Docker:  &unifiedresources.DockerData{AgentID: "dh1", Hostname: "dh1", Runtime: "docker", RuntimeVersion: "27.0", DockerVersion: "27.0", OS: "Ubuntu", Architecture: "amd64"},
		},
		{
			ID: "docker-ctr-1", Type: unifiedresources.ResourceTypeAppContainer, Name: "nginx", Status: unifiedresources.StatusOnline, LastSeen: now, ParentID: &parentNode,
			Sources: []unifiedresources.DataSource{unifiedresources.SourceDocker},
			Docker:  &unifiedresources.DockerData{Hostname: "dh1", Image: "nginx:latest"},
		},
		{
			ID: "k8s-cluster-1", Type: unifiedresources.ResourceTypeK8sCluster, Name: "prod-k8s", ChildCount: 3, LastSeen: now,
			Kubernetes: &unifiedresources.K8sData{AgentID: "ka1", Context: "prod", Server: "https://k8s.example:6443", Version: "1.30"},
		},
		{
			ID: "k8s-node-1", Type: unifiedresources.ResourceTypeK8sNode, Name: "knode-1", LastSeen: now,
			Kubernetes: &unifiedresources.K8sData{ClusterID: "prod-k8s", Ready: new(true), Roles: []string{"worker"}, Labels: map[string]string{"zone": "a"}},
		},
		{
			ID: "k8s-pod-1", Type: unifiedresources.ResourceTypePod, Name: "web-0", LastSeen: now,
			Kubernetes: &unifiedresources.K8sData{ClusterID: "prod-k8s", Namespace: "default", NodeName: "knode-1", PodPhase: "Running", Restarts: 1, OwnerKind: "StatefulSet", OwnerName: "web"},
		},
		{
			ID: "k8s-dep-1", Type: unifiedresources.ResourceTypeK8sDeployment, Name: "api", LastSeen: now,
			Kubernetes: &unifiedresources.K8sData{ClusterID: "prod-k8s", Namespace: "default", DesiredReplicas: 2, UpdatedReplicas: 2, ReadyReplicas: 2, AvailableReplicas: 2},
		},
		{
			ID: "pbs-1", Type: unifiedresources.ResourceTypePBS, Name: "pbs1", LastSeen: now,
			PBS:     &unifiedresources.PBSData{Hostname: "pbs1.local", Version: "3.2", ConnectionHealth: "healthy", DatastoreCount: 2},
			Metrics: &unifiedresources.ResourceMetrics{Memory: &unifiedresources.MetricValue{Total: &tot, Used: &used}},
		},
		{
			ID: "pmg-1", Type: unifiedresources.ResourceTypePMG, Name: "pmg1", LastSeen: now,
			PMG: &unifiedresources.PMGData{Hostname: "pmg1.local", Version: "8.1", ConnectionHealth: "healthy", NodeCount: 1, QueueTotal: 5, LastUpdated: now},
		},
		{
			ID: "storage-min", Type: unifiedresources.ResourceTypeStorage, Name: "local", Status: unifiedresources.StatusOnline, LastSeen: now, ParentID: &parentNode,
		},
		{
			ID: "storage-full", Type: unifiedresources.ResourceTypeStorage, Name: "tank", Status: unifiedresources.StatusOnline, LastSeen: now, ParentName: "pve1",
			Storage: &unifiedresources.StorageMeta{Type: "zfspool", Content: "images", ContentTypes: []string{"images"}, Shared: false, Enabled: true, Active: true, IsZFS: true, Nodes: []string{"pve1"}, ZFSPoolState: "ONLINE", ZFSPool: &models.ZFSPool{Name: "tank", State: "ONLINE"}},
		},
		{
			ID: "ep-1", Type: unifiedresources.ResourceTypeNetworkEndpoint, Name: "healthcheck", LastSeen: now,
			Availability:    &unifiedresources.AvailabilityData{TargetID: "t1", Address: "192.0.2.50", Protocol: "https", Port: 443, Enabled: true, Available: true, LatencyMillis: 12},
			Capabilities:    []unifiedresources.ResourceCapability{{Name: "probe", Type: unifiedresources.CapabilityType("read"), Description: "probe availability"}},
			ActionReadiness: []unifiedresources.ResourceActionReadiness{{Name: "probe", Available: true, Detail: "host-specific"}},
		},
	}

	gotRows, gotCatalogs, _ := convertPresentationResourcesForBroadcastWithIndex(all)
	wantRows := make([]models.ResourceFrontend, len(all))
	inputs := make([]models.ResourceConvertInput, len(all))
	for i, r := range all {
		inputs[i] = monitorResourceToConvertInput(r)
		inputs[i].Capabilities = nil
		inputs[i].Policy = nil
		inputs[i].AISafeSummary = ""
		wantRows[i] = models.ConvertResourceToFrontend(inputs[i])
	}
	gotByID := make(map[string]models.ResourceFrontend, len(gotRows))
	for _, row := range gotRows {
		gotByID[row.ID] = row
	}
	for i, want := range wantRows {
		got, ok := gotByID[want.ID]
		if !ok {
			t.Fatalf("missing resource %q in broadcast output", want.ID)
		}
		gotEnc, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		gotNoRefs := got
		gotNoRefs.CapabilitiesRef = ""
		gotNoRefs.ActionReadinessRef = ""
		gotNoRefs.PolicyRef = ""
		gotNoRefs.AISafeSummaryRef = ""
		gotNoRefsEnc, err := json.Marshal(gotNoRefs)
		if err != nil {
			t.Fatal(err)
		}
		wantEnc, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotNoRefsEnc, wantEnc) {
			t.Fatalf("row %d (%s) mismatch:\ngot:  %s\nwant: %s", i, want.ID, gotNoRefsEnc, wantEnc)
		}
		if len(gotEnc) == 0 {
			t.Fatal("empty encoded row")
		}
	}
	if len(gotCatalogs.capabilities) != 1 || len(gotCatalogs.actionReadiness) != 1 {
		t.Fatalf("unexpected catalog counts: cap=%d readiness=%d", len(gotCatalogs.capabilities), len(gotCatalogs.actionReadiness))
	}

	savedPlatform := append([]byte(nil), gotByID["storage-full"].PlatformData...)
	_, _, _ = convertPresentationResourcesForBroadcastWithIndex([]unifiedresources.Resource{
		{ID: "other-storage", Type: unifiedresources.ResourceTypeStorage, Name: "other", LastSeen: now, Storage: &unifiedresources.StorageMeta{Type: "dir", Enabled: true, Active: true}},
	})
	if !bytes.Equal(gotByID["storage-full"].PlatformData, savedPlatform) {
		t.Fatalf("pool reuse mutated previous PlatformData slice")
	}
}
