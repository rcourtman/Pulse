package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// Server-recorded daily markers for completed external live reads of
	// GET /api/agent/topology. Stored in their own file so a rollback to a
	// schema v24 release (whose browser tally writer drops unknown keys in
	// infrastructure_map_activity_tally.json) cannot erase v26 history.
	InfrastructureMapActivityTopologyRead       = "topology_read"
	InfrastructureMapActivityTopologyCLI        = "topology_cli"
	InfrastructureMapActivityTopologyMCP        = "topology_mcp"
	InfrastructureMapActivityTopologyAnonymized = "topology_anonymized"

	infrastructureMapTopologyTallyFileName    = "infrastructure_map_topology_tally.json"
	infrastructureMapTopologyDegradedFileName = "infrastructure_map_topology_tally.degraded.json"
	infrastructureMapTopologyTallyVersion     = 1
	infrastructureMapTopologyRetentionDays    = 31
)

const (
	topologyTallyBitRead uint8 = 1 << iota
	topologyTallyBitCLI
	topologyTallyBitMCP
	topologyTallyBitAnonymized
)

const topologyTallyAllBitsMask uint8 = topologyTallyBitRead | topologyTallyBitCLI | topologyTallyBitMCP | topologyTallyBitAnonymized

var infrastructureMapTopologyActivities = map[string]struct{}{
	InfrastructureMapActivityTopologyRead:       {},
	InfrastructureMapActivityTopologyCLI:        {},
	InfrastructureMapActivityTopologyMCP:        {},
	InfrastructureMapActivityTopologyAnonymized: {},
}

// IsInfrastructureMapTopologyActivity reports whether activity is one of the
// closed server-recorded topology read-day milestones.
func IsInfrastructureMapTopologyActivity(activity string) bool {
	_, ok := infrastructureMapTopologyActivities[activity]
	return ok
}

// InfrastructureMapTopologyTallyData stores only UTC-day presence markers for
// the four closed topology read milestones. No resource, node, edge, hostname,
// address, filter, or token enters this file.
type InfrastructureMapTopologyTallyData struct {
	Version      int                       `json:"version"`
	LastSaved    time.Time                 `json:"last_saved"`
	PrunedBefore string                    `json:"pruned_before,omitempty"`
	Daily        map[string]map[string]int `json:"daily"`
}

type topologyDegradedFileData struct {
	Version        int              `json:"version"`
	FailedDays     map[string]uint8 `json:"failed_days"`
	HistoryLostDay string           `json:"history_lost_day,omitempty"`
	PrunedBefore   string           `json:"pruned_before,omitempty"`
	TallyMissing   bool             `json:"tally_missing,omitempty"`
}

type topologyDegradedState struct {
	failedDays     map[string]uint8
	historyLostDay string
	prunedBefore   string
	tallyMissing   bool
	filePresent    bool
}

func isValidTopologyDayKey(day string) bool {
	if len(day) != len("2006-01-02") {
		return false
	}
	parsed, err := time.Parse("2006-01-02", day)
	return err == nil && parsed.Format("2006-01-02") == day
}

func topologyDayKey(at time.Time) string {
	return at.UTC().Format("2006-01-02")
}

func maxTopologyDay(a, b string) string {
	if !isValidTopologyDayKey(a) {
		if isValidTopologyDayKey(b) {
			return b
		}
		return ""
	}
	if !isValidTopologyDayKey(b) {
		return a
	}
	if b > a {
		return b
	}
	return a
}

// ActiveDaySetInWindow returns the distinct valid UTC days (YYYY-MM-DD) within
// the inclusive windowDays calendar window ending on now's UTC day on which
// activity had a positive marker.
func (data *InfrastructureMapTopologyTallyData) ActiveDaySetInWindow(activity string, now time.Time, windowDays int) map[string]struct{} {
	if data == nil || windowDays <= 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	endDay := topologyDayKey(nowUTC)
	startDay := topologyDayKey(nowUTC.AddDate(0, 0, -(windowDays - 1)))
	days := make(map[string]struct{})
	for day, count := range data.Daily[activity] {
		if count <= 0 || !isValidTopologyDayKey(day) {
			continue
		}
		if day >= startDay && day <= endDay {
			days[day] = struct{}{}
		}
	}
	return days
}

func pruneInfrastructureMapTopologyTally(data *InfrastructureMapTopologyTallyData, now time.Time) bool {
	cutoff := topologyDayKey(now.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	if data.Daily == nil {
		data.Daily = make(map[string]map[string]int, len(infrastructureMapTopologyActivities))
		return false
	}
	prunedValidDay := false
	for activity, daily := range data.Daily {
		if !IsInfrastructureMapTopologyActivity(activity) {
			delete(data.Daily, activity)
			continue
		}
		for day := range daily {
			if !isValidTopologyDayKey(day) {
				delete(daily, day)
				continue
			}
			if day < cutoff {
				delete(daily, day)
				prunedValidDay = true
			}
		}
	}
	if prunedValidDay {
		data.PrunedBefore = maxTopologyDay(data.PrunedBefore, cutoff)
	}
	return prunedValidDay
}

func (c *ConfigPersistence) infrastructureMapTopologyTallyPath() string {
	return filepath.Join(c.configDir, infrastructureMapTopologyTallyFileName)
}

func (c *ConfigPersistence) infrastructureMapTopologyDegradedPath() string {
	return filepath.Join(c.configDir, infrastructureMapTopologyDegradedFileName)
}

// decodeStrictJSONObject parses a single JSON object while rejecting duplicate
// keys, non-objects (null, arrays, scalars), and trailing tokens.
func decodeStrictJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("JSON input is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("expected JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("expected string object key")
		}
		if _, dup := fields[key]; dup {
			return nil, fmt.Errorf("duplicate JSON key %q", key)
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		fields[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, errors.New("expected closing object brace")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing JSON content")
	}
	return fields, nil
}

func decodeStrictTopologyInt(raw json.RawMessage) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, errors.New("expected integer, got null")
	}
	var val int
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&val); err != nil {
		return 0, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return 0, errors.New("unexpected trailing tokens in integer")
	}
	return val, nil
}

func decodeStrictTopologyString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New("expected string, got null")
	}
	var val string
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&val); err != nil {
		return "", err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "", errors.New("unexpected trailing tokens in string")
	}
	return val, nil
}

func decodeStrictTopologyBool(raw json.RawMessage) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, errors.New("expected bool, got null")
	}
	var val bool
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&val); err != nil {
		return false, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false, errors.New("unexpected trailing tokens in bool")
	}
	return val, nil
}

// decodeInfrastructureMapTopologyTally validates the exact v1 envelope and
// nested maps strictly (including duplicate-key rejection at every depth)
// before any normalization so structurally corrupt files are rejected and
// preserved untouched on disk.
func decodeInfrastructureMapTopologyTally(raw []byte) (*InfrastructureMapTopologyTallyData, error) {
	top, err := decodeStrictJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode infrastructure map topology tally: %w", err)
	}
	for key := range top {
		if key != "version" && key != "last_saved" && key != "pruned_before" && key != "daily" {
			return nil, fmt.Errorf("decode infrastructure map topology tally: unexpected field %q", key)
		}
	}
	rawVersion, ok := top["version"]
	if !ok {
		return nil, errors.New("decode infrastructure map topology tally: missing version")
	}
	version, err := decodeStrictTopologyInt(rawVersion)
	if err != nil {
		return nil, fmt.Errorf("decode infrastructure map topology tally: invalid version: %w", err)
	}
	if version != infrastructureMapTopologyTallyVersion {
		return nil, fmt.Errorf("decode infrastructure map topology tally: unsupported version %d", version)
	}

	var lastSaved time.Time
	if rawLastSaved, ok := top["last_saved"]; ok {
		trimmedTS := bytes.TrimSpace(rawLastSaved)
		if len(trimmedTS) == 0 || bytes.Equal(trimmedTS, []byte("null")) {
			return nil, errors.New("decode infrastructure map topology tally: last_saved must not be null")
		}
		if err := json.Unmarshal(trimmedTS, &lastSaved); err != nil {
			return nil, fmt.Errorf("decode infrastructure map topology tally: invalid last_saved: %w", err)
		}
	}

	var prunedBefore string
	if rawPrunedBefore, ok := top["pruned_before"]; ok {
		parsedPrunedBefore, err := decodeStrictTopologyString(rawPrunedBefore)
		if err != nil || !isValidTopologyDayKey(parsedPrunedBefore) {
			return nil, errors.New("decode infrastructure map topology tally: invalid pruned_before")
		}
		prunedBefore = parsedPrunedBefore
	}

	rawDaily, ok := top["daily"]
	if !ok {
		return nil, errors.New("decode infrastructure map topology tally: missing daily object")
	}
	rawActivities, err := decodeStrictJSONObject(rawDaily)
	if err != nil {
		return nil, fmt.Errorf("decode infrastructure map topology tally: daily: %w", err)
	}

	daily := make(map[string]map[string]int, len(rawActivities))
	for activity, rawDayMap := range rawActivities {
		if !IsInfrastructureMapTopologyActivity(activity) {
			return nil, fmt.Errorf("decode infrastructure map topology tally: unknown activity %q", activity)
		}
		rawDays, err := decodeStrictJSONObject(rawDayMap)
		if err != nil {
			return nil, fmt.Errorf("decode infrastructure map topology tally: activity %q: %w", activity, err)
		}
		parsedDays := make(map[string]int, len(rawDays))
		for day, rawCount := range rawDays {
			if !isValidTopologyDayKey(day) {
				return nil, fmt.Errorf("decode infrastructure map topology tally: invalid day key %q", day)
			}
			count, err := decodeStrictTopologyInt(rawCount)
			if err != nil || count <= 0 {
				return nil, fmt.Errorf("decode infrastructure map topology tally: invalid count for %q/%q", activity, day)
			}
			parsedDays[day] = count
		}
		daily[activity] = parsedDays
	}

	return &InfrastructureMapTopologyTallyData{
		Version:      version,
		LastSaved:    lastSaved,
		PrunedBefore: prunedBefore,
		Daily:        daily,
	}, nil
}

func maxValidDayInTopologyTally(data *InfrastructureMapTopologyTallyData) string {
	if data == nil {
		return ""
	}
	maxDay := ""
	if !data.LastSaved.IsZero() {
		maxDay = maxTopologyDay(maxDay, topologyDayKey(data.LastSaved))
	}
	for _, days := range data.Daily {
		for day, count := range days {
			if count > 0 && isValidTopologyDayKey(day) {
				maxDay = maxTopologyDay(maxDay, day)
			}
		}
	}
	return maxDay
}

func topologyDayMaskInData(data *InfrastructureMapTopologyTallyData, day string) uint8 {
	if data == nil || data.Daily == nil {
		return 0
	}
	var mask uint8
	if data.Daily[InfrastructureMapActivityTopologyRead][day] > 0 {
		mask |= topologyTallyBitRead
	}
	if data.Daily[InfrastructureMapActivityTopologyCLI][day] > 0 {
		mask |= topologyTallyBitCLI
	}
	if data.Daily[InfrastructureMapActivityTopologyMCP][day] > 0 {
		mask |= topologyTallyBitMCP
	}
	if data.Daily[InfrastructureMapActivityTopologyAnonymized][day] > 0 {
		mask |= topologyTallyBitAnonymized
	}
	return mask
}

func (c *ConfigPersistence) topologyHW() *topologyDirHighWaterState {
	if c == nil {
		return &topologyDirHighWaterState{}
	}
	if _, isDefault := c.fs.(defaultFileSystem); isDefault && !c.tenantScoped && c.configDir != "" {
		if st := getRootConsentDirState(c.configDir); st != nil {
			return &st.topologyHW
		}
	}
	return &c.localTopologyHW
}

func (c *ConfigPersistence) getTopologyTallyMissing() bool {
	hw := c.topologyHW()
	hw.mu.Lock()
	v := hw.tallyMissing
	hw.mu.Unlock()
	return v
}

func (c *ConfigPersistence) getTopologyMissingClearedInMemory() bool {
	hw := c.topologyHW()
	hw.mu.Lock()
	v := hw.missingClearedInMemory
	hw.mu.Unlock()
	return v
}

func (c *ConfigPersistence) setTopologyTallyMissing(v bool) {
	hw := c.topologyHW()
	hw.mu.Lock()
	hw.tallyMissing = v
	hw.mu.Unlock()
}

func (c *ConfigPersistence) setTopologyMissingClearedInMemory(v bool) {
	hw := c.topologyHW()
	hw.mu.Lock()
	hw.missingClearedInMemory = v
	hw.mu.Unlock()
}

func (c *ConfigPersistence) noteTopologyHighWaterDay(data *InfrastructureMapTopologyTallyData) {
	if data == nil {
		return
	}
	high := maxValidDayInTopologyTally(data)
	pruned := ""
	if isValidTopologyDayKey(data.PrunedBefore) {
		pruned = data.PrunedBefore
	}
	dayMasks := make(map[string]uint8)
	for activity, days := range data.Daily {
		var bit uint8
		switch activity {
		case InfrastructureMapActivityTopologyRead:
			bit = topologyTallyBitRead
		case InfrastructureMapActivityTopologyCLI:
			bit = topologyTallyBitCLI
		case InfrastructureMapActivityTopologyMCP:
			bit = topologyTallyBitMCP
		case InfrastructureMapActivityTopologyAnonymized:
			bit = topologyTallyBitAnonymized
		}
		if bit == 0 {
			continue
		}
		for day, count := range days {
			if count > 0 && isValidTopologyDayKey(day) {
				dayMasks[day] |= bit
			}
		}
	}
	if high == "" && pruned == "" && len(dayMasks) == 0 {
		return
	}
	hw := c.topologyHW()
	hw.mu.Lock()
	if high != "" {
		hw.highWaterDay = maxTopologyDay(hw.highWaterDay, high)
	}
	if pruned != "" {
		hw.knownPrunedBefore = maxTopologyDay(hw.knownPrunedBefore, pruned)
	}
	if len(dayMasks) > 0 {
		if hw.observedDays == nil {
			hw.observedDays = make(map[string]uint8, len(dayMasks))
		}
		for d, m := range dayMasks {
			if hw.knownPrunedBefore != "" && d < hw.knownPrunedBefore {
				continue
			}
			hw.observedDays[d] |= m
		}
	}
	if hw.knownPrunedBefore != "" {
		for d := range hw.observedDays {
			if d < hw.knownPrunedBefore {
				delete(hw.observedDays, d)
			}
		}
	}
	hw.mu.Unlock()
}

