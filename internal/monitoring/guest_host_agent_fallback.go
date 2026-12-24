package monitoring

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func resolveGuestDiskFromLinkedHostAgent(guestID string, vmIDToHostAgent map[string]models.Host) (models.Disk, []models.Disk, bool) {
	if guestID == "" || len(vmIDToHostAgent) == 0 {
		return models.Disk{}, nil, false
	}

	host, ok := vmIDToHostAgent[guestID]
	if !ok {
		return models.Disk{}, nil, false
	}

	summary, ok := models.AggregateDisk(host.Disks)
	if !ok {
		return models.Disk{}, nil, false
	}

	disks := append([]models.Disk(nil), host.Disks...)
	return models.Disk{
		Total:      summary.Total,
		Used:       summary.Used,
		Free:       summary.Free,
		Usage:      summary.Usage,
		Mountpoint: summary.Mountpoint,
		Type:       summary.Type,
		Device:     summary.Device,
	}, disks, true
}

// linkedHostAgentSuppliesGuestDisks reports whether preferLinkedHostAgentDiskInventory
// will replace this poll's reading with the linked agent's inventory.
func linkedHostAgentSuppliesGuestDisks(guestID string, vmIDToHostAgent map[string]models.Host) bool {
	summary, _, ok := resolveGuestDiskFromLinkedHostAgent(guestID, vmIDToHostAgent)
	return ok && summary.Total > 0
}

func preferLinkedHostAgentDiskInventory(
	guestID string,
	vmIDToHostAgent map[string]models.Host,
	diskTotal uint64,
	diskUsed uint64,
	diskFree uint64,
	diskUsage float64,
	individualDisks []models.Disk,
	diskStatusReason string,
) (uint64, uint64, uint64, float64, []models.Disk, string, bool) {
	summary, hostDisks, ok := resolveGuestDiskFromLinkedHostAgent(guestID, vmIDToHostAgent)
	if !ok || summary.Total <= 0 {
		return diskTotal, diskUsed, diskFree, diskUsage, individualDisks, diskStatusReason, false
	}

	return uint64(summary.Total), uint64(summary.Used), uint64(summary.Free), summary.Usage, hostDisks, "", true
}

// preferLinkedHostAgentDiskIO replaces a running VM's Proxmox disk rates with
// its linked agent's. Proxmox counts only the VM's virtual disks; the agent
// also sees disks passed through to the VM (#3830). The agent already counts
// the virtual disks, so the two are never added, and read and write always
// change source together. The returned time is zero when Proxmox's rates stand.
// An agent in a container reads the shared host kernel, so this is VM-only.
func preferLinkedHostAgentDiskIO(
	agent models.Host,
	status string,
	diskRead, diskWrite int64,
	validity models.IORateValidity,
) (int64, int64, models.IORateValidity, time.Time) {
	if status != "running" || agent.LinkedVMID == "" || !agent.DiskIORatesKnown || agent.LastSeen.IsZero() {
		return diskRead, diskWrite, validity, time.Time{}
	}
	agentRead, readKnown := numericGuestRate(agent.DiskReadRate)
	agentWrite, writeKnown := numericGuestRate(agent.DiskWriteRate)
	if !readKnown || !writeKnown {
		return diskRead, diskWrite, validity, time.Time{}
	}
	validity.Explicit, validity.DiskRead, validity.DiskWrite = true, true, true
	return agentRead, agentWrite, validity, agent.LastSeen
}
