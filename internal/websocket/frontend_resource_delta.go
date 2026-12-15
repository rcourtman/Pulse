package websocket

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type frontendLabelKV struct {
	key   string
	value string
}

type frontendLabelRange struct {
	start int32
	end   int32
	isNil bool
}

func sortFrontendLabelKVs(s []frontendLabelKV) {
	if len(s) <= 16 {
		for i := 1; i < len(s); i++ {
			cur := s[i]
			j := i - 1
			for j >= 0 && s[j].key > cur.key {
				s[j+1] = s[j]
				j--
			}
			s[j+1] = cur
		}
		return
	}
	slices.SortFunc(s, func(a, b frontendLabelKV) int {
		if a.key < b.key {
			return -1
		}
		if a.key > b.key {
			return 1
		}
		return 0
	})
}

func (s *clientStateSnapshot) labelsForIndex(idx int) ([]frontendLabelKV, bool) {
	if idx < 0 || idx >= len(s.frontendLabelRanges) {
		return nil, true
	}
	rng := s.frontendLabelRanges[idx]
	if rng.isNil {
		return nil, true
	}
	if rng.end <= rng.start {
		return nil, false
	}
	return s.frontendLabelSlab[rng.start:rng.end], false
}

func (s *clientStateSnapshot) marshalFrontendResource(idx int) (json.RawMessage, error) {
	res := s.frontendBacking[idx]
	labels, isNil := s.labelsForIndex(idx)
	if !isNil {
		if len(labels) == 0 {
			res.Labels = map[string]string{}
		} else {
			m := make(map[string]string, len(labels))
			for _, kv := range labels {
				m[kv.key] = kv.value
			}
			res.Labels = m
		}
	}
	return json.Marshal(&res)
}

// buildHubClientStateSnapshot keeps typed models.ResourceFrontend values for hub
// broadcasts instead of eagerly marshaling every row into json.RawMessage.
func buildHubClientStateSnapshot(state interface{}) (*clientStateSnapshot, error) {
	if _, custom := state.(json.Marshaler); !custom {
		switch frontend := state.(type) {
		case models.StateFrontend:
			return buildHubFrontendStateSnapshot(frontend)
		case *models.StateFrontend:
			if frontend != nil {
				return buildHubFrontendStateSnapshot(*frontend)
			}
		}
	}
	return buildClientStateSnapshot(state)
}

