package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Proxmox replicates containers as well as VMs, and its job names only the
// VMID, so Pulse must look the guest up among both kinds.
func TestReplicationJobsNameContainersAndVMs(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	const instance = "site-a"
	m := newTestPVEMonitor(instance)
	defer m.alertManager.Stop()
	defer m.notificationMgr.Stop()

	client := &nodeFilterMockPVEClient{replicationJobs: []proxmox.ReplicationJob{
		{ID: "100-0", Guest: "100", GuestID: 100, Source: "node1", Target: "node2"},
		{ID: "101-0", Guest: "101", GuestID: 101, Source: "node1", Target: "node2"},
	}}
	m.pveClients = map[string]PVEClientInterface{instance: client}
	m.state.UpdateGuestsForInstance(instance,
		[]models.VM{{ID: makeGuestID(instance, "node1", 100), VMID: 100, Name: "web", Node: "node1", Instance: instance, Type: "qemu", Status: "running", LastSeen: time.Now()}},
		[]models.Container{
			{ID: makeGuestID(instance, "node1", 101), VMID: 101, Name: "dns", Node: "node1", Instance: instance, Type: "lxc", Status: "running", LastSeen: time.Now()},
			{ID: makeGuestID("site-b", "node1", 101), VMID: 101, Name: "other-site", Node: "node1", Instance: "site-b", Type: "lxc", Status: "running", LastSeen: time.Now()},
		})

	m.pollReplicationStatusAsync(instance, client, nil)
	deadline := time.Now().Add(5 * time.Second)
	var jobs []models.ReplicationJob
	for time.Now().Before(deadline) {
		if jobs = m.state.GetSnapshot().ReplicationJobs; len(jobs) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	got := make(map[int][2]string)
	for _, job := range jobs {
		got[job.GuestID] = [2]string{job.GuestName, job.GuestType}
	}
	if got[100] != [2]string{"web", "qemu"} || got[101] != [2]string{"dns", "lxc"} {
		t.Fatalf("replication guests = %v", got)
	}
}
