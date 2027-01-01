package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// panickingPVEClient panics in the named read, as a parser would on a response
// nobody expected.
type panickingPVEClient struct {
	stubPVEClient
	panicIn   string
	resources []proxmox.ClusterResource
}

func (c *panickingPVEClient) hit(read string) {
	if c.panicIn == read {
		panic("unexpected response to " + read)
	}
}

func (c *panickingPVEClient) GetNodes(ctx context.Context) ([]proxmox.Node, error) {
	c.hit("nodes")
	return c.stubPVEClient.GetNodes(ctx)
}

func (c *panickingPVEClient) GetNodeStatus(ctx context.Context, node string) (*proxmox.NodeStatus, error) {
	c.hit("node status")
	return c.stubPVEClient.GetNodeStatus(ctx, node)
}

func (c *panickingPVEClient) GetClusterResources(ctx context.Context, kind string) ([]proxmox.ClusterResource, error) {
	if c.panicIn == "node VMs" || c.panicIn == "node containers" {
		return nil, context.DeadlineExceeded
	}
	return c.resources, nil
}

func (c *panickingPVEClient) GetVMs(ctx context.Context, node string) ([]proxmox.VM, error) {
	c.hit("node VMs")
	return c.stubPVEClient.GetVMs(ctx, node)
}

func (c *panickingPVEClient) GetContainers(ctx context.Context, node string) ([]proxmox.Container, error) {
	c.hit("node containers")
	return c.stubPVEClient.GetContainers(ctx, node)
}

func (c *panickingPVEClient) GetVMStatus(ctx context.Context, node string, vmid int) (*proxmox.VMStatus, error) {
	c.hit("VM status")
	return c.stubPVEClient.GetVMStatus(ctx, node, vmid)
}

func (c *panickingPVEClient) GetContainerStatus(ctx context.Context, node string, vmid int) (*proxmox.Container, error) {
	c.hit("container status")
	return c.stubPVEClient.GetContainerStatus(ctx, node, vmid)
}

func (c *panickingPVEClient) GetStorage(ctx context.Context, node string) ([]proxmox.Storage, error) {
	c.hit("storage")
	return c.stubPVEClient.GetStorage(ctx, node)
}

func newPanickingPVEPoll(t *testing.T, panicIn string) (*Monitor, *panickingPVEClient) {
	t.Helper()
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.config.PVEInstances = []config.PVEInstance{{Name: "lab", MonitorVMs: true, MonitorContainers: true}}
	client := &panickingPVEClient{panicIn: panicIn}
	client.nodes = []proxmox.Node{{Node: "pve1", Status: "online"}}
	// More VMs than workers and queue places together.
	for vmid := 100; vmid < 200; vmid++ {
		client.resources = append(client.resources, proxmox.ClusterResource{Type: "qemu", Node: "pve1", VMID: vmid, Name: "vm", Status: "running", MaxMem: 1 << 30})
	}
	client.resources = append(client.resources, proxmox.ClusterResource{Type: "lxc", Node: "pve1", VMID: 300, Name: "ct", Status: "running", MaxMem: 1 << 30})
	m.replacePVEClient("lab", client)
	return m, client
}

// One unexpected response must cost that poll, not the server, and the poll
// must not be shown as a success.
func TestPVEPollThatPanicsIsAFailedPoll(t *testing.T) {
	for _, read := range []string{"nodes", "node status", "node VMs", "node containers", "VM status", "container status"} {
		t.Run(read, func(t *testing.T) {
			m, client := newPanickingPVEPoll(t, read)

			done := make(chan struct{})
			go func() {
				defer close(done)
				m.pollPVEInstance(context.Background(), "lab", client)
			}()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("the poll never ended")
			}

			status := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")]
			if status == nil || status.ConsecutiveFailures != 1 || !status.LastSuccess.IsZero() {
				t.Fatalf("status = %+v, want one failed poll", status)
			}

			client.panicIn = ""
			m.pollPVEInstance(context.Background(), "lab", client)
			if status := m.pollStatusMap[schedulerKey(InstanceTypePVE, "lab")]; status.ConsecutiveFailures != 0 || status.LastSuccess.IsZero() {
				t.Fatalf("status after a good poll = %+v, want a success", status)
			}

			// Guests already known stay when a later poll panics.
			before := m.state.GetSnapshot()
			if len(before.VMs)+len(before.Containers) == 0 && len(client.resources) > 0 && read != "node VMs" && read != "node containers" {
				t.Fatal("the good poll found no guests")
			}
			client.panicIn = read
			m.pollPVEInstance(context.Background(), "lab", client)
			if after := m.state.GetSnapshot(); len(after.VMs) != len(before.VMs) || len(after.Containers) != len(before.Containers) {
				t.Fatalf("%d VMs and %d containers after the panic, want %d and %d", len(after.VMs), len(after.Containers), len(before.VMs), len(before.Containers))
			}
		})
	}
}