func buildHubFrontendStateSnapshot(state models.StateFrontend) (*clientStateSnapshot, error) {
	resources := state.Resources
	state.Resources = nil
	snapshot, err := buildGenericClientStateSnapshot(state)
	if err != nil {
		return nil, err
	}

	snapshot.resources = nil
	snapshot.frontendIndex = make(map[string]int32, len(resources))
	snapshot.resourceOrder = make([]string, 0, len(resources))
	if len(resources) == 0 {
		return snapshot, nil
	}

	var metricCount, netCount, ioCount, idCount, tempCount, uptimeCount, strCount, labelCount int
	for i := range resources {
		r := &resources[i]
		id := r.ID
		if id == "" {
			return nil, fmt.Errorf("state resource entry is missing id")
		}
		if _, exists := snapshot.frontendIndex[id]; exists {
			return nil, fmt.Errorf("state resource id %q is duplicated", id)
		}
		snapshot.frontendIndex[id] = int32(i)
		snapshot.resourceOrder = append(snapshot.resourceOrder, id)

		if r.Temperature != nil {
			if err := validateJSONFloat(*r.Temperature, "temperature"); err != nil {
				return nil, fmt.Errorf("marshal state resource: %w", err)
			}
			tempCount++
		}
		if r.Uptime != nil {
			uptimeCount++
		}
		if r.CPU != nil {
			if err := validateJSONFloat(r.CPU.Current, "cpu.current"); err != nil {
				return nil, fmt.Errorf("marshal state resource: %w", err)
			}
			metricCount++
		}
		if r.Memory != nil {
			if err := validateJSONFloat(r.Memory.Current, "memory.current"); err != nil {
				return nil, fmt.Errorf("marshal state resource: %w", err)
			}
			metricCount++
		}
		if r.Disk != nil {
			if err := validateJSONFloat(r.Disk.Current, "disk.current"); err != nil {
				return nil, fmt.Errorf("marshal state resource: %w", err)
			}
			metricCount++
		}
		if r.Network != nil {
			netCount++
		}
		if r.DiskIO != nil {
			ioCount++
		}
		if r.Identity != nil {
			idCount++
			strCount += len(r.Identity.IPs)
		}
		strCount += len(r.Sources) + len(r.Tags)
		labelCount += len(r.Labels)
	}

	backing := make([]models.ResourceFrontend, len(resources))
	copy(backing, resources)

	metricsSlab := make([]models.ResourceMetricFrontend, metricCount)
	netSlab := make([]models.ResourceNetworkFrontend, netCount)
	ioSlab := make([]models.ResourceDiskIOFrontend, ioCount)
	idSlab := make([]models.ResourceIdentityFrontend, idCount)
	tempSlab := make([]float64, tempCount)
	uptimeSlab := make([]int64, uptimeCount)
	var strSlab []string
	if strCount > 0 {
		strSlab = make([]string, strCount)
	}
	var labelSlab []frontendLabelKV
	if labelCount > 0 {
		labelSlab = make([]frontendLabelKV, labelCount)
	}
	labelRanges := make([]frontendLabelRange, len(resources))
	var mi, ni, ii, idi, ti, ui, si, li int

	for i := range backing {
		b := &backing[i]
		if n := len(b.Sources); n > 0 {
			dst := strSlab[si : si+n : si+n]
			copy(dst, b.Sources)
			b.Sources = dst
			si += n
		}
		if n := len(b.Tags); n > 0 {
			dst := strSlab[si : si+n : si+n]
			copy(dst, b.Tags)
			b.Tags = dst
			si += n
		}
		if b.Labels == nil {
			labelRanges[i] = frontendLabelRange{isNil: true}
		} else if n := len(b.Labels); n == 0 {
			labelRanges[i] = frontendLabelRange{start: int32(li), end: int32(li)}
			b.Labels = nil
		} else {
			start := li
			for k, v := range b.Labels {
				labelSlab[li] = frontendLabelKV{key: k, value: v}
				li++
			}
			sortFrontendLabelKVs(labelSlab[start:li])
			labelRanges[i] = frontendLabelRange{start: int32(start), end: int32(li)}
			b.Labels = nil
		}
		if b.Temperature != nil {
			tempSlab[ti] = *b.Temperature
			b.Temperature = &tempSlab[ti]
			ti++
		}
		if b.Uptime != nil {
			uptimeSlab[ui] = *b.Uptime
			b.Uptime = &uptimeSlab[ui]
			ui++
		}
		if b.CPU != nil {
			metricsSlab[mi] = *b.CPU
			b.CPU = &metricsSlab[mi]
			mi++
		}
		if b.Memory != nil {
			metricsSlab[mi] = *b.Memory
			b.Memory = &metricsSlab[mi]
			mi++
		}
		if b.Disk != nil {
			metricsSlab[mi] = *b.Disk
			b.Disk = &metricsSlab[mi]
			mi++
		}
		if b.Network != nil {
			netSlab[ni] = *b.Network
			b.Network = &netSlab[ni]
			ni++
		}
		if b.DiskIO != nil {
			ioSlab[ii] = *b.DiskIO
			b.DiskIO = &ioSlab[ii]
			ii++
		}
		if b.Identity != nil {
			idSlab[idi] = *b.Identity
			if n := len(b.Identity.IPs); n > 0 {
				dst := strSlab[si : si+n : si+n]
				copy(dst, b.Identity.IPs)
				idSlab[idi].IPs = dst
				si += n
			}
			b.Identity = &idSlab[idi]
			idi++
		}
	}
	snapshot.frontendBacking = backing
	snapshot.frontendLabelSlab = labelSlab
	snapshot.frontendLabelRanges = labelRanges
	return snapshot, nil
}

