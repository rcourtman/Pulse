package unifiedresources

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func stampInitialRateObservationsReference(resource *Resource, source DataSource) {
	if resource == nil || resource.Metrics == nil {
		return
	}
	observedAt := resource.LastSeen
	if source != "" && resource.SourceStatus != nil {
		if st, ok := resource.SourceStatus[source]; ok && !st.LastSeen.IsZero() {
			observedAt = st.LastSeen
		}
	}
	m := *resource.Metrics
	hydrateRateMetricObservations(&m)
	m.NetIn = stampRateMetricObservation(m.NetIn, source, observedAt)
	m.NetOut = stampRateMetricObservation(m.NetOut, source, observedAt)
	m.DiskRead = stampRateMetricObservation(m.DiskRead, source, observedAt)
	m.DiskWrite = stampRateMetricObservation(m.DiskWrite, source, observedAt)
	populateRateObservedAt(&m, resource.SourceStatus, observedAt)
	resource.Metrics = &m
}

func TestLazyParentBySourceAndDerivedResolution(t *testing.T) {
	rr := NewRegistry(nil)
	now := time.Now().UTC()

	parentNode := Resource{
		Type:     ResourceTypeAgent,
		Name:     "pve-1",
		Status:   StatusOnline,
		LastSeen: now,
		Proxmox:  &ProxmoxData{Instance: "pve-cluster", NodeName: "pve-1", ClusterName: "prod"},
	}
	nodeID := rr.ingest(SourceProxmox, "pve-cluster-pve-1", parentNode, ResourceIdentity{Hostnames: []string{"pve-1"}})

	blankParent := "   "
	vmID := rr.ingest(SourceProxmox, "vm-100", Resource{
		Type:     ResourceTypeVM,
		Name:     "web-1",
		Status:   StatusOnline,
		ParentID: &blankParent,
		LastSeen: now,
		Proxmox:  &ProxmoxData{Instance: "pve-cluster", NodeName: "pve-1", ClusterName: "prod"},
	}, ResourceIdentity{Hostnames: []string{"web-1"}})

	rr.mu.RLock()
	vm := rr.resources[vmID]
	rr.mu.RUnlock()
	if vm == nil {
		t.Fatalf("missing ingested VM")
	}
	if vm.parentBySource != nil {
		t.Fatalf("expected nil parentBySource when parent ID is blank, got %#v", vm.parentBySource)
	}
	rr.mu.Lock()
	resolved := rr.resolveCanonicalParentID(vm)
	rr.mu.Unlock()
	if resolved == nil || *resolved != nodeID {
		t.Fatalf("resolved parent = %v, want %q", resolved, nodeID)
	}

	customParent := "custom-parent"
	rr.setSourceParent(vm, SourceAgent, &customParent)
	if vm.parentBySource == nil || vm.parentBySource[SourceAgent] != customParent {
		t.Fatalf("expected lazy parentBySource entry, got %#v", vm.parentBySource)
	}
	rr.setSourceParent(vm, SourceAgent, nil)
	if _, ok := vm.parentBySource[SourceAgent]; ok {
		t.Fatalf("expected deleted parentBySource entry")
	}
}

