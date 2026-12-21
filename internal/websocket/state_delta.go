package websocket

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

const resourceDeltaField = "resourceDelta"
const infrastructureField = "connectedInfrastructure"
const infrastructureDeltaField = "connectedInfrastructureDelta"
const activeAlertsField = "activeAlerts"
const activeAlertsDeltaField = "activeAlertsDelta"

// Keyed delta fields are id-keyed arrays that travel as per-item merge
// patches once a client baseline exists, instead of re-shipping the whole
// array on every broadcast. When a payload cannot be keyed (an entry without
// an id), it stays in fields and diffs whole, so the keyed path can never
// corrupt the projection.
var keyedDeltaFields = []struct {
	field      string
	deltaField string
}{
	{infrastructureField, infrastructureDeltaField},
	{activeAlertsField, activeAlertsDeltaField},
}

type keyedFieldSnapshot struct {
	entries map[string]json.RawMessage
	order   []string
	raw     json.RawMessage
}

type clientStateSnapshot struct {
	fields              map[string]json.RawMessage
	resources           map[string]json.RawMessage
	frontendIndex       map[string]int32
	frontendBacking     []models.ResourceFrontend
	frontendLabelSlab   []frontendLabelKV
	frontendLabelRanges []frontendLabelRange
	resourceOrder       []string
	// Keyed snapshots by field name; a field is present only when every
	// entry keyed by id.
	keyed map[string]*keyedFieldSnapshot
}

type resourceDeltaPayload struct {
	Upserts []json.RawMessage `json:"upserts,omitempty"`
	Removed []string          `json:"removed,omitempty"`
	Order   []string          `json:"order,omitempty"`
}

func extractKeyedEntries(
	encoded json.RawMessage,
	field string,
) (map[string]json.RawMessage, []string, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(encoded, &entries); err != nil {
		return nil, nil, fmt.Errorf("decode state %s: %w", field, err)
	}
	// Decode all identities in one pass rather than allocating a decoder and
	// throwaway struct for every entry. Keys must come from the encoded entries,
	// not hints from the source value: checking one hinted ID cannot establish
	// the identity of the rest, especially if a marshaler changes their order.
	identities := make([]struct {
		ID string `json:"id"`
	}, len(entries))
	if err := json.Unmarshal(encoded, &identities); err != nil {
		return nil, nil, fmt.Errorf("decode state %s identity: %w", field, err)
	}

	byID := make(map[string]json.RawMessage, len(entries))
	order := make([]string, 0, len(entries))
	for i, entry := range entries {
		id := identities[i].ID
		if id == "" {
			return nil, nil, fmt.Errorf("state %s entry is missing id", field)
		}
		if _, exists := byID[id]; exists {
			return nil, nil, fmt.Errorf("state %s id %q is duplicated", field, id)
		}
		// RawMessage.UnmarshalJSON already copied each entry into its own buffer.
		// Retaining that buffer is safe; copying it a second time is redundant.
		byID[id] = entry
		order = append(order, id)
	}
	return byID, order, nil
}

func buildClientStateSnapshot(state interface{}) (*clientStateSnapshot, error) {
	// Unknown shapes and custom marshalers retain the generic wire-authoritative
	// path. Only the concrete frontend projection can avoid the whole resources
	// array's encode/decode/copy round trip.
	if _, custom := state.(json.Marshaler); !custom {
		switch frontend := state.(type) {
		case models.StateFrontend:
			return buildFrontendStateSnapshot(frontend)
		case *models.StateFrontend:
			if frontend != nil {
				return buildFrontendStateSnapshot(*frontend)
			}
		}
	}
	return buildGenericClientStateSnapshot(state)
}

const (
	maxSnapshotScratchBytes   = 4 << 20
	maxSnapshotScratchEntries = 16384
)

type frontendSnapshotScratch struct {
	buf  bytes.Buffer
	enc  *json.Encoder
	ends []int
}

var frontendSnapshotScratchPool = sync.Pool{
	New: func() any {
		s := &frontendSnapshotScratch{}
		s.enc = json.NewEncoder(&s.buf)
		return s
	},
}

