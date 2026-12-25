package ai

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const seedFactsContainerID = "a1b2c30000000000000000000000000000000000000000000000000000000000"

// seedFactsState is a small home lab: Proxmox with a guest and a pool, a Docker
// host and a NAS that only the agent reports.
func seedFactsState(t *testing.T) (patrolRuntimeState, map[string]string) {
	t.Helper()
	now := time.Now().UTC()
	pending := int64(40)
	snapshot := models.StateSnapshot{
		Nodes: []models.Node{{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: "online", Type: "node", PendingUpdates: 14, LastSeen: now}},
		Containers: []models.Container{{ID: "lab:pve1:113", VMID: 113, Name: "postgres", Node: "pve1", Instance: "lab", Status: "running", Type: "lxc",
			CPU: 0.97, Disk: models.Disk{Total: 100, Used: 20, Usage: 20}, LastSeen: now, LastBackup: now.Add(-time.Hour)}},
		Storage: []models.Storage{{ID: "lab-pve1-local-lvm", Name: "local-lvm", Node: "pve1", Instance: "lab", Type: "lvmthin", Status: "available",
			Enabled: true, Active: true, Total: 1000, Used: 936, Usage: 93.6, LastSeen: now}},
		PhysicalDisks: []models.PhysicalDisk{{ID: "lab-pve1-/dev/nvme0n1", Node: "pve1", Instance: "lab", DevPath: "/dev/nvme0n1", Model: "Samsung", Serial: "SER-N", Type: "nvme",
			Health: "FAILED", Wearout: 80, LastChecked: now}},
		Hosts: []models.Host{{ID: "nas-agent", Hostname: "nas", Platform: "linux", Status: "online", MachineID: "nas-machine", LastSeen: now,
			Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "sdc", Model: "WD Red", Serial: "SER-C", Type: "sata", Health: "PASSED",
				Attributes: &models.SMARTAttributes{PendingSectors: &pending}}}}}},
		DockerHosts: []models.DockerHost{{ID: "docker-lab", AgentID: "docker-agent", Hostname: "docker01", MachineID: "docker-machine", Status: "online", LastSeen: now,
			Containers: []models.DockerContainer{
				{ID: seedFactsContainerID, Name: "vaultwarden", State: "restarting", RestartCount: 214, ExitCode: 101},
				// Shares its name with the Proxmox guest above.
				{ID: strings.Replace(seedFactsContainerID, "a", "b", 1), Name: "postgres", State: "running"},
			}}},
		ActiveAlerts: []models.Alert{
			{ID: "1", Type: "disk-health", Level: "critical", ResourceID: "agent:nas-agent/disk:sdc", ResourceName: "nas (sdc)", Message: "Pending sectors detected (40)", StartTime: now},
			{ID: "2", Type: "docker-container-state", Level: "warning", ResourceID: "docker:docker-lab/" + seedFactsContainerID, ResourceName: "vaultwarden", Message: "Docker container 'vaultwarden' is restarting", StartTime: now},
			{ID: "3", Type: "cpu", Level: "critical", ResourceID: "lab:pve1:113", ResourceName: "postgres", Message: "Container CPU at 97%", StartTime: now},
			{ID: "5", Type: "disk-health", Level: "critical", ResourceID: unifiedresources.ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", "/dev/nvme0n1"), ResourceName: "Samsung (/dev/nvme0n1)", Message: "Disk health check failed", StartTime: now},
			{ID: "4", Type: "usage", Level: "warning", ResourceID: "lab-pve1-local-lvm", ResourceName: "local-lvm", Message: "Storage usage at 93.6%", StartTime: now},
		},
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	ids := map[string]string{}
	for _, r := range registry.List() {
		ids[string(r.Type)+"/"+r.Name] = r.ID
	}
	for _, want := range []string{"physical_disk/WD Red", "agent/nas", "app-container/vaultwarden", "system-container/postgres", "storage/local-lvm"} {
		if ids[want] == "" {
			t.Fatalf("registry lacks %s: %v", want, ids)
		}
	}
	return newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry)), ids
}

