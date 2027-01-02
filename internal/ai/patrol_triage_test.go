package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestTriageThresholdChecks(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		Nodes: []models.Node{
			{
				ID:     "node/pve1",
				Name:   "pve1",
				CPU:    0.92,                       // CPU is 0-1 scale (92%)
				Memory: models.Memory{Usage: 30.0}, // Memory.Usage is already percent
			},
		},
	}

	flags := triageThresholdChecksState(state, nil, DefaultPatrolThresholds())
	if len(flags) == 0 {
		t.Fatalf("expected threshold flags, got none")
	}

	flag := triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "node/pve1" && f.Metric == "cpu"
	})
	if flag == nil {
		t.Fatalf("expected CPU flag for node/pve1")
	}
	if flag.Severity != "warning" {
		t.Fatalf("expected warning severity, got %q", flag.Severity)
	}
}

func TestTriageThresholdChecksState_UsesReadStateWhenLegacySlicesEmpty(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		readState: &mockReadState{
			nodes: []*unifiedresources.NodeView{
				func() *unifiedresources.NodeView {
					node := unifiedresources.NewNodeView(&unifiedresources.Resource{
						ID:     "node/pve1",
						Name:   "pve1",
						Type:   unifiedresources.ResourceTypeAgent,
						Status: unifiedresources.StatusOnline,
						Proxmox: &unifiedresources.ProxmoxData{
							NodeName: "pve1",
						},
						Metrics: &unifiedresources.ResourceMetrics{
							CPU:    &unifiedresources.MetricValue{Percent: 92},
							Memory: &unifiedresources.MetricValue{Percent: 30},
						},
					})
					return &node
				}(),
			},
			vms: []*unifiedresources.VMView{
				func() *unifiedresources.VMView {
					vm := unifiedresources.NewVMView(&unifiedresources.Resource{
						ID:     "qemu/100",
						Name:   "vm-1",
						Type:   unifiedresources.ResourceTypeVM,
						Status: "running",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID: "qemu/100",
							VMID:     100,
							NodeName: "pve1",
						},
						Metrics: &unifiedresources.ResourceMetrics{
							CPU:    &unifiedresources.MetricValue{Percent: 70},
							Memory: &unifiedresources.MetricValue{Percent: 92, Observation: models.MemoryObservation{State: "current", Source: "available-field", ObservedAt: time.Now().Add(-time.Minute)}},
							Disk:   &unifiedresources.MetricValue{Percent: 85},
						},
					})
					return &vm
				}(),
			},
			storage: []*unifiedresources.StoragePoolView{
				func() *unifiedresources.StoragePoolView {
					storage := unifiedresources.NewStoragePoolView(&unifiedresources.Resource{
						ID:     "storage/local",
						Name:   "local",
						Type:   unifiedresources.ResourceTypeStorage,
						Status: unifiedresources.StatusOnline,
						Metrics: &unifiedresources.ResourceMetrics{
							Disk: &unifiedresources.MetricValue{Percent: 96},
						},
					})
					return &storage
				}(),
			},
		},
	}

	flags := triageThresholdChecksState(state, nil, DefaultPatrolThresholds())
	if len(flags) == 0 {
		t.Fatalf("expected threshold flags from readState, got none")
	}

	if triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "node/pve1" && f.Metric == "cpu" }) == nil {
		t.Fatalf("expected node CPU flag from readState")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "qemu/100" && f.Metric == "memory" }) == nil {
		t.Fatalf("expected VM memory flag from readState")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "storage/local" && f.Metric == "usage" }) == nil {
		t.Fatalf("expected storage usage flag from readState")
	}
}

func TestTriageAnomalyChecks(t *testing.T) {
	t.Parallel()
	intel := seedIntelligence{
		anomalies: []baseline.AnomalyReport{
			{
				ResourceID:   "qemu/100",
				ResourceName: "web-01",
				ResourceType: "vm",
				Metric:       "cpu",
				CurrentValue: 0.65,
				BaselineMean: 0.22,
				ZScore:       3.2,
				Severity:     baseline.AnomalyHigh,
			},
			{
				ResourceID:   "lxc/200",
				ResourceName: "worker-ct",
				ResourceType: "system-container",
				Metric:       "memory",
				CurrentValue: 0.82,
				BaselineMean: 0.62,
				ZScore:       2.7,
				Severity:     baseline.AnomalyMedium,
			},
			{
				ResourceID:   "node/pve2",
				ResourceName: "pve2",
				ResourceType: "node",
				Metric:       "cpu",
				CurrentValue: 0.51,
				BaselineMean: 0.40,
				ZScore:       2.2,
				Severity:     baseline.AnomalyLow,
			},
		},
		forecasts: []seedForecast{
			{name: "local", resourceID: "storage/local", metric: "disk", daysToFull: 12, dailyChange: 2.1, current: 91},
			{name: "fast", resourceID: "storage/fast", metric: "disk", daysToFull: 5, dailyChange: 4.3, current: 95},
		},
	}

	flags := triageAnomalyChecks(intel)
	if len(flags) != 4 {
		t.Fatalf("expected 4 anomaly/capacity flags, got %d", len(flags))
	}

	high := triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "qemu/100" && f.Category == "anomaly"
	})
	if high == nil || high.Severity != "warning" {
		t.Fatalf("expected high anomaly warning for qemu/100, got %#v", high)
	}

	medium := triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "lxc/200" && f.Category == "anomaly"
	})
	if medium == nil || medium.Severity != "watch" {
		t.Fatalf("expected medium anomaly watch for lxc/200, got %#v", medium)
	}
}

func TestTriageBackupChecks(t *testing.T) {
	t.Parallel()
	oldBackup := time.Now().Add(-72 * time.Hour)
	state := patrolRuntimeState{
		VMs: []models.VM{
			{ID: "qemu/100", Name: "vm-never", Status: "running", Template: false, LastBackup: time.Time{}},
		},
		Containers: []models.Container{
			{ID: "lxc/200", Name: "ct-stale", Status: "running", Template: false, LastBackup: oldBackup},
		},
	}

	flags := triageBackupChecks(patrolGuestInventoryRows(state, nil, nil))
	if len(flags) != 2 {
		t.Fatalf("expected 2 backup flags, got %d", len(flags))
	}

	never := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "qemu/100" })
	if never == nil || !strings.Contains(never.Reason, "Never backed up") {
		t.Fatalf("expected never-backed-up flag for qemu/100, got %#v", never)
	}

	stale := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "lxc/200" })
	if stale == nil || !strings.Contains(stale.Reason, "threshold: 48h") {
		t.Fatalf("expected stale-backup flag for lxc/200, got %#v", stale)
	}
}

