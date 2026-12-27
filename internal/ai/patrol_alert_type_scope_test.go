package ai

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// modelAlert is an active alert as the monitor publishes it.
func modelAlert(active alerts.Alert) models.Alert {
	return models.Alert{
		ID: active.ID, Type: active.Type, Level: string(active.Level),
		ResourceID: active.ResourceID, ResourceName: active.ResourceName,
		Node: active.Node, Instance: active.Instance, Message: active.Message,
		Value: active.Value, Threshold: active.Threshold, StartTime: active.StartTime,
		Acknowledged: active.Acknowledged, Metadata: active.Metadata,
	}
}

// Every alert the alert manager raises for a collected resource starts a run
// that looks at that resource. The alerts here come from the real alert
// manager, so a producer that names its subject in a way the inventory cannot
// bind shows up as "scope could not be resolved", which is what the operator
// would get instead of a check.
func TestPatrolAlertRunsResolveForEveryAlertType(t *testing.T) {
	t.Parallel()
	now := time.Now()
	oom := true
	containerID := strings.Repeat("ab12", 16)
	full := models.Disk{Total: 1000, Used: 970, Free: 30, Usage: 97}
	hot := models.Memory{Total: 1000, Used: 990, Free: 10, Usage: 99}

	node := models.Node{ID: "pve-pve1", Name: "pve1", Instance: "pve", Status: "offline", ConnectionHealth: "error", LastSeen: now}
	busyNode := models.Node{ID: "pve-pve2", Name: "pve2", Instance: "pve", Status: "online", ConnectionHealth: "healthy", CPU: 0.99, Memory: hot, Disk: full, LastSeen: now}
	vm := models.VM{ID: "pve:pve2:100", VMID: 100, Name: "web", Node: "pve2", Instance: "pve", Status: "running", Type: "qemu", CPU: 0.99, CPUs: 2, Memory: hot, Disk: full, LastSeen: now}
	offVM := models.VM{ID: "pve:pve2:101", VMID: 101, Name: "mail", Node: "pve2", Instance: "pve", Status: "stopped", Type: "qemu", LastSeen: now}
	ct := models.Container{ID: "pve:pve2:200", VMID: 200, Name: "dns", Node: "pve2", Instance: "pve", Status: "running", Type: "lxc", CPU: 0.99, CPUs: 2, Memory: hot, Disk: full, LastSeen: now}
	host := models.Host{ID: "agent-1", Hostname: "nas", MachineID: "machine-nas", Status: "online", LastSeen: now, CPUUsage: 99, CPUCount: 4, Memory: hot,
		Disks:   []models.Disk{{Mountpoint: "/data", Device: "/dev/sdb1", Total: 1000, Used: 970, Free: 30, Usage: 97}},
		RAID:    []models.HostRAIDArray{{Device: "/dev/md0", Level: "raid1", State: "degraded", RequiredDevices: 2, TotalDevices: 2, ActiveDevices: 1, WorkingDevices: 1, FailedDevices: 1}},
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "sda", Model: "WD Red", Serial: "WD-1", Type: "sata", Temperature: 80, Health: "FAILED"}}}}
	offHost := models.Host{ID: "agent-2", Hostname: "backup-box", MachineID: "machine-backup", Status: "offline", LastSeen: now.Add(-time.Hour)}
	dockerHost := models.DockerHost{ID: "dock-1", AgentID: "dock-1", MachineID: "machine-dock", Hostname: "docker-box", Status: "online", LastSeen: now, IntervalSeconds: 30,
		Swarm: &models.DockerSwarmInfo{NodeID: "n1", NodeRole: "manager", ClusterID: "swarm-1", LocalState: "active", ControlAvailable: true},
		Containers: []models.DockerContainer{
			{ID: containerID, Name: "db", State: "running", Health: "unhealthy", Status: "Up 2 hours (unhealthy)", CPUPercent: 99, MemoryPercent: 99, MemoryUsage: 990, MemoryLimit: 1000},
			{ID: strings.Repeat("cd34", 16), Name: "worker", State: "exited", Status: "Exited (137) 1 minute ago", ExitCode: 137, OOMKilled: &oom},
		},
		Services: []models.DockerService{{ID: "svc1", Name: "api", Mode: "replicated", DesiredTasks: 3, RunningTasks: 0}}}
	offDocker := models.DockerHost{ID: "dock-2", AgentID: "dock-2", MachineID: "machine-dock2", Hostname: "docker-two", Status: "offline", LastSeen: now.Add(-time.Hour)}
	storage := models.Storage{ID: "pve-pve2-tank", Name: "tank", Node: "pve2", Instance: "pve", Type: "zfspool", Status: "available", Total: 1000, Used: 970, Free: 30, Usage: 97, Content: "images", Enabled: true, Active: true, LastSeen: now,
		ZFSPool: &models.ZFSPool{Name: "tank", State: "DEGRADED", ReadErrors: 4, DetailsRead: true, Devices: []models.ZFSDevice{{Name: "sdc", Type: "disk", State: "FAULTED", ReadErrors: 4}}}}
	offStorage := models.Storage{ID: "pve-pve2-nfs", Name: "nfs", Node: "pve2", Instance: "pve", Type: "nfs", Status: "unavailable", Enabled: true, LastSeen: now}
	pbs := models.PBSInstance{ID: "pbs-pbs1", Name: "pbs1", Host: "https://pbs1:8007", Status: "offline", ConnectionHealth: "error", LastSeen: now,
		Datastores: []models.PBSDatastore{{Name: "store1", Total: 1000, Used: 970, Free: 30, Usage: 97, Status: "available"}}}
	pbsStore := models.Storage{ID: "pbs-pbs1-store1", AliasIDs: []string{"pbs-pbs1/store1"}, Name: "store1", Node: "pbs1", Instance: "pbs-pbs1", Type: "pbs", Status: "available", Total: 1000, Used: 970, Free: 30, Usage: 97, Content: "backup", Shared: true, Enabled: true, Active: true, LastSeen: now}
	pmg := models.PMGInstance{ID: "pmg-mx1", Name: "mx1", Host: "https://mx1:8006", Status: "offline", ConnectionHealth: "error", LastSeen: now}
	busyPMG := models.PMGInstance{ID: "pmg-mx2", Name: "mx2", Host: "https://mx2:8006", Status: "online", ConnectionHealth: "healthy", LastSeen: now,
		Nodes: []models.PMGNodeStatus{{Name: "mx2", Status: "online", QueueStatus: &models.PMGQueueStatus{Deferred: 9000, Total: 9000, OldestAge: 90000, UpdatedAt: now}}}}
	disk := models.PhysicalDisk{ID: "pve-pve2--dev-sdd", Node: "pve2", Instance: "pve", DevPath: "/dev/sdd", Model: "Samsung 870", Serial: "S1", Type: "ssd", Size: 1 << 40, Health: "FAILED", Wearout: 3, Temperature: 85, LastChecked: now}

	snapshot := models.StateSnapshot{
		Nodes: []models.Node{node, busyNode}, VMs: []models.VM{vm, offVM}, Containers: []models.Container{ct},
		Hosts: []models.Host{host, offHost}, DockerHosts: []models.DockerHost{dockerHost, offDocker},
		Storage: []models.Storage{storage, offStorage, pbsStore}, PBSInstances: []models.PBSInstance{pbs},
		PMGInstances: []models.PMGInstance{pmg, busyPMG}, PhysicalDisks: []models.PhysicalDisk{disk},
		KubernetesClusters: []models.KubernetesCluster{{ID: "k8s-1", AgentID: "k8s-agent", Name: "prod", Status: "online", LastSeen: now,
			Nodes:       []models.KubernetesNode{{UID: "kn1", Name: "worker-1", Ready: false}},
			Pods:        []models.KubernetesPod{{UID: "kp1", Name: "shop-7d9", Namespace: "shop", NodeName: "worker-1", Phase: "Pending"}},
			Deployments: []models.KubernetesDeployment{{UID: "kd1", Name: "shop", Namespace: "shop", DesiredReplicas: 1}}}},
	}

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.TimeThresholds = map[string]int{"guest": 0, "node": 0, "storage": 0, "pbs": 0, "agent": 0, "docker": 0, "pmg": 0}
	cfg.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 0, "memory": 0, "disk": 0, "usage": 0, "temperature": 0}}
	manager.UpdateConfig(cfg)
	pveDisk := proxmox.Disk{DevPath: disk.DevPath, Model: disk.Model, Serial: disk.Serial, Type: disk.Type, Health: disk.Health, Wearout: disk.Wearout, Size: disk.Size}
	for range 6 {
		manager.CheckNode(node)
		manager.CheckNode(busyNode)
		manager.CheckGuest(vm, "pve")
		manager.CheckGuest(offVM, "pve")
		manager.CheckGuest(ct, "pve")
		manager.CheckHost(host)
		manager.HandleHostOffline(offHost)
		manager.CheckDockerHost(dockerHost)
		manager.HandleDockerHostOffline(offDocker)
		manager.CheckStorage(storage)
		manager.CheckStorage(offStorage)
		manager.CheckStorage(pbsStore)
		manager.CheckPBS(pbs)
		manager.CheckPMG(pmg)
		manager.CheckPMG(busyPMG)
		manager.CheckDiskHealth("pve", "pve2", pveDisk)
		manager.CheckProxmoxDiskTemperature("pve", "pve2", alerts.ProxmoxDiskTemperatureReading{Disk: pveDisk, Celsius: 85})
		time.Sleep(20 * time.Millisecond)
	}
	for _, active := range manager.GetActiveAlerts() {
		snapshot.ActiveAlerts = append(snapshot.ActiveAlerts, modelAlert(active))
	}

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	registry.IngestResources([]unifiedresources.Resource{
		{ID: "agent-truenas", Type: unifiedresources.ResourceTypeAgent, Technology: "truenas", Name: "truenas", Status: unifiedresources.StatusOnline, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS}, TrueNAS: &unifiedresources.TrueNASData{}, Agent: &unifiedresources.AgentData{Hostname: "truenas", Platform: "truenas"}},
		{ID: "storage-truenas-pool", Type: unifiedresources.ResourceTypeStorage, Name: "bulk", Status: unifiedresources.StatusWarning, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS}, Storage: &unifiedresources.StorageMeta{Type: "zfs-pool"}},
		{ID: "disk-truenas", Type: unifiedresources.ResourceTypePhysicalDisk, Name: "da0", Status: unifiedresources.StatusWarning, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS}, PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: "/dev/da0", Serial: "TN-1"}},
		{ID: "vm-vmware", Type: unifiedresources.ResourceTypeVM, Technology: "vmware", Name: "erp", Status: unifiedresources.StatusOnline, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware}, VMware: &unifiedresources.VMwareData{}},
		{ID: "endpoint-website", Type: unifiedresources.ResourceTypeNetworkEndpoint, Name: "website", Status: unifiedresources.StatusOffline, LastSeen: now, Sources: []unifiedresources.DataSource{unifiedresources.SourceAvailability}},
	})
	// Kubernetes, TrueNAS, vSphere and availability alerts carry the canonical
	// resource ID (SyncUnifiedResourceIncidents, CheckUnifiedResource).
	for _, resource := range registry.List() {
		snapshot.ActiveAlerts = append(snapshot.ActiveAlerts, models.Alert{
			ID: resource.ID + "::incident", Type: string(resource.Type) + " by canonical ID", Level: "critical",
			ResourceID: resource.ID, ResourceName: resource.Name, StartTime: now,
		})
	}
	state := newPatrolRuntimeStateWithProviders(snapshot, registry, unifiedresources.NewUnifiedAIAdapter(registry))
	owners := map[string]string{
		"pve-pve1": "pve1", "pve-pve2": "pve2", "pve:pve2:100": "web", "pve:pve2:101": "mail", "pve:pve2:200": "dns",
		"agent:agent-1": "nas", "agent:agent-1/disk:data": "nas", "agent:agent-1/disk:sda": "nas", "agent:agent-1/disk_temp:sda": "nas",
		"agent:agent-1/raid:md0": "nas", "agent:agent-2": "backup-box", "docker:dock-2": "docker-two", "docker:dock-1/service/svc1": "docker-box",
		"docker:dock-1/" + containerID: "db", "docker:dock-1/" + strings.Repeat("cd34", 16): "worker",
		"pve-pve2-tank": "tank", "pve-pve2-tank/zfs-pool:tank": "tank", "pve-pve2-tank/zfs-pool:tank/device:sdc": "tank", "pve-pve2-nfs": "nfs",
		"pbs-pbs1": "pbs1", "pbs-pbs1-store1": "store1", "pmg-mx1": "mx1", "pmg-mx2": "mx2", "pve:pve2:disk:dev-sdd": "Samsung 870",
	}
	seen := make(map[string]bool)
	for _, alert := range snapshot.ActiveAlerts {
		seen[alert.ResourceID] = true
		owner, raised := owners[alert.ResourceID]
		if !raised {
			owner = alert.ResourceName
		}
		resolved, resolution := resolvePatrolScopeState(state, AlertTriggeredPatrolScope(alert.ID, alert.ResourceID, "", alert.Type))
		filtered := filterPatrolStateByScopeState(state, resolved)
		var names []string
		for _, resource := range filtered.unifiedResourceProvider.GetAll() {
			names = append(names, resource.Name)
		}
		if len(resolution.UnmatchedResourceIDs)+len(resolution.AmbiguousResourceIDs) != 0 || !slices.Contains(names, owner) {
			t.Errorf("%s alert on %s: the run looks at %v, want %q (unmatched %v, ambiguous %v)", alert.Type, alert.ResourceID,
				names, owner, resolution.UnmatchedResourceIDs, resolution.AmbiguousResourceIDs)
			continue
		}
		if resolved.AlertContext == nil || resolved.AlertContext.ResourceID != alert.ResourceID {
			t.Errorf("%s alert on %s: the run lost the alert that started it: %+v", alert.Type, alert.ResourceID, resolved.AlertContext)
		}
		if !slices.ContainsFunc(filtered.ActiveAlerts, func(a models.Alert) bool { return a.ID == alert.ID }) {
			t.Errorf("%s alert on %s: the scoped state dropped the alert", alert.Type, alert.ResourceID)
		}
	}
	for ref := range owners {
		if !seen[ref] {
			t.Errorf("the alert manager raised no alert on %s, so the table no longer covers it", ref)
		}
	}
}
