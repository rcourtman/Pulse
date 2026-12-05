package unifiedresources

import (
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestRecordRegistryChangesBetweenGenerationsMatchesListComparison(t *testing.T) {
	t.Parallel()
	newStore := NewMemoryStore()
	referenceStore := NewMemoryStore()
	before := NewRegistry(newStore)
	after := NewRegistry(newStore)
	base := []IngestRecord{
		{SourceID: "vm-a", Resource: Resource{Type: ResourceTypeVM, Name: "a", Status: StatusOnline}},
		{SourceID: "vm-b", Resource: Resource{Type: ResourceTypeVM, Name: "b", Status: StatusOnline}},
		{SourceID: "vm-unchanged", Resource: Resource{Type: ResourceTypeVM, Name: "unchanged", Status: StatusOnline}},
	}
	before.IngestRecords(SourceProxmox, base)
	after.IngestRecords(SourceProxmox, []IngestRecord{
		{SourceID: "vm-a", Resource: Resource{Type: ResourceTypeVM, Name: "a", Status: StatusOffline}},
		base[2],
		{SourceID: "vm-c", Resource: Resource{Type: ResourceTypeVM, Name: "c", Status: StatusOnline}},
	})

	observedAt := time.Date(2026, 9, 24, 6, 0, 0, 0, time.UTC)
	recordRegistryChanges(referenceStore, before.List(), after.List(), observedAt, nil, SourcePulseDiff, "")
	recordRegistryChangesBetweenGenerations(before, after, observedAt, nil, SourcePulseDiff, "")

	if got := len(referenceStore.changes); got != 3 {
		t.Fatalf("reference changes = %d, want changed, removed and added", got)
	}
	normalize := func(changes []ResourceChange) []ResourceChange {
		out := append([]ResourceChange(nil), changes...)
		for i := range out {
			out[i].ID = "" // Change IDs are generated independently.
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ResourceID < out[j].ResourceID })
		return out
	}
	if got, want := normalize(newStore.changes), normalize(referenceStore.changes); !reflect.DeepEqual(got, want) {
		t.Fatalf("generation comparison differs from List comparison:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestBuildResourceChange_ReturnsNilWhenUnchanged(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "vm:1",
		Type:   ResourceTypeVM,
		Name:   "vm-1",
		Status: StatusOnline,
	}

	if change := buildResourceChange(before, true, before, true, time.Now().UTC(), nil, SourcePulseDiff, ""); change != nil {
		t.Fatalf("expected nil change for identical resources, got %+v", change)
	}
}

func TestBuildResourceChange_IgnoresVolatileRelationshipFields(t *testing.T) {
	t.Parallel()
	baseTime := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	before := Resource{
		ID:     "app-container:1",
		Type:   ResourceTypeAppContainer,
		Name:   "web",
		Status: StatusOnline,
		Relationships: []ResourceRelationship{
			{
				SourceID: "app-container:1", TargetID: "docker-network:1", Type: RelAttachedTo,
				Confidence: 1, Active: true, Discoverer: "docker_adapter",
				ObservedAt: baseTime, LastSeenAt: baseTime,
				Metadata: map[string]any{"network": "bridge"},
			},
			{
				SourceID: "app-container:1", TargetID: "agent:1", Type: RelRunsOn,
				Confidence: 1, Active: true, Discoverer: "docker_adapter",
				ObservedAt: baseTime, LastSeenAt: baseTime,
			},
		},
	}
	// Registry rebuilds reconstruct the same edges with fresh timestamps,
	// fresh metadata maps, and possibly different ordering.
	after := before
	rebuiltTime := baseTime.Add(time.Hour)
	after.Relationships = []ResourceRelationship{
		{
			SourceID: "app-container:1", TargetID: "agent:1", Type: RelRunsOn,
			Confidence: 1, Active: true, Discoverer: "docker_adapter",
			ObservedAt: rebuiltTime, LastSeenAt: rebuiltTime,
		},
		{
			SourceID: "app-container:1", TargetID: "docker-network:1", Type: RelAttachedTo,
			Confidence: 1, Active: true, Discoverer: "docker_adapter",
			ObservedAt: rebuiltTime, LastSeenAt: rebuiltTime,
			Metadata: map[string]any{"network": "bridge"},
		},
	}

	if change := buildResourceChange(before, true, after, true, rebuiltTime, nil, SourcePulseDiff, ""); change != nil {
		t.Fatalf("expected nil change for rebuilt-but-identical relationships, got %+v", change)
	}
}

func TestBuildResourceChange_DetectsRealRelationshipChanges(t *testing.T) {
	t.Parallel()
	edge := ResourceRelationship{
		SourceID: "app-container:1", TargetID: "docker-network:1", Type: RelAttachedTo,
		Confidence: 1, Active: true, Discoverer: "docker_adapter",
	}
	before := Resource{
		ID:            "app-container:1",
		Type:          ResourceTypeAppContainer,
		Name:          "web",
		Status:        StatusOnline,
		Relationships: []ResourceRelationship{edge},
	}

	retargeted := edge
	retargeted.TargetID = "docker-network:2"
	deactivated := edge
	deactivated.Active = false

	cases := []struct {
		name  string
		after []ResourceRelationship
	}{
		{"edge added", []ResourceRelationship{edge, {SourceID: "app-container:1", TargetID: "agent:1", Type: RelRunsOn, Confidence: 1, Active: true}}},
		{"edge removed", nil},
		{"edge retargeted", []ResourceRelationship{retargeted}},
		{"edge deactivated", []ResourceRelationship{deactivated}},
	}
	for _, tc := range cases {
		after := before
		after.Relationships = tc.after
		change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
		if change == nil {
			t.Fatalf("%s: expected relationship change, got nil", tc.name)
		}
		if change.Kind != ChangeRelationship {
			t.Fatalf("%s: Kind = %q, want %q", tc.name, change.Kind, ChangeRelationship)
		}
	}
}

func TestBuildResourceChange_ClassifiesStateTransition(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "vm:1",
		Type:   ResourceTypeVM,
		Name:   "vm-1",
		Status: StatusOnline,
	}
	after := before
	after.Status = StatusWarning

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePlatformEvent, "")
	if change == nil {
		t.Fatal("expected state transition change, got nil")
	}
	if change.Kind != ChangeStateTransition {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeStateTransition)
	}
	if change.From != "online" || change.To != "warning" {
		t.Fatalf("From/To = %q/%q, want online/warning", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"status"}) {
		t.Fatalf("changedFields = %+v, want status", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_IncludesRelatedResourcesOnCreation(t *testing.T) {
	t.Parallel()
	parentID := "node:1"
	after := Resource{
		ID:       "vm:1",
		Type:     ResourceTypeVM,
		Name:     "vm-1",
		Status:   StatusOnline,
		ParentID: &parentID,
		Relationships: []ResourceRelationship{
			{SourceID: "vm:1", TargetID: "db:1", Type: RelDependsOn, Confidence: 1},
		},
	}

	change := buildResourceChange(Resource{}, false, after, true, time.Now().UTC(), nil, SourcePlatformEvent, "")
	if change == nil {
		t.Fatal("expected creation change, got nil")
	}
	if change.Kind != ChangeStateTransition {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeStateTransition)
	}
	if !sameStringSet(change.RelatedResources, []string{"node:1", "db:1"}) {
		t.Fatalf("RelatedResources = %+v, want node:1 and db:1", change.RelatedResources)
	}
}

func TestBuildResourceChange_IncludesRelatedResourcesOnRemoval(t *testing.T) {
	t.Parallel()
	parentID := "node:1"
	before := Resource{
		ID:       "vm:1",
		Type:     ResourceTypeVM,
		Name:     "vm-1",
		Status:   StatusOnline,
		ParentID: &parentID,
		Relationships: []ResourceRelationship{
			{SourceID: "vm:1", TargetID: "db:1", Type: RelDependsOn, Confidence: 1},
		},
	}

	change := buildResourceChange(before, true, Resource{}, false, time.Now().UTC(), nil, SourcePlatformEvent, "")
	if change == nil {
		t.Fatal("expected removal change, got nil")
	}
	if change.Kind != ChangeStateTransition {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeStateTransition)
	}
	if !sameStringSet(change.RelatedResources, []string{"node:1", "db:1"}) {
		t.Fatalf("RelatedResources = %+v, want node:1 and db:1", change.RelatedResources)
	}
}

