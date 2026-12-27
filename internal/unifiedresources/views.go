package unifiedresources

import (
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/filesystem"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
)

// Metric helpers (nil-safe).
//
// Note: This package already has a different `metricPercent(*MetricValue) float64`
// helper used by unified AI adapters. These view helpers intentionally take a
// `*ResourceMetrics` + selector to keep accessors thin and consistent.
func viewMetricPercent(m *ResourceMetrics, pick func(*ResourceMetrics) *MetricValue) float64 {
	if m == nil {
		return 0
	}
	v := pick(m)
	if v == nil {
		return 0
	}
	return v.Percent
}

func viewMetricUsed(m *ResourceMetrics, pick func(*ResourceMetrics) *MetricValue) int64 {
	if m == nil {
		return 0
	}
	v := pick(m)
	if v == nil || v.Used == nil {
		return 0
	}
	return *v.Used
}

func viewMetricTotal(m *ResourceMetrics, pick func(*ResourceMetrics) *MetricValue) int64 {
	if m == nil {
		return 0
	}
	v := pick(m)
	if v == nil || v.Total == nil {
		return 0
	}
	return *v.Total
}

func viewMetricValue(m *ResourceMetrics, pick func(*ResourceMetrics) *MetricValue) float64 {
	if m == nil {
		return 0
	}
	v := pick(m)
	if v == nil {
		return 0
	}
	return v.Value
}

var (
	selectMetricsCPU       = func(m *ResourceMetrics) *MetricValue { return m.CPU }
	selectMetricsMemory    = func(m *ResourceMetrics) *MetricValue { return m.Memory }
	selectMetricsDisk      = func(m *ResourceMetrics) *MetricValue { return m.Disk }
	selectMetricsNetIn     = func(m *ResourceMetrics) *MetricValue { return m.NetIn }
	selectMetricsNetOut    = func(m *ResourceMetrics) *MetricValue { return m.NetOut }
	selectMetricsDiskRead  = func(m *ResourceMetrics) *MetricValue { return m.DiskRead }
	selectMetricsDiskWrite = func(m *ResourceMetrics) *MetricValue { return m.DiskWrite }
)

// VMView wraps a VM resource (ResourceTypeVM).
type VMView struct{ r *Resource }

func NewVMView(r *Resource) VMView { return VMView{r: r} }

// LinkedAgentMemory returns the agent's own sample, not the platform-priority
// merged metric. Freshness belongs to the agent source, not the VM row.
func (v VMView) LinkedAgentMemory() (models.Memory, bool) {
	return linkedAgentMemoryFromResource(v.r)
}

// LinkedAgentDisks reads the agent-owned inventory after host/guest correlation.
// The platform row's LastSeen must never renew the agent's reporting lease.
func (v VMView) LinkedAgentDisks() ([]DiskInfo, time.Time, bool) {
	return linkedAgentDisksFromResource(v.r)
}

// LinkedAgentDiskIORates returns the read and write rates the VM's own agent
// measured, in bytes per second, under the lease LinkedAgentDisks uses. It is
// false unless both are known, so a caller never mixes two sources.
func (v VMView) LinkedAgentDiskIORates() (read, write float64, observedAt time.Time, ok bool) {
	if v.r == nil || v.r.Agent == nil || !v.r.Agent.DiskIORatesKnown {
		return 0, 0, time.Time{}, false
	}
	observedAt, ok = linkedAgentLease(v.r)
	if !ok {
		return 0, 0, time.Time{}, false
	}
	return v.r.Agent.DiskReadRate, v.r.Agent.DiskWriteRate, observedAt, true
}

func linkedAgentDisksFromResource(r *Resource) ([]DiskInfo, time.Time, bool) {
	if r == nil || r.Agent == nil || len(r.Agent.Disks) == 0 {
		return nil, time.Time{}, false
	}
	observedAt, ok := linkedAgentLease(r)
	if !ok {
		return nil, time.Time{}, false
	}
	return cloneDiskInfos(r.Agent.Disks), observedAt, true
}

// linkedAgentLease reports when the agent merged into r last reported, and
// whether that report is still current.
func linkedAgentLease(r *Resource) (time.Time, bool) {
	if r == nil || r.Agent == nil || r.Agent.Stale {
		return time.Time{}, false
	}
	status, ok := r.SourceStatus[SourceAgent]
	// The registry owns configured lease expiry. A live platform source alone
	// cannot make old, undated or future agent evidence current.
	if !ok || status.Status != "online" || status.LastSeen.IsZero() || status.LastSeen.After(time.Now()) {
		return time.Time{}, false
	}
	return status.LastSeen, true
}

// linkedAgentMemoryFromResource reads the in-guest memory sample attached to a
// merged guest or host resource. Correlation removes the standalone host row,
// so the guest view is the only place the sample survives (#1962, #2148).
// When no Pulse Agent is present on the resource, an online TrueNAS API system
// source owns r.Agent.Memory (with reclaimable ZFS ARC separated, #4340) and
// stamps truthful Source: "truenas". If SourceAgent is present on the resource,
// r.Agent belongs to SourceAgent and never falls back to SourceTrueNAS.
func linkedAgentMemoryFromResource(r *Resource) (models.Memory, bool) {
	if r == nil || r.Agent == nil || r.Agent.Stale || r.Agent.Memory == nil {
		return models.Memory{}, false
	}
	source := "agent"
	var (
		status SourceStatus
		ok     bool
	)
	if status, ok = r.SourceStatus[SourceAgent]; ok || hasDataSource(r.Sources, SourceAgent) {
		if !ok || status.Status != "online" {
			return models.Memory{}, false
		}
	} else if status, ok = r.SourceStatus[SourceTrueNAS]; ok && status.Status == "online" {
		source = "truenas"
	} else {
		return models.Memory{}, false
	}
	m := r.Agent.Memory
	memory := models.Memory{Total: m.Total, Used: m.Used, Free: m.Free, Cache: m.Cache, UsageUnavailable: m.UsageUnavailable}
	if m.Total <= 0 {
		return models.Memory{}, false
	}
	memory.Usage = float64(m.Used) / float64(m.Total) * 100
	// Guest-row LastSeen can be renewed by PVE alone. The surviving agent or
	// TrueNAS sample keeps its own source's timestamp after correlation.
	memory.Observation = models.MemoryObservation{State: "current", Source: source, ObservedAt: status.LastSeen}
	if status.LastSeen.IsZero() || status.LastSeen.After(time.Now()) {
		memory.Observation.State = "last-known"
		memory.Observation.ObservedAt = time.Time{}
	}
	return memory, memory.HasKnownUsage()
}

func (v VMView) String() string { return fmt.Sprintf("VMView(%s, %q)", v.ID(), v.Name()) }

func (v VMView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

// GovernanceMetadata reads policy from this exact canonical guest rather
// than resolving a potentially shared name in another installation.
func (v VMView) GovernanceMetadata() (*ResourcePolicy, string) {
	return CanonicalGovernanceMetadata(v.r)
}

func (v VMView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v VMView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v VMView) RuntimeStatus() string {
	if v.r == nil {
		return ""
	}
	if v.r.Proxmox != nil {
		return strings.TrimSpace(v.r.Proxmox.RuntimeStatus)
	}
	if v.r.VirtualMachine != nil {
		return strings.TrimSpace(v.r.VirtualMachine.RuntimeState)
	}
	if v.r.VMware != nil {
		// A triggered alarm makes the row a warning; the machine still runs.
		switch strings.ToUpper(strings.TrimSpace(v.r.VMware.PowerState)) {
		case "POWERED_ON":
			return "running"
		case "POWERED_OFF":
			return "stopped"
		case "SUSPENDED":
			return "suspended"
		}
	}
	return ""
}

func (v VMView) VMID() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.VMID
}

func (v VMView) GuestUID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.GuestUID)
}

func (v VMView) GuestRTime() int64 {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.GuestRTime
}

func (v VMView) SourceID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.SourceID)
}

func (v VMView) MetricsTarget() *MetricsTarget {
	if v.r == nil {
		return nil
	}
	return cloneMetricsTarget(v.r.MetricsTarget)
}

func (v VMView) Node() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.NodeName)
}

func (v VMView) Pool() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Pool)
}

func (v VMView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Instance)
}

func (v VMView) Template() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.Template
}

func (v VMView) CPUs() int {
	if v.r == nil {
		return 0
	}
	if v.r.Proxmox != nil {
		return v.r.Proxmox.CPUs
	}
	if v.r.VirtualMachine != nil {
		return v.r.VirtualMachine.VCPUs
	}
	return 0
}

func (v VMView) Uptime() int64 {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.Uptime
}

func (v VMView) LastBackup() time.Time {
	if v.r == nil || v.r.Proxmox == nil {
		return time.Time{}
	}
	return v.r.Proxmox.LastBackup
}

func (v VMView) BackupInProgress() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.BackupInProgress
}

func (v VMView) DiskStatusReason() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.DiskStatusReason
}

