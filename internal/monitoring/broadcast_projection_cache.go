package monitoring

import (
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type broadcastProjectionCache struct {
	mu    sync.RWMutex
	entry *broadcastProjectionCacheEntry
}

type broadcastProjectionCacheKey struct {
	readGeneration  unifiedresources.ReadGeneration
	hostMetaStore   *config.HostMetadataStore
	hostMetaVer     uint64
	guestMetaStore  *config.GuestMetadataStore
	guestMetaVer    uint64
	dockerMetaStore *config.DockerMetadataStore
	dockerMetaVer   uint64
}

type broadcastProjectionCacheEntry struct {
	key                       broadcastProjectionCacheKey
	staleThresholds           map[unifiedresources.DataSource]time.Duration
	removedHostAgents         []models.RemovedHostAgent
	removedDockerHosts        []models.RemovedDockerHost
	removedKubernetesClusters []models.RemovedKubernetesCluster
	coalesced                 []unifiedresources.Resource
	coalescedToSorted         []int
	baseRows                  []models.ResourceFrontend
	baseCatalogs              broadcastResourceCatalogs
	baseHealths               []unifiedresources.ResourceHealth
	baseHealthHadAlerts       bool
	healthTimeSensitiveIdx    []int
	connectedInfra            []models.ConnectedInfrastructureItemFrontend
	fallbackFreshness         time.Time
}

func (c *broadcastProjectionCache) lookup(
	key broadcastProjectionCacheKey,
	staleThresholds map[unifiedresources.DataSource]time.Duration,
	snapshot models.StateSnapshot,
) *broadcastProjectionCacheEntry {
	c.mu.RLock()
	entry := c.entry
	c.mu.RUnlock()
	if entry == nil || entry.key != key {
		return nil
	}
	if !sameStaleThresholds(entry.staleThresholds, staleThresholds) {
		return nil
	}
	if !sameRemovedHostAgents(entry.removedHostAgents, snapshot.RemovedHostAgents) ||
		!sameRemovedDockerHosts(entry.removedDockerHosts, snapshot.RemovedDockerHosts) ||
		!sameRemovedKubernetesClusters(entry.removedKubernetesClusters, snapshot.RemovedKubernetesClusters) {
		return nil
	}
	return entry
}

func (c *broadcastProjectionCache) store(entry *broadcastProjectionCacheEntry) {
	c.mu.Lock()
	c.entry = entry
	c.mu.Unlock()
}

func newBroadcastProjectionCacheEntry(
	key broadcastProjectionCacheKey,
	staleThresholds map[unifiedresources.DataSource]time.Duration,
	snapshot models.StateSnapshot,
	coalesced []unifiedresources.Resource,
	coalescedToSorted []int,
	baseRows []models.ResourceFrontend,
	baseCatalogs broadcastResourceCatalogs,
	baseHealths []unifiedresources.ResourceHealth,
	baseHealthHadAlerts bool,
	connectedInfra []models.ConnectedInfrastructureItemFrontend,
	fallbackFreshness time.Time,
) *broadcastProjectionCacheEntry {
	var thresholdsCopy map[unifiedresources.DataSource]time.Duration
	if staleThresholds != nil {
		thresholdsCopy = maps.Clone(staleThresholds)
	}
	var timeSensitive []int
	for i := range coalesced {
		if unifiedresources.ResourceHealthDependsOnClock(&coalesced[i]) {
			timeSensitive = append(timeSensitive, i)
		}
	}
	return &broadcastProjectionCacheEntry{
		key:                       key,
		staleThresholds:           thresholdsCopy,
		removedHostAgents:         slices.Clone(snapshot.RemovedHostAgents),
		removedDockerHosts:        slices.Clone(snapshot.RemovedDockerHosts),
		removedKubernetesClusters: slices.Clone(snapshot.RemovedKubernetesClusters),
		coalesced:                 coalesced,
		coalescedToSorted:         coalescedToSorted,
		baseRows:                  baseRows,
		baseCatalogs:              baseCatalogs,
		baseHealths:               baseHealths,
		baseHealthHadAlerts:       baseHealthHadAlerts,
		healthTimeSensitiveIdx:    timeSensitive,
		connectedInfra:            connectedInfra,
		fallbackFreshness:         fallbackFreshness,
	}
}

func sameStaleThresholds(a, b map[unifiedresources.DataSource]time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func sameRemovedHostAgents(a, b []models.RemovedHostAgent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Hostname != b[i].Hostname ||
			a[i].DisplayName != b[i].DisplayName ||
			a[i].LinkedVMID != b[i].LinkedVMID ||
			a[i].LinkedContainerID != b[i].LinkedContainerID ||
			a[i].RemovedAt.UnixMilli() != b[i].RemovedAt.UnixMilli() {
			return false
		}
	}
	return true
}

func sameRemovedDockerHosts(a, b []models.RemovedDockerHost) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Hostname != b[i].Hostname ||
			a[i].DisplayName != b[i].DisplayName ||
			a[i].RemovedAt.UnixMilli() != b[i].RemovedAt.UnixMilli() {
			return false
		}
	}
	return true
}

