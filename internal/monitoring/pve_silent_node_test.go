package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// silentMemberServer is a two-node cluster whose pve1 can stop answering what
// is forwarded to it, while the cluster's own lists stay current.
type silentMemberServer struct {
	silent atomic.Bool
	status string // of every guest; running when empty
	mu     sync.Mutex
	asked  []string
}

func (s *silentMemberServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	s.mu.Lock()
	s.asked = append(s.asked, path)
	s.mu.Unlock()
	silent := s.silent.Load()
	cpu := 0.1
	if silent {
		cpu = 0.5
		if strings.HasPrefix(path, "/nodes/pve1/") {
			w.WriteHeader(596)
			return
		}
	}
	status := s.status
	if status == "" {
		status = "running"
	}
	guest := `{"id":"%s/%d","type":"%s","node":"%s","vmid":%d,"name":"g%d","status":"%s","cpu":%v,"maxcpu":2,"mem":1073741824,"maxmem":2147483648,"disk":1,"maxdisk":10,"uptime":500}`
	row := func(kind, node string, id int) string {
		return fmt.Sprintf(guest, kind, id, kind, node, id, id, status, cpu)
	}
	data := `[]`
	switch {
	case path == "/nodes":
		data = `[{"node":"pve1","status":"online","cpu":0.1,"maxcpu":4},{"node":"pve2","status":"online","cpu":0.1,"maxcpu":4}]`
	case path == "/cluster/resources":
		data = "[" + row("qemu", "pve1", 100) + "," + row("lxc", "pve1", 101) + "," + row("qemu", "pve2", 102) + "," + row("lxc", "pve2", 103) + "]"
	case strings.HasSuffix(path, "/status/current"):
		data = `{"status":"` + status + `","cpu":0.1,"maxmem":2147483648,"mem":1073741824}`
	case strings.HasSuffix(path, "/config"):
		data = `{"ostype":"debian","onboot":0,"net0":"name=eth0,bridge=vmbr0,hwaddr=AA:BB:CC:00:00:01,ip=192.168.1.9/24"}`
	case strings.HasSuffix(path, "/status"):
		data = `{"uptime":5}`
	}
	_, _ = w.Write([]byte(`{"data":` + data + `}`))
}

func (s *silentMemberServer) take() (guestReads map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	guestReads = map[string]int{}
	for _, path := range s.asked {
		for _, node := range []string{"pve1", "pve2"} {
			if strings.HasPrefix(path, "/nodes/"+node+"/qemu/") || strings.HasPrefix(path, "/nodes/"+node+"/lxc/") {
				guestReads[node]++
			}
		}
	}
	s.asked = nil
	return guestReads
}