// DiskObservation is internal source evidence, not resource freshness.
func (v VMView) DiskObservation() models.GuestDiskObservation {
	if v.r == nil || v.r.Proxmox == nil {
		return models.GuestDiskObservation{}
	}
	return v.r.Proxmox.DiskObservation
}

func (v VMView) GuestAgentEvidence() models.GuestAgentEvidence {
	if v.r == nil || v.r.Proxmox == nil {
		return models.GuestAgentEvidence{}
	}
	return v.r.Proxmox.GuestAgentEvidence
}

func (v VMView) OSName() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.OSName
}

func (v VMView) OSVersion() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.OSVersion
}

func (v VMView) AgentVersion() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.AgentVersion
}

func (v VMView) NetworkInterfaces() []NetworkInterface {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneNetworkInterfaces(v.r.Proxmox.NetworkInterfaces)
}

func (v VMView) Disks() []DiskInfo {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneDiskInfos(v.r.Proxmox.Disks)
}

func (v VMView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v VMView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

// SourceStatus returns the canonical delivery freshness recorded for one
// source. Consumers must use this instead of inferring source freshness from a
// guest's power state: a stopped guest can still have fresh Proxmox inventory.
func (v VMView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v VMView) Capabilities() []ResourceCapability {
	if v.r == nil {
		return nil
	}
	return append([]ResourceCapability(nil), v.r.Capabilities...)
}

func (v VMView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

func (v VMView) ParentName() string {
	if v.r == nil {
		return ""
	}
	return v.r.ParentName
}

func (v VMView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v VMView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v VMView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v VMView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

// MemoryObservation returns provenance of the selected memory metric, not a
// possibly conflicting platform facet. The bool distinguishes absent memory
// from a measured zero; an empty observation still has unknown provenance.
func (v VMView) MemoryObservation() (models.MemoryObservation, bool) {
	return selectedMemoryObservation(v.r)
}

// MemoryEvidence qualifies the selected metric without borrowing a raw facet or row timestamp.
func (v VMView) MemoryEvidence(now time.Time) GuestMemoryEvidence {
	return GuestMemoryEvidenceForResource(v.r, now)
}

func selectedMemoryObservation(r *Resource) (models.MemoryObservation, bool) {
	if r == nil || r.Metrics == nil || r.Metrics.Memory == nil {
		return models.MemoryObservation{}, false
	}
	return r.Metrics.Memory.Observation, true
}

func (v VMView) DiskUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsDisk)
}

func (v VMView) DiskTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsDisk)
}

func (v VMView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

// DiskFromLinkedAgent reports whether the selected disk metric is the linked
// Pulse agent's. It fills in when Proxmox has no guest filesystems of its own,
// so it is never Proxmox's guest reading.
func (v VMView) DiskFromLinkedAgent() bool {
	return v.r != nil && v.r.Metrics != nil && v.r.Metrics.Disk != nil &&
		v.r.Metrics.Disk.Source == SourceAgent
}

func (v VMView) NetIn() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetIn)
}

func (v VMView) NetOut() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetOut)
}

func (v VMView) DiskRead() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsDiskRead)
}

func (v VMView) DiskWrite() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsDiskWrite)
}

func (v VMView) Lock() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.Lock
}

func (v VMView) IPAddresses() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Identity.IPAddresses)
}

// ContainerView wraps a system container resource (ResourceTypeSystemContainer).
// It shares the same Proxmox payload shape and accessor set as VMView.
type ContainerView struct{ r *Resource }

func NewContainerView(r *Resource) ContainerView { return ContainerView{r: r} }

// LinkedAgentMemory returns the agent's own sample for a system container whose
// merged resource also carries an online Pulse agent source. Proxmox
// cluster/resources memory is a low-trust fallback that can badly misreport a
// container's real footprint, so the linked agent sample is preferred (#2148).
func (v ContainerView) LinkedAgentMemory() (models.Memory, bool) {
	return linkedAgentMemoryFromResource(v.r)
}

func (v ContainerView) LinkedAgentDisks() ([]DiskInfo, time.Time, bool) {
	return linkedAgentDisksFromResource(v.r)
}

func (v ContainerView) String() string { return fmt.Sprintf("ContainerView(%s, %q)", v.ID(), v.Name()) }

func (v ContainerView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

// GovernanceMetadata reads policy from this exact canonical guest rather
// than resolving a potentially shared name in another installation.
func (v ContainerView) GovernanceMetadata() (*ResourcePolicy, string) {
	return CanonicalGovernanceMetadata(v.r)
}

func (v ContainerView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v ContainerView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v ContainerView) RuntimeStatus() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.RuntimeStatus)
}

func (v ContainerView) VMID() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.VMID
}

func (v ContainerView) GuestUID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.GuestUID)
}

func (v ContainerView) GuestRTime() int64 {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.GuestRTime
}

func (v ContainerView) SourceID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.SourceID)
}

func (v ContainerView) MetricsTarget() *MetricsTarget {
	if v.r == nil {
		return nil
	}
	return cloneMetricsTarget(v.r.MetricsTarget)
}

func (v ContainerView) Node() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.NodeName)
}

func (v ContainerView) Pool() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Pool)
}

func (v ContainerView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Instance)
}

func (v ContainerView) ContainerType() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.ContainerType
}

func (v ContainerView) IsOCI() bool {
	return v.r != nil && v.r.Proxmox != nil && v.r.Proxmox.IsOCI
}

func (v ContainerView) Template() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.Template
}

func (v ContainerView) CPUs() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.CPUs
}

func (v ContainerView) Uptime() int64 {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.Uptime
}

func (v ContainerView) LastBackup() time.Time {
	if v.r == nil || v.r.Proxmox == nil {
		return time.Time{}
	}
	return v.r.Proxmox.LastBackup
}

func (v ContainerView) BackupInProgress() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.BackupInProgress
}

func (v ContainerView) OSName() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.OSName
}

func (v ContainerView) NetworkInterfaces() []NetworkInterface {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneNetworkInterfaces(v.r.Proxmox.NetworkInterfaces)
}

func (v ContainerView) OSTemplate() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.OSTemplate
}

func (v ContainerView) HasDocker() bool {
	return v.r != nil && v.r.Proxmox != nil && v.r.Proxmox.HasDocker
}

func (v ContainerView) DockerCheckedAt() time.Time {
	if v.r == nil || v.r.Proxmox == nil || v.r.Proxmox.DockerCheckedAt == nil {
		return time.Time{}
	}
	return *v.r.Proxmox.DockerCheckedAt
}

func (v ContainerView) Disks() []DiskInfo {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneDiskInfos(v.r.Proxmox.Disks)
}

func (v ContainerView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v ContainerView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

// SourceStatus returns the canonical delivery freshness recorded for one
// source. Consumers must use this instead of inferring source freshness from a
// guest's power state: a stopped guest can still have fresh Proxmox inventory.
func (v ContainerView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v ContainerView) Capabilities() []ResourceCapability {
	if v.r == nil {
		return nil
	}
	return append([]ResourceCapability(nil), v.r.Capabilities...)
}

func (v ContainerView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

func (v ContainerView) ParentName() string {
	if v.r == nil {
		return ""
	}
	return v.r.ParentName
}

func (v ContainerView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v ContainerView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v ContainerView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v ContainerView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v ContainerView) MemoryObservation() (models.MemoryObservation, bool) {
	return selectedMemoryObservation(v.r)
}

// MemoryEvidence qualifies the selected metric without borrowing a raw facet or row timestamp.
func (v ContainerView) MemoryEvidence(now time.Time) GuestMemoryEvidence {
	return GuestMemoryEvidenceForResource(v.r, now)
}

func (v ContainerView) DiskUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsDisk)
}

func (v ContainerView) DiskTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsDisk)
}

func (v ContainerView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v ContainerView) NetIn() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetIn)
}

func (v ContainerView) NetOut() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetOut)
}

func (v ContainerView) DiskRead() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsDiskRead)
}

func (v ContainerView) DiskWrite() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsDiskWrite)
}

func (v ContainerView) Lock() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.Lock
}

func (v ContainerView) IPAddresses() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Identity.IPAddresses)
}

// NodeView wraps an infrastructure parent resource with Proxmox data.
type NodeView struct{ r *Resource }

func NewNodeView(r *Resource) NodeView { return NodeView{r: r} }

func (v NodeView) String() string { return fmt.Sprintf("NodeView(%s, %q)", v.ID(), v.Name()) }

func (v NodeView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v NodeView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

// SourceID returns the original Proxmox-level node ID (e.g. "node/pve").
func (v NodeView) SourceID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.SourceID)
}

func (v NodeView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

// SourceStatus returns the canonical delivery freshness recorded for one
// source. A node row keeps an unreachable node's last readings, and a merged
// row's status follows its highest-priority source, so consumers presenting
// the row's readings as current must check the sightings here.
func (v NodeView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v NodeView) NodeName() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.NodeName)
}

func (v NodeView) ClusterName() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.ClusterName)
}

func (v NodeView) ClusterID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.ClusterID)
}

func (v NodeView) IsClusterMember() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.IsClusterMember
}