// detectTopologyRegression checks whether a decoded tally file has regressed
// below the process's previously observed high-water day, pruning boundary, or
// in-window per-day activity bitmasks (e.g. an atomic restore of an older or
// earlier-same-day snapshot). It returns the latest actually-lost day (never
// advancing to today on repeated heartbeats) and any regressed pruned_before.
// BeginTopologyPendingWrite marks an in-flight async topology marker write for
// now's UTC day in memory (no disk I/O) so concurrent snapshots fail closed
// (available=false) until the write completes.
func (c *ConfigPersistence) BeginTopologyPendingWrite(now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	day := topologyDayKey(now.UTC())
	c.topologyHighWaterMu.Lock()
	if c.topologyPendingWriteDays == nil {
		c.topologyPendingWriteDays = make(map[string]int)
	}
	c.topologyPendingWriteDays[day]++
	c.topologyHighWaterMu.Unlock()
}

// EndTopologyPendingWrite clears one in-flight async topology marker write for
// now's UTC day in memory (no disk I/O).
func (c *ConfigPersistence) EndTopologyPendingWrite(now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	day := topologyDayKey(now.UTC())
	c.topologyHighWaterMu.Lock()
	if cur := c.topologyPendingWriteDays[day]; cur <= 1 {
		delete(c.topologyPendingWriteDays, day)
	} else {
		c.topologyPendingWriteDays[day] = cur - 1
	}
	c.topologyHighWaterMu.Unlock()
}

// MarkTopologyInitPending marks optional startup tally initialization as
// in-flight so snapshots fail closed immediately without blocking startup,
// and installs an init-completion barrier so background marker writers wait
// for startup init before probing a brand-new tally file.
func (c *ConfigPersistence) MarkTopologyInitPending() {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	c.topologyInitPending = true
	if c.topologyInitDone == nil {
		c.topologyInitDone = make(chan struct{})
	}
	c.topologyHighWaterMu.Unlock()
}

// CloseTopologyBackgroundAdmission prevents new background sidecar drainer
// goroutines from being spawned during graceful shutdown so WaitTopologyDrain
// cannot race with a late collector enqueue.
// SetTopologyEnvForcedEnabled records whether PULSE_TELEMETRY=true is forced
// by environment override so lock-order-safe consent confirmation inside
// topologyMu matches ResolveEffectiveTelemetryEnabled without acquiring config.Mu.
func (c *ConfigPersistence) SetTopologyEnvForcedEnabled(forcedOn bool) {
	if c == nil {
		return
	}
	if st := getRootConsentDirState(c.configDir); st != nil {
		st.envForcedEnabled.Store(forcedOn)
		return
	}
	c.topologyEnvLocalForcedEnabled.Store(forcedOn)
}

// SetTopologyEnvOverride records whether PULSE_TELEMETRY is forced on or off by
// environment override in the single authoritative directory state so clearing
// an override on reload takes effect immediately across every handle.
func (c *ConfigPersistence) SetTopologyEnvOverride(forcedOn, forcedOff bool) {
	if c == nil {
		return
	}
	if st := getRootConsentDirState(c.configDir); st != nil {
		st.envForcedEnabled.Store(forcedOn)
		st.envForcedDisabled.Store(forcedOff)
		return
	}
	c.topologyEnvLocalForcedEnabled.Store(forcedOn)
	c.topologyEnvLocalForcedDisabled.Store(forcedOff)
}

type topologyConsentConfirmResult uint8

const (
	topologyConsentConfirmed topologyConsentConfirmResult = iota
	topologyConsentDenied
	topologyConsentIndeterminate
)

type topologyFailedDayRetry struct {
	mask         uint8
	checkConsent bool
	consentGen   uint64
}

func mergeTopologyFailedDayRetry(dst map[string]topologyFailedDayRetry, day string, incoming topologyFailedDayRetry) {
	if !isValidTopologyDayKey(day) || incoming.mask == 0 {
		return
	}
	incoming.mask &= topologyTallyAllBitsMask
	existing, ok := dst[day]
	if !ok || existing.mask == 0 {
		dst[day] = incoming
		return
	}
	// Unconditional (non-consent-gated) failure wins if either entry is unconditional.
	if !existing.checkConsent || !incoming.checkConsent {
		dst[day] = topologyFailedDayRetry{
			mask:         existing.mask | incoming.mask,
			checkConsent: false,
		}
		return
	}
	if incoming.consentGen > existing.consentGen {
		dst[day] = incoming
		return
	}
	if incoming.consentGen == existing.consentGen {
		existing.mask |= incoming.mask
		dst[day] = existing
	}
}

// confirmTopologyDiskConsentAtGenLocked confirms effective telemetry consent
// at expectedConsentGen strictly inside the topology lock hierarchy
// (c.topologyMu -> c.fsMu, NEVER acquiring config.Mu or c.mu).
// Distinguishes explicit opt-out / epoch change (Denied) from transient import
// fences or disk read failures (Indeterminate) so transient errors never erase
// known loss watermarks into a false healthy zero.
func (c *ConfigPersistence) confirmTopologyDiskConsentAtGenLocked(expectedConsentGen uint64) topologyConsentConfirmResult {
	if TelemetryConsentGeneration() != expectedConsentGen {
		return topologyConsentDenied
	}
	if c.isTelemetryEnvForcedOff() {
		return topologyConsentDenied
	}
	var envForcedOn bool
	if st := getRootConsentDirState(c.configDir); st != nil {
		envForcedOn = st.envForcedEnabled.Load()
	} else {
		envForcedOn = c.topologyEnvLocalForcedEnabled.Load()
	}
	if envForcedOn {
		return topologyConsentConfirmed
	}
	if c.configDir == "" {
		return topologyConsentConfirmed
	}
	if IsDurableRootConsentImportFenceActive(c.configDir) {
		return topologyConsentIndeterminate
	}
	settings, err := c.LoadSystemSettingsForConsent()
	if err != nil {
		return topologyConsentIndeterminate
	}
	if settings != nil && settings.TelemetryEnabled != nil && !*settings.TelemetryEnabled {
		return topologyConsentDenied
	}
	if TelemetryConsentGeneration() != expectedConsentGen {
		return topologyConsentDenied
	}
	return topologyConsentConfirmed
}

func (c *ConfigPersistence) promoteTopologyRetryLocked() bool {
	moved := false
	if isValidTopologyDayKey(c.topologyRetryUncertaintyDay) || isValidTopologyDayKey(c.topologyRetryPrunedBefore) || c.topologyRetryMarkMissing || c.topologyRetryClearMissing {
		c.mergeTopologyDirtyMaintenanceConsentLocked(c.topologyRetryMaintenanceCheckConsent, c.topologyRetryMaintenanceConsentGen)
		c.topologyRetryMaintenanceCheckConsent = false
		c.topologyRetryMaintenanceConsentGen = 0
	}
	if isValidTopologyDayKey(c.topologyRetryUncertaintyDay) {
		c.topologyDirtyUncertaintyDay = maxTopologyDay(c.topologyDirtyUncertaintyDay, c.topologyRetryUncertaintyDay)
		c.topologyRetryUncertaintyDay = ""
		moved = true
	}
	if isValidTopologyDayKey(c.topologyRetryRequestLossDay) {
		if c.topologyDirtyRequestLossDay == "" || c.topologyRetryRequestLossGen > c.topologyDirtyRequestLossGen {
			c.topologyDirtyRequestLossDay = c.topologyRetryRequestLossDay
			c.topologyDirtyRequestLossGen = c.topologyRetryRequestLossGen
		} else if c.topologyRetryRequestLossGen == c.topologyDirtyRequestLossGen {
			c.topologyDirtyRequestLossDay = maxTopologyDay(c.topologyDirtyRequestLossDay, c.topologyRetryRequestLossDay)
		}
		c.topologyRetryRequestLossDay = ""
		c.topologyRetryRequestLossGen = 0
		moved = true
	}
	if isValidTopologyDayKey(c.topologyRetryPrunedBefore) {
		c.topologyDirtyPrunedBefore = maxTopologyDay(c.topologyDirtyPrunedBefore, c.topologyRetryPrunedBefore)
		c.topologyRetryPrunedBefore = ""
		moved = true
	}
	if isValidTopologyDayKey(c.topologyRetryMissingDay) {
		c.topologyDirtyMissingDay = maxTopologyDay(c.topologyDirtyMissingDay, c.topologyRetryMissingDay)
		c.topologyRetryMissingDay = ""
		moved = true
	}
	if c.topologyRetryMarkMissing {
		c.topologyDirtyMarkMissing = true
		c.topologyRetryMarkMissing = false
		moved = true
	}
	if c.topologyRetryClearMissing {
		if !c.topologyDirtyMarkMissing {
			c.topologyDirtyClearMissing = true
		}
		c.topologyRetryClearMissing = false
		moved = true
	}
	if c.topologyRetryReappearedBeforeMissing {
		c.topologyDirtyReappearedBeforeMissing = true
		c.topologyRetryReappearedBeforeMissing = false
		moved = true
	}
	if len(c.topologyRetryFailedDays) > 0 {
		if c.topologyDirtyFailedDays == nil {
			c.topologyDirtyFailedDays = make(map[string]topologyFailedDayRetry, len(c.topologyRetryFailedDays))
		}
		for d, entry := range c.topologyRetryFailedDays {
			mergeTopologyFailedDayRetry(c.topologyDirtyFailedDays, d, entry)
		}
		c.topologyRetryFailedDays = nil
		moved = true
	}
	return moved
}

func (c *ConfigPersistence) retainTopologyFailedDayRetry(day string, mask uint8) {
	c.retainTopologyFailedDayRetryWithConsentGen(day, mask, false, 0)
}

func (c *ConfigPersistence) retainTopologyFailedDayRetryWithConsentGen(day string, mask uint8, checkConsent bool, consentGen uint64) {
	if c == nil || !isValidTopologyDayKey(day) || mask == 0 {
		return
	}
	c.topologyHighWaterMu.Lock()
	if c.topologyRetryFailedDays == nil {
		c.topologyRetryFailedDays = make(map[string]topologyFailedDayRetry)
	}
	mergeTopologyFailedDayRetry(c.topologyRetryFailedDays, day, topologyFailedDayRetry{
		mask:         mask & topologyTallyAllBitsMask,
		checkConsent: checkConsent,
		consentGen:   consentGen,
	})
	c.topologyHighWaterMu.Unlock()
}

func (c *ConfigPersistence) mergeTopologyRetryMaintenanceConsentLocked(checkConsent bool, expectedConsentGen uint64) {
	hadRetryMaint := isValidTopologyDayKey(c.topologyRetryUncertaintyDay) ||
		isValidTopologyDayKey(c.topologyRetryPrunedBefore) ||
		c.topologyRetryMarkMissing ||
		c.topologyRetryClearMissing
	if !checkConsent {
		c.topologyRetryMaintenanceCheckConsent = false
		c.topologyRetryMaintenanceConsentGen = 0
	} else if !hadRetryMaint {
		c.topologyRetryMaintenanceCheckConsent = true
		c.topologyRetryMaintenanceConsentGen = expectedConsentGen
	} else if c.topologyRetryMaintenanceCheckConsent && expectedConsentGen > c.topologyRetryMaintenanceConsentGen {
		c.topologyRetryMaintenanceConsentGen = expectedConsentGen
	}
}

func (c *ConfigPersistence) mergeTopologyDirtyMaintenanceConsentLocked(checkConsent bool, expectedConsentGen uint64) {
	hadDirtyMaint := isValidTopologyDayKey(c.topologyDirtyUncertaintyDay) ||
		isValidTopologyDayKey(c.topologyDirtyPrunedBefore) ||
		c.topologyDirtyMarkMissing ||
		c.topologyDirtyClearMissing
	if !checkConsent {
		c.topologyDirtyMaintenanceCheckConsent = false
		c.topologyDirtyMaintenanceConsentGen = 0
	} else if !hadDirtyMaint {
		c.topologyDirtyMaintenanceCheckConsent = true
		c.topologyDirtyMaintenanceConsentGen = expectedConsentGen
	} else if c.topologyDirtyMaintenanceCheckConsent && expectedConsentGen > c.topologyDirtyMaintenanceConsentGen {
		c.topologyDirtyMaintenanceConsentGen = expectedConsentGen
	}
}

func (c *ConfigPersistence) retainTopologyClearMissingRetry() {
	c.retainTopologyClearMissingRetryWithConsent(false, 0)
}

func (c *ConfigPersistence) retainTopologyClearMissingRetryWithConsent(checkConsent bool, expectedConsentGen uint64) {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	c.mergeTopologyRetryMaintenanceConsentLocked(checkConsent, expectedConsentGen)
	if !c.topologyRetryMarkMissing {
		c.topologyRetryClearMissing = true
	}
	c.topologyHighWaterMu.Unlock()
}

func (c *ConfigPersistence) retainTopologyMissingRetry(day string) {
	c.retainTopologyMissingRetryWithConsent(day, false, 0)
}

func (c *ConfigPersistence) retainTopologyMissingRetryWithConsent(day string, checkConsent bool, expectedConsentGen uint64) {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	c.mergeTopologyRetryMaintenanceConsentLocked(checkConsent, expectedConsentGen)
	if isValidTopologyDayKey(day) {
		c.topologyRetryMissingDay = maxTopologyDay(c.topologyRetryMissingDay, day)
	}
	c.topologyRetryMarkMissing = true
	c.topologyRetryClearMissing = false
	c.topologyHighWaterMu.Unlock()
}

func (c *ConfigPersistence) retainTopologyRegressionRetry(lostDay, lostPruned string) {
	c.retainTopologyRegressionRetryWithConsent(lostDay, lostPruned, false, 0)
}

