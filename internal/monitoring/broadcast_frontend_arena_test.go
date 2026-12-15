package monitoring

import (
	"bytes"
	"encoding/json"
	"reflect"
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
		want := stdlibEncodeCompact(t, sc)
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
