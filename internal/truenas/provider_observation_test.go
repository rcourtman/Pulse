package truenas

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Refresh the same provider so each assertion sees the data published after
// the preceding observation, including the optional reporting diagnostics.
func refreshObservation(t *testing.T, p *Provider, name string) (unifiedresources.Resource, *SystemTelemetryAvailability) {
	t.Helper()
	if err := p.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	host := requireRecordByNameAndType(t, p.Records(), name, unifiedresources.ResourceTypeAgent).Resource
	availability := p.Snapshot().System.Telemetry
	if availability == nil || host.Agent == nil || host.Agent.Memory == nil || host.Metrics == nil {
		t.Fatalf("incomplete host projection: telemetry=%+v agent=%+v metrics=%+v", availability, host.Agent, host.Metrics)
	}
	return host, availability
}

func TestProviderCORE13InvalidARCThenMeasuredZero(t *testing.T) {
	enableTrueNASFeatureFlag(t)
	// No RRD fallback. A rejected DDP tuple must leave only system.info
	// capacity, whereas a measured zero ARC still permits a usage metric.
	scenario := &coreMemoryScenario{emptyReporting: true}
	client := coreMemoryClient(t, scenario, ClientConfig{APIKey: "synthetic", Timeout: 3 * time.Second})
	provider := NewLiveProvider(&APIFetcher{Client: client})
	const total, free, arc = 34277445632, 1079291904, 25668261968
	native := coreRealtimeMemoryFixture(t)
	for _, step := range []struct {
		name        string
		frame       []byte
		cache       int64
		unavailable bool
	}{
		{"native", native, arc, false},
		{"conflicting ARC", []byte(`{"msg":"added","collection":"reporting.realtime","fields":{"zfs":{"arc_size":1},"memory":{"classes":{"free":1079291904,"arc":0}},"virtual_memory":{"total":34277445632}}}`), 0, true},
		{"measured zero", []byte(`{"msg":"added","collection":"reporting.realtime","fields":{"zfs":{"arc_size":0},"memory":{"classes":{"free":1079291904,"arc":0}},"virtual_memory":{"total":34277445632}}}`), 0, false},
		{"restored", native, arc, false},
	} {
		scenario.frame = step.frame
		host, observed := refreshObservation(t, provider, "core-memory-fixture")
		select {
		case <-scenario.done:
		case <-time.After(3 * time.Second):
			t.Fatal("CORE memory subscription did not close")
		}
		meta, metric := host.Agent.Memory, host.Metrics.Memory
		if meta.Total != total || meta.UsageUnavailable != step.unavailable || observed.Memory == step.unavailable || observed.CPU || host.Metrics.CPU != nil {
			t.Fatalf("%s: memory=%+v telemetry=%+v", step.name, meta, observed)
		}
		if step.unavailable {
			if observed.ErrorCategory != "no_samples" || metric != nil || meta.Used != 0 || meta.Free != 0 || meta.Cache != 0 {
				t.Fatalf("%s: retained an invalid tuple: %+v %+v %+v", step.name, observed, meta, metric)
			}
			continue
		}
		used := total - free - step.cache
		if observed.ErrorCategory != "" || meta.Free != free || meta.Cache != step.cache || meta.Used != used ||
			metric == nil || metric.Unit != "bytes" || metric.Used == nil || *metric.Used != used {
			t.Fatalf("%s: want %d used with %d cache, got %+v %+v %+v", step.name, used, step.cache, observed, meta, metric)
		}
	}
}

