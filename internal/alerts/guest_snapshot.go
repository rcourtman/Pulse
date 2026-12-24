package alerts

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type guestKind uint8

const (
	guestKindUnknown guestKind = iota
	guestKindVM
	guestKindContainer
)

type guestSnapshot struct {
	Kind guestKind

	ID       string
	VMID     int
	Name     string
	Node     string
	Instance string
	Status   string
	Lock     string

	CPUPercent float64
	MemUsage   float64
	// Unavailable observations include retained display values. They cannot
	// supply a new breach, recovery, filter match or filesystem removal.
	MemoryUnavailable bool
	// MemoryCountsCache marks a current VM reading in which Proxmox counts the
	// guest's own cache as used. It is only an upper limit: a low value proves
	// there is room, but a high one proves nothing.
	MemoryCountsCache bool
	DiskUnavailable   bool
	DiskUsage         float64
	DiskRead          int64
	DiskWrite         int64
	NetworkIn         int64
	NetworkOut        int64
	IORateValidity    models.IORateValidity

	Disks  []models.Disk
	Tags   []string
	OnBoot *bool
}

func emptyGuestSnapshot() guestSnapshot {
	return guestSnapshot{}.normalizeCollections()
}

func (g guestSnapshot) normalizeCollections() guestSnapshot {
	if g.Disks == nil {
		g.Disks = []models.Disk{}
	}
	if g.Tags == nil {
		g.Tags = []string{}
	}
	return g
}

func (g guestSnapshot) displayType() string {
	switch g.Kind {
	case guestKindVM:
		return "VM"
	case guestKindContainer:
		return "Container"
	default:
		return "Guest"
	}
}

func (g guestSnapshot) resourceType() string {
	switch g.Kind {
	case guestKindVM:
		return "vm"
	case guestKindContainer:
		return "system-container"
	default:
		return "guest"
	}
}

func (g guestSnapshot) metrics() guestMetrics {
	return guestMetrics{
		CPU:               g.CPUPercent,
		MemUsage:          g.MemUsage,
		DiskUsage:         g.DiskUsage,
		MemoryUnavailable: g.MemoryUnavailable,
		MemoryCountsCache: g.MemoryCountsCache,
		DiskUnavailable:   g.DiskUnavailable,
		DiskRead:          g.DiskRead,
		DiskWrite:         g.DiskWrite,
		NetworkIn:         g.NetworkIn,
		NetworkOut:        g.NetworkOut,
		IORateValidity:    g.IORateValidity,
		Name:              g.Name,
		Node:              g.Node,
		ID:                g.ID,
		Status:            g.Status,
	}
}

func guestSnapshotFromVM(vm models.VM) guestSnapshot {
	return guestReadViewFromVM(vm).copyCollections()
}

// copyCollections preserves the owned disk/tag boundary of model snapshots.
// Policy reads use a short-lived view instead, since they never change or keep
// these collections. OnBoot retains the existing pointer semantics.
func (g guestSnapshot) copyCollections() guestSnapshot {
	g.Disks = append([]models.Disk(nil), g.Disks...)
	g.Tags = append([]string(nil), g.Tags...)
	return g.normalizeCollections()
}

func guestReadViewFromVM(vm models.VM) guestSnapshot {
	return guestSnapshot{
		Kind:              guestKindVM,
		ID:                vm.ID,
		VMID:              vm.VMID,
		Name:              vm.Name,
		Node:              vm.Node,
		Instance:          vm.Instance,
		Status:            vm.Status,
		Lock:              vm.Lock,
		CPUPercent:        unifiedresources.ProxmoxGuestCPUPercent(vm.CPU),
		MemUsage:          vm.Memory.Usage,
		MemoryUnavailable: guestMemoryUnavailableForAlerts(vm.Memory),
		MemoryCountsCache: vmMemoryCountsCache(vm),
		DiskUnavailable:   vm.DiskStatusReason != "" || vm.Disk.Usage < 0,
		DiskUsage:         vm.Disk.Usage,
		DiskRead:          vm.DiskRead,
		DiskWrite:         vm.DiskWrite,
		NetworkIn:         vm.NetworkIn,
		NetworkOut:        vm.NetworkOut,
		IORateValidity:    vm.IORateValidity,
		Disks:             vm.Disks,
		Tags:              vm.Tags,
		OnBoot:            vm.OnBoot,
	}.normalizeCollections()
}

func guestSnapshotFromContainer(container models.Container) guestSnapshot {
	return guestReadViewFromContainer(container).copyCollections()
}

func guestReadViewFromContainer(container models.Container) guestSnapshot {
	return guestSnapshot{
		Kind:              guestKindContainer,
		ID:                container.ID,
		VMID:              container.VMID,
		Name:              container.Name,
		Node:              container.Node,
		Instance:          container.Instance,
		Status:            container.Status,
		Lock:              container.Lock,
		CPUPercent:        unifiedresources.ProxmoxGuestCPUPercent(container.CPU),
		MemUsage:          container.Memory.Usage,
		MemoryUnavailable: guestMemoryUnavailableForAlerts(container.Memory),
		DiskUnavailable:   container.Disk.Usage < 0,
		DiskUsage:         container.Disk.Usage,
		DiskRead:          container.DiskRead,
		DiskWrite:         container.DiskWrite,
		NetworkIn:         container.NetworkIn,
		NetworkOut:        container.NetworkOut,
		IORateValidity:    container.IORateValidity,
		Disks:             container.Disks,
		Tags:              container.Tags,
		OnBoot:            container.OnBoot,
	}.normalizeCollections()
}

