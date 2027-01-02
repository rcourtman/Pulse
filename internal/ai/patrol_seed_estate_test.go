package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

func patrolEstateSeed(t *testing.T, snapshot models.StateSnapshot, vmwareRecords []unifiedresources.IngestRecord, budget int) (string, *TriageResult, *unifiedresources.ResourceRegistry) {
	t.Helper()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	if len(vmwareRecords) > 0 {
		registry.IngestRecords(unifiedresources.SourceVMware, vmwareRecords)
	}
	state := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))
	ps := NewPatrolService(nil, nil)
	triage := ps.runDeterministicTriageState(context.Background(), state, nil, nil)
	sections, _ := ps.buildTriageSeedSectionsState(triage, state, nil, nil)
	return ps.assembleSeedWithinBudget(sections, budget), triage, registry
}

// Nothing flags a node that is not ready or a pod that cannot start, so a full
// run showed an empty Kubernetes heading and a scoped one called every child
// of the cluster, pods included, a node.
func TestPatrolSeedShowsKubernetesTrouble(t *testing.T) {
	t.Parallel()
	now := time.Now()
	seed, _, _ := patrolEstateSeed(t, models.StateSnapshot{
		Hosts: []models.Host{{ID: "agent-w3", Hostname: "w3", MachineID: "0123456789abcdef0123456789abcdef", Status: "online", LastSeen: now}},
		KubernetesClusters: []models.KubernetesCluster{{
			ID: "prod", AgentID: "prod", Name: "prod", Status: "online", LastSeen: now,
			Nodes: []models.KubernetesNode{{UID: "1", Name: "w1", Ready: true}, {UID: "2", Name: "w2"},
				{UID: "3", Name: "w3", Ready: true, MachineID: "0123456789abcdef0123456789abcdef"}},
			Pods: []models.KubernetesPod{
				{UID: "a", Name: "web", Namespace: "shop", Phase: "Running", NodeName: "w1", Containers: []models.KubernetesPodContainer{{Name: "web", Ready: true, State: "running"}}},
				{UID: "b", Name: "api", Namespace: "shop", Phase: "Running", NodeName: "w1", Restarts: 41, Containers: []models.KubernetesPodContainer{{Name: "api", State: "waiting", Reason: "CrashLoopBackOff"}}},
				{UID: "c", Name: "job", Namespace: "shop", Phase: "Pending", Reason: "Unschedulable"},
			},
		}},
	}, nil, 100_000)
	for _, want := range []string{
		"- Nodes: 3 total, 2 ready, 1 not ready",
		"- Node: w2 (ready=false",
		"- Pods: 3 total, 2 running, 1 pending",
		"shop/api phase=Running",
		"CrashLoopBackOff",
		"shop/job phase=Pending, reason=Unschedulable",
	} {
		if !strings.Contains(seed, want) {
			t.Errorf("seed lacks %q", want)
		}
	}
	if strings.Contains(seed, "shop/web") {
		t.Error("seed lists a healthy pod as a problem")
	}
	if t.Failed() {
		t.Log(seed)
	}
}

// Pulse reads no backups of a vSphere guest, so it cannot say that one was
// never backed up, and a triggered alarm does not stop the machine.
func TestPatrolSeedDoesNotInventVMwareGuestState(t *testing.T) {
	t.Parallel()
	inventory := vmware.DefaultFixtures()
	inventory.CollectedAt = time.Now()
	seed, triage, _ := patrolEstateSeed(t, models.StateSnapshot{}, vmware.NewProvider(inventory).Records(), 100_000)
	poweredOn := 0
	for _, vm := range inventory.VMs {
		if vm.PowerState == "POWERED_ON" {
			poweredOn++
		}
	}
	if triage.Summary.RunningGuests != poweredOn {
		t.Errorf("running guests = %d, want the %d that are powered on", triage.Summary.RunningGuests, poweredOn)
	}
	for _, flag := range triage.Flags {
		if flag.Category == "backup" {
			t.Errorf("%s flagged %q", flag.ResourceName, flag.Reason)
		}
	}
	if !strings.Contains(seed, "Pulse does not read this platform's backups") || strings.Contains(seed, "| never |") {
		t.Errorf("seed does not say the backups are unknown:\n%s", seed)
	}
}

