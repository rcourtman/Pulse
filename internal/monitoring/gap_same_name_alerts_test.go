package monitoring

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func newGapPollMonitor(t *testing.T) *Monitor {
	t.Helper()
	mustSetMockEnabled(t, false)
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	alertConfig := manager.GetConfig()
	alertConfig.Enabled, alertConfig.ActivationState = true, alerts.ActivationActive
	manager.UpdateConfig(alertConfig)
	return &Monitor{
		config:                  &config.Config{},
		state:                   models.NewState(),
		alertManager:            manager,
		hostContinuityStore:     config.NewHostContinuityStore(t.TempDir(), nil),
		rateTracker:             NewRateTracker(),
		metricsHistory:          NewMetricsHistory(32, time.Hour),
		pveClients:              make(map[string]PVEClientInterface),
		nodeLastOnline:          make(map[string]time.Time),
		nodeSnapshots:           make(map[string]NodeMemorySnapshot),
		guestSnapshots:          make(map[string]GuestMemorySnapshot),
		lastClusterCheck:        make(map[string]time.Time),
		lastPhysicalDiskPoll:    make(map[string]time.Time),
		lastPVEBackupPoll:       make(map[string]time.Time),
		authFailures:            make(map[string]int),
		lastAuthAttempt:         make(map[string]time.Time),
		pollStatusMap:           make(map[string]*pollStatus),
		nodePendingUpdatesCache: make(map[string]pendingUpdatesCache),
		instanceInfoCache:       make(map[string]*instanceInfo),
		lastOutcome:             make(map[string]taskOutcome),
		failureCounts:           make(map[string]int),
		hostTokenBindings:       make(map[string]string),
		removedHostAgents:       make(map[string]time.Time),
	}
}

func gapOpenAlerts(m *Monitor) map[string]alerts.Alert {
	open := make(map[string]alerts.Alert)
	for _, alert := range m.alertManager.GetActiveAlerts() {
		open[alert.ResourceID] = alert
	}
	return open
}

func gapAssertAlerts(t *testing.T, when string, m *Monitor, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(gapOpenAlerts(m)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s: alerts are about %v, want %v", when, got, want)
	}
}

// gapPVEServer is a standalone server with the default node name and one
// stopped VM. Every fresh Proxmox install in a home looks like this.
type gapPVEServer struct {
	stubPVEClient
	unreachable bool
	nodeDown    bool // a second cluster member still answers
	guestsFail  bool
	guests      []proxmox.ClusterResource
}

func (s *gapPVEServer) GetNodes(context.Context) ([]proxmox.Node, error) {
	if s.unreachable {
		return nil, errors.New("no route to host")
	}
	if s.nodeDown {
		return []proxmox.Node{{Node: "pve", Status: "offline"}, {Node: "pve2", Status: "online", MaxCPU: 4, MaxMem: 8 << 30, Uptime: 100}}, nil
	}
	return s.nodes, nil
}

func (s *gapPVEServer) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	if s.guestsFail {
		return nil, errors.New("request timed out")
	}
	if s.nodeDown {
		// Proxmox knows of a guest on a dead node, but nothing about it.
		return []proxmox.ClusterResource{{Node: "pve", Type: "qemu", VMID: 100, Status: "unknown"}}, nil
	}
	return s.guests, nil
}

func (s *gapPVEServer) GetVMs(context.Context, string) ([]proxmox.VM, error) {
	if s.guestsFail {
		return nil, errors.New("request timed out")
	}
	return nil, nil
}

func newGapPVEServer(cpu float64) *gapPVEServer {
	return &gapPVEServer{
		stubPVEClient: stubPVEClient{
			nodes: []proxmox.Node{{Node: "pve", Status: "online", CPU: cpu, MaxCPU: 4, Mem: 1 << 30, MaxMem: 8 << 30, Uptime: 100}},
		},
		guests: []proxmox.ClusterResource{{Node: "pve", Type: "qemu", VMID: 100, Name: "vm", Status: "stopped", MaxMem: 1 << 30}},
	}
}

type gapPVEPair struct {
	*Monitor
	servers map[string]*gapPVEServer
}

