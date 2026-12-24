package unifiedresources

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestEvaluateResourceHealthPrecedenceAndVerdicts(t *testing.T) {
	now := time.Date(2026, 8, 31, 20, 0, 0, 0, time.UTC)
	staleStatus := map[DataSource]SourceStatus{
		SourceAgent: {Status: "stale", LastSeen: now.Add(-10 * time.Minute)},
	}
	tests := []struct {
		name     string
		resource Resource
		alerts   []ResourceHealthAlert
		want     ResourceHealthVerdict
		code     string
	}{
		{
			name:     "critical alert wins over stale telemetry",
			resource: Resource{ID: "vm-1", Type: ResourceTypeVM, Status: StatusOnline, LastSeen: now.Add(-10 * time.Minute), SourceStatus: staleStatus},
			alerts:   []ResourceHealthAlert{{ResourceID: "vm-1", Level: "critical", Type: "cpu"}},
			want:     HealthCritical, code: "critical_alert",
		},
		{
			name:     "warning alert wins over powered off workload",
			resource: Resource{ID: "vm-2", Type: ResourceTypeVM, Status: StatusOffline, Proxmox: &ProxmoxData{RuntimeStatus: "stopped"}},
			alerts:   []ResourceHealthAlert{{ResourceID: "vm-2", Level: "warning", Type: "backup"}},
			want:     HealthAttention, code: "warning_alert",
		},
		{
			name:     "confirmed availability failure is critical",
			resource: Resource{ID: "check-1", Type: ResourceTypeNetworkEndpoint, Status: StatusOnline, Availability: &AvailabilityData{Enabled: true, Available: false, LastChecked: &now, ConsecutiveFailures: 3, FailureThreshold: 3}},
			want:     HealthCritical, code: "availability_failed",
		},
		{
			name:     "offline infrastructure is critical",
			resource: Resource{ID: "host-1", Type: ResourceTypeAgent, Status: StatusOffline},
			want:     HealthCritical, code: "offline",
		},
		{
			name:     "old recorded backup is stated without raising attention",
			resource: Resource{ID: "vm-3", Type: ResourceTypeVM, Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{RuntimeStatus: "running", LastBackup: now.Add(-9 * 24 * time.Hour)}},
			want:     HealthOK, code: "backup_stale",
		},
		{
			name:     "a stopped guest with an old backup stays off",
			resource: Resource{ID: "vm-5", Type: ResourceTypeVM, Status: StatusOffline, Proxmox: &ProxmoxData{RuntimeStatus: "stopped", LastBackup: now.Add(-9 * 24 * time.Hour)}},
			want:     HealthOff, code: "powered_off",
		},
		{
			name:     "an old backup never hides why a guest needs attention",
			resource: Resource{ID: "vm-6", Type: ResourceTypeVM, Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{RuntimeStatus: "running", LastBackup: now.Add(-9 * 24 * time.Hour)}},
			alerts:   []ResourceHealthAlert{{ResourceID: "vm-6", Level: "warning", Type: "cpu"}},
			want:     HealthAttention, code: "warning_alert",
		},
		{
			name:     "stale telemetry is explicit",
			resource: Resource{ID: "host-2", Type: ResourceTypeAgent, Status: StatusWarning, LastSeen: now.Add(-10 * time.Minute), SourceStatus: staleStatus},
			want:     HealthStale, code: "telemetry_stale",
		},
		{
			name:     "powered off workload is neutral",
			resource: Resource{ID: "vm-4", Type: ResourceTypeVM, Status: StatusOffline, Proxmox: &ProxmoxData{RuntimeStatus: "stopped"}},
			want:     HealthOff, code: "powered_off",
		},
		{
			name:     "healthy resource is verified",
			resource: Resource{ID: "host-3", Type: ResourceTypeAgent, Status: StatusOnline, LastSeen: now},
			want:     HealthOK,
		},
		{
			name:     "positive status without telemetry cannot be healthy",
			resource: Resource{ID: "host-missing", Type: ResourceTypeAgent, Status: StatusOnline},
			want:     HealthUnknown, code: "telemetry_missing",
		},
		{
			name:     "informational alert does not invent attention",
			resource: Resource{ID: "host-info", Type: ResourceTypeAgent, Status: StatusOnline, LastSeen: now},
			alerts:   []ResourceHealthAlert{{ResourceID: "host-info", Level: "info", Type: "notice"}},
			want:     HealthOK,
		},
		{
			name:     "missing telemetry is unknown",
			resource: Resource{ID: "host-4", Type: ResourceTypeAgent, Status: StatusUnknown, SourceStatus: map[DataSource]SourceStatus{SourceAgent: {Status: "unknown"}}},
			want:     HealthUnknown, code: "telemetry_missing",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := EvaluateResourceHealth(test.resource, test.alerts, now)
			if got.Verdict != test.want {
				t.Fatalf("verdict = %q, want %q (%+v)", got.Verdict, test.want, got)
			}
			if test.code == "" {
				if len(got.Reasons) != 0 {
					t.Fatalf("healthy verdict has reasons: %+v", got.Reasons)
				}
				return
			}
			if len(got.Reasons) == 0 || got.Reasons[0].Code != test.code {
				t.Fatalf("reason = %+v, want code %q", got.Reasons, test.code)
			}
		})
	}
}