func TestPatrolRunHonoursBackupExclusionsAndGuestLimits(t *testing.T) {
	t.Parallel()
	now := time.Now()
	h := func(hours int) time.Time { return now.Add(-time.Duration(hours) * time.Hour) }
	state := patrolRuntimeState{VMs: []models.VM{
		{ID: "excluded-never", Name: "pbs", Status: "running"},
		{ID: "excluded-old", Name: "scratch", Status: "running", LastBackup: h(900)},
		{ID: "weekly", Name: "weekly", Status: "running", LastBackup: h(190)},
		{ID: "weekly-late", Name: "weekly-late", Status: "running", LastBackup: h(240)},
		{ID: "daily", Name: "daily", Status: "running", LastBackup: h(72)},
	}}
	p := &PatrolService{}
	p.SetBackupPostures(func(_ context.Context, ids []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		if len(ids) != 5 {
			t.Errorf("asked about %v", ids)
		}
		excluded := recoverymodel.ProtectionPosture{State: recoverymodel.ProtectionStateExcluded}
		own := recoverymodel.ProtectionPosture{FreshnessWindowSeconds: 216 * 3600}
		return map[string]recoverymodel.ProtectionPosture{
			"excluded-never": excluded, "excluded-old": excluded, "weekly": own, "weekly-late": own, "daily": {},
		}, true
	})
	state = p.withBackupPostures(state)

	flags := triageBackupChecks(patrolGuestInventoryRows(state, nil, nil))
	if len(flags) != 2 {
		t.Fatalf("flags = %+v, want weekly-late and daily", flags)
	}
	late := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "weekly-late" })
	if late == nil || late.Threshold != 216 || !strings.Contains(late.Reason, "threshold: 216h") {
		t.Fatalf("weekly-late flag = %+v", late)
	}
	for id, want := range map[string]bool{
		"excluded-never": true, "excluded-old": true, "weekly": true, "weekly-late": false, "daily": false,
	} {
		if resolved, err := verifyBackupFreshState(state, id); err != nil || resolved != want {
			t.Errorf("verify %s = %v, %v, want %v", id, resolved, err, want)
		}
	}

	seed := p.seedResourceInventoryState(state, nil, PatrolConfig{AnalyzeGuests: true}, now, false, nil)
	for _, want := range []string{"left out of backup checks by the user", "(its own limit: 9 days)"} {
		if !strings.Contains(seed, want) {
			t.Errorf("run context lacks %q:\n%s", want, seed)
		}
	}
}

func TestTriageBackupChecksState_UsesReadStateWhenLegacySlicesEmpty(t *testing.T) {
	t.Parallel()
	oldBackup := time.Now().Add(-72 * time.Hour)
	state := patrolRuntimeState{
		readState: &mockReadState{
			vms: []*unifiedresources.VMView{
				func() *unifiedresources.VMView {
					vm := unifiedresources.NewVMView(&unifiedresources.Resource{
						ID:     "reg-qemu/100",
						Name:   "vm-never",
						Type:   unifiedresources.ResourceTypeVM,
						Status: "running",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID: "qemu/100",
							VMID:     100,
							NodeName: "pve1",
						},
					})
					return &vm
				}(),
			},
			containers: []*unifiedresources.ContainerView{
				func() *unifiedresources.ContainerView {
					ct := unifiedresources.NewContainerView(&unifiedresources.Resource{
						ID:     "reg-lxc/200",
						Name:   "ct-stale",
						Type:   unifiedresources.ResourceTypeSystemContainer,
						Status: "running",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID:   "lxc/200",
							VMID:       200,
							NodeName:   "pve1",
							LastBackup: oldBackup,
						},
					})
					return &ct
				}(),
			},
		},
	}

	flags := triageBackupChecks(patrolGuestInventoryRows(state, nil, nil))
	if len(flags) != 2 {
		t.Fatalf("expected 2 backup flags from readState, got %d", len(flags))
	}

	never := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "reg-qemu/100" })
	if never == nil || !strings.Contains(never.Reason, "Never backed up") {
		t.Fatalf("expected never-backed-up readState flag, got %#v", never)
	}

	stale := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "reg-lxc/200" })
	if stale == nil || !strings.Contains(stale.Reason, "threshold: 48h") {
		t.Fatalf("expected stale readState backup flag, got %#v", stale)
	}
}

func TestTriageDiskHealthChecks(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		PhysicalDisks: []models.PhysicalDisk{
			{ID: "disk-1", DevPath: "/dev/sda", Health: "FAILED", Wearout: 50, Temperature: 40},
			{ID: "disk-2", DevPath: "/dev/nvme0n1", Health: "PASSED", Wearout: 15, Temperature: 40},
			{ID: "disk-3", DevPath: "/dev/sdb", Health: "PASSED", Wearout: -1, Temperature: 60},
			{ID: "disk-4", DevPath: "/dev/sdc", Health: "PASSED", Wearout: 85, Temperature: 40},
		},
	}

	flags := triageDiskHealthChecksState(state, nil)
	if len(flags) != 3 {
		t.Fatalf("expected 3 disk-health flags, got %d", len(flags))
	}

	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.Severity == "critical" && strings.Contains(f.Reason, "Disk health reported FAILED")
	}) == nil {
		t.Fatalf("expected critical health flag for failed disk")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.Severity == "warning" && strings.Contains(f.Reason, "wearout at 15% remaining")
	}) == nil {
		t.Fatalf("expected wearout warning for 15%% remaining")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.Severity == "warning" && strings.Contains(f.Reason, "Disk temperature 60")
	}) == nil {
		t.Fatalf("expected temperature warning for 60C disk")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool { return strings.Contains(f.Reason, "wearout at 85% remaining") }) != nil {
		t.Fatalf("did not expect wearout flag for disk-4 (85%% remaining)")
	}
}

