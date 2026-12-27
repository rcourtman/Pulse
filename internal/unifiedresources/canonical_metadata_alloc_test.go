package unifiedresources

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestUniqueTrimmedExtendedStackParity(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		values []string
	}{
		{name: "empty", values: nil},
		{name: "blanks_only", values: []string{"", "   ", "\t\n"}},
		{name: "eight_items", values: []string{" a ", "A", "b", "c", "d", "e", "f", "g", "h"}},
		{name: "nine_items", values: []string{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8", "n9"}},
		{
			name: "twenty_four_items_with_dups",
			values: []string{
				" v1 ", "V1", "v2", "v3", "v4", "v5", "v6", "v7", "v8",
				"v9", "v10", "v11", "v12", "v13", "v14", "v15", "v16",
				"v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24", "v12",
			},
		},
		{
			name: "forty_items_with_unicode",
			values: func() []string {
				out := make([]string, 0, 44)
				for i := 0; i < 36; i++ {
					out = append(out, fmt.Sprintf("  Host-%02d ", i))
				}
				out = append(out, "host-05", "HOST-18", "café", "CAFÉ", "München", "münchen", "", "  ")
				return out
			}(),
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := uniqueTrimmedMapReference(tc.values...)
			got := uniqueTrimmed(tc.values...)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("uniqueTrimmed mismatch: got %v, want %v", got, want)
			}
		})
	}
}

func TestProxmoxGuestCanonicalIDParityAndAllocs(t *testing.T) {

	longInstance := "pve-" + strings.Repeat("cluster-node-", 28)
	inputs := []struct {
		rt       ResourceType
		instance string
		vmid     int
	}{
		{ResourceTypeVM, "pve-main", 100},
		{ResourceTypeSystemContainer, " pve-main ", 101},
		{ResourceTypeSystemContainer, "pve-edge", 99999},
		{ResourceTypeVM, longInstance, 4242},
		{ResourceTypeVM, "", 100},
		{ResourceTypeVM, "pve-main", 0},
		{ResourceTypeVM, "pve-main", -1},
	}

	for _, in := range inputs {
		key := ProxmoxGuestIdentityKey(in.instance, in.vmid)
		want := ""
		if key != "" {
			want = buildHashID(in.rt, "proxmox-guest:"+key)
		}
		got := ProxmoxGuestCanonicalID(in.rt, in.instance, in.vmid)
		if got != want {
			t.Fatalf("ProxmoxGuestCanonicalID(%q, %q, %d) = %q, want %q", in.rt, in.instance, in.vmid, got, want)
		}
	}

	var idSink string
	allocs := testing.AllocsPerRun(50, func() {
		idSink = ProxmoxGuestCanonicalID(ResourceTypeVM, "pve-cluster-a", 1042)
	})
	if idSink == "" {
		t.Fatal("expected non-empty ProxmoxGuestCanonicalID")
	}
	if allocs > 1 {
		t.Fatalf("ProxmoxGuestCanonicalID allocated %.0f times, want <= 1", allocs)
	}
}

func TestRefreshPlatformScopesParityAndIdempotence(t *testing.T) {

	cases := []struct {
		name     string
		resource Resource
		want     []string
	}{
		{
			name:     "empty",
			resource: Resource{Type: ResourceTypeVM},
			want:     nil,
		},
		{
			name: "all_known_sources_and_facets",
			resource: Resource{
				Type:    ResourceTypeNetworkEndpoint,
				Sources: []DataSource{SourceAgent, SourceProxmox, SourceDocker, SourcePBS, SourcePMG, SourceK8s, SourceTrueNAS, SourceVMware, SourceAvailability},
				Docker:  &DockerData{HostSourceID: proxmoxLXCDockerHostSourcePrefix + "101"},
				AvailabilityChecks: []AvailabilityData{
					{TargetID: "probe-1"},
				},
			},
			want: []string{"agent", "truenas", "proxmox-pve", "proxmox-pbs", "proxmox-pmg", "docker", "kubernetes", "vmware-vsphere", "availability"},
		},
		{
			name: "truenas_suppresses_docker_scope",
			resource: Resource{
				Type:    ResourceTypeAppContainer,
				Sources: []DataSource{SourceTrueNAS},
				TrueNAS: &TrueNASData{},
				Docker:  &DockerData{Image: "plex"},
			},
			want: []string{"truenas"},
		},
		{
			name: "lxc_docker_host_adds_proxmox_and_docker_even_with_truenas",
			resource: Resource{
				Type:    ResourceTypeAgent,
				TrueNAS: &TrueNASData{},
				Docker:  &DockerData{HostSourceID: proxmoxLXCDockerHostSourcePrefix + "pve1:105"},
			},
			want: []string{"truenas", "proxmox-pve", "docker"},
		},
		{
			name: "empty_availability_entry_ignored",
			resource: Resource{
				Type:               ResourceTypeVM,
				Availability:       &AvailabilityData{},
				AvailabilityChecks: []AvailabilityData{{}},
			},
			want: nil,
		},
		{
			name: "valid_endpoint_availability_without_target_id",
			resource: Resource{
				Type:         ResourceTypeVM,
				Availability: &AvailabilityData{Address: "10.0.0.5", Port: 443},
			},
			want: []string{"availability"},
		},
	}

	for _, tc := range cases {
		r := tc.resource
		RefreshPlatformScopes(&r)
		if !reflect.DeepEqual(r.PlatformScopes, tc.want) {
			t.Fatalf("%s: PlatformScopes = %v, want %v", tc.name, r.PlatformScopes, tc.want)
		}
		allocs := testing.AllocsPerRun(20, func() {
			RefreshPlatformScopes(&r)
		})
		if allocs != 0 {
			t.Fatalf("%s: second RefreshPlatformScopes allocated %.0f times, want 0", tc.name, allocs)
		}
	}
}

