package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type nodeFilterMockPVEClient struct {
	stubPVEClient

	mu              sync.Mutex
	nodes           []proxmox.Node
	clusterStatuses []proxmox.ClusterStatus
	resources       []proxmox.ClusterResource
	storagesByNode  map[string][]proxmox.Storage
	disksByNode     map[string][]proxmox.Disk
	replicationJobs []proxmox.ReplicationJob

	queriedNodes map[string][]string
}

func (c *nodeFilterMockPVEClient) record(op, node string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.queriedNodes == nil {
		c.queriedNodes = make(map[string][]string)
	}
	c.queriedNodes[op] = append(c.queriedNodes[op], node)
}

func (c *nodeFilterMockPVEClient) callsForNode(node string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ops []string
	for op, list := range c.queriedNodes {
		for _, n := range list {
			if n == node {
				ops = append(ops, op)
			}
		}
	}
	return ops
}

func (c *nodeFilterMockPVEClient) GetNodes(context.Context) ([]proxmox.Node, error) {
	return append([]proxmox.Node(nil), c.nodes...), nil
}

func (c *nodeFilterMockPVEClient) GetClusterStatus(context.Context) ([]proxmox.ClusterStatus, error) {
	return append([]proxmox.ClusterStatus(nil), c.clusterStatuses...), nil
}

func (c *nodeFilterMockPVEClient) GetNodeStatus(_ context.Context, node string) (*proxmox.NodeStatus, error) {
	c.record("GetNodeStatus", node)
	return &proxmox.NodeStatus{
		Uptime: 3600,
		Memory: &proxmox.MemoryStatus{Total: 16 << 30, Used: 4 << 30, Free: 12 << 30},
		RootFS: &proxmox.RootFS{Total: 100 << 30, Used: 20 << 30, Free: 80 << 30},
	}, nil
}

func (c *nodeFilterMockPVEClient) GetNodeRRDData(_ context.Context, node string, _ string, _ string, _ []string) ([]proxmox.NodeRRDPoint, error) {
	c.record("GetNodeRRDData", node)
	return nil, nil
}

func (c *nodeFilterMockPVEClient) GetClusterResources(_ context.Context, resourceType string) ([]proxmox.ClusterResource, error) {
	if resourceType == "vm" {
		return append([]proxmox.ClusterResource(nil), c.resources...), nil
	}
	return nil, nil
}

func (c *nodeFilterMockPVEClient) GetVMStatus(_ context.Context, node string, vmid int) (*proxmox.VMStatus, error) {
	c.record("GetVMStatus", node)
	return &proxmox.VMStatus{Status: "running", CPU: 0.1, Mem: 1 << 30, MaxMem: 4 << 30}, nil
}

func (c *nodeFilterMockPVEClient) GetContainerStatus(_ context.Context, node string, vmid int) (*proxmox.Container, error) {
	c.record("GetContainerStatus", node)
	return &proxmox.Container{VMID: proxmox.FlexInt(vmid), Status: "running", CPU: 0.05, Mem: 512 << 20, MaxMem: 2 << 30}, nil
}

func (c *nodeFilterMockPVEClient) GetVMs(_ context.Context, node string) ([]proxmox.VM, error) {
	c.record("GetVMs", node)
	return nil, nil
}

func (c *nodeFilterMockPVEClient) GetContainers(_ context.Context, node string) ([]proxmox.Container, error) {
	c.record("GetContainers", node)
	return nil, nil
}

func (c *nodeFilterMockPVEClient) GetAllStorage(context.Context) ([]proxmox.Storage, error) {
	return nil, nil
}

func (c *nodeFilterMockPVEClient) GetStorage(_ context.Context, node string) ([]proxmox.Storage, error) {
	c.record("GetStorage", node)
	return append([]proxmox.Storage(nil), c.storagesByNode[node]...), nil
}

func (c *nodeFilterMockPVEClient) GetDisks(_ context.Context, node string) ([]proxmox.Disk, error) {
	c.record("GetDisks", node)
	return append([]proxmox.Disk(nil), c.disksByNode[node]...), nil
}

func (c *nodeFilterMockPVEClient) GetReplicationStatus(context.Context) ([]proxmox.ReplicationJob, error) {
	return append([]proxmox.ReplicationJob(nil), c.replicationJobs...), nil
}

func (c *nodeFilterMockPVEClient) GetBackups(_ context.Context, node string, _ string) ([]proxmox.StorageContent, error) {
	c.record("GetBackups", node)
	return nil, nil
}

