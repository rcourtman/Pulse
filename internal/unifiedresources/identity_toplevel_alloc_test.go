package unifiedresources

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestIdentityMatcherBucketTransitionsAndEquivalence(t *testing.T) {
	matcher := NewIdentityMatcher()
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("res-%02d", i)
		ident := ResourceIdentity{
			Hostnames:    []string{"shared-host.lan", fmt.Sprintf("unique-%02d.lan", i)},
			IPAddresses:  []string{"10.10.0.1", fmt.Sprintf("10.10.1.%d", i+1)},
			MACAddresses: []string{"aa:bb:cc:dd:ee:ff", fmt.Sprintf("aa:bb:cc:dd:ee:%02x", i)},
		}
		matcher.Add(id, ident)
		matcher.Add(id, ident)
	}

	queries := []struct {
		name     string
		identity ResourceIdentity
		minimum  float64
	}{
		{
			name:     "shared-bucket-high-confidence",
			identity: ResourceIdentity{Hostnames: []string{"shared-host.lan"}, IPAddresses: []string{"10.10.0.1"}, MACAddresses: []string{"aa:bb:cc:dd:ee:ff"}},
			minimum:  HighConfidenceThreshold,
		},
		{
			name:     "single-item-bucket-all-tiers",
			identity: ResourceIdentity{Hostnames: []string{"unique-07.lan"}, IPAddresses: []string{"10.10.1.8"}},
			minimum:  0,
		},
		{
			name:     "no-matches",
			identity: ResourceIdentity{Hostnames: []string{"missing.lan"}, IPAddresses: []string{"10.99.99.99"}, MACAddresses: []string{"00:11:22:33:44:55"}},
			minimum:  HighConfidenceThreshold,
		},
	}

	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			got := matcher.findCandidatesAtLeast(tc.identity, tc.minimum)
			allRef := matcher.findCandidatesReference(tc.identity)
			want := []MatchCandidate{}
			for _, cand := range allRef {
				if cand.Confidence >= tc.minimum {
					want = append(want, cand)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}

	miss := ResourceIdentity{Hostnames: []string{"missing.lan"}, IPAddresses: []string{"10.99.99.99"}, MACAddresses: []string{"00:11:22:33:44:55"}}
	missAllocs := testing.AllocsPerRun(100, func() {
		if got := matcher.findCandidatesAtLeast(miss, HighConfidenceThreshold); len(got) != 0 {
			t.Fatalf("unexpected candidates: %+v", got)
		}
	})
	if missAllocs != 0 {
		t.Fatalf("expected 0 allocs on miss findCandidatesAtLeast, got %.0f", missAllocs)
	}
}

func TestResolveTopLevelSystemsFastPathMatchesReference(t *testing.T) {
	now := time.Now().UTC()
	resources := []Resource{
		{
			ID:       "agent/pve-1",
			Type:     ResourceTypeAgent,
			Name:     "pve-1",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{MachineID: "mid-1", Hostnames: []string{"pve-1.home.arpa"}, IPAddresses: []string{"10.0.0.1"}, MACAddresses: []string{"00:11:22:33:44:01"}},
			Agent:    &AgentData{AgentID: "a-1", Hostname: "pve-1.home.arpa"},
		},
		{
			ID:       "proxmox/pve-1",
			Type:     ResourceTypeAgent,
			Name:     "pve-1",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{Hostnames: []string{"pve-1"}, IPAddresses: []string{"10.0.0.1"}},
			Proxmox:  &ProxmoxData{SourceID: "pve-1", NodeName: "pve-1"},
		},
		{
			ID:       "docker-host/app-1",
			Type:     ResourceTypeAgent,
			Name:     "app-1",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{Hostnames: []string{"app-1.lan"}, IPAddresses: []string{"10.0.0.20"}, MACAddresses: []string{"00:11:22:33:44:20"}},
			Docker:   &DockerData{HostSourceID: "dh-1", Hostname: "app-1.lan"},
		},
		{
			ID:       "pbs/pbs-1",
			Type:     ResourceTypePBS,
			Name:     "pbs-1",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{IPAddresses: []string{"10.0.0.30"}},
			PBS:      &PBSData{InstanceID: "pbs-1", HostURL: "https://pbs-1.home.arpa:8007"},
		},
		{
			ID:       "vm/ambig-1",
			Type:     ResourceTypeAgent,
			Name:     "ambig",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{Hostnames: []string{"dup.lan"}},
			Agent:    &AgentData{AgentID: "a-dup-1", Hostname: "dup.lan"},
		},
		{
			ID:       "vm/ambig-2",
			Type:     ResourceTypeAgent,
			Name:     "ambig-2",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{Hostnames: []string{"dup.lan"}},
			Agent:    &AgentData{AgentID: "a-dup-2", Hostname: "dup.lan"},
		},
		{
			ID:       "pbs/ambig-child",
			Type:     ResourceTypePBS,
			Name:     "ambig-child",
			Status:   StatusOnline,
			LastSeen: now,
			Identity: ResourceIdentity{Hostnames: []string{"dup.lan"}},
			PBS:      &PBSData{InstanceID: "pbs-dup", HostURL: "https://dup.lan:8007"},
		},
	}

	got := ResolveTopLevelSystems(resources)
	want := resolveTopLevelSystemsBeforeOwnerIndex(resources)
	if got.Count() != want.Count() {
		t.Fatalf("Count() = %d, want %d", got.Count(), want.Count())
	}
	for _, res := range resources {
		if got.GroupIDForResource(res) != want.GroupIDForResource(res) {
			t.Fatalf("GroupIDForResource(%q) = %q, want %q", res.ID, got.GroupIDForResource(res), want.GroupIDForResource(res))
		}
	}
	gotJSON, err := json.Marshal(got.records())
	if err != nil {
		t.Fatalf("marshal got records: %v", err)
	}
	wantJSON, err := json.Marshal(want.records())
	if err != nil {
		t.Fatalf("marshal want records: %v", err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("records mismatch:\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}