func validateJSONFloat(v float64, field string) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("json: unsupported value for %s: %v", field, v)
	}
	return nil
}

func (s *clientStateSnapshot) ensureRawResources() (map[string]json.RawMessage, error) {
	if s.resources != nil {
		return s.resources, nil
	}
	raw := make(map[string]json.RawMessage, len(s.frontendBacking))
	for i := range s.frontendBacking {
		encoded, err := s.marshalFrontendResource(i)
		if err != nil {
			return nil, fmt.Errorf("marshal state resource %q: %w", s.frontendBacking[i].ID, err)
		}
		raw[s.frontendBacking[i].ID] = encoded
	}
	return raw, nil
}

func buildFrontendResourceArrayDelta(previous, current *clientStateSnapshot) (resourceDeltaPayload, error) {
	payload := resourceDeltaPayload{}
	prevLen := len(previous.frontendBacking)
	matched := 0

	var patchBuf bytes.Buffer
	type pendingUpsert struct {
		raw   json.RawMessage
		start int
		end   int
	}
	var pending []pendingUpsert

	for currIdx, id := range current.resourceOrder {
		currRes := &current.frontendBacking[currIdx]
		currLabels, currLabelsNil := current.labelsForIndex(currIdx)

		var prevIdx int32
		exists := false
		if currIdx < prevLen && previous.frontendBacking[currIdx].ID == id {
			prevIdx = int32(currIdx)
			exists = true
		} else if idx, ok := previous.frontendIndex[id]; ok {
			prevIdx = idx
			exists = true
		}
		if !exists {
			encoded, err := current.marshalFrontendResource(currIdx)
			if err != nil {
				return resourceDeltaPayload{}, fmt.Errorf("build resource %q insert: %w", id, err)
			}
			pending = append(pending, pendingUpsert{raw: encoded})
			continue
		}

		matched++
		prevRes := &previous.frontendBacking[prevIdx]
		prevLabels, prevLabelsNil := previous.labelsForIndex(int(prevIdx))
		if resourceFrontendEqualWithLabels(prevRes, prevLabels, prevLabelsNil, currRes, currLabels, currLabelsNil) {
			continue
		}
		start := patchBuf.Len()
		changed, err := appendResourceFrontendDiff(&patchBuf, prevRes, prevLabels, prevLabelsNil, currRes, currLabels, currLabelsNil)
		if err != nil {
			return resourceDeltaPayload{}, fmt.Errorf("build resource %q patch: %w", id, err)
		}
		if changed {
			pending = append(pending, pendingUpsert{start: start, end: patchBuf.Len()})
		}
	}

	if len(pending) > 0 {
		var slab []byte
		if patchBuf.Len() > 0 {
			slab = bytes.Clone(patchBuf.Bytes())
		}
		payload.Upserts = make([]json.RawMessage, len(pending))
		for i, item := range pending {
			if item.raw != nil {
				payload.Upserts[i] = item.raw
			} else {
				payload.Upserts[i] = json.RawMessage(slab[item.start:item.end:item.end])
			}
		}
	}

	if matched < prevLen {
		for i := range previous.frontendBacking {
			id := previous.frontendBacking[i].ID
			if _, exists := current.frontendIndex[id]; !exists {
				payload.Removed = append(payload.Removed, id)
			}
		}
		sort.Strings(payload.Removed)
	}

	if !slices.Equal(previous.resourceOrder, current.resourceOrder) {
		payload.Order = append([]string(nil), current.resourceOrder...)
	}
	return payload, nil
}

func labelsToSortedKV(m map[string]string) ([]frontendLabelKV, bool) {
	if m == nil {
		return nil, true
	}
	if len(m) == 0 {
		return nil, false
	}
	out := make([]frontendLabelKV, 0, len(m))
	for k, v := range m {
		out = append(out, frontendLabelKV{key: k, value: v})
	}
	sortFrontendLabelKVs(out)
	return out, false
}

