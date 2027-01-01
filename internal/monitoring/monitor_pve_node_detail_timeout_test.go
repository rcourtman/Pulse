package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// silentNodeClient stands for a member that accepts forwarded reads and never
// answers them. It fails each read at once and keeps how long it might wait.
type silentNodeClient struct {
	stubPVEClient
	waits map[string]time.Duration
}

func (c *silentNodeClient) silent(ctx context.Context, read string) error {
	c.waits[read] = time.Hour
	if deadline, ok := ctx.Deadline(); ok {
		c.waits[read] = time.Until(deadline)
	}
	return context.DeadlineExceeded
}

func (c *silentNodeClient) GetNodeStatus(ctx context.Context, _ string) (*proxmox.NodeStatus, error) {
	return nil, c.silent(ctx, "status")
}

func (c *silentNodeClient) GetNodeNetworkInterfaces(ctx context.Context, _ string) ([]proxmox.NodeNetworkInterface, error) {
	return nil, c.silent(ctx, "network")
}

func (c *silentNodeClient) GetNodePendingUpdates(ctx context.Context, _ string) ([]proxmox.AptPackage, error) {
	return nil, c.silent(ctx, "updates")
}

// A whole-cluster poll waits for every node, so what one silent node can use up
// has to stay well inside the poll's own budget.
func TestSilentPVENodeCannotUseUpTheClusterPoll(t *testing.T) {
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	client := &silentNodeClient{waits: map[string]time.Duration{}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	node, status, _, err := m.pollPVENode(ctx, "lab", &config.PVEInstance{Name: "lab"}, client,
		proxmox.Node{Node: "pve1", Status: "online", CPU: 0.25, MaxCPU: 4}, "healthy", nil)
	if err != nil || status != "online" || node.CPU != 0.25 {
		t.Fatalf("node = %q cpu %v, %v: the cluster's own listing was lost", status, node.CPU, err)
	}
	for _, read := range []string{"status", "network", "updates"} {
		wait, asked := client.waits[read]
		if !asked {
			t.Errorf("%s was not read", read)
		} else if wait > 30*time.Second {
			t.Errorf("%s may wait %s, holding up the whole cluster", read, wait.Round(time.Second))
		}
	}
}