func buildFrontendStateSnapshot(state models.StateFrontend) (*clientStateSnapshot, error) {
	resources := state.Resources
	// Encode the rest through the existing generic path so future top-level
	// fields, omitempty, nil/empty arrays and keyed-field fallback stay identical.
	// This is a local value copy; no source slices/maps are modified or cached.
	state.Resources = nil
	snapshot, err := buildGenericClientStateSnapshot(state)
	if err != nil {
		return nil, err
	}
	snapshot.resources = make(map[string]json.RawMessage, len(resources))
	snapshot.resourceOrder = make([]string, 0, len(resources))
	if len(resources) == 0 {
		return snapshot, nil
	}

	scratch := frontendSnapshotScratchPool.Get().(*frontendSnapshotScratch)
	scratch.buf.Reset()
	scratch.ends = scratch.ends[:0]

	for i := range resources {
		id := resources[i].ID
		if id == "" {
			return nil, fmt.Errorf("state resource entry is missing id")
		}
		if _, exists := snapshot.resources[id]; exists {
			return nil, fmt.Errorf("state resource id %q is duplicated", id)
		}
		// models.ResourceFrontend is a concrete struct whose json:"id" field is
		// read directly, avoiding an extra json.Unmarshal per row. Encode all rows
		// into a pooled scratch buffer and copy out one exact-sized slab at the end.
		prevLen := scratch.buf.Len()
		if err := scratch.enc.Encode(&resources[i]); err != nil {
			return nil, fmt.Errorf("marshal state resource: %w", err)
		}
		if n := scratch.buf.Len(); n > prevLen && scratch.buf.Bytes()[n-1] == '\n' {
			scratch.buf.Truncate(n - 1)
		}
		snapshot.resources[id] = nil
		snapshot.resourceOrder = append(snapshot.resourceOrder, id)
		scratch.ends = append(scratch.ends, scratch.buf.Len())
	}

	raw := make([]byte, scratch.buf.Len())
	copy(raw, scratch.buf.Bytes())
	prev := 0
	for i, end := range scratch.ends {
		snapshot.resources[snapshot.resourceOrder[i]] = raw[prev:end:end]
		prev = end
	}

	if scratch.buf.Cap() <= maxSnapshotScratchBytes && cap(scratch.ends) <= maxSnapshotScratchEntries {
		scratch.buf.Reset()
		scratch.ends = scratch.ends[:0]
		frontendSnapshotScratchPool.Put(scratch)
	}
	return snapshot, nil
}

func buildGenericClientStateSnapshot(state interface{}) (*clientStateSnapshot, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("marshal state snapshot: %w", err)
	}

	fields := make(map[string]json.RawMessage)
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return nil, fmt.Errorf("decode state snapshot: %w", err)
	}

	resources := make(map[string]json.RawMessage)
	resourceOrder := make([]string, 0)
	if encodedResources, ok := fields["resources"]; ok {
		resources, resourceOrder, err = extractKeyedEntries(encodedResources, "resource")
		if err != nil {
			return nil, err
		}
		delete(fields, "resources")
	}

	snapshot := &clientStateSnapshot{
		fields:        fields,
		resources:     resources,
		resourceOrder: resourceOrder,
		keyed:         make(map[string]*keyedFieldSnapshot),
	}

	for _, keyedField := range keyedDeltaFields {
		encodedField, ok := fields[keyedField.field]
		if !ok {
			continue
		}
		entries, order, keyErr := extractKeyedEntries(encodedField, keyedField.field)
		if keyErr != nil {
			continue
		}
		snapshot.keyed[keyedField.field] = &keyedFieldSnapshot{
			entries: entries,
			order:   order,
			raw:     encodedField,
		}
		delete(fields, keyedField.field)
	}

	return snapshot, nil
}