func TestTriageDiskHealthChecksState_PrefersUnifiedProvider(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		unifiedResourceProvider: &mockUnifiedResourceProvider{
			getByTypeFunc: func(t unifiedresources.ResourceType) []unifiedresources.Resource {
				if t != unifiedresources.ResourceTypePhysicalDisk {
					return nil
				}
				return []unifiedresources.Resource{
					{
						ID:   "disk-1",
						Name: "disk-1",
						Type: unifiedresources.ResourceTypePhysicalDisk,
						PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
							DevPath:     "/dev/sda",
							Model:       "disk-1",
							Health:      "FAILED",
							Wearout:     50,
							Temperature: 40,
						},
					},
				}
			},
		},
	}

	flags := triageDiskHealthChecksState(state, nil)
	if len(flags) != 1 {
		t.Fatalf("expected 1 disk-health flag from unified provider, got %d", len(flags))
	}
	if flags[0].ResourceType != "physical_disk" {
		t.Fatalf("expected unified-provider disk flag to use physical_disk, got %#v", flags[0])
	}
	if !strings.Contains(flags[0].Reason, "Disk health reported FAILED") {
		t.Fatalf("expected unified-provider flag to use disk health reason, got %#v", flags[0])
	}
}

func TestTriageDiskHealthChecksState_UsesPhysicalDiskFallback(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		PhysicalDisks: []models.PhysicalDisk{
			{ID: "disk-1", DevPath: "/dev/sda", Health: "FAILED", Wearout: 50, Temperature: 40},
			{ID: "disk-2", DevPath: "/dev/nvme0n1", Health: "PASSED", Wearout: 15, Temperature: 40},
			{ID: "disk-3", DevPath: "/dev/sdb", Health: "PASSED", Wearout: -1, Temperature: 60},
		},
	}

	flags := triageDiskHealthChecksState(state, nil)
	if len(flags) != 3 {
		t.Fatalf("expected 3 disk-health flags from physical-disk fallback, got %d", len(flags))
	}
	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "disk-1" && f.ResourceType == "physical_disk" && strings.Contains(f.Reason, "Disk health reported FAILED")
	}) == nil {
		t.Fatalf("expected failed health flag from physical-disk fallback, got %#v", flags)
	}
	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "disk-2" && f.ResourceType == "physical_disk" && strings.Contains(f.Reason, "wearout at 15% remaining")
	}) == nil {
		t.Fatalf("expected wearout flag from physical-disk fallback, got %#v", flags)
	}
	if triageFindFlag(flags, func(f TriageFlag) bool {
		return f.ResourceID == "disk-3" && f.ResourceType == "physical_disk" && strings.Contains(f.Reason, "Disk temperature 60")
	}) == nil {
		t.Fatalf("expected temperature flag from physical-disk fallback, got %#v", flags)
	}
}

func TestTriageContainerHealthChecksState_FlagsConfirmedFailureOnly(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		DockerHosts: []models.DockerHost{{
			ID:       "docker-host-1",
			Hostname: "tower",
			Containers: []models.DockerContainer{
				{ID: "app-container:tower:faulty", Name: "faulty", State: "running", Health: "unhealthy"},
				{ID: "app-container:tower:healthy", Name: "healthy", State: "running", Health: "healthy"},
				{ID: "app-container:tower:starting", Name: "starting", State: "running", Health: "starting"},
				{ID: "app-container:tower:stopped", Name: "stopped", State: "exited", Health: "unhealthy"},
			},
		}},
	}

	flags := triageContainerHealthChecksState(state, nil)
	if len(flags) != 1 {
		t.Fatalf("expected one confirmed container-health failure, got %#v", flags)
	}
	flag := flags[0]
	if flag.ResourceID != "app-container:tower:faulty" || flag.ResourceName != "faulty" || flag.ResourceType != "app-container" {
		t.Fatalf("expected exact app-container identity, got %#v", flag)
	}
	if flag.Category != "health" || flag.Severity != "warning" || !strings.Contains(flag.Reason, "reported unhealthy while running") {
		t.Fatalf("expected grounded warning health flag, got %#v", flag)
	}
}

func TestTriageContainerHealthChecksState_UsesReadState(t *testing.T) {
	t.Parallel()
	parentID := "docker-host-1"
	unhealthy := unifiedresources.NewDockerContainerView(&unifiedresources.Resource{
		ID:       "app-container:tower:faulty",
		Name:     "faulty",
		Type:     unifiedresources.ResourceTypeAppContainer,
		Status:   unifiedresources.StatusOnline,
		ParentID: &parentID,
		Docker: &unifiedresources.DockerData{
			ContainerState: "running",
			Health:         "unhealthy",
			RestartCount:   4,
		},
	})
	state := patrolRuntimeState{readState: &mockReadState{dockerCtrs: []*unifiedresources.DockerContainerView{&unhealthy}}}

	flags := triageContainerHealthChecksState(state, map[string]bool{"app-container:tower:faulty": true})
	if len(flags) != 1 || flags[0].ResourceID != "app-container:tower:faulty" {
		t.Fatalf("expected read-state container health failure, got %#v", flags)
	}

	ps := NewPatrolService(nil, nil)
	triage := &TriageResult{
		Flags:      flags,
		FlaggedIDs: map[string]bool{flags[0].ResourceID: true},
	}
	seed, _ := ps.buildTriageSeedContextState(triage, state, &PatrolScope{
		ResourceIDs: []string{flags[0].ResourceID},
		Depth:       PatrolDepthQuick,
	}, nil)
	for _, expected := range []string{
		"Container health check reported unhealthy while running",
		"# Scoped App Containers",
		"| faulty | app-container:tower:faulty | running | unhealthy | 4 |",
	} {
		if !strings.Contains(seed, expected) {
			t.Fatalf("expected exact app-container evidence %q in triage seed, got:\n%s", expected, seed)
		}
	}
}