func (v NodeView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Instance)
}

func (v NodeView) HostURL() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.HostURL
}

func (v NodeView) GuestURL() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.GuestURL
}

func (v NodeView) ConnectionHealth() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.ConnectionHealth
}

func (v NodeView) PVEVersion() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.PVEVersion
}

func (v NodeView) KernelVersion() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.KernelVersion
}

func (v NodeView) Uptime() int64 {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.Uptime
}

func (v NodeView) CPUs() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	if v.r.Proxmox.CPUInfo != nil && v.r.Proxmox.CPUInfo.Cores > 0 && v.r.Proxmox.CPUInfo.Sockets > 0 {
		return v.r.Proxmox.CPUInfo.Cores * v.r.Proxmox.CPUInfo.Sockets
	}
	return v.r.Proxmox.CPUs
}

func (v NodeView) CPUInfo() models.CPUInfo {
	if v.r == nil || v.r.Proxmox == nil || v.r.Proxmox.CPUInfo == nil {
		return models.CPUInfo{}
	}
	return models.CPUInfo{
		Model:   v.r.Proxmox.CPUInfo.Model,
		Cores:   v.r.Proxmox.CPUInfo.Cores,
		Sockets: v.r.Proxmox.CPUInfo.Sockets,
	}
}

func (v NodeView) Temperature() float64 {
	if v.r == nil || v.r.Proxmox == nil || v.r.Proxmox.Temperature == nil {
		return 0
	}
	return *v.r.Proxmox.Temperature
}

func (v NodeView) HasTemperature() bool {
	return v.r != nil && v.r.Proxmox != nil && v.r.Proxmox.Temperature != nil
}

func (v NodeView) TemperatureDetails() *models.Temperature {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneTemperature(v.r.Proxmox.TemperatureDetails)
}

func (v NodeView) LoadAverage() []float64 {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneFloat64Slice(v.r.Proxmox.LoadAverage)
}

func (v NodeView) NetworkInterfaces() []NetworkInterface {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneNetworkInterfaces(v.r.Proxmox.NetworkInterfaces)
}

func (v NodeView) PendingUpdates() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.PendingUpdates
}

func (v NodeView) TemperatureMonitoringEnabled() *bool {
	if v.r == nil || v.r.Proxmox == nil {
		return nil
	}
	return cloneBoolPtr(v.r.Proxmox.TemperatureMonitoringEnabled)
}

func (v NodeView) PendingUpdatesCheckedAt() time.Time {
	if v.r == nil || v.r.Proxmox == nil || v.r.Proxmox.PendingUpdatesCheckedAt == nil {
		return time.Time{}
	}
	return *v.r.Proxmox.PendingUpdatesCheckedAt
}

func (v NodeView) PendingUpdatesStatus() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.PendingUpdatesStatus)
}

func (v NodeView) PendingUpdatesReason() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.PendingUpdatesReason)
}

func (v NodeView) HAMaintenance() bool {
	if v.r == nil || v.r.Proxmox == nil {
		return false
	}
	return v.r.Proxmox.HAMaintenance
}

func (v NodeView) HAState() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.HAState)
}

// HasCPU reports whether the node has a CPU reading at all.
func (v NodeView) HasCPU() bool {
	return v.r != nil && v.r.Metrics != nil && v.r.Metrics.CPU != nil
}

func (v NodeView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v NodeView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v NodeView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v NodeView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v NodeView) DiskUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsDisk)
}

func (v NodeView) DiskTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsDisk)
}

func (v NodeView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v NodeView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v NodeView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v NodeView) LinkedAgentID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.LinkedAgentID)
}

// HostView wraps an infrastructure parent resource with Agent data.
type HostView struct{ r *Resource }

func NewHostView(r *Resource) HostView { return HostView{r: r} }

func (v HostView) String() string { return fmt.Sprintf("HostView(%s, %q)", v.ID(), v.Name()) }

func (v HostView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v HostView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v HostView) Hostname() string {
	if v.r == nil {
		return ""
	}
	if v.r.Agent != nil {
		return v.r.Agent.Hostname
	}
	if v.r.VMware != nil {
		return firstTrimmed(firstIdentityHostname(v.r.Identity), v.r.Name)
	}
	return ""
}

func (v HostView) MachineID() string {
	if v.r == nil {
		return ""
	}
	if v.r.Agent != nil {
		return v.r.Agent.MachineID
	}
	if v.r.VMware != nil {
		return strings.TrimSpace(v.r.VMware.HostUUID)
	}
	return ""
}

func (v HostView) TokenID() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.TokenID
}

func (v HostView) TokenName() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.TokenName
}

func (v HostView) TokenHint() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.TokenHint
}

func (v HostView) TokenLastUsedAt() *time.Time {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.TokenLastUsedAt == nil {
		return nil
	}
	copied := *v.r.Agent.TokenLastUsedAt
	return &copied
}

func (v HostView) Platform() string {
	if v.r == nil {
		return ""
	}
	if v.r.Agent != nil {
		return v.r.Agent.Platform
	}
	if v.r.VMware != nil {
		return "vmware-vsphere"
	}
	return ""
}

func (v HostView) HostProfile() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.HostProfile
}

func (v HostView) OSName() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.OSName
}

func (v HostView) OSVersion() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.OSVersion
}

func (v HostView) KernelVersion() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.KernelVersion
}

func (v HostView) Architecture() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.Architecture
}

func (v HostView) CPUCount() int {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.CPUCount
}

func (v HostView) LoadAverage() []float64 {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneFloat64Slice(v.r.Agent.LoadAverage)
}

func (v HostView) AgentVersion() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.AgentVersion
}

// AgentUpdate returns owned updater evidence, so a snapshot consumer cannot
// mutate the registry's status or timestamps.
func (v HostView) AgentUpdate() *models.AgentUpdateStatus {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneAgentUpdateStatus(v.r.Agent.AgentUpdate)
}

func (v HostView) AgentID() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.AgentID
}

// IntegrationSource names the platform integration that supplies this host's
// telemetry when no Pulse Agent reports for it (e.g. "vmware", "truenas").
// Empty means the host is Pulse-Agent-backed. Agent-fleet surfaces use this
// to keep integration-monitored machines out of agent-only workflows.
// The check is source-based on purpose: integration providers (vSphere,
// TrueNAS) fabricate an Agent payload so machine surfaces render host facts,
// but only a real Pulse Agent ingests under SourceAgent.
func (v HostView) IntegrationSource() string {
	if v.r == nil {
		return ""
	}
	if hasDataSource(v.r.Sources, SourceAgent) {
		return ""
	}
	for _, source := range []DataSource{SourceVMware, SourceTrueNAS, SourceProxmox, SourceDocker, SourceK8s, SourcePBS, SourcePMG} {
		if hasDataSource(v.r.Sources, source) {
			return string(source)
		}
	}
	if len(v.r.Sources) > 0 {
		return string(v.r.Sources[0])
	}
	return "integration"
}

func (v HostView) MetricsTarget() *MetricsTarget {
	if v.r == nil {
		return nil
	}
	return cloneMetricsTarget(v.r.MetricsTarget)
}

func (v HostView) UptimeSeconds() int64 {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.UptimeSeconds
}

func (v HostView) IntervalSeconds() int {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.IntervalSeconds
}

func (v HostView) Temperature() float64 {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.Temperature == nil {
		return 0
	}
	return *v.r.Agent.Temperature
}

func (v HostView) HasTemperature() bool {
	return v.r != nil && v.r.Agent != nil && v.r.Agent.Temperature != nil
}

func (v HostView) NetworkInterfaces() []NetworkInterface {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneNetworkInterfaces(v.r.Agent.NetworkInterfaces)
}

// DefaultGateways returns the IPv4 default routes the host agent read from
// the host, or nil when it reported none.
func (v HostView) DefaultGateways() []NetworkGateway {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return append([]NetworkGateway(nil), v.r.Agent.DefaultGateways...)
}

// DNSServers returns the resolver addresses the host is configured with, or
// nil when the host agent reported none.
func (v HostView) DNSServers() []string {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneStringSlice(v.r.Agent.DNSServers)
}

func (v HostView) Disks() []DiskInfo {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneDiskInfos(v.r.Agent.Disks)
}

// CurrentAgentDisks excludes retained inventory whose source stopped reporting;
// Disks still exposes that inventory for last-known presentation.
func (v HostView) CurrentAgentDisks() ([]DiskInfo, time.Time, bool) {
	return linkedAgentDisksFromResource(v.r)
}

// AgentMemory reads the agent's own observation, not the merged host metric.
// An automatically linked agent can remain a separate host row.
func (v HostView) AgentMemory() (models.Memory, bool) {
	return linkedAgentMemoryFromResource(v.r)
}

func (v HostView) LinkedNodeID() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Agent.LinkedNodeID)
}

// RunsProxmox reports whether this machine runs Proxmox itself.
func (v HostView) RunsProxmox() bool {
	return v.r != nil && RunsProxmox(*v.r)
}