func TestLookupProxmoxNodeParentSourceMappingAndAllocs(t *testing.T) {
	longPrefix := strings.Repeat("cluster-", 40)
	mapping := map[string]string{
		"pve-pve1":         "agent/pve1",
		"cluster-pve1":     "agent/cluster-pve1",
		"pve1":             "agent/bare-pve1",
		longPrefix + "-n1": "agent/long",
	}

	if got := lookupProxmoxNodeParentSourceMapping(mapping, " pve ", " pve1 "); got != "agent/pve1" {
		t.Fatalf("got %q, want agent/pve1", got)
	}
	if got := lookupProxmoxNodeParentSourceMapping(mapping, "", " pve1 "); got != "agent/bare-pve1" {
		t.Fatalf("got %q, want agent/bare-pve1", got)
	}
	if got := lookupProxmoxNodeParentSourceMapping(mapping, longPrefix, "n1"); got != "agent/long" {
		t.Fatalf("got %q, want agent/long", got)
	}

	allocs := testing.AllocsPerRun(100, func() {
		if got := lookupProxmoxNodeParentSourceMapping(mapping, "pve", "pve1"); got != "agent/pve1" {
			t.Fatalf("unexpected result %q", got)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on lookupProxmoxNodeParentSourceMapping, got %.0f", allocs)
	}

	rr := NewRegistry(nil)
	now := time.Now().UTC()
	nodeID := rr.ingest(SourceProxmox, "pve-pve1", Resource{
		Type:     ResourceTypeAgent,
		Name:     "pve1",
		Status:   StatusOnline,
		LastSeen: now,
		Proxmox:  &ProxmoxData{Instance: "pve", NodeName: "pve1", ClusterName: "cluster"},
	}, ResourceIdentity{Hostnames: []string{"pve1"}})
	vmRes := &Resource{
		ID:      "vm-1",
		Type:    ResourceTypeVM,
		Proxmox: &ProxmoxData{Instance: "pve", NodeName: "pve1", ClusterName: "cluster"},
	}
	resolveAllocs := testing.AllocsPerRun(100, func() {
		rr.mu.RLock()
		got := rr.resolveDerivedParentIDStringLocked(vmRes)
		rr.mu.RUnlock()
		if got != nodeID {
			t.Fatalf("got %q, want %q", got, nodeID)
		}
	})
	if resolveAllocs != 0 {
		t.Fatalf("expected 0 allocs on resolveDerivedParentIDStringLocked, got %.0f", resolveAllocs)
	}
}

func TestStampInitialRateObservationsMatchesReferenceAndAllocs(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	persisted := now.Add(-10 * time.Second)
	stamped := now.Add(-5 * time.Second)

	cloneInput := func(r Resource) Resource {
		out := cloneResource(&r)
		return out
	}

	cases := []struct {
		name     string
		resource Resource
		source   DataSource
	}{
		{
			name:     "cpu-only-no-rates",
			source:   SourceProxmox,
			resource: Resource{LastSeen: now, Metrics: &ResourceMetrics{CPU: &MetricValue{Percent: 10}}},
		},
		{
			name:   "stale-observed-at-nil-rate",
			source: SourceProxmox,
			resource: Resource{
				LastSeen: now,
				Metrics:  &ResourceMetrics{NetInObservedAt: &persisted},
			},
		},
		{
			name:   "mixed-persisted-and-fresh-rates",
			source: SourceProxmox,
			resource: Resource{
				LastSeen:     now,
				SourceStatus: map[DataSource]SourceStatus{SourceProxmox: {LastSeen: now.Add(-time.Second)}},
				Metrics: &ResourceMetrics{
					CPU:             &MetricValue{Percent: 20},
					NetIn:           &MetricValue{Percent: 100},
					NetInObservedAt: &persisted,
					NetOut:          &MetricValue{Percent: 200, Source: SourceAgent, ObservedAt: stamped},
					DiskRead:        &MetricValue{Percent: 300},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cloneInput(tc.resource)
			want := cloneInput(tc.resource)
			stampInitialRateObservations(&got, tc.source)
			stampInitialRateObservationsReference(&want, tc.source)
			if !reflect.DeepEqual(got.Metrics, want.Metrics) {
				t.Fatalf("metrics mismatch:\ngot:  %+v\nwant: %+v", got.Metrics, want.Metrics)
			}
		})
	}

	cpuOnly := Resource{LastSeen: now, Metrics: &ResourceMetrics{CPU: &MetricValue{Percent: 10}}}
	noRateAllocs := testing.AllocsPerRun(100, func() {
		stampInitialRateObservations(&cpuOnly, SourceProxmox)
	})
	if noRateAllocs != 0 {
		t.Fatalf("expected 0 allocs without rate metrics, got %.0f", noRateAllocs)
	}

	origNetIn := &MetricValue{Percent: 100}
	allRatesTemplate := &ResourceMetrics{
		NetIn:     origNetIn,
		NetOut:    &MetricValue{Percent: 200},
		DiskRead:  &MetricValue{Percent: 300},
		DiskWrite: &MetricValue{Percent: 400},
	}
	oneAllocRes := Resource{LastSeen: now, Metrics: allRatesTemplate}
	rateAllocs := testing.AllocsPerRun(100, func() {
		oneAllocRes.Metrics = allRatesTemplate
		stampInitialRateObservations(&oneAllocRes, SourceProxmox)
	})
	if rateAllocs > 1 {
		t.Fatalf("expected <= 1 alloc for packed rate stamping, got %.0f", rateAllocs)
	}
	if origNetIn.Source != "" {
		t.Fatalf("mutated caller input metric")
	}
}

func TestStaticSlicesAppendIsolation(t *testing.T) {
	s := singleDataSourceSlice(SourceProxmox)
	mutated := append(s, SourceAgent)
	if len(mutated) != 2 || mutated[1] != SourceAgent {
		t.Fatalf("unexpected appended slice: %v", mutated)
	}
	if again := singleDataSourceSlice(SourceProxmox); len(again) != 1 || again[0] != SourceProxmox {
		t.Fatalf("singleDataSourceSlice mutated: %v", again)
	}

	caps := proxmoxGuestLifecycleCapabilities("vm", "qemu", "running", false, "")
	mutCaps := append(caps, ResourceCapability{Name: "extra"})
	if len(mutCaps) != 4 {
		t.Fatalf("expected appended capabilities len 4, got %d", len(mutCaps))
	}
	if capsAgain := proxmoxGuestLifecycleCapabilities("vm", "qemu", "running", false, ""); len(capsAgain) != 3 {
		t.Fatalf("static capabilities length mutated: %d", len(capsAgain))
	}
}

func TestRefreshCanonicalIdentityIdempotentAndIsolation(t *testing.T) {
	res := Resource{
		ID:                     "vm-101",
		Type:                   ResourceTypeVM,
		Name:                   "web-1",
		SupersededCanonicalIDs: []string{"old-1", "old-2"},
		Identity:               ResourceIdentity{Hostnames: []string{"web-1.lan"}},
	}
	RefreshCanonicalIdentity(&res)
	if res.Canonical == nil || len(res.Canonical.Aliases) == 0 || len(res.Canonical.SupersededIDs) != 2 {
		t.Fatalf("unexpected initial canonical identity: %+v", res.Canonical)
	}
	initialPtr := res.Canonical

	// Mutating res.SupersededCanonicalIDs later must require re-evaluation, not corrupt prior Canonical.
	allocs := testing.AllocsPerRun(25, func() {
		RefreshCanonicalIdentity(&res)
	})
	if res.Canonical != initialPtr {
		t.Fatalf("expected idempotent RefreshCanonicalIdentity to preserve pointer")
	}
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on unchanged RefreshCanonicalIdentity, got %.0f", allocs)
	}

	// Appending onto Aliases or SupersededIDs must not corrupt adjacent slices.
	origSup := append([]string(nil), res.Canonical.SupersededIDs...)
	_ = append(res.Canonical.Aliases, "extra-alias")
	RefreshCanonicalIdentity(&res)
	if !reflect.DeepEqual(res.Canonical.SupersededIDs, origSup) {
		t.Fatalf("SupersededIDs changed after Aliases append: got %v want %v", res.Canonical.SupersededIDs, origSup)
	}

	// Exercise >8 total strings overflow path cleanly.
	for i := 0; i < 10; i++ {
		res.SupersededCanonicalIDs = append(res.SupersededCanonicalIDs, strings.Repeat("s", i+1))
	}
	RefreshCanonicalIdentity(&res)
	if res.Canonical == initialPtr || len(res.Canonical.SupersededIDs) != 12 || len(res.Canonical.Aliases) < 12 {
		t.Fatalf("expected overflow canonical rebuild with >=12 aliases/superseded, got %+v", res.Canonical)
	}
}

func TestHostSocketPeerRelationshipsAmbiguousAndEmptyCleanup(t *testing.T) {
	rr := NewRegistry(nil)
	now := time.Now().UTC()
	sourceHost := models.Host{
		ID:          "host-src",
		Hostname:    "host-src",
		DisplayName: "host-src",
		LastSeen:    now,
		ActivePeers: []models.HostNetworkPeer{
			{RemoteIP: "10.0.0.2", RemotePort: 443},
			{RemoteIP: "10.0.0.50", RemotePort: 5432},
		},
	}
	uniqueTarget := models.Host{
		ID:          "host-dst",
		Hostname:    "host-dst",
		DisplayName: "host-dst",
		LastSeen:    now,
		NetworkInterfaces: []models.HostNetworkInterface{
			{Addresses: []string{"10.0.0.2"}},
		},
	}
	sharedA := models.Host{
		ID:          "host-shared-a",
		Hostname:    "host-shared-a",
		DisplayName: "host-shared-a",
		LastSeen:    now,
		NetworkInterfaces: []models.HostNetworkInterface{
			{Addresses: []string{"10.0.0.50"}},
		},
	}
	sharedB := models.Host{
		ID:          "host-shared-b",
		Hostname:    "host-shared-b",
		DisplayName: "host-shared-b",
		LastSeen:    now,
		NetworkInterfaces: []models.HostNetworkInterface{
			{Addresses: []string{"10.0.0.50"}},
		},
	}

	rr.IngestSnapshot(models.StateSnapshot{
		Hosts:      []models.Host{sourceHost, uniqueTarget, sharedA, sharedB},
		LastUpdate: now,
	})

	srcID := rr.bySource[SourceAgent][normalizeSourceID("host-src")]
	dstID := rr.bySource[SourceAgent][normalizeSourceID("host-dst")]
	srcRes := rr.resources[srcID]
	if srcRes == nil || len(srcRes.Relationships) != 1 || srcRes.Relationships[0].TargetID != dstID {
		t.Fatalf("expected exactly 1 socket peer edge to %q (skipping ambiguous 10.0.0.50), got %+v", dstID, srcRes)
	}

	// Clearing peers must clean up the stale edge.
	sourceHost.ActivePeers = nil
	rr.IngestSnapshot(models.StateSnapshot{
		Hosts:      []models.Host{sourceHost, uniqueTarget, sharedA, sharedB},
		LastUpdate: now.Add(time.Second),
	})
	srcRes = rr.resources[rr.bySource[SourceAgent][normalizeSourceID("host-src")]]
	if len(srcRes.Relationships) != 0 {
		t.Fatalf("expected stale socket peer relationships cleared, got %+v", srcRes.Relationships)
	}
}

func TestStorageConsumerBucketMultipleCandidates(t *testing.T) {
	rr := NewRegistry(nil)
	now := time.Now().UTC()
	vm := models.VM{
		ID:       "pve:node1:100",
		VMID:     100,
		Name:     "vm-100",
		Node:     "node1",
		Instance: "pve",
		Type:     "qemu",
		Status:   "running",
		LastSeen: now,
		Disks:    []models.Disk{{Device: "local-lvm:vm-100-disk-0"}},
	}
	s1 := models.Storage{
		ID:       "pve:node1:local-lvm",
		Name:     "local-lvm",
		Node:     "node1",
		Instance: "pve",
		Type:     "lvmthin",
		Content:  "images",
		Status:   "available",
	}
	s2 := models.Storage{
		ID:       "pve:node2:local-lvm",
		Name:     "local-lvm",
		Node:     "node2",
		Instance: "pve",
		Type:     "lvmthin",
		Content:  "images",
		Status:   "available",
	}
	s3Ambiguous := models.Storage{
		ID:       "pve:node1:local-lvm-dup",
		Name:     "local-lvm",
		Node:     "node1",
		Instance: "pve",
		Type:     "lvmthin",
		Content:  "images",
		Status:   "available",
	}

	rr.IngestSnapshot(models.StateSnapshot{
		VMs:        []models.VM{vm},
		Storage:    []models.Storage{s1, s2},
		LastUpdate: now,
	})
	storageIndex := buildStorageConsumerIndex(rr.resources)
	matches := matchStorageConsumers(&Resource{
		Type:    ResourceTypeVM,
		Proxmox: &ProxmoxData{Instance: "pve", NodeName: "node1", Disks: []DiskInfo{{Device: "local-lvm:vm-100-disk-0"}}},
	}, storageIndex)
	if len(matches) != 1 || matches[rr.bySource[SourceProxmox][normalizeSourceID("pve:node1:local-lvm")]] != 1 {
		t.Fatalf("expected node1 local-lvm matched via 2-candidate bucket, got %+v", matches)
	}

	// Two candidates on the same node must be treated as ambiguous.
	rr.IngestSnapshot(models.StateSnapshot{
		VMs:        []models.VM{vm},
		Storage:    []models.Storage{s1, s2, s3Ambiguous},
		LastUpdate: now,
	})
	storageIndex = buildStorageConsumerIndex(rr.resources)
	matches = matchStorageConsumers(&Resource{
		Type:    ResourceTypeVM,
		Proxmox: &ProxmoxData{Instance: "pve", NodeName: "node1", Disks: []DiskInfo{{Device: "local-lvm:vm-100-disk-0"}}},
	}, storageIndex)
	if len(matches) != 0 {
		t.Fatalf("expected ambiguous same-node candidates to yield 0 matches, got %+v", matches)
	}
}