func buildKeyedArrayDelta(
	previousEntries, currentEntries map[string]json.RawMessage,
	previousOrder, currentOrder []string,
	label string,
) (resourceDeltaPayload, error) {
	payload := resourceDeltaPayload{}
	for _, id := range currentOrder {
		currentEntry := currentEntries[id]
		previousEntry, exists := previousEntries[id]
		if !exists {
			payload.Upserts = append(payload.Upserts, currentEntry)
			continue
		}
		if bytes.Equal(previousEntry, currentEntry) {
			continue
		}
		patch, err := createJSONMergePatch(previousEntry, currentEntry)
		if err != nil {
			return resourceDeltaPayload{}, fmt.Errorf("build %s %q patch: %w", label, id, err)
		}
		payload.Upserts = append(payload.Upserts, patch)
	}
	for id := range previousEntries {
		if _, exists := currentEntries[id]; !exists {
			payload.Removed = append(payload.Removed, id)
		}
	}
	sort.Strings(payload.Removed)
	if !slices.Equal(previousOrder, currentOrder) {
		payload.Order = append([]string(nil), currentOrder...)
	}
	return payload, nil
}

func (p resourceDeltaPayload) isEmpty() bool {
	return len(p.Upserts) == 0 && len(p.Removed) == 0 && len(p.Order) == 0
}

func buildClientStateDelta(previous, current *clientStateSnapshot) (map[string]interface{}, error) {
	if previous == nil || current == nil {
		return nil, fmt.Errorf("state delta requires previous and current snapshots")
	}

	delta := make(map[string]interface{})
	for key, currentValue := range current.fields {
		if previousValue, ok := previous.fields[key]; !ok || !bytes.Equal(previousValue, currentValue) {
			delta[key] = currentValue
		}
	}
	for key := range previous.fields {
		if _, ok := current.fields[key]; !ok {
			delta[key] = nil
		}
	}

	var resourceDelta resourceDeltaPayload
	var err error
	if previous.frontendIndex != nil && current.frontendIndex != nil {
		resourceDelta, err = buildFrontendResourceArrayDelta(previous, current)
	} else {
		prevRaw, errPrev := previous.ensureRawResources()
		if errPrev != nil {
			return nil, errPrev
		}
		currRaw, errCurr := current.ensureRawResources()
		if errCurr != nil {
			return nil, errCurr
		}
		resourceDelta, err = buildKeyedArrayDelta(
			prevRaw,
			currRaw,
			previous.resourceOrder,
			current.resourceOrder,
			"resource",
		)
	}
	if err != nil {
		return nil, err
	}
	if !resourceDelta.isEmpty() {
		delta[resourceDeltaField] = resourceDelta
	}

	for _, keyedField := range keyedDeltaFields {
		previousSnapshot := previous.keyed[keyedField.field]
		currentSnapshot := current.keyed[keyedField.field]
		switch {
		case previousSnapshot != nil && currentSnapshot != nil:
			keyedDelta, err := buildKeyedArrayDelta(
				previousSnapshot.entries,
				currentSnapshot.entries,
				previousSnapshot.order,
				currentSnapshot.order,
				keyedField.field,
			)
			if err != nil {
				return nil, err
			}
			if !keyedDelta.isEmpty() {
				delta[keyedField.deltaField] = keyedDelta
			}
		case currentSnapshot != nil:
			// The previous snapshot carried the array as a plain field (or
			// not at all): fall back to shipping the full array once so the
			// client re-adopts a clean baseline.
			if previousRaw, ok := previous.fields[keyedField.field]; !ok ||
				!bytes.Equal(previousRaw, currentSnapshot.raw) {
				delta[keyedField.field] = currentSnapshot.raw
			}
		case previousSnapshot != nil:
			// The array left the keyed path. If the current snapshot still
			// carries it as a plain field, the fields loop above already
			// shipped it whole; if it vanished entirely, clear it like any
			// removed field.
			if _, ok := current.fields[keyedField.field]; !ok {
				delta[keyedField.field] = nil
			}
		}
	}

	return delta, nil
}

// Work on encoded object fields first. Most dashboard changes are a heartbeat
// or one metric beside a large unchanged metadata object; decoding all nested
// values just to discover equality costs far more than comparing owned bytes.
// Non-identical leaves still use the exact-number semantic comparison below.
func createJSONMergePatch(previous, current json.RawMessage) (json.RawMessage, error) {
	// Even equal inputs must be valid single JSON values. Snapshot producers
	// validate their encodings, but this helper also has standalone callers.
	if !json.Valid(previous) || !json.Valid(current) {
		return nil, fmt.Errorf("invalid JSON merge value")
	}
	patch, changed, err := diffRawJSONMergeValue(previous, current, true)
	if err != nil {
		return nil, err
	}
	if !changed {
		return json.RawMessage(`{}`), nil
	}
	return patch, nil
}