func (v HostView) LinkedVMID() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Agent.LinkedVMID)
}

func (v HostView) LinkedContainerID() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Agent.LinkedContainerID)
}

func (v HostView) CommandsEnabled() bool {
	if v.r == nil || v.r.Agent == nil {
		return false
	}
	return v.r.Agent.CommandsEnabled
}

func (v HostView) PackageUpdates() *AgentPackageUpdateMeta {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.PackageUpdates == nil {
		return nil
	}
	return cloneAgentPackageUpdateMeta(v.r.Agent.PackageUpdates)
}

func (v HostView) StorageCleanup() *AgentStorageCleanupMeta {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.StorageCleanup == nil {
		return nil
	}
	copy := *v.r.Agent.StorageCleanup
	return &copy
}

func (v HostView) Capabilities() []ResourceCapability {
	if v.r == nil {
		return nil
	}
	return append([]ResourceCapability(nil), v.r.Capabilities...)
}

func (v HostView) ReportIP() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.ReportIP
}

func (v HostView) DiskExclude() []string {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneStringSlice(v.r.Agent.DiskExclude)
}

func (v HostView) IsLegacy() bool {
	if v.r == nil || v.r.Agent == nil {
		return false
	}
	return v.r.Agent.IsLegacy
}

func (v HostView) IdentityConflict() *models.HostIdentityConflict {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostIdentityConflict(v.r.Agent.IdentityConflict)
}

func (v HostView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v HostView) IncidentCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentCount
}

func (v HostView) IncidentCode() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCode
}

func (v HostView) IncidentSeverity() storagehealth.RiskLevel {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSeverity
}

func (v HostView) IncidentSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSummary
}

func (v HostView) IncidentCategory() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCategory
}

func (v HostView) IncidentLabel() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentLabel
}

func (v HostView) IncidentPriority() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentPriority
}

func (v HostView) IncidentImpactSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentImpactSummary
}

func (v HostView) IncidentUrgency() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentUrgency
}

func (v HostView) IncidentAction() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentAction
}

func (v HostView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v HostView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

// SourceStatus returns the canonical delivery freshness recorded for one
// source. On a merged row (a host agent linked to a Proxmox node) LastSeen
// follows the freshest source, so consumers of agent-owned samples such as
// sensors must read the agent source's own sighting here instead.
func (v HostView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v HostView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v HostView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v HostView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v HostView) SwapUsed() int64 {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.Memory == nil {
		return 0
	}
	return v.r.Agent.Memory.SwapUsed
}

func (v HostView) SwapTotal() int64 {
	if v.r == nil || v.r.Agent == nil || v.r.Agent.Memory == nil {
		return 0
	}
	return v.r.Agent.Memory.SwapTotal
}

func (v HostView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v HostView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v HostView) NetInRate() float64 {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.NetInRate
}

func (v HostView) NetOutRate() float64 {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.NetOutRate
}

func (v HostView) DiskReadRate() float64 {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.DiskReadRate
}

func (v HostView) DiskWriteRate() float64 {
	if v.r == nil || v.r.Agent == nil {
		return 0
	}
	return v.r.Agent.DiskWriteRate
}

// DiskIORatesKnown reports whether DiskReadRate and DiskWriteRate were both
// measured, so zero means idle rather than unknown.
func (v HostView) DiskIORatesKnown() bool {
	return v.r != nil && v.r.Agent != nil && v.r.Agent.DiskIORatesKnown
}

func (v HostView) StorageRisk() *StorageRisk {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneStorageRisk(v.r.Agent.StorageRisk)
}

func (v HostView) StorageRiskSummary() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.StorageRiskSummary
}

func (v HostView) StoragePostureSummary() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.StoragePostureSummary
}

func (v HostView) ProtectionReduced() bool {
	if v.r == nil || v.r.Agent == nil {
		return false
	}
	return v.r.Agent.ProtectionReduced
}

func (v HostView) ProtectionSummary() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.ProtectionSummary
}

func (v HostView) RebuildInProgress() bool {
	if v.r == nil || v.r.Agent == nil {
		return false
	}
	return v.r.Agent.RebuildInProgress
}

func (v HostView) RebuildSummary() string {
	if v.r == nil || v.r.Agent == nil {
		return ""
	}
	return v.r.Agent.RebuildSummary
}

func (v HostView) Unraid() *HostUnraidMeta {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostUnraidMeta(v.r.Agent.Unraid)
}

func (v HostView) TrueNAS() *TrueNASData {
	if v.r == nil {
		return nil
	}
	return cloneTrueNASData(v.r.TrueNAS)
}

func (v HostView) Sensors() *HostSensorMeta {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostSensorMeta(v.r.Agent.Sensors)
}

func (v HostView) RAID() []HostRAIDMeta {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostRAIDMetaSlice(v.r.Agent.RAID)
}

func (v HostView) DiskIO() []HostDiskIOMeta {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostDiskIOMetaSlice(v.r.Agent.DiskIO)
}

func (v HostView) Ceph() *HostCephMeta {
	if v.r == nil || v.r.Agent == nil {
		return nil
	}
	return cloneHostCephMeta(v.r.Agent.Ceph)
}

// DockerHostView wraps an infrastructure parent resource with Docker data.
type DockerHostView struct{ r *Resource }

func NewDockerHostView(r *Resource) DockerHostView { return DockerHostView{r: r} }

// NewDockerHostRecordView builds a DockerHostView directly from one stored
// models.DockerHost record without merging it with other sources.
func NewDockerHostRecordView(host models.DockerHost) *DockerHostView {
	resource, _ := resourceFromDockerHost(host)
	view := NewDockerHostView(&resource)
	return &view
}

func (v DockerHostView) String() string {
	return fmt.Sprintf("DockerHostView(%s, %q)", v.ID(), v.Name())
}

func (v DockerHostView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v DockerHostView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v DockerHostView) HostSourceID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Docker.HostSourceID)
}

func (v DockerHostView) Hostname() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.Hostname
}

func (v DockerHostView) DisplayName() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.DisplayName
}

func (v DockerHostView) CustomDisplayName() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.CustomDisplayName
}

func (v DockerHostView) MachineID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.MachineID
}

func (v DockerHostView) AgentID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.AgentID
}

func (v DockerHostView) DockerVersion() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.DockerVersion
}

func (v DockerHostView) CollectionMode() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.CollectionMode
}

func (v DockerHostView) Runtime() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.Runtime
}

func (v DockerHostView) RuntimeVersion() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.RuntimeVersion
}

func (v DockerHostView) OS() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.OS
}

func (v DockerHostView) KernelVersion() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.KernelVersion
}

func (v DockerHostView) Architecture() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.Architecture
}

func (v DockerHostView) AgentVersion() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.AgentVersion
}

// FailureLogsEnabled reports the agent's local failure-logs setting.
func (v DockerHostView) FailureLogsEnabled() bool {
	if v.r == nil || v.r.Docker == nil {
		return false
	}
	return v.r.Docker.FailureLogsEnabled
}

func (v DockerHostView) CPUs() int {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.CPUs
}

func (v DockerHostView) TotalMemoryBytes() int64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.TotalMemoryBytes
}

func (v DockerHostView) TokenID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.TokenID
}

func (v DockerHostView) TokenName() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.TokenName
}

func (v DockerHostView) TokenHint() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.TokenHint
}

func (v DockerHostView) TokenLastUsedAt() *time.Time {
	if v.r == nil || v.r.Docker == nil || v.r.Docker.TokenLastUsedAt == nil {
		return nil
	}
	copied := *v.r.Docker.TokenLastUsedAt
	return &copied
}

func (v DockerHostView) UptimeSeconds() int64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.UptimeSeconds
}

func (v DockerHostView) IntervalSeconds() int {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.IntervalSeconds
}

func (v DockerHostView) LoadAverage() []float64 {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneFloat64Slice(v.r.Docker.LoadAverage)
}

func (v DockerHostView) Temperature() float64 {
	if v.r == nil || v.r.Docker == nil || v.r.Docker.Temperature == nil {
		return 0
	}
	return *v.r.Docker.Temperature
}

func (v DockerHostView) HasTemperature() bool {
	return v.r != nil && v.r.Docker != nil && v.r.Docker.Temperature != nil
}

func (v DockerHostView) Swarm() *DockerSwarmInfo {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerSwarmInfo(v.r.Docker.Swarm)
}

func (v DockerHostView) Containers() []models.DockerContainer {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]models.DockerContainer(nil), v.r.Docker.Containers...)
}

func (v DockerHostView) Services() []models.DockerService {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]models.DockerService(nil), v.r.Docker.Services...)
}

func (v DockerHostView) Tasks() []models.DockerTask {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	// Note: these are not deep-cloned
	return append([]models.DockerTask(nil), v.r.Docker.Tasks...)
}

func (v DockerHostView) Nodes() []models.DockerNode {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]models.DockerNode(nil), v.r.Docker.Nodes...)
}

func (v DockerHostView) Secrets() []models.DockerSecret {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]models.DockerSecret(nil), v.r.Docker.Secrets...)
}

