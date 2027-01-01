package monitoring

import (
	"context"
	"errors"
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