func rawJSONObject(value json.RawMessage) bool {
	trimmed := bytes.TrimSpace(value)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// Inputs here are validated by createJSONMergePatch. Raw equality is only a
// fast positive match, never a content hash, source-ID hint or freshness test.
func diffRawJSONMergeValue(previous, current json.RawMessage, anchorIdentity bool) (json.RawMessage, bool, error) {
	if bytes.Equal(previous, current) {
		return nil, false, nil
	}
	if !rawJSONObject(previous) || !rawJSONObject(current) {
		before, err := decodeJSONMergeValue(previous)
		if err != nil {
			return nil, false, err
		}
		after, err := decodeJSONMergeValue(current)
		if err != nil {
			return nil, false, err
		}
		patch, changed := diffJSONMergeValue(before, after)
		if !changed {
			return nil, false, nil
		}
		if anchorIdentity {
			if object, ok := patch.(map[string]interface{}); ok {
				if currentObject, ok := after.(map[string]interface{}); ok {
					if id, exists := currentObject["id"]; exists {
						object["id"] = id
					}
				}
			}
		}
		encoded, err := json.Marshal(patch)
		return encoded, true, err
	}
	var before, after map[string]json.RawMessage
	if err := json.Unmarshal(previous, &before); err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(current, &after); err != nil {
		return nil, false, err
	}
	patch := make(map[string]json.RawMessage)
	for key := range before {
		if _, exists := after[key]; !exists {
			patch[key] = json.RawMessage(`null`)
		}
	}
	for key, value := range after {
		old, exists := before[key]
		if !exists {
			// Preserve the old decoder/encoder semantics for additions too:
			// duplicate keys and invalid Unicode escapes are normalised, not
			// copied as a new browser-visible representation.
			decoded, err := decodeJSONMergeValue(value)
			if err != nil {
				return nil, false, err
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				return nil, false, err
			}
			patch[key] = encoded
			continue
		}
		nested, changed, err := diffRawJSONMergeValue(old, value, false)
		if err != nil {
			return nil, false, err
		}
		if changed {
			patch[key] = nested
		}
	}
	if len(patch) == 0 {
		return nil, false, nil
	}
	// Preserve the existing identity anchor without decoding current twice.
	if anchorIdentity {
		if id, ok := after["id"]; ok {
			decoded, err := decodeJSONMergeValue(id)
			if err != nil {
				return nil, false, err
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				return nil, false, err
			}
			patch["id"] = encoded
		}
	}
	encoded, err := json.Marshal(patch)
	return encoded, true, err
}

// A delta must preserve the authoritative encoded counters, not round them
// through float64. Otherwise adjacent int64/uint64 readings above 2^53 can
// compare equal, and a changed nested value/array can be sent with altered
// numbers. Keep number tokens exact while retaining the existing merge rules.
func decodeJSONMergeValue(encoded json.RawMessage) (interface{}, error) {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var value interface{}
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	// Decode accepts a stream by default. Preserve Unmarshal's one-value
	// contract, including rejection of a valid prefix followed by more JSON.
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("multiple JSON merge values")
		}
		return nil, err
	}
	return value, nil
}

func diffJSONMergeValue(previous, current interface{}) (interface{}, bool) {
	if reflect.DeepEqual(previous, current) {
		return nil, false
	}

	previousObject, previousIsObject := previous.(map[string]interface{})
	currentObject, currentIsObject := current.(map[string]interface{})
	if !previousIsObject || !currentIsObject {
		return current, true
	}

	patch := make(map[string]interface{})
	for key := range previousObject {
		if _, exists := currentObject[key]; !exists {
			patch[key] = nil
		}
	}
	for key, currentValue := range currentObject {
		previousValue, exists := previousObject[key]
		if !exists {
			patch[key] = currentValue
			continue
		}
		if nestedPatch, changed := diffJSONMergeValue(previousValue, currentValue); changed {
			patch[key] = nestedPatch
		}
	}
	return patch, len(patch) > 0
}