func (v DockerHostView) Configs() []models.DockerConfig {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]models.DockerConfig(nil), v.r.Docker.Configs...)
}

func (v DockerHostView) NetworkInterfaces() []NetworkInterface {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneNetworkInterfaces(v.r.Docker.NetworkInterfaces)
}

func (v DockerHostView) Disks() []DiskInfo {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDiskInfos(v.r.Docker.Disks)
}

func (v DockerHostView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v DockerHostView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v DockerHostView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v DockerHostView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v DockerHostView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

// SourceStatus returns the canonical delivery freshness recorded for one
// source. The registry marks a Docker host's source stale once its report is
// overdue while the row keeps the last report, so consumers presenting the
// row's readings or its containers' as current must check the source here.
func (v DockerHostView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v DockerHostView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v DockerHostView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v DockerHostView) NetInRate() float64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.NetInRate
}

func (v DockerHostView) NetOutRate() float64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.NetOutRate
}

func (v DockerHostView) DiskReadRate() float64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.DiskReadRate
}

func (v DockerHostView) DiskWriteRate() float64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.DiskWriteRate
}

func (v DockerHostView) ChildCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.ChildCount
}

func (v DockerHostView) PendingUninstall() bool {
	return v.r != nil && v.r.Docker != nil && v.r.Docker.PendingUninstall
}

func (v DockerHostView) Hidden() bool {
	return v.r != nil && v.r.Docker != nil && v.r.Docker.Hidden
}

func (v DockerHostView) IsLegacy() bool {
	return v.r != nil && v.r.Docker != nil && v.r.Docker.IsLegacy
}

func (v DockerHostView) Command() *models.DockerHostCommandStatus {
	if v.r == nil || v.r.Docker == nil || v.r.Docker.Command == nil {
		return nil
	}
	copied := *v.r.Docker.Command
	return &copied
}

func (v DockerHostView) Security() *models.DockerHostSecurity {
	if v.r == nil || v.r.Docker == nil || v.r.Docker.Security == nil {
		return nil
	}
	copied := *v.r.Docker.Security
	copied.AuthorizationPlugins = append([]string(nil), v.r.Docker.Security.AuthorizationPlugins...)
	return &copied
}

func (v DockerHostView) IdentityConflict() *models.DockerHostIdentityConflict {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerHostIdentityConflict(v.r.Docker.IdentityConflict)
}

// StoragePoolView wraps a storage resource.
type StoragePoolView struct{ r *Resource }

func NewStoragePoolView(r *Resource) StoragePoolView { return StoragePoolView{r: r} }

func (v StoragePoolView) String() string {
	return fmt.Sprintf("StoragePoolView(%s, %q)", v.ID(), v.Name())
}

func (v StoragePoolView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v StoragePoolView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v StoragePoolView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v StoragePoolView) IncidentCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentCount
}

func (v StoragePoolView) IncidentCode() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCode
}

func (v StoragePoolView) IncidentSeverity() storagehealth.RiskLevel {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSeverity
}

func (v StoragePoolView) IncidentSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSummary
}

func (v StoragePoolView) IncidentCategory() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCategory
}

func (v StoragePoolView) IncidentLabel() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentLabel
}

func (v StoragePoolView) IncidentPriority() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentPriority
}

func (v StoragePoolView) IncidentImpactSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentImpactSummary
}

func (v StoragePoolView) IncidentUrgency() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentUrgency
}

func (v StoragePoolView) IncidentAction() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentAction
}

func (v StoragePoolView) Node() string {
	if v.r == nil {
		return ""
	}
	if v.r.Proxmox != nil && strings.TrimSpace(v.r.Proxmox.NodeName) != "" {
		return strings.TrimSpace(v.r.Proxmox.NodeName)
	}
	if v.r.Storage != nil {
		for _, node := range v.r.Storage.Nodes {
			if node = strings.TrimSpace(node); node != "" {
				return node
			}
		}
	}
	if parentName := strings.TrimSpace(v.r.ParentName); parentName != "" {
		return parentName
	}
	if v.r.TrueNAS != nil && strings.TrimSpace(v.r.TrueNAS.Hostname) != "" {
		return strings.TrimSpace(v.r.TrueNAS.Hostname)
	}
	for _, hostname := range v.r.Identity.Hostnames {
		if hostname = strings.TrimSpace(hostname); hostname != "" {
			return hostname
		}
	}
	return ""
}

func (v StoragePoolView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.Instance)
}

// SourceID returns the canonical storage identity used by charts and provider
// lookups. It prefers the resolved metrics target and falls back to
// source-native identifiers when needed.
func (v StoragePoolView) SourceID() string {
	if v.r == nil {
		return ""
	}
	if v.r.MetricsTarget != nil && strings.TrimSpace(v.r.MetricsTarget.ResourceID) != "" {
		return strings.TrimSpace(v.r.MetricsTarget.ResourceID)
	}
	if v.r.Proxmox != nil && strings.TrimSpace(v.r.Proxmox.SourceID) != "" {
		return strings.TrimSpace(v.r.Proxmox.SourceID)
	}
	return strings.TrimSpace(v.r.ID)
}

func (v StoragePoolView) StorageType() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.Type
}

func (v StoragePoolView) Content() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.Content
}

func (v StoragePoolView) ContentTypes() []string {
	if v.r == nil || v.r.Storage == nil {
		return nil
	}
	return cloneStringSlice(v.r.Storage.ContentTypes)
}

func (v StoragePoolView) Shared() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.Shared
}

func (v StoragePoolView) Enabled() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.Enabled
}

func (v StoragePoolView) Active() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.Active
}

func (v StoragePoolView) IsCeph() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.IsCeph
}

func (v StoragePoolView) IsZFS() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.IsZFS
}

// PhysicalDiskView wraps a physical disk resource.
type PhysicalDiskView struct{ r *Resource }

func NewPhysicalDiskView(r *Resource) PhysicalDiskView { return PhysicalDiskView{r: r} }

func (v PhysicalDiskView) String() string {
	return fmt.Sprintf("PhysicalDiskView(%s, %q)", v.ID(), v.Name())
}

func (v PhysicalDiskView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

// SourceID returns the Proxmox-native inventory key, not the canonical
// resource ID. Polling adapters must preserve this key when writing views back
// into provider state; hashing a canonical ID again creates a new resource.
func (v PhysicalDiskView) SourceID() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Proxmox.SourceID)
}

func (v PhysicalDiskView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v PhysicalDiskView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v PhysicalDiskView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v PhysicalDiskView) DevPath() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.DevPath
}

func (v PhysicalDiskView) Model() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.Model
}

func (v PhysicalDiskView) Serial() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.Serial
}

func (v PhysicalDiskView) WWN() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.WWN
}

func (v PhysicalDiskView) DiskType() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.DiskType
}

func (v PhysicalDiskView) Controller() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PhysicalDisk.Controller)
}

func (v PhysicalDiskView) Target() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PhysicalDisk.Target)
}

func (v PhysicalDiskView) SizeBytes() int64 {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return 0
	}
	return v.r.PhysicalDisk.SizeBytes
}

func (v PhysicalDiskView) Health() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.Health
}

func (v PhysicalDiskView) Wearout() int {
	// -1 is the canonical unreported sentinel for this field. Returning 0 here
	// published "0% endurance remaining" for a disk that reported nothing.
	if v.r == nil || v.r.PhysicalDisk == nil {
		return WearoutUnreported
	}
	return v.r.PhysicalDisk.Wearout
}

func (v PhysicalDiskView) Node() string {
	if v.r == nil {
		return ""
	}
	if v.r.Proxmox != nil && strings.TrimSpace(v.r.Proxmox.NodeName) != "" {
		return strings.TrimSpace(v.r.Proxmox.NodeName)
	}
	for _, hostname := range v.r.Identity.Hostnames {
		if hostname = strings.TrimSpace(hostname); hostname != "" {
			return hostname
		}
	}
	return ""
}

func (v PhysicalDiskView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.Instance
}

func (v PhysicalDiskView) Temperature() int {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return 0
	}
	return v.r.PhysicalDisk.Temperature
}

func (v PhysicalDiskView) RPM() int {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return 0
	}
	return v.r.PhysicalDisk.RPM
}

func (v PhysicalDiskView) Used() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return v.r.PhysicalDisk.Used
}

func (v PhysicalDiskView) StorageGroup() string {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PhysicalDisk.StorageGroup)
}

func (v PhysicalDiskView) SMART() *SMARTMeta {
	if v.r == nil || v.r.PhysicalDisk == nil || v.r.PhysicalDisk.SMART == nil {
		return nil
	}
	return cloneSMARTMeta(v.r.PhysicalDisk.SMART)
}

func (v PhysicalDiskView) IO() *PhysicalDiskIOMeta {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return nil
	}
	return clonePhysicalDiskIOMeta(v.r.PhysicalDisk.IO)
}

func (v PhysicalDiskView) Collection() *diskinventory.CollectionStatus {
	if v.r == nil || v.r.PhysicalDisk == nil {
		return nil
	}
	return diskinventory.CloneStatus(v.r.PhysicalDisk.Collection)
}