func (c *ConfigPersistence) retainTopologyRegressionRetryWithConsent(lostDay, lostPruned string, checkConsent bool, expectedConsentGen uint64) {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	c.mergeTopologyRetryMaintenanceConsentLocked(checkConsent, expectedConsentGen)
	if isValidTopologyDayKey(lostDay) {
		c.topologyRetryUncertaintyDay = maxTopologyDay(c.topologyRetryUncertaintyDay, lostDay)
	}
	if isValidTopologyDayKey(lostPruned) {
		c.topologyRetryPrunedBefore = maxTopologyDay(c.topologyRetryPrunedBefore, lostPruned)
	}
	c.topologyHighWaterMu.Unlock()
}

func (c *ConfigPersistence) hasTopologyRetryWork() bool {
	if c == nil || c.configDir == "" {
		return false
	}
	c.topologyHighWaterMu.Lock()
	defer c.topologyHighWaterMu.Unlock()
	return isValidTopologyDayKey(c.topologyRetryUncertaintyDay) ||
		isValidTopologyDayKey(c.topologyRetryRequestLossDay) ||
		isValidTopologyDayKey(c.topologyRetryPrunedBefore) ||
		isValidTopologyDayKey(c.topologyRetryMissingDay) ||
		c.topologyRetryMarkMissing ||
		c.topologyRetryClearMissing ||
		len(c.topologyRetryFailedDays) > 0
}

func (c *ConfigPersistence) retryTopologyDirtyLossIfNeeded(nowUTC time.Time) {
	if c == nil || c.configDir == "" {
		return
	}
	c.topologyHighWaterMu.Lock()
	if c.topologyClosed || c.topologyDirtyLossWorkerRunning {
		c.topologyHighWaterMu.Unlock()
		return
	}
	if !c.promoteTopologyRetryLocked() {
		c.topologyHighWaterMu.Unlock()
		return
	}
	c.topologyDirtyLossWorkerRunning = true
	c.topologyUncertaintyWG.Add(1)
	c.topologyHighWaterMu.Unlock()
	go c.drainTopologyDirtyLoss(nowUTC)
}

func (c *ConfigPersistence) CloseTopologyBackgroundAdmission() {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	shouldFinalDrain := false
	if !c.topologyClosed && c.configDir != "" && c.promoteTopologyRetryLocked() && !c.topologyDirtyLossWorkerRunning {
		c.topologyDirtyLossWorkerRunning = true
		c.topologyUncertaintyWG.Add(1)
		shouldFinalDrain = true
	}
	c.topologyClosed = true
	c.topologyHighWaterMu.Unlock()
	if shouldFinalDrain {
		go c.drainTopologyDirtyLoss(time.Now().UTC())
	}
}

// MarkTopologyInitDone clears the startup initialization pending flag and
// releases any background marker writers waiting for startup initialization.
func (c *ConfigPersistence) MarkTopologyInitDone() {
	if c == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	c.topologyInitPending = false
	ch := c.topologyInitDone
	c.topologyInitDone = nil
	c.topologyHighWaterMu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (c *ConfigPersistence) waitTopologyInitDone() {
	c.topologyHighWaterMu.Lock()
	ch := c.topologyInitDone
	c.topologyHighWaterMu.Unlock()
	if ch != nil {
		<-ch
	}
}

// RecordInfrastructureMapTopologyWriteFailureInMemory records a non-blocking
// in-memory degraded day (no disk I/O on the caller goroutine) when consent
// sampling times out or the bounded async topology recorder pool saturates,
// and coalesces the latest dirty loss day into one per-persistence background
// drainer so a subsequent restart (even across UTC midnight saturation) does
// not turn known missing coverage into an available=true undercount.
func (c *ConfigPersistence) RecordInfrastructureMapTopologyWriteFailureInMemory(now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	day := topologyDayKey(nowUTC)
	c.enqueueTopologyDirtyState(day, "", 0, "", "", false, false, nowUTC)
}

// RecordInfrastructureMapTopologyRequestLossWithConsentGen records a request-derived
// saturation or timeout loss day whose disk sidecar persistence is gated on
// confirming effective disk consent at expectedConsentGen in the drainer.
func (c *ConfigPersistence) RecordInfrastructureMapTopologyRequestLossWithConsentGen(now time.Time, expectedConsentGen uint64) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	day := topologyDayKey(nowUTC)
	c.enqueueTopologyDirtyState("", day, expectedConsentGen, "", "", false, false, nowUTC)
}

// recordTopologyDeletionDeferred preserves deletion-specific evidence
// (max(day, topologyHighWaterDay), topologyKnownPrunedBefore, markMissing=true)
// when a snapshot observed ENOENT but TryLock could not immediately acquire
// topologyMu.
func (c *ConfigPersistence) recordTopologyDeletionDeferred(nowUTC time.Time) {
	c.recordTopologyDeletionDeferredWithConsent(false, 0, nowUTC)
}

func (c *ConfigPersistence) recordTopologyDeletionDeferredWithConsent(checkConsent bool, expectedConsentGen uint64, nowUTC time.Time) {
	if c == nil {
		return
	}
	day := topologyDayKey(nowUTC)
	hw := c.topologyHW()
	hw.mu.Lock()
	lostDay := maxTopologyDay(day, hw.highWaterDay)
	lostPruned := hw.knownPrunedBefore
	hw.mu.Unlock()
	c.topologyHighWaterMu.Lock()
	c.topologyHighWaterMu.Unlock()
	c.enqueueTopologyDirtyStateWithMaintenanceConsent("", "", 0, lostPruned, lostDay, true, false, checkConsent, expectedConsentGen, nowUTC)
}

// recordTopologyRegressionDeferred queues restore-regression evidence when a
// snapshot detected a regressed older tally but TryLock could not acquire
// topologyMu, so a restart before the next recheck does not adopt the old tally
// as a healthy baseline.
func (c *ConfigPersistence) recordTopologyRegressionDeferred(lostDay, lostPruned string, nowUTC time.Time) {
	c.recordTopologyRegressionDeferredWithConsent(lostDay, lostPruned, false, 0, nowUTC)
}

func (c *ConfigPersistence) recordTopologyRegressionDeferredWithConsent(lostDay, lostPruned string, checkConsent bool, expectedConsentGen uint64, nowUTC time.Time) {
	if c == nil {
		return
	}
	c.enqueueTopologyDirtyStateWithMaintenanceConsent(lostDay, "", 0, lostPruned, "", false, false, checkConsent, expectedConsentGen, nowUTC)
}

// recordTopologyReappearanceDeferred queues clearing tally_missing after a
// snapshot validated a reappeared tally under TryLock contention.
func (c *ConfigPersistence) recordTopologyReappearanceDeferred(nowUTC time.Time) {
	c.recordTopologyReappearanceDeferredWithConsent(false, 0, nowUTC)
}

func (c *ConfigPersistence) recordTopologyReappearanceDeferredWithConsent(checkConsent bool, expectedConsentGen uint64, nowUTC time.Time) {
	if c == nil {
		return
	}
	c.enqueueTopologyDirtyStateWithMaintenanceConsent("", "", 0, "", "", false, true, checkConsent, expectedConsentGen, nowUTC)
}

func (c *ConfigPersistence) enqueueTopologyDirtyState(uncertaintyDay, requestLossDay string, requestLossGen uint64, prunedBefore, missingDay string, markMissing, clearMissing bool, nowUTC time.Time) {
	c.enqueueTopologyDirtyStateWithMaintenanceConsent(uncertaintyDay, requestLossDay, requestLossGen, prunedBefore, missingDay, markMissing, clearMissing, false, 0, nowUTC)
}

func (c *ConfigPersistence) enqueueTopologyDirtyStateWithMaintenanceConsent(uncertaintyDay, requestLossDay string, requestLossGen uint64, prunedBefore, missingDay string, markMissing, clearMissing, maintCheckConsent bool, maintConsentGen uint64, nowUTC time.Time) {
	c.topologyHighWaterMu.Lock()
	if isValidTopologyDayKey(uncertaintyDay) || isValidTopologyDayKey(prunedBefore) || markMissing || clearMissing {
		c.mergeTopologyDirtyMaintenanceConsentLocked(maintCheckConsent, maintConsentGen)
	}
	if isValidTopologyDayKey(uncertaintyDay) {
		c.topologyInMemoryMaxFailedDay = maxTopologyDay(c.topologyInMemoryMaxFailedDay, uncertaintyDay)
		c.topologyDirtyUncertaintyDay = maxTopologyDay(c.topologyDirtyUncertaintyDay, uncertaintyDay)
	}
	if isValidTopologyDayKey(requestLossDay) && TelemetryConsentGeneration() == requestLossGen {
		if c.topologyInMemoryRequestLossDay == "" || requestLossGen > c.topologyInMemoryRequestLossGen {
			c.topologyInMemoryRequestLossDay = requestLossDay
			c.topologyInMemoryRequestLossGen = requestLossGen
		} else if requestLossGen == c.topologyInMemoryRequestLossGen {
			c.topologyInMemoryRequestLossDay = maxTopologyDay(c.topologyInMemoryRequestLossDay, requestLossDay)
		}
		if c.topologyDirtyRequestLossDay == "" || requestLossGen > c.topologyDirtyRequestLossGen {
			c.topologyDirtyRequestLossDay = requestLossDay
			c.topologyDirtyRequestLossGen = requestLossGen
		} else if requestLossGen == c.topologyDirtyRequestLossGen {
			c.topologyDirtyRequestLossDay = maxTopologyDay(c.topologyDirtyRequestLossDay, requestLossDay)
		}
	}
	// Medium #8: Keep deferred deletion observations separate from
	// topologyInMemoryMaxFailedDay so repeated observations of a single old
	// deletion never advance history_lost_day to today after restoration.
	if isValidTopologyDayKey(missingDay) {
		c.topologyDirtyMissingDay = maxTopologyDay(c.topologyDirtyMissingDay, missingDay)
	}
	if markMissing {
		if c.topologyDirtyClearMissing {
			c.topologyDirtyReappearedBeforeMissing = true
		}
		c.topologyDirtyMarkMissing = true
		c.topologyDirtyClearMissing = false
	} else if clearMissing {
		c.topologyDirtyClearMissing = true
		c.topologyDirtyMarkMissing = false
	}
	if isValidTopologyDayKey(prunedBefore) {
		c.topologyDirtyPrunedBefore = maxTopologyDay(c.topologyDirtyPrunedBefore, prunedBefore)
	}
	shouldStart := !c.topologyClosed && !c.topologyDirtyLossWorkerRunning && c.configDir != ""
	if shouldStart {
		c.topologyDirtyLossWorkerRunning = true
		c.topologyUncertaintyWG.Add(1)
	}
	c.topologyHighWaterMu.Unlock()

	if !shouldStart {
		return
	}
	go c.drainTopologyDirtyLoss(nowUTC)
}