func TestRefreshPolicyMetadataParityAndIdempotence(t *testing.T) {

	parentID := "node-parent"
	cases := []struct {
		name     string
		resource Resource
	}{
		{
			name: "internal_workload",
			resource: Resource{
				ID:            "vm-100",
				Type:          ResourceTypeVM,
				Name:          "web-01",
				Status:        StatusOnline,
				Sources:       []DataSource{SourceProxmox, SourceAgent},
				ParentID:      &parentID,
				ChildCount:    2,
				IncidentCount: 1,
			},
		},
		{
			name: "sensitive_storage_with_full_identity",
			resource: Resource{
				ID:      "storage-1",
				Type:    ResourceTypeStorage,
				Name:    "vault-store",
				Tags:    []string{"pii"},
				Status:  StatusWarning,
				Sources: []DataSource{SourceTrueNAS, SourceAgent, SourceProxmox, SourceDocker, SourcePBS},
				Identity: ResourceIdentity{
					Hostnames:   []string{"nas.internal"},
					IPAddresses: []string{"10.0.0.20"},
				},
				Canonical: &CanonicalIdentity{
					PrimaryID: "truenas:nas",
					Aliases:   []string{"nas.internal"},
				},
				TrueNAS: &TrueNASData{
					Share: &TrueNASShare{Path: "/mnt/tank/private"},
				},
				IncidentCount:    2,
				IncidentSeverity: "critical",
			},
		},
		{
			name: "restricted_secret",
			resource: Resource{
				ID:     "secret-1",
				Type:   ResourceTypeK8sSecret,
				Name:   "db-creds",
				Status: StatusOnline,
				Storage: &StorageMeta{
					Path: "/var/run/secrets",
				},
			},
		},
	}

	for _, tc := range cases {
		r := tc.resource
		RefreshPolicyMetadata(&r)
		wantSummary := string(appendAISafeSummaryPtr(nil, &r, r.Policy.Sensitivity))
		if r.AISafeSummary != wantSummary {
			t.Fatalf("%s: AISafeSummary = %q, want %q", tc.name, r.AISafeSummary, wantSummary)
		}
		if r.Policy == nil {
			t.Fatalf("%s: expected non-nil Policy", tc.name)
		}
		policyPtr := r.Policy
		allocs := testing.AllocsPerRun(20, func() {
			RefreshPolicyMetadata(&r)
		})
		if allocs != 0 {
			t.Fatalf("%s: second RefreshPolicyMetadata allocated %.0f times, want 0", tc.name, allocs)
		}
		if r.Policy != policyPtr {
			t.Fatalf("%s: expected second RefreshPolicyMetadata to keep existing Policy pointer", tc.name)
		}
	}
}