func (v PhysicalDiskView) MetricResourceID() string {
	if v.r == nil {
		return ""
	}
	if v.r.MetricsTarget != nil {
		return v.r.MetricsTarget.ResourceID
	}
	return PhysicalDiskMetaMetricID(v.r.PhysicalDisk, v.r.ID)
}

func (v PhysicalDiskView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v PhysicalDiskView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

func (v PhysicalDiskView) ParentName() string {
	if v.r == nil {
		return ""
	}
	return v.r.ParentName
}

func (v StoragePoolView) ZFSPoolState() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.ZFSPoolState
}

func (v StoragePoolView) ZFSReadErrors() int64 {
	if v.r == nil || v.r.Storage == nil {
		return 0
	}
	return v.r.Storage.ZFSReadErrors
}

func (v StoragePoolView) ZFSWriteErrors() int64 {
	if v.r == nil || v.r.Storage == nil {
		return 0
	}
	return v.r.Storage.ZFSWriteErrors
}

func (v StoragePoolView) ZFSChecksumErrors() int64 {
	if v.r == nil || v.r.Storage == nil {
		return 0
	}
	return v.r.Storage.ZFSChecksumErrors
}

func (v StoragePoolView) AccessibleNodes() []string {
	if v.r == nil || v.r.Storage == nil {
		return nil
	}
	return cloneStringSlice(v.r.Storage.Nodes)
}

func (v StoragePoolView) Pool() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.Pool
}

func (v StoragePoolView) Path() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.Path
}

func (v StoragePoolView) RiskSummary() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.RiskSummary
}

func (v StoragePoolView) ConsumerCount() int {
	if v.r == nil || v.r.Storage == nil {
		return 0
	}
	return v.r.Storage.ConsumerCount
}

func (v StoragePoolView) ConsumerTypes() []string {
	if v.r == nil || v.r.Storage == nil {
		return nil
	}
	return cloneStringSlice(v.r.Storage.ConsumerTypes)
}

func (v StoragePoolView) TopConsumers() []StorageConsumerMeta {
	if v.r == nil || v.r.Storage == nil {
		return nil
	}
	return cloneStorageConsumerMetaSlice(v.r.Storage.TopConsumers)
}

func (v StoragePoolView) ConsumerImpactSummary() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.ConsumerImpactSummary
}

func (v StoragePoolView) PostureSummary() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.PostureSummary
}

func (v StoragePoolView) ProtectionReduced() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.ProtectionReduced
}

func (v StoragePoolView) ProtectionSummary() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.ProtectionSummary
}

func (v StoragePoolView) RebuildInProgress() bool {
	if v.r == nil || v.r.Storage == nil {
		return false
	}
	return v.r.Storage.RebuildInProgress
}

func (v StoragePoolView) RebuildSummary() string {
	if v.r == nil || v.r.Storage == nil {
		return ""
	}
	return v.r.Storage.RebuildSummary
}

func (v StoragePoolView) DiskUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsDisk)
}

func (v StoragePoolView) DiskTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsDisk)
}

func (v StoragePoolView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v StoragePoolView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

// SourceStatus returns one source's sighting of the pool. A pool on an
// unreachable node keeps its last capacity, so a caller presenting that
// capacity as current must check the sighting here.
func (v StoragePoolView) SourceStatus(source DataSource) (SourceStatus, bool) {
	if v.r == nil {
		return SourceStatus{}, false
	}
	status, ok := v.r.SourceStatus[source]
	return status, ok
}

func (v StoragePoolView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v StoragePoolView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

func (v StoragePoolView) ParentName() string {
	if v.r == nil {
		return ""
	}
	return v.r.ParentName
}

// PBSInstanceView wraps a PBS resource.
type PBSInstanceView struct{ r *Resource }

func NewPBSInstanceView(r *Resource) PBSInstanceView { return PBSInstanceView{r: r} }

func (v PBSInstanceView) String() string {
	return fmt.Sprintf("PBSInstanceView(%s, %q)", v.ID(), v.Name())
}

func (v PBSInstanceView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v PBSInstanceView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v PBSInstanceView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v PBSInstanceView) IncidentCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentCount
}

func (v PBSInstanceView) IncidentCode() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCode
}

func (v PBSInstanceView) IncidentSeverity() storagehealth.RiskLevel {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSeverity
}

func (v PBSInstanceView) IncidentSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentSummary
}

func (v PBSInstanceView) IncidentCategory() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentCategory
}

func (v PBSInstanceView) IncidentLabel() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentLabel
}

func (v PBSInstanceView) IncidentPriority() int {
	if v.r == nil {
		return 0
	}
	return v.r.IncidentPriority
}

func (v PBSInstanceView) IncidentImpactSummary() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentImpactSummary
}

func (v PBSInstanceView) IncidentUrgency() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentUrgency
}

func (v PBSInstanceView) IncidentAction() string {
	if v.r == nil {
		return ""
	}
	return v.r.IncidentAction
}

func (v PBSInstanceView) Hostname() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.Hostname
}

// NodeName is the hostname the PBS server reports about itself, as opposed to
// Hostname, which is the host of the address Pulse was configured with. It is
// empty when the connection cannot read the node-name endpoint (API tokens).
func (v PBSInstanceView) NodeName() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.NodeName
}

func (v PBSInstanceView) InstanceID() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.InstanceID
}

func (v PBSInstanceView) HostURL() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.HostURL
}

func (v PBSInstanceView) GuestURL() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.GuestURL
}

func (v PBSInstanceView) Version() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.Version
}

func (v PBSInstanceView) UptimeSeconds() int64 {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.UptimeSeconds
}

func (v PBSInstanceView) DatastoreCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.DatastoreCount
}

func (v PBSInstanceView) Datastores() []PBSDatastoreMeta {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return clonePBSDatastoreMetaSlice(v.r.PBS.Datastores)
}

func (v PBSInstanceView) DatastoreDetails() []models.PBSDatastore {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return clonePBSDatastores(v.r.PBS.DatastoreDetails)
}

func (v PBSInstanceView) ProtectedWorkloadCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.ProtectedWorkloadCount
}

func (v PBSInstanceView) ProtectedWorkloadTypes() []string {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return cloneStringSlice(v.r.PBS.ProtectedWorkloadTypes)
}

func (v PBSInstanceView) ProtectedWorkloadNames() []string {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return cloneStringSlice(v.r.PBS.ProtectedWorkloadNames)
}

func (v PBSInstanceView) AffectedDatastoreCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.AffectedDatastoreCount
}

func (v PBSInstanceView) AffectedDatastores() []string {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return cloneStringSlice(v.r.PBS.AffectedDatastores)
}

func (v PBSInstanceView) AffectedDatastoreSummary() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.AffectedDatastoreSummary
}

func (v PBSInstanceView) ProtectedWorkloadSummary() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.ProtectedWorkloadSummary
}

func (v PBSInstanceView) PostureSummary() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.PostureSummary
}

func (v PBSInstanceView) BackupJobCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.BackupJobCount
}

func (v PBSInstanceView) BackupJobs() []models.PBSBackupJob {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSBackupJob(nil), v.r.PBS.BackupJobs...)
}

func (v PBSInstanceView) SyncJobCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.SyncJobCount
}

func (v PBSInstanceView) SyncJobs() []models.PBSSyncJob {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSSyncJob(nil), v.r.PBS.SyncJobs...)
}

func (v PBSInstanceView) VerifyJobCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.VerifyJobCount
}

func (v PBSInstanceView) VerifyJobs() []models.PBSVerifyJob {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSVerifyJob(nil), v.r.PBS.VerifyJobs...)
}

func (v PBSInstanceView) PruneJobCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.PruneJobCount
}

func (v PBSInstanceView) PruneJobs() []models.PBSPruneJob {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSPruneJob(nil), v.r.PBS.PruneJobs...)
}

func (v PBSInstanceView) GarbageJobCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.GarbageJobCount
}

func (v PBSInstanceView) GarbageJobs() []models.PBSGarbageJob {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSGarbageJob(nil), v.r.PBS.GarbageJobs...)
}

func (v PBSInstanceView) JobHealthEvidenceCount() int {
	if v.r == nil || v.r.PBS == nil {
		return 0
	}
	return v.r.PBS.JobHealthEvidenceCount
}

func (v PBSInstanceView) JobHealthEvidence() []models.PBSJobHealthEvidence {
	if v.r == nil || v.r.PBS == nil {
		return nil
	}
	return append([]models.PBSJobHealthEvidence(nil), v.r.PBS.JobHealthEvidence...)
}

func (v PBSInstanceView) ConnectionHealth() string {
	if v.r == nil || v.r.PBS == nil {
		return ""
	}
	return v.r.PBS.ConnectionHealth
}

func (v PBSInstanceView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v PBSInstanceView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v PBSInstanceView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v PBSInstanceView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v PBSInstanceView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v PBSInstanceView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v PBSInstanceView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v PBSInstanceView) CustomURL() string {
	if v.r == nil {
		return ""
	}
	return v.r.CustomURL
}

