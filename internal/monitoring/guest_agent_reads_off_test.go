package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// readsOffClient counts every command that would enter the guest.
type readsOffClient struct {
	fsInfoPollClient
	commands int
}

func (c *readsOffClient) GetVMFSInfo(ctx context.Context, node string, vmid int) ([]proxmox.VMFileSystem, error) {
	c.commands++
	return c.fsInfoPollClient.GetVMFSInfo(ctx, node, vmid)
}

func (c *readsOffClient) GetVMNetworkInterfaces(context.Context, string, int) ([]proxmox.VMNetworkInterface, error) {
	c.commands++
	return nil, nil
}

func (c *readsOffClient) GetVMAgentInfo(context.Context, string, int) (map[string]interface{}, error) {
	c.commands++
	return nil, nil
}

func (c *readsOffClient) GetVMAgentVersion(context.Context, string, int) (string, error) {
	c.commands++
	return "", nil
}

func (c *readsOffClient) GetVMMemAvailableFromAgent(context.Context, string, int) (uint64, error) {
	c.commands++
	return 6000, nil
}

func readsOffMonitor(off bool) *Monitor {
	m := newFSInfoPollMonitor()
	m.config = &config.Config{PVEInstances: []config.PVEInstance{
		{Name: fsInfoFixtureInstance, DisableGuestAgentReads: off},
		// The choice belongs to one connection.
		{Name: "other", DisableGuestAgentReads: !off},
	}}
	return m
}

func TestDisabledGuestAgentReadsSendNothingToTheGuest(t *testing.T) {
	on := &readsOffClient{fsInfoPollClient: fsInfoPollClient{used: 400}}
	read := pollFSInfoGuest(t, readsOffMonitor(false), on, nil)
	if on.commands < 3 || read.Disk.Used != 400 || read.DiskStatusReason != "" {
		t.Fatalf("control: commands = %d, disk = %+v, reason = %q", on.commands, read.Disk, read.DiskStatusReason)
	}

	for name, setup := range map[string]func(*readsOffClient){
		"agent answering":   func(*readsOffClient) {},
		"status missing":    func(c *readsOffClient) { c.statusErr = errors.New("status unavailable") },
		"backup lock":       func(c *readsOffClient) { c.lock = "backup" },
		"agent not running": func(c *readsOffClient) { c.agentOff = true },
	} {
		t.Run(name, func(t *testing.T) {
			client := &readsOffClient{fsInfoPollClient: fsInfoPollClient{used: 400}}
			setup(client)
			// The previous poll read this guest, which otherwise lets a poll
			// without status keep querying it and keep its last disk reading.
			vm := pollFSInfoGuest(t, readsOffMonitor(true), client, &read)
			if client.commands != 0 {
				t.Fatalf("%d guest agent commands were sent", client.commands)
			}
			if vm.DiskStatusReason != "agent-reads-off" || vm.Disk.Usage != -1 || len(vm.Disks) != 0 {
				t.Fatalf("disk = %+v %+v, reason = %q", vm.Disk, vm.Disks, vm.DiskStatusReason)
			}
			if vm.GuestAgentStatus != "reads-off" || vm.GuestAgentExpected {
				t.Fatalf("agent status = %q, expected = %v", vm.GuestAgentStatus, vm.GuestAgentExpected)
			}
			if vm.Status != "running" || vm.Memory.Total != 8000 {
				t.Fatalf("other readings were lost: %+v", vm)
			}
		})
	}

	// A linked Pulse Agent still supplies the disks.
	guestID := makeGuestID(fsInfoFixtureInstance, "node", 105)
	hosts := map[string]models.Host{guestID: {
		ID: "host-1", Status: "online", LastSeen: time.Now(),
		Disks: []models.Disk{{Mountpoint: "/", Type: "ext4", Total: 1000, Used: 700, Free: 300, Usage: 70}},
	}}
	client := &readsOffClient{}
	vm, raw, _, _, _, ok := readsOffMonitor(true).buildVMFromClusterResource(context.Background(), fsInfoFixtureInstance, fsInfoFixtureResource, client, guestID, hosts, nil)
	if !ok || raw.Agent != 1 || client.commands != 0 || vm.Disk.Used != 700 || vm.DiskStatusReason != "" || vm.GuestAgentStatus != "reads-off" {
		t.Fatalf("linked agent: commands = %d, disk = %+v, reason = %q, agent = %q", client.commands, vm.Disk, vm.DiskStatusReason, vm.GuestAgentStatus)
	}
}
