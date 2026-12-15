package websocket

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestResourceFrontendStructuralDiffCoversAllFields(t *testing.T) {
	t.Parallel()

	floatPtr := func(v float64) *float64 { return &v }
	int64Ptr := func(v int64) *int64 { return &v }
	ts1 := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	ts2 := time.Date(2026, 5, 1, 12, 5, 0, 0, time.FixedZone("EST", -5*3600))

	type fieldMutation struct {
		mutateA func(*models.ResourceFrontend)
		mutateB func(*models.ResourceFrontend)
	}

	cases := map[string]fieldMutation{
		"ID": {
			func(r *models.ResourceFrontend) { r.ID = "res-1" },
			func(r *models.ResourceFrontend) { r.ID = "res-1" },
		},
		"Type": {
			func(r *models.ResourceFrontend) { r.Type = "vm" },
			func(r *models.ResourceFrontend) { r.Type = "container" },
		},
		"Technology": {
			func(r *models.ResourceFrontend) { r.Technology = "qemu" },
			func(r *models.ResourceFrontend) { r.Technology = "lxc" },
		},
		"Name": {
			func(r *models.ResourceFrontend) { r.Name = "node-a" },
			func(r *models.ResourceFrontend) { r.Name = "node-b<&>" },
		},
		"DisplayName": {
			func(r *models.ResourceFrontend) { r.DisplayName = "Node A" },
			func(r *models.ResourceFrontend) { r.DisplayName = "Node B" },
		},
		"PlatformID": {
			func(r *models.ResourceFrontend) { r.PlatformID = "pve-1" },
			func(r *models.ResourceFrontend) { r.PlatformID = "pve-2" },
		},
		"PlatformType": {
			func(r *models.ResourceFrontend) { r.PlatformType = "proxmox" },
			func(r *models.ResourceFrontend) { r.PlatformType = "docker" },
		},
		"SourceType": {
			func(r *models.ResourceFrontend) { r.SourceType = "api" },
			func(r *models.ResourceFrontend) { r.SourceType = "agent" },
		},
		"Sources": {
			func(r *models.ResourceFrontend) { r.Sources = []string{"api"} },
			func(r *models.ResourceFrontend) { r.Sources = []string{"api", "agent"} },
		},
		"SourceStatus": {
			func(r *models.ResourceFrontend) { r.SourceStatus = json.RawMessage(`{"api":{"status":"online"}}`) },
			func(r *models.ResourceFrontend) {
				r.SourceStatus = json.RawMessage(`{"api":{"status":"stale"},"agent":{"status":"online"}}`)
			},
		},
		"ParentID": {
			func(r *models.ResourceFrontend) { r.ParentID = "parent-1" },
			func(r *models.ResourceFrontend) { r.ParentID = "parent-2" },
		},
		"ParentName": {
			func(r *models.ResourceFrontend) { r.ParentName = "pve1" },
			func(r *models.ResourceFrontend) { r.ParentName = "pve2" },
		},
		"ChildCount": {
			func(r *models.ResourceFrontend) { r.ChildCount = 3 },
			func(r *models.ResourceFrontend) { r.ChildCount = 7 },
		},
		"ClusterID": {
			func(r *models.ResourceFrontend) { r.ClusterID = "cluster-a" },
			func(r *models.ResourceFrontend) { r.ClusterID = "cluster-b" },
		},
		"Status": {
			func(r *models.ResourceFrontend) { r.Status = "online" },
			func(r *models.ResourceFrontend) { r.Status = "degraded" },
		},
		"CPU": {
			func(r *models.ResourceFrontend) { r.CPU = &models.ResourceMetricFrontend{Current: 12.5} },
			func(r *models.ResourceFrontend) {
				r.CPU = &models.ResourceMetricFrontend{Current: 45.5, Total: int64Ptr(8)}
			},
		},
		"Memory": {
			func(r *models.ResourceFrontend) {
				r.Memory = &models.ResourceMetricFrontend{
					Current: 50, Total: int64Ptr(1024), Used: int64Ptr(512),
					Observation: models.MemoryObservation{State: "current", Source: "agent", ObservedAt: ts1},
				}
			},
			func(r *models.ResourceFrontend) {
				r.Memory = &models.ResourceMetricFrontend{
					Current: 60, Total: int64Ptr(1024), Used: int64Ptr(614), Free: int64Ptr(410),
					Observation: models.MemoryObservation{State: "last-known", Source: "api", ObservedAt: ts2},
				}
			},
		},
		"Disk": {
			func(r *models.ResourceFrontend) {
				r.Disk = &models.ResourceMetricFrontend{Current: 20, Total: int64Ptr(100)}
			},
			func(r *models.ResourceFrontend) {
				r.Disk = &models.ResourceMetricFrontend{Current: 25, Total: int64Ptr(100), Used: int64Ptr(25)}
			},
		},
		"Network": {
			func(r *models.ResourceFrontend) {
				r.Network = &models.ResourceNetworkFrontend{RXBytes: 100, TXBytes: 200}
			},
			func(r *models.ResourceFrontend) {
				r.Network = &models.ResourceNetworkFrontend{RXBytes: 150, TXBytes: 200, RXObservedAt: 99}
			},
		},
		"DiskIO": {
			func(r *models.ResourceFrontend) {
				r.DiskIO = &models.ResourceDiskIOFrontend{ReadRate: int64Ptr(10), ReadObservedAt: 5}
			},
			func(r *models.ResourceFrontend) {
				r.DiskIO = &models.ResourceDiskIOFrontend{WriteRate: int64Ptr(20), WriteObservedAt: 6}
			},
		},
		"Temperature": {
			func(r *models.ResourceFrontend) { r.Temperature = floatPtr(42.5) },
			func(r *models.ResourceFrontend) { r.Temperature = floatPtr(51.25) },
		},
		"Uptime": {
			func(r *models.ResourceFrontend) { r.Uptime = int64Ptr(100) },
			func(r *models.ResourceFrontend) { r.Uptime = int64Ptr(200) },
		},
		"Tags": {
			func(r *models.ResourceFrontend) { r.Tags = []string{"prod"} },
			func(r *models.ResourceFrontend) { r.Tags = []string{} },
		},
		"Labels": {
			func(r *models.ResourceFrontend) { r.Labels = map[string]string{"env": "prod", "keep": "same"} },
			func(r *models.ResourceFrontend) {
				r.Labels = map[string]string{"env": "stage", "added": "x<&>", "keep": "same"}
			},
		},
		"CustomURL": {
			func(r *models.ResourceFrontend) { r.CustomURL = "https://a.example" },
			func(r *models.ResourceFrontend) { r.CustomURL = "https://b.example" },
		},
		"LastSeen": {
			func(r *models.ResourceFrontend) { r.LastSeen = 1000 },
			func(r *models.ResourceFrontend) { r.LastSeen = 2000 },
		},
		"Health": {
			func(r *models.ResourceFrontend) { r.Health = json.RawMessage(`{"verdict":"ok","reasons":[]}`) },
			func(r *models.ResourceFrontend) {
				r.Health = json.RawMessage(`{"verdict":"stale","reasons":[{"code":"stale","detail":"1m"}]}`)
			},
		},
		"IncidentCount": {
			func(r *models.ResourceFrontend) { r.IncidentCount = 1 },
			func(r *models.ResourceFrontend) { r.IncidentCount = 2 },
		},
		"IncidentCode": {
			func(r *models.ResourceFrontend) { r.IncidentCode = "cpu_high" },
			func(r *models.ResourceFrontend) { r.IncidentCode = "mem_high" },
		},
		"IncidentSeverity": {
			func(r *models.ResourceFrontend) { r.IncidentSeverity = "warning" },
			func(r *models.ResourceFrontend) { r.IncidentSeverity = "critical" },
		},
		"IncidentSummary": {
			func(r *models.ResourceFrontend) { r.IncidentSummary = "High CPU" },
			func(r *models.ResourceFrontend) { r.IncidentSummary = "High Mem" },
		},
		"IncidentCategory": {
			func(r *models.ResourceFrontend) { r.IncidentCategory = "compute" },
			func(r *models.ResourceFrontend) { r.IncidentCategory = "storage" },
		},
		"IncidentLabel": {
			func(r *models.ResourceFrontend) { r.IncidentLabel = "CPU" },
			func(r *models.ResourceFrontend) { r.IncidentLabel = "Memory" },
		},
		"IncidentPriority": {
			func(r *models.ResourceFrontend) { r.IncidentPriority = 1 },
			func(r *models.ResourceFrontend) { r.IncidentPriority = 3 },
		},
		"IncidentImpactSummary": {
			func(r *models.ResourceFrontend) { r.IncidentImpactSummary = "Degraded" },
			func(r *models.ResourceFrontend) { r.IncidentImpactSummary = "Offline" },
		},
		"IncidentUrgency": {
			func(r *models.ResourceFrontend) { r.IncidentUrgency = "soon" },
			func(r *models.ResourceFrontend) { r.IncidentUrgency = "now" },
		},
		"IncidentAction": {
			func(r *models.ResourceFrontend) { r.IncidentAction = "inspect" },
			func(r *models.ResourceFrontend) { r.IncidentAction = "restart" },
		},
		"Identity": {
			func(r *models.ResourceFrontend) {
				r.Identity = &models.ResourceIdentityFrontend{Hostname: "h1", IPs: []string{"10.0.0.1"}}
			},
			func(r *models.ResourceFrontend) {
				r.Identity = &models.ResourceIdentityFrontend{Hostname: "h1", MachineID: "m1", IPs: []string{}}
			},
		},
		"DiscoveryTarget": {
			func(r *models.ResourceFrontend) { r.DiscoveryTarget = json.RawMessage(`{"agentId":"a1"}`) },
			func(r *models.ResourceFrontend) { r.DiscoveryTarget = json.RawMessage(`{"agentId":"a2"}`) },
		},
		"MetricsTarget": {
			func(r *models.ResourceFrontend) { r.MetricsTarget = json.RawMessage(`{"resourceId":"m1"}`) },
			func(r *models.ResourceFrontend) { r.MetricsTarget = json.RawMessage(`{"resourceId":"m2"}`) },
		},
		"Canonical": {
			func(r *models.ResourceFrontend) { r.Canonical = json.RawMessage(`{"primaryId":"c1"}`) },
			func(r *models.ResourceFrontend) { r.Canonical = json.RawMessage(`{"primaryId":"c2","aliases":["a1"]}`) },
		},
		"Policy": {
			func(r *models.ResourceFrontend) { r.Policy = json.RawMessage(`{"mode":"read-only"}`) },
			func(r *models.ResourceFrontend) { r.Policy = json.RawMessage(`{"mode":"full"}`) },
		},
		"AISafeSummary": {
			func(r *models.ResourceFrontend) { r.AISafeSummary = "safe<&>" },
			func(r *models.ResourceFrontend) { r.AISafeSummary = "restricted" },
		},
		"Capabilities": {
			func(r *models.ResourceFrontend) { r.Capabilities = json.RawMessage(`[{"name":"restart"}]`) },
			func(r *models.ResourceFrontend) { r.Capabilities = json.RawMessage(`[{"name":"stop"}]`) },
		},
		"CapabilitiesRef": {
			func(r *models.ResourceFrontend) { r.CapabilitiesRef = "cap-1" },
			func(r *models.ResourceFrontend) { r.CapabilitiesRef = "cap-2" },
		},
		"ActionReadinessRef": {
			func(r *models.ResourceFrontend) { r.ActionReadinessRef = "act-1" },
			func(r *models.ResourceFrontend) { r.ActionReadinessRef = "act-2" },
		},
		"PolicyRef": {
			func(r *models.ResourceFrontend) { r.PolicyRef = "pol-1" },
			func(r *models.ResourceFrontend) { r.PolicyRef = "pol-2" },
		},
		"AISafeSummaryRef": {
			func(r *models.ResourceFrontend) { r.AISafeSummaryRef = "sum-1" },
			func(r *models.ResourceFrontend) { r.AISafeSummaryRef = "sum-2" },
		},
		"Relationships": {
			func(r *models.ResourceFrontend) {
				r.Relationships = json.RawMessage(`[{"type":"hosted_on","targetId":"n1"}]`)
			},
			func(r *models.ResourceFrontend) {
				r.Relationships = json.RawMessage(`[{"type":"hosted_on","targetId":"n2"}]`)
			},
		},
		"RecentChanges": {
			func(r *models.ResourceFrontend) { r.RecentChanges = json.RawMessage(`[{"id":"c1"}]`) },
			func(r *models.ResourceFrontend) { r.RecentChanges = json.RawMessage(`[{"id":"c2"}]`) },
		},
		"FacetCounts": {
			func(r *models.ResourceFrontend) { r.FacetCounts = json.RawMessage(`{"alerts":1}`) },
			func(r *models.ResourceFrontend) { r.FacetCounts = json.RawMessage(`{"alerts":0}`) },
		},
		"Incidents": {
			func(r *models.ResourceFrontend) { r.Incidents = json.RawMessage(`[{"id":"i1"}]`) },
			func(r *models.ResourceFrontend) { r.Incidents = json.RawMessage(`[{"id":"i2"}]`) },
		},
		"Proxmox": {
			func(r *models.ResourceFrontend) { r.Proxmox = json.RawMessage(`{"vmid":100}`) },
			func(r *models.ResourceFrontend) { r.Proxmox = json.RawMessage(`{"vmid":101,"lock":"backup"}`) },
		},
		"Storage": {
			func(r *models.ResourceFrontend) { r.Storage = json.RawMessage(`{"pool":"rpool"}`) },
			func(r *models.ResourceFrontend) { r.Storage = json.RawMessage(`{"pool":"tank"}`) },
		},
		"Agent": {
			func(r *models.ResourceFrontend) { r.Agent = json.RawMessage(`{"agentId":"a1"}`) },
			func(r *models.ResourceFrontend) { r.Agent = json.RawMessage(`{"agentId":"a1","version":"2"}`) },
		},
		"Docker": {
			func(r *models.ResourceFrontend) { r.Docker = json.RawMessage(`{"state":"running"}`) },
			func(r *models.ResourceFrontend) { r.Docker = json.RawMessage(`{"state":"exited"}`) },
		},
		"PBS": {
			func(r *models.ResourceFrontend) { r.PBS = json.RawMessage(`{"instanceId":"pbs1"}`) },
			func(r *models.ResourceFrontend) { r.PBS = json.RawMessage(`{"instanceId":"pbs2"}`) },
		},
		"PMG": {
			func(r *models.ResourceFrontend) { r.PMG = json.RawMessage(`{"instanceId":"pmg1"}`) },
			func(r *models.ResourceFrontend) { r.PMG = json.RawMessage(`{"instanceId":"pmg2"}`) },
		},
		"Kubernetes": {
			func(r *models.ResourceFrontend) { r.Kubernetes = json.RawMessage(`{"clusterId":"k1"}`) },
			func(r *models.ResourceFrontend) { r.Kubernetes = json.RawMessage(`{"clusterId":"k2"}`) },
		},
		"PhysicalDisk": {
			func(r *models.ResourceFrontend) { r.PhysicalDisk = json.RawMessage(`{"model":"NVMe"}`) },
			func(r *models.ResourceFrontend) { r.PhysicalDisk = json.RawMessage(`{"model":"SSD"}`) },
		},
		"Ceph": {
			func(r *models.ResourceFrontend) { r.Ceph = json.RawMessage(`{"fsid":"f1"}`) },
			func(r *models.ResourceFrontend) { r.Ceph = json.RawMessage(`{"fsid":"f2"}`) },
		},
		"TrueNAS": {
			func(r *models.ResourceFrontend) { r.TrueNAS = json.RawMessage(`{"pool":"z1"}`) },
			func(r *models.ResourceFrontend) { r.TrueNAS = json.RawMessage(`{"pool":"z2"}`) },
		},
		"VMware": {
			func(r *models.ResourceFrontend) { r.VMware = json.RawMessage(`{"host":"esx1"}`) },
			func(r *models.ResourceFrontend) { r.VMware = json.RawMessage(`{"host":"esx2"}`) },
		},
		"Availability": {
			func(r *models.ResourceFrontend) { r.Availability = json.RawMessage(`{"enabled":true}`) },
			func(r *models.ResourceFrontend) { r.Availability = json.RawMessage(`{"enabled":false}`) },
		},
		"AvailabilityChecks": {
			func(r *models.ResourceFrontend) { r.AvailabilityChecks = json.RawMessage(`[{"id":"chk1"}]`) },
			func(r *models.ResourceFrontend) { r.AvailabilityChecks = json.RawMessage(`[{"id":"chk2"}]`) },
		},
		"VirtualMachine": {
			func(r *models.ResourceFrontend) { r.VirtualMachine = json.RawMessage(`{"vmid":1}`) },
			func(r *models.ResourceFrontend) { r.VirtualMachine = json.RawMessage(`{"vmid":2}`) },
		},
		"PlatformData": {
			func(r *models.ResourceFrontend) { r.PlatformData = json.RawMessage(`{"k":"v1"}`) },
			func(r *models.ResourceFrontend) { r.PlatformData = json.RawMessage(`{"k":"v2"}`) },
		},
	}

	rt := reflect.TypeOf(models.ResourceFrontend{})
	if len(cases) != rt.NumField() {
		t.Fatalf("field coverage mismatch: tested %d fields, ResourceFrontend has %d", len(cases), rt.NumField())
	}
	for i := 0; i < rt.NumField(); i++ {
		if _, ok := cases[rt.Field(i).Name]; !ok {
			t.Fatalf("missing test case for ResourceFrontend.%s", rt.Field(i).Name)
		}
	}

	assertDiffParity := func(label string, prev, curr models.ResourceFrontend) {
		t.Helper()
		prevRaw, err := json.Marshal(&prev)
		if err != nil {
			t.Fatalf("%s marshal prev: %v", label, err)
		}
		currRaw, err := json.Marshal(&curr)
		if err != nil {
			t.Fatalf("%s marshal curr: %v", label, err)
		}
		wantPatch, err := createJSONMergePatch(prevRaw, currRaw)
		if err != nil {
			t.Fatalf("%s createJSONMergePatch: %v", label, err)
		}
		gotPatch, changed, err := diffResourceFrontend(&prev, &curr)
		if err != nil {
			t.Fatalf("%s diffResourceFrontend: %v", label, err)
		}
		wantChanged := !bytes.Equal(wantPatch, []byte(`{}`))
		if changed != wantChanged {
			t.Fatalf("%s changed=%v, want %v (wantPatch=%s gotPatch=%s)", label, changed, wantChanged, wantPatch, gotPatch)
		}
		if !changed {
			return
		}
		wantVal, err := decodeJSONMergeValue(wantPatch)
		if err != nil {
			t.Fatalf("%s decode want: %v (%s)", label, err, wantPatch)
		}
		gotVal, err := decodeJSONMergeValue(gotPatch)
		if err != nil {
			t.Fatalf("%s decode got: %v (%s)", label, err, gotPatch)
		}
		if !reflect.DeepEqual(gotVal, wantVal) {
			t.Fatalf("%s patch mismatch:\nwant: %s\ngot:  %s", label, wantPatch, gotPatch)
		}
	}

	for name, tc := range cases {
		base := models.ResourceFrontend{ID: "res-1"}
		a := base
		tc.mutateA(&a)
		b := base
		tc.mutateB(&b)

		assertDiffParity(name+"/zero->A", base, a)
		assertDiffParity(name+"/A->A", a, a)
		assertDiffParity(name+"/A->B", a, b)
		assertDiffParity(name+"/B->zero", b, base)
	}
}

