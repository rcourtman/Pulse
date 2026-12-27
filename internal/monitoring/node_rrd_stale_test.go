package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// nodeRRDHourServer answers node rrddata as PVE::RRD::create_rrd_data does for
// timeframe=hour: one row a minute, with only "time" in rows that have no data.
// silentMinutes is how long ago the node last wrote statistics.
func nodeRRDHourServer(t *testing.T, silentMinutes int) *proxmox.Client {
	t.Helper()
	end := time.Now().Unix() / 60 * 60
	rows := make([]map[string]any, 0, 70)
	for age := 69; age >= 0; age-- {
		row := map[string]any{"time": end - int64(age)*60}
		if age >= silentMinutes {
			row["memtotal"] = 16540225536
			row["memused"] = 3432138390.58824
			row["netin"] = 14398.3941176471
			row["netout"] = 15476.4176470588
		}
		rows = append(rows, row)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve8/rrddata" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": rows})
	}))
	t.Cleanup(server.Close)

	client, err := proxmox.NewClient(proxmox.ClientConfig{
		Host: server.URL, TokenName: "u@pve!t", TokenValue: "s", VerifySSL: false,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

type nodeRRDHTTPClient struct {
	stubPVEClient
	http *proxmox.Client
}

func (c *nodeRRDHTTPClient) GetNodeRRDData(ctx context.Context, node, timeframe, cf string, ds []string) ([]proxmox.NodeRRDPoint, error) {
	return c.http.GetNodeRRDData(ctx, node, timeframe, cf, ds)
}

func TestNodeRRDMetricsIgnoreSamplesFromBeforeStatisticsStopped(t *testing.T) {
	mon := &Monitor{}
	client := &nodeRRDHTTPClient{http: nodeRRDHourServer(t, 30)}

	if entry, err := mon.getNodeRRDMetrics(context.Background(), client, "pve", "pve8"); err == nil {
		t.Errorf("half-hour-old samples reported as current: %+v", entry)
	}

	// PVE 8 node status has no "available"; its live "used" must win over the
	// old statistics.
	const total, used, free = uint64(16540225536), uint64(14 << 30), uint64(512 << 20)
	memory, source, _, _, ok := mon.resolveNodeMemory(context.Background(), client, "pve", "pve8",
		&proxmox.MemoryStatus{Total: total, Used: used, Free: free}, NodeMemoryRaw{})
	if !ok || memory.Used != int64(used) {
		t.Fatalf("memory used = %d from %q, want live %d", memory.Used, source, used)
	}
}

func TestNodeRRDMetricsAcceptSlightlyDelayedSamples(t *testing.T) {
	client := &nodeRRDHTTPClient{http: nodeRRDHourServer(t, 2)}
	entry, err := (&Monitor{}).getNodeRRDMetrics(context.Background(), client, "pve", "pve8")
	if err != nil {
		t.Fatalf("getNodeRRDMetrics: %v", err)
	}
	if !entry.hasUsed || !entry.hasNetIn || !entry.hasNetOut || entry.netIn != 14398.3941176471 {
		t.Fatalf("recent samples were dropped: %+v", entry)
	}
}