func diffResourceFrontend(prev, curr *models.ResourceFrontend) (json.RawMessage, bool, error) {
	prevLabels, prevNil := labelsToSortedKV(prev.Labels)
	currLabels, currNil := labelsToSortedKV(curr.Labels)
	if resourceFrontendEqualWithLabels(prev, prevLabels, prevNil, curr, currLabels, currNil) {
		return nil, false, nil
	}
	var buf bytes.Buffer
	buf.Grow(128)
	changed, err := appendResourceFrontendDiff(&buf, prev, prevLabels, prevNil, curr, currLabels, currNil)
	if err != nil || !changed {
		return nil, false, err
	}
	return buf.Bytes(), true, nil
}

func appendResourceFrontendDiff(
	buf *bytes.Buffer,
	prev *models.ResourceFrontend,
	prevLabels []frontendLabelKV,
	prevLabelsNil bool,
	curr *models.ResourceFrontend,
	currLabels []frontendLabelKV,
	currLabelsNil bool,
) (bool, error) {
	if resourceFrontendEqualWithLabels(prev, prevLabels, prevLabelsNil, curr, currLabels, currLabelsNil) {
		return false, nil
	}

	changed := false

	writeKey := func(name string) {
		if !changed {
			buf.WriteString(`{"id":`)
			appendJSONString(buf, curr.ID)
			changed = true
		}
		buf.WriteString(`,"`)
		buf.WriteString(name)
		buf.WriteString(`":`)
	}

	reqStr := func(name, p, c string) {
		if p != c {
			writeKey(name)
			appendJSONString(buf, c)
		}
	}
	optStr := func(name, p, c string) {
		if p == c {
			return
		}
		writeKey(name)
		if c == "" {
			buf.WriteString("null")
			return
		}
		appendJSONString(buf, c)
	}
	optInt := func(name string, p, c int) {
		if p == c {
			return
		}
		writeKey(name)
		if c == 0 {
			buf.WriteString("null")
			return
		}
		var scratch [32]byte
		buf.Write(strconv.AppendInt(scratch[:0], int64(c), 10))
	}

	// Required scalars (never omitted in JSON).
	reqStr("id", prev.ID, curr.ID)
	reqStr("type", prev.Type, curr.Type)
	reqStr("name", prev.Name, curr.Name)
	reqStr("displayName", prev.DisplayName, curr.DisplayName)
	reqStr("platformId", prev.PlatformID, curr.PlatformID)
	reqStr("platformType", prev.PlatformType, curr.PlatformType)
	reqStr("sourceType", prev.SourceType, curr.SourceType)
	reqStr("status", prev.Status, curr.Status)
	if prev.LastSeen != curr.LastSeen {
		writeKey("lastSeen")
		var scratch [32]byte
		buf.Write(strconv.AppendInt(scratch[:0], curr.LastSeen, 10))
	}

	// Optional scalars (omitempty).
	optStr("technology", prev.Technology, curr.Technology)
	optStr("parentId", prev.ParentID, curr.ParentID)
	optStr("parentName", prev.ParentName, curr.ParentName)
	optInt("childCount", prev.ChildCount, curr.ChildCount)
	optStr("clusterId", prev.ClusterID, curr.ClusterID)
	optStr("customUrl", prev.CustomURL, curr.CustomURL)
	optInt("incidentCount", prev.IncidentCount, curr.IncidentCount)
	optStr("incidentCode", prev.IncidentCode, curr.IncidentCode)
	optStr("incidentSeverity", prev.IncidentSeverity, curr.IncidentSeverity)
	optStr("incidentSummary", prev.IncidentSummary, curr.IncidentSummary)
	optStr("incidentCategory", prev.IncidentCategory, curr.IncidentCategory)
	optStr("incidentLabel", prev.IncidentLabel, curr.IncidentLabel)
	optInt("incidentPriority", prev.IncidentPriority, curr.IncidentPriority)
	optStr("incidentImpactSummary", prev.IncidentImpactSummary, curr.IncidentImpactSummary)
	optStr("incidentUrgency", prev.IncidentUrgency, curr.IncidentUrgency)
	optStr("incidentAction", prev.IncidentAction, curr.IncidentAction)
	optStr("aiSafeSummary", prev.AISafeSummary, curr.AISafeSummary)
	optStr("capabilitiesRef", prev.CapabilitiesRef, curr.CapabilitiesRef)
	optStr("actionReadinessRef", prev.ActionReadinessRef, curr.ActionReadinessRef)
	optStr("policyRef", prev.PolicyRef, curr.PolicyRef)
	optStr("aiSafeSummaryRef", prev.AISafeSummaryRef, curr.AISafeSummaryRef)

	// Sources (omitempty string slice).
	if (len(prev.Sources) == 0) != (len(curr.Sources) == 0) || !slices.Equal(prev.Sources, curr.Sources) {
		writeKey("sources")
		if len(curr.Sources) == 0 {
			buf.WriteString("null")
		} else {
			appendStringSlice(buf, curr.Sources)
		}
	}

	// Tags (non-omitempty slice: nil -> null, []string{} -> []).
	if !sameStringSliceWithNil(prev.Tags, curr.Tags) {
		writeKey("tags")
		if curr.Tags == nil {
			buf.WriteString("null")
		} else {
			appendStringSlice(buf, curr.Tags)
		}
	}

	// Labels (non-omitempty map: nil -> null, {} -> {}).
	if !labelsEqual(prevLabels, prevLabelsNil, currLabels, currLabelsNil) {
		writeKey("labels")
		if prevLabelsNil || currLabelsNil {
			if currLabelsNil {
				buf.WriteString("null")
			} else {
				appendSortedLabelKV(buf, currLabels)
			}
		} else {
			appendSortedLabelKVPatch(buf, prevLabels, currLabels)
		}
	}

	// Pointer scalars (omitempty).
	if !equalFloatPtr(prev.Temperature, curr.Temperature) {
		writeKey("temperature")
		if curr.Temperature == nil {
			buf.WriteString("null")
		} else {
			encoded, err := json.Marshal(*curr.Temperature)
			if err != nil {
				return false, err
			}
			buf.Write(encoded)
		}
	}
	if !equalInt64Ptr(prev.Uptime, curr.Uptime) {
		writeKey("uptime")
		if curr.Uptime == nil {
			buf.WriteString("null")
		} else {
			var scratch [32]byte
			buf.Write(strconv.AppendInt(scratch[:0], *curr.Uptime, 10))
		}
	}

	// Pointer structs (omitempty): compare structurally, diff JSON only on mismatch.
	if err := appendStructPtrDiff(buf, writeKey, "cpu", prev.CPU, curr.CPU, resourceMetricEqual); err != nil {
		return false, err
	}
	if err := appendStructPtrDiff(buf, writeKey, "memory", prev.Memory, curr.Memory, resourceMetricEqual); err != nil {
		return false, err
	}
	if err := appendStructPtrDiff(buf, writeKey, "disk", prev.Disk, curr.Disk, resourceMetricEqual); err != nil {
		return false, err
	}
	if err := appendStructPtrDiff(buf, writeKey, "network", prev.Network, curr.Network, resourceNetworkEqual); err != nil {
		return false, err
	}
	if err := appendStructPtrDiff(buf, writeKey, "diskIO", prev.DiskIO, curr.DiskIO, resourceDiskIOEqual); err != nil {
		return false, err
	}
	if err := appendStructPtrDiff(buf, writeKey, "identity", prev.Identity, curr.Identity, resourceIdentityEqual); err != nil {
		return false, err
	}

	// All json.RawMessage fields (omitempty).
	rawFields := [26]struct {
		name       string
		prev, curr json.RawMessage
	}{
		{"sourceStatus", prev.SourceStatus, curr.SourceStatus},
		{"health", prev.Health, curr.Health},
		{"discoveryTarget", prev.DiscoveryTarget, curr.DiscoveryTarget},
		{"metricsTarget", prev.MetricsTarget, curr.MetricsTarget},
		{"canonicalIdentity", prev.Canonical, curr.Canonical},
		{"policy", prev.Policy, curr.Policy},
		{"capabilities", prev.Capabilities, curr.Capabilities},
		{"relationships", prev.Relationships, curr.Relationships},
		{"recentChanges", prev.RecentChanges, curr.RecentChanges},
		{"facetCounts", prev.FacetCounts, curr.FacetCounts},
		{"incidents", prev.Incidents, curr.Incidents},
		{"proxmox", prev.Proxmox, curr.Proxmox},
		{"storage", prev.Storage, curr.Storage},
		{"agent", prev.Agent, curr.Agent},
		{"docker", prev.Docker, curr.Docker},
		{"pbs", prev.PBS, curr.PBS},
		{"pmg", prev.PMG, curr.PMG},
		{"kubernetes", prev.Kubernetes, curr.Kubernetes},
		{"physicalDisk", prev.PhysicalDisk, curr.PhysicalDisk},
		{"ceph", prev.Ceph, curr.Ceph},
		{"truenas", prev.TrueNAS, curr.TrueNAS},
		{"vmware", prev.VMware, curr.VMware},
		{"availability", prev.Availability, curr.Availability},
		{"availabilityChecks", prev.AvailabilityChecks, curr.AvailabilityChecks},
		{"virtualMachine", prev.VirtualMachine, curr.VirtualMachine},
		{"platformData", prev.PlatformData, curr.PlatformData},
	}
	for _, rf := range rawFields {
		if bytes.Equal(rf.prev, rf.curr) {
			continue
		}
		switch {
		case len(rf.curr) == 0:
			if !json.Valid(rf.prev) {
				return false, fmt.Errorf("invalid JSON in %s", rf.name)
			}
			writeKey(rf.name)
			buf.WriteString("null")
		case len(rf.prev) == 0:
			decoded, err := decodeJSONMergeValue(rf.curr)
			if err != nil {
				return false, err
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				return false, err
			}
			writeKey(rf.name)
			buf.Write(encoded)
		default:
			if !json.Valid(rf.prev) || !json.Valid(rf.curr) {
				return false, fmt.Errorf("invalid JSON in %s", rf.name)
			}
			patch, rawChanged, err := diffRawJSONMergeValue(rf.prev, rf.curr, false)
			if err != nil {
				return false, err
			}
			if rawChanged {
				writeKey(rf.name)
				buf.Write(patch)
			}
		}
	}

	if !changed {
		return false, nil
	}
	buf.WriteByte('}')
	return true, nil
}