func (c *ConfigPersistence) drainTopologyDirtyLoss(refNow time.Time) {
	defer c.topologyUncertaintyWG.Done()
	for {
		c.topologyHighWaterMu.Lock()
		uncertaintyDay := c.topologyDirtyUncertaintyDay
		maintCheckConsent := c.topologyDirtyMaintenanceCheckConsent
		maintConsentGen := c.topologyDirtyMaintenanceConsentGen
		c.topologyDirtyMaintenanceCheckConsent = false
		c.topologyDirtyMaintenanceConsentGen = 0
		requestLossDay := c.topologyDirtyRequestLossDay
		requestLossGen := c.topologyDirtyRequestLossGen
		prunedBefore := c.topologyDirtyPrunedBefore
		missingDay := c.topologyDirtyMissingDay
		markMissing := c.topologyDirtyMarkMissing
		clearMissing := c.topologyDirtyClearMissing
		reappearedBeforeMissing := c.topologyDirtyReappearedBeforeMissing
		c.topologyDirtyUncertaintyDay = ""
		c.topologyDirtyRequestLossDay = ""
		c.topologyDirtyRequestLossGen = 0
		c.topologyDirtyPrunedBefore = ""
		dirtyFailedDays := c.topologyDirtyFailedDays
		c.topologyDirtyMissingDay = ""
		c.topologyDirtyMarkMissing = false
		c.topologyDirtyClearMissing = false
		c.topologyDirtyReappearedBeforeMissing = false
		c.topologyDirtyFailedDays = nil
		c.topologyInFlightFailedDays = dirtyFailedDays
		c.topologyInFlightMarkMissing = markMissing
		c.topologyInFlightUncertaintyDay = uncertaintyDay
		c.topologyInFlightPrunedBefore = prunedBefore
		if uncertaintyDay == "" && requestLossDay == "" && prunedBefore == "" && !markMissing && !clearMissing && len(dirtyFailedDays) == 0 {
			c.topologyInFlightMarkMissing = false
			c.topologyInFlightUncertaintyDay = ""
			c.topologyInFlightPrunedBefore = ""
			c.topologyDirtyLossWorkerRunning = false
			c.topologyHighWaterMu.Unlock()
			return
		}
		c.topologyHighWaterMu.Unlock()

		c.waitTopologyInitDone()
		if hook := loadBeforeTopologyDrainerLockHook(); hook != nil {
			hook()
		}
		c.topologyMu.Lock()
		persistNow := refNow
		for _, d := range []string{uncertaintyDay, requestLossDay, missingDay} {
			if parsed, err := time.Parse("2006-01-02", d); err == nil && parsed.After(persistNow) {
				persistNow = parsed
			}
		}
		for d := range dirtyFailedDays {
			if parsed, err := time.Parse("2006-01-02", d); err == nil && parsed.After(persistNow) {
				persistNow = parsed
			}
		}

		var (
			retryUncertainty string
			retryReqLoss     string
			retryReqLossGen  uint64
			retryPruned      string
			retryMissingDay  string
			retryMarkMissing bool
			retryClear       bool
			retryReappeared  bool
			retryFailedDays  map[string]topologyFailedDayRetry
		)
		if maintCheckConsent {
			switch c.confirmTopologyDiskConsentAtGenLocked(maintConsentGen) {
			case topologyConsentDenied:
				markMissing = false
				clearMissing = false
				uncertaintyDay = ""
				prunedBefore = ""
			case topologyConsentIndeterminate:
				retryUncertainty = maxTopologyDay(retryUncertainty, uncertaintyDay)
				retryPruned = maxTopologyDay(retryPruned, prunedBefore)
				if markMissing {
					retryMissingDay = maxTopologyDay(retryMissingDay, missingDay)
					retryMarkMissing = true
					retryReappeared = reappearedBeforeMissing
				}
				if clearMissing && !markMissing {
					retryClear = true
				}
				markMissing = false
				clearMissing = false
				uncertaintyDay = ""
				prunedBefore = ""
			}
		}
		if markMissing {
			if reappearedBeforeMissing {
				c.setTopologyTallyMissing(false)
				c.setTopologyMissingClearedInMemory(true)
			}
			if prunedBefore != "" {
				c.topologyPrunedBefore = maxTopologyDay(c.topologyPrunedBefore, prunedBefore)
			}
			if err := c.recordTopologyDegradedLocked(missingDay, 0, true, persistNow); err != nil {
				retryMissingDay = missingDay
				retryMarkMissing = true
				retryPruned = maxTopologyDay(retryPruned, prunedBefore)
				retryReappeared = reappearedBeforeMissing
			}
		}
		if uncertaintyDay != "" || (!markMissing && prunedBefore != "") {
			if err := c.recordTopologyWatermarkRegressionLocked(uncertaintyDay, prunedBefore, persistNow); err != nil {
				retryUncertainty = maxTopologyDay(retryUncertainty, uncertaintyDay)
				if !markMissing {
					retryPruned = maxTopologyDay(retryPruned, prunedBefore)
				}
			}
		}
		// High #7: Re-confirm disk consent AFTER acquiring c.topologyMu.Lock()
		// right at the persistence boundary, and keep unpersisted request loss
		// isolated from shared topologyHistoryLostDay/topologyInMemoryMaxFailedDay
		// across retries so a later opt-out cleanly discards it.
		if requestLossDay != "" {
			switch c.confirmTopologyDiskConsentAtGenLocked(requestLossGen) {
			case topologyConsentDenied:
				c.topologyHighWaterMu.Lock()
				if c.topologyInMemoryRequestLossGen == requestLossGen && c.topologyInMemoryRequestLossDay <= requestLossDay {
					c.topologyInMemoryRequestLossDay = ""
				}
				c.topologyHighWaterMu.Unlock()
			case topologyConsentIndeterminate:
				// Keep in-memory loss intact (available=false) and retry later
				// without writing request-derived bytes until consent resolves.
				retryReqLoss = requestLossDay
				retryReqLossGen = requestLossGen
			case topologyConsentConfirmed:
				prevLostDay := c.topologyHistoryLostDay
				if err := c.recordTopologyWatermarkRegressionLocked(requestLossDay, "", persistNow); err != nil {
					// Restore shared historyLostDay so failed request loss stays
					// strictly gated on its consent generation during retries.
					c.topologyHistoryLostDay = prevLostDay
					retryReqLoss = requestLossDay
					retryReqLossGen = requestLossGen
				} else {
					c.topologyHighWaterMu.Lock()
					if c.topologyInMemoryRequestLossGen == requestLossGen && c.topologyInMemoryRequestLossDay <= requestLossDay {
						c.topologyInMemoryRequestLossDay = ""
					}
					c.topologyHighWaterMu.Unlock()
				}
			}
		}
		if len(dirtyFailedDays) > 0 {
			// Medium #10 + High #1: Recheck queued failed masks against the committed
			// primary tally and re-confirm consent for request-derived failed days
			// before writing anything to the sidecar.
			primaryData, primaryErr := c.loadInfrastructureMapTopologyTallyLocked()
			for failedDay, entry := range dirtyFailedDays {
				remainingMask := entry.mask
				if primaryErr == nil && primaryData != nil {
					remainingMask &^= topologyDayBitMask(primaryData, failedDay)
				}
				if remainingMask == 0 {
					continue
				}
				entry.mask = remainingMask
				if entry.checkConsent {
					switch c.confirmTopologyDiskConsentAtGenLocked(entry.consentGen) {
					case topologyConsentDenied:
						continue
					case topologyConsentIndeterminate:
						if retryFailedDays == nil {
							retryFailedDays = make(map[string]topologyFailedDayRetry)
						}
						mergeTopologyFailedDayRetry(retryFailedDays, failedDay, entry)
						continue
					}
				}
				if err := c.recordTopologyDegradedWithOptionsLocked(failedDay, remainingMask, false, entry.checkConsent, persistNow); err != nil {
					if retryFailedDays == nil {
						retryFailedDays = make(map[string]topologyFailedDayRetry)
					}
					mergeTopologyFailedDayRetry(retryFailedDays, failedDay, entry)
				}
			}
		}
		if clearMissing && !markMissing {
			c.setTopologyTallyMissing(false)
			c.setTopologyMissingClearedInMemory(true)
			cutoff := topologyDayKey(persistNow.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
			if recheckData, recheckErr := c.loadInfrastructureMapTopologyTallyLocked(); recheckErr == nil && recheckData != nil {
				if lostDay, lostPruned, regressed := c.detectTopologyRegression(recheckData, cutoff); regressed {
					if err := c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, persistNow); err != nil {
						retryUncertainty = maxTopologyDay(retryUncertainty, lostDay)
						retryPruned = maxTopologyDay(retryPruned, lostPruned)
					}
				}
				c.noteTopologyHighWaterDay(recheckData)
				if _, _, err := c.clearTopologyTallyMissingWithDataLocked(recheckData, persistNow); err != nil {
					retryClear = true
				}
			} else if errors.Is(recheckErr, os.ErrNotExist) {
				delDay := topologyDayKey(persistNow.UTC())
				if err := c.recordTopologyDegradedLocked(delDay, 0, true, persistNow); err != nil {
					retryMissingDay = maxTopologyDay(retryMissingDay, delDay)
					retryMarkMissing = true
				}
			} else if recheckErr != nil {
				retryClear = true
			}
		}
		c.topologyMu.Unlock()

		// Medium #9/#10 + Medium #2: Atomically return any failed retry items and
		// clear topologyInFlightFailedDays under topologyHighWaterMu so snapshots
		// never lose visibility of a failed-day entry while the drainer owns it.
		// Always clear in-flight visibility flags under topologyHighWaterMu once
		// topologyMu work finishes (even if consent check dropped the work) and
		// atomically return any retry items in the same critical section.
		if true {
			c.topologyHighWaterMu.Lock()
			c.topologyInFlightFailedDays = nil
			c.topologyInFlightMarkMissing = false
			c.topologyInFlightUncertaintyDay = ""
			c.topologyInFlightPrunedBefore = ""
			if retryUncertainty != "" || retryPruned != "" || retryMarkMissing || retryClear {
				c.mergeTopologyRetryMaintenanceConsentLocked(maintCheckConsent, maintConsentGen)
			}
			c.topologyRetryUncertaintyDay = maxTopologyDay(c.topologyRetryUncertaintyDay, retryUncertainty)
			if retryReqLoss != "" && TelemetryConsentGeneration() == retryReqLossGen {
				if c.topologyRetryRequestLossDay == "" || retryReqLossGen > c.topologyRetryRequestLossGen {
					c.topologyRetryRequestLossDay = retryReqLoss
					c.topologyRetryRequestLossGen = retryReqLossGen
				} else if retryReqLossGen == c.topologyRetryRequestLossGen {
					c.topologyRetryRequestLossDay = maxTopologyDay(c.topologyRetryRequestLossDay, retryReqLoss)
				}
			}
			c.topologyRetryPrunedBefore = maxTopologyDay(c.topologyRetryPrunedBefore, retryPruned)
			c.topologyRetryMissingDay = maxTopologyDay(c.topologyRetryMissingDay, retryMissingDay)
			if retryMarkMissing {
				c.topologyRetryMarkMissing = true
			}
			if retryClear && !c.topologyRetryMarkMissing {
				c.topologyRetryClearMissing = true
			}
			if retryReappeared {
				c.topologyRetryReappearedBeforeMissing = true
			}
			if len(retryFailedDays) > 0 {
				if c.topologyRetryFailedDays == nil {
					c.topologyRetryFailedDays = make(map[string]topologyFailedDayRetry, len(retryFailedDays))
				}
				for d, entry := range retryFailedDays {
					mergeTopologyFailedDayRetry(c.topologyRetryFailedDays, d, entry)
				}
			}
			c.topologyHighWaterMu.Unlock()
		}
	}
}

// WaitTopologyUncertaintyWrites waits for any in-flight background coarse
// loss-watermark writes started by RecordInfrastructureMapTopologyWriteFailureInMemory.
// DrainTopologyWriteLock waits for any active topology file write to finish.
// isTelemetryEnvForcedOff reports whether the environment explicitly disables
// telemetry (either via the registered directory override or live PULSE_TELEMETRY).
func (c *ConfigPersistence) isTelemetryEnvForcedOff() bool {
	if c != nil {
		if st := getRootConsentDirState(c.configDir); st != nil {
			if st.envForcedDisabled.Load() {
				return true
			}
		} else if c.topologyEnvLocalForcedDisabled.Load() {
			return true
		}
	}
	if raw, ok := os.LookupEnv("PULSE_TELEMETRY"); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "false", "0", "no", "off":
			return true
		}
	}
	return false
}

var orgMembershipGeneration atomic.Uint64

// OrgMembershipGeneration returns the monotonic revision incremented on every
// organization membership or lifecycle mutation.
func OrgMembershipGeneration() uint64 {
	return orgMembershipGeneration.Load()
}

// AdvanceOrgMembershipGeneration bumps the organization membership revision.
func AdvanceOrgMembershipGeneration() uint64 {
	return orgMembershipGeneration.Add(1)
}

func (c *ConfigPersistence) DrainTopologyWriteLock() {
	if c == nil {
		return
	}
	c.topologyMu.Lock()
	c.topologyMu.Unlock()
}

func (c *ConfigPersistence) WaitTopologyUncertaintyWrites() {
	if c == nil {
		return
	}
	c.topologyUncertaintyWG.Wait()
}

func (c *ConfigPersistence) maxTopologyInMemoryFailedDaySince(cutoff string) string {
	c.topologyHighWaterMu.Lock()
	maxDay := c.topologyInMemoryMaxFailedDay
	c.topologyHighWaterMu.Unlock()
	if isValidTopologyDayKey(maxDay) && maxDay >= cutoff {
		return maxDay
	}
	return ""
}

func (c *ConfigPersistence) isTopologyInitOrWritePending(startDay string) bool {
	c.topologyHighWaterMu.Lock()
	defer c.topologyHighWaterMu.Unlock()
	if c.topologyClosed || c.topologyInitPending {
		return true
	}
	for day, pending := range c.topologyPendingWriteDays {
		if pending > 0 && isValidTopologyDayKey(day) && day >= startDay {
			return true
		}
	}
	return false
}

func (c *ConfigPersistence) hasTopologyInMemoryDegradedOrPending(startDay string) bool {
	c.topologyHighWaterMu.Lock()
	defer c.topologyHighWaterMu.Unlock()
	if c.topologyClosed || c.topologyInitPending {
		return true
	}
	for day, pending := range c.topologyPendingWriteDays {
		if pending > 0 && isValidTopologyDayKey(day) && day >= startDay {
			return true
		}
	}
	if isValidTopologyDayKey(c.topologyInMemoryMaxFailedDay) && c.topologyInMemoryMaxFailedDay >= startDay {
		return true
	}
	curGen := TelemetryConsentGeneration()
	if isValidTopologyDayKey(c.topologyInMemoryRequestLossDay) &&
		c.topologyInMemoryRequestLossDay >= startDay &&
		c.topologyInMemoryRequestLossGen == curGen {
		return true
	}
	for _, m := range []map[string]topologyFailedDayRetry{c.topologyDirtyFailedDays, c.topologyInFlightFailedDays, c.topologyRetryFailedDays} {
		for day, entry := range m {
			if entry.mask != 0 && isValidTopologyDayKey(day) && day >= startDay &&
				(!entry.checkConsent || entry.consentGen == curGen) {
				return true
			}
		}
	}
	if c.topologyDirtyMarkMissing || c.topologyInFlightMarkMissing || c.topologyRetryMarkMissing {
		return true
	}
	if isValidTopologyDayKey(c.topologyInFlightUncertaintyDay) && c.topologyInFlightUncertaintyDay >= startDay {
		return true
	}
	if isValidTopologyDayKey(c.topologyInFlightPrunedBefore) && startDay < c.topologyInFlightPrunedBefore {
		return true
	}
	return false
}

func (c *ConfigPersistence) detectTopologyRegression(data *InfrastructureMapTopologyTallyData, cutoff string) (string, string, bool) {
	if data == nil {
		return "", "", false
	}
	fileHigh := maxValidDayInTopologyTally(data)
	var lostDay, lostPruned string
	regressed := false

	hw := c.topologyHW()
	hw.mu.Lock()
	prevHigh := hw.highWaterDay
	prevPruned := hw.knownPrunedBefore
	if prevHigh != "" && (fileHigh == "" || fileHigh < prevHigh) {
		regressed = true
		lostDay = maxTopologyDay(lostDay, prevHigh)
	}
	if prevPruned != "" && (data.PrunedBefore == "" || data.PrunedBefore < prevPruned) {
		regressed = true
		lostPruned = prevPruned
	}
	// Only evict observed-day bits below a CONFIRMED pruning boundary so a
	// forward clock jump during a read-only snapshot never erases rollback
	// evidence while those days still exist on disk.
	confirmedPrunedBefore := maxTopologyDay(prevPruned, data.PrunedBefore)
	for d, obsMask := range hw.observedDays {
		if confirmedPrunedBefore != "" && d < confirmedPrunedBefore {
			delete(hw.observedDays, d)
			continue
		}
		if (topologyDayMaskInData(data, d) & obsMask) != obsMask {
			regressed = true
			lostDay = maxTopologyDay(lostDay, d)
		}
	}
	// Safety cap for multi-year processes without disk pruning: if we ever
	// evict unpruned entries to bound memory, advance knownPrunedBefore
	// past the evicted days so the affected rollback window cannot report
	// available=true.
	const maxObservedTopologyDays = 400
	if len(hw.observedDays) > maxObservedTopologyDays {
		days := make([]string, 0, len(hw.observedDays))
		for d := range hw.observedDays {
			days = append(days, d)
		}
		sort.Strings(days)
		evictedCount := len(days) - maxObservedTopologyDays
		lastEvicted := days[evictedCount-1]
		for i := 0; i < evictedCount; i++ {
			delete(hw.observedDays, days[i])
		}
		if parsed, err := time.Parse("2006-01-02", lastEvicted); err == nil {
			nextDay := topologyDayKey(parsed.AddDate(0, 0, 1))
			hw.knownPrunedBefore = maxTopologyDay(hw.knownPrunedBefore, nextDay)
		}
	}
	hw.mu.Unlock()
	return lostDay, lostPruned, regressed
}

