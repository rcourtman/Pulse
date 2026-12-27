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
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Proxmox fills mem, freemem and ballooninfo in vmstatus() from the balloon
// driver, or mem from the host, whether or not the VM config is locked.
func TestLockedVMKeepsProxmoxMemoryReading(t *testing.T) {
	const gib = int64(1 << 30)
	const balloon = `,"freemem":5368709120,"balloon":8589934592,"ballooninfo":{"actual":8589934592,"max_mem":8589934592,"total_mem":8589934592,"free_mem":5368709120,"last_update":1766700000}`
	for _, tc := range []struct {
		name     string
		agent    int
		balloon  string
		previous string
		source   string
	}{
		{name: "balloon driver, no guest agent", balloon: balloon, source: "status-mem"},
		{name: "host reading, no guest agent", source: "status-mem"},
		{name: "guest agent without a memory reading", agent: 1, balloon: balloon, previous: "status-mem", source: "status-mem"},
		{name: "guest agent reading is deferred", agent: 1, balloon: balloon, previous: "guest-agent-meminfo", source: "unavailable"},
		{name: "guest agent, nothing known before the lock", agent: 1, balloon: balloon, source: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/status/current") {
					t.Errorf("locked VM got an unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				agent := ""
				if tc.agent == 1 {
					agent = `,"agent":1`
				}
				fmt.Fprintf(w, `{"data":{"vmid":105,"name":"guest","status":"running","qmpstatus":"running","lock":"backup","maxmem":8589934592,"mem":3221225472,"uptime":3600%s%s}}`, agent, tc.balloon)
			}))
			defer server.Close()
			client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: guestPollFixtureHangGuard})
			if err != nil {
				t.Fatal(err)
			}
			m := &Monitor{rateTracker: NewRateTracker(), guestMetadataLimiter: make(map[string]time.Time)}
			if tc.previous != "" {
				// Older than any retention window, so only the source matters.
				m.recordGuestSnapshot("fixture", "qemu", "node", 105, GuestMemorySnapshot{
					Status: "running", RetrievedAt: time.Now().Add(-time.Hour), MemorySource: tc.previous,
					Memory: models.Memory{Total: 8 * gib, Used: 2 * gib, Free: 6 * gib, Usage: 25},
					Raw:    VMMemoryRaw{StatusMaxMem: uint64(8 * gib)},
				})
			}
			res := proxmox.ClusterResource{Type: "qemu", Node: "node", Name: "guest", VMID: 105, Status: "running", Lock: "backup", MaxMem: uint64(8 * gib), Mem: uint64(3 * gib)}
			vm, _, source, _, _, ok := m.buildVMFromClusterResource(context.Background(), "fixture", res, client, "fixture:node:105", nil, nil)
			if !ok || source != tc.source {
				t.Fatalf("memory source = %q, want %q", source, tc.source)
			}
			if tc.source == "unavailable" {
				if vm.Memory.HasKnownUsage() {
					t.Fatalf("deferred guest-agent reading replaced by %+v", vm.Memory)
				}
				return
			}
			if vm.Memory.Used != 3*gib || vm.Memory.Total != 8*gib || vm.Memory.Observation.State != "current" {
				t.Fatalf("locked VM memory = %+v, want 3 of 8 GiB, current", vm.Memory)
			}
		})
	}
}