// A full run over Proxmox plus Docker refused every finding on a container, on a
// machine only the agent reports and on a backup server: the check that a
// resource still exists looked only at Proxmox resources.
func TestPatrolAcceptsFindingsOnResourcesWithoutProxmoxMetrics(t *testing.T) {
	t.Parallel()
	state, ids := seedFactsState(t)
	ps := NewPatrolService(nil, nil)
	report := func(id, name, resourceType, key, category, title string) error {
		_, _, err := newPatrolFindingCreatorAdapterState(ps, state).CreateFinding(tools.PatrolFindingInput{
			ResourceID: id, ResourceName: name, ResourceType: resourceType, Key: key, Severity: "warning", Category: category,
			Title: title, Description: "d", Evidence: "e", Recommendation: "r",
		})
		return err
	}
	for _, name := range []string{"vaultwarden", "postgres"} {
		if err := report(ids["app-container/"+name], name, "app-container", "container-restart-loop", "reliability", name+" keeps crashing: the disk is full"); err != nil {
			t.Errorf("container %s: %v", name, err)
		}
	}
	// The container shares its name with a guest at 20% disk. The guest's
	// reading says nothing about the container.
	if err := report(ids["app-container/postgres"], "postgres", "app-container", "disk-growth", "capacity", "Log volume fills the disk"); err != nil {
		t.Errorf("container judged on another resource's readings: %v", err)
	}
	if err := report(ids["agent/nas"], "nas", "agent", "raid-degraded", "reliability", "One disk of the array is failing"); err != nil {
		t.Errorf("agent-only machine: %v", err)
	}
	if err := report(ids["system-container/postgres"], "postgres", "system-container", "disk-high", "capacity", "Disk nearly full"); err == nil {
		t.Error("a guest at 20% disk must still be refused a full-disk finding")
	}
	gone := &Finding{ResourceID: "app-container-gone", ResourceName: "gone", Severity: FindingSeverityCritical, Category: FindingCategoryReliability}
	if newPatrolFindingCreatorAdapterState(ps, state).isActionable(gone) {
		t.Error("a finding on a resource that is not in the inventory must be refused")
	}
}

// A failing disk used to reach the model as a "node" with "High Disk Usage" and
// no ID to file the finding under, and its row was missing from the inventory.
func TestPatrolSeedNamesAlertSubjectsCorrectly(t *testing.T) {
	t.Parallel()
	state, ids := seedFactsState(t)
	ps := NewPatrolService(nil, nil)
	ps.findings.Add(&Finding{ID: "f-updates", Key: "updates", ResourceID: ids["agent/pve1"], ResourceName: "pve1", ResourceType: "node",
		Title: "14 updates pending", Category: FindingCategoryGeneral, Severity: FindingSeverityWarning,
		DetectedAt: time.Now().Add(-time.Hour), LastSeenAt: time.Now()})
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	seed, _ := ps.buildTriageSeedContextState(triage, state, nil, nil)

	for _, want := range []string{
		"| nas (sdc) | " + ids["physical_disk/WD Red"] + " | physical_disk | Health Risk | critical |",
		"| Samsung (/dev/nvme0n1) | " + ids["physical_disk/Samsung"] + " | physical_disk | Health Risk | critical |",
		"| vaultwarden | " + ids["app-container/vaultwarden"] + " | app-container | Health Risk | warning |",
		"| postgres | " + ids["system-container/postgres"] + " | system-container | High CPU | critical |",
		"| local-lvm | " + ids["storage/local-lvm"] + " | storage | High Disk Usage | warning |",
		"| sdc (WD Red) | " + ids["physical_disk/WD Red"] + " |", // inventory row
		"| nas | sdc | WD Red | PASSED | — | — | pending sectors=40 |",
		"| pve1 | " + ids["agent/pve1"] + " | online |", // the open finding's subject
		"Nodes: 1 unflagged\n",
		"Guests: 1 running, 0 stopped; 0 unflagged\n",
		"Storage: 0 unflagged (all storage: 1 pools, 2 physical disks)\n",
	} {
		if !strings.Contains(seed, want) {
			t.Errorf("seed lacks %q", want)
		}
	}
	if !regexp.MustCompile(`Current time: \d{4}-\d\d-\d\d \d\d:\d\d UTC\.`).MatchString(seed) {
		t.Error("seed does not state the current time")
	}
	if !regexp.MustCompile(`Detected: \d{4}-\d\d-\d\d \d\d:\d\d UTC\)`).MatchString(seed) {
		t.Error("the detection time has no time zone")
	}
	if strings.Contains(seed, "# Hosts\n\n") {
		t.Error("an empty Hosts heading reads as an estate without hosts")
	}
	if t.Failed() {
		t.Log(seed)
	}
}

func TestTriageAlertCategorySeparatesDiskHealthFromUsage(t *testing.T) {
	t.Parallel()
	for alertType, want := range map[string]string{
		"disk": "High Disk Usage", "usage": "High Disk Usage", "docker-container-disk": "High Disk Usage",
		"disk-health": "Health Risk", "disk-wearout": "Health Risk", "diskTemperature": "Health Risk", "storage-health": "Health Risk",
		"diskWrite": "High Disk I/O", "cpu": "High CPU", "docker-container-memory-limit": "High Memory", "backup-age": "Backup Risk",
	} {
		if got := triageFlagLabel(TriageFlag{Category: triageAlertCategory(alertType), Metric: triageAlertMetric(alertType)}); got != want {
			t.Errorf("%s alert is labelled %q, want %q", alertType, got, want)
		}
	}
}