func TestEvaluateResourceHealthMatchesCanonicalAliases(t *testing.T) {
	resource := Resource{
		ID: "current", Type: ResourceTypeVM, Status: StatusOnline,
		Canonical: &CanonicalIdentity{PrimaryID: "primary", SupersededIDs: []string{"old"}},
	}
	got := EvaluateResourceHealth(resource, []ResourceHealthAlert{{ResourceID: "old", Level: "critical"}}, time.Now())
	if got.Verdict != HealthCritical {
		t.Fatalf("alias alert verdict = %q, want critical", got.Verdict)
	}
}

func TestEvaluateResourceHealthPtrAndStaticReasonAppendSafety(t *testing.T) {
	now := time.Date(2026, 8, 31, 20, 0, 0, 0, time.UTC)
	if got := EvaluateResourceHealthPtr(nil, nil, now); got.Verdict != HealthUnknown || len(got.Reasons) != 1 || got.Reasons[0].Code != "status_unknown" {
		t.Fatalf("EvaluateResourceHealthPtr(nil) = %+v", got)
	}

	offlineStale := Resource{
		ID:       "host-offline-stale",
		Type:     ResourceTypeAgent,
		Status:   StatusOffline,
		LastSeen: now.Add(-15 * time.Minute),
		SourceStatus: map[DataSource]SourceStatus{
			SourceAgent: {Status: "stale", LastSeen: now.Add(-15 * time.Minute)},
		},
	}
	gotStale := EvaluateResourceHealthPtr(&offlineStale, nil, now)
	if gotStale.Verdict != HealthCritical || len(gotStale.Reasons) != 2 || gotStale.Reasons[0].Code != "offline" || gotStale.Reasons[1].Code != "telemetry_stale" {
		t.Fatalf("offline+stale = %+v", gotStale)
	}

	offlineClean := Resource{ID: "host-offline-clean", Type: ResourceTypeAgent, Status: StatusOffline}
	gotClean := EvaluateResourceHealthPtr(&offlineClean, nil, now)
	if gotClean.Verdict != HealthCritical || len(gotClean.Reasons) != 1 || gotClean.Reasons[0].Code != "offline" {
		t.Fatalf("offline clean = %+v", gotClean)
	}
}

