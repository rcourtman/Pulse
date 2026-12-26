package monitoring

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func pollTimedOutStorage(t *testing.T, warm bool, direct string) *Monitor {
	t.Helper()
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")
	m := newPVEStorageClusterMonitor()
	m.config.PVEInstances[0].DisableCeph = true
	nodes := []proxmox.Node{{Node: "n1", Status: "online"}}
	if warm {
		m.pollStorageWithNodes(t.Context(), "conn", pveStorageClusterClient(), nodes)
		rows := m.state.GetStorageForInstance("homelab")
		for i := range rows {
			rows[i].LastSeen = time.Now().UTC().Add(-time.Hour)
			rows[i].Total *= 1 << 30
			rows[i].Used *= 1 << 30
			rows[i].Free *= 1 << 30
		}
		m.state.UpdateStorageForInstance("homelab", rows)
	}
	localRead := make(chan struct{})
	transport := proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		var data string
		switch r.URL.Path {
		case "/api2/json/storage":
			data = `[{"storage":"nas","type":"nfs","content":"images"},{"storage":"local","type":"dir","path":"/var/lib/vz","content":"images"},{"storage":"private","type":"dir","nodes":"n2"}]`
		case "/api2/json/nodes/n1/storage", "/api2/json/nodes/n1/storage/nas/status":
			return nil, context.DeadlineExceeded
		case "/api2/json/nodes/n1/storage/local/status":
			close(localRead)
			data = `{"type":"dir","content":"images","enabled":1,"active":1,"total":107374182400,"used":80530636800,"avail":26843545600}`
		default:
			t.Errorf("unexpected read: %s", r.URL.Path)
			return nil, context.Canceled
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":` + data + `}`))}, nil
	})
	client, err := proxmox.NewClientWithTransport(t.Context(), proxmox.ClientConfig{Host: "https://pve.invalid:8006"}, transport)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if direct != "none" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Second)
		defer cancel()
		inst := &m.config.PVEInstances[0]
		pin := strings.Repeat("a", 64)
		inst.Host = "https://192.0.2.10:8006"
		inst.ClusterEndpoints = []config.ClusterEndpoint{{NodeName: "n1", Host: "https://192.0.2.11:8006", Fingerprint: pin}}
		old := newProxmoxClientFunc
		defer func() { newProxmoxClientFunc = old }()
		newProxmoxClientFunc = func(call context.Context, cfg proxmox.ClientConfig) (PVEClientInterface, error) {
			if cfg.Fingerprint != pin || cfg.Host != inst.ClusterEndpoints[0].Host {
				t.Errorf("wrong member or pin: %s %s", cfg.Host, cfg.Fingerprint)
			}
			return proxmox.NewClientWithTransport(call, cfg, proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api2/json/nodes/n1/storage" {
					t.Errorf("unexpected direct read %s", r.URL.Path)
				}
				if direct == "stuck" {
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				select {
				case <-localRead:
				case <-time.After(200 * time.Millisecond): // The direct route can answer even when no status read starts.
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"storage":"local","type":"dir","content":"images","enabled":1,"active":1,"total":107374182400,"used":64424509440,"avail":42949672960},{"storage":"nas","type":"nfs","content":"images","shared":1,"enabled":1,"active":1,"total":1073741824000,"used":858993459200,"avail":214748364800}]}`))}, nil
			}))
		}
	}
	m.pollStorageWithNodes(ctx, "conn", client, nodes)
	if direct == "stuck" && ctx.Err() != context.DeadlineExceeded {
		t.Error("stuck member not attempted up to the parent deadline")
	}
	return m
}

func TestPVEStorageListTimeoutIsolatesUnreadPool(t *testing.T) {
	for _, tc := range []struct {
		warm   bool
		direct string
	}{{false, "none"}, {true, "none"}, {true, "stuck"}} {
		warm := tc.warm
		m := pollTimedOutStorage(t, warm, tc.direct)
		rows := pveStorageByID(m)
		local, nas := rows["conn-n1-local"], rows["homelab-cluster-nas"]
		if len(m.state.GetSnapshot().Storage) != 2 || local.Usage != 75 || local.Path != "/var/lib/vz" || time.Since(local.LastSeen) > time.Minute {
			t.Errorf("warm=%t: expected a fresh local reading alongside nas, got %+v", warm, rows)
		}
		if warm {
			if nas.Usage != 70 || time.Since(nas.LastSeen) < 59*time.Minute {
				t.Errorf("unread shared storage refreshed: %+v", nas)
			}
			if got := len(m.metricsHistory.GetAllStorageMetrics(nas.ID, time.Hour)["used"]); got != 1 {
				t.Errorf("unread history length=%d", got)
			}
		} else if nas.Status != "unknown" || nas.Active {
			t.Errorf("unread storage appeared healthy: %+v", nas)
		}
		if points := m.metricsHistory.GetAllStorageMetrics(local.ID, time.Hour)["used"]; len(points) == 0 || points[len(points)-1].Value != 75<<30 {
			t.Errorf("missing fresh local history: %+v", points)
		}
	}
}

func TestPVEStorageDirectListWinsOverPartialStatuses(t *testing.T) {
	for _, warm := range []bool{false, true} {
		m := pollTimedOutStorage(t, warm, "complete")
		rows := pveStorageByID(m)
		if len(m.state.GetSnapshot().Storage) != 2 {
			t.Errorf("missing or duplicate rows: %+v", rows)
		}
		for id, usage := range map[string]float64{"conn-n1-local": 60, "homelab-cluster-nas": 80} {
			row := rows[id]
			if row.Usage != usage || time.Since(row.LastSeen) > time.Minute {
				t.Errorf("warm=%t: expected %v%% from direct inventory, got %+v", warm, usage, row)
			}
			want := 1
			if warm {
				want++
			}
			if n := len(m.metricsHistory.GetAllStorageMetrics(id, time.Hour)["used"]); n != want {
				t.Errorf("%s history length=%d want %d", id, n, want)
			}
		}
	}
}