func TestTriageContainerRestartChecksState_DistinguishesRepeatedRestartsFromActiveLoop(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		DockerHosts: []models.DockerHost{{
			ID:       "docker-host-1",
			Hostname: "tower",
			Containers: []models.DockerContainer{
				{ID: "app-container:tower:historical", Name: "historical", State: "running", RestartCount: 2},
				{ID: "app-container:tower:repeated", Name: "repeated", State: "running", RestartCount: 3},
				{ID: "app-container:tower:looping", Name: "looping", State: "restarting", RestartCount: 5},
			},
		}},
	}

	flags := triageContainerRestartChecksState(state, nil)
	if len(flags) != 2 {
		t.Fatalf("expected repeated and active restart flags only, got %#v", flags)
	}
	if flags[0].ResourceID != "app-container:tower:repeated" || flags[0].Category != "reliability" || flags[0].Severity != "warning" {
		t.Fatalf("expected grounded repeated-restart warning, got %#v", flags[0])
	}
	if !strings.Contains(flags[0].Reason, "3 restarts") || !strings.Contains(flags[0].Reason, "does not prove an active loop") {
		t.Fatalf("expected non-overstated repeated-restart evidence, got %#v", flags[0])
	}
	if flags[1].ResourceID != "app-container:tower:looping" || !strings.Contains(flags[1].Reason, "active restart-loop state is confirmed") {
		t.Fatalf("expected confirmed active-loop evidence, got %#v", flags[1])
	}
}

func TestTriageContainerRestartChecksState_UsesScopedReadState(t *testing.T) {
	t.Parallel()
	parentID := "docker-host-1"
	repeated := unifiedresources.NewDockerContainerView(&unifiedresources.Resource{
		ID:       "app-container:tower:worker",
		Name:     "worker",
		Type:     unifiedresources.ResourceTypeAppContainer,
		Status:   unifiedresources.StatusOnline,
		ParentID: &parentID,
		Docker: &unifiedresources.DockerData{
			ContainerState: "running",
			RestartCount:   5,
		},
	})
	other := unifiedresources.NewDockerContainerView(&unifiedresources.Resource{
		ID:       "app-container:tower:other",
		Name:     "other",
		Type:     unifiedresources.ResourceTypeAppContainer,
		Status:   unifiedresources.StatusOnline,
		ParentID: &parentID,
		Docker: &unifiedresources.DockerData{
			ContainerState: "restarting",
			RestartCount:   8,
		},
	})
	state := patrolRuntimeState{readState: &mockReadState{dockerCtrs: []*unifiedresources.DockerContainerView{&repeated, &other}}}

	flags := triageContainerRestartChecksState(state, map[string]bool{"app-container:tower:worker": true})
	if len(flags) != 1 || flags[0].ResourceID != "app-container:tower:worker" {
		t.Fatalf("expected one scoped read-state restart warning, got %#v", flags)
	}
	if flags[0].Metric != "restart_count" || flags[0].Value != 5 || flags[0].Threshold != patrolRepeatedRestartWarningThreshold {
		t.Fatalf("expected exact restart evidence, got %#v", flags[0])
	}
}

func TestTriageContainerRestartChecksState_SkipsStableCleanRecyclesAndCatchesLoops(t *testing.T) {
	t.Parallel()
	now := time.Now()
	stableStart := now.Add(-30 * time.Minute)
	recentStart := now.Add(-20 * time.Second)
	oomFalse := false
	oomTrue := true

	state := patrolRuntimeState{
		DockerHosts: []models.DockerHost{{
			ID:       "docker-host-1",
			Hostname: "tower",
			Containers: []models.DockerContainer{
				// Healthy scheduled queue worker (--max-time=3600, ExitCode=0, running 30m): must NOT flag.
				{
					ID:            "app-container:tower:laravel-worker",
					Name:          "laravel-worker",
					State:         "running",
					Health:        "healthy",
					ExitCode:      0,
					OOMKilled:     &oomFalse,
					RestartCount:  48,
					StartedAt:     &stableStart,
					UptimeSeconds: 1800,
				},
				// Spaced clean recycle with no Docker healthcheck, running 10m: must NOT flag.
				{
					ID:            "app-container:tower:cron-worker",
					Name:          "cron-worker",
					State:         "running",
					ExitCode:      0,
					OOMKilled:     &oomFalse,
					RestartCount:  20,
					StartedAt:     &stableStart,
					UptimeSeconds: 600,
				},
				// Rapid exit-0 loop (restarted 20s ago): MUST flag.
				{
					ID:            "app-container:tower:exit0-loop",
					Name:          "exit0-loop",
					State:         "running",
					Health:        "healthy",
					ExitCode:      0,
					OOMKilled:     &oomFalse,
					RestartCount:  12,
					StartedAt:     &recentStart,
					UptimeSeconds: 20,
				},
				// Non-zero exit code with repeated restarts: MUST flag.
				{
					ID:            "app-container:tower:nonzero-exit",
					Name:          "nonzero-exit",
					State:         "running",
					ExitCode:      137,
					OOMKilled:     &oomFalse,
					RestartCount:  5,
					StartedAt:     &stableStart,
					UptimeSeconds: 1800,
				},
				// OOM-killed with repeated restarts: MUST flag.
				{
					ID:            "app-container:tower:oom-worker",
					Name:          "oom-worker",
					State:         "running",
					ExitCode:      0,
					OOMKilled:     &oomTrue,
					RestartCount:  4,
					StartedAt:     &stableStart,
					UptimeSeconds: 1800,
				},
				// Unhealthy container with repeated restarts: MUST flag.
				{
					ID:            "app-container:tower:unhealthy-worker",
					Name:          "unhealthy-worker",
					State:         "running",
					Health:        "unhealthy",
					ExitCode:      0,
					OOMKilled:     &oomFalse,
					RestartCount:  4,
					StartedAt:     &stableStart,
					UptimeSeconds: 1800,
				},
				// Active restarting loop: MUST flag.
				{
					ID:           "app-container:tower:active-loop",
					Name:         "active-loop",
					State:        "restarting",
					ExitCode:     1,
					RestartCount: 6,
				},
			},
		}},
	}

	flags := triageContainerRestartChecksState(state, nil)
	got := make(map[string]TriageFlag, len(flags))
	for _, flag := range flags {
		got[flag.ResourceID] = flag
	}
	if _, ok := got["app-container:tower:laravel-worker"]; ok {
		t.Fatalf("healthy scheduled clean recycle was unexpectedly flagged: %#v", got["app-container:tower:laravel-worker"])
	}
	if _, ok := got["app-container:tower:cron-worker"]; ok {
		t.Fatalf("spaced clean recycle without healthcheck was unexpectedly flagged: %#v", got["app-container:tower:cron-worker"])
	}
	for _, wantID := range []string{
		"app-container:tower:exit0-loop",
		"app-container:tower:nonzero-exit",
		"app-container:tower:oom-worker",
		"app-container:tower:unhealthy-worker",
		"app-container:tower:active-loop",
	} {
		if _, ok := got[wantID]; !ok {
			t.Fatalf("expected %s to be flagged, got flags=%#v", wantID, flags)
		}
	}
	if !strings.Contains(got["app-container:tower:exit0-loop"].Reason, "restarted recently") {
		t.Fatalf("expected recent-restart explanation for rapid exit-0 loop, got %q", got["app-container:tower:exit0-loop"].Reason)
	}
	if !strings.Contains(got["app-container:tower:nonzero-exit"].Reason, "exit code was 137") {
		t.Fatalf("expected exit-code explanation, got %q", got["app-container:tower:nonzero-exit"].Reason)
	}
	if !strings.Contains(got["app-container:tower:oom-worker"].Reason, "OOM-killed") {
		t.Fatalf("expected OOM explanation, got %q", got["app-container:tower:oom-worker"].Reason)
	}

	// Verify the unified readState path applies the same stability check.
	parentID := "docker-host-1"
	stableView := unifiedresources.NewDockerContainerView(&unifiedresources.Resource{
		ID:       "app-container:tower:laravel-worker",
		Name:     "laravel-worker",
		Type:     unifiedresources.ResourceTypeAppContainer,
		Status:   unifiedresources.StatusOnline,
		ParentID: &parentID,
		Docker: &unifiedresources.DockerData{
			ContainerState: "running",
			Health:         "healthy",
			ExitCode:       0,
			OOMKilled:      &oomFalse,
			RestartCount:   48,
			StartedAt:      &stableStart,
			UptimeSeconds:  1800,
		},
	})
	rapidLoopView := unifiedresources.NewDockerContainerView(&unifiedresources.Resource{
		ID:       "app-container:tower:exit0-loop",
		Name:     "exit0-loop",
		Type:     unifiedresources.ResourceTypeAppContainer,
		Status:   unifiedresources.StatusOnline,
		ParentID: &parentID,
		Docker: &unifiedresources.DockerData{
			ContainerState: "running",
			Health:         "healthy",
			ExitCode:       0,
			OOMKilled:      &oomFalse,
			RestartCount:   12,
			StartedAt:      &recentStart,
			UptimeSeconds:  20,
		},
	})
	readStateFlags := triageContainerRestartChecksState(patrolRuntimeState{
		readState: &mockReadState{dockerCtrs: []*unifiedresources.DockerContainerView{&stableView, &rapidLoopView}},
	}, nil)
	if len(readStateFlags) != 1 || readStateFlags[0].ResourceID != "app-container:tower:exit0-loop" {
		t.Fatalf("unified readState restart triage = %#v, want only rapid exit-0 loop", readStateFlags)
	}
}