func TestHubClientStateSnapshotDeltaMatchesGenericPath(t *testing.T) {
	t.Parallel()
	step1 := benchmarkFrontendState(6)
	step1.Resources[0].Tags = []string{"prod"}
	step1.Resources[0].Labels = map[string]string{"app": "api", "env": "prod"}
	step1.Resources[0].PlatformData = json.RawMessage(`{"k":"<v1&>"}`)

	step2 := models.EmptyStateFrontend()
	step2.LastUpdate = 200
	step2.Resources = append([]models.ResourceFrontend(nil), step1.Resources[:5]...) // remove 6th
	step2.Resources[0].LastSeen = 200
	step2.Resources[0].CPU = &models.ResourceMetricFrontend{Current: 77.5}
	step2.Resources[0].Labels = map[string]string{"app": "api", "team": "infra"} // env deleted, team added
	step2.Resources[0].Tags = []string{}                                         // empty slice != nil
	step2.Resources[0].PlatformData = json.RawMessage(`{"k":"<v2&>"}`)
	step2.Resources = append(step2.Resources, models.ResourceFrontend{
		ID: "new-row", Type: "vm", Name: "new-row", DisplayName: "new-row",
		PlatformID: "p1", PlatformType: "proxmox", SourceType: "api", Status: "online", LastSeen: 200,
	})
	// Swap order of row 1 and row 2.
	step2.Resources[1], step2.Resources[2] = step2.Resources[2], step2.Resources[1]

	hubSnap1, err := buildHubClientStateSnapshot(step1)
	if err != nil {
		t.Fatalf("hubSnap1: %v", err)
	}
	hubSnap2, err := buildHubClientStateSnapshot(&step2)
	if err != nil {
		t.Fatalf("hubSnap2: %v", err)
	}
	genSnap1, err := buildGenericClientStateSnapshot(step1)
	if err != nil {
		t.Fatalf("genSnap1: %v", err)
	}
	genSnap2, err := buildGenericClientStateSnapshot(step2)
	if err != nil {
		t.Fatalf("genSnap2: %v", err)
	}

	hubDelta, err := buildClientStateDelta(hubSnap1, hubSnap2)
	if err != nil {
		t.Fatalf("hubDelta: %v", err)
	}
	genDelta, err := buildClientStateDelta(genSnap1, genSnap2)
	if err != nil {
		t.Fatalf("genDelta: %v", err)
	}
	hubBytes, err := json.Marshal(hubDelta)
	if err != nil {
		t.Fatal(err)
	}
	genBytes, err := json.Marshal(genDelta)
	if err != nil {
		t.Fatal(err)
	}
	hubDecoded, err := decodeJSONMergeValue(hubBytes)
	if err != nil {
		t.Fatal(err)
	}
	genDecoded, err := decodeJSONMergeValue(genBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hubDecoded, genDecoded) {
		t.Fatalf("hub delta != generic delta:\nwant: %s\ngot:  %s", genBytes, hubBytes)
	}

	// Verify mixed generic + hub snapshot fallback.
	mixedDelta, err := buildClientStateDelta(genSnap1, hubSnap2)
	if err != nil {
		t.Fatalf("mixedDelta: %v", err)
	}
	mixedBytes, _ := json.Marshal(mixedDelta)
	mixedDecoded, _ := decodeJSONMergeValue(mixedBytes)
	if !reflect.DeepEqual(mixedDecoded, genDecoded) {
		t.Fatalf("mixed delta != generic delta:\nwant: %s\ngot:  %s", genBytes, mixedBytes)
	}

	// Verify NaN/missing/duplicate validation errors at snapshot build time.
	bad := benchmarkFrontendState(2)
	bad.Resources[0].CPU.Current = math.NaN()
	if _, err := buildHubClientStateSnapshot(bad); err == nil {
		t.Fatal("expected NaN error")
	}
	bad.Resources[0].CPU.Current = 0
	bad.Resources[1].ID = ""
	if _, err := buildHubClientStateSnapshot(bad); err == nil {
		t.Fatal("expected missing id error")
	}
	bad.Resources[1].ID = bad.Resources[0].ID
	if _, err := buildHubClientStateSnapshot(bad); err == nil {
		t.Fatal("expected duplicate id error")
	}
}