func TestResourceHealthDependsOnClock(t *testing.T) {
	now := time.Date(2026, 8, 31, 20, 0, 0, 0, time.UTC)
	if ResourceHealthDependsOnClock(nil) {
		t.Fatal("nil resource should not depend on clock")
	}
	freshPod := Resource{ID: "pod-1", Type: ResourceTypePod, Status: StatusOnline, LastSeen: now}
	if ResourceHealthDependsOnClock(&freshPod) {
		t.Fatal("fresh pod without backup or stale source should not depend on clock")
	}
	podWithBackup := Resource{ID: "pod-2", Type: ResourceTypePod, Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{LastBackup: now.Add(-time.Hour)}}
	if ResourceHealthDependsOnClock(&podWithBackup) {
		t.Fatal("non-VM/LXC resource with LastBackup does not consult backup staleness")
	}
	vmWithBackup := Resource{ID: "vm-1", Type: ResourceTypeVM, Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{LastBackup: now.Add(-time.Hour)}}
	if !ResourceHealthDependsOnClock(&vmWithBackup) {
		t.Fatal("VM with LastBackup must depend on clock")
	}
	containerWithBackup := Resource{ID: "lxc-1", Type: ResourceTypeSystemContainer, Status: StatusOnline, LastSeen: now, Proxmox: &ProxmoxData{LastBackup: now.Add(-time.Hour)}}
	if !ResourceHealthDependsOnClock(&containerWithBackup) {
		t.Fatal("system container with LastBackup must depend on clock")
	}
	staleAgent := Resource{ID: "agent-1", Type: ResourceTypeAgent, Status: StatusOffline, LastSeen: now.Add(-time.Hour), SourceStatus: map[DataSource]SourceStatus{SourceAgent: {Status: "stale"}}}
	if !ResourceHealthDependsOnClock(&staleAgent) {
		t.Fatal("resource with stale source status must depend on clock")
	}
}

func TestOldBackupReasonFollowsTheVerdictReason(t *testing.T) {
	now := time.Date(2026, 8, 31, 20, 0, 0, 0, time.UTC)
	guest := Resource{
		ID: "vm-1", Type: ResourceTypeVM, Status: StatusOnline, LastSeen: now.Add(-10 * time.Minute),
		SourceStatus: map[DataSource]SourceStatus{SourceProxmox: {Status: "stale", LastSeen: now.Add(-10 * time.Minute)}},
		Proxmox:      &ProxmoxData{RuntimeStatus: "running", LastBackup: now.Add(-9 * 24 * time.Hour)},
	}
	codes := func(health ResourceHealth) []string {
		out := []string{}
		for _, reason := range health.Reasons {
			out = append(out, reason.Code)
		}
		return out
	}
	require.Equal(t, []string{"telemetry_stale", "backup_stale"}, codes(EvaluateResourceHealth(guest, nil, now)))
	alert := []ResourceHealthAlert{{ResourceID: "vm-1", Level: "critical", Type: "memory"}}
	got := EvaluateResourceHealth(guest, alert, now)
	require.Equal(t, []string{"critical_alert", "telemetry_stale", "backup_stale"}, codes(got))
	require.Equal(t, "9d", got.Reasons[2].Detail)
	// The shared static reason slices must not collect an appended reason.
	require.Len(t, reasonsPoweredOff, 1)
}