func sameRemovedKubernetesClusters(a, b []models.RemovedKubernetesCluster) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Name != b[i].Name ||
			a[i].DisplayName != b[i].DisplayName ||
			a[i].RemovedAt.UnixMilli() != b[i].RemovedAt.UnixMilli() {
			return false
		}
	}
	return true
}

func sameResourceHealth(a, b unifiedresources.ResourceHealth) bool {
	if a.Verdict != b.Verdict || len(a.Reasons) != len(b.Reasons) {
		return false
	}
	for i := range a.Reasons {
		if a.Reasons[i] != b.Reasons[i] {
			return false
		}
	}
	return true
}

func cloneBroadcastFrontendRows(src []models.ResourceFrontend) []models.ResourceFrontend {
	if len(src) == 0 {
		return []models.ResourceFrontend{}
	}
	var strCount int
	for i := range src {
		strCount += len(src[i].Sources) + len(src[i].Tags)
	}
	out := make([]models.ResourceFrontend, len(src))
	copy(out, src)
	var strSlab []string
	if strCount > 0 {
		strSlab = make([]string, strCount)
	}
	si := 0
	for i := range out {
		if n := len(out[i].Sources); n > 0 {
			dst := strSlab[si : si+n : si+n]
			copy(dst, out[i].Sources)
			out[i].Sources = dst
			si += n
		}
		if n := len(out[i].Tags); n > 0 {
			dst := strSlab[si : si+n : si+n]
			copy(dst, out[i].Tags)
			out[i].Tags = dst
			si += n
		}
		if len(out[i].Labels) > 0 {
			out[i].Labels = maps.Clone(out[i].Labels)
		}
	}
	return out
}

func cloneBroadcastResourceCatalogs(src broadcastResourceCatalogs) broadcastResourceCatalogs {
	return broadcastResourceCatalogs{
		capabilities:    maps.Clone(src.capabilities),
		actionReadiness: maps.Clone(src.actionReadiness),
		policies:        maps.Clone(src.policies),
		aiSafeSummaries: maps.Clone(src.aiSafeSummaries),
	}
}

func cloneConnectedInfrastructure(src []models.ConnectedInfrastructureItemFrontend) []models.ConnectedInfrastructureItemFrontend {
	if src == nil {
		return nil
	}
	out := make([]models.ConnectedInfrastructureItemFrontend, len(src))
	copy(out, src)
	for i := range out {
		if len(out[i].Surfaces) > 0 {
			out[i].Surfaces = slices.Clone(out[i].Surfaces)
		}
	}
	return out
}

func applyBroadcastActionRefusalsToRows(
	m *Monitor,
	entry *broadcastProjectionCacheEntry,
	outRows []models.ResourceFrontend,
	catalogs *broadcastResourceCatalogs,
) {
	if m == nil {
		return
	}
	project := m.broadcastActionRefusals.Load()
	if project == nil {
		return
	}
	refusalRows := make([]unifiedresources.Resource, len(entry.coalesced))
	copy(refusalRows, entry.coalesced)
	(*project)(m.GetOrgID(), refusalRows)

	actionReadiness := make(map[string]json.RawMessage)
	idByRaw := make(map[string]string, 4)
	for i := range refusalRows {
		sortedIdx := entry.coalescedToSorted[i]
		encoded := broadcastActionRefusalsJSON(refusalRows[i].ActionReadiness)
		if len(encoded) == 0 {
			outRows[sortedIdx].ActionReadinessRef = ""
			continue
		}
		rawKey := string(encoded)
		id, ok := idByRaw[rawKey]
		if !ok {
			id = capabilityCatalogID(encoded)
			idByRaw[rawKey] = id
			actionReadiness[id] = encoded
		}
		outRows[sortedIdx].ActionReadinessRef = id
	}
	if len(actionReadiness) == 0 {
		catalogs.actionReadiness = nil
	} else {
		catalogs.actionReadiness = actionReadiness
	}
}