func TestPVEClusterNodeIncludeExcludeFiltering(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	instanceName := "dept-cluster"
	monitorPhysicalDisks := true
	m := newTestPVEMonitor(instanceName)
	defer m.alertManager.Stop()
	defer m.notificationMgr.Stop()

	cfg := m.config
	cfg.PVEInstances[0] = config.PVEInstance{
		Name:                 instanceName,
		Host:                 "https://10.0.0.1:8006",
		IsCluster:            true,
		ClusterName:          "multi-dept",
		MonitorVMs:           true,
		MonitorContainers:    true,
		MonitorStorage:       true,
		MonitorBackups:       false,
		MonitorPhysicalDisks: &monitorPhysicalDisks,
		IncludeNodes:         []string{"pve1", "pve2"},
		ExcludeNodes:         []string{"PVE2"}, // exclude takes precedence over include
		ClusterEndpoints: []config.ClusterEndpoint{
			{NodeName: "pve1", Host: "https://pve1:8006", IP: "10.0.0.1", Online: true},
			{NodeName: "pve2", Host: "https://pve2:8006", IP: "10.0.0.2", Online: true},
			{NodeName: "pve3", Host: "https://pve3:8006", IP: "10.0.0.3", Online: true},
		},
	}
	m.lastClusterCheck = map[string]time.Time{instanceName: time.Now()}

	client := &nodeFilterMockPVEClient{
		nodes: []proxmox.Node{
			{Node: "pve1", Status: "online", MaxCPU: 8, MaxMem: 16 << 30},
			{Node: "pve2", Status: "online", MaxCPU: 8, MaxMem: 16 << 30},
			{Node: "pve3", Status: "online", MaxCPU: 8, MaxMem: 16 << 30},
		},
		clusterStatuses: []proxmox.ClusterStatus{
			{Type: "cluster", Name: "multi-dept", Quorate: 1},
			{Type: "node", Name: "pve1", Online: 1, IP: "10.0.0.1"},
			{Type: "node", Name: "pve2", Online: 1, IP: "10.0.0.2"},
			{Type: "node", Name: "pve3", Online: 1, IP: "10.0.0.3"},
		},
		resources: []proxmox.ClusterResource{
			{ID: "qemu/101", Type: "qemu", VMID: 101, Name: "vm-dept-a", Node: "pve1", Status: "running"},
			{ID: "qemu/102", Type: "qemu", VMID: 102, Name: "vm-excluded-override", Node: "pve2", Status: "running"},
			{ID: "lxc/203", Type: "lxc", VMID: 203, Name: "ct-dept-other", Node: "pve3", Status: "running"},
		},
		storagesByNode: map[string][]proxmox.Storage{
			"pve1": {{Storage: "local-pve1", Type: "dir", Active: 1, Enabled: 1, Total: 100 << 30, Used: 10 << 30}},
			"pve2": {{Storage: "local-pve2", Type: "dir", Active: 1, Enabled: 1, Total: 100 << 30, Used: 10 << 30}},
			"pve3": {{Storage: "local-pve3", Type: "dir", Active: 1, Enabled: 1, Total: 100 << 30, Used: 10 << 30}},
		},
		disksByNode: map[string][]proxmox.Disk{
			"pve1": {{DevPath: "/dev/nvme0n1", Model: "NVMe-1", Health: "PASSED"}},
			"pve2": {{DevPath: "/dev/nvme0n1", Model: "NVMe-2", Health: "PASSED"}},
			"pve3": {{DevPath: "/dev/nvme0n1", Model: "NVMe-3", Health: "PASSED"}},
		},
		replicationJobs: []proxmox.ReplicationJob{
			{ID: "101-0", Guest: "101", GuestID: 101, Source: "pve1", Target: "pve2", Enabled: true},
			{ID: "102-0", Guest: "102", GuestID: 102, Source: "pve2", Target: "pve1", Enabled: true},
			{ID: "203-0", Guest: "203", GuestID: 203, Source: "pve3", Target: "pve1", Enabled: true},
		},
	}
	m.replacePVEClient(instanceName, client)

	// Seed pre-existing state from excluded nodes (simulating operator adding filter to an active cluster).
	m.state.UpdateNodesForInstance(instanceName, []models.Node{
		{ID: fmt.Sprintf("%s-pve1", instanceName), Name: "pve1", Instance: instanceName, Status: "online", LastSeen: time.Now()},
		{ID: fmt.Sprintf("%s-pve2", instanceName), Name: "pve2", Instance: instanceName, Status: "online", LastSeen: time.Now()},
		{ID: fmt.Sprintf("%s-pve3", instanceName), Name: "pve3", Instance: instanceName, Status: "online", LastSeen: time.Now()},
	})
	m.state.UpdateVMsForInstance(instanceName, []models.VM{
		{ID: "multi-dept-pve2-102", VMID: 102, Name: "vm-excluded-override", Node: "pve2", Instance: instanceName, Status: "running"},
	})
	m.state.UpdateContainersForInstance(instanceName, []models.Container{
		{ID: "multi-dept-pve3-203", VMID: 203, Name: "ct-dept-other", Node: "pve3", Instance: instanceName, Status: "running"},
	})
	m.state.UpdatePhysicalDisks(instanceName, []models.PhysicalDisk{
		{ID: instanceName + "-pve1-/dev/nvme0n1", Node: "pve1", Instance: instanceName, DevPath: "/dev/nvme0n1"},
		{ID: instanceName + "-pve2-/dev/nvme0n1", Node: "pve2", Instance: instanceName, DevPath: "/dev/nvme0n1"},
		{ID: instanceName + "-pve3-/dev/nvme0n1", Node: "pve3", Instance: instanceName, DevPath: "/dev/nvme0n1"},
	})
	m.state.UpdateStorageForInstance("multi-dept", []models.Storage{
		{ID: "multi-dept-pve1-local-pve1", Name: "local-pve1", Node: "pve1", Instance: "multi-dept"},
		{ID: "multi-dept-pve3-local-pve3", Name: "local-pve3", Node: "pve3", Instance: "multi-dept"},
	})

	// Run full PVE poll cycle with disk skip path first to verify immediate disk pruning.
	m.lastPhysicalDiskPoll[instanceName] = time.Now()
	m.pollPVEInstance(context.Background(), instanceName, client)

	// Wait briefly for async replication & storage goroutines to complete.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		repPending := m.pveReplicationPolls[instanceName]
		m.mu.Unlock()
		m.storagePollMu.Lock()
		storageInFlight := m.storagePollInFlight[instanceName]
		m.storagePollMu.Unlock()
		if repPending == nil && !storageInFlight {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	snap := m.state.GetSnapshot()

	// 1. Only pve1 appears in Nodes.
	if len(snap.Nodes) != 1 || snap.Nodes[0].Name != "pve1" {
		t.Fatalf("Nodes = %+v, want only [pve1]", snap.Nodes)
	}

	// 2. Only pve1's VM appears; excluded nodes' VMs and containers are gone (not grace-retained).
	if len(snap.VMs) != 1 || snap.VMs[0].Node != "pve1" || snap.VMs[0].VMID != 101 {
		t.Fatalf("VMs = %+v, want only pve1 VM 101", snap.VMs)
	}
	if len(snap.Containers) != 0 {
		t.Fatalf("Containers = %+v, want none (pve3 excluded)", snap.Containers)
	}

	// 3. Only pve1's physical disks survive the !shouldPoll skip path.
	if len(snap.PhysicalDisks) != 1 || snap.PhysicalDisks[0].Node != "pve1" {
		t.Fatalf("PhysicalDisks (skip path) = %+v, want only pve1", snap.PhysicalDisks)
	}

	// 4. Only pve1's storage survives; pve3's prior storage is dropped.
	for _, st := range snap.Storage {
		if st.Node != "pve1" && st.Node != "cluster" {
			t.Fatalf("unexpected excluded-node storage retained: %+v", st)
		}
	}

	// 5. Only pve1-sourced replication job appears.
	if len(snap.ReplicationJobs) != 1 || snap.ReplicationJobs[0].SourceNode != "pve1" {
		t.Fatalf("ReplicationJobs = %+v, want only source pve1", snap.ReplicationJobs)
	}

	// 6. Zero per-node Proxmox API calls were issued to excluded nodes pve2 or pve3.
	for _, excluded := range []string{"pve2", "pve3"} {
		if ops := client.callsForNode(excluded); len(ops) > 0 {
			t.Fatalf("excluded node %s received per-node API calls: %v", excluded, ops)
		}
	}

	// 7. ClusterEndpoints stays unfiltered for failover and UI node selection.
	if len(cfg.PVEInstances[0].ClusterEndpoints) != 3 {
		t.Fatalf("ClusterEndpoints = %d, want all 3 preserved", len(cfg.PVEInstances[0].ClusterEndpoints))
	}

	// 8. Placeholder generation respects the filter and does not synthesize cluster-name fallback when all excluded.
	placeholders := m.placeholderNodesForInstance(instanceName)
	if len(placeholders) != 1 || placeholders[0].Name != "pve1" {
		t.Fatalf("placeholderNodesForInstance() = %+v, want only [pve1]", placeholders)
	}
	cfg.PVEInstances[0].IncludeNodes = []string{"nonexistent-node"}
	if emptyPlaceholders := m.placeholderNodesForInstance(instanceName); len(emptyPlaceholders) != 0 {
		t.Fatalf("placeholderNodesForInstance(all filtered out) = %+v, want empty", emptyPlaceholders)
	}

	// 9. Uncertain node reconciliation also omits excluded nodes.
	cfg.PVEInstances[0].IncludeNodes = []string{"pve1"}
	uncertain := m.reconcileUncertainPVENodeInventory(instanceName, &cfg.PVEInstances[0], nil, []models.Node{
		{ID: instanceName + "-pve1", Name: "pve1", Instance: instanceName, Status: "online", LastSeen: time.Now()},
		{ID: instanceName + "-pve3", Name: "pve3", Instance: instanceName, Status: "online", LastSeen: time.Now()},
	})
	if len(uncertain) != 1 || uncertain[0].Name != "pve1" {
		t.Fatalf("reconcileUncertainPVENodeInventory() = %+v, want only [pve1]", uncertain)
	}
}

func TestPVEClusterNodeFilterUnreachableDropsExcludedNodes(t *testing.T) {
	t.Parallel()

	const instanceName = "dept-cluster"
	cfg := &config.Config{
		PVEInstances: []config.PVEInstance{
			{
				Name:         instanceName,
				Host:         "https://192.168.50.10:8006",
				IsCluster:    true,
				ClusterName:  "multi-dept",
				IncludeNodes: []string{"pve1"},
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeName: "pve1", Host: "https://192.168.50.10:8006"},
					{NodeName: "pve2", Host: "https://192.168.50.11:8006"},
				},
			},
		},
	}
	m := &Monitor{
		config:         cfg,
		state:          models.NewState(),
		nodeLastOnline: make(map[string]time.Time),
	}
	m.state.UpdateNodesForInstance(instanceName, []models.Node{
		{ID: instanceName + "-pve1", Name: "pve1", Instance: instanceName, Status: "online", LastSeen: time.Now()},
		{ID: instanceName + "-pve2", Name: "pve2", Instance: instanceName, Status: "online", LastSeen: time.Now()},
	})

	m.markPVEInstanceNodesUnreachable(instanceName)
	nodes := m.state.GetSnapshot().Nodes
	if len(nodes) != 1 || nodes[0].Name != "pve1" {
		t.Fatalf("markPVEInstanceNodesUnreachable() = %+v, want only [pve1]", nodes)
	}

	// Excluding every previously seen node clears stale excluded entries instead of retaining them.
	cfg.PVEInstances[0].IncludeNodes = []string{"nonexistent"}
	m.markPVEInstanceNodesUnreachable(instanceName)
	if remaining := m.state.GetSnapshot().Nodes; len(remaining) != 0 {
		t.Fatalf("markPVEInstanceNodesUnreachable(all excluded) = %+v, want empty", remaining)
	}
}