func TestTriageAlertChecks(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		ActiveAlerts: []models.Alert{
			{ResourceID: "qemu/100", ResourceName: "web-01", Type: "cpu", Level: "critical", Message: "CPU too high"},
			{ResourceID: "storage/local", ResourceName: "local", Type: "backup", Level: "warning", Message: "Backup failed"},
			{ResourceID: "node/pve1", ResourceName: "pve1", Type: "unknown", Level: "info", Message: ""},
		},
	}

	flags := triageAlertChecksState(state, nil)
	if len(flags) != 3 {
		t.Fatalf("expected 3 alert flags, got %d", len(flags))
	}

	cpu := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "qemu/100" })
	if cpu == nil || cpu.Severity != "critical" || cpu.Category != "performance" {
		t.Fatalf("expected critical performance flag for qemu/100, got %#v", cpu)
	}

	backup := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "storage/local" })
	if backup == nil || backup.Severity != "warning" || backup.Category != "backup" {
		t.Fatalf("expected warning backup flag for storage/local, got %#v", backup)
	}

	unknown := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "node/pve1" })
	if unknown == nil || unknown.Severity != "watch" || unknown.Category != "health" {
		t.Fatalf("expected watch health flag for node/pve1, got %#v", unknown)
	}
}

func TestTriageConnectivityChecks(t *testing.T) {
	t.Parallel()
	reachable := false
	state := patrolRuntimeState{
		ConnectionHealth: map[string]bool{
			"pbs-backup1": false,
			"node/pve1":   true,
		},
	}
	guestIntel := map[string]*GuestIntelligence{
		"qemu/100": {Name: "web-01", GuestType: "vm", Reachable: &reachable},
		"lxc/200":  {Name: "worker-ct", GuestType: "lxc", Reachable: &reachable},
	}

	flags := triageConnectivityChecksState(state, guestIntel, nil)
	if len(flags) != 3 {
		t.Fatalf("expected 3 connectivity flags, got %d", len(flags))
	}

	if triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "pbs-backup1" && f.Severity == "critical" }) == nil {
		t.Fatalf("expected critical disconnected flag for pbs-backup1")
	}
	if triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "qemu/100" && f.Severity == "warning" }) == nil {
		t.Fatalf("expected warning unreachable flag for qemu/100")
	}
	ctFlag := triageFindFlag(flags, func(f TriageFlag) bool { return f.ResourceID == "lxc/200" && f.Severity == "warning" })
	if ctFlag == nil || ctFlag.ResourceType != "system-container" {
		t.Fatalf("expected system-container unreachable flag for lxc/200, got %#v", ctFlag)
	}
}

func TestTriageResourceTypeRejectsLegacyKnownTypeAliases(t *testing.T) {
	t.Parallel()
	if got := triageResourceType("host", "qemu/100"); got != "vm" {
		t.Fatalf("expected canonical vm type from resource ID when host alias is provided, got %q", got)
	}
	if got := triageResourceType("container", "qemu/100"); got != "vm" {
		t.Fatalf("expected canonical vm type from resource ID, got %q", got)
	}
	if got := triageResourceType("lxc", "qemu/100"); got != "vm" {
		t.Fatalf("expected canonical vm type from resource ID, got %q", got)
	}
	if got := triageResourceType("docker", "qemu/100"); got != "vm" {
		t.Fatalf("expected canonical vm type from resource ID when docker alias is provided, got %q", got)
	}
	if got := triageResourceType("physical-disk", "disk-1"); got != "physical_disk" {
		t.Fatalf("expected physical-disk alias to normalize to canonical physical_disk, got %q", got)
	}
}