func guestMemoryUnavailableForAlerts(memory models.Memory) bool {
	// The producer owns freshness and source selection. Legacy values without
	// an observation retain their existing behavior; do not infer freshness
	// from disk/QGA state, since PVE or a linked Pulse agent can be independent.
	return memory.UsageUnavailable || (memory.Observation.State != "" && memory.Observation.State != "current")
}

// vmMemoryCountsCache shares Patrol's reading of the memory source. A Windows VM
// keeps its Proxmox figure: Pulse cannot ask its guest agent for a better one,
// so ignoring the figure would leave the VM with no memory alerts at all.
func vmMemoryCountsCache(vm models.VM) bool {
	if strings.Contains(strings.ToLower(vm.OSName), "windows") {
		return false
	}
	return unifiedresources.QualifyGuestMemoryForKind(
		vm.Memory.Usage, vm.Memory.Observation, !vm.Memory.UsageUnavailable,
		unifiedresources.GuestMemoryProxmoxVM, time.Now(),
	).MayIncludeCache
}

func guestKindFromType(guestType string) guestKind {
	switch strings.ToLower(strings.TrimSpace(guestType)) {
	case "qemu", "vm":
		return guestKindVM
	case "lxc", "container", "system-container":
		return guestKindContainer
	default:
		return guestKindUnknown
	}
}

func guestSnapshotFromIdentity(resourceID, name, node, instance, guestType, status string) guestSnapshot {
	snapshot := guestSnapshot{
		Kind:     guestKindFromType(guestType),
		ID:       strings.TrimSpace(resourceID),
		Name:     strings.TrimSpace(name),
		Node:     strings.TrimSpace(node),
		Instance: strings.TrimSpace(instance),
		Status:   strings.TrimSpace(status),
	}

	if ident, ok := guestOverrideIdentityFromGuestOrID(nil, resourceID); ok {
		if snapshot.VMID <= 0 {
			snapshot.VMID = ident.vmid
		}
		if snapshot.Instance == "" {
			snapshot.Instance = ident.instance
		}
		if snapshot.Node == "" {
			snapshot.Node = ident.node
		}
	}

	if snapshot.Instance == "" {
		snapshot.Instance = snapshot.Node
	}

	return snapshot.normalizeCollections()
}

func guestSnapshotFromLookup(lookup GuestLookup, fallbackName string) guestSnapshot {
	resourceID := strings.TrimSpace(lookup.ResourceID)
	if resourceID == "" && lookup.Instance != "" && lookup.Node != "" && lookup.VMID > 0 {
		resourceID = BuildGuestKey(lookup.Instance, lookup.Node, lookup.VMID)
	}

	name := strings.TrimSpace(lookup.Name)
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}

	snapshot := guestSnapshotFromIdentity(resourceID, name, lookup.Node, lookup.Instance, lookup.Type, "")
	if snapshot.VMID <= 0 && lookup.VMID > 0 {
		snapshot.VMID = lookup.VMID
	}
	snapshot.Tags = append([]string(nil), lookup.Tags...)
	return snapshot.normalizeCollections()
}

func guestSnapshotFromAlert(alert *Alert, resourceID string) guestSnapshot {
	if alert == nil {
		return guestSnapshotFromIdentity(resourceID, "", "", "", "", "")
	}

	name := metadataStringValue(alert.Metadata, "guestName")
	if name == "" {
		name = alert.ResourceName
	}

	node := metadataStringValue(alert.Metadata, "guestNode")
	if node == "" {
		node = alert.Node
	}

	instance := metadataStringValue(alert.Metadata, "guestInstance")
	if instance == "" {
		instance = alert.Instance
	}

	guestType := metadataStringValue(alert.Metadata, "guestType")
	if guestType == "" {
		guestType = metadataStringValue(alert.Metadata, "resourceType")
	}

	status := metadataStringValue(alert.Metadata, "guestStatus")
	if status == "" {
		status = metadataStringValue(alert.Metadata, "status")
	}

	snapshot := guestSnapshotFromIdentity(resourceID, name, node, instance, guestType, status)
	if snapshot.VMID <= 0 {
		snapshot.VMID = metadataIntValue(alert.Metadata["guestVmid"])
	}
	// Tags carry pulse-relaxed, so a config save re-judges the alert by the
	// thresholds CheckGuest raised it under.
	snapshot.Tags, _ = metadataStringsValue(alert.Metadata, "tags")
	return snapshot.normalizeCollections()
}

func extractGuestSnapshot(guest any) (guestSnapshot, bool) {
	snapshot, ok := extractGuestReadView(guest)
	switch guest.(type) {
	case models.VM, *models.VM, models.Container, *models.Container:
		snapshot = snapshot.copyCollections()
	}
	return snapshot, ok
}

// extractGuestReadView borrows disk/tag collections only for synchronous,
// read-only policy evaluation. Do not mutate or retain them. Callers needing
// an owned model snapshot must use extractGuestSnapshot instead.
func extractGuestReadView(guest any) (guestSnapshot, bool) {
	switch g := guest.(type) {
	case models.VM:
		return guestReadViewFromVM(g), true
	case *models.VM:
		if g == nil {
			return emptyGuestSnapshot(), false
		}
		return guestReadViewFromVM(*g), true
	case models.Container:
		return guestReadViewFromContainer(g), true
	case *models.Container:
		if g == nil {
			return emptyGuestSnapshot(), false
		}
		return guestReadViewFromContainer(*g), true
	case guestSnapshot:
		return g.normalizeCollections(), true
	case *guestSnapshot:
		if g == nil {
			return emptyGuestSnapshot(), false
		}
		return g.normalizeCollections(), true
	default:
		return emptyGuestSnapshot(), false
	}
}
