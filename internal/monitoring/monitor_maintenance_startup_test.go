package monitoring

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestStartupMaintenanceWindowSuppressesFirstPollPVEGuestAndNodeAlerts(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	start, end := now.Add(-time.Hour), now.Add(time.Hour)

	savedNodeAgent := config.HostContinuityEntry{
		HostID:       "host-pve1",
		MachineID:    "machine-pve1",
		Hostname:     "pve1",
		LinkedNodeID: "pve1-pve1",
		Platform:     "linux",
		LastSeen:     now.Add(-2 * time.Minute),
	}
	continuity := config.NewHostContinuityStore(t.TempDir(), nil)
	if err := continuity.Upsert(savedNodeAgent); err != nil {
		t.Fatal(err)
	}

	store := unifiedresources.NewMemoryStore()
	nodeAgentCanonicalID := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, savedNodeAgent.MachineID)
	setWindow := func(scope unifiedresources.MaintenanceScope, windowStart, windowEnd time.Time) {
		t.Helper()
		if err := store.SetResourceOperatorState(unifiedresources.ResourceOperatorState{
			CanonicalID:        nodeAgentCanonicalID,
			MaintenanceStartAt: &windowStart,
			MaintenanceEndAt:   &windowEnd,
			MaintenanceScope:   scope,
			MaintenanceReason:  "node reboot",
		}); err != nil {
			t.Fatal(err)
		}
	}
	setWindow(unifiedresources.MaintenanceScopeResourceAndDescendants, start, end)

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationActive
	cfg.TimeThresholds = map[string]int{"guest": 0, "node": 0, "all": 0}
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.GuestDefaults.PoweredOffSeverity = alerts.AlertLevelWarning
	cfg.NodeDefaults.CPU = &alerts.HysteresisThreshold{Trigger: 50, Clear: 40}
	manager.UpdateConfig(cfg)

	fired := make(chan *alerts.Alert, 16)
	manager.SetAlertCallback(func(a *alerts.Alert) { fired <- a.Clone() })

	// Cold Monitor: empty state, unpopulated MonitorAdapter (LastRebuiltAt == 0).
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
	client := &stubPVEClient{}
	m := &Monitor{
		state:               models.NewState(),
		metricsHistory:      NewMetricsHistory(16, time.Hour),
		alertManager:        manager,
		hostContinuityStore: continuity,
		pveClients:          map[string]PVEClientInterface{"pve1": client},
	}
	m.SetResourceStore(adapter)

	// 1. First PVE node poll: cold registry publishes before CheckNode runs,
	//    so both the node's CPU alert and pve:pve1 connection-degraded alert
	//    inherit the saved host agent's maintenance window before the live agent
	//    has reported.
	node := models.Node{
		ID:       "pve1-pve1",
		Instance: "pve1",
		Name:     "pve1",
		Host:     "https://192.0.2.10:8006",
		Status:   "online",
		CPU:      0.95,
		LastSeen: now,
	}
	m.applyStorageFallbackAndRecordNodeMetrics("pve1", nil, []models.Node{node}, nil, nil)
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("first node poll bypassed active maintenance window: %+v", active)
	}
	for range 4 {
		manager.CheckConnection(alerts.ConnectionSnapshot{
			ID:      "pve:pve1",
			Name:    "pve1",
			Type:    alerts.ConnectionTypePVE,
			State:   alerts.ConnectionStateUnreachable,
			Enabled: true,
		})
	}
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("pve:pve1 connection-degraded bypassed maintenance window after first node poll: %+v", active)
	}

	// 2. First PVE guest poll: VM is stopped during node reboot. publishPVEGuests
	//    catches the registry up before executing staged CheckGuest effects.
	stoppedVM := models.VM{
		ID:       "pve1:pve1:101",
		Instance: "pve1",
		Node:     "pve1",
		VMID:     101,
		Name:     "app-vm",
		Type:     "qemu",
		Status:   "stopped",
		LastSeen: now,
	}
	runGuestPoll := func(vm models.VM) {
		t.Helper()
		pollCtx, owner := m.beginPVEGuestPoll(context.Background(), "pve1", client)
		if owner == nil {
			t.Fatal("beginPVEGuestPoll declined active client")
		}
		defer m.finishPVEGuestPoll("pve1", owner)
		stagePVEGuestEffect(pollCtx, func() {
			// Run twice to cross any confirmation threshold if unsuppressed.
			m.alertManager.CheckGuest(vm, "pve1")
			m.alertManager.CheckGuest(vm, "pve1")
		})
		m.publishPVEGuests(pollCtx, "pve1", []models.VM{vm}, nil)
	}
	runGuestPoll(stoppedVM)
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("first guest poll raised powered-off alert inside parent maintenance window: %+v", active)
	}
	select {
	case a := <-fired:
		t.Fatalf("notification dispatched inside maintenance window: %+v", a)
	default:
	}

	// 3. Steady-state second poll with the same guest on the same node must not
	//    trigger a redundant registry rebuild.
	genBeforeSteady := adapter.Generation()
	runGuestPoll(stoppedVM)
	if genAfterSteady := adapter.Generation(); genAfterSteady != genBeforeSteady {
		t.Fatalf("steady-state guest poll rebuilt resource registry unnecessarily")
	}

	// 4. Negative control: switching the node window to resource-only must let
	//    the VM's powered-off alert fire while still suppressing the node alert.
	setWindow(unifiedresources.MaintenanceScopeResource, start, end)
	runGuestPoll(stoppedVM)
	active := manager.GetActiveAlerts()
	if len(active) != 1 || active[0].Type != "powered-off" || active[0].ResourceID != stoppedVM.ID {
		t.Fatalf("resource-only node window did not release guest powered-off alert: %+v", active)
	}
	select {
	case a := <-fired:
		if a.ResourceID != stoppedVM.ID || a.Type != "powered-off" {
			t.Fatalf("unexpected notification under resource-only window: %+v", a)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected powered-off notification under resource-only parent window")
	}
}