func TestTriageResourceTypeCanonicalResourceIDs(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name       string
		resourceID string
		want       string
	}{
		{name: "vm canonical id", resourceID: "vm:pve1:100", want: "vm"},
		{name: "system container canonical id", resourceID: "system-container:pve1:200", want: "system-container"},
		{name: "oci container canonical id", resourceID: "oci-container:pve1:201", want: "system-container"},
		{name: "node canonical id", resourceID: "node:pve1", want: "node"},
		{name: "app container canonical id", resourceID: "app-container:docker-host-1:abc123", want: "docker-host"},
		{name: "docker host canonical id", resourceID: "docker-host:edge-1", want: "docker-host"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := triageResourceType("", tc.resourceID); got != tc.want {
				t.Fatalf("triageResourceType(%q) = %q, want %q", tc.resourceID, got, tc.want)
			}
		})
	}
}

func TestTriageQuietInfra(t *testing.T) {
	t.Parallel()
	p := &PatrolService{
		findings:   NewFindingsStore(),
		thresholds: DefaultPatrolThresholds(),
	}

	triage := p.runDeterministicTriageState(context.Background(), patrolRuntimeStateForTest(p, models.StateSnapshot{}), nil, nil)
	if triage == nil {
		t.Fatalf("expected triage result, got nil")
	}
	if !triage.IsQuiet {
		t.Fatalf("expected quiet infrastructure state")
	}
	if len(triage.Flags) != 0 {
		t.Fatalf("expected no flags, got %d", len(triage.Flags))
	}
}

func TestTriageNotQuietWithActiveFindings(t *testing.T) {
	t.Parallel()
	store := NewFindingsStore()
	store.Add(&Finding{
		ID:           "finding-1",
		Severity:     FindingSeverityWarning,
		Category:     FindingCategoryGeneral,
		ResourceID:   "node/pve1",
		ResourceName: "pve1",
		ResourceType: "node",
		Title:        "Test finding",
		Description:  "test",
	})

	p := &PatrolService{
		findings:   store,
		thresholds: DefaultPatrolThresholds(),
	}

	triage := p.runDeterministicTriageState(context.Background(), patrolRuntimeStateForTest(p, models.StateSnapshot{}), nil, nil)
	if triage == nil {
		t.Fatalf("expected triage result, got nil")
	}
	if triage.IsQuiet {
		t.Fatalf("expected non-quiet state when active findings exist")
	}
	if len(triage.Flags) != 0 {
		t.Fatalf("expected no deterministic flags, got %d", len(triage.Flags))
	}
}

func TestTriageDeduplication(t *testing.T) {
	t.Parallel()
	p := &PatrolService{
		findings:   NewFindingsStore(),
		thresholds: DefaultPatrolThresholds(),
	}

	state := models.StateSnapshot{
		VMs: []models.VM{
			{
				ID:         "qemu/100",
				Name:       "web-01",
				Status:     "running",
				Template:   false,
				Disk:       models.Disk{Usage: 95.0}, // already percent
				LastBackup: time.Now(),
			},
		},
		ActiveAlerts: []models.Alert{
			{
				ResourceID:   "qemu/100",
				ResourceName: "web-01",
				Type:         "disk",
				Level:        "warning",
				Message:      "Disk alert",
			},
		},
	}

	triage := p.runDeterministicTriageState(context.Background(), patrolRuntimeStateForTest(p, state), nil, nil)
	if triage == nil {
		t.Fatalf("expected triage result, got nil")
	}

	capacityFlags := triageFilterFlags(triage.Flags, func(f TriageFlag) bool {
		return f.ResourceID == "qemu/100" && f.Category == "capacity"
	})
	if len(capacityFlags) != 1 {
		t.Fatalf("expected 1 deduplicated capacity flag for qemu/100, got %d", len(capacityFlags))
	}
	if capacityFlags[0].Severity != "critical" {
		t.Fatalf("expected deduplicated severity critical, got %q", capacityFlags[0].Severity)
	}
}

func TestTriageDeduplicationDistinctMetrics(t *testing.T) {
	t.Parallel()
	p := &PatrolService{
		findings:   NewFindingsStore(),
		thresholds: DefaultPatrolThresholds(),
	}

	// Node with both CPU and memory above thresholds — should produce TWO performance flags.
	state := models.StateSnapshot{
		Nodes: []models.Node{
			{
				ID:     "node/pve1",
				Name:   "pve1",
				CPU:    0.92,                       // CPU is 0-1 scale (92%)
				Memory: models.Memory{Usage: 92.0}, // already percent
			},
		},
	}

	triage := p.runDeterministicTriageState(context.Background(), patrolRuntimeStateForTest(p, state), nil, nil)
	if triage == nil {
		t.Fatalf("expected triage result, got nil")
	}

	perfFlags := triageFilterFlags(triage.Flags, func(f TriageFlag) bool {
		return f.ResourceID == "node/pve1" && f.Category == "performance"
	})
	if len(perfFlags) != 2 {
		t.Fatalf("expected 2 distinct performance flags (cpu + memory), got %d", len(perfFlags))
	}

	cpuFlag := triageFindFlag(perfFlags, func(f TriageFlag) bool { return f.Metric == "cpu" })
	memFlag := triageFindFlag(perfFlags, func(f TriageFlag) bool { return f.Metric == "memory" })
	if cpuFlag == nil {
		t.Fatal("expected CPU performance flag")
	}
	if memFlag == nil {
		t.Fatal("expected memory performance flag")
	}
}