// newSilentMemberMonitor polls a silentMemberServer.
func newSilentMemberMonitor(t *testing.T, server *silentMemberServer) (*Monitor, *proxmox.Client) {
	t.Helper()
	t.Setenv("PULSE_DATA_DIR", t.TempDir()) // no alerts saved by other tests
	web := httptest.NewServer(server)
	t.Cleanup(web.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: web.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.config.PVEInstances = []config.PVEInstance{{Name: "lab", Host: web.URL, MonitorVMs: true, MonitorContainers: true}}
	m.pollStatusMap = map[string]*pollStatus{}
	m.replacePVEClient("lab", client)
	return m, client
}

// A guest that does not start at boot is off on purpose and raises no alert.
// Losing that setting with one failed read made it look like an outage.
func TestStoppedGuestKeepsItsStartAtBootSettingWhenTheNodeIsSilent(t *testing.T) {
	server := &silentMemberServer{status: "stopped"}
	m, client := newSilentMemberMonitor(t, server)
	for _, silent := range []bool{false, true, true, true} {
		server.silent.Store(silent)
		m.pollPVEInstance(t.Context(), "lab", client)
		state := m.state.GetSnapshot()
		for _, vm := range state.VMs {
			if vm.OnBoot == nil || *vm.OnBoot {
				t.Errorf("silent = %v: VM %d onboot = %v, want the setting last read", silent, vm.VMID, vm.OnBoot)
			}
		}
		for _, ct := range state.Containers {
			if ct.OnBoot == nil || *ct.OnBoot {
				t.Errorf("silent = %v: container %d onboot = %v, want the setting last read", silent, ct.VMID, ct.OnBoot)
			}
		}
	}
	for _, alert := range m.alertManager.GetActiveAlerts() {
		t.Errorf("alert raised for a guest that is off on purpose: %s %s", alert.Type, alert.ResourceName)
	}
}

// A node that left its status read unanswered will not answer for its guests
// either. Waiting for each of them kept the whole cluster's readings old.
func TestPVEPollDoesNotAskASilentNodeAboutEachGuest(t *testing.T) {
	server := &silentMemberServer{}
	m, client := newSilentMemberMonitor(t, server)

	m.pollPVEInstance(t.Context(), "lab", client)
	if reads := server.take(); reads["pve1"] == 0 || reads["pve2"] == 0 {
		t.Fatalf("guest detail reads = %v, want both nodes asked while they answer", reads)
	}
	server.silent.Store(true)
	m.pollPVEInstance(t.Context(), "lab", client)
	if reads := server.take(); reads["pve1"] != 0 || reads["pve2"] == 0 {
		t.Errorf("guest detail reads = %v, want only the answering node asked", reads)
	}
	state := m.state.GetSnapshot()
	if len(state.VMs) != 2 || len(state.Containers) != 2 {
		t.Fatalf("%d VMs and %d containers left, want all 4 guests", len(state.VMs), len(state.Containers))
	}
	for _, vm := range state.VMs {
		if vm.CPU != 0.5 {
			t.Errorf("VM %d cpu = %v, want the cluster's current reading", vm.VMID, vm.CPU)
		}
	}
	for _, ct := range state.Containers {
		if ct.CPU != 0.5 || len(ct.IPAddresses) != 1 {
			t.Errorf("container %d cpu = %v, addresses = %v, want the current reading and the last known detail", ct.VMID, ct.CPU, ct.IPAddresses)
		}
	}
	if message := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")].LastErrorMessage; !strings.Contains(message, "pve_node_status failed on lab/pve1") {
		t.Errorf("error = %q, want the silent node named", message)
	}
}

type storageWaitClient struct {
	stubPVEClient
	mu    sync.Mutex
	waits map[string]time.Duration
}

func (c *storageWaitClient) GetStorage(ctx context.Context, node string) ([]proxmox.Storage, error) {
	deadline, _ := ctx.Deadline()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits[node] = time.Until(deadline)
	return nil, context.DeadlineExceeded
}

// Storage is published once every node is done, so a node already known to be
// silent must not hold it for the whole minute.
func TestSilentPVENodeDoesNotHoldUpStorage(t *testing.T) {
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	ctx, _ := withPVEPollReads(t.Context())
	markPVENodeSilent(ctx, "pve1")
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	client := &storageWaitClient{waits: map[string]time.Duration{}}
	m.pollStorageWithNodes(ctx, "lab", client, []proxmox.Node{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "online"}})
	if client.waits["pve1"] > silentNodeStorageTimeout || client.waits["pve2"] < 50*time.Second {
		t.Fatalf("waits = %v, want only the silent node cut short", client.waits)
	}
}

// hungGuestListClient has no cluster-wide guest list, and pve1's own lists hang.
type hungGuestListClient struct {
	stubPVEClient
	mu    sync.Mutex
	waits map[string]time.Duration
}

func (c *hungGuestListClient) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	return nil, context.DeadlineExceeded
}

func (c *hungGuestListClient) list(ctx context.Context, kind, node string) error {
	deadline, _ := ctx.Deadline()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits[kind+" "+node] = time.Until(deadline)
	if node == "pve1" {
		return context.DeadlineExceeded
	}
	return nil
}

func (c *hungGuestListClient) GetVMs(ctx context.Context, node string) ([]proxmox.VM, error) {
	return nil, c.list(ctx, "vms", node)
}

func (c *hungGuestListClient) GetContainers(ctx context.Context, node string) ([]proxmox.Container, error) {
	if err := c.list(ctx, "containers", node); err != nil {
		return nil, err
	}
	return []proxmox.Container{{VMID: 201, Name: "web", Status: "stopped", Node: node}}, nil
}