func (c *ConfigPersistence) topologyHighWaterDayValue() string {
	hw := c.topologyHW()
	hw.mu.Lock()
	high := hw.highWaterDay
	hw.mu.Unlock()
	return high
}

func (c *ConfigPersistence) topologyKnownPrunedBeforeValue() string {
	hw := c.topologyHW()
	hw.mu.Lock()
	pruned := hw.knownPrunedBefore
	hw.mu.Unlock()
	return pruned
}

const maxInfrastructureMapTopologyFileSizeBytes int64 = 1 << 20

func (c *ConfigPersistence) loadInfrastructureMapTopologyTallyLocked() (*InfrastructureMapTopologyTallyData, error) {
	raw, err := readLimitedRegularFileFS(c.fs, c.infrastructureMapTopologyTallyPath(), maxInfrastructureMapTopologyFileSizeBytes)
	if err != nil {
		return nil, fmt.Errorf("read infrastructure map topology tally: %w", err)
	}
	data, err := decodeInfrastructureMapTopologyTally(raw)
	if err != nil {
		return nil, err
	}
	c.noteTopologyHighWaterDay(data)
	return data, nil
}

func (c *ConfigPersistence) writeAtomicTopologyFileLocked(path string, encoded []byte, label string) error {
	if err := c.fs.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s directory: %w", label, err)
	}
	if err := writeConfigFileAtomicDurable(c.fs, path, encoded, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", label, err)
	}
	return nil
}

func (c *ConfigPersistence) writeInfrastructureMapTopologyTallyLocked(data *InfrastructureMapTopologyTallyData, now time.Time) error {
	pruneInfrastructureMapTopologyTally(data, now)
	data.Version = infrastructureMapTopologyTallyVersion
	// Round LastSaved to UTC midnight and keep it monotonic so local state
	// does not retain finer timing than daily counters require or regress on
	// backward clock jumps.
	todayMidnight := now.UTC().Truncate(24 * time.Hour)
	if existingMidnight := data.LastSaved.UTC().Truncate(24 * time.Hour); existingMidnight.After(todayMidnight) {
		data.LastSaved = existingMidnight
	} else {
		data.LastSaved = todayMidnight
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode infrastructure map topology tally: %w", err)
	}
	if err := c.writeAtomicTopologyFileLocked(c.infrastructureMapTopologyTallyPath(), encoded, "infrastructure map topology tally"); err != nil {
		return err
	}
	c.noteTopologyHighWaterDay(data)
	return nil
}

func decodeTopologyDegradedFile(raw []byte) (topologyDegradedState, error) {
	top, err := decodeStrictJSONObject(raw)
	if err != nil {
		return topologyDegradedState{}, fmt.Errorf("topology degraded marker: %w", err)
	}
	for key := range top {
		if key != "version" && key != "failed_days" && key != "history_lost_day" && key != "pruned_before" && key != "tally_missing" {
			return topologyDegradedState{}, fmt.Errorf("topology degraded marker: unexpected field %q", key)
		}
	}
	rawVersion, ok := top["version"]
	if !ok {
		return topologyDegradedState{}, errors.New("topology degraded marker: missing version")
	}
	version, err := decodeStrictTopologyInt(rawVersion)
	if err != nil || version != infrastructureMapTopologyTallyVersion {
		return topologyDegradedState{}, errors.New("topology degraded marker: invalid version")
	}
	rawFailed, ok := top["failed_days"]
	if !ok {
		return topologyDegradedState{}, errors.New("topology degraded marker: missing failed_days")
	}
	rawDays, err := decodeStrictJSONObject(rawFailed)
	if err != nil {
		return topologyDegradedState{}, fmt.Errorf("topology degraded marker: failed_days: %w", err)
	}
	out := make(map[string]uint8, len(rawDays))
	for day, rawMask := range rawDays {
		if !isValidTopologyDayKey(day) {
			return topologyDegradedState{}, fmt.Errorf("topology degraded marker: invalid day key %q", day)
		}
		maskInt, err := decodeStrictTopologyInt(rawMask)
		if err != nil || maskInt <= 0 || maskInt > int(topologyTallyAllBitsMask) {
			return topologyDegradedState{}, fmt.Errorf("topology degraded marker: invalid bitmask for %q", day)
		}
		out[day] = uint8(maskInt)
	}
	var historyLostDay string
	if rawLost, ok := top["history_lost_day"]; ok {
		lostDay, err := decodeStrictTopologyString(rawLost)
		if err != nil || !isValidTopologyDayKey(lostDay) {
			return topologyDegradedState{}, errors.New("topology degraded marker: invalid history_lost_day")
		}
		historyLostDay = lostDay
	}
	var prunedBefore string
	if rawPruned, ok := top["pruned_before"]; ok {
		parsedPruned, err := decodeStrictTopologyString(rawPruned)
		if err != nil || !isValidTopologyDayKey(parsedPruned) {
			return topologyDegradedState{}, errors.New("topology degraded marker: invalid pruned_before")
		}
		prunedBefore = parsedPruned
	}
	var tallyMissing bool
	if rawMissing, ok := top["tally_missing"]; ok {
		missing, err := decodeStrictTopologyBool(rawMissing)
		if err != nil {
			return topologyDegradedState{}, errors.New("topology degraded marker: invalid tally_missing")
		}
		tallyMissing = missing
	}
	return topologyDegradedState{
		failedDays:     out,
		historyLostDay: historyLostDay,
		prunedBefore:   prunedBefore,
		tallyMissing:   tallyMissing,
		filePresent:    true,
	}, nil
}

func (c *ConfigPersistence) loadTopologyDegradedLocked() (topologyDegradedState, error) {
	raw, err := readLimitedRegularFileFS(c.fs, c.infrastructureMapTopologyDegradedPath(), maxInfrastructureMapTopologyFileSizeBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return topologyDegradedState{
				failedDays:  make(map[string]uint8),
				filePresent: false,
			}, nil
		}
		return topologyDegradedState{}, fmt.Errorf("read topology degraded marker: %w", err)
	}
	return decodeTopologyDegradedFile(raw)
}

func normalizeTopologyDegradedState(days map[string]uint8, historyLostDay string, prunedBefore string, tallyMissing bool, now time.Time) (map[string]uint8, string, string, bool) {
	cutoff := topologyDayKey(now.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	pruned := make(map[string]uint8, len(days))
	nextPrunedBefore := ""
	if isValidTopologyDayKey(prunedBefore) {
		nextPrunedBefore = prunedBefore
	}
	droppedExpired := false
	for day, mask := range days {
		if mask == 0 || !isValidTopologyDayKey(day) {
			continue
		}
		if day < cutoff {
			droppedExpired = true
			continue
		}
		pruned[day] = mask & topologyTallyAllBitsMask
	}
	if isValidTopologyDayKey(historyLostDay) && historyLostDay < cutoff {
		droppedExpired = true
		historyLostDay = ""
	} else if !isValidTopologyDayKey(historyLostDay) {
		historyLostDay = ""
	}
	if droppedExpired {
		nextPrunedBefore = maxTopologyDay(nextPrunedBefore, cutoff)
	}
	// Preserve tallyMissing and prunedBefore independently of historyLostDay
	// expiration so a continuous absence past the 31-day retention cutoff
	// neither installs a second 30-day suppression window nor erases the
	// rollback watermark before it transfers to the tally on restart.
	return pruned, historyLostDay, nextPrunedBefore, tallyMissing
}

func topologyDegradedHasExpiredMarkers(diskState topologyDegradedState, memFailed map[string]uint8, memLostDay string, cutoff string) bool {
	if isValidTopologyDayKey(diskState.historyLostDay) && diskState.historyLostDay < cutoff {
		return true
	}
	if isValidTopologyDayKey(memLostDay) && memLostDay < cutoff {
		return true
	}
	for d, m := range diskState.failedDays {
		if m != 0 && isValidTopologyDayKey(d) && d < cutoff {
			return true
		}
	}
	for d, m := range memFailed {
		if m != 0 && isValidTopologyDayKey(d) && d < cutoff {
			return true
		}
	}
	return false
}

func (c *ConfigPersistence) syncTopologyDegradedFileLocked(days map[string]uint8, historyLostDay string, prunedBefore string, tallyMissing bool, now time.Time) error {
	pruned, normLostDay, normPrunedBefore, normMissing := normalizeTopologyDegradedState(days, historyLostDay, prunedBefore, tallyMissing, now)
	path := c.infrastructureMapTopologyDegradedPath()
	if len(pruned) == 0 && normLostDay == "" && normPrunedBefore == "" && !normMissing {
		if err := c.fs.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove topology degraded marker: %w", err)
		}
		if _, isDefault := c.fs.(defaultFileSystem); isDefault {
			if err := syncDir(filepath.Dir(path)); err != nil {
				return fmt.Errorf("sync directory after removing topology degraded marker: %w", err)
			}
		}
		return nil
	}
	encoded, err := json.Marshal(topologyDegradedFileData{
		Version:        infrastructureMapTopologyTallyVersion,
		FailedDays:     pruned,
		HistoryLostDay: normLostDay,
		PrunedBefore:   normPrunedBefore,
		TallyMissing:   normMissing,
	})
	if err != nil {
		return fmt.Errorf("encode topology degraded marker: %w", err)
	}
	return c.writeAtomicTopologyFileLocked(path, encoded, "infrastructure map topology degraded marker")
}

func topologyDayBitMask(data *InfrastructureMapTopologyTallyData, day string) uint8 {
	if data == nil {
		return 0
	}
	var mask uint8
	if data.Daily[InfrastructureMapActivityTopologyRead][day] > 0 {
		mask |= topologyTallyBitRead
	}
	if data.Daily[InfrastructureMapActivityTopologyCLI][day] > 0 {
		mask |= topologyTallyBitCLI
	}
	if data.Daily[InfrastructureMapActivityTopologyMCP][day] > 0 {
		mask |= topologyTallyBitMCP
	}
	if data.Daily[InfrastructureMapActivityTopologyAnonymized][day] > 0 {
		mask |= topologyTallyBitAnonymized
	}
	return mask
}

func applyTopologyMaskToDay(data *InfrastructureMapTopologyTallyData, day string, mask uint8) bool {
	if data.Daily == nil {
		data.Daily = make(map[string]map[string]int, len(infrastructureMapTopologyActivities))
	}
	mark := func(activity string) bool {
		if data.Daily[activity] == nil {
			data.Daily[activity] = make(map[string]int, infrastructureMapTopologyRetentionDays)
		}
		if data.Daily[activity][day] > 0 {
			return false
		}
		data.Daily[activity][day] = 1
		return true
	}
	changed := false
	if mask&topologyTallyBitRead != 0 {
		changed = mark(InfrastructureMapActivityTopologyRead) || changed
	}
	if mask&topologyTallyBitCLI != 0 {
		changed = mark(InfrastructureMapActivityTopologyCLI) || changed
	}
	if mask&topologyTallyBitMCP != 0 {
		changed = mark(InfrastructureMapActivityTopologyMCP) || changed
	}
	if mask&topologyTallyBitAnonymized != 0 {
		changed = mark(InfrastructureMapActivityTopologyAnonymized) || changed
	}
	return changed
}

// recordTopologyDegradedLocked updates in-memory and sidecar degradation state.
// When historyLost is true (ENOENT), a new distinct loss sets history_lost_day
// to day and tally_missing=true; repeated ENOENT reads while tally_missing is
// already true preserve the original first-observed history_lost_day so a
// single continuous absence cannot extend suppression by another month while
// individual missed reads are captured in failed_days.
func (c *ConfigPersistence) recordTopologyDegradedLocked(day string, mask uint8, historyLost bool, now time.Time) error {
	return c.recordTopologyDegradedWithOptionsLocked(day, mask, historyLost, false, now)
}