func newGapPVEPair(t *testing.T) *gapPVEPair {
	t.Helper()
	p := &gapPVEPair{servers: map[string]*gapPVEServer{"home": newGapPVEServer(0.1), "office": newGapPVEServer(0.5)}}
	p.Monitor = newGapPollMonitor(t)
	p.config.PVEInstances = []config.PVEInstance{
		{Name: "home", Host: "https://192.0.2.1:9999", MonitorVMs: true},
		{Name: "office", Host: "https://192.0.2.2:9999", MonitorVMs: true},
	}
	for name, server := range p.servers {
		p.replacePVEClient(name, server)
	}
	for range 4 {
		p.poll(t)
	}
	gapAssertAlerts(t, "both servers answer", p.Monitor, "home:pve:100", "office:pve:100")
	return p
}

func (p *gapPVEPair) poll(t *testing.T) {
	t.Helper()
	for _, name := range []string{"home", "office"} {
		p.pollPVEInstance(t.Context(), name, p.servers[name])
	}
}

// lapseGrace makes the server's last sighting older than the offline grace.
func (p *gapPVEPair) lapseGrace(name string) {
	old := time.Now().Add(-2 * p.pveNodeOfflineGracePeriod())
	p.mu.Lock()
	p.nodeLastOnline[name+"-pve"] = old
	p.mu.Unlock()
	nodes := p.state.GetSnapshot().Nodes
	for i := range nodes {
		if nodes[i].Instance == name {
			nodes[i].LastSeen = old
			p.state.UpdateNodesForInstance(name, []models.Node{nodes[i]})
		}
	}
}

// Two nodes both named "pve" are two machines. When one of them dies, a short
// gap alerts nobody and a longer one alerts for that node alone. The other
// server's successful polls must not end that alert, and the guest on the dead
// node has not recovered.
func TestGapSameNamedNodesAlertForTheOneThatIsDown(t *testing.T) {
	p := newGapPVEPair(t)
	p.servers["office"].nodeDown = true
	for range 5 {
		p.poll(t)
	}
	gapAssertAlerts(t, "within the grace period", p.Monitor, "home:pve:100", "office:pve:100")

	p.lapseGrace("office")
	for range 5 {
		p.poll(t)
	}
	gapAssertAlerts(t, "the office node is down", p.Monitor, "home:pve:100", "office:pve:100", "office-pve")

	p.servers["office"].nodeDown = false
	for range 5 {
		p.poll(t)
	}
	gapAssertAlerts(t, "the office node is back", p.Monitor, "home:pve:100", "office:pve:100")
}

// A server that stops answering altogether is shown offline after the grace
// period, without touching its namesake and without closing the alerts of
// guests that nobody can check any more.
func TestGapUnreachableServerKeepsItsGuestAlerts(t *testing.T) {
	p := newGapPVEPair(t)
	p.servers["office"].unreachable = true
	statuses := func() map[string]string {
		got := map[string]string{}
		for _, node := range p.state.GetSnapshot().Nodes {
			got[node.ID] = node.Status
		}
		return got
	}
	p.poll(t)
	if got := statuses(); got["home-pve"] != "online" || got["office-pve"] != "online" {
		t.Fatalf("within the grace period the nodes are %v, want both online", got)
	}
	p.lapseGrace("office")
	for range 5 {
		p.poll(t)
	}
	if got := statuses(); got["home-pve"] != "online" || got["office-pve"] != "offline" {
		t.Fatalf("after the grace period the nodes are %v, want only office offline", got)
	}
	gapAssertAlerts(t, "office does not answer", p.Monitor, "home:pve:100", "office:pve:100")
}

// A server whose node list answers while its guest list times out has not lost
// its guests, so their alerts stay and the server itself is not down.
func TestGapFailedGuestReadKeepsGuestAlertsAndRaisesNoOutage(t *testing.T) {
	p := newGapPVEPair(t)
	before := gapOpenAlerts(p.Monitor)["office:pve:100"]
	p.servers["office"].guestsFail = true
	for range 5 {
		p.poll(t)
	}
	gapAssertAlerts(t, "office guest list fails", p.Monitor, "home:pve:100", "office:pve:100")
	if after := gapOpenAlerts(p.Monitor)["office:pve:100"]; !after.StartTime.Equal(before.StartTime) {
		t.Fatal("the guest's alert was closed and raised again")
	}
	if vms := p.state.GetSnapshot().VMs; len(vms) != 2 {
		t.Fatalf("listed VMs = %+v, want one on each server", vms)
	}
}

