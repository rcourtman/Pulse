package monitoring

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func stdlibEncodeCompact(t *testing.T, v any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		t.Fatalf("stdlib Encode(%T): %v", v, err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

func TestBroadcastDirectJSONEncodersMatchStdlib(t *testing.T) {
	arena := newBroadcastRawJSONArena(16)
	defer arena.release()

	now := time.Date(2026, 12, 15, 9, 25, 30, 123456000, time.UTC)
	loc := time.FixedZone("CET", 3600)
	localTime := now.In(loc)

	statusCases := []map[unifiedresources.DataSource]unifiedresources.SourceStatus{
		{unifiedresources.SourceProxmox: {Status: "online", LastSeen: now}},
		{
			unifiedresources.SourceDocker: {Status: "stale", LastSeen: localTime, Error: `err <tag> & "quote"\line\n\t` + "\x00\x08\u2028\u2029\xff", ExpectedUpdateIntervalSeconds: 120},
			unifiedresources.SourceAgent:  {Status: "online", LastSeen: now, ExpectedUpdateIntervalSeconds: 60},
		},
	}
	for i, sc := range statusCases {
		var got json.RawMessage
		arena.encodeSourceStatus(&got, sc)
		// Go releases spell the replacement for invalid UTF-8 as either the
		// escape or the character. Both decode to the same value.
		want := strings.ReplaceAll(stdlibEncodeCompact(t, sc), "\uFFFD", `\ufffd`)
		if string(got) != want {
			t.Fatalf("SourceStatus[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	badYear := map[unifiedresources.DataSource]unifiedresources.SourceStatus{
		unifiedresources.SourceK8s: {Status: "offline", LastSeen: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	var badGot json.RawMessage
	arena.encodeSourceStatus(&badGot, badYear)
	if badGot != nil || !arena.failed {
		t.Fatalf("expected fallback error on out-of-range year, got %q failed=%v", badGot, arena.failed)
	}
	arena.failed = false

	facetCases := []unifiedresources.ResourceFacetCounts{
		{},
		{RecentChanges: 4},
		{RecentChanges: 2, AvailabilityChecks: 3},
		{
			RecentChanges:              1,
			AvailabilityChecks:         2,
			RecentChangeKinds:          map[unifiedresources.ChangeKind]int{"status": 1},
			RecentChangeSourceTypes:    map[unifiedresources.ChangeSourceType]int{"proxmox": 1},
			RecentChangeSourceAdapters: map[unifiedresources.ChangeSourceAdapter]int{"pve": 1},
		},
	}
	for i := range facetCases {
		var got json.RawMessage
		arena.encodeFacetCounts(&got, &facetCases[i])
		want := stdlibEncodeCompact(t, &facetCases[i])
		if string(got) != want {
			t.Fatalf("FacetCounts[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	discCases := []unifiedresources.DiscoveryTarget{
		{ResourceType: "agent", AgentID: "agent-1", ResourceID: "host-1"},
		{ResourceType: "docker-host", AgentID: "a<1>", ResourceID: "d&2", Hostname: "web01.lan"},
	}
	for i := range discCases {
		var got json.RawMessage
		arena.encodeDiscoveryTarget(&got, &discCases[i])
		want := stdlibEncodeCompact(t, &discCases[i])
		if string(got) != want {
			t.Fatalf("DiscoveryTarget[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	mt := unifiedresources.MetricsTarget{ResourceType: "vm", ResourceID: `pve/100<test>`}
	var gotMT json.RawMessage
	arena.encodeMetricsTarget(&gotMT, &mt)
	if want := stdlibEncodeCompact(t, &mt); string(gotMT) != want {
		t.Fatalf("MetricsTarget mismatch: got %s, want %s", gotMT, want)
	}

	vmCases := []unifiedresources.VirtualMachineData{
		{},
		{RuntimeState: "running"},
		{Hypervisor: "qemu", VCPUs: 8},
		{RuntimeState: "running", Hypervisor: "kvm", VCPUs: 4},
	}
	for i := range vmCases {
		var got json.RawMessage
		arena.encodeVirtualMachine(&got, &vmCases[i])
		want := stdlibEncodeCompact(t, &vmCases[i])
		if string(got) != want {
			t.Fatalf("VirtualMachine[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}
}

func TestBroadcastFrontendArenaSliceIsolation(t *testing.T) {
	now := time.Now().UTC()
	used := int64(200)
	total := int64(1000)
	temp := 51.5

	resources := make([]unifiedresources.Resource, 0, 20)
	for i := 0; i < 20; i++ {
		parent := "node/pve-1"
		resources = append(resources, unifiedresources.Resource{
			ID:       "vm-" + string(rune('a'+i)),
			Type:     unifiedresources.ResourceTypeVM,
			Name:     "web",
			Status:   unifiedresources.StatusOnline,
			LastSeen: now,
			ParentID: &parent,
			Sources:  []unifiedresources.DataSource{unifiedresources.SourceProxmox, unifiedresources.SourceAgent},
			Tags:     []string{"prod"},
			Identity: unifiedresources.ResourceIdentity{Hostnames: []string{"web.lan"}, IPAddresses: []string{"10.0.0.5"}},
			SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{
				unifiedresources.SourceProxmox: {Status: "online", LastSeen: now},
			},
			Metrics: &unifiedresources.ResourceMetrics{
				CPU:      &unifiedresources.MetricValue{Percent: 12.5},
				Memory:   &unifiedresources.MetricValue{Percent: 20, Used: &used, Total: &total},
				Disk:     &unifiedresources.MetricValue{Percent: 30},
				NetIn:    &unifiedresources.MetricValue{Value: 1024},
				DiskRead: &unifiedresources.MetricValue{Value: 512},
			},
			Proxmox:        &unifiedresources.ProxmoxData{NodeName: "pve-1", Instance: "pve", Temperature: &temp, Uptime: 3600},
			VirtualMachine: &unifiedresources.VirtualMachineData{RuntimeState: "running", VCPUs: 4},
		})
	}

	rows, _ := convertPresentationResourcesForBroadcast(resources)
	if len(rows) != len(resources) {
		t.Fatalf("len(rows) = %d, want %d", len(rows), len(resources))
	}
	before := append([]string(nil), rows[1].Tags...)
	_ = append(rows[0].Tags, "mutated")
	if !reflect.DeepEqual(rows[1].Tags, before) {
		t.Fatalf("append on row[0].Tags overwrote row[1].Tags: got %v, want %v", rows[1].Tags, before)
	}
	if rows[0].Labels == nil || len(rows[0].Labels) != 0 {
		t.Fatalf("expected non-nil empty labels map, got %#v", rows[0].Labels)
	}
	rows[0].Labels["k"] = "v"
	if len(rows[1].Labels) != 0 {
		t.Fatalf("labels map was shared across rows")
	}
}

func TestBroadcastExtendedEncodersAndTargetsParity(t *testing.T) {
	arena := newBroadcastRawJSONArena(16)
	defer arena.release()

	now := time.Date(2026, 12, 15, 11, 20, 30, 500000000, time.UTC)

	canonCases := []unifiedresources.CanonicalIdentity{
		{},
		{
			DisplayName:   "web<1>&app",
			Hostname:      "web01.lan",
			PlatformID:    "pve1",
			PrimaryID:     "vm:pve1:100",
			Aliases:       []string{},
			SupersededIDs: []string{"old-1", "old<2>"},
		},
		{
			Aliases:       []string{"alias-a", "alias-b"},
			SupersededIDs: nil,
		},
	}
	for i := range canonCases {
		var got json.RawMessage
		arena.encodeCanonicalIdentity(&got, &canonCases[i])
		want := stdlibEncodeCompact(t, &canonCases[i])
		if string(got) != want {
			t.Fatalf("CanonicalIdentity[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	healthCases := []unifiedresources.ResourceHealth{
		{Verdict: unifiedresources.HealthOK, Reasons: nil},
		{Verdict: unifiedresources.HealthOK, Reasons: []unifiedresources.ResourceHealthReason{}},
		{
			Verdict: unifiedresources.HealthCritical,
			Reasons: []unifiedresources.ResourceHealthReason{
				{Code: "critical_alert", Detail: "cpu > 95% & hot"},
				{Code: "telemetry_stale"},
			},
		},
	}
	for i := range healthCases {
		var got json.RawMessage
		arena.encodeResourceHealth(&got, &healthCases[i])
		want := stdlibEncodeCompact(t, &healthCases[i])
		if string(got) != want {
			t.Fatalf("ResourceHealth[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	checkedAt := now
	proxmoxCases := []unifiedresources.ProxmoxData{
		{
			SourceID:   "pve1:node1:100",
			Instance:   "pve1",
			NodeName:   "node1",
			VMID:       100,
			CPUs:       4,
			LastBackup: now,
			Disks: []unifiedresources.DiskInfo{
				{Device: "/dev/sda", Total: 1000, Used: 250, Free: 750, Filesystem: "ext4"},
			},
		},
		{
			SourceID:                "pve1:node1",
			Instance:                "pve1",
			NodeName:                "node1",
			PendingUpdatesStatus:    "checked",
			PendingUpdates:          0,
			PendingUpdatesCheckedAt: &checkedAt,
			PendingUpdatesReason:    "",
		},
		{
			SourceID:                "pve1:node2",
			Instance:                "pve1",
			NodeName:                "node2",
			PendingUpdatesStatus:    "error",
			PendingUpdates:          0,
			PendingUpdatesCheckedAt: nil,
			PendingUpdatesReason:    "apt failed <timeout>",
		},
	}
	for i := range proxmoxCases {
		var got json.RawMessage
		arena.encodeProxmoxData(&got, &proxmoxCases[i])
		want := stdlibEncodeCompact(t, &proxmoxCases[i])
		if string(got) != want {
			t.Fatalf("ProxmoxData[%d] mismatch:\ngot:  %s\nwant: %s", i, got, want)
		}
	}

	parentID := "parent-1"
	valPtr := func(v int64) *unifiedresources.MetricValue {
		return &unifiedresources.MetricValue{Value: float64(v), Total: &v}
	}
	platformCases := []struct {
		resourceType string
		platformID   string
		resource     unifiedresources.Resource
	}{
		{
			resourceType: "node",
			platformID:   "pve1",
			resource: unifiedresources.Resource{
				SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{
					unifiedresources.SourceProxmox: {Status: "online"},
				},
				Proxmox: &unifiedresources.ProxmoxData{ClusterName: "homelab", Instance: "pve1", KernelVersion: "6.8", PVEVersion: "8.2"},
			},
		},
		{
			resourceType: "vm",
			platformID:   "pve1",
			resource: unifiedresources.Resource{
				Proxmox:  &unifiedresources.ProxmoxData{VMID: 101, NodeName: "node1", Instance: "pve1", CPUs: 2, Disks: []unifiedresources.DiskInfo{{Device: "scsi0", Total: 100, Used: 40, Free: 60}}},
				Metrics:  &unifiedresources.ResourceMetrics{NetIn: valPtr(10), NetOut: valPtr(20)},
				Identity: unifiedresources.ResourceIdentity{IPAddresses: []string{}},
			},
		},
		{
			resourceType: "vm",
			platformID:   "pve1",
			resource: unifiedresources.Resource{
				Proxmox:  &unifiedresources.ProxmoxData{VMID: 102, NodeName: "node1", Instance: "pve1", LastBackup: now},
				Identity: unifiedresources.ResourceIdentity{IPAddresses: []string{"10.0.0.12"}},
			},
		},
		{
			resourceType: "agent",
			platformID:   "agent-1",
			resource: unifiedresources.Resource{
				Agent: &unifiedresources.AgentData{AgentVersion: "1.2", Architecture: "amd64", Hostname: "host1"},
			},
		},
		{
			resourceType: "docker-host",
			platformID:   "docker-1",
			resource: unifiedresources.Resource{
				Docker: &unifiedresources.DockerData{AgentVersion: "1.2", DockerVersion: "27.0"},
			},
		},
		{
			resourceType: "app-container",
			platformID:   "docker-1",
			resource: unifiedresources.Resource{
				ParentID: &parentID,
				Status:   unifiedresources.StatusOnline,
				Docker:   &unifiedresources.DockerData{Hostname: "host1", Image: "nginx:latest"},
			},
		},
		{
			resourceType: "k8s-cluster",
			platformID:   "k8s-1",
			resource: unifiedresources.Resource{
				ChildCount: 3,
				Kubernetes: &unifiedresources.K8sData{AgentID: "k8s-agent", Context: "prod", Version: "v1.31"},
			},
		},
		{
			resourceType: "k8s-node",
			platformID:   "k8s-1",
			resource: unifiedresources.Resource{
				Kubernetes: &unifiedresources.K8sData{ClusterID: "c1", Ready: new(true), Roles: []string{"worker"}},
			},
		},
		{
			resourceType: "pod",
			platformID:   "k8s-1",
			resource: unifiedresources.Resource{
				Kubernetes: &unifiedresources.K8sData{ClusterID: "c1", Namespace: "default", NodeName: "n1", PodPhase: "Running", Restarts: 1},
			},
		},
		{
			resourceType: "k8s-deployment",
			platformID:   "k8s-1",
			resource: unifiedresources.Resource{
				Kubernetes: &unifiedresources.K8sData{ClusterID: "c1", Namespace: "default", DesiredReplicas: 2, ReadyReplicas: 2},
			},
		},
		{
			resourceType: "pbs",
			platformID:   "pbs-1",
			resource: unifiedresources.Resource{
				PBS:     &unifiedresources.PBSData{ConnectionHealth: "online", Hostname: "pbs1", DatastoreCount: 2, Version: "3.2"},
				Metrics: &unifiedresources.ResourceMetrics{Memory: valPtr(4096)},
			},
		},
		{
			resourceType: "pmg",
			platformID:   "pmg-1",
			resource: unifiedresources.Resource{
				PMG: &unifiedresources.PMGData{ConnectionHealth: "online", Hostname: "pmg1", LastUpdated: now, Version: "8.1"},
			},
		},
		{
			resourceType: "storage",
			platformID:   "pve1",
			resource: unifiedresources.Resource{
				ParentName: "node1",
				Status:     unifiedresources.StatusOnline,
			},
		},
		{
			resourceType: "storage",
			platformID:   "pve1",
			resource: unifiedresources.Resource{
				ParentID: &parentID,
				Proxmox:  &unifiedresources.ProxmoxData{Instance: "pve-a", NodeName: "n2"},
				Storage:  &unifiedresources.StorageMeta{Active: true, Enabled: true, Path: "/mnt/fast", Pool: "fast"},
			},
		},
		{
			resourceType: "network-endpoint",
			platformID:   "avail-1",
			resource: unifiedresources.Resource{
				Availability: &unifiedresources.AvailabilityData{Address: "1.1.1.1", Available: true, TargetID: "t1", Port: 443},
			},
		},
	}
	sourceKeys := []string{"proxmox", "agent"}
	for i, tc := range platformCases {
		r := tc.resource
		var got json.RawMessage
		arena.encodePlatformData(&got, &r, tc.resourceType, tc.platformID, sourceKeys)
		wantPayload := monitorPlatformDataPayload(&r, tc.resourceType, tc.platformID, sourceKeys)
		want := stdlibEncodeCompact(t, wantPayload)
		if string(got) != want {
			t.Fatalf("PlatformData[%d] (%s) mismatch:\ngot:  %s\nwant: %s", i, tc.resourceType, got, want)
		}
	}

	existing := &unifiedresources.MetricsTarget{ResourceType: "node", ResourceID: "preset"}
	resources := []unifiedresources.Resource{
		{ID: " vm-1 "},
		{ID: "vm-2", MetricsTarget: existing},
		{ID: "vm-blank"},
		{ID: "vm-missing"},
		{ID: "storage-1"},
	}
	targets := projectionMetricsTargets{
		"vm-1":      {ResourceType: " vm ", ResourceID: " pve1:100 "},
		"vm-2":      {ResourceType: "vm", ResourceID: "should-not-overwrite"},
		"vm-blank":  {ResourceType: "   ", ResourceID: "bad"},
		"storage-1": {ResourceType: "storage", ResourceID: "pve1-local"},
	}
	attachBroadcastMetricsTargetsInPlace(resources, targets)
	if resources[0].MetricsTarget == nil || resources[0].MetricsTarget.ResourceType != "vm" || resources[0].MetricsTarget.ResourceID != "pve1:100" {
		t.Fatalf("vm-1 target = %+v, want trimmed vm pve1:100", resources[0].MetricsTarget)
	}
	if resources[1].MetricsTarget != existing {
		t.Fatal("expected existing MetricsTarget on vm-2 to be preserved")
	}
	if resources[2].MetricsTarget != nil || resources[3].MetricsTarget != nil {
		t.Fatalf("expected nil MetricsTarget for blank/missing targets, got %v / %v", resources[2].MetricsTarget, resources[3].MetricsTarget)
	}
	if resources[4].MetricsTarget == nil || resources[4].MetricsTarget.ResourceType != "storage" || resources[4].MetricsTarget.ResourceID != "pve1-local" {
		t.Fatalf("storage-1 target = %+v, want storage pve1-local", resources[4].MetricsTarget)
	}
	if resources[0].MetricsTarget == resources[4].MetricsTarget {
		t.Fatal("expected distinct MetricsTarget pointers across resources")
	}
}

var monitorPlatformPayloadSink any

func TestMonitorPlatformDataDoesNotEscapeAggregateScratch(t *testing.T) {
	resource := broadcastProxmoxWireFixture()
	payload := monitorPlatformDataPayload(&resource, "vm", "unused", []string{"proxmox"})
	if _, ok := payload.(*broadcastProxmoxGuest); !ok {
		t.Fatalf("expected *broadcastProxmoxGuest payload, got %T", payload)
	}
	pod := unifiedresources.Resource{
		Kubernetes: &unifiedresources.K8sData{
			ClusterID: "c1",
			Namespace: "default",
			NodeName:  "n1",
			PodPhase:  "Running",
			Restarts:  1,
		},
	}
	sources := []string{"kubernetes"}
	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			monitorPlatformPayloadSink = monitorPlatformDataPayload(&pod, "pod", "k8s-1", sources)
		}
	})
	// Escaping broadcastPlatformScratch would allocate >2 KiB per call.
	if res.AllocedBytesPerOp() >= 512 {
		t.Fatalf("monitorPlatformDataPayload(pod) allocated %d B/op, expected < 512 B/op", res.AllocedBytesPerOp())
	}
}