// The container lists are read after the VM lists, so one hanging VM list used
// to take the whole poll and no container on any node was updated.
func TestOneHungGuestListLeavesTimeForTheContainers(t *testing.T) {
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.config.PVEInstances = []config.PVEInstance{{Name: "lab", MonitorVMs: true, MonitorContainers: true}}
	m.pollStatusMap = map[string]*pollStatus{}
	client := &hungGuestListClient{waits: map[string]time.Duration{}}
	client.nodes = []proxmox.Node{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "online"}}
	m.replacePVEClient("lab", client)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	m.pollPVEInstance(ctx, "lab", client)

	if wait := client.waits["vms pve1"]; wait > 30*time.Second {
		t.Errorf("the hanging VM list may wait %s of the poll's two minutes", wait.Round(time.Second))
	}
	if _, asked := client.waits["containers pve1"]; asked {
		t.Error("the node that hung was waited for a second time")
	}
	if containers := m.state.GetSnapshot().Containers; len(containers) != 1 || containers[0].Node != "pve2" {
		t.Errorf("containers = %+v, want the one on the answering node", containers)
	}
	message := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")].LastErrorMessage
	for _, want := range []string{"pve_virtual_machines failed on lab/pve1", "pve_containers failed on lab/pve1"} {
		if !strings.Contains(message, want) {
			t.Errorf("error %q does not say %q", message, want)
		}
	}
}

// stuckGuestClient lists containers on two nodes; the chosen ones on pve1 leave
// their status read unanswered.
type stuckGuestClient struct {
	stubPVEClient
	stuck map[int]bool
	mu    sync.Mutex
	asked map[int]int
}

func (c *stuckGuestClient) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	var rows []proxmox.ClusterResource
	for id := 100; id < 110; id++ {
		rows = append(rows, proxmox.ClusterResource{Type: "lxc", Node: "pve1", VMID: id, Name: "ct", Status: "running", MaxMem: 1 << 30})
	}
	return append(rows, proxmox.ClusterResource{Type: "lxc", Node: "pve2", VMID: 200, Name: "ct", Status: "running", MaxMem: 1 << 30}), nil
}

func (c *stuckGuestClient) GetContainerStatus(ctx context.Context, _ string, vmid int) (*proxmox.Container, error) {
	if err := ctx.Err(); err != nil {
		return nil, err // A real client sends nothing once the time is up.
	}
	c.mu.Lock()
	c.asked[vmid]++
	c.mu.Unlock()
	if c.stuck[vmid] {
		return nil, context.DeadlineExceeded
	}
	return &proxmox.Container{Status: "running"}, nil
}

// A node can get stuck after its own status was read. Two guests that leave a
// status read unanswered show that; a single one may be stuck by itself.
func TestPVEPollStopsAskingANodeWhoseGuestsDoNotAnswer(t *testing.T) {
	all := map[int]bool{}
	for id := 100; id < 110; id++ {
		all[id] = true
	}
	for name, tc := range map[string]struct {
		stuck      map[int]bool
		onPVE1     func(asked int) bool
		wantOnPVE1 string
	}{
		"every guest": {all, func(n int) bool { return n == 2 }, "2"},
		"one guest":   {map[int]bool{104: true}, func(n int) bool { return n == 10 }, "all 10"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestPVEMonitor("lab")
			t.Cleanup(m.alertManager.Stop)
			t.Cleanup(m.notificationMgr.Stop)
			m.config.PVEInstances = []config.PVEInstance{{Name: "lab", MonitorContainers: true}}
			m.pollStatusMap = map[string]*pollStatus{}
			client := &stuckGuestClient{stuck: tc.stuck, asked: map[int]int{}}
			client.nodes = []proxmox.Node{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "online"}}
			m.replacePVEClient("lab", client)
			m.pollPVEInstance(t.Context(), "lab", client)
			onPVE1 := 0
			for id := range client.asked {
				if id < 200 {
					onPVE1++
				}
			}
			if !tc.onPVE1(onPVE1) || client.asked[200] == 0 {
				t.Errorf("asked %v, want %s guests on pve1 and the one on pve2", client.asked, tc.wantOnPVE1)
			}
			if got := len(m.state.GetSnapshot().Containers); got != 11 {
				t.Errorf("%d containers left, want all 11", got)
			}
		})
	}
}