// PMGInstanceView wraps a PMG resource.
type PMGInstanceView struct{ r *Resource }

func NewPMGInstanceView(r *Resource) PMGInstanceView { return PMGInstanceView{r: r} }

func (v PMGInstanceView) String() string {
	return fmt.Sprintf("PMGInstanceView(%s, %q)", v.ID(), v.Name())
}

func (v PMGInstanceView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v PMGInstanceView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v PMGInstanceView) InstanceID() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return v.r.PMG.InstanceID
}

func (v PMGInstanceView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v PMGInstanceView) Hostname() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PMG.Hostname)
}

func (v PMGInstanceView) HostURL() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PMG.HostURL)
}

func (v PMGInstanceView) GuestURL() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return strings.TrimSpace(v.r.PMG.GuestURL)
}

func (v PMGInstanceView) Version() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return v.r.PMG.Version
}

func (v PMGInstanceView) NodeCount() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.NodeCount
}

func (v PMGInstanceView) UptimeSeconds() int64 {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.UptimeSeconds
}

func (v PMGInstanceView) QueueActive() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.QueueActive
}

func (v PMGInstanceView) QueueDeferred() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.QueueDeferred
}

func (v PMGInstanceView) QueueHold() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.QueueHold
}

func (v PMGInstanceView) QueueIncoming() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.QueueIncoming
}

func (v PMGInstanceView) QueueTotal() int {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.QueueTotal
}

func (v PMGInstanceView) MailCountTotal() float64 {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.MailCountTotal
}

func (v PMGInstanceView) SpamIn() float64 {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.SpamIn
}

func (v PMGInstanceView) VirusIn() float64 {
	if v.r == nil || v.r.PMG == nil {
		return 0
	}
	return v.r.PMG.VirusIn
}

func (v PMGInstanceView) ConnectionHealth() string {
	if v.r == nil || v.r.PMG == nil {
		return ""
	}
	return v.r.PMG.ConnectionHealth
}

func (v PMGInstanceView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v PMGInstanceView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v PMGInstanceView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v PMGInstanceView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v PMGInstanceView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v PMGInstanceView) CustomURL() string {
	if v.r == nil {
		return ""
	}
	return v.r.CustomURL
}

func (v PMGInstanceView) Nodes() []PMGNodeMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGNodeMetaSlice(v.r.PMG.Nodes)
}

func (v PMGInstanceView) MailStats() *PMGMailStatsMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGMailStatsMeta(v.r.PMG.MailStats)
}

func (v PMGInstanceView) MailCount() []models.PMGMailCountPoint {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return append([]models.PMGMailCountPoint(nil), v.r.PMG.MailCount...)
}

func (v PMGInstanceView) Quarantine() *PMGQuarantineMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGQuarantineMeta(v.r.PMG.Quarantine)
}

func (v PMGInstanceView) SpamDistribution() []PMGSpamBucketMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGSpamBucketMetaSlice(v.r.PMG.SpamDistribution)
}

func (v PMGInstanceView) LastUpdated() time.Time {
	if v.r == nil || v.r.PMG == nil {
		return time.Time{}
	}
	return v.r.PMG.LastUpdated
}

func (v PMGInstanceView) RelayDomains() []PMGRelayDomainMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGRelayDomainMetaSlice(v.r.PMG.RelayDomains)
}

func (v PMGInstanceView) DomainStats() []PMGDomainStatMeta {
	if v.r == nil || v.r.PMG == nil {
		return nil
	}
	return clonePMGDomainStatMetaSlice(v.r.PMG.DomainStats)
}

func (v PMGInstanceView) DomainStatsAsOf() time.Time {
	if v.r == nil || v.r.PMG == nil {
		return time.Time{}
	}
	return v.r.PMG.DomainStatsAsOf
}

// K8sClusterView wraps a Kubernetes cluster resource.
type K8sClusterView struct{ r *Resource }

func NewK8sClusterView(r *Resource) K8sClusterView { return K8sClusterView{r: r} }

func (v K8sClusterView) String() string {
	return fmt.Sprintf("K8sClusterView(%s, %q)", v.ID(), v.Name())
}

func (v K8sClusterView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v K8sClusterView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v K8sClusterView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v K8sClusterView) ClusterID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterID
}

func (v K8sClusterView) ClusterName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterName
}

func (v K8sClusterView) SourceName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.SourceName
}

func (v K8sClusterView) SourceStatus() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.SourceStatus
}

func (v K8sClusterView) AgentID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.AgentID
}

func (v K8sClusterView) Context() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Context
}

func (v K8sClusterView) Server() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Server
}

func (v K8sClusterView) Version() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Version
}

func (v K8sClusterView) PendingUninstall() bool {
	if v.r == nil || v.r.Kubernetes == nil {
		return false
	}
	return v.r.Kubernetes.PendingUninstall
}

func (v K8sClusterView) MetricCapabilities() *K8sMetricCapabilities {
	if v.r == nil || v.r.Kubernetes == nil {
		return nil
	}
	return cloneKubernetesMetricCapabilities(v.r.Kubernetes.MetricCapabilities)
}

func (v K8sClusterView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v K8sClusterView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v K8sClusterView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v K8sClusterView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v K8sClusterView) AgentVersion() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.AgentVersion
}

func (v K8sClusterView) IntervalSeconds() int {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.IntervalSeconds
}

func (v K8sClusterView) ChildCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.ChildCount
}

// WorkloadView is a polymorphic view over VM + LXC resources.
type WorkloadView struct{ r *Resource }

func NewWorkloadView(r *Resource) WorkloadView { return WorkloadView{r: r} }

func (v WorkloadView) String() string { return fmt.Sprintf("WorkloadView(%s, %q)", v.ID(), v.Name()) }

func (v WorkloadView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v WorkloadView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v WorkloadView) Type() ResourceType {
	if v.r == nil {
		return ""
	}
	return v.r.Type
}

func (v WorkloadView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v WorkloadView) VMID() int {
	if v.r == nil || v.r.Proxmox == nil {
		return 0
	}
	return v.r.Proxmox.VMID
}

func (v WorkloadView) Node() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.NodeName
}

func (v WorkloadView) Instance() string {
	if v.r == nil || v.r.Proxmox == nil {
		return ""
	}
	return v.r.Proxmox.Instance
}

func (v WorkloadView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v WorkloadView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v WorkloadView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v WorkloadView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v WorkloadView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v WorkloadView) IsVM() bool { return v.r != nil && v.r.Type == ResourceTypeVM }

func (v WorkloadView) IsContainer() bool {
	return v.r != nil && v.r.Type == ResourceTypeSystemContainer
}

// InfrastructureView is a polymorphic view over host resources.
type InfrastructureView struct{ r *Resource }

func NewInfrastructureView(r *Resource) InfrastructureView { return InfrastructureView{r: r} }

func (v InfrastructureView) String() string {
	return fmt.Sprintf("InfrastructureView(%s, %q)", v.ID(), v.Name())
}

func (v InfrastructureView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v InfrastructureView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v InfrastructureView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v InfrastructureView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v InfrastructureView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v InfrastructureView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v InfrastructureView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v InfrastructureView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v InfrastructureView) HasProxmox() bool { return v.r != nil && v.r.Proxmox != nil }

func (v InfrastructureView) HasAgent() bool { return v.r != nil && v.r.Agent != nil }

func (v InfrastructureView) HasDocker() bool { return v.r != nil && v.r.Docker != nil }

func (v InfrastructureView) ChildCount() int {
	if v.r == nil {
		return 0
	}
	return v.r.ChildCount
}

// K8sNodeView wraps a Kubernetes node resource (ResourceTypeK8sNode).
type K8sNodeView struct{ r *Resource }

func NewK8sNodeView(r *Resource) K8sNodeView { return K8sNodeView{r: r} }

func (v K8sNodeView) String() string { return fmt.Sprintf("K8sNodeView(%s, %q)", v.ID(), v.Name()) }

func (v K8sNodeView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v K8sNodeView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v K8sNodeView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v K8sNodeView) ClusterName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterName
}

func (v K8sNodeView) NodeUID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.NodeUID
}

func (v K8sNodeView) NodeName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.NodeName
}

func (v K8sNodeView) Ready() bool {
	if v.r == nil || v.r.Kubernetes == nil {
		return false
	}
	return v.r.Kubernetes.Ready
}

func (v K8sNodeView) Unschedulable() bool {
	if v.r == nil || v.r.Kubernetes == nil {
		return false
	}
	return v.r.Kubernetes.Unschedulable
}

func (v K8sNodeView) Roles() []string {
	if v.r == nil || v.r.Kubernetes == nil {
		return nil
	}
	return cloneStringSlice(v.r.Kubernetes.Roles)
}

func (v K8sNodeView) KubeletVersion() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.KubeletVersion
}

func (v K8sNodeView) ContainerRuntimeVersion() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ContainerRuntimeVersion
}