// recordTopologyDegradedWithOptionsLocked persists degraded markers. When
// deferInMemoryFailedUntilCommit is true (consent-gated request failures), the
// failed day mask is NOT merged into unversioned c.topologyFailedDays unless
// the sidecar write succeeds, keeping unpersisted request-derived masks solely
// in generation-tagged retry state so an opt-out cleanly discards them.
func (c *ConfigPersistence) recordTopologyDegradedWithOptionsLocked(day string, mask uint8, historyLost bool, deferInMemoryFailedUntilCommit bool, now time.Time) error {
	cutoff := topologyDayKey(now.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	diskState, diskErr := c.loadTopologyDegradedLocked()
	// Respect an in-memory validated reappearance even if a prior sidecar clear
	// failed on disk or a second deletion raced between RLock and Lock.
	alreadyMissing := c.getTopologyTallyMissing() || (!c.getTopologyMissingClearedInMemory() && diskErr == nil && diskState.tallyMissing)
	existingLostDay := c.topologyHistoryLostDay
	existingPrunedBefore := c.topologyPrunedBefore
	if diskErr == nil {
		existingLostDay = maxTopologyDay(existingLostDay, diskState.historyLostDay)
		existingPrunedBefore = maxTopologyDay(existingPrunedBefore, diskState.prunedBefore)
	}
	if existingLostDay != "" && existingLostDay < cutoff {
		existingPrunedBefore = maxTopologyDay(existingPrunedBefore, cutoff)
		existingLostDay = ""
	}

	nextInMemoryFailed := maps.Clone(c.topologyFailedDays)
	if mask != 0 {
		if nextInMemoryFailed == nil {
			nextInMemoryFailed = make(map[string]uint8)
		}
		nextInMemoryFailed[day] |= mask & topologyTallyAllBitsMask
	}
	for d := range nextInMemoryFailed {
		if d < cutoff {
			existingPrunedBefore = maxTopologyDay(existingPrunedBefore, cutoff)
			delete(nextInMemoryFailed, d)
		}
	}
	if !deferInMemoryFailedUntilCommit {
		c.topologyFailedDays = nextInMemoryFailed
	}

	nextLostDay := existingLostDay
	nextMissing := alreadyMissing
	if historyLost {
		// Preserve any previously observed pruning watermark independently of
		// LastSaved/historyLostDay so a second tally loss after a clock
		// rollback cannot erase an explicit incomplete-history boundary.
		existingPrunedBefore = maxTopologyDay(existingPrunedBefore, c.topologyKnownPrunedBeforeValue())
		if !alreadyMissing {
			// Date a newly observed deletion by max(day, highWaterDay) so a
			// deletion observed after a backward clock jump cannot expire
			// before future-dated markers it destroyed once the clock recovers.
			lossDay := maxTopologyDay(day, c.topologyHighWaterDayValue())
			nextLostDay = maxTopologyDay(existingLostDay, lossDay)
		}
		nextMissing = true
		c.setTopologyMissingClearedInMemory(false)
		c.topologyHighWaterMu.Lock()
		c.topologyDirtyClearMissing = false
		c.topologyRetryClearMissing = false
		if nextLostDay != "" {
			for d := range c.topologyDirtyFailedDays {
				if d <= nextLostDay {
					delete(c.topologyDirtyFailedDays, d)
				}
			}
			for d := range c.topologyRetryFailedDays {
				if d <= nextLostDay {
					delete(c.topologyRetryFailedDays, d)
				}
			}
		}
		c.topologyHighWaterMu.Unlock()
	}
	c.topologyHistoryLostDay = nextLostDay
	c.topologyPrunedBefore = existingPrunedBefore

	if diskErr != nil {
		return diskErr
	}
	mergedFailed := maps.Clone(diskState.failedDays)
	if mergedFailed == nil {
		mergedFailed = make(map[string]uint8)
	}
	for d, m := range nextInMemoryFailed {
		mergedFailed[d] |= m
	}
	prunedFailed, normLostDay, normPrunedBefore, normMissing := normalizeTopologyDegradedState(mergedFailed, nextLostDay, existingPrunedBefore, nextMissing, now)
	c.topologyPrunedBefore = normPrunedBefore
	if diskState.filePresent &&
		maps.Equal(diskState.failedDays, prunedFailed) &&
		diskState.historyLostDay == normLostDay &&
		diskState.prunedBefore == normPrunedBefore &&
		diskState.tallyMissing == normMissing {
		c.setTopologyTallyMissing(normMissing)
		if deferInMemoryFailedUntilCommit {
			c.topologyFailedDays = nextInMemoryFailed
		}
		return nil
	}
	if err := c.syncTopologyDegradedFileLocked(prunedFailed, normLostDay, normPrunedBefore, normMissing, now); err != nil {
		log.Warn().Err(err).Msg("Failed to persist infrastructure map topology degraded marker")
		return err
	}
	c.setTopologyTallyMissing(normMissing)
	if deferInMemoryFailedUntilCommit {
		c.topologyFailedDays = nextInMemoryFailed
	}
	return nil
}

// recordTopologyWatermarkRegressionLocked records an externally restored older
// tally whose watermark or per-day markers regressed below observed state. It
// dates history_lost_day by the latest actually-lost day (never advancing to
// today on repeated heartbeats) so coverage recovers naturally once the lost
// days age out of the 30-day reporting window.
func (c *ConfigPersistence) recordTopologyWatermarkRegressionLocked(lostDay, lostPruned string, now time.Time) error {
	cutoff := topologyDayKey(now.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	diskState, diskErr := c.loadTopologyDegradedLocked()
	existingLostDay := c.topologyHistoryLostDay
	existingPrunedBefore := maxTopologyDay(c.topologyPrunedBefore, lostPruned)
	if diskErr == nil {
		existingLostDay = maxTopologyDay(existingLostDay, diskState.historyLostDay)
		existingPrunedBefore = maxTopologyDay(existingPrunedBefore, diskState.prunedBefore)
	}
	nextLostDay := maxTopologyDay(existingLostDay, lostDay)
	if nextLostDay != "" && nextLostDay < cutoff {
		// Only record a pruning boundary if the expired loss wasn't already past
		// retention; cutoff is strictly older than the 30-day window so it never
		// suppresses current coverage indefinitely.
		existingPrunedBefore = maxTopologyDay(existingPrunedBefore, cutoff)
		nextLostDay = ""
	}
	preserveMissing := c.getTopologyTallyMissing() || (diskErr == nil && diskState.tallyMissing && !c.getTopologyMissingClearedInMemory())
	c.topologyHistoryLostDay = nextLostDay
	c.topologyPrunedBefore = existingPrunedBefore
	c.setTopologyTallyMissing(preserveMissing)
	if preserveMissing {
		c.setTopologyMissingClearedInMemory(false)
	}
	if diskErr != nil {
		return diskErr
	}
	mergedFailed := maps.Clone(diskState.failedDays)
	if mergedFailed == nil {
		mergedFailed = make(map[string]uint8)
	}
	for d, m := range c.topologyFailedDays {
		mergedFailed[d] |= m
	}
	prunedFailed, normLostDay, normPrunedBefore, normMissing := normalizeTopologyDegradedState(mergedFailed, nextLostDay, existingPrunedBefore, preserveMissing, now)
	c.topologyPrunedBefore = normPrunedBefore
	if diskState.filePresent &&
		maps.Equal(diskState.failedDays, prunedFailed) &&
		diskState.historyLostDay == normLostDay &&
		diskState.prunedBefore == normPrunedBefore &&
		diskState.tallyMissing == normMissing {
		return nil
	}
	if err := c.syncTopologyDegradedFileLocked(prunedFailed, normLostDay, normPrunedBefore, normMissing, now); err != nil {
		log.Warn().Err(err).Msg("Failed to persist infrastructure map topology regression marker")
		return err
	}
	return nil
}

// topologyTallyDegradedInWindowLocked treats any unrecovered failed day or
// history-loss watermark on or after startDay as degraded (without an upper
// endDay cap) so moving the system clock backward never exposes partial
// history as healthy coverage.
func (c *ConfigPersistence) topologyTallyDegradedInWindowLocked(startDay string) bool {
	degraded, _ := c.topologyTallyDegradedSnapshotStateLocked(startDay)
	return degraded
}

// EnsureInfrastructureMapTopologyTally owns fresh initialization of the
// dedicated topology tally file on a writable root directory. Existing valid
// files are left untouched (even on a read-only directory); corrupt files are
// rejected without modifying disk. Once a valid tally exists on disk, any
// active tally_missing flag in the degraded sidecar is cleared while keeping
// any active history_lost_day and failed_days intact so a subsequent distinct
// deletion is tracked separately.
func (c *ConfigPersistence) EnsureInfrastructureMapTopologyTally(now time.Time) error {
	return c.ensureInfrastructureMapTopologyTally(now, false)
}

// EnsureInfrastructureMapTopologyTallyIfConsented initializes the v1 topology
// tally only after confirming effective disk/env consent INSIDE c.topologyMu,
// so a concurrent opt-out commit barrier prevents any post-opt-out file write
// and PULSE_TELEMETRY=false is respected even during config import.
func (c *ConfigPersistence) EnsureInfrastructureMapTopologyTallyIfConsented(now time.Time) error {
	return c.ensureInfrastructureMapTopologyTally(now, true)
}

func (c *ConfigPersistence) ensureInfrastructureMapTopologyTally(now time.Time, requireConsent bool) error {
	if c == nil || c.configDir == "" {
		return errors.New("infrastructure map topology persistence unavailable")
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	c.topologyMu.Lock()
	defer c.topologyMu.Unlock()
	if requireConsent {
		gen := TelemetryConsentGeneration()
		if c.confirmTopologyDiskConsentAtGenLocked(gen) != topologyConsentConfirmed {
			return nil
		}
	}

	cutoff := topologyDayKey(now.AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	diskState, diskErr := c.loadTopologyDegradedLocked()
	expiredDegraded := diskErr == nil && topologyDegradedHasExpiredMarkers(diskState, c.topologyFailedDays, c.topologyHistoryLostDay, cutoff)
	transferPrunedBefore := c.topologyPrunedBefore
	if diskErr == nil {
		transferPrunedBefore = maxTopologyDay(transferPrunedBefore, diskState.prunedBefore)
	}
	if expiredDegraded {
		transferPrunedBefore = maxTopologyDay(transferPrunedBefore, cutoff)
	}

	tallyData, err := c.loadInfrastructureMapTopologyTallyLocked()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Medium #7: If this process already observed read days before the
		// primary tally disappeared (e.g. deleted while opted out), persist
		// the known runtime loss marker BEFORE recreating an empty primary
		// tally so a subsequent restart never adopts an apparently healthy zero.
		hw := c.topologyHW()
		hw.mu.Lock()
		prevHigh := hw.highWaterDay
		prevPruned := hw.knownPrunedBefore
		prevMissing := hw.tallyMissing
		prevCleared := hw.missingClearedInMemory
		hw.mu.Unlock()
		if prevHigh != "" {
			// Preserve the original loss date (or aged-out pruned_before) only when
			// durable on-disk evidence of that loss already exists in the degraded
			// sidecar. If an earlier sidecar write failed, persist the loss watermark
			// before publishing a fresh empty primary tally so a cold restart can
			// never report known history loss as an available zero.
			hasDurableLossRecord := diskErr == nil && diskState.filePresent && diskState.tallyMissing &&
				(isValidTopologyDayKey(diskState.historyLostDay) || isValidTopologyDayKey(diskState.prunedBefore))
			alreadyMissing := hasDurableLossRecord && (prevMissing || !prevCleared)
			transferPrunedBefore = maxTopologyDay(transferPrunedBefore, prevPruned)
			if !alreadyMissing {
				lostDay := maxTopologyDay(topologyDayKey(now), prevHigh)
				if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, transferPrunedBefore, now); sidecarErr != nil {
					return sidecarErr
				}
				if refreshed, rErr := c.loadTopologyDegradedLocked(); rErr == nil {
					diskState = refreshed
					diskErr = nil
				}
			}
		}
		empty := &InfrastructureMapTopologyTallyData{
			Version:      infrastructureMapTopologyTallyVersion,
			PrunedBefore: transferPrunedBefore,
			Daily:        make(map[string]map[string]int, len(infrastructureMapTopologyActivities)),
		}
		if writeErr := c.writeInfrastructureMapTopologyTallyLocked(empty, now); writeErr != nil {
			return writeErr
		}
		tallyData = empty
	} else {
		// Medium #3: Before accepting a structurally valid primary tally during
		// re-opt-in/init, check whether it regressed against this process's
		// observed high-water state (for example, an older backup restored while
		// opted out). Persist the loss watermark immediately so a restart before
		// the next snapshot cannot adopt lower counts as available.
		if lostDay, lostPruned, regressed := c.detectTopologyRegression(tallyData, ""); regressed {
			transferPrunedBefore = maxTopologyDay(transferPrunedBefore, lostPruned)
			if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, transferPrunedBefore, now); sidecarErr != nil {
				return sidecarErr
			}
			if refreshed, rErr := c.loadTopologyDegradedLocked(); rErr == nil {
				diskState = refreshed
				diskErr = nil
			}
		}
		// Record validated reappearance and high-water day immediately after
		// regression check so even if persisting pruned_before fails below, a
		// future deletion is tracked as a distinct absence rather than inheriting
		// an older loss date.
		c.setTopologyTallyMissing(false)
		c.setTopologyMissingClearedInMemory(true)
		c.noteTopologyHighWaterDay(tallyData)
		if transferPrunedBefore != "" && diskErr == nil && diskState.filePresent && (diskState.tallyMissing || diskState.prunedBefore != "") {
			if updated := maxTopologyDay(tallyData.PrunedBefore, transferPrunedBefore); updated != tallyData.PrunedBefore {
				tallyData.PrunedBefore = updated
				if writeErr := c.writeInfrastructureMapTopologyTallyLocked(tallyData, now); writeErr != nil {
					log.Warn().Err(writeErr).Msg("Failed to persist topology tally pruning watermark during startup")
					return nil
				}
			}
		}
	}

	c.setTopologyTallyMissing(false)
	c.setTopologyMissingClearedInMemory(true)
	if diskErr == nil && diskState.filePresent && (diskState.tallyMissing || diskState.prunedBefore != "") {
		if syncErr := c.syncTopologyDegradedFileLocked(diskState.failedDays, diskState.historyLostDay, "", false, now); syncErr != nil {
			log.Warn().Err(syncErr).Msg("Failed to clear tally_missing flag after initializing topology tally")
		} else {
			c.setTopologyMissingClearedInMemory(false)
			c.topologyPrunedBefore = ""
		}
	} else if diskErr == nil {
		c.setTopologyMissingClearedInMemory(false)
		c.topologyPrunedBefore = ""
	}
	return nil
}

// LoadInfrastructureMapTopologyTally loads the dedicated server-side topology
// read-day tally. Missing, unreadable, empty, non-object, or structurally
// invalid files return an error without modifying disk.
func (c *ConfigPersistence) LoadInfrastructureMapTopologyTally() (*InfrastructureMapTopologyTallyData, error) {
	if c == nil || c.configDir == "" {
		return nil, errors.New("infrastructure map topology persistence unavailable")
	}
	c.topologyMu.RLock()
	defer c.topologyMu.RUnlock()
	return c.loadInfrastructureMapTopologyTallyLocked()
}

// TopologyTallyDegradedInWindow reports whether any unrecovered topology tally
// write failure or runtime history loss is recorded in memory or in the sibling
// degraded marker file on or after the start of the inclusive windowDays UTC
// window ending on now's UTC day. Corrupt or unreadable degraded markers fail
// closed (return true).
func (c *ConfigPersistence) TopologyTallyDegradedInWindow(now time.Time, windowDays int) bool {
	if c == nil || c.configDir == "" || windowDays <= 0 {
		return true
	}
	if now.IsZero() {
		now = time.Now()
	}
	startDay := topologyDayKey(now.UTC().AddDate(0, 0, -(windowDays - 1)))
	if c.hasTopologyInMemoryDegradedOrPending(startDay) {
		return true
	}

	if !c.topologyMu.TryRLock() {
		return true
	}
	defer c.topologyMu.RUnlock()
	return c.topologyTallyDegradedInWindowLocked(startDay)
}

func (c *ConfigPersistence) topologyTallyDegradedSnapshotStateLocked(startDay string) (degraded bool, tallyMissing bool) {
	tallyMissing = c.getTopologyTallyMissing()
	if c.hasTopologyInMemoryDegradedOrPending(startDay) {
		degraded = true
	}
	if isValidTopologyDayKey(c.topologyHistoryLostDay) && c.topologyHistoryLostDay >= startDay {
		degraded = true
	}
	for day, mask := range c.topologyFailedDays {
		if mask != 0 && isValidTopologyDayKey(day) && day >= startDay {
			degraded = true
			break
		}
	}
	diskState, err := c.loadTopologyDegradedLocked()
	if err != nil {
		return true, tallyMissing
	}
	if diskState.tallyMissing {
		tallyMissing = true
	}
	if isValidTopologyDayKey(diskState.historyLostDay) && diskState.historyLostDay >= startDay {
		degraded = true
	}
	if isValidTopologyDayKey(diskState.prunedBefore) && startDay < diskState.prunedBefore {
		degraded = true
	}
	if diskState.prunedBefore != "" {
		tallyMissing = true
	}
	for day, mask := range diskState.failedDays {
		if mask != 0 && isValidTopologyDayKey(day) && day >= startDay {
			degraded = true
			break
		}
	}
	return degraded, tallyMissing
}

func (c *ConfigPersistence) clearTopologyTallyMissingWithDataLocked(tallyData *InfrastructureMapTopologyTallyData, now time.Time) (*InfrastructureMapTopologyTallyData, string, error) {
	c.setTopologyTallyMissing(false)
	c.setTopologyMissingClearedInMemory(true)
	var updatedTally *InfrastructureMapTopologyTallyData
	diskState, diskErr := c.loadTopologyDegradedLocked()
	if diskErr != nil {
		return nil, c.topologyPrunedBefore, diskErr
	}
	cutoff := topologyDayKey(now.UTC().AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	transferPrunedBefore := maxTopologyDay(c.topologyPrunedBefore, diskState.prunedBefore)
	if topologyDegradedHasExpiredMarkers(diskState, c.topologyFailedDays, c.topologyHistoryLostDay, cutoff) {
		transferPrunedBefore = maxTopologyDay(transferPrunedBefore, cutoff)
	}
	if !diskState.filePresent || (!diskState.tallyMissing && diskState.prunedBefore == "") {
		c.setTopologyMissingClearedInMemory(false)
		return tallyData, transferPrunedBefore, nil
	}
	if transferPrunedBefore != "" {
		if tallyData == nil {
			var tallyErr error
			tallyData, tallyErr = c.loadInfrastructureMapTopologyTallyLocked()
			if tallyErr != nil {
				if errors.Is(tallyErr, os.ErrNotExist) {
					c.recordTopologyDegradedLocked(topologyDayKey(now.UTC()), 0, true, now.UTC())
				}
				return nil, transferPrunedBefore, tallyErr
			}
			if lostDay, lostPruned, regressed := c.detectTopologyRegression(tallyData, cutoff); regressed {
				c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, now.UTC())
			}
			c.noteTopologyHighWaterDay(tallyData)
		}
		if updated := maxTopologyDay(tallyData.PrunedBefore, transferPrunedBefore); updated != tallyData.PrunedBefore {
			tallyData.PrunedBefore = updated
			if writeErr := c.writeInfrastructureMapTopologyTallyLocked(tallyData, now); writeErr != nil {
				log.Warn().Err(writeErr).Msg("Failed to persist topology tally pruning watermark before clearing tally_missing")
				return tallyData, maxTopologyDay(transferPrunedBefore, tallyData.PrunedBefore), writeErr
			}
		}
		updatedTally = tallyData
		transferPrunedBefore = maxTopologyDay(transferPrunedBefore, tallyData.PrunedBefore)
	}
	if syncErr := c.syncTopologyDegradedFileLocked(diskState.failedDays, diskState.historyLostDay, "", false, now); syncErr != nil {
		log.Warn().Err(syncErr).Msg("Failed to clear tally_missing flag after observing valid topology tally")
		return updatedTally, transferPrunedBefore, syncErr
	}
	c.setTopologyMissingClearedInMemory(false)
	c.topologyPrunedBefore = ""
	return updatedTally, transferPrunedBefore, nil
}

// LoadInfrastructureMapTopologyTallySnapshot reads the degradation state and
// dedicated topology tally under one persistence lock so a heartbeat cannot
// combine an earlier healthy degradation check with a later tally write. If
// the tally file is missing (os.ErrNotExist), it always records the observed
// loss under the write lock (and clears tally_missing if a valid tally has
// already reappeared). When a valid tally is observed while tally_missing is
// set, it clears tally_missing while preserving history_lost_day and
// failed_days so a subsequent distinct deletion is tracked separately.
// LoadInfrastructureMapTopologyTallySnapshotReadOnly inspects the topology
// tally strictly read-only (never writing a degraded sidecar, never marking
// tally_missing, and never spawning a background drainer). Used when telemetry
// is opted out (e.g. Settings payload preview) so an uninitialized opted-out
// install never records a false deletion watermark on disk.
func (c *ConfigPersistence) LoadInfrastructureMapTopologyTallySnapshotReadOnly(now time.Time, windowDays int) (*InfrastructureMapTopologyTallyData, bool, error) {
	if c == nil || c.configDir == "" || windowDays <= 0 {
		return nil, false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	startDay := topologyDayKey(nowUTC.AddDate(0, 0, -(windowDays - 1)))
	cutoff := topologyDayKey(nowUTC.AddDate(0, 0, -infrastructureMapTopologyRetentionDays))
	if c.isTopologyInitOrWritePending(startDay) {
		return nil, false, nil
	}
	if !c.topologyMu.TryRLock() {
		return nil, false, nil
	}
	defer c.topologyMu.RUnlock()
	degraded, _ := c.topologyTallyDegradedSnapshotStateLocked(startDay)
	effectivePrunedBefore := c.topologyPrunedBefore
	if diskState, diskErr := c.loadTopologyDegradedLocked(); diskErr == nil {
		effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, diskState.prunedBefore)
	}
	data, err := c.loadInfrastructureMapTopologyTallyLocked()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if data == nil {
		return nil, false, nil
	}
	// Medium #5 + R29 Medium #4: Apply the same in-memory regression check AND
	// 30-day window comparison as the writable path without mutating disk, so a
	// restored older tally is rejected while its lost day is inside the window
	// and recovers cleanly on the first day after that lost day ages out.
	if lostDay, lostPruned, regressed := c.detectTopologyRegression(data, cutoff); regressed {
		effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, lostPruned)
		if isValidTopologyDayKey(lostDay) && lostDay >= startDay {
			degraded = true
		}
	}
	effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, data.PrunedBefore)
	if degraded || (isValidTopologyDayKey(effectivePrunedBefore) && startDay < effectivePrunedBefore) {
		return nil, false, nil
	}
	return data, true, nil
}