func TestEnsureCanonicalMetadataFreshIdentityParity(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	checkAllMatchFullRefresh := func(t *testing.T, resources []Resource) {
		t.Helper()
		for i := range resources {
			copyResource := cloneResource(&resources[i])
			RefreshCanonicalMetadata(&copyResource)
			if !reflect.DeepEqual(resources[i].Canonical, copyResource.Canonical) {
				t.Fatalf("resource %s Canonical mismatch:\ngot:  %+v\nwant: %+v", resources[i].ID, resources[i].Canonical, copyResource.Canonical)
			}
			if !reflect.DeepEqual(resources[i].PlatformScopes, copyResource.PlatformScopes) {
				t.Fatalf("resource %s PlatformScopes mismatch: got %v, want %v", resources[i].ID, resources[i].PlatformScopes, copyResource.PlatformScopes)
			}
			if !reflect.DeepEqual(resources[i].Policy, copyResource.Policy) {
				t.Fatalf("resource %s Policy mismatch: got %+v, want %+v", resources[i].ID, resources[i].Policy, copyResource.Policy)
			}
			if resources[i].AISafeSummary != copyResource.AISafeSummary {
				t.Fatalf("resource %s AISafeSummary mismatch: got %q, want %q", resources[i].ID, resources[i].AISafeSummary, copyResource.AISafeSummary)
			}
		}
	}

	rr := NewRegistry(nil)
	rr.IngestResources([]Resource{
		{
			ID:       "vm-1",
			Type:     ResourceTypeVM,
			Name:     "app-vm",
			Status:   StatusOnline,
			Sources:  []DataSource{SourceProxmox},
			LastSeen: now,
			SourceStatus: map[DataSource]SourceStatus{
				SourceProxmox: {Status: "online", LastSeen: now},
			},
			Proxmox: &ProxmoxData{
				SourceID: "pve1:node1:100",
				Instance: "pve1",
				NodeName: "node1",
				VMID:     100,
			},
			Identity: ResourceIdentity{Hostnames: []string{"app-vm.local"}},
		},
		{
			ID:       "agent-1",
			Type:     ResourceTypeAgent,
			Name:     "docker-host",
			Status:   StatusOnline,
			Sources:  []DataSource{SourceAgent},
			LastSeen: now,
			Agent:    &AgentData{AgentID: "agent-1", Hostname: "docker-host"},
			Identity: ResourceIdentity{Hostnames: []string{"docker-host"}},
		},
	})
	list1, _, _ := rr.ListReadOnlyWithMetricsTargets()
	checkAllMatchFullRefresh(t, list1)

	rr.retainSupersededCanonicalIDs("vm-1", []string{"vm-legacy-1"})
	list2 := rr.List()
	checkAllMatchFullRefresh(t, list2)

	rr.retainSupersededCanonicalIDs("vm-1", []string{"vm-legacy-1"})
	list2b := rr.List()
	checkAllMatchFullRefresh(t, list2b)

	rr.MarkStale(now.Add(10*time.Minute), map[DataSource]time.Duration{SourceProxmox: time.Minute})
	list3 := rr.List()
	checkAllMatchFullRefresh(t, list3)

	rr.mu.Lock()
	rr.deferManualLinks = true
	rr.mu.Unlock()
	rr.applyDeferredManualLinks(nil)
	list4, _, _ := rr.ListReadOnlyWithMetricsTargets()
	checkAllMatchFullRefresh(t, list4)
}

func TestAttachResourceHealthInPlaceParity(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	staleBackup := now.Add(-14 * 24 * time.Hour)
	resources := []Resource{
		{
			ID:       "vm-ok",
			Type:     ResourceTypeVM,
			Status:   StatusOnline,
			LastSeen: now,
		},
		{
			ID:       "vm-off",
			Type:     ResourceTypeVM,
			Status:   ResourceStatus("stopped"),
			LastSeen: now,
		},
		{
			ID:       "node-offline",
			Type:     ResourceTypeAgent,
			Status:   StatusOffline,
			LastSeen: now,
		},
		{
			ID:       "vm-stale-backup",
			Type:     ResourceTypeVM,
			Status:   StatusOnline,
			LastSeen: now,
			Proxmox:  &ProxmoxData{LastBackup: staleBackup},
		},
		{
			ID:       "vm-alerted",
			Type:     ResourceTypeVM,
			Status:   StatusOnline,
			LastSeen: now,
		},
	}
	alerts := []ResourceHealthAlert{
		{ResourceID: "vm-alerted", Level: "warning", Type: "cpu"},
	}

	got := AttachResourceHealth(resources, alerts, now)
	for i := range resources {
		want := EvaluateResourceHealth(resources[i], alerts, now)
		if got[i].Health == nil {
			t.Fatalf("resource %s expected non-nil Health", resources[i].ID)
		}
		if !reflect.DeepEqual(*got[i].Health, want) {
			t.Fatalf("resource %s health mismatch: got %+v, want %+v", resources[i].ID, *got[i].Health, want)
		}
	}
	reasons := got[0].Health.Reasons
	if len(reasons) != 0 || cap(reasons) != 0 {
		t.Fatalf("HealthOK reasons slice len=%d cap=%d, want 0/0", len(got[0].Health.Reasons), cap(got[0].Health.Reasons))
	}
}
