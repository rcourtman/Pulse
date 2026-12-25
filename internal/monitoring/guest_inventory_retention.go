package monitoring

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

var reconcileGuestInventory = featurerelease.ProxmoxGuestCleanup()

// A poll owns one inventory for both guest kinds. Proxmox allocates VMIDs
// across the whole instance, even when VM and LXC lists arrive separately.
type guestRetention struct {
	vms, containers map[string]struct{}
	templates       []guestPlacement
}

type guestPlacement struct {
	vmid      int
	kind, uid string
}

// Only effective online nodes are eligible for grace. Start with those
// nodes and remove each scope for which this cycle has an authoritative list.
func newGuestRetention(effective map[string]string) *guestRetention {
	if !reconcileGuestInventory {
		return nil
	}
	r := &guestRetention{vms: make(map[string]struct{}), containers: make(map[string]struct{})}
	for node, status := range effective {
		if status == "online" {
			r.vms[node] = struct{}{}
			r.containers[node] = struct{}{}
		}
	}
	return r
}

func (r *guestRetention) retainAll(previous previousGuestContext) {
	for _, v := range previous.vms {
		r.vms[v.Node] = struct{}{}
	}
	for _, c := range previous.containers {
		r.containers[c.Node] = struct{}{}
	}
}

func (r *guestRetention) cluster(nodes []proxmox.Node, rows []proxmox.ClusterResource, previous previousGuestContext, noNodeStatus bool) {
	// A successful empty list with no node evidence at all remains inconclusive.
	if noNodeStatus && len(nodes) == 0 && len(rows) == 0 {
		r.retainAll(previous)
		return
	}
	// A raw online observation is different from an effective online status
	// carried through an outage. A healthy member can have zero guests.
	for _, n := range nodes {
		if strings.EqualFold(n.Status, "online") {
			delete(r.vms, n.Node)
			delete(r.containers, n.Node)
		}
	}
	if len(r.vms) == 0 && len(r.containers) == 0 {
		return
	}
	for i := range rows {
		g := &rows[i]
		delete(r.vms, g.Node)
		delete(r.containers, g.Node)
		if g.Template == 1 {
			r.templates = append(r.templates, guestPlacement{g.VMID, g.Type, g.UID})
		}
	}
}

// Retention only fills gaps. A fresh occupant supersedes an old slot even
// across kinds. A persistent UID can also move to another numeric slot.
func (m *Monitor) retainUnobservedGuests(instance string, r *guestRetention, previous previousGuestContext, vms []models.VM, containers []models.Container) ([]models.VM, []models.Container) {
	if r == nil || len(r.vms)+len(r.containers) == 0 {
		return vms, containers
	}
	nodes := make(map[string]struct{}, len(r.vms)+len(r.containers))
	for node := range r.vms {
		nodes[node] = struct{}{}
	}
	for node := range r.containers {
		nodes[node] = struct{}{}
	}
	oldVMs, oldCTs := m.retainedGuestsForFailedNodes(instance, nodes, previous)
	if len(oldVMs)+len(oldCTs) == 0 {
		return vms, containers
	}
	slots := make(map[int]bool, len(vms)+len(containers))
	uids := make(map[string]bool)
	observe := func(id int, kind, uid string) {
		slots[id] = true
		if uid = strings.ToLower(strings.TrimSpace(uid)); uid != "" {
			uids[kind+":"+uid] = true
		}
	}
	for i := range vms {
		observe(vms[i].VMID, "qemu", vms[i].GuestUID)
	}
	for i := range containers {
		observe(containers[i].VMID, "lxc", containers[i].GuestUID)
	}
	for _, t := range r.templates {
		observe(t.vmid, t.kind, t.uid)
	}
	missing := func(id int, kind, uid string) bool {
		return !slots[id] && !uids[kind+":"+strings.ToLower(strings.TrimSpace(uid))]
	}
	for i := range oldVMs {
		v := &oldVMs[i]
		if _, unread := r.vms[v.Node]; unread && missing(v.VMID, "qemu", v.GuestUID) {
			vms = append(vms, *v)
		}
	}
	for i := range oldCTs {
		c := &oldCTs[i]
		if _, unread := r.containers[c.Node]; unread && missing(c.VMID, "lxc", c.GuestUID) {
			containers = append(containers, *c)
		}
	}
	return vms, containers
}

// Enrichment's previous-state views intentionally carry only selected fields.
// Failed enumeration needs the complete last accepted source tuple instead.
// Keep canonical membership/coordinate selection; do not carry a merged linked
// agent's metric back into Proxmox ownership or renew any observation time.
func (m *Monitor) retainedGuestsForFailedNodes(instance string, nodes map[string]struct{}, previous previousGuestContext) ([]models.VM, []models.Container) {
	vms, containers := m.state.GuestObservationsForNodes(instance, nodes)
	fullVMs := make(map[string]models.VM, len(vms))
	fullContainers := make(map[string]models.Container, len(containers))
	for _, vm := range vms {
		fullVMs[makeGuestID(instance, vm.Node, vm.VMID)] = vm
	}
	for _, ct := range containers {
		fullContainers[makeGuestID(instance, ct.Node, ct.VMID)] = ct
	}
	var retainedVMs []models.VM
	var retainedContainers []models.Container
	for _, vm := range previous.vms {
		if _, failed := nodes[vm.Node]; !failed {
			continue
		}
		if full, exists := fullVMs[makeGuestID(instance, vm.Node, vm.VMID)]; exists {
			vm = full
		}
		retainedVMs = append(retainedVMs, vm)
	}
	for _, ct := range previous.containers {
		if _, failed := nodes[ct.Node]; !failed {
			continue
		}
		if full, exists := fullContainers[makeGuestID(instance, ct.Node, ct.VMID)]; exists {
			ct = full
		}
		retainedContainers = append(retainedContainers, ct)
	}
	return retainedVMs, retainedContainers
}