// LoadInfrastructureMapTopologyTallySnapshotWithConsentGen is the consent-gated
// snapshot entry point used by runtime telemetry collection. Every sidecar
// write (direct or deferred) re-confirms disk/env consent at expectedConsentGen
// under c.topologyMu so a concurrent opt-out prevents post-opt-out sidecar writes.
func (c *ConfigPersistence) LoadInfrastructureMapTopologyTallySnapshotWithConsentGen(now time.Time, windowDays int, expectedConsentGen uint64) (*InfrastructureMapTopologyTallyData, bool, error) {
	return c.loadInfrastructureMapTopologyTallySnapshot(now, windowDays, true, expectedConsentGen)
}

func (c *ConfigPersistence) LoadInfrastructureMapTopologyTallySnapshot(now time.Time, windowDays int) (*InfrastructureMapTopologyTallyData, bool, error) {
	return c.loadInfrastructureMapTopologyTallySnapshot(now, windowDays, false, 0)
}

func (c *ConfigPersistence) loadInfrastructureMapTopologyTallySnapshot(now time.Time, windowDays int, checkConsent bool, expectedConsentGen uint64) (*InfrastructureMapTopologyTallyData, bool, error) {
	if c == nil || c.configDir == "" || windowDays <= 0 {
		return nil, false, errors.New("infrastructure map topology persistence unavailable")
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	day := topologyDayKey(nowUTC)
	startDay := topologyDayKey(nowUTC.AddDate(0, 0, -(windowDays - 1)))

	cutoff := topologyDayKey(nowUTC.AddDate(0, 0, -infrastructureMapTopologyRetentionDays))

	// Short-circuit before TryRLock ONLY on transient pending init/write or
	// shutdown close so an earlier dated in-memory failure never blinds future
	// snapshots from detecting and recording a later deletion or restore.
	if c.isTopologyInitOrWritePending(startDay) {
		return nil, false, nil
	}
	// Medium #9: Trigger one bounded retry of any previously failed sidecar
	// write AFTER this snapshot completes its own primary inspection (defer),
	// so the retry goroutine never contends with this snapshot's TryRLock.
	if c.hasTopologyRetryWork() {
		defer c.retryTopologyDirtyLossIfNeeded(nowUTC)
	}
	if !c.topologyMu.TryRLock() {
		return nil, false, nil
	}
	degraded, needsClearMissing := c.topologyTallyDegradedSnapshotStateLocked(startDay)
	effectivePrunedBefore := c.topologyPrunedBefore
	if diskState, diskErr := c.loadTopologyDegradedLocked(); diskErr == nil {
		effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, diskState.prunedBefore)
	}
	data, err := c.loadInfrastructureMapTopologyTallyLocked()
	// Check regression while STILL holding c.topologyMu.RLock() so a concurrent
	// legitimate marker write cannot advance high-water state in between and
	// produce a false 30-day regression.
	var (
		regressed     bool
		initialLost   string
		initialPruned string
	)
	if err == nil && data != nil {
		initialLost, initialPruned, regressed = c.detectTopologyRegression(data, cutoff)
	}
	c.topologyMu.RUnlock()

	if err == nil && data != nil && regressed {
		if !c.topologyMu.TryLock() {
			c.recordTopologyRegressionDeferredWithConsent(initialLost, initialPruned, checkConsent, expectedConsentGen, nowUTC)
			if needsClearMissing {
				c.recordTopologyReappearanceDeferredWithConsent(checkConsent, expectedConsentGen, nowUTC)
			}
			return nil, false, nil
		}
		if checkConsent && c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			c.topologyMu.Unlock()
			return nil, false, nil
		}
		if needsClearMissing {
			// Validated reappearance observed under RLock: mark cleared before
			// rechecking so a second deletion between locks gets today's date.
			c.setTopologyTallyMissing(false)
			c.setTopologyMissingClearedInMemory(true)
		}
		recheckData, recheckErr := c.loadInfrastructureMapTopologyTallyLocked()
		if recheckErr == nil && recheckData != nil {
			if lostDay, lostPruned, stillRegressed := c.detectTopologyRegression(recheckData, cutoff); stillRegressed {
				if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, nowUTC); sidecarErr != nil {
					c.retainTopologyRegressionRetryWithConsent(lostDay, lostPruned, checkConsent, expectedConsentGen)
				}
				if needsClearMissing {
					if postData, transferred, clearErr := c.clearTopologyTallyMissingWithDataLocked(recheckData, nowUTC); clearErr == nil {
						if postData != nil {
							recheckData = postData
						}
						effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, transferred)
					} else {
						c.retainTopologyClearMissingRetryWithConsent(checkConsent, expectedConsentGen)
					}
				}
				degraded = c.topologyTallyDegradedInWindowLocked(startDay)
				effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, c.topologyPrunedBefore)
				effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, recheckData.PrunedBefore)
				if diskState, diskErr := c.loadTopologyDegradedLocked(); diskErr == nil {
					effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, diskState.prunedBefore)
				}
				c.topologyMu.Unlock()
				if degraded || (isValidTopologyDayKey(effectivePrunedBefore) && startDay < effectivePrunedBefore) {
					return nil, false, nil
				}
				return recheckData, true, nil
			}
			// Recompute degradation and pruning boundary under the same write
			// lock as recheckData so a concurrent writer's newly recorded loss
			// watermark is never paired with stale pre-recheck availability.
			data = recheckData
			degraded = c.topologyTallyDegradedInWindowLocked(startDay)
			effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, c.topologyPrunedBefore)
			effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, recheckData.PrunedBefore)
			if diskState, diskErr := c.loadTopologyDegradedLocked(); diskErr == nil {
				effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, diskState.prunedBefore)
			}
		} else if errors.Is(recheckErr, os.ErrNotExist) {
			if sidecarErr := c.recordTopologyDegradedLocked(day, 0, true, nowUTC); sidecarErr != nil {
				c.retainTopologyMissingRetryWithConsent(day, checkConsent, expectedConsentGen)
			}
			c.topologyMu.Unlock()
			return nil, false, recheckErr
		} else if recheckErr != nil {
			c.topologyMu.Unlock()
			return nil, false, recheckErr
		}
		c.topologyMu.Unlock()
	}

	if errors.Is(err, os.ErrNotExist) {
		if !c.topologyMu.TryLock() {
			c.recordTopologyDeletionDeferredWithConsent(checkConsent, expectedConsentGen, nowUTC)
			return nil, false, err
		}
		defer c.topologyMu.Unlock()
		if checkConsent && c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			return nil, false, err
		}
		if sidecarErr := c.recordTopologyDegradedLocked(day, 0, true, nowUTC); sidecarErr != nil {
			c.retainTopologyMissingRetryWithConsent(day, checkConsent, expectedConsentGen)
		}
		if recheckData, recheckErr := c.loadInfrastructureMapTopologyTallyLocked(); recheckErr == nil && recheckData != nil {
			if lostDay, lostPruned, regressedOnRecheck := c.detectTopologyRegression(recheckData, cutoff); regressedOnRecheck {
				if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, nowUTC); sidecarErr != nil {
					c.retainTopologyRegressionRetryWithConsent(lostDay, lostPruned, checkConsent, expectedConsentGen)
				}
			}
			c.noteTopologyHighWaterDay(recheckData)
			if _, _, clearErr := c.clearTopologyTallyMissingWithDataLocked(recheckData, nowUTC); clearErr != nil {
				c.retainTopologyClearMissingRetryWithConsent(checkConsent, expectedConsentGen)
			}
		}
		return nil, false, err
	}
	if err == nil && needsClearMissing {
		if !c.topologyMu.TryLock() {
			c.recordTopologyReappearanceDeferredWithConsent(checkConsent, expectedConsentGen, nowUTC)
			return nil, false, nil
		}
		if checkConsent && c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			c.topologyMu.Unlock()
			return nil, false, nil
		}
		// The first read under RLock already validated a restored tally on disk.
		// Record that validated reappearance before rechecking so a second
		// deletion between RLock and Lock is tracked as a new distinct absence.
		c.setTopologyTallyMissing(false)
		c.setTopologyMissingClearedInMemory(true)
		recheckData, recheckErr := c.loadInfrastructureMapTopologyTallyLocked()
		if recheckErr == nil && recheckData != nil {
			if lostDay, lostPruned, regressedOnRecheck := c.detectTopologyRegression(recheckData, cutoff); regressedOnRecheck {
				if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, nowUTC); sidecarErr != nil {
					c.retainTopologyRegressionRetryWithConsent(lostDay, lostPruned, checkConsent, expectedConsentGen)
				}
			}
			c.noteTopologyHighWaterDay(recheckData)
			// Pass the exact recheckData just checked for regression so no third
			// disk read can silently swap in a regressed file before transfer.
			postTransferData, transferredPrunedBefore, clearErr := c.clearTopologyTallyMissingWithDataLocked(recheckData, nowUTC)
			if clearErr != nil {
				c.retainTopologyClearMissingRetryWithConsent(checkConsent, expectedConsentGen)
			}
			if postTransferData != nil {
				data = postTransferData
			} else {
				data = recheckData
			}
			effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, transferredPrunedBefore)
			effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, c.topologyPrunedBefore)
			effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, data.PrunedBefore)
			if diskState, diskErr := c.loadTopologyDegradedLocked(); diskErr == nil {
				effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, diskState.prunedBefore)
			}
			degraded = c.topologyTallyDegradedInWindowLocked(startDay)
		} else if errors.Is(recheckErr, os.ErrNotExist) {
			if sidecarErr := c.recordTopologyDegradedLocked(day, 0, true, nowUTC); sidecarErr != nil {
				c.retainTopologyMissingRetryWithConsent(day, checkConsent, expectedConsentGen)
			}
			c.topologyMu.Unlock()
			return nil, false, recheckErr
		} else {
			c.topologyMu.Unlock()
			return nil, false, recheckErr
		}
		c.topologyMu.Unlock()
	}
	if degraded {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	effectivePrunedBefore = maxTopologyDay(effectivePrunedBefore, data.PrunedBefore)
	if isValidTopologyDayKey(effectivePrunedBefore) && startDay < effectivePrunedBefore {
		return nil, false, nil
	}
	return data, true, nil
}