func TestHubClientStateSnapshotOwnsMutableSource(t *testing.T) {
	t.Parallel()
	state := benchmarkFrontendState(2)
	state.Resources[0].Labels = map[string]string{"label": "original"}
	state.Resources[0].Tags = []string{"original"}
	snap1, err := buildHubClientStateSnapshot(state)
	if err != nil {
		t.Fatal(err)
	}
	cleanCopy := benchmarkFrontendState(2)
	cleanCopy.Resources[0].Labels = map[string]string{"label": "original"}
	cleanCopy.Resources[0].Tags = []string{"original"}
	snap2, err := buildHubClientStateSnapshot(cleanCopy)
	if err != nil {
		t.Fatal(err)
	}

	// Mutate original state slices/maps/pointers after snapshot capture.
	state.Resources[0].ID = "different"
	state.Resources[0].CPU.Current = 99
	state.Resources[0].Labels["label"] = "mutated"
	state.Resources[0].Tags[0] = "mutated"

	delta, err := buildClientStateDelta(snap1, snap2)
	if err != nil {
		t.Fatal(err)
	}
	if len(delta) != 0 {
		t.Fatalf("caller mutation leaked into captured snapshot: %+v", delta)
	}
}

func TestHubClientStateSnapshotLabelSlabAndFallbackParity(t *testing.T) {
	t.Parallel()

	makeManyLabels := func(count int, mutateKey string, mutateVal string) map[string]string {
		m := make(map[string]string, count)
		for i := count - 1; i >= 0; i-- {
			k := fmt.Sprintf("k-%02d", i)
			m[k] = fmt.Sprintf("v-%02d", i)
		}
		if mutateKey != "" {
			if mutateVal == "" {
				delete(m, mutateKey)
			} else {
				m[mutateKey] = mutateVal
			}
		}
		return m
	}

	makeState := func(labels []map[string]string) models.StateFrontend {
		s := benchmarkFrontendState(len(labels))
		s.LastUpdate = 100
		for i, lbl := range labels {
			s.Resources[i].Labels = lbl
			s.Resources[i].Tags = []string{fmt.Sprintf("tag-%d", i)}
			s.Resources[i].Sources = []string{"proxmox"}
			s.Resources[i].Identity = &models.ResourceIdentityFrontend{IPs: []string{fmt.Sprintf("10.0.0.%d", i+1)}}
		}
		return s
	}

	prevState := makeState([]map[string]string{
		nil,
		{},
		{"a": "1"},
		{"b": "2", "a": "1"},
		makeManyLabels(20, "", ""),
	})
	currState := makeState([]map[string]string{
		{},
		nil,
		{"b": "2"},
		{"b": "20", "c": "3"},
		makeManyLabels(20, "k-05", "updated"),
	})
	// Also verify an inserted row preserves Labels in marshalFrontendResource.
	currState.Resources = append(currState.Resources, currState.Resources[2])
	currState.Resources[len(currState.Resources)-1].ID = "res-inserted"
	currState.Resources[len(currState.Resources)-1].Labels = map[string]string{"z": "9", "a": "1"}

	hubPrev, err := buildHubClientStateSnapshot(prevState)
	if err != nil {
		t.Fatalf("buildHubClientStateSnapshot(prev): %v", err)
	}
	hubCurr, err := buildHubClientStateSnapshot(currState)
	if err != nil {
		t.Fatalf("buildHubClientStateSnapshot(curr): %v", err)
	}
	genPrev, err := buildClientStateSnapshot(prevState)
	if err != nil {
		t.Fatalf("buildClientStateSnapshot(prev): %v", err)
	}
	genCurr, err := buildClientStateSnapshot(currState)
	if err != nil {
		t.Fatalf("buildClientStateSnapshot(curr): %v", err)
	}

	hubDelta, err := buildClientStateDelta(hubPrev, hubCurr)
	if err != nil {
		t.Fatalf("buildClientStateDelta(hub): %v", err)
	}
	genDelta, err := buildClientStateDelta(genPrev, genCurr)
	if err != nil {
		t.Fatalf("buildClientStateDelta(generic): %v", err)
	}
	hubJSON, err := json.Marshal(hubDelta)
	if err != nil {
		t.Fatal(err)
	}
	genJSON, err := json.Marshal(genDelta)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(hubJSON, genJSON) {
		t.Fatalf("hub label slab delta mismatch vs generic:\nhub=%s\ngen=%s", hubJSON, genJSON)
	}

	// Verify mixed-mode fallback (ensureRawResources) reproduces nil/{}/populated Labels identically.
	rawHub, err := hubCurr.ensureRawResources()
	if err != nil {
		t.Fatalf("ensureRawResources: %v", err)
	}
	rawGen, err := genCurr.ensureRawResources()
	if err != nil {
		t.Fatalf("genCurr ensureRawResources: %v", err)
	}
	if len(rawHub) != len(rawGen) {
		t.Fatalf("ensureRawResources len=%d, want %d", len(rawHub), len(rawGen))
	}
	for id, want := range rawGen {
		if !bytes.Equal(rawHub[id], want) {
			t.Fatalf("ensureRawResources[%s]=%s, want %s", id, rawHub[id], want)
		}
	}

	// Verify caller slice appends and empty-map insertion do not mutate captured hubPrev.
	prevRef, err := buildHubClientStateSnapshot(makeState([]map[string]string{
		nil,
		{},
		{"a": "1"},
		{"b": "2", "a": "1"},
		makeManyLabels(20, "", ""),
	}))
	if err != nil {
		t.Fatal(err)
	}
	prevState.Resources[0].Tags = append(prevState.Resources[0].Tags, "MUTATED")
	prevState.Resources[0].Sources = append(prevState.Resources[0].Sources, "MUTATED")
	prevState.Resources[0].Identity.IPs = append(prevState.Resources[0].Identity.IPs, "10.9.9.9")
	prevState.Resources[1].Labels["late"] = "leak"

	leakDelta, err := buildClientStateDelta(hubPrev, prevRef)
	if err != nil {
		t.Fatalf("leakDelta: %v", err)
	}
	if len(leakDelta) != 0 {
		t.Fatalf("caller slice/empty-map mutation leaked into hubPrev: %+v", leakDelta)
	}
}