func TestFormatTriageSections(t *testing.T) {
	t.Parallel()
	triage := &TriageResult{
		Flags: []TriageFlag{
			{
				ResourceID:   "qemu/100",
				ResourceName: "web-01",
				ResourceType: "vm",
				Category:     "performance",
				Severity:     "warning",
				Reason:       "Memory at 92% (threshold: 88%)",
				Metric:       "memory",
			},
		},
		Summary: TriageSummary{
			TotalNodes:         1,
			TotalGuests:        2,
			RunningGuests:      2,
			StoppedGuests:      0,
			TotalStoragePools:  1,
			TotalPhysicalDisks: 0,
			TotalStorage:       1,
			TotalDocker:        1,
			TotalTrueNAS:       1,
			TotalPBS:           1,
			TotalPMG:           0,
			FlaggedCount:       1,
		},
		FlaggedIDs: map[string]bool{"qemu/100": true},
	}

	out := formatTriageOverviewSection(triage) + formatTriageFlagsSection(triage) + formatTriageHealthySummarySection(triage)
	if !strings.Contains(out, "# Deterministic Triage Results") {
		t.Fatalf("expected title in output, got:\n%s", out)
	}
	if !strings.Contains(out, "| Resource | Resource ID | Type | Flag | Severity | Detail |") {
		t.Fatalf("expected table header in output, got:\n%s", out)
	}
	if !strings.Contains(out, "web-01") || !strings.Contains(out, "High Memory") {
		t.Fatalf("expected resource row in output, got:\n%s", out)
	}
	if !strings.Contains(out, "## Resources without triage flags") {
		t.Fatalf("expected healthy summary section, got:\n%s", out)
	}
	if !strings.Contains(out, "Scanned 7 resources: 0 hosts, 1 nodes, 2 guests, 1 storage resources (1 pools, 0 physical disks), 1 docker hosts, 1 TrueNAS systems, 1 PBS, 0 PMG.") {
		t.Fatalf("expected explicit storage breakdown in scanned summary, got:\n%s", out)
	}
	if !strings.Contains(out, "Storage: 1 unflagged (all storage: 1 pools, 0 physical disks)") {
		t.Fatalf("expected storage resources wording in output, got:\n%s", out)
	}
}

func TestTriageBuildSummaryState_UsesReadStateWhenLegacySlicesEmpty(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		readState: &mockReadState{
			nodes: []*unifiedresources.NodeView{
				func() *unifiedresources.NodeView {
					node := unifiedresources.NewNodeView(&unifiedresources.Resource{
						ID:     "node/pve1",
						Name:   "pve1",
						Type:   unifiedresources.ResourceTypeAgent,
						Status: unifiedresources.StatusOnline,
					})
					return &node
				}(),
			},
			vms: []*unifiedresources.VMView{
				func() *unifiedresources.VMView {
					vm := unifiedresources.NewVMView(&unifiedresources.Resource{
						ID:     "qemu/100",
						Name:   "vm-run",
						Type:   unifiedresources.ResourceTypeVM,
						Status: "running",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID: "qemu/100",
							VMID:     100,
							NodeName: "pve1",
						},
					})
					return &vm
				}(),
				func() *unifiedresources.VMView {
					vm := unifiedresources.NewVMView(&unifiedresources.Resource{
						ID:     "qemu/101",
						Name:   "vm-stop",
						Type:   unifiedresources.ResourceTypeVM,
						Status: "stopped",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID: "qemu/101",
							VMID:     101,
							NodeName: "pve1",
						},
					})
					return &vm
				}(),
			},
			containers: []*unifiedresources.ContainerView{
				func() *unifiedresources.ContainerView {
					ct := unifiedresources.NewContainerView(&unifiedresources.Resource{
						ID:     "lxc/200",
						Name:   "ct-run",
						Type:   unifiedresources.ResourceTypeSystemContainer,
						Status: "running",
						Proxmox: &unifiedresources.ProxmoxData{
							SourceID: "lxc/200",
							VMID:     200,
							NodeName: "pve1",
						},
					})
					return &ct
				}(),
			},
			storage: []*unifiedresources.StoragePoolView{
				func() *unifiedresources.StoragePoolView {
					storage := unifiedresources.NewStoragePoolView(&unifiedresources.Resource{
						ID:     "storage/local",
						Name:   "local",
						Type:   unifiedresources.ResourceTypeStorage,
						Status: unifiedresources.StatusOnline,
					})
					return &storage
				}(),
			},
			dockerHosts: []*unifiedresources.DockerHostView{
				func() *unifiedresources.DockerHostView {
					host := unifiedresources.NewDockerHostView(&unifiedresources.Resource{
						ID:     "docker-host-1",
						Name:   "docker-a",
						Type:   unifiedresources.ResourceTypeAppContainer,
						Status: unifiedresources.StatusOnline,
					})
					return &host
				}(),
			},
			hosts: []*unifiedresources.HostView{
				func() *unifiedresources.HostView {
					host := unifiedresources.NewHostView(&unifiedresources.Resource{
						ID:     "truenas-1",
						Name:   "truenas-main",
						Type:   unifiedresources.ResourceTypeAgent,
						Status: unifiedresources.StatusOnline,
						Agent: &unifiedresources.AgentData{
							Hostname: "truenas-main",
							Platform: "truenas",
						},
					})
					return &host
				}(),
			},
			pbs: []*unifiedresources.PBSInstanceView{
				func() *unifiedresources.PBSInstanceView {
					pbs := unifiedresources.NewPBSInstanceView(&unifiedresources.Resource{
						ID:     "pbs-1",
						Name:   "pbs-a",
						Type:   unifiedresources.ResourceTypePBS,
						Status: unifiedresources.StatusOnline,
					})
					return &pbs
				}(),
			},
			pmg: []*unifiedresources.PMGInstanceView{
				func() *unifiedresources.PMGInstanceView {
					pmg := unifiedresources.NewPMGInstanceView(&unifiedresources.Resource{
						ID:     "pmg-1",
						Name:   "pmg-a",
						Type:   unifiedresources.ResourceTypePMG,
						Status: unifiedresources.StatusOnline,
					})
					return &pmg
				}(),
			},
		},
		unifiedResourceProvider: &mockUnifiedResourceProvider{
			getByTypeFunc: func(t unifiedresources.ResourceType) []unifiedresources.Resource {
				if t != unifiedresources.ResourceTypePhysicalDisk {
					return nil
				}
				return []unifiedresources.Resource{
					{
						ID:   "disk-1",
						Name: "sda",
						Type: unifiedresources.ResourceTypePhysicalDisk,
						PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
							DevPath: "/dev/sda",
							Model:   "sda",
							Health:  "PASSED",
						},
					},
				}
			},
		},
	}

	summary := triageBuildSummaryState(state, map[string]bool{"qemu/100": true})
	if summary.TotalNodes != 1 || summary.TotalStoragePools != 1 || summary.TotalPhysicalDisks != 1 || summary.TotalStorage != 2 || summary.TotalDocker != 1 || summary.TotalTrueNAS != 1 || summary.TotalPBS != 1 || summary.TotalPMG != 1 {
		t.Fatalf("unexpected non-guest summary counts from readState: %#v", summary)
	}
	if summary.TotalGuests != 3 || summary.RunningGuests != 2 || summary.StoppedGuests != 1 {
		t.Fatalf("unexpected guest summary counts from readState: %#v", summary)
	}
	if summary.FlaggedCount != 1 {
		t.Fatalf("expected flagged count to be preserved, got %#v", summary)
	}
}