// RecordInfrastructureMapTopologyReadDay marks the UTC day of a completed
// external live GET /api/agent/topology read idempotently in its dedicated
// tally file. EnsureInfrastructureMapTopologyTally owns fresh initialization:
// if the tally file is missing at runtime, recording fails without creating a
// replacement empty tally and persists a history_lost_day marker so even a
// subsequent restart keeps coverage unavailable until affected days leave the
// reporting window. On any successful write after storage recovery, all
// outstanding in-window failed days are reconciled into the committed tally
// and any expired-only valid sidecar is cleaned up without rewriting identical
// sidecar content on duplicate polls.
func (c *ConfigPersistence) RecordInfrastructureMapTopologyReadDay(now time.Time, cli, mcp, anonymized bool) error {
	return c.recordInfrastructureMapTopologyReadDay(now, cli, mcp, anonymized, false, 0)
}

// RecordInfrastructureMapTopologyReadDayWithConsentGen marks the UTC day only
// after re-confirming effective consent at expectedConsentGen once startup init
// finishes and topologyMu is acquired, so an opt-out while waiting discards the
// queued marker without writing primary tally or sidecar state to disk.
func (c *ConfigPersistence) RecordInfrastructureMapTopologyReadDayWithConsentGen(now time.Time, cli, mcp, anonymized bool, expectedConsentGen uint64) error {
	return c.recordInfrastructureMapTopologyReadDay(now, cli, mcp, anonymized, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordInfrastructureMapTopologyReadDay(now time.Time, cli, mcp, anonymized bool, checkConsent bool, expectedConsentGen uint64) error {
	if c == nil || c.configDir == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	day := topologyDayKey(now)
	cutoff := topologyDayKey(now.AddDate(0, 0, -infrastructureMapTopologyRetentionDays))

	reqMask := topologyTallyBitRead
	if cli {
		reqMask |= topologyTallyBitCLI
	}
	if mcp {
		reqMask |= topologyTallyBitMCP
	}
	if anonymized {
		reqMask |= topologyTallyBitAnonymized
	}

	// Wait for background startup EnsureInfrastructureMapTopologyTally to
	// complete so a first read on a fresh install never beats initialization
	// and falsely treats the initial missing file as a runtime deletion.
	c.waitTopologyInitDone()

	c.topologyMu.Lock()
	defer c.topologyMu.Unlock()

	if checkConsent {
		switch c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) {
		case topologyConsentDenied:
			return nil
		case topologyConsentIndeterminate:
			c.RecordInfrastructureMapTopologyRequestLossWithConsentGen(now, expectedConsentGen)
			return nil
		}
	}

	data, err := c.loadInfrastructureMapTopologyTallyLocked()
	if err != nil {
		if checkConsent {
			switch c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) {
			case topologyConsentDenied:
				return nil
			case topologyConsentIndeterminate:
				c.retainTopologyFailedDayRetryWithConsentGen(day, reqMask, true, expectedConsentGen)
				return err
			}
		}
		if sidecarErr := c.recordTopologyDegradedWithOptionsLocked(day, reqMask, errors.Is(err, os.ErrNotExist), checkConsent, now); sidecarErr != nil {
			c.retainTopologyFailedDayRetryWithConsentGen(day, reqMask, checkConsent, expectedConsentGen)
			if errors.Is(err, os.ErrNotExist) {
				c.retainTopologyMissingRetryWithConsent(day, checkConsent, expectedConsentGen)
			}
		}
		return err
	}
	changed := false
	// Detect any external rollback/restore (earlier LastSaved, regressed
	// pruned_before, or lost same-day/in-window activity markers) BEFORE this
	// write advances LastSaved and could otherwise hide the loss.
	if lostDay, lostPruned, regressed := c.detectTopologyRegression(data, cutoff); regressed {
		allowRegressionSidecar := true
		if checkConsent && c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			allowRegressionSidecar = false
		}
		if allowRegressionSidecar {
			if sidecarErr := c.recordTopologyWatermarkRegressionLocked(lostDay, lostPruned, now); sidecarErr != nil {
				c.retainTopologyRegressionRetryWithConsent(lostDay, lostPruned, checkConsent, expectedConsentGen)
			}
		}
		if lostPruned != "" {
			if updated := maxTopologyDay(data.PrunedBefore, lostPruned); updated != data.PrunedBefore {
				data.PrunedBefore = updated
				changed = true
			}
		}
	}
	// A valid tally has been decoded on disk; end any ongoing-absence state
	// immediately so even if the subsequent tally write fails, a later deletion
	// is recorded as a distinct absence rather than inheriting an older date.
	c.setTopologyTallyMissing(false)
	c.setTopologyMissingClearedInMemory(true)
	c.noteTopologyHighWaterDay(data)

	diskState, diskErr := c.loadTopologyDegradedLocked()
	outstanding := make(map[string]uint8)
	if diskErr == nil {
		for d, m := range diskState.failedDays {
			if m != 0 && isValidTopologyDayKey(d) && d >= cutoff {
				outstanding[d] |= m & topologyTallyAllBitsMask
			}
		}
	}
	for d, m := range c.topologyFailedDays {
		if m != 0 && isValidTopologyDayKey(d) && d >= cutoff {
			outstanding[d] |= m & topologyTallyAllBitsMask
		}
	}
	activeLostDay := maxTopologyDay(diskState.historyLostDay, c.topologyHistoryLostDay)
	activeLostDay = maxTopologyDay(activeLostDay, c.maxTopologyInMemoryFailedDaySince(cutoff))
	if activeLostDay != "" && activeLostDay < cutoff {
		activeLostDay = ""
	}
	if activeLostDay != "" {
		c.topologyHistoryLostDay = maxTopologyDay(c.topologyHistoryLostDay, activeLostDay)
	}

	if applyTopologyMaskToDay(data, day, reqMask) {
		changed = true
	}
	for failedDay, failedMask := range outstanding {
		if applyTopologyMaskToDay(data, failedDay, failedMask) {
			changed = true
		}
	}
	transferPrunedBefore := c.topologyPrunedBefore
	if diskErr == nil {
		transferPrunedBefore = maxTopologyDay(transferPrunedBefore, diskState.prunedBefore)
		if topologyDegradedHasExpiredMarkers(diskState, c.topologyFailedDays, c.topologyHistoryLostDay, cutoff) {
			transferPrunedBefore = maxTopologyDay(transferPrunedBefore, cutoff)
		}
	}
	if transferPrunedBefore != "" {
		if updated := maxTopologyDay(data.PrunedBefore, transferPrunedBefore); updated != data.PrunedBefore {
			data.PrunedBefore = updated
			changed = true
		}
	}

	if changed {
		if hook := loadBeforeTopologyPrimaryWriteHook(); hook != nil {
			hook()
		}
		if checkConsent {
			switch c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) {
			case topologyConsentDenied:
				return nil
			case topologyConsentIndeterminate:
				c.RecordInfrastructureMapTopologyRequestLossWithConsentGen(now, expectedConsentGen)
				return nil
			}
		}
		if err := c.writeInfrastructureMapTopologyTallyLocked(data, now); err != nil {
			if checkConsent {
				switch c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) {
				case topologyConsentDenied:
					return nil
				case topologyConsentIndeterminate:
					c.retainTopologyFailedDayRetryWithConsentGen(day, reqMask, true, expectedConsentGen)
					return err
				}
			}
			if sidecarErr := c.recordTopologyDegradedWithOptionsLocked(day, reqMask, false, checkConsent, now); sidecarErr != nil {
				c.retainTopologyFailedDayRetryWithConsentGen(day, reqMask, checkConsent, expectedConsentGen)
			}
			return err
		}
	}

	c.setTopologyTallyMissing(false)
	c.setTopologyMissingClearedInMemory(true)
	c.pruneRecoveredTopologyFailedDayRetries(data)
	if diskErr == nil {
		remaining := make(map[string]uint8)
		for failedDay, failedMask := range outstanding {
			persisted := topologyDayBitMask(data, failedDay)
			if (persisted & failedMask) != failedMask {
				remaining[failedDay] = failedMask
			}
		}
		prunedRemaining, normLostDay, normPrunedBefore, normMissing := normalizeTopologyDegradedState(remaining, activeLostDay, "", false, now)
		desiredEmpty := len(prunedRemaining) == 0 && normLostDay == "" && normPrunedBefore == "" && !normMissing
		sameAsDisk := (desiredEmpty && !diskState.filePresent) ||
			(!desiredEmpty && diskState.filePresent &&
				maps.Equal(diskState.failedDays, prunedRemaining) &&
				diskState.historyLostDay == normLostDay &&
				diskState.prunedBefore == normPrunedBefore &&
				diskState.tallyMissing == normMissing)
		if !sameAsDisk && (!checkConsent || c.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) == topologyConsentConfirmed) {
			if err := c.syncTopologyDegradedFileLocked(prunedRemaining, normLostDay, normPrunedBefore, normMissing, now); err == nil {
				if len(prunedRemaining) == 0 {
					c.topologyFailedDays = nil
				} else {
					c.topologyFailedDays = prunedRemaining
				}
				c.topologyHistoryLostDay = normLostDay
				c.topologyPrunedBefore = normPrunedBefore
				c.setTopologyMissingClearedInMemory(false)
			} else {
				log.Warn().Err(err).Msg("Failed to sync infrastructure map topology degraded marker after recovery")
			}
		} else {
			if len(prunedRemaining) == 0 {
				c.topologyFailedDays = nil
			} else {
				c.topologyFailedDays = prunedRemaining
			}
			c.topologyHistoryLostDay = normLostDay
			c.topologyPrunedBefore = normPrunedBefore
			c.setTopologyMissingClearedInMemory(false)
		}
	}
	return nil
}

func (c *ConfigPersistence) pruneRecoveredTopologyFailedDayRetries(data *InfrastructureMapTopologyTallyData) {
	if c == nil || data == nil {
		return
	}
	c.topologyHighWaterMu.Lock()
	defer c.topologyHighWaterMu.Unlock()
	for _, m := range []map[string]topologyFailedDayRetry{c.topologyDirtyFailedDays, c.topologyRetryFailedDays} {
		for d, entry := range m {
			rem := entry.mask &^ topologyDayBitMask(data, d)
			if rem == 0 {
				delete(m, d)
			} else {
				entry.mask = rem
				m[d] = entry
			}
		}
	}
}

var beforeTopologyPrimaryWriteHook atomic.Value

// SetBeforeTopologyPrimaryWriteHookForTest installs a test hook invoked in
// recordInfrastructureMapTopologyReadDay after initial consent confirmation
// and reads, immediately before the pre-write consent recheck and primary write.
func SetBeforeTopologyPrimaryWriteHookForTest(fn func()) {
	if fn == nil {
		beforeTopologyPrimaryWriteHook.Store((func())(nil))
		return
	}
	beforeTopologyPrimaryWriteHook.Store(fn)
}

func loadBeforeTopologyPrimaryWriteHook() func() {
	if fn, ok := beforeTopologyPrimaryWriteHook.Load().(func()); ok {
		return fn
	}
	return nil
}

var beforeTopologyDrainerLockHook atomic.Value

// SetBeforeTopologyDrainerLockHookForTest installs a test hook invoked in
// drainTopologyDirtyLoss immediately before acquiring c.topologyMu.Lock().
func SetBeforeTopologyDrainerLockHookForTest(fn func()) {
	if fn == nil {
		beforeTopologyDrainerLockHook.Store((func())(nil))
		return
	}
	beforeTopologyDrainerLockHook.Store(fn)
}

func loadBeforeTopologyDrainerLockHook() func() {
	if fn, ok := beforeTopologyDrainerLockHook.Load().(func()); ok {
		return fn
	}
	return nil
}