func TestPVEClusterNodeFilterBackupTaskHistoryRestrictedToken(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	const instanceName = "dept-backup-cluster"
	now := time.Now().UTC()
	taskStart := now.Add(-10 * time.Minute).Unix()
	taskEnd := now.Add(-9 * time.Minute).Unix()

	var mu sync.Mutex
	var requested []string
	record := func(req string) {
		mu.Lock()
		requested = append(requested, req)
		mu.Unlock()
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		record(r.URL.Path + "?" + r.URL.RawQuery)
		switch r.URL.Path {
		case "/api2/json/nodes":
			fmt.Fprint(w, `{"data":[{"node":"pve1","status":"online","maxcpu":8,"maxmem":16000000000},{"node":"pve2","status":"online","maxcpu":8,"maxmem":16000000000}]}`)
		case "/api2/json/nodes/pve1/status":
			fmt.Fprint(w, `{"data":{"cpu":0.1,"uptime":1200,"memory":{"total":16000000000,"used":4000000000}}}`)
		case "/api2/json/nodes/pve1/storage":
			fmt.Fprint(w, `{"data":[{"storage":"local","type":"dir","content":"iso","active":1,"enabled":1,"total":1000,"used":100,"avail":900}]}`)
		case "/api2/json/nodes/pve1/tasks":
			json.NewEncoder(w).Encode(map[string]any{
				"data": []proxmox.Task{
					{
						UPID:      "UPID:pve1:00001000:00002000:67000001:vzdump:101:root@pam:",
						Node:      "pve1",
						ID:        "101",
						Type:      "vzdump",
						Status:    "OK",
						StartTime: taskStart,
						EndTime:   taskEnd,
					},
				},
			})
		case "/api2/json/access/permissions":
			if r.URL.Query().Get("path") == "/nodes/pve1" {
				fmt.Fprint(w, `{"data":{"/nodes/pve1":{"Sys.Audit":1}}}`)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"data":null}`)
		case "/api2/json/cluster/resources":
			fmt.Fprint(w, `{"data":[{"id":"qemu/101","type":"qemu","node":"pve1","vmid":101,"name":"vm-dept-a","status":"running"},{"id":"qemu/202","type":"qemu","node":"pve2","vmid":202,"name":"vm-dept-b","status":"running"}]}`)
		case "/api2/json/cluster/status":
			fmt.Fprint(w, `{"data":[{"type":"cluster","name":"multi-dept"},{"type":"node","name":"pve1","ip":"192.168.50.10","online":1},{"type":"node","name":"pve2","ip":"192.168.50.11","online":1}]}`)
		case "/api2/json/cluster/replication":
			fmt.Fprint(w, `{"data":[]}`)
		case "/api2/json/storage":
			fmt.Fprint(w, `{"data":[]}`)
		default:
			if strings.Contains(r.URL.Path, "/nodes/pve2/") {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"data":null}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := proxmox.NewClient(proxmox.ClientConfig{
		Host:       server.URL,
		TokenName:  "dept@pve!monitor",
		TokenValue: "synthetic-secret",
		VerifySSL:  false,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	recoveryMgr := recoverymanager.New(config.NewMultiTenantPersistence(t.TempDir()))
	m := newTestPVEMonitor(instanceName)
	defer m.alertManager.Stop()
	defer m.notificationMgr.Stop()
	cfg := m.config
	cfg.PVEPollingInterval = 10 * time.Second
	cfg.BackupPollingInterval = time.Minute
	cfg.EnableBackupPolling = true
	cfg.PVEInstances[0] = config.PVEInstance{
		Name:           instanceName,
		Host:           server.URL,
		IsCluster:      true,
		ClusterName:    "multi-dept",
		MonitorBackups: true,
		IncludeNodes:   []string{"pve1"},
	}
	m.recoveryManager = recoveryMgr
	m.pveClients = map[string]PVEClientInterface{instanceName: client}
	m.lastPhysicalDiskPoll[instanceName] = time.Now()
	// Seed a prior excluded-node backup task and guest snapshot to verify both are dropped
	// instead of carried forward or queried by collectSnapshotSizes.
	m.state.UpdateBackupTasksForInstance(instanceName, []models.BackupTask{
		{
			ID:        instanceName + "-UPID:pve2:00001:00002:67000000:vzdump:202:root@pam:",
			Node:      "pve2",
			Instance:  instanceName,
			Type:      "vzdump",
			VMID:      202,
			Status:    "OK",
			StartTime: now.Add(-time.Hour),
			EndTime:   now.Add(-59 * time.Minute),
		},
	})
	m.state.UpdateGuestSnapshotsForInstance(instanceName, []models.GuestSnapshot{
		{
			ID:       instanceName + "-pve2-202-stale",
			Name:     "stale",
			Node:     "pve2",
			Instance: instanceName,
			Type:     "qemu",
			VMID:     202,
			Time:     now.Add(-time.Hour),
		},
	})

	m.pollPVEInstance(context.Background(), instanceName, client)

	// Wait for the async backup/snapshot poll, replication poll, and storage poll to complete.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		backupPending := m.pveBackupPolls[instanceName]
		repPending := m.pveReplicationPolls[instanceName]
		m.mu.Unlock()
		m.storagePollMu.Lock()
		storageInFlight := m.storagePollInFlight[instanceName]
		m.storagePollMu.Unlock()
		if backupPending == nil && repPending == nil && !storageInFlight {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Zero requests touched excluded node pve2 (tasks, permissions, status, storage, etc.).
	mu.Lock()
	for _, req := range requested {
		if strings.Contains(req, "pve2") {
			t.Fatalf("excluded node pve2 was queried during MonitorBackups poll: %s", req)
		}
	}
	mu.Unlock()

	// 2. Live state contains only pve1's backup task; prior pve2 task and snapshot were dropped.
	liveTasks := m.state.GetBackupTasks()
	if len(liveTasks) != 1 || liveTasks[0].Node != "pve1" || liveTasks[0].VMID != 101 {
		t.Fatalf("GetBackupTasks() = %+v, want only pve1 VM 101", liveTasks)
	}
	if liveSnapshots := m.state.GetPVEGuestSnapshotsForInstance(instanceName); len(liveSnapshots) != 0 {
		t.Fatalf("GetPVEGuestSnapshotsForInstance() = %+v, want excluded pve2 snapshot dropped", liveSnapshots)
	}

	// 3. BackupHistoryCollection is Complete=true (not poisoned by pve2's 403) and only pve1 points persisted.
	store, err := recoveryMgr.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg: %v", err)
	}
	defer store.Close()

	coverage, err := store.BackupHistoryCoverage(context.Background(), now.Add(-time.Hour), now.Add(time.Minute))
	if err != nil {
		t.Fatalf("BackupHistoryCoverage: %v", err)
	}
	if len(coverage.Sources) != 1 {
		t.Fatalf("BackupHistoryCoverage sources = %+v, want 1", coverage.Sources)
	}
	if !coverage.Sources[0].Complete || coverage.Sources[0].Reason != "" {
		t.Fatalf("BackupHistoryCoverage source = %+v, want Complete=true and empty Reason", coverage.Sources[0])
	}

	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Kind: recovery.KindOther})
	if err != nil {
		t.Fatalf("ListPoints: %v", err)
	}
	if len(points) != 1 || points[0].Details["node"] != "pve1" {
		t.Fatalf("ListPoints() = %+v, want only pve1 point", points)
	}

	// 4. retainUnreadBackupTasks also omits excluded nodes even if passed an excluded unread node entry.
	m.state.UpdateBackupTasksForInstance(instanceName, []models.BackupTask{
		{ID: instanceName + "-pve2-old", Node: "pve2", Instance: instanceName, Type: "vzdump", VMID: 202, Status: "OK"},
	})
	retained := m.retainUnreadBackupTasks(instanceName, []proxmox.BackupTaskHistoryNode{
		{Node: "pve2", Complete: false, Reason: "collection_failed"},
	}, nil, nil)
	if len(retained) != 0 {
		t.Fatalf("retainUnreadBackupTasks retained excluded node tasks: %+v", retained)
	}
}

type fallbackBackupTasksPVEClient struct {
	*nodeFilterMockPVEClient
	mu       sync.Mutex
	tasks    []proxmox.Task
	logCalls []string
}

func (c *fallbackBackupTasksPVEClient) GetBackupTasks(ctx context.Context) ([]proxmox.Task, error) {
	return append([]proxmox.Task(nil), c.tasks...), nil
}

func (c *fallbackBackupTasksPVEClient) GetTaskLog(ctx context.Context, node, upid string) ([]proxmox.TaskLogLine, error) {
	c.mu.Lock()
	c.logCalls = append(c.logCalls, node+":"+upid)
	c.mu.Unlock()
	return testLogLines(
		"INFO: Starting Backup of VM 101 (qemu)",
		"INFO: Finished Backup of VM 101 (00:00:30)",
		"TASK OK",
	), nil
}

func TestPVEClusterNodeFilterBackupTasksFallback(t *testing.T) {
	t.Parallel()

	const instanceName = "dept-fallback"
	now := time.Now().UTC()
	start := now.Add(-15 * time.Minute).Unix()
	end := now.Add(-14 * time.Minute).Unix()

	allowedJobUPID := "UPID:pve1:00001000:00002000:67000001:vzdump::root@pam:"
	excludedJobUPID := "UPID:pve2:00001000:00002000:67000002:vzdump::root@pam:"
	excludedVMUPID := "UPID:pve2:00001000:00002000:67000003:vzdump:202:root@pam:"

	client := &fallbackBackupTasksPVEClient{
		nodeFilterMockPVEClient: &nodeFilterMockPVEClient{
			nodes: []proxmox.Node{
				{Node: "pve1", Status: "online"},
				{Node: "pve2", Status: "online"},
			},
			storagesByNode: map[string][]proxmox.Storage{},
		},
		tasks: []proxmox.Task{
			{UPID: allowedJobUPID, Node: "pve1", Type: "vzdump", Status: "OK", StartTime: start, EndTime: end},
			{UPID: excludedJobUPID, Node: "pve2", Type: "vzdump", Status: "OK", StartTime: start, EndTime: end},
			{UPID: excludedVMUPID, Node: "pve2", ID: "202", Type: "vzdump", Status: "OK", StartTime: start, EndTime: end},
		},
	}

	recoveryMgr := recoverymanager.New(config.NewMultiTenantPersistence(t.TempDir()))
	cfg := &config.Config{
		PVEPollingInterval:    10 * time.Second,
		BackupPollingInterval: time.Minute,
		EnableBackupPolling:   true,
		PVEInstances: []config.PVEInstance{
			{
				Name:           instanceName,
				Host:           "https://192.168.50.10:8006",
				IsCluster:      true,
				ClusterName:    "multi-dept",
				MonitorBackups: true,
				ExcludeNodes:   []string{"pve2"},
			},
		},
	}
	m := &Monitor{
		config:          cfg,
		state:           models.NewState(),
		recoveryManager: recoveryMgr,
		pveClients:      map[string]PVEClientInterface{instanceName: client},
	}
	m.state.UpdateBackupTasksForInstance(instanceName, []models.BackupTask{
		{ID: instanceName + "-stale-pve2", Node: "pve2", Instance: instanceName, Type: "vzdump", VMID: 202, Status: "OK"},
	})

	scopedNodes := []proxmox.Node{{Node: "pve1", Status: "online"}}
	m.pollPVEBackupsAndSnapshots(context.Background(), instanceName, client, scopedNodes, map[string]string{"pve1": "online"}, 10*time.Second)

	// 1. GetTaskLog was called only for pve1's job, never for excluded pve2's job.
	client.mu.Lock()
	logCalls := append([]string(nil), client.logCalls...)
	client.mu.Unlock()
	if len(logCalls) != 1 || logCalls[0] != "pve1:"+allowedJobUPID {
		t.Fatalf("GetTaskLog calls = %v, want only [pve1:%s]", logCalls, allowedJobUPID)
	}

	// 2. Live backup tasks contain only pve1 (parent + synthesized VM 101); excluded pve2 tasks are omitted.
	liveTasks := m.state.GetBackupTasks()
	if len(liveTasks) != 2 {
		t.Fatalf("GetBackupTasks() = %+v, want 2 tasks for pve1", liveTasks)
	}
	for _, task := range liveTasks {
		if task.Node != "pve1" {
			t.Fatalf("unexpected excluded-node backup task published: %+v", task)
		}
	}

	// 3. Durable recovery store persisted only pve1 points.
	store, err := recoveryMgr.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg: %v", err)
	}
	defer store.Close()
	points, _, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Kind: recovery.KindOther})
	if err != nil {
		t.Fatalf("ListPoints: %v", err)
	}
	if len(points) == 0 {
		t.Fatalf("expected persisted recovery points for pve1, got none")
	}
	for _, pt := range points {
		if pt.Details["node"] != "pve1" {
			t.Fatalf("unexpected excluded-node recovery point persisted: %+v", pt)
		}
	}

	// 4. Direct pollBackupTasks (unscoped nil nodes) also filters out excluded pve2 tasks.
	m.pollBackupTasks(context.Background(), instanceName, client)
	for _, task := range m.state.GetBackupTasks() {
		if task.Node != "pve1" {
			t.Fatalf("direct pollBackupTasks published excluded-node task: %+v", task)
		}
	}
}

// An ignored node shares more with the monitored ones than its own API paths:
// repositories, the datacenter storage list and replication jobs.
func TestPVEClusterNodeFilterCoversWhatIgnoredNodesShare(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	const instanceName = "dept-shared"
	old := time.Now().Add(-40 * 24 * time.Hour).Unix()

	var mu sync.Mutex
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		switch path {
		case "/nodes":
			fmt.Fprint(w, `{"data":[{"node":"pve1","status":"online"},{"node":"pve2","status":"online"}]}`)
		case "/cluster/resources":
			fmt.Fprint(w, `{"data":[{"id":"qemu/101","type":"qemu","node":"pve1","vmid":101,"name":"vm-a","status":"running"},{"id":"qemu/102","type":"qemu","node":"pve2","vmid":102,"name":"vm-b","status":"running"}]}`)
		case "/cluster/replication":
			fmt.Fprint(w, `{"data":[{"id":"101-0","guest":101,"source":"pve1","target":"pve2"},{"id":"102-0","guest":102,"source":"pve2","target":"pve1"}]}`)
		case "/storage":
			fmt.Fprint(w, `{"data":[{"storage":"nfs","type":"nfs","content":"backup","shared":1},{"storage":"theirs","type":"nfs","content":"images","shared":1,"nodes":"pve2"}]}`)
		case "/nodes/pve1/storage", "/nodes/pve2/storage":
			fmt.Fprint(w, `{"data":[{"storage":"nfs","type":"nfs","content":"backup","shared":1,"active":1,"enabled":1,"total":1000,"used":100,"avail":900}]}`)
		case "/nodes/pve1/storage/nfs/content", "/nodes/pve2/storage/nfs/content":
			// 999 no longer exists; its backup is the only removed guest's.
			fmt.Fprintf(w, `{"data":[{"volid":"nfs:backup/vzdump-qemu-101-a.vma","content":"backup","vmid":101,"ctime":%[1]d,"size":1},{"volid":"nfs:backup/vzdump-qemu-102-a.vma","content":"backup","vmid":102,"ctime":%[1]d,"size":1},{"volid":"nfs:backup/vzdump-qemu-999-a.vma","content":"backup","vmid":999,"ctime":%[1]d,"size":1}]}`, old)
		case "/nodes/pve1/replication/101-0/status":
			fmt.Fprint(w, `{"data":[{"id":"101-0","fail_count":0}]}`)
		default:
			if strings.HasSuffix(path, "/tasks") {
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	newMonitor := func(exclude []string) (*Monitor, *proxmox.ClusterClient) {
		m := newTestPVEMonitor(instanceName)
		m.config.PVEPollingInterval = 10 * time.Second
		m.config.BackupPollingInterval = time.Minute
		m.config.EnableBackupPolling = true
		m.config.PVEInstances[0] = config.PVEInstance{
			Name: instanceName, Host: server.URL, IsCluster: true, ClusterName: "multi",
			TokenName: "dept@pve!monitor", TokenValue: "synthetic-secret",
			MonitorVMs: true, MonitorContainers: true, MonitorStorage: true, MonitorBackups: true,
			ExcludeNodes: exclude,
		}
		m.lastPhysicalDiskPoll[instanceName] = time.Now()
		m.lastClusterCheck[instanceName] = time.Now()
		alertConfig := m.alertManager.GetConfig()
		alertConfig.Enabled = true
		alertConfig.BackupDefaults.Enabled = true
		m.alertManager.UpdateConfig(alertConfig)
		clientConfig := config.CreateProxmoxConfig(&m.config.PVEInstances[0])
		return m, proxmox.NewClusterClient(instanceName, clientConfig, []string{server.URL}, nil)
	}
	recoveryMgr := recoverymanager.New(config.NewMultiTenantPersistence(t.TempDir()))
	poll := func(exclude []string) (vmids map[int]string, storages, jobs, alertsFor string) {
		m, client := newMonitor(exclude)
		defer m.alertManager.Stop()
		defer m.notificationMgr.Stop()
		m.recoveryManager = recoveryMgr
		m.replacePVEClient(instanceName, client)
		mu.Lock()
		requested = nil
		mu.Unlock()
		m.pollPVEInstance(context.Background(), instanceName, client)
		deadline := time.Now().Add(10 * time.Second)
		for busy := true; busy && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			m.mu.Lock()
			busy = m.pveBackupPolls[instanceName] != nil || m.pveReplicationPolls[instanceName] != nil
			m.mu.Unlock()
			m.storagePollMu.Lock()
			busy = busy || m.storagePollInFlight[instanceName]
			m.storagePollMu.Unlock()
			// The backup poll hands its history to a writer that outlives it,
			// and the alerts read what that writer saved.
			m.recoveryIngestMu.Lock()
			busy = busy || m.recoveryIngestRunning
			m.recoveryIngestMu.Unlock()
		}
		m.checkBackupAlerts(context.Background())
		vmids = make(map[int]string)
		for _, backup := range m.state.GetPVEStorageBackupsForInstance(instanceName) {
			vmids[backup.VMID] = backup.Node
		}
		var names []string
		snapshot := m.state.GetSnapshot()
		for _, storage := range snapshot.Storage {
			names = append(names, storage.Name)
		}
		storages = strings.Join(names, ",")
		names = nil
		for _, job := range snapshot.ReplicationJobs {
			names = append(names, job.JobID)
		}
		jobs = strings.Join(names, ",")
		names = nil
		for _, alert := range m.alertManager.GetActiveAlerts() {
			if alert.Type == "backup-age" {
				names = append(names, alert.ID)
			}
		}
		return vmids, storages, jobs, strings.Join(names, " ")
	}

	vmids, storages, _, alertsFor := poll(nil)
	if len(vmids) != 3 || vmids[102] != "pve2" || !strings.Contains(storages, "theirs") || !strings.Contains(alertsFor, "102") {
		t.Fatalf("unfiltered poll: backups %v, storage %q, alerts %q", vmids, storages, alertsFor)
	}

	vmids, storages, jobs, alertsFor := poll([]string{"PVE2"})
	if len(vmids) != 2 || vmids[101] == "" || vmids[999] == "" {
		t.Fatalf("backups = %v, want those of 101 and the removed 999", vmids)
	}
	if storages != "nfs" {
		t.Fatalf("storage = %q, want only the one a monitored node uses", storages)
	}
	if jobs != "101-0" {
		t.Fatalf("replication jobs = %q, want only 101-0", jobs)
	}
	if strings.Contains(alertsFor, "102") || !strings.Contains(alertsFor, "101") || !strings.Contains(alertsFor, "999") {
		t.Fatalf("backup alerts = %q, want 101 and 999 without the ignored 102", alertsFor)
	}
	mu.Lock()
	for _, path := range requested {
		if strings.Contains(path, "pve2") {
			t.Fatalf("ignored node was asked for %s", path)
		}
	}
	mu.Unlock()

	// The kept history returns to the guest once its node is monitored again.
	vmids, _, _, alertsFor = poll(nil)
	if len(vmids) != 3 || vmids[102] != "pve2" || !strings.Contains(alertsFor, "102") {
		t.Fatalf("restored poll: backups %v, alerts %q", vmids, alertsFor)
	}
}