func labelsEqual(a []frontendLabelKV, aNil bool, b []frontendLabelKV, bNil bool) bool {
	if aNil != bNil || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func resourceFrontendEqualWithLabels(
	a *models.ResourceFrontend,
	aLabels []frontendLabelKV,
	aLabelsNil bool,
	b *models.ResourceFrontend,
	bLabels []frontendLabelKV,
	bLabelsNil bool,
) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.LastSeen != b.LastSeen ||
		a.ID != b.ID ||
		a.Type != b.Type ||
		a.Technology != b.Technology ||
		a.Name != b.Name ||
		a.DisplayName != b.DisplayName ||
		a.PlatformID != b.PlatformID ||
		a.PlatformType != b.PlatformType ||
		a.SourceType != b.SourceType ||
		a.ParentID != b.ParentID ||
		a.ParentName != b.ParentName ||
		a.ChildCount != b.ChildCount ||
		a.ClusterID != b.ClusterID ||
		a.Status != b.Status ||
		a.CustomURL != b.CustomURL ||
		a.IncidentCount != b.IncidentCount ||
		a.IncidentCode != b.IncidentCode ||
		a.IncidentSeverity != b.IncidentSeverity ||
		a.IncidentSummary != b.IncidentSummary ||
		a.IncidentCategory != b.IncidentCategory ||
		a.IncidentLabel != b.IncidentLabel ||
		a.IncidentPriority != b.IncidentPriority ||
		a.IncidentImpactSummary != b.IncidentImpactSummary ||
		a.IncidentUrgency != b.IncidentUrgency ||
		a.IncidentAction != b.IncidentAction ||
		a.AISafeSummary != b.AISafeSummary ||
		a.CapabilitiesRef != b.CapabilitiesRef ||
		a.ActionReadinessRef != b.ActionReadinessRef ||
		a.PolicyRef != b.PolicyRef ||
		a.AISafeSummaryRef != b.AISafeSummaryRef {
		return false
	}
	if (len(a.Sources) == 0) != (len(b.Sources) == 0) || !slices.Equal(a.Sources, b.Sources) {
		return false
	}
	if !sameStringSliceWithNil(a.Tags, b.Tags) {
		return false
	}
	if !labelsEqual(aLabels, aLabelsNil, bLabels, bLabelsNil) {
		return false
	}
	if !equalFloatPtr(a.Temperature, b.Temperature) || !equalInt64Ptr(a.Uptime, b.Uptime) {
		return false
	}
	if !resourceMetricEqual(a.CPU, b.CPU) ||
		!resourceMetricEqual(a.Memory, b.Memory) ||
		!resourceMetricEqual(a.Disk, b.Disk) ||
		!resourceNetworkEqual(a.Network, b.Network) ||
		!resourceDiskIOEqual(a.DiskIO, b.DiskIO) ||
		!resourceIdentityEqual(a.Identity, b.Identity) {
		return false
	}
	if !bytes.Equal(a.SourceStatus, b.SourceStatus) ||
		!bytes.Equal(a.Health, b.Health) ||
		!bytes.Equal(a.DiscoveryTarget, b.DiscoveryTarget) ||
		!bytes.Equal(a.MetricsTarget, b.MetricsTarget) ||
		!bytes.Equal(a.Canonical, b.Canonical) ||
		!bytes.Equal(a.Policy, b.Policy) ||
		!bytes.Equal(a.Capabilities, b.Capabilities) ||
		!bytes.Equal(a.Relationships, b.Relationships) ||
		!bytes.Equal(a.RecentChanges, b.RecentChanges) ||
		!bytes.Equal(a.FacetCounts, b.FacetCounts) ||
		!bytes.Equal(a.Incidents, b.Incidents) ||
		!bytes.Equal(a.Proxmox, b.Proxmox) ||
		!bytes.Equal(a.Storage, b.Storage) ||
		!bytes.Equal(a.Agent, b.Agent) ||
		!bytes.Equal(a.Docker, b.Docker) ||
		!bytes.Equal(a.PBS, b.PBS) ||
		!bytes.Equal(a.PMG, b.PMG) ||
		!bytes.Equal(a.Kubernetes, b.Kubernetes) ||
		!bytes.Equal(a.PhysicalDisk, b.PhysicalDisk) ||
		!bytes.Equal(a.Ceph, b.Ceph) ||
		!bytes.Equal(a.TrueNAS, b.TrueNAS) ||
		!bytes.Equal(a.VMware, b.VMware) ||
		!bytes.Equal(a.Availability, b.Availability) ||
		!bytes.Equal(a.AvailabilityChecks, b.AvailabilityChecks) ||
		!bytes.Equal(a.VirtualMachine, b.VirtualMachine) ||
		!bytes.Equal(a.PlatformData, b.PlatformData) {
		return false
	}
	return true
}
func sameStringSliceWithNil(a, b []string) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}