func TestTriageAlertTypeOfAConditionIsNotDiskUsage(t *testing.T) {
	t.Parallel()
	for alertType, want := range map[string]string{
		"backup-storage-incident": "Health Risk", "storage-incident": "Health Risk", "disk-health": "Health Risk", "disk-wearout": "Health Risk",
		"disk": "High Disk Usage", "backup-age": "Backup Risk",
	} {
		if got := triageFlagLabel(TriageFlag{Category: triageAlertCategory(alertType), Metric: triageAlertMetric(alertType)}); got != want {
			t.Errorf("%s is labelled %q, want %q", alertType, got, want)
		}
	}
}

func TestPatrolSeedSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()
	ps := &PatrolService{}
	sections := []seedSection{
		{priority: 0, name: "triage_overview", content: "overview\n"},
		{priority: 2, name: "triage_flags", content: strings.Repeat("flag row\n", 200), summary: "flags in short\n"},
		{priority: 2, name: "flagged_inventory", content: strings.Repeat("inventory row\n", 200)},
	}
	small := ps.assembleSeedWithinBudget(sections, 100)
	for _, want := range []string{"flags in short", "Shortened to fit this model's context: the flagged resource table.", "Left out to fit this model's context: flagged resource rows"} {
		if !strings.Contains(small, want) {
			t.Errorf("small seed lacks %q:\n%s", want, small)
		}
	}
	if large := ps.assembleSeedWithinBudget(sections, 100_000); strings.Contains(large, "# Not Shown") {
		t.Errorf("a complete seed claims something is missing:\n%s", large)
	}
}

// An alert names its resource by the collector's ID. The flag then reached the
// model as a "node" and the resource itself was missing from the inventory.
func TestPatrolSeedDescribesTheResourceAnAlertIsAbout(t *testing.T) {
	t.Parallel()
	now := time.Now()
	seed, triage, registry := patrolEstateSeed(t, models.StateSnapshot{
		Nodes: []models.Node{
			{ID: "office-pve1", Name: "pve1", Instance: "office", Status: "online", LastSeen: now},
			{ID: "office-pve2", Name: "pve2", Instance: "office", Status: "online", LastSeen: now},
		},
		VMs:          []models.VM{{ID: "office:pve1:100", VMID: 100, Name: "DC01", Node: "pve1", Instance: "office", Status: "stopped", Type: "qemu", LastSeen: now, LastBackup: now}},
		PMGInstances: []models.PMGInstance{{ID: "pmg-mailgw", Name: "mailgw", Host: "https://mailgw:8006", Status: "online", LastSeen: now}},
		DockerHosts: []models.DockerHost{{ID: "dk1", AgentID: "dk1", Hostname: "docker1", Status: "online", LastSeen: now,
			Containers: []models.DockerContainer{{ID: "0123456789ab", Name: "billing", State: "exited", Status: "Exited (1) 2 hours ago", ExitCode: 1}}}},
		ConnectionHealth: map[string]bool{"office": true, "pmg-mailgw": true, "docker-dk1": true},
		ActiveAlerts: []models.Alert{
			{ID: "1", Type: "powered-off", Level: "warning", ResourceID: "office:pve1:100", ResourceName: "DC01", Message: "VM 'DC01' is powered off", StartTime: now},
			{ID: "2", Type: "queue-deferred", Level: "critical", ResourceID: "pmg-mailgw", ResourceName: "mailgw", Message: "640 deferred messages", StartTime: now},
			{ID: "3", Type: "docker-container-state", Level: "warning", ResourceID: "docker:dk1/0123456789ab", ResourceName: "billing", Message: "exited with code 1", StartTime: now},
		},
	}, nil, 100_000)

	ids := map[string]string{}
	for _, resource := range registry.List() {
		ids[resource.Name] = resource.ID
	}
	for _, flag := range triage.Flags {
		wantType := map[string]string{"DC01": "vm", "mailgw": "pmg", "billing": "app-container"}[flag.ResourceName]
		if flag.ResourceType != wantType || flag.ReportID != ids[flag.ResourceName] {
			t.Errorf("flag for %s = type %q, ID %q; want %q, %q", flag.ResourceName, flag.ResourceType, flag.ReportID, wantType, ids[flag.ResourceName])
		}
	}
	for _, want := range []string{
		"| DC01 | " + ids["DC01"] + " | VM | pve1 |",
		"| billing | " + ids["billing"] + " | exited |",
		"Nodes: 2 unflagged",
		"All 3 instances connected.",
	} {
		if !strings.Contains(seed, want) {
			t.Errorf("seed lacks %q", want)
		}
	}
	if strings.Contains(seed, "# Hosts\n\n") {
		t.Error("seed has a Hosts heading with nothing under it")
	}
	if t.Failed() {
		t.Log(seed)
	}
}