// Alerts name their subject in the form their producer uses. Each must turn the
// verdict of the resource it is about, and of nothing else, on the rows a user
// is shown.
func TestActiveAlertsReachTheResourceTheyAreAbout(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	fullID := strings.Repeat("5ff108b94376", 6)[:64]
	const shortID, serviceID = "auth-service-01-5ff108b94376", "x7k2m9q4w1e8r5t3y6u0i2o4p"
	snapshot := models.StateSnapshot{
		Nodes: []models.Node{{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: "online", LastSeen: now}},
		Hosts: []models.Host{
			{ID: "host-tower", Hostname: "tower", MachineID: "0123456789abcdef", Status: "online", LastSeen: now},
			{ID: "host-rack", Hostname: "rack", MachineID: "fedcba9876543210", Status: "online", LastSeen: now},
		},
		VMs: []models.VM{
			{ID: "lab:pve1:105", VMID: 105, Name: "files", Node: "pve1", Instance: "lab", Type: "qemu", Status: "running", LastSeen: now},
			{ID: "lab:pve1:106", VMID: 106, Name: "quiet", Node: "pve1", Instance: "lab", Type: "qemu", Status: "running", LastSeen: now},
		},
		Storage: []models.Storage{{ID: "lab-pve1-tank", Name: "tank", Node: "pve1", Instance: "lab", Type: "zfspool", Status: "available", Active: true, Enabled: true, Total: 100, Used: 10}},
		PhysicalDisks: []models.PhysicalDisk{
			{ID: "lab-pve1-dev-sda", Node: "pve1", Instance: "lab", DevPath: "/dev/sda", Serial: "ZA1A2B3C", Health: "PASSED", LastChecked: now},
			{ID: "lab-pve1-dev-sdb", Node: "pve1", Instance: "lab", DevPath: "/dev/sdb", Serial: "ZD4E5F6G", Health: "PASSED", LastChecked: now},
		},
		DockerHosts: []models.DockerHost{{
			ID: "dh-7f3a", Hostname: "swarm", Status: "online", LastSeen: now,
			Swarm:    &models.DockerSwarmInfo{NodeID: "n1", NodeRole: "manager", LocalState: "active", ControlAvailable: true, ClusterID: "swarm-1"},
			Services: []models.DockerService{{ID: serviceID, Name: "web"}},
			Containers: []models.DockerContainer{
				{ID: fullID, Name: "worker", State: "running"},
				{ID: shortID, Name: "influxdb", State: "exited"},
			},
		}},
	}
	registry := NewRegistry(nil)
	registry.IngestSnapshot(snapshot)

	for _, tc := range []struct {
		name, ref, want string
		metadata        map[string]any
	}{
		{name: "Docker service", ref: "docker:dh-7f3a/service/" + serviceID, want: "web"},
		{name: "Docker container", ref: "docker:dh-7f3a/" + fullID, want: "worker"},
		{name: "stopped container with a short ID", ref: "docker:dh-7f3a/" + shortID, want: "influxdb"},
		{name: "Docker host", ref: "docker:dh-7f3a", want: "swarm"},
		{name: "agent", ref: "agent:host-tower", want: "tower"},
		{name: "agent filesystem", ref: "agent:host-tower/disk:mnt-data", want: "tower"},
		{name: "agent RAID device", ref: "agent:host-rack/raid:md0", want: "rack"},
		{name: "Proxmox guest", ref: "lab:pve1:105", want: "files"},
		{name: "guest filesystem", ref: "lab:pve1:105-disk-var-lib", want: "files"},
		{name: "ZFS pool", ref: "lab-pve1-tank/zfs-pool:tank", want: "tank"},
		{name: "Proxmox disk", ref: ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", "/dev/sda"), want: "ZA1A2B3C", metadata: map[string]any{MetadataDiskSerial: "ZA1A2B3C"}},
		// The path now holds other hardware than the alert recorded.
		{name: "Proxmox disk since replaced", ref: ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", "/dev/sda"), metadata: map[string]any{MetadataDiskSerial: "GONE0001"}},
		// A name is not identity.
		{name: "container by name", ref: "docker:dh-7f3a/worker"},
		{name: "unknown subject", ref: "docker:elsewhere/service/" + serviceID},
	} {
		active := []models.Alert{{ID: "a", ResourceID: tc.ref, Level: "critical", Type: "test", Metadata: tc.metadata}}
		alerts := BindResourceHealthAlertOwners(ResourceHealthAlertsFromActive(active), registry)
		critical := []string{}
		for _, resource := range AttachResourceHealth(registry.ListForPresentation(), alerts, now) {
			if len(resource.Health.Reasons) > 0 && resource.Health.Reasons[0].Code == "critical_alert" {
				label := resource.Name
				if resource.PhysicalDisk != nil {
					label = resource.PhysicalDisk.Serial
				}
				critical = append(critical, label)
			}
		}
		want := []string{}
		if tc.want != "" {
			want = append(want, tc.want)
		}
		require.Equal(t, want, critical, tc.name)
	}
}

// A machine reported by both its agent and Docker shows as one row, whichever
// of the two an alert names.
func TestDockerHostAlertReachesTheMergedMachineRow(t *testing.T) {
	now := time.Now().UTC()
	machine := Resource{
		ID: "agent-tower", Type: ResourceTypeAgent, Name: "tower", Status: StatusOnline, LastSeen: now,
		Docker: &DockerData{HostSourceID: "dh-7f3a"},
	}
	container := Resource{
		ID: "app-container-1", Type: ResourceTypeAppContainer, Name: "worker", Status: StatusOnline, LastSeen: now,
		Docker: &DockerData{HostSourceID: "dh-7f3a"},
	}
	alerts := []ResourceHealthAlert{{ResourceID: "docker:dh-7f3a", OwnerID: "agent-folded", Level: "warning", Type: "docker-host-offline"}}
	require.Equal(t, HealthAttention, EvaluateResourceHealth(machine, alerts, now).Verdict)
	require.Equal(t, HealthOK, EvaluateResourceHealth(container, alerts, now).Verdict, "a host alert is not its containers'")
	unowned := []ResourceHealthAlert{{ResourceID: "docker:gone", Level: "critical"}}
	require.Equal(t, HealthUnknown, EvaluateResourceHealth(Resource{Status: StatusUnknown}, unowned, now).Verdict)
}

func TestEvaluateResourceHealthUsesStaleSourceAgeOnMultiSourceResource(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 50, 0, 0, time.UTC)
	agentLast := now.Add(-7 * time.Hour)
	dockerLast := now.Add(-5 * time.Second)

	resource := Resource{
		ID:       "host-tower",
		Type:     ResourceTypeAgent,
		Status:   StatusOnline,
		LastSeen: dockerLast,
		Agent: &AgentData{
			Stale:        true,
			LastReportAt: &agentLast,
		},
		SourceStatus: map[DataSource]SourceStatus{
			SourceAgent:  {Status: "stale", LastSeen: agentLast},
			SourceDocker: {Status: "online", LastSeen: dockerLast},
		},
	}

	// Without alerts, the stale verdict must report the stale source age (7h), not 0m from Docker.
	health := EvaluateResourceHealth(resource, nil, now)
	if health.Verdict != HealthStale {
		t.Fatalf("verdict = %q, want stale (%+v)", health.Verdict, health)
	}
	if len(health.Reasons) != 1 || health.Reasons[0] != (ResourceHealthReason{Code: "telemetry_stale", Detail: "7h"}) {
		t.Fatalf("reasons = %+v, want [{telemetry_stale 7h}]", health.Reasons)
	}

	// Behind a critical alert, the trailing telemetry_stale reason must also report 7h.
	health = EvaluateResourceHealth(resource, []ResourceHealthAlert{{ResourceID: "host-tower", Level: "critical", Type: "host-offline"}}, now)
	if health.Verdict != HealthCritical || len(health.Reasons) != 2 {
		t.Fatalf("critical health = %+v, want 2 reasons", health)
	}
	if health.Reasons[1] != (ResourceHealthReason{Code: "telemetry_stale", Detail: "7h"}) {
		t.Fatalf("trailing reason = %+v, want {telemetry_stale 7h}", health.Reasons[1])
	}

	// When multiple sources are stale, pick the oldest stale timestamp deterministically.
	resource.SourceStatus[SourceDocker] = SourceStatus{Status: "stale", LastSeen: now.Add(-20 * time.Minute)}
	health = EvaluateResourceHealth(resource, nil, now)
	if len(health.Reasons) != 1 || health.Reasons[0].Detail != "7h" {
		t.Fatalf("multi-stale reasons = %+v, want 7h", health.Reasons)
	}

	// When stale SourceStatus lacks LastSeen, fall back to Agent.LastReportAt before resource.LastSeen.
	resource.SourceStatus = map[DataSource]SourceStatus{
		SourceAgent:  {Status: "stale"},
		SourceDocker: {Status: "online", LastSeen: dockerLast},
	}
	health = EvaluateResourceHealth(resource, nil, now)
	if len(health.Reasons) != 1 || health.Reasons[0].Detail != "7h" {
		t.Fatalf("agent fallback reasons = %+v, want 7h", health.Reasons)
	}
}