func equalFloatPtr(a, b *float64) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalInt64Ptr(a, b *int64) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func resourceMetricEqual(a, b *models.ResourceMetricFrontend) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.Current != b.Current ||
		!equalInt64Ptr(a.Total, b.Total) ||
		!equalInt64Ptr(a.Used, b.Used) ||
		!equalInt64Ptr(a.Free, b.Free) {
		return false
	}
	if a.Observation.State != b.Observation.State || a.Observation.Source != b.Observation.Source {
		return false
	}
	return (a.Observation.ObservedAt.IsZero() && b.Observation.ObservedAt.IsZero()) ||
		(a.Observation.ObservedAt.UnixNano() == b.Observation.ObservedAt.UnixNano() &&
			a.Observation.ObservedAt.Location() == b.Observation.ObservedAt.Location())
}

func resourceNetworkEqual(a, b *models.ResourceNetworkFrontend) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func resourceDiskIOEqual(a, b *models.ResourceDiskIOFrontend) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return equalInt64Ptr(a.ReadRate, b.ReadRate) &&
		equalInt64Ptr(a.WriteRate, b.WriteRate) &&
		a.ReadObservedAt == b.ReadObservedAt &&
		a.WriteObservedAt == b.WriteObservedAt
}

func resourceIdentityEqual(a, b *models.ResourceIdentityFrontend) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Hostname == b.Hostname &&
		a.MachineID == b.MachineID &&
		sameStringSliceWithNil(a.IPs, b.IPs)
}

