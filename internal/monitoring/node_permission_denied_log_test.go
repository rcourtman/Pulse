package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

func TestNodePermissionDeniedLogWarnsOncePerInterval(t *testing.T) {
	var l nodePermissionDeniedLog
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if !l.warnDue("lab", "node1", "status", start) {
		t.Fatal("first denial was not warned")
	}
	if l.warnDue("lab", "node1", "status", start.Add(nodePermissionDeniedWarnInterval-time.Second)) {
		t.Fatal("repeat denial inside the interval was warned")
	}
	for _, other := range []nodePermissionDeniedKey{{"lab", "node2", "status"}, {"lab", "node1", "disks"}, {"other", "node1", "status"}} {
		if !l.warnDue(other.instance, other.node, other.read, start.Add(time.Minute)) {
			t.Fatalf("%+v shared another read's warning", other)
		}
	}
	if !l.warnDue("lab", "node1", "status", start.Add(nodePermissionDeniedWarnInterval)) {
		t.Fatal("denial after the interval was not warned again")
	}

	l.readSucceeded("lab", "node1", "status")
	if !l.warnDue("lab", "node1", "status", start.Add(nodePermissionDeniedWarnInterval+time.Second)) {
		t.Fatal("a success did not re-arm the warning")
	}

	// A clock stepped backwards must not silence a node until it catches up.
	if !l.warnDue("lab", "node9", "status", start.Add(48*time.Hour)) || !l.warnDue("lab", "node9", "status", start.Add(47*time.Hour)) {
		t.Fatal("a backwards clock step silenced the warning")
	}
}

func TestNodePermissionDeniedLogDropsExpiredEntries(t *testing.T) {
	var l nodePermissionDeniedLog
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 50; i++ {
		l.warnDue("lab", fmt.Sprintf("retired-%d", i), "status", start)
	}
	l.warnDue("lab", "node1", "status", start.Add(nodePermissionDeniedWarnInterval))
	if len(l.warned) != 1 {
		t.Fatalf("expired entries retained: %d", len(l.warned))
	}
}

// Synthetic, completed HTTP refusals only; no real node or token is used.
func nodeStatusDenialClient(t *testing.T, kind string, status int) PVEClientInterface {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/nodes") {
			// The cluster client's endpoint health check.
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/nodes/node1/status") {
			w.WriteHeader(status)
			fmt.Fprint(w, "upstream API error 403: permission denied")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	return windowsBootstrapClient(t, s.URL, kind)
}

func nodeStatusDenialLevels(t *testing.T, buf *syncTestLogBuffer) []string {
	t.Helper()
	buf.mu.Lock()
	defer buf.mu.Unlock()
	var levels []string
	for _, line := range strings.Split(buf.buf.String(), "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		message, _ := event["message"].(string)
		if event["node"] == "node1" && strings.Contains(strings.ToLower(message), "node status") {
			level, _ := event["level"].(string)
			levels = append(levels, level)
		}
	}
	return levels
}

func TestPollPVENodeLimitsRepeatedStatusDenialWarnings(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	for _, kind := range []string{"client", "cluster-client"} {
		for _, tc := range []struct {
			name   string
			status int
			want   []string
		}{
			{"403", http.StatusForbidden, []string{"warn", "debug", "debug"}},
			// A body quoting 403 is not a denial; keep warning every poll.
			{"502quoting403", http.StatusBadGateway, []string{"warn", "warn", "warn"}},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				buf := &syncTestLogBuffer{}
				setPackageTestLogOutput(t, buf, zerolog.DebugLevel)
				client := nodeStatusDenialClient(t, kind, tc.status)
				mon := newTestPVEMonitor("lab")
				defer mon.alertManager.Stop()
				defer mon.notificationMgr.Stop()
				node := proxmox.Node{Node: "node1", Status: "online", MaxMem: 1 << 30, Mem: 1 << 29, Disk: 1 << 30, MaxDisk: 1 << 31}
				for poll := 0; poll < 3; poll++ {
					polled, _, _, err := mon.pollPVENode(context.Background(), "lab", &mon.config.PVEInstances[0], client, node, "healthy", nil)
					if err != nil {
						t.Fatalf("poll %d: %v", poll, err)
					}
					if polled.Memory.HasKnownUsage() {
						t.Fatalf("poll %d: refused status produced memory usage", poll)
					}
				}
				got := nodeStatusDenialLevels(t, buf)
				if strings.Join(got, ",") != strings.Join(tc.want, ",") {
					t.Fatalf("node status log levels = %v, want %v", got, tc.want)
				}
			})
		}
	}
}