func TestTriageAlertChecksState_ResolvesTrueNASHostsToCanonicalResourceType(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		Hosts: []models.Host{
			{
				ID:          "truenas-1",
				Hostname:    "truenas-main",
				DisplayName: "TrueNAS Main",
				Platform:    "truenas",
				Status:      "online",
			},
		},
		ActiveAlerts: []models.Alert{
			{
				ResourceID:   "truenas-1",
				ResourceName: "TrueNAS Main",
				Type:         "offline",
				Level:        "critical",
				Message:      "TrueNAS is offline",
			},
		},
	}

	flags := triageAlertChecksState(state, nil)
	if len(flags) != 1 {
		t.Fatalf("expected 1 alert-backed triage flag, got %d", len(flags))
	}
	if flags[0].ResourceType != "agent" {
		t.Fatalf("expected canonical agent resource type, got %#v", flags[0])
	}
}

func TestTriageRuntimeResourceType_CanonicalizesTrueNASConnectionIDsToAgent(t *testing.T) {
	t.Parallel()
	if got := triageRuntimeResourceType(patrolRuntimeState{}, "", "truenas-main"); got != "agent" {
		t.Fatalf("expected truenas connection IDs to canonicalize to agent, got %q", got)
	}
}

func TestTriageAlertChecksState_TakesResourceTypeFromTheAlertingResource(t *testing.T) {
	t.Parallel()
	state := patrolRuntimeState{
		VMs:        []models.VM{{ID: "vm-c669d413ed2578e7", Name: "old-test-vm", Status: "stopped"}},
		Containers: []models.Container{{ID: "system-container-1a2b", Name: "jellyfin", Status: "stopped"}},
		Storage:    []models.Storage{{ID: "pool-77aa", Name: "tank"}},
		Nodes:      []models.Node{{ID: "agent-55cc", Name: "pve"}},
	}
	want := map[string]string{
		"vm-c669d413ed2578e7":   "vm",
		"system-container-1a2b": "system-container",
		"pool-77aa":             "storage",
		"agent-55cc":            "node",
	}
	for id := range want {
		state.ActiveAlerts = append(state.ActiveAlerts, models.Alert{
			ResourceID: id, Type: "powered-off", Level: "warning", Message: "stopped",
		})
	}

	flags := triageAlertChecksState(state, nil)
	if len(flags) != len(want) {
		t.Fatalf("expected %d flags, got %#v", len(want), flags)
	}
	for _, flag := range flags {
		if flag.ResourceType != want[flag.ResourceID] {
			t.Errorf("%s: resource type = %q, want %q", flag.ResourceID, flag.ResourceType, want[flag.ResourceID])
		}
	}
}

func triageFindFlag(flags []TriageFlag, predicate func(TriageFlag) bool) *TriageFlag {
	for _, flag := range flags {
		if predicate(flag) {
			flagCopy := flag
			return &flagCopy
		}
	}
	return nil
}

func triageFilterFlags(flags []TriageFlag, predicate func(TriageFlag) bool) []TriageFlag {
	filtered := make([]TriageFlag, 0)
	for _, flag := range flags {
		if predicate(flag) {
			filtered = append(filtered, flag)
		}
	}
	return filtered
}

// The metrics history and the learned baselines are kept under a guest's source
// ID and in percent, while Patrol reads the inventory by canonical ID.
func TestTriageComparesGuestWithItsOwnBaseline(t *testing.T) {
	t.Parallel()
	now := time.Now()
	observation := models.MemoryObservation{State: "current", Source: "guest-agent-meminfo", ObservedAt: now}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes: []models.Node{{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: "online", CPU: 0.2, Memory: models.Memory{Usage: 50, Total: 100, Used: 50}, LastSeen: now}},
		VMs: []models.VM{{
			ID: "lab:pve1:101", VMID: 101, Name: "plex", Node: "pve1", Instance: "lab", Type: "qemu", Status: "running", LastSeen: now, LastBackup: now,
			CPU: 0.72, Memory: models.Memory{Usage: 40, Total: 100, Used: 40, Observation: observation},
		}},
	})
	if id := registry.VMs()[0].ID(); id == "lab:pve1:101" {
		t.Fatalf("test needs a canonical ID that differs from the source ID, got %q", id)
	}

	history := monitoring.NewMetricsHistory(1000, 24*time.Hour)
	baselines := NewBaselineStore(DefaultBaselineConfig())
	var points []BaselineMetricPoint
	for i := range 200 {
		value := 0.4 + float64(i%3)*0.1
		points = append(points, BaselineMetricPoint{Value: value, Timestamp: now.Add(-time.Duration(200-i) * 30 * time.Second)})
	}
	if err := baselines.Learn("lab:pve1:101", "vm", "cpu", points); err != nil {
		t.Fatal(err)
	}

	ps := NewPatrolService(nil, nil)
	ps.SetBaselineStore(baselines)
	ps.SetMetricsHistoryProvider(NewMetricsHistoryAdapter(history))
	result := ps.runDeterministicTriageState(t.Context(), patrolRuntimeState{readState: registry}, nil, nil)

	flag := triageFindFlag(result.Flags, func(f TriageFlag) bool { return f.Category == "anomaly" && f.Metric == "cpu" })
	if flag == nil {
		t.Fatalf("transcoding at 72%% against an idle baseline was not noticed: %#v", result.Flags)
	}
	if flag.ResourceID != registry.VMs()[0].ID() || flag.ReportID == "" {
		t.Errorf("anomaly must name the canonical resource: %#v", flag)
	}
	if !strings.HasPrefix(flag.Reason, "CPU at 72% vs baseline 0.5%") {
		t.Errorf("Reason = %q", flag.Reason)
	}
}