func TestStorageReadThatPanicsKeepsTheServerUp(t *testing.T) {
	m, client := newPanickingPVEPoll(t, "storage")
	defer func() {
		if recover() == nil {
			t.Fatal("the panic did not reach the goroutine of the storage poll")
		}
	}()
	m.pollStorageWithNodes(context.Background(), "lab", client, client.nodes)
}

type panickingSnapshotClient struct{ stubPVEClient }

func (*panickingSnapshotClient) GetVMSnapshots(context.Context, string, int) ([]proxmox.Snapshot, error) {
	panic("unexpected response to snapshots")
}

func TestSnapshotReadThatPanicsKeepsTheLastSnapshots(t *testing.T) {
	m := &Monitor{
		state: models.NewState(),
		resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{{
			ID: "vm-100", Type: unifiedresources.ResourceTypeVM, Name: "vm-100", Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{Instance: "lab", NodeName: "pve1", VMID: 100},
		}}),
	}
	m.state.UpdateGuestSnapshotsForInstance("lab", []models.GuestSnapshot{
		{ID: "lab-pve1-100-snap1", Name: "snap1", Node: "pve1", Instance: "lab", Type: "qemu", VMID: 100},
	})
	m.pollGuestSnapshots(context.Background(), "lab", &panickingSnapshotClient{})
	if got := m.state.GetSnapshot().PVEBackups.GuestSnapshots; len(got) != 1 {
		t.Fatalf("%d snapshots, want the last reading kept", len(got))
	}
}

func TestPBSSnapshotReadThatPanicsIsAFailedRead(t *testing.T) {
	requests := []pbsBackupFetchRequest{{datastore: "archive", group: pbs.BackupGroup{BackupType: "vm", BackupID: "100", BackupCount: 1}}}
	// A nil client stands in for a reader that trips.
	result := (&Monitor{}).fetchPBSBackupSnapshots(context.Background(), nil, "pbs1", requests, pbsBackupLiveStateLimit)
	if result.errors != 1 {
		t.Fatalf("result = %+v, want one failed read", result)
	}
}

type panickingDockerChecker struct{}

func (panickingDockerChecker) CheckDockerInContainer(context.Context, models.Container) (bool, error) {
	panic("unexpected probe output")
}

func (panickingDockerChecker) CollectDockerInventory(context.Context, models.Container) (agentsdocker.Report, bool, error) {
	panic("unexpected probe output")
}

func TestDockerProbeThatPanicsFreesTheContainer(t *testing.T) {
	m := newTestMonitor(t)
	container := models.Container{ID: "lab:pve1:101", VMID: 101, Name: "web", Node: "pve1", Status: "running", HasDocker: true}
	results := m.checkDockerParallel(context.Background(), panickingDockerChecker{}, []containerDockerCheck{{container: container}})
	if len(results) != 1 || results[0].err == nil {
		t.Fatalf("results = %+v, want one failed check", results)
	}
	m.SetDockerInventoryCollector(panickingDockerChecker{})
	m.CollectProxmoxGuestDockerInventory(context.Background(), []models.Container{container})
	if len(m.dockerProbesInFlight) != 0 {
		t.Fatalf("still claimed after the panic: %v", m.dockerProbesInFlight)
	}
}