// Start with the SCALE 27 aggregate shape from the #6434 drawer fixture.
// The subsequent partial frame, method failure and changed readings are controls.
func TestProviderSCALE27ReportingRestoration(t *testing.T) {
	enableTrueNASFeatureFlag(t)
	frames := []json.RawMessage{
		json.RawMessage(`{"cpu":{"cpu":{"usage":12}},"memory":{"physical_memory_total":8589934592,"physical_memory_available":4294967296},"interfaces":{"eth0":{"rx_bytes":40000,"tx_bytes":15000}},"disks":{"read_ops":1.0001912,"read_bytes":8194,"write_ops":209,"write_bytes":1601824,"busy":1.0143112916666668}}`),
		json.RawMessage(`{"cpu":{"cpu":{"usage":0}},"memory":{"physical_memory_total":8589934592,"physical_memory_available":null},"interfaces":{"eth0":{"rx_bytes":0}},"disks":{"read_ops":1,"write_bytes":0}}`),
		nil,
		json.RawMessage(`{"memory":{"physical_memory_total":8589934592,"physical_memory_available":2147483648},"disks":{"read_bytes":2048}}`),
	}
	var next atomic.Int32
	fixture := newProtocolFixture(t, func(_ int, req trueNASRPCRequest) protocolFixtureReply {
		switch req.Method {
		case "auth.login_ex":
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case "system.info":
			return protocolFixtureReply{result: map[string]any{"hostname": "scale27-fixture", "version": "TrueNAS-SCALE-27.0.0", "cores": 28, "physical_cores": 14, "physmem": int64(8) << 30}}
		case "core.subscribe":
			params, ok := req.Params.([]any)
			if !ok || len(params) != 1 {
				t.Errorf("invalid subscription parameters: %v", req.Params)
				return protocolFixtureReply{close: true}
			}
			i := int(next.Add(1)) - 1
			if i >= len(frames) {
				t.Error("unexpected extra subscription")
				return protocolFixtureReply{close: true}
			}
			if frames[i] == nil {
				return protocolFixtureReply{err: &trueNASRPCError{Code: -32603, Message: "reporting unavailable"}}
			}
			return protocolFixtureReply{result: "scale27-realtime", notifications: []protocolFixtureNotification{{
				method: "collection_update", params: map[string]any{"collection": params[0], "fields": frames[i]},
			}}}
		case "core.unsubscribe":
			return protocolFixtureReply{}
		case "reporting.get_data", "disk.query", "alert.list", "service.query", "app.query", "vm.query", "sharing.smb.query", "sharing.nfs.query":
			return protocolFixtureReply{result: []any{}}
		default:
			t.Errorf("unexpected RPC method %q", req.Method)
			return protocolFixtureReply{close: true}
		}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{
		APIKey: "synthetic", Username: "fixture", Timeout: 3 * time.Second,
		SkipPools: true, SkipDatasets: true, SkipReplication: true,
	})
	provider := NewLiveProvider(&APIFetcher{Client: client})
	for i, want := range []SystemTelemetryAvailability{
		{CPU: true, Memory: true, NetIn: true, NetOut: true, DiskRead: true, DiskWrite: true},
		{CPU: true, NetIn: true, DiskWrite: true},
		{ErrorCategory: "method_error"},
		{Memory: true, DiskRead: true},
	} {
		host, got := refreshObservation(t, provider, "scale27-fixture")
		m, mem := host.Metrics, host.Agent.Memory
		if host.Agent.CPUCount != 28 || mem.Total != 8<<30 || mem.UsageUnavailable == want.Memory ||
			!reflect.DeepEqual(*got, want) {
			t.Fatalf("cycle %d: unexpected inventory or diagnostics: %+v %+v", i, host.Agent, got)
		}
		if (m.CPU != nil) != want.CPU || (m.Memory != nil) != want.Memory || (m.NetIn != nil) != want.NetIn ||
			(m.NetOut != nil) != want.NetOut || (m.DiskRead != nil) != want.DiskRead || (m.DiskWrite != nil) != want.DiskWrite {
			t.Fatalf("cycle %d: want %+v, got %+v and %+v", i, want, got, m)
		}
		switch i {
		case 0:
			if m.CPU.Value != 12 || m.Memory.Percent != 50 || m.NetIn.Value != 40000 || m.NetOut.Value != 15000 || m.DiskRead.Value != 8194 || m.DiskWrite.Value != 1601824 {
				t.Fatal("initial aggregate readings did not reach the provider")
			}
		case 1:
			if m.CPU.Value != 0 || m.NetIn.Value != 0 || m.DiskWrite.Value != 0 || mem.Used != 0 || mem.Free != 0 {
				t.Fatal("partial frame retained old readings over observed zeros or absent memory")
			}
		case 2:
			if host.Agent.NetInRate != 0 || host.Agent.DiskReadRate != 0 || mem.Used != 0 || mem.Free != 0 {
				t.Fatal("reporting failure retained stale agent metadata")
			}
		case 3:
			if m.Memory.Percent != 75 || mem.Used != 6<<30 || m.DiskRead.Value != 2048 || m.DiskRead.Unit != "bytes/s" {
				t.Fatalf("new readings not restored: %+v %+v", mem, m.DiskRead)
			}
		}
	}
}

func TestProviderPoolReadFailureVersusAbsentPool(t *testing.T) {
	enableTrueNASFeatureFlag(t)
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/system/info"] = apiResponse{body: `{"hostname":"core-pool","version":"TrueNAS-13.0-U6.1"}`}
	// No disk inventory in any cycle. Only native topology can establish a missing member.
	routes["/api/v2.0/disk"] = apiResponse{body: `[]`}
	routes["/api/v2.0/alert/list"] = apiResponse{body: `[]`}
	routes["/api/v2.0/pool/dataset"] = apiResponse{body: `[]`}
	client := newLegacyRESTReportingClient(t, routes)
	t.Cleanup(client.Close)
	provider := NewLiveProviderForConnection(&APIFetcher{Client: client}, "pool-test")
	const poolPath = "/api/v2.0/pool"
	const missingMember = `[{"id":1,"name":"tank","status":"DEGRADED","topology":{"data":[
        {"type":"MIRROR","guid":"mirror","status":"DEGRADED","stats":{"size":1000,"allocated":400},"children":[
            {"type":"DISK","guid":"a","disk":"sda","status":"ONLINE"},
            {"type":"UNAVAIL_DISK","guid":"b","status":"UNAVAIL","unavail_disk":{"devname":"sdb"}}
        ]}
    ]}}]`
	checkPool := func(state string, severity storagehealth.RiskLevel, missing bool) {
		t.Helper()
		record := requirePoolRecord(t, provider.Records(), "tank")
		pool := record.Resource
		if record.SourceID != "system:pool-test/pool:tank" || pool.Storage == nil || pool.Storage.PoolHealth == nil {
			t.Fatalf("missing scoped pool health: %+v", record)
		}
		health := pool.Storage.PoolHealth
		if health.CanonicalState != state || health.Severity != severity ||
			poolHealthHasIncidentCode(pool.Incidents, "zfs_pool_state") != (state == "DEGRADED") ||
			poolHealthHasIncidentCode(pool.Incidents, "zfs_device_missing") != missing {
			t.Fatalf("want %s/%s missing=%t, got %+v %+v", state, severity, missing, health, pool.Incidents)
		}
		if pool.Metrics == nil || pool.Metrics.Disk == nil || pool.Metrics.Disk.Percent != 40 {
			t.Fatalf("lost pool usage: %+v", pool.Metrics)
		}
	}
	refresh := func(body string) {
		t.Helper()
		routes[poolPath] = apiResponse{body: body}
		if err := provider.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	refresh(poolResponseBody("DEGRADED"))
	checkPool("DEGRADED", storagehealth.RiskWarning, false)
	refresh(missingMember)
	checkPool("DEGRADED", storagehealth.RiskCritical, true)

	last := provider.Snapshot().CollectedAt
	routes[poolPath] = apiResponse{status: http.StatusForbidden, body: `{}`}
	if err := provider.Refresh(t.Context()); err == nil || !provider.Snapshot().CollectedAt.Equal(last) {
		t.Fatalf("failed pool read replaced accepted observation: %v", err)
	}
	checkPool("DEGRADED", storagehealth.RiskCritical, true)

	refresh(`[]`)
	records := provider.Records()
	host := requireRecordByNameAndType(t, records, "core-pool", unifiedresources.ResourceTypeAgent).Resource
	if len(provider.Snapshot().Pools) != 0 || host.Metrics == nil || host.Metrics.Disk != nil {
		t.Fatal("empty listing retained pool capacity")
	}
	for _, record := range records {
		if record.Resource.Storage != nil && record.Resource.Storage.Topology == "pool" {
			t.Fatalf("empty listing still published pool %s", record.SourceID)
		}
	}
	refresh(poolResponseBody("ONLINE"))
	checkPool("ONLINE", storagehealth.RiskHealthy, false)
}