func (v K8sNodeView) OSImage() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.OSImage
}

func (v K8sNodeView) KernelVersion() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.KernelVersion
}

func (v K8sNodeView) Architecture() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Architecture
}

func (v K8sNodeView) CapacityCPU() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.CapacityCPU
}

func (v K8sNodeView) CapacityMemoryBytes() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.CapacityMemoryBytes
}

func (v K8sNodeView) CapacityPods() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.CapacityPods
}

func (v K8sNodeView) AllocCPU() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.AllocCPU
}

func (v K8sNodeView) AllocMemoryBytes() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.AllocMemoryBytes
}

func (v K8sNodeView) AllocPods() int64 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.AllocPods
}

func (v K8sNodeView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v K8sNodeView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v K8sNodeView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v K8sNodeView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v K8sNodeView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

// PodView wraps a Pod resource (ResourceTypePod).
type PodView struct{ r *Resource }

func NewPodView(r *Resource) PodView { return PodView{r: r} }

func (v PodView) String() string { return fmt.Sprintf("PodView(%s, %q)", v.ID(), v.Name()) }

func (v PodView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v PodView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v PodView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v PodView) ClusterName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterName
}

func (v PodView) ClusterID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterID
}

func (v PodView) NodeName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.NodeName
}

func (v PodView) Namespace() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Namespace
}

func (v PodView) PodUID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.PodUID
}

func (v PodView) PodPhase() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.PodPhase
}

func (v PodView) Restarts() int {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.Restarts
}

func (v PodView) OwnerKind() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.OwnerKind
}

func (v PodView) OwnerName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.OwnerName
}

func (v PodView) Image() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Image
}

func (v PodView) Labels() map[string]string {
	if v.r == nil || v.r.Kubernetes == nil {
		return nil
	}
	return cloneStringMap(v.r.Kubernetes.Labels)
}

func (v PodView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v PodView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v PodView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v PodView) NetInRate() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetIn)
}

func (v PodView) NetOutRate() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetOut)
}

func (v PodView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v PodView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v PodView) PodReason() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.PodReason
}

func (v PodView) PodMessage() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.PodMessage
}

func (v PodView) PodContainers() []K8sPodContainer {
	if v.r == nil || v.r.Kubernetes == nil {
		return nil
	}
	src := v.r.Kubernetes.PodContainers
	if len(src) == 0 {
		return nil
	}
	out := make([]K8sPodContainer, len(src))
	copy(out, src)
	return out
}

func (v PodView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

// K8sDeploymentView wraps a Kubernetes deployment resource (ResourceTypeK8sDeployment).
type K8sDeploymentView struct{ r *Resource }

func NewK8sDeploymentView(r *Resource) K8sDeploymentView { return K8sDeploymentView{r: r} }

func (v K8sDeploymentView) String() string {
	return fmt.Sprintf("K8sDeploymentView(%s, %q)", v.ID(), v.Name())
}

func (v K8sDeploymentView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v K8sDeploymentView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v K8sDeploymentView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v K8sDeploymentView) ClusterName() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.ClusterName
}

func (v K8sDeploymentView) Namespace() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.Namespace
}

func (v K8sDeploymentView) DeploymentUID() string {
	if v.r == nil || v.r.Kubernetes == nil {
		return ""
	}
	return v.r.Kubernetes.DeploymentUID
}

func (v K8sDeploymentView) DesiredReplicas() int32 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.DesiredReplicas
}

func (v K8sDeploymentView) UpdatedReplicas() int32 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.UpdatedReplicas
}

func (v K8sDeploymentView) ReadyReplicas() int32 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.ReadyReplicas
}

func (v K8sDeploymentView) AvailableReplicas() int32 {
	if v.r == nil || v.r.Kubernetes == nil {
		return 0
	}
	return v.r.Kubernetes.AvailableReplicas
}

func (v K8sDeploymentView) Labels() map[string]string {
	if v.r == nil || v.r.Kubernetes == nil {
		return nil
	}
	return cloneStringMap(v.r.Kubernetes.Labels)
}

func (v K8sDeploymentView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v K8sDeploymentView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}

func (v K8sDeploymentView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

// DockerContainerView wraps a Docker/OCI app container resource (ResourceTypeAppContainer).
type DockerContainerView struct{ r *Resource }

func NewDockerContainerView(r *Resource) DockerContainerView { return DockerContainerView{r: r} }

func (v DockerContainerView) String() string {
	return fmt.Sprintf("DockerContainerView(%s, %q)", v.ID(), v.Name())
}

func (v DockerContainerView) ID() string {
	if v.r == nil {
		return ""
	}
	return v.r.ID
}

func (v DockerContainerView) Name() string {
	if v.r == nil {
		return ""
	}
	return v.r.Name
}

func (v DockerContainerView) Status() ResourceStatus {
	if v.r == nil {
		return ""
	}
	return v.r.Status
}

func (v DockerContainerView) ContainerID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.ContainerID
}

func (v DockerContainerView) MetricsTarget() *MetricsTarget {
	if v.r == nil {
		return nil
	}
	return cloneMetricsTarget(v.r.MetricsTarget)
}

func (v DockerContainerView) HostSourceID() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return strings.TrimSpace(v.r.Docker.HostSourceID)
}

func (v DockerContainerView) NetworkMode() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.NetworkMode
}

func (v DockerContainerView) Image() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.Image
}

func (v DockerContainerView) ContainerState() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.ContainerState
}

func (v DockerContainerView) Health() string {
	if v.r == nil || v.r.Docker == nil {
		return ""
	}
	return v.r.Docker.Health
}

func (v DockerContainerView) HealthcheckTargets() []string {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return append([]string(nil), v.r.Docker.HealthcheckTargets...)
}

// HealthProbe says why the container's last health check failed. Nil unless
// the container is unhealthy and its agent reports the reason.
func (v DockerContainerView) HealthProbe() *DockerHealthProbe {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerHealthProbe(v.r.Docker.HealthProbe)
}

// FailureLog is the last few log lines of a failed container. Nil unless the
// container has failed and its host reports them.
func (v DockerContainerView) FailureLog() *DockerFailureLog {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return v.r.Docker.FailureLog.Clone()
}

func (v DockerContainerView) RestartCount() int {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.RestartCount
}

func (v DockerContainerView) ExitCode() int {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.ExitCode
}

func (v DockerContainerView) OOMKilled() *bool {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneBoolPtr(v.r.Docker.OOMKilled)
}

func (v DockerContainerView) CPUPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsCPU)
}

func (v DockerContainerView) MemoryUsed() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricUsed(v.r.Metrics, selectMetricsMemory)
}

func (v DockerContainerView) MemoryTotal() int64 {
	if v.r == nil {
		return 0
	}
	return viewMetricTotal(v.r.Metrics, selectMetricsMemory)
}

func (v DockerContainerView) MemoryPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsMemory)
}

func (v DockerContainerView) DiskPercent() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricPercent(v.r.Metrics, selectMetricsDisk)
}

func (v DockerContainerView) NetInRate() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetIn)
}

func (v DockerContainerView) NetOutRate() float64 {
	if v.r == nil {
		return 0
	}
	return viewMetricValue(v.r.Metrics, selectMetricsNetOut)
}

func (v DockerContainerView) UptimeSeconds() int64 {
	if v.r == nil || v.r.Docker == nil {
		return 0
	}
	return v.r.Docker.UptimeSeconds
}

// StartedAt is when the container last started, or nil when it isn't known.
func (v DockerContainerView) StartedAt() *time.Time {
	if v.r == nil || v.r.Docker == nil || v.r.Docker.StartedAt == nil {
		return nil
	}
	startedAt := *v.r.Docker.StartedAt
	return &startedAt
}

func (v DockerContainerView) Ports() []DockerPortMeta {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerPortMetaSlice(v.r.Docker.Ports)
}

func (v DockerContainerView) Labels() map[string]string {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneStringMap(v.r.Docker.Labels)
}

func (v DockerContainerView) Networks() []DockerNetworkMeta {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerNetworkMetaSlice(v.r.Docker.Networks)
}

func (v DockerContainerView) Mounts() []DockerMountMeta {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerMountMetaSlice(v.r.Docker.Mounts)
}

func (v DockerContainerView) Filesystems() []filesystem.Observation {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return filesystem.Clone(v.r.Docker.Filesystems)
}

func (v DockerContainerView) UpdateStatus() *DockerUpdateStatusMeta {
	if v.r == nil || v.r.Docker == nil {
		return nil
	}
	return cloneDockerUpdateStatusMeta(v.r.Docker.UpdateStatus)
}

func (v DockerContainerView) ParentID() string {
	if v.r == nil || v.r.ParentID == nil {
		return ""
	}
	return *v.r.ParentID
}

func (v DockerContainerView) Tags() []string {
	if v.r == nil {
		return nil
	}
	return cloneStringSlice(v.r.Tags)
}

func (v DockerContainerView) LastSeen() time.Time {
	if v.r == nil {
		return time.Time{}
	}
	return v.r.LastSeen
}
