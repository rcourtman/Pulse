package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveNodeStatusBody is what PVE 9's GET /nodes/{node}/status returns
// (pve-manager PVE/API2/Nodes.pm).
const pveNodeStatusBody = `{"data":{"uptime":86400,"idle":600000,"loadavg":["1.25","0.90","0.75"],
"kversion":"Linux 6.14.8-2-pve #1 SMP PREEMPT_DYNAMIC PMX 6.14.8-2","pveversion":"pve-manager/9.0.3/025864202ebb6109",
"cpu":0.42,"wait":0.01,
"cpuinfo":{"user_hz":100,"vendor":"GenuineIntel","family":"6","model":"Xeon","mhz":"3400.000","cpus":16,"sockets":1,"cores":8,"flags":"fpu vmx sse","hvm":1},
"memory":{"free":4294967296,"total":34359738368,"available":17179869184,"used":17179869184},
"ksm":{"shared":0},
"swap":{"free":2147483648,"total":8589934592,"used":6442450944},
"rootfs":{"total":100000000000,"avail":55000000000,"used":40000000000,"free":60000000000}}}`

// pollSimulatedPVENode polls the only node of a simulated Proxmox API. An empty
// statusBody refuses the status read, as Proxmox does without Sys.Audit.
func pollSimulatedPVENode(t *testing.T, nodesBody, statusBody string) (*Monitor, models.Node) {
	t.Helper()
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/nodes"):
			fmt.Fprint(w, nodesBody)
		case strings.HasSuffix(r.URL.Path, "/status") && statusBody != "":
			fmt.Fprint(w, statusBody)
		case strings.HasSuffix(r.URL.Path, "/status"):
			http.Error(w, `{"data":null,"message":"Permission check failed (/nodes/pve1, Sys.Audit)\n"}`, http.StatusForbidden)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "u@pam!t", TokenValue: "v"})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := client.GetNodes(context.Background())
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes() = %+v, %v", nodes, err)
	}
	mon := newTestPVEMonitor("lab")
	t.Cleanup(mon.alertManager.Stop)
	t.Cleanup(mon.notificationMgr.Stop)
	node, _, _, err := mon.pollPVENode(context.Background(), "lab", &mon.config.PVEInstances[0], client, nodes[0], "healthy", nil)
	if err != nil {
		t.Fatal(err)
	}
	return mon, node
}

func TestPollPVENodeReportsHostSwap(t *testing.T) {
	_, node := pollSimulatedPVENode(t,
		`{"data":[{"node":"pve1","id":"node/pve1","type":"node","status":"online","level":"","cpu":0.4,"maxcpu":16,"mem":17179869184,"maxmem":34359738368,"disk":45000000000,"maxdisk":100000000000,"uptime":86390,"ssl_fingerprint":"AA"}]}`,
		pveNodeStatusBody)
	if node.Memory.SwapTotal != 8589934592 || node.Memory.SwapUsed != 6442450944 {
		t.Fatalf("swap = %d of %d, want 6442450944 of 8589934592", node.Memory.SwapUsed, node.Memory.SwapTotal)
	}
}

// A node whose pvestatd has stopped is listed as "unknown" with no readings at
// all (PVE::API2Tools::extract_node_stats), yet its API still answers.
func TestPollPVENodeReadsLiveUsageWhenListingHasNone(t *testing.T) {
	_, node := pollSimulatedPVENode(t,
		`{"data":[{"node":"pve1","id":"node/pve1","type":"node","status":"unknown","ssl_fingerprint":"AA"}]}`,
		pveNodeStatusBody)
	if node.Status != "unknown" {
		t.Fatalf("status = %q, want unknown", node.Status)
	}
	if node.CPU != 0.42 || node.Uptime != 86400 || node.CPUInfo.Cores != 16 || !node.Memory.HasKnownUsage() {
		t.Fatalf("cpu %v, uptime %d, cores %d, memory %+v; want the node's own status", node.CPU, node.Uptime, node.CPUInfo.Cores, node.Memory)
	}
}

// Without Sys.Audit on the node, Proxmox lists it as online but leaves out
// every reading, and refuses its status.
func TestPollPVENodeWithoutAuditDoesNotInventIdleCPU(t *testing.T) {
	mon, node := pollSimulatedPVENode(t,
		`{"data":[{"node":"pve1","id":"node/pve1","type":"node","status":"online","level":"","ssl_fingerprint":"AA"}]}`, "")
	mon.metricsHistory = NewMetricsHistory(32, time.Hour)
	mon.applyStorageFallbackAndRecordNodeMetrics("lab", nil, []models.Node{node}, nil, nil)
	if points := mon.metricsHistory.GetNodeMetrics(node.ID, "cpu", time.Hour); len(points) != 0 {
		t.Fatalf("recorded CPU history %+v, but Proxmox reported no CPU", points)
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Nodes: []models.Node{node}})
	for _, resource := range registry.List() {
		if resource.Metrics != nil && resource.Metrics.CPU != nil {
			t.Fatalf("CPU shown as %v%%, but Proxmox reported no CPU", resource.Metrics.CPU.Percent)
		}
	}
}