func TestBuildResourceChange_ClassifiesRelationshipChangeAndIncludesEndpoints(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "vm:1",
		Type:   ResourceTypeVM,
		Name:   "vm-1",
		Status: StatusOnline,
		Relationships: []ResourceRelationship{
			{SourceID: "vm:1", TargetID: "db:1", Type: RelDependsOn, Confidence: 1},
		},
	}
	after := before
	after.Relationships = []ResourceRelationship{
		{SourceID: "vm:1", TargetID: "db:2", Type: RelDependsOn, Confidence: 1},
	}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil {
		t.Fatal("expected relationship change, got nil")
	}
	if change.Kind != ChangeRelationship {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeRelationship)
	}
	if change.From != "vm:1->db:1[Depends on]" || change.To != "vm:1->db:2[Depends on]" {
		t.Fatalf("From/To = %q/%q, want vm:1->db:1[Depends on]/vm:1->db:2[Depends on]", change.From, change.To)
	}
	if !sameStringSet(change.RelatedResources, []string{"db:1", "db:2"}) {
		t.Fatalf("RelatedResources = %+v, want db:1 and db:2", change.RelatedResources)
	}
	for _, id := range change.RelatedResources {
		if id == change.ResourceID {
			t.Fatalf("RelatedResources unexpectedly included primary resource ID %q", id)
		}
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"relationships"}) {
		t.Fatalf("changedFields = %+v, want relationships", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_ClassifiesCapabilityChange(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "vm:1",
		Type:   ResourceTypeVM,
		Name:   "vm-1",
		Status: StatusOnline,
	}
	after := before
	after.Capabilities = []ResourceCapability{{Name: "restart", Type: CapabilityTypeCommon}}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil {
		t.Fatal("expected capability change, got nil")
	}
	if change.Kind != ChangeCapability {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeCapability)
	}
	if change.From != "0" || change.To != "1" {
		t.Fatalf("From/To = %q/%q, want 0/1", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"capabilities"}) {
		t.Fatalf("changedFields = %+v, want capabilities", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_ClassifiesDockerRestartChange(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "container:1",
		Type:   ResourceTypeAppContainer,
		Name:   "container-1",
		Status: StatusOnline,
		Docker: &DockerData{
			RestartCount:  1,
			UptimeSeconds: 3600,
			Image:         "example/app:1",
			UpdateStatus:  &DockerUpdateStatusMeta{UpdateAvailable: false},
		},
	}
	after := before
	after.Docker = &DockerData{
		RestartCount:  2,
		UptimeSeconds: 120,
		Image:         "example/app:1",
		UpdateStatus:  &DockerUpdateStatusMeta{UpdateAvailable: false},
	}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePlatformEvent, "")
	if change == nil {
		t.Fatal("expected docker restart change, got nil")
	}
	if change.Kind != ChangeRestart {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeRestart)
	}
	if change.From != "online|docker.restartCount=1|docker.uptimeSeconds=3600" || change.To != "online|docker.restartCount=2|docker.uptimeSeconds=120" {
		t.Fatalf("From/To = %q/%q, want docker restart summaries", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"docker.restartCount", "docker.uptimeSeconds"}) {
		t.Fatalf("changedFields = %+v, want docker restart counters", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_IgnoresUpdateStatusLastCheckedOnly(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "container:1",
		Type:   ResourceTypeAppContainer,
		Name:   "container-1",
		Status: StatusOnline,
		Docker: &DockerData{
			Image: "example/app:1",
			UpdateStatus: &DockerUpdateStatusMeta{
				UpdateAvailable: false,
				CurrentDigest:   "sha256:aaa",
				LatestDigest:    "sha256:aaa",
				LastChecked:     time.Date(2026, 7, 14, 6, 0, 0, 0, time.UTC),
			},
		},
	}
	after := before
	refreshed := *before.Docker.UpdateStatus
	refreshed.LastChecked = refreshed.LastChecked.Add(2 * time.Hour)
	afterDocker := *before.Docker
	afterDocker.UpdateStatus = &refreshed
	after.Docker = &afterDocker

	if change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, ""); change != nil {
		t.Fatalf("expected no change for LastChecked-only refresh, got %+v", change)
	}

	available := refreshed
	available.UpdateAvailable = true
	available.LatestDigest = "sha256:bbb"
	afterDocker.UpdateStatus = &available

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil {
		t.Fatal("expected update-status change when digest/availability changed, got nil")
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"docker.updateStatus"}) {
		t.Fatalf("changedFields = %+v, want docker.updateStatus", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_TracksAvailabilityEditsWithoutRecordingPollChurn(t *testing.T) {
	t.Parallel()
	checkedAt := time.Date(2026, 7, 23, 20, 0, 0, 0, time.UTC)
	before := Resource{
		ID:      "availability:stats-pv",
		Type:    ResourceTypeNetworkEndpoint,
		Name:    "stats_pv",
		Status:  StatusOnline,
		Sources: []DataSource{SourceAvailability},
		Availability: &AvailabilityData{
			TargetID:            "stats-pv",
			Address:             "192.0.2.70",
			Protocol:            "https",
			Port:                443,
			Enabled:             true,
			Available:           true,
			LastChecked:         &checkedAt,
			LatencyMillis:       12,
			PollIntervalSeconds: 60,
		},
	}
	polled := before
	polledAvailability := *before.Availability
	nextCheckedAt := checkedAt.Add(time.Minute)
	polledAvailability.LastChecked = &nextCheckedAt
	polledAvailability.LatencyMillis = 18
	polled.Availability = &polledAvailability
	if change := buildResourceChange(before, true, polled, true, nextCheckedAt, nil, SourcePulseDiff, ""); change != nil {
		t.Fatalf("poll-only observation emitted history churn: %+v", change)
	}

	edited := polled
	editedAvailability := polledAvailability
	editedAvailability.Address = "192.0.2.71"
	editedAvailability.Protocol = "http"
	editedAvailability.Port = 8080
	edited.Availability = &editedAvailability
	change := buildResourceChange(before, true, edited, true, nextCheckedAt, nil, SourcePulseDiff, "")
	if change == nil || change.Kind != ChangeConfigUpdate {
		t.Fatalf("availability edit change = %+v, want config update", change)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"availability.configuration"}) {
		t.Fatalf("changedFields = %+v, want availability.configuration", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_ClassifiesKubernetesRestartChange(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "pod:1",
		Type:   ResourceTypePod,
		Name:   "pod-1",
		Status: StatusOnline,
		Kubernetes: &K8sData{
			PodPhase:                "Running",
			Restarts:                1,
			UptimeSeconds:           1800,
			Namespace:               "default",
			PodUID:                  "pod-uid-1",
			PodReason:               "Running",
			PodMessage:              "",
			OwnerKind:               "Deployment",
			OwnerName:               "app",
			ContainerRuntimeVersion: "containerd://1.7.0",
		},
	}
	after := before
	after.Kubernetes = &K8sData{
		PodPhase:                "Running",
		Restarts:                2,
		UptimeSeconds:           75,
		Namespace:               "default",
		PodUID:                  "pod-uid-1",
		PodReason:               "Running",
		PodMessage:              "",
		OwnerKind:               "Deployment",
		OwnerName:               "app",
		ContainerRuntimeVersion: "containerd://1.7.0",
	}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePlatformEvent, "")
	if change == nil {
		t.Fatal("expected kubernetes restart change, got nil")
	}
	if change.Kind != ChangeRestart {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeRestart)
	}
	if change.From != "online|kubernetes.restarts=1|kubernetes.uptimeSeconds=1800" || change.To != "online|kubernetes.restarts=2|kubernetes.uptimeSeconds=75" {
		t.Fatalf("From/To = %q/%q, want kubernetes restart summaries", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"kubernetes.restarts", "kubernetes.uptimeSeconds"}) {
		t.Fatalf("changedFields = %+v, want kubernetes restart counters", mustChangedFields(t, change))
	}
}

// A reboot shorter than the offline threshold never flips status, so the
// uptime reset is the only trace it leaves.
func TestBuildResourceChange_ClassifiesProxmoxUptimeResetAsRestart(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:      "vm:pve1:101",
		Type:    ResourceTypeVM,
		Name:    "db-01",
		Status:  StatusOnline,
		Proxmox: &ProxmoxData{NodeName: "pve1", VMID: 101, Uptime: 86400},
	}
	after := before
	after.Proxmox = &ProxmoxData{NodeName: "pve1", VMID: 101, Uptime: 40}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil || change.Kind != ChangeRestart {
		t.Fatalf("change = %+v, want a restart", change)
	}
	if change.From != "online|proxmox.uptime=86400" || change.To != "online|proxmox.uptime=40" {
		t.Fatalf("From/To = %q/%q, want proxmox uptime summaries", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"proxmox.uptime"}) {
		t.Fatalf("changedFields = %+v, want proxmox.uptime", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_ClassifiesAgentUptimeResetAsRestart(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "agent:host-1",
		Type:   ResourceTypeAgent,
		Name:   "nas",
		Status: StatusOnline,
		Agent:  &AgentData{AgentID: "agent-1", UptimeSeconds: 604800},
	}
	after := before
	after.Agent = &AgentData{AgentID: "agent-1", UptimeSeconds: 95}

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil || change.Kind != ChangeRestart {
		t.Fatalf("change = %+v, want a restart", change)
	}
	if change.To != "online|agent.uptimeSeconds=95" {
		t.Fatalf("To = %q, want agent uptime summary", change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"agent.uptimeSeconds"}) {
		t.Fatalf("changedFields = %+v, want agent.uptimeSeconds", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_UptimeDropsThatAreNotRestarts(t *testing.T) {
	t.Parallel()
	vm := Resource{ID: "vm:pve1:101", Type: ResourceTypeVM, Status: StatusOnline}
	host := Resource{ID: "agent:host-1", Type: ResourceTypeAgent, Status: StatusOnline}
	for _, tc := range []struct {
		name          string
		before, after Resource
	}{
		{"migrated to another node", withProxmox(vm, "pve1", 86400), withProxmox(vm, "pve2", 30)},
		{"stopped reading", withProxmox(vm, "pve1", 86400), withProxmox(vm, "pve1", 0)},
		{"first reading", withProxmox(vm, "pve1", 0), withProxmox(vm, "pve1", 30)},
		{"uptime grew", withProxmox(vm, "pve1", 30), withProxmox(vm, "pve1", 90)},
		{"another agent took over", withAgent(host, "agent-1", 604800), withAgent(host, "agent-2", 95)},
		{"older reading published late", seenAt(withAgent(host, "agent-1", 1030), SourceAgent, 30), seenAt(withAgent(host, "agent-1", 1000), SourceAgent, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if change := buildResourceChange(tc.before, true, tc.after, true, time.Now().UTC(), nil, SourcePulseDiff, ""); change != nil && change.Kind == ChangeRestart {
				t.Fatalf("recorded a restart: %+v", change)
			}
		})
	}
}

// A host that rebooted while offline comes back with a new status and a reset
// uptime in one comparison. The recovery must stay a state transition, which
// availability reporting and status events read.
func TestBuildResourceChange_RebootWhileOfflineRecordsTheRecovery(t *testing.T) {
	t.Parallel()
	before := withAgent(Resource{ID: "agent:host-1", Type: ResourceTypeAgent, Status: StatusOffline}, "agent-1", 604800)
	after := withAgent(Resource{ID: "agent:host-1", Type: ResourceTypeAgent, Status: StatusOnline}, "agent-1", 95)
	before, after = seenAt(before, SourceAgent, 0), seenAt(after, SourceAgent, 600)

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil || change.Kind != ChangeStateTransition {
		t.Fatalf("change = %+v, want the recovery as a state transition", change)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"status", "agent.uptimeSeconds"}) {
		t.Fatalf("changedFields = %+v, want status and the uptime reset", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_NewerUptimeResetIsARestart(t *testing.T) {
	t.Parallel()
	host := Resource{ID: "agent:host-1", Type: ResourceTypeAgent, Status: StatusOnline}
	before := seenAt(withAgent(host, "agent-1", 604800), SourceAgent, 0)
	after := seenAt(withAgent(host, "agent-1", 95), SourceAgent, 30)
	if change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, ""); change == nil || change.Kind != ChangeRestart {
		t.Fatalf("change = %+v, want a restart", change)
	}
}

func seenAt(resource Resource, source DataSource, offsetSeconds int) Resource {
	base := time.Date(2026, 10, 29, 3, 0, 0, 0, time.UTC)
	resource.SourceStatus = map[DataSource]SourceStatus{source: {LastSeen: base.Add(time.Duration(offsetSeconds) * time.Second)}}
	return resource
}

func withProxmox(resource Resource, node string, uptime int64) Resource {
	resource.Proxmox = &ProxmoxData{NodeName: node, VMID: 101, Uptime: uptime}
	return resource
}

func withAgent(resource Resource, agentID string, uptime int64) Resource {
	resource.Agent = &AgentData{AgentID: agentID, UptimeSeconds: uptime}
	return resource
}

func TestBuildResourceChange_ClassifiesIncidentAnomalyChange(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID:     "storage:1",
		Type:   ResourceTypeStorage,
		Name:   "storage-1",
		Status: StatusOnline,
	}
	after := before
	after.Incidents = []ResourceIncident{{
		Provider: "pbs",
		NativeID: "datastore:capacity_runway_low",
		Code:     "capacity_runway_low",
		Severity: "warning",
		Source:   "pbs",
		Summary:  "PBS datastore archive is READ_ONLY",
	}}
	refreshResourceIncidentRollup(&after)

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil {
		t.Fatal("expected incident anomaly change, got nil")
	}
	if change.Kind != ChangeAnomaly {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeAnomaly)
	}
	if change.From != "none" || change.To != "capacity_runway_low[warning]:PBS datastore archive is READ_ONLY" {
		t.Fatalf("From/To = %q/%q, want incident summaries", change.From, change.To)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"incidents"}) {
		t.Fatalf("changedFields = %+v, want incidents", mustChangedFields(t, change))
	}
}

func TestBuildResourceChange_ClassifiesConfigUpdate(t *testing.T) {
	t.Parallel()
	parentID := "node:1"
	before := Resource{
		ID:       "vm:1",
		Type:     ResourceTypeVM,
		Name:     "vm-1",
		Status:   StatusOnline,
		ParentID: &parentID,
		Relationships: []ResourceRelationship{
			{SourceID: "vm:1", TargetID: "db:1", Type: RelDependsOn, Confidence: 1},
			{SourceID: "vm:1", TargetID: "service:1", Type: RelDependsOn, Confidence: 1},
		},
	}
	after := before
	after.Name = "vm-1-renamed"
	after.CustomURL = "https://example.invalid/vm-1"

	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil {
		t.Fatal("expected config update, got nil")
	}
	if change.Kind != ChangeConfigUpdate {
		t.Fatalf("Kind = %q, want %q", change.Kind, ChangeConfigUpdate)
	}
	if change.From == change.To {
		t.Fatalf("expected distinct config summaries, got %q", change.From)
	}
	if !sameStringSet(mustChangedFields(t, change), []string{"name", "customUrl"}) {
		t.Fatalf("changedFields = %+v, want name and customUrl", mustChangedFields(t, change))
	}
	if !sameStringSet(change.RelatedResources, []string{"node:1", "db:1", "service:1"}) {
		t.Fatalf("RelatedResources = %+v, want node:1, db:1, and service:1", change.RelatedResources)
	}
	for _, id := range change.RelatedResources {
		if id == change.ResourceID {
			t.Fatalf("RelatedResources unexpectedly included primary resource ID %q", id)
		}
	}
}

func TestResourceChangeIdentityIgnoresSetOrderAndEmptySlices(t *testing.T) {
	t.Parallel()
	before := Resource{
		ID: "disk-1", Type: ResourceTypePhysicalDisk, Status: StatusOnline,
		Identity: ResourceIdentity{
			MachineID: "serial-1", Hostnames: []string{"node", "node.example"},
		},
	}
	after := before
	after.Identity = ResourceIdentity{
		MachineID: "serial-1", Hostnames: []string{"node.example", "node"},
		IPAddresses: []string{}, MACAddresses: []string{},
	}
	if change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, ""); change != nil {
		t.Fatalf("unchanged identity set emitted history: %+v", change)
	}

	after.Identity.MachineID = "serial-2"
	change := buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil || !sameStringSet(mustChangedFields(t, change), []string{"identity"}) {
		t.Fatalf("real identity change not recorded: %+v", change)
	}

	after.Identity.MachineID = before.Identity.MachineID
	after.Identity.IPAddresses = []string{"192.0.2.10"}
	change = buildResourceChange(before, true, after, true, time.Now().UTC(), nil, SourcePulseDiff, "")
	if change == nil || !sameStringSet(mustChangedFields(t, change), []string{"identity"}) {
		t.Fatalf("new identity set member not recorded: %+v", change)
	}
}

func mustChangedFields(t *testing.T, change *ResourceChange) []string {
	t.Helper()
	raw, ok := change.Metadata["changedFields"]
	if !ok {
		t.Fatal("expected changedFields metadata")
	}
	fields, ok := raw.([]string)
	if !ok {
		t.Fatalf("changedFields type = %T, want []string", raw)
	}
	return fields
}
