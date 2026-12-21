package unifiedresources

import (
	"reflect"
	"testing"
	"time"
)

func TestSortResourcesByNameInPlaceCyclesAndStability(t *testing.T) {
	// Covers empty, singleton, already-ordered, reverse, single-cycle, multi-cycle,
	// and canonical tie-breaking stability (type + ID).
	cases := [][]Resource{
		nil,
		{},
		{{ID: "a", Type: ResourceTypeVM, Name: "only"}},
		{
			{ID: "1", Type: ResourceTypeAgent, Name: "alpha"},
			{ID: "2", Type: ResourceTypeAgent, Name: "beta"},
		},
		{
			{ID: "3", Type: ResourceTypeVM, Name: "zulu"},
			{ID: "2", Type: ResourceTypeVM, Name: "mike"},
			{ID: "1", Type: ResourceTypeVM, Name: "alpha"},
		},
		{
			// Multi-cycle: two swapped pairs plus fixed middle element plus tie-break by ID.
			{ID: "vm-b", Type: ResourceTypeVM, Name: "shared"},
			{ID: "vm-a", Type: ResourceTypeVM, Name: "shared"},
			{ID: "mid", Type: ResourceTypeAgent, Name: "middle"},
			{ID: "z", Type: ResourceTypeAgent, Name: "zeta"},
			{ID: "a", Type: ResourceTypeAgent, Name: "alfa"},
		},
	}

	for idx, tc := range cases {
		inPlace := make([]Resource, len(tc))
		copy(inPlace, tc)
		sortResourcesByName(inPlace)

		ptrs := make([]*Resource, len(tc))
		for i := range tc {
			copied := tc[i]
			ptrs[i] = &copied
		}
		sortResourcePtrsByName(ptrs)
		for i := range inPlace {
			if !reflect.DeepEqual(inPlace[i], *ptrs[i]) {
				t.Fatalf("case %d index %d mismatch: got %+v, want %+v", idx, i, inPlace[i], *ptrs[i])
			}
		}
	}
}

func TestAttachResourceHealthAndRefreshMetadataInPlaceParity(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	base := []Resource{
		{
			ID:       "agent:node-1",
			Type:     ResourceTypeAgent,
			Name:     "node-1",
			Status:   ResourceStatus("online"),
			LastSeen: now.Add(-10 * time.Second),
			Identity: ResourceIdentity{Hostnames: []string{"node-1", "NODE-1"}},
			Tags:     []string{"customer-data"},
		},
		{
			ID:       "vm:node-1:100",
			Type:     ResourceTypeVM,
			Name:     "web-01",
			Status:   ResourceStatus("running"),
			LastSeen: now.Add(-5 * time.Second),
			Identity: ResourceIdentity{Hostnames: []string{"web-01"}},
		},
	}

	for _, alerts := range [][]ResourceHealthAlert{
		nil,
		{{ResourceID: "vm:node-1:100", Level: "warning", Type: "cpu"}},
	} {
		copyHealth := AttachResourceHealth(base, alerts, now)
		inPlaceHealth := append([]Resource(nil), base...)
		AttachResourceHealthInPlace(inPlaceHealth, alerts, now)
		if !reflect.DeepEqual(inPlaceHealth, copyHealth) {
			t.Fatalf("AttachResourceHealthInPlace parity mismatch (alerts=%d)", len(alerts))
		}
	}

	copyMeta := RefreshCanonicalMetadataSlice(base)
	inPlaceMeta := append([]Resource(nil), base...)
	RefreshCanonicalMetadataInPlace(inPlaceMeta)
	if !reflect.DeepEqual(inPlaceMeta, copyMeta) {
		t.Fatalf("RefreshCanonicalMetadataInPlace parity mismatch")
	}
}