func TestStartupMaintenanceWindowSuppressesDockerContainerAlertsBeforeAndAfterPublication(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	start, end := now.Add(-time.Hour), now.Add(time.Hour)
	containerID := strings.Repeat("e", 64)

	savedDockerHost := config.HostContinuityEntry{
		HostID:    "docker-vm-1",
		MachineID: "machine-docker-vm-1",
		Hostname:  "docker-vm",
		Platform:  "linux",
		LastSeen:  now.Add(-2 * time.Minute),
	}
	continuity := config.NewHostContinuityStore(t.TempDir(), nil)
	if err := continuity.Upsert(savedDockerHost); err != nil {
		t.Fatal(err)
	}

	store := unifiedresources.NewMemoryStore()
	dockerHostCanonicalID := unifiedresources.MachineIdentityCanonicalID(unifiedresources.ResourceTypeAgent, savedDockerHost.MachineID)
	setWindow := func(scope unifiedresources.MaintenanceScope, windowStart, windowEnd time.Time) {
		t.Helper()
		if err := store.SetResourceOperatorState(unifiedresources.ResourceOperatorState{
			CanonicalID:        dockerHostCanonicalID,
			MaintenanceStartAt: &windowStart,
			MaintenanceEndAt:   &windowEnd,
			MaintenanceScope:   scope,
			MaintenanceReason:  "docker host reboot",
		}); err != nil {
			t.Fatal(err)
		}
	}
	setWindow(unifiedresources.MaintenanceScopeResourceAndDescendants, start, end)

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationActive
	cfg.TimeThresholds = map[string]int{"docker": 0, "all": 0}
	cfg.DockerDefaults.StateDisableConnectivity = false
	cfg.DockerDefaults.StatePoweredOffSeverity = alerts.AlertLevelWarning
	cfg.DockerDefaults.RestartCount = 2
	cfg.DockerDefaults.RestartWindow = 300
	manager.UpdateConfig(cfg)

	fired := make(chan *alerts.Alert, 16)
	manager.SetAlertCallback(func(a *alerts.Alert) { fired <- a.Clone() })

	// Cold Monitor: registry has never published any Docker host or container;
	// only the saved host continuity entry exists on startup.
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
	m := &Monitor{
		state:               models.NewState(),
		alertManager:        manager,
		hostContinuityStore: continuity,
	}
	m.SetResourceStore(adapter)

	dockerHost := models.DockerHost{
		ID:        savedDockerHost.HostID,
		AgentID:   savedDockerHost.HostID,
		Hostname:  savedDockerHost.Hostname,
		MachineID: savedDockerHost.MachineID,
		Status:    "online",
		LastSeen:  now,
		Containers: []models.DockerContainer{{
			ID:            containerID,
			Name:          "web",
			State:         "restarting",
			Status:        "Restarting (1) 2 seconds ago",
			RestartCount:  1,
			RestartPolicy: "always",
		}},
	}

	// 1. Pre-publication: CheckDockerHost runs before updateResourceStore
	//    (matching ApplyDockerReport ordering). Both restart-loop and state
	//    alerts must be suppressed by the saved host's descendant window.
	manager.CheckDockerHost(dockerHost)
	dockerHost.Containers[0].RestartCount = 5
	manager.CheckDockerHost(dockerHost)
	manager.CheckDockerHost(dockerHost)
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("pre-publication Docker container alerts bypassed host maintenance window: %+v", active)
	}
	select {
	case a := <-fired:
		t.Fatalf("pre-publication Docker container notification dispatched inside window: %+v", a)
	default:
	}

	// 2. Post-publication: once the Docker host and container are published to
	//    the unified registry, subsequent reports still stay suppressed.
	m.state.UpsertDockerHost(dockerHost)
	m.updateResourceStore(m.currentStateWithScope())
	dockerHost.Containers[0].RestartCount = 9
	dockerHost.Containers[0].State = "exited"
	dockerHost.Containers[0].Status = "Exited (1) 5 seconds ago"
	manager.CheckDockerHost(dockerHost)
	manager.CheckDockerHost(dockerHost)
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("post-publication Docker container alerts bypassed host maintenance window: %+v", active)
	}

	// 3. Negative control: resource-only window on the Docker host must NOT
	//    suppress container alerts, while still suppressing the host's own
	//    offline alert (docker:<hostID>).
	setWindow(unifiedresources.MaintenanceScopeResource, start, end)
	hostPreview, err := manager.PreviewIntentPolicy(alerts.AlertIntentPolicyPreviewRequest{
		ResourceID:      alerts.DockerHostResourceID(dockerHost.ID),
		ResourceType:    "docker",
		Signal:          string(alerts.AlertIntentSignalOffline),
		ConditionActive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if hostPreview.Reason != "operator_maintenance" {
		t.Fatalf("docker host own alert did not honor resource-only maintenance window: %+v", hostPreview)
	}

	dockerHost.Containers[0].RestartCount = 14
	manager.CheckDockerHost(dockerHost)
	manager.CheckDockerHost(dockerHost)
	active := manager.GetActiveAlerts()
	if len(active) == 0 {
		t.Fatal("resource-only Docker host window leaked to container alerts")
	}
	select {
	case <-fired:
	case <-time.After(3 * time.Second):
		t.Fatal("expected Docker container alert notification under resource-only host window")
	}
}

func TestStartupMaintenanceWindowSuppressesFirstPollPBSDatastoreAlerts(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	start, end := now.Add(-time.Hour), now.Add(time.Hour)

	store := unifiedresources.NewMemoryStore()
	pbsCanonicalID := unifiedresources.SourceSpecificID(unifiedresources.ResourceTypePBS, unifiedresources.SourcePBS, "pbs-backup-a")
	setWindow := func(scope unifiedresources.MaintenanceScope) {
		t.Helper()
		if err := store.SetResourceOperatorState(unifiedresources.ResourceOperatorState{
			CanonicalID:        pbsCanonicalID,
			MaintenanceStartAt: &start,
			MaintenanceEndAt:   &end,
			MaintenanceScope:   scope,
			MaintenanceReason:  "pbs reboot",
		}); err != nil {
			t.Fatal(err)
		}
	}
	setWindow(unifiedresources.MaintenanceScopeResourceAndDescendants)

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationActive
	cfg.TimeThresholds = map[string]int{"storage": 0, "pbs": 0, "all": 0}
	manager.UpdateConfig(cfg)

	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
	m := &Monitor{
		state:        models.NewState(),
		alertManager: manager,
	}
	m.SetResourceStore(adapter)

	pbsInst := models.PBSInstance{
		ID:       "pbs-backup-a",
		Name:     "backup-a",
		Host:     "https://pbs.invalid:8007",
		Status:   "online",
		LastSeen: now,
		Datastores: []models.PBSDatastore{{
			Name:   "main",
			Status: "unavailable",
		}},
	}
	// First PBS poll fails (offline): cold registry must publish before
	// CheckPBS evaluates so both PBS offline and datastore alerts inherit the
	// active maintenance window.
	for range 3 {
		m.publishPBSConnectionOutcome(pbsInst, errors.New("connection refused"))
	}
	if adapter.LastRebuiltAt().IsZero() {
		t.Fatal("cold PBS poll did not publish unified resource registry before CheckPBS")
	}
	for range 3 {
		manager.CheckStorage(models.Storage{
			ID:       "pbs-backup-a-main",
			AliasIDs: []string{"pbs-backup-a/main"},
			Instance: "pbs-backup-a",
			Node:     "backup-a",
			Name:     "main",
			Type:     "pbs",
			Status:   "unavailable",
		})
	}
	if active := manager.GetActiveAlerts(); len(active) != 0 {
		t.Fatalf("first PBS poll raised alerts inside active maintenance window: %+v", active)
	}

	// Negative control: switching the PBS window to resource-only releases the
	// datastore alert while continuing to suppress the PBS offline alert.
	setWindow(unifiedresources.MaintenanceScopeResource)
	for range 3 {
		m.publishPBSConnectionOutcome(pbsInst, errors.New("connection refused"))
		manager.CheckStorage(models.Storage{
			ID:       "pbs-backup-a-main",
			AliasIDs: []string{"pbs-backup-a/main"},
			Instance: "pbs-backup-a",
			Node:     "backup-a",
			Name:     "main",
			Type:     "pbs",
			Status:   "unavailable",
		})
	}
	active := manager.GetActiveAlerts()
	if len(active) != 1 || active[0].ResourceID != "pbs-backup-a-main" {
		t.Fatalf("resource-only PBS window active alerts = %+v, want only datastore alert pbs-backup-a-main", active)
	}
}
