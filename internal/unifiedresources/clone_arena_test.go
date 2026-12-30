package unifiedresources

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func buildAISafeSummaryReference(resource Resource, sensitivity ResourceSensitivity) string {
	parts := []string{
		fmt.Sprintf("%s resource", resourceSummaryTypeForType(resource.Type)),
	}

	if status := strings.TrimSpace(string(resource.Status)); status != "" {
		parts = append(parts, "status "+status)
	}

	if len(resource.Sources) > 0 {
		sources := make([]string, 0, len(resource.Sources))
		for _, source := range resource.Sources {
			if trimmed := strings.TrimSpace(string(source)); trimmed != "" {
				sources = append(sources, trimmed)
			}
		}
		sort.Strings(sources)
		sources = uniqueTrimmed(sources...)
		if len(sources) > 0 {
			parts = append(parts, "sources "+strings.Join(sources, "+"))
		}
	}

	if resource.ParentID != nil && strings.TrimSpace(*resource.ParentID) != "" {
		parts = append(parts, "linked to parent resource")
	}
	if resource.ChildCount > 0 {
		parts = append(parts, fmt.Sprintf("%d child resources", resource.ChildCount))
	}
	if resource.IncidentCount > 0 {
		incidentText := fmt.Sprintf("%d incident", resource.IncidentCount)
		if resource.IncidentCount != 1 {
			incidentText += "s"
		}
		if severity := strings.TrimSpace(string(resource.IncidentSeverity)); severity != "" {
			incidentText += ", " + severity + " severity"
		}
		parts = append(parts, incidentText)
	}

	switch sensitivity {
	case ResourceSensitivitySensitive, ResourceSensitivityRestricted:
		parts = append(parts, resourceAISafeSummaryPolicySuffix(sensitivity))
	}

	return strings.Join(parts, "; ")
}