func gapAssertSeries(t *testing.T, what string, points []MetricPoint, want float64) {
	t.Helper()
	if len(points) == 0 {
		t.Errorf("%s has no history", what)
	}
	for _, point := range points {
		if math.Abs(point.Value-want) > 0.01 {
			t.Errorf("%s history holds %v, want only its own %v", what, point.Value, want)
		}
	}
}

// Charts and trend alerts read history by resource. The two servers' readings
// must not end up in one series.
func TestGapSameNamedServersKeepSeparateHistory(t *testing.T) {
	p := newGapPVEPair(t)
	gapAssertSeries(t, "home", p.metricsHistory.GetNodeMetrics("home-pve", "cpu", time.Hour), 10)
	gapAssertSeries(t, "office", p.metricsHistory.GetNodeMetrics("office-pve", "cpu", time.Hour), 50)
}

// Machines cloned from one image share a token and a machine ID. When one goes
// quiet, the alert must name it, the other's reports must not end that alert,
// and each keeps its own chart.
func TestGapSilentCloneAlertsWhileItsTwinReports(t *testing.T) {
	m := newGapPollMonitor(t)
	token := &config.APITokenRecord{ID: "token-image", Name: "Image"}
	report := func(hostname string, cpu float64) string {
		t.Helper()
		host, err := m.ApplyHostReport(agentshost.Report{
			Agent:     agentshost.AgentInfo{ID: "machine-image", Type: "unified", IntervalSeconds: 30},
			Host:      agentshost.HostInfo{ID: "machine-image", MachineID: "machine-image", Hostname: hostname, Platform: "linux"},
			Metrics:   agentshost.Metrics{CPUUsagePercent: cpu},
			Timestamp: time.Now().UTC(),
		}, token)
		if err != nil {
			t.Fatal(err)
		}
		return host.ID
	}
	ids := map[string]string{}
	for range 2 {
		ids["web02"], ids["web01"] = report("web02", 10), report("web01", 50)
	}
	if ids["web01"] == ids["web02"] {
		t.Fatalf("both machines share the record %q", ids["web01"])
	}
	gapAssertSeries(t, "web02", m.metricsHistory.GetGuestMetrics("agent:"+ids["web02"], "cpu", time.Hour), 10)
	gapAssertSeries(t, "web01", m.metricsHistory.GetGuestMetrics("agent:"+ids["web01"], "cpu", time.Hour), 50)

	for silent, reporting := range map[string]string{"web01": "web02", "web02": "web01"} {
		host, ok := m.state.GetHost(ids[silent])
		if !ok {
			t.Fatalf("no record for %s", silent)
		}
		host.LastSeen = time.Now().Add(-time.Hour)
		m.state.UpsertHost(host)
		for range 4 {
			report(reporting, 10)
			m.evaluateHostAgents(time.Now())
		}
		gapAssertAlerts(t, silent+" is silent", m, "agent:"+ids[silent])
		report(silent, 50)
		m.evaluateHostAgents(time.Now())
		gapAssertAlerts(t, silent+" reports again", m)
	}
}

// An agent that goes quiet on a Proxmox node says nothing about the node. As
// long as Proxmox answers, only the agent's silence may alert.
func TestGapSilentAgentOnAReachableNodeIsNotAServerOutage(t *testing.T) {
	p := newGapPVEPair(t)
	p.SetResourceStore(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)))
	p.state.UpsertHost(models.Host{
		ID: "agent-1", Hostname: "pve", Status: "online", IntervalSeconds: 30,
		LinkedNodeID: "office-pve", LastSeen: time.Now().Add(-time.Hour),
	})
	for range 5 {
		p.poll(t)
		p.evaluateHostAgents(time.Now())
	}
	gapAssertAlerts(t, "the agent is silent", p.Monitor, "home:pve:100", "office:pve:100", "agent:agent-1")
	for _, node := range p.state.GetSnapshot().Nodes {
		if node.Status != "online" {
			t.Errorf("node %s is shown as %s because its agent is silent", node.ID, node.Status)
		}
	}
}
