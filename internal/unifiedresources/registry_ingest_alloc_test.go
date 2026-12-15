package unifiedresources

import (
	"reflect"
	"strings"
	"testing"
	"time"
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