func TestBuildAISafeSummaryMatchesReference(t *testing.T) {
	parent := "node/pve-1"
	blank := "   "
	cases := []struct {
		name        string
		resource    Resource
		sensitivity ResourceSensitivity
	}{
		{
			name:        "minimal",
			resource:    Resource{Type: ResourceTypeVM, Status: "running", Sources: []DataSource{SourceProxmox}},
			sensitivity: ResourceSensitivityInternal,
		},
		{
			name: "multi-source-dedup-and-incidents",
			resource: Resource{
				Type:             ResourceTypeAppContainer,
				Status:           " degraded ",
				Sources:          []DataSource{SourceDocker, "docker", SourceAgent, " ", SourceProxmox},
				ParentID:         &parent,
				ChildCount:       3,
				IncidentCount:    2,
				IncidentSeverity: "critical",
			},
			sensitivity: ResourceSensitivitySensitive,
		},
		{
			name: "single-incident-blank-parent-many-sources",
			resource: Resource{
				Type:          ResourceTypePod,
				Sources:       []DataSource{SourceK8s, SourceAgent, SourceDocker, SourceProxmox, SourceTrueNAS, "k8s"},
				ParentID:      &blank,
				IncidentCount: 1,
			},
			sensitivity: ResourceSensitivityRestricted,
		},
		{
			name: "non-ascii-sources-case-order",
			resource: Resource{
				Type:    ResourceTypeAgent,
				Sources: []DataSource{"\u212a", "k", "K", "agent"},
			},
			sensitivity: ResourceSensitivityPublic,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(appendAISafeSummaryPtr(nil, &tc.resource, tc.sensitivity))
			want := buildAISafeSummaryReference(tc.resource, tc.sensitivity)
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestBuildAISafeSummarySingleAlloc(t *testing.T) {
	parent := "node/pve-1"
	resource := Resource{
		Type:             ResourceTypeVM,
		Status:           "running",
		Sources:          []DataSource{SourceProxmox, SourceAgent},
		ParentID:         &parent,
		ChildCount:       2,
		IncidentCount:    1,
		IncidentSeverity: "warning",
	}
	allocs := testing.AllocsPerRun(100, func() {
		var stack [256]byte
		if s := string(appendAISafeSummaryPtr(stack[:0], &resource, ResourceSensitivitySensitive)); s == "" {
			t.Fatal("empty summary")
		}
	})
	if allocs > 1 {
		t.Fatalf("expected <= 1 alloc, got %.0f", allocs)
	}
}

func TestCloneArenaMatchesCloneMaterializedResource(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	parent := "node/pve-1"
	used := int64(512)
	total := int64(1024)
	temp := 42.5
	linkUp := true
	speed := int64(1000)

	samples := []*Resource{
		nil,
		{ID: "empty-resource"},
		{
			ID:                     "proxmox-vm-1",
			Type:                   ResourceTypeVM,
			Name:                   "web-1",
			Status:                 "running",
			Sources:                []DataSource{SourceProxmox, SourceAgent},
			SupersededCanonicalIDs: []string{},
			PlatformScopes:         []string{"pve"},
			Tags:                   []string{"prod", "web"},
			ParentID:               &parent,
			parentBySource:         map[DataSource]string{SourceProxmox: "node/pve-1"},
			DiscoveryTarget:        &DiscoveryTarget{ResourceType: "vm", AgentID: "agent-1", ResourceID: "vm-1"},
			MetricsTarget:          &MetricsTarget{ResourceType: "vm", ResourceID: "vm-1"},
			Identity: ResourceIdentity{
				Hostnames:    []string{"web-1"},
				IPAddresses:  []string{"10.0.0.10"},
				MACAddresses: []string{},
			},
			Metrics: &ResourceMetrics{
				CPU:             &MetricValue{Percent: 25.5},
				Memory:          &MetricValue{Percent: 50, Used: &used, Total: &total},
				NetInObservedAt: &now,
			},
			Proxmox: &ProxmoxData{
				NodeName:    "pve-1",
				Temperature: &temp,
				Memory:      &models.Memory{Total: 1024, Used: 512},
				CPUInfo:     &CPUInfo{Cores: 8},
				LoadAverage: []float64{0.1, 0.2},
				NetworkInterfaces: []NetworkInterface{
					{Name: "eth0", Addresses: []string{"10.0.0.10"}, SpeedMbps: &speed, LinkUp: &linkUp},
				},
				DockerCheckedAt: &now,
			},
			VirtualMachine: &VirtualMachineData{RuntimeState: "running", VCPUs: 4},
			Incidents:      []ResourceIncident{{Code: "inc-1"}},
			Relationships:  []ResourceRelationship{{TargetID: "node/pve-1"}},
			Canonical:      &CanonicalIdentity{PrimaryID: "vm-1", Aliases: []string{"web-1"}, SupersededIDs: []string{}},
			Policy:         &ResourcePolicy{Routing: ResourceRoutingPolicy{Scope: ResourceRoutingScopeLocalFirst, Redact: []ResourceRedactionHint{ResourceRedactionHostname}}},
		},
		{
			ID:   "docker-container-1",
			Type: ResourceTypeAppContainer,
			Docker: &DockerData{
				Memory:           &AgentMemoryMeta{Total: 2048, Used: 1024},
				OOMKilled:        &linkUp,
				Labels:           map[string]string{"app": "api"},
				Ports:            []DockerPortMeta{{PrivatePort: 8080}},
				Mounts:           []DockerMountMeta{{Source: "/data"}},
				Networks:         []DockerNetworkMeta{{Name: "bridge"}},
				UpdateStatus:     &DockerUpdateStatusMeta{UpdateAvailable: true},
				BlockIO:          &DockerContainerBlockIOMeta{ReadBytes: 100},
				Security:         &models.DockerHostSecurity{AuthorizationPlugins: []string{"authz"}},
				IdentityConflict: &models.DockerHostIdentityConflict{Hostnames: []string{}},
				StartedAt:        &now,
			},
		},
		{
			ID:   "k8s-pod-1",
			Type: ResourceTypePod,
			Kubernetes: &K8sData{
				Roles:              []string{"worker"},
				Labels:             map[string]string{"tier": "backend"},
				CreatedAt:          &now,
				MetricCapabilities: &K8sMetricCapabilities{PodCPUMemory: true},
				PodContainers:      []K8sPodContainer{{Name: "app"}},
			},
			Storage: &StorageMeta{
				ContentTypes: []string{"images"},
				ConsumerIDs:  []string{"vm-1", "vm-2"},
				TopConsumers: []StorageConsumerMeta{{Name: "vm-1"}},
				Risk:         &StorageRisk{Reasons: []StorageRiskReason{{Code: "high"}}},
				PoolHealth:   &PoolHealth{EvidenceCodes: []string{"ok"}},
			},
		},
	}

	inputs := make([]*Resource, 0, 300)
	for i := 0; i < 60; i++ {
		inputs = append(inputs, samples...)
	}

	arena := newResourceCloneArena(len(inputs))
	arenaOut := make([]Resource, len(inputs))
	for i, in := range inputs {
		arena.setRemaining(len(inputs) - i)
		arenaOut[i] = arena.cloneMaterializedResource(in)
		want := cloneMaterializedResource(in)
		if !reflect.DeepEqual(arenaOut[i], want) {
			t.Fatalf("item %d (%T) mismatch:\ngot:  %+v\nwant: %+v", i, in, arenaOut[i], want)
		}
	}

	s0 := arenaOut[2].Tags
	beforeNext := arenaOut[2].PlatformScopes[0]
	s0 = append(s0, "mutated")
	_ = s0
	if arenaOut[2].PlatformScopes[0] != beforeNext {
		t.Fatalf("append overwrote adjacent slice element: got %q, want %q", arenaOut[2].PlatformScopes[0], beforeNext)
	}
	if samples[2].Tags[0] != "prod" {
		t.Fatalf("mutated source slice")
	}
}