func appendStructPtrDiff[T any](
	buf *bytes.Buffer,
	writeKey func(string),
	name string,
	prev, curr *T,
	equal func(a, b *T) bool,
) error {
	if equal(prev, curr) {
		return nil
	}
	if curr == nil {
		writeKey(name)
		buf.WriteString("null")
		return nil
	}
	currEncoded, err := json.Marshal(curr)
	if err != nil {
		return err
	}
	if prev == nil {
		writeKey(name)
		buf.Write(currEncoded)
		return nil
	}
	prevEncoded, err := json.Marshal(prev)
	if err != nil {
		return err
	}
	patch, changed, err := diffRawJSONMergeValue(prevEncoded, currEncoded, false)
	if err != nil {
		return err
	}
	if changed {
		writeKey(name)
		buf.Write(patch)
	}
	return nil
}

func appendJSONString(buf *bytes.Buffer, s string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			encoded, _ := json.Marshal(s)
			buf.Write(encoded)
			return
		}
	}
	buf.WriteByte('"')
	buf.WriteString(s)
	buf.WriteByte('"')
}

func appendStringSlice(buf *bytes.Buffer, items []string) {
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		appendJSONString(buf, item)
	}
	buf.WriteByte(']')
}

func appendSortedLabelKV(buf *bytes.Buffer, items []frontendLabelKV) {
	buf.WriteByte('{')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		appendJSONString(buf, item.key)
		buf.WriteByte(':')
		appendJSONString(buf, item.value)
	}
	buf.WriteByte('}')
}

func appendSortedLabelKVPatch(buf *bytes.Buffer, prev, curr []frontendLabelKV) {
	buf.WriteByte('{')
	first := true
	writeEntry := func(key, val string, exists bool) {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		appendJSONString(buf, key)
		buf.WriteByte(':')
		if exists {
			appendJSONString(buf, val)
		} else {
			buf.WriteString("null")
		}
	}
	i, j := 0, 0
	for i < len(prev) && j < len(curr) {
		pk, ck := prev[i].key, curr[j].key
		if pk < ck {
			writeEntry(pk, "", false)
			i++
		} else if ck < pk {
			writeEntry(ck, curr[j].value, true)
			j++
		} else {
			if prev[i].value != curr[j].value {
				writeEntry(ck, curr[j].value, true)
			}
			i++
			j++
		}
	}
	for ; i < len(prev); i++ {
		writeEntry(prev[i].key, "", false)
	}
	for ; j < len(curr); j++ {
		writeEntry(curr[j].key, curr[j].value, true)
	}
	buf.WriteByte('}')
}
