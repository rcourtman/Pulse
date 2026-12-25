package monitoring

import (
	"context"
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveGuestUnread reports a row that proves a guest exists and says nothing
// else. Proxmox drops a guest's statistics once its node has not reported for
// five minutes, which leaves the number, node and kind, the status "unknown",
// and whatever the cluster configuration holds, such as tags.
func pveGuestUnread(res *proxmox.ClusterResource) bool {
	return res.Status == "unknown" && res.Name == "" && res.MaxMem == 0
}

// splitUnreadPVEGuests picks out those rows. A bare row no longer says that a
// guest is a template, so all carries the last known answer. That makes it
// necessary to run this before the poll replaces the recorded templates.
func (m *Monitor) splitUnreadPVEGuests(instance string, rows []proxmox.ClusterResource) (all, read, unread []proxmox.ClusterResource) {
	if !slices.ContainsFunc(rows, func(row proxmox.ClusterResource) bool { return pveGuestUnread(&row) }) {
		return rows, rows, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	templates := m.pveBackupTemplateSubjects[instance]
	all = slices.Clone(rows)
	for i := range all {
		row := &all[i]
		if !pveGuestUnread(row) {
			read = append(read, *row)
		} else if _, known := templates[pveBackupTemplateSubjectKey(instance, row.Type, row.Node, row.VMID)]; known {
			row.Template = 1
		} else {
			unread = append(unread, *row)
		}
	}
	return all, read, unread
}

// unreadPVEGuests keeps what was last known to identify and size each guest,
// and its last-seen time. Usage is unknown, not zero and not the last value.
func (m *Monitor) unreadPVEGuests(ctx context.Context, instance string, rows []proxmox.ClusterResource, nodeStatus map[string]string) ([]models.VM, []models.Container) {
	if len(rows) == 0 {
		return nil, nil
	}
	nodes := make(map[string]struct{})
	for i := range rows {
		nodes[rows[i].Node] = struct{}{}
	}
	oldVMs, oldContainers := m.state.GuestObservationsForNodes(instance, nodes)
	knownVMs := make(map[string]models.VM, len(oldVMs))
	for _, vm := range oldVMs {
		knownVMs[vm.ID] = vm
	}
	knownContainers := make(map[string]models.Container, len(oldContainers))
	for _, ct := range oldContainers {
		knownContainers[ct.ID] = ct
	}

	var vms []models.VM
	var containers []models.Container
	for i := range rows {
		row := &rows[i]
		id := makeGuestID(instance, row.Node, row.VMID)
		switch row.Type {
		case "qemu":
			vm := knownVMs[id]
			vm.ID, vm.Instance, vm.Node, vm.VMID, vm.Type = id, instance, row.Node, row.VMID, "qemu"
			if vm.Name == "" {
				vm.Name = m.savedGuestName(id, row, nodeStatus)
			}
			if row.UID != "" {
				vm.GuestUID, vm.GuestRTime = strings.TrimSpace(row.UID), row.RTime
			}
			if row.Tags != "" {
				vm.Tags = strings.Split(row.Tags, ";")
			}
			vm.Status, vm.Pool, vm.Lock = row.Status, strings.TrimSpace(row.Pool), row.Lock
			vm.CPU, vm.Uptime = 0, 0
			vm.Memory, vm.Disk, vm.Disks = models.UnavailableMemory(vm.Memory.Total), models.Disk{Total: vm.Disk.Total, Usage: -1}, nil
			vm.DiskStatusReason, vm.GuestAgentStatus, vm.GuestAgentExpected = "", "", false
			vm.NetworkIn, vm.NetworkOut, vm.DiskRead, vm.DiskWrite = 0, 0, 0, 0
			vm.IORateValidity = models.IORateValidity{Explicit: true}
			vms = append(vms, vm)
			stagePVEGuestEffect(ctx, func() { m.alertManager.CheckGuest(vm, instance) })
		case "lxc":
			ct := knownContainers[id]
			ct.ID, ct.Instance, ct.Node, ct.VMID = id, instance, row.Node, row.VMID
			if ct.Type == "" {
				ct.Type = "lxc"
			}
			if ct.Name == "" {
				ct.Name = m.savedGuestName(id, row, nodeStatus)
			}
			if row.UID != "" {
				ct.GuestUID, ct.GuestRTime = strings.TrimSpace(row.UID), row.RTime
			}
			if row.Tags != "" {
				ct.Tags = strings.Split(row.Tags, ";")
			}
			ct.Status, ct.Pool, ct.Lock = row.Status, strings.TrimSpace(row.Pool), row.Lock
			ct.CPU, ct.Uptime = 0, 0
			ct.Memory, ct.Disk, ct.Disks = models.UnavailableMemory(ct.Memory.Total), models.Disk{Total: ct.Disk.Total, Usage: -1}, nil
			ct.NetworkIn, ct.NetworkOut, ct.DiskRead, ct.DiskWrite = 0, 0, 0, 0
			ct.IORateValidity = models.IORateValidity{Explicit: true}
			containers = append(containers, ct)
			stagePVEGuestEffect(ctx, func() { m.alertManager.CheckGuest(ct, instance) })
		}
	}
	return vms, containers
}

// savedGuestName is the name on disk, for when Pulse started after the node
// went down and has never read the guest itself. On a node that is up, a bare
// row is a guest too new to have statistics, and the name on disk may belong to
// a deleted guest that had the same number.
func (m *Monitor) savedGuestName(guestID string, row *proxmox.ClusterResource, nodeStatus map[string]string) string {
	if m.guestMetadataStore == nil || nodeStatus[row.Node] == "online" {
		return ""
	}
	meta := m.guestMetadataStore.Get(guestID)
	if meta == nil {
		return ""
	}
	kind := meta.LastKnownType
	if kind == "oci" {
		kind = "lxc"
	}
	if kind != row.Type {
		return ""
	}
	return meta.LastKnownName
}
