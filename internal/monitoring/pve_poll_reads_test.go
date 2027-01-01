package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// guestListFailureClient answers for its node but not for its guests.
type guestListFailureClient struct {
	stubPVEClient
	fail bool
}

func (c *guestListFailureClient) GetClusterResources(context.Context, string) ([]proxmox.ClusterResource, error) {
	if c.fail {
		return nil, errors.New("API error 500: pmxcfs unavailable")
	}
	return []proxmox.ClusterResource{}, nil
}

func (c *guestListFailureClient) GetVMs(context.Context, string) ([]proxmox.VM, error) {
	return nil, errors.New("API error 500: pmxcfs unavailable")
}

func (c *guestListFailureClient) GetContainers(context.Context, string) ([]proxmox.Container, error) {
	return nil, errors.New("API error 500: pmxcfs unavailable")
}

// Guests that stopped updating must not sit behind a connection that reports
// nothing wrong, and the failure must not throttle the rest of the polling.
func TestPVEPollReportsGuestListsItCouldNotRead(t *testing.T) {
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.config.PVEInstances = []config.PVEInstance{{Name: "lab", MonitorVMs: true, MonitorContainers: true}}
	m.pollStatusMap = map[string]*pollStatus{}
	client := &guestListFailureClient{fail: true}
	client.nodes = []proxmox.Node{{Node: "pve1", Status: "online"}}
	m.replacePVEClient("lab", client)
	key := schedulerKey(InstanceTypePVE, "lab")

	m.pollPVEInstance(t.Context(), "lab", client)
	status := *m.pollStatusMap[key]
	if status.LastErrorCategory != PollErrorCategoryPartial || status.ConsecutiveFailures != 0 || status.LastSuccess.IsZero() {
		t.Fatalf("status = %+v, want a reachable connection with a partial read error", status)
	}
	for _, want := range []string{"pve_virtual_machines failed on lab/pve1: ", "pve_containers failed on lab/pve1: ", "pmxcfs unavailable"} {
		if !strings.Contains(status.LastErrorMessage, want) {
			t.Errorf("error %q does not say %q", status.LastErrorMessage, want)
		}
	}

	client.fail = false
	m.pollPVEInstance(t.Context(), "lab", client)
	if status := m.pollStatusMap[key]; status.LastErrorMessage != "" {
		t.Fatalf("error %q is still shown after the guests were read", status.LastErrorMessage)
	}
}

// Proxmox answers 200 with an empty list when the login may not see guests.
// The guests then disappear, and the connection has to say why.
func TestPVEPollSaysWhenTheLoginCannotSeeGuests(t *testing.T) {
	for name, tc := range map[string]struct {
		permissions string
		hidden      bool
	}{
		"no guest access":         {`{"data":{"/":{"Sys.Audit":1}}}`, true},
		"access to one pool only": {`{"data":{"/":{"Sys.Audit":1},"/pool/web":{"VM.Audit":1}}}`, false},
		"unreadable permissions":  {`{"data":null}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api2/json/nodes":
					_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online","cpu":0.1}]}`))
				case "/api2/json/access/permissions":
					_, _ = w.Write([]byte(tc.permissions))
				case "/api2/json/nodes/pve1/status":
					_, _ = w.Write([]byte(`{"data":{}}`))
				default:
					_, _ = w.Write([]byte(`{"data":[]}`))
				}
			}))
			t.Cleanup(server.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			m := newTestPVEMonitor("lab")
			t.Cleanup(m.alertManager.Stop)
			t.Cleanup(m.notificationMgr.Stop)
			m.config.PVEInstances = []config.PVEInstance{{Name: "lab", Host: server.URL, MonitorVMs: true, MonitorContainers: true}}
			m.pollStatusMap = map[string]*pollStatus{}
			m.replacePVEClient("lab", client)
			m.pollPVEInstance(t.Context(), "lab", client)
			status := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")]
			if got := strings.Contains(status.LastErrorMessage, "VM.Audit"); got != tc.hidden {
				t.Fatalf("error = %q, want it to name the missing privilege: %v", status.LastErrorMessage, tc.hidden)
			}
		})
	}
}

// The reason is added to what people read, never to the text that decides what
// kind of failure it was.
func TestPVEPollErrorShowsProxmoxsOwnReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("HTTP/1.1 500 cluster not ready - no quorum?\r\nContent-Length: 13\r\nConnection: close\r\n\r\n{\"data\":null}"))
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.config.PVEInstances = []config.PVEInstance{{Name: "lab", Host: server.URL}}
	m.pollStatusMap = map[string]*pollStatus{}
	m.replacePVEClient("lab", client)
	m.pollPVEInstance(t.Context(), "lab", client)
	want := "poll_nodes failed on lab: API error 500 - Proxmox said: cluster not ready - no quorum?"
	if got := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")].LastErrorMessage; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
	ctx, reads := withPVEPollReads(t.Context())
	_, err = client.GetVMs(t.Context(), "pve1")
	notePVEReadFailure(ctx, "pve_virtual_machines", "lab", "pve1", err)
	want = "pve_virtual_machines failed on lab/pve1: API error 500 - Proxmox said: cluster not ready - no quorum?"
	if got := reads.failure().Error(); got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
}
