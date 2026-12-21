package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rs/zerolog/log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

const reportingActivityFile = "reporting_activity.json"
const maxReportingActivityFileSizeBytes int64 = 4 * 1024 * 1024
const maxReportingActivitySchedules = 512
const maxReportingActivityPeriodsPerSchedule = 256
const reportingActivityLimit = 100000

// The array order is fixed by ReportingActivityKindIndex, never by user input.
// Daily buckets retain counts only. Opaque period markers stay local and use
// the same encryption boundary as report schedule configuration.
type ReportingActivityCounts struct {
	Generated           [4]int `json:"generated"`
	Successful          [4]int `json:"successful_periods"`
	Repeated            [4]int `json:"repeat_periods"`
	Saved               int    `json:"saved"`
	EmailAccepted       int    `json:"email_accepted"`
	DeliveryFailed      int    `json:"delivery_failed"`
	DeliveryUnconfirmed int    `json:"delivery_unconfirmed"`
	DataComplete        int    `json:"data_complete"`
	DataIncomplete      int    `json:"data_incomplete"`
	DataUnavailable     int    `json:"data_unavailable"`
}

type ReportingActivitySummary struct {
	ActiveDays      [4]int
	Available       bool
	ObservationDays int
	Counts          ReportingActivityCounts
}

type ReportingActivityEvent struct {
	At        time.Time
	Kind      string
	Event     string
	DataState string
	// Only SHA-256 tokens are accepted here. No raw schedule/tenant identifier,
	// report period, recipient, scope or contents are retained in this tally.
	ScheduleKey string
	PeriodKey   string
}

type reportingActivityStore struct {
	Version           int                                `json:"version"`
	ObservedSince     string                             `json:"observed_since"`
	DedupEvictedUntil string                             `json:"dedup_evicted_until,omitempty"`
	Daily             map[string]ReportingActivityCounts `json:"daily"`
	Periods           map[string]map[string]string       `json:"periods"`
}

func markReportingDedupEvicted(store *reportingActivityStore, now time.Time) {
	if store == nil {
		return
	}
	until := now.UTC().AddDate(0, 0, 90).Format(time.DateOnly)
	if store.DedupEvictedUntil < until {
		store.DedupEvictedUntil = until
	}
}

var reportingActivityToken = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ReportingActivityKindIndex(kind string) (int, bool) {
	switch kind {
	case ReportScheduleKindResources:
		return 0, true
	case ReportScheduleKindVMInventory:
		return 1, true
	case ReportScheduleKindBackupHealth:
		return 2, true
	case ReportScheduleKindPatrolDigest:
		return 3, true
	default:
		return 0, false
	}
}

func (c *ConfigPersistence) loadReportingActivityLocked(now time.Time, allowOversizedReset bool) (*reportingActivityStore, error) {
	store, _, err := c.loadReportingActivityWithExistsLocked(now, allowOversizedReset)
	return store, err
}

func (c *ConfigPersistence) loadReportingActivityWithExistsLocked(now time.Time, allowOversizedReset bool) (*reportingActivityStore, bool, error) {
	store := &reportingActivityStore{Version: 1, ObservedSince: now.UTC().Format(time.DateOnly), Daily: map[string]ReportingActivityCounts{}, Periods: map[string]map[string]string{}}
	raw, err := readLimitedRegularFileFS(c.fs, filepath.Join(c.configDir, reportingActivityFile), maxReportingActivityFileSizeBytes)
	if os.IsNotExist(err) {
		return store, false, nil
	}
	if err != nil {
		if allowOversizedReset && errors.Is(err, ErrFileTooLarge) {
			log.Warn().Err(err).Str("file", filepath.Join(c.configDir, reportingActivityFile)).Msg("Resetting oversized reporting activity store to recover within size limit")
			markReportingDedupEvicted(store, now)
			return store, true, nil
		}
		return nil, false, err
	}
	if c.crypto != nil {
		raw, err = c.crypto.Decrypt(raw)
		if err != nil {
			return nil, true, fmt.Errorf("decrypt reporting activity: %w", err)
		}
	}
	// Defaults apply only to a genuinely absent file. An incomplete existing
	// file must not become apparently measured zero usage.
	store = &reportingActivityStore{}
	if err := json.Unmarshal(raw, store); err != nil {
		return nil, true, err
	}
	if store.Version != 1 {
		return nil, true, fmt.Errorf("unsupported reporting activity version")
	}
	if _, err := time.Parse(time.DateOnly, store.ObservedSince); err != nil {
		return nil, true, fmt.Errorf("invalid reporting observation day")
	}
	if store.Daily == nil || store.Periods == nil {
		return nil, true, fmt.Errorf("incomplete reporting activity store")
	}
	return store, true, nil
}

func pruneReportingActivity(store *reportingActivityStore, now time.Time) {
	day := now.UTC().Format(time.DateOnly)
	first := now.UTC().AddDate(0, 0, -29).Format(time.DateOnly)
	previous := now.UTC().AddDate(0, 0, -90).Format(time.DateOnly)
	if store.ObservedSince > day {
		store.ObservedSince = day
	}
	if store.DedupEvictedUntil != "" {
		if _, err := time.Parse(time.DateOnly, store.DedupEvictedUntil); err != nil {
			markReportingDedupEvicted(store, now)
		} else if day > store.DedupEvictedUntil {
			store.DedupEvictedUntil = ""
		}
	}
	for date := range store.Daily {
		if _, err := time.Parse(time.DateOnly, date); err != nil || date < first || date > day {
			delete(store.Daily, date)
		}
	}
	for key, periods := range store.Periods {
		if !reportingActivityToken.MatchString(key) {
			delete(store.Periods, key)
			continue
		}
		for period, date := range periods {
			if _, err := time.Parse(time.DateOnly, date); err != nil || date < previous || date > day || !reportingActivityToken.MatchString(period) {
				delete(periods, period)
			}
		}
		if len(periods) == 0 {
			delete(store.Periods, key)
			continue
		}
		if len(periods) > maxReportingActivityPeriodsPerSchedule {
			trimReportingActivityPeriodMap(periods, maxReportingActivityPeriodsPerSchedule)
			markReportingDedupEvicted(store, now)
		}
	}
	if len(store.Periods) > maxReportingActivitySchedules {
		trimReportingActivitySchedules(store.Periods, maxReportingActivitySchedules)
		markReportingDedupEvicted(store, now)
	}
}

func trimReportingActivityPeriodMap(periods map[string]string, limit int) {
	type entry struct {
		k, d string
	}
	entries := make([]entry, 0, len(periods))
	for k, d := range periods {
		entries = append(entries, entry{k: k, d: d})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].d != entries[j].d {
			return entries[i].d < entries[j].d
		}
		return entries[i].k < entries[j].k
	})
	for i := 0; i < len(entries)-limit; i++ {
		delete(periods, entries[i].k)
	}
}

func trimReportingActivitySchedules(schedules map[string]map[string]string, limit int) {
	type schedEntry struct {
		k      string
		newest string
	}
	entries := make([]schedEntry, 0, len(schedules))
	for k, periods := range schedules {
		newest := ""
		for _, d := range periods {
			if d > newest {
				newest = d
			}
		}
		entries = append(entries, schedEntry{k: k, newest: newest})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].newest != entries[j].newest {
			return entries[i].newest < entries[j].newest
		}
		return entries[i].k < entries[j].k
	})
	for i := 0; i < len(entries)-limit; i++ {
		delete(schedules, entries[i].k)
	}
}

func (c *ConfigPersistence) encodeReportingActivityLocked(store *reportingActivityStore) ([]byte, error) {
	raw, err := json.Marshal(store)
	if err != nil {
		return nil, err
	}
	if c.crypto != nil {
		raw, err = c.crypto.Encrypt(raw)
		if err != nil {
			return nil, err
		}
	}
	return raw, nil
}

func (c *ConfigPersistence) saveReportingActivityLocked(store *reportingActivityStore, now time.Time) error {
	raw, err := c.encodeReportingActivityLocked(store)
	if err != nil {
		return err
	}
	for int64(len(raw)) > maxReportingActivityFileSizeBytes && len(store.Periods) > 0 {
		nextLimit := len(store.Periods) / 2
		if nextLimit == 0 {
			clear(store.Periods)
		} else {
			trimReportingActivitySchedules(store.Periods, nextLimit)
		}
		markReportingDedupEvicted(store, now)
		raw, err = c.encodeReportingActivityLocked(store)
		if err != nil {
			return err
		}
	}
	if int64(len(raw)) > maxReportingActivityFileSizeBytes {
		return fmt.Errorf("%w: reporting activity payload is %d bytes", ErrFileTooLarge, len(raw))
	}
	if err := c.fs.MkdirAll(c.configDir, 0700); err != nil {
		return err
	}
	return c.writeConfigFileLocked(filepath.Join(c.configDir, reportingActivityFile), raw, 0600)
}

func reportingCountIncrement(value *int) {
	if *value < 0 {
		*value = 0
	}
	if *value < reportingActivityLimit {
		*value++
	}
}

// RecordReportingActivity stores only closed kinds/outcomes and local opaque
// deduplication tokens. Repeated successes require another distinct reporting
// period on the same saved schedule, observed in the preceding 90 days. This
// allows monthly schedules to qualify without mistaking retries for reuse.
func (c *ConfigPersistence) RecordReportingActivity(event ReportingActivityEvent) error {
	_, err := c.recordReportingActivity(nil, event, false, 0)
	return err
}

// RecordReportingActivityWithRootConsent records reporting activity ONLY inside
// AcquireRootActivityConsentBarrier after re-confirming root telemetry consent
// at expectedConsentGen (strict lock order: c.mu -> root.activityConsentMu ->
// root.telemetryWriteMu -> c.fsMu).
func (c *ConfigPersistence) RecordReportingActivityWithRootConsent(root *ConfigPersistence, event ReportingActivityEvent, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordReportingActivity(root, event, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordReportingActivity(root *ConfigPersistence, event ReportingActivityEvent, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if c == nil || c.configDir == "" || event.At.IsZero() {
		return false, nil
	}
	index, ok := ReportingActivityKindIndex(event.Kind)
	if !ok {
		return false, fmt.Errorf("unrecognized reporting activity kind")
	}
	switch event.Event {
	case "generated", "saved", "email_accepted", "delivery_failed", "delivery_unconfirmed", "successful_period":
	default:
		return false, fmt.Errorf("unrecognized reporting activity outcome")
	}
	if event.Event == "successful_period" && (!reportingActivityToken.MatchString(event.ScheduleKey) || !reportingActivityToken.MatchString(event.PeriodKey)) {
		return false, fmt.Errorf("invalid reporting period marker")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if checkConsent {
		consentOwner := root
		if consentOwner == nil {
			consentOwner = c
		}
		releaseActivityBarrier := AcquireRootActivityConsentBarrier(consentOwner.configDir)
		defer releaseActivityBarrier()
		if consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			return false, nil
		}
	}
	store, err := c.loadReportingActivityLocked(event.At, true)
	if err != nil {
		return false, err
	}
	// Concurrent completions can arrive out of order across midnight. Prune
	// against the newest retained day rather than deleting a later completion.
	anchor := event.At.UTC()
	for day := range store.Daily {
		if retained, err := time.Parse(time.DateOnly, day); err == nil && retained.After(anchor) {
			anchor = retained
		}
	}
	pruneReportingActivity(store, anchor)
	day := event.At.UTC().Format(time.DateOnly)
	if day < anchor.AddDate(0, 0, -29).Format(time.DateOnly) {
		return false, nil
	}
	if day < store.ObservedSince {
		store.ObservedSince = day
	}
	counts := store.Daily[day]
	switch event.Event {
	case "generated":
		reportingCountIncrement(&counts.Generated[index])
		switch event.DataState {
		case "complete":
			reportingCountIncrement(&counts.DataComplete)
		case "partial", "incomplete":
			reportingCountIncrement(&counts.DataIncomplete)
		case "unavailable":
			reportingCountIncrement(&counts.DataUnavailable)
		}
	case "saved":
		reportingCountIncrement(&counts.Saved)
	case "email_accepted":
		reportingCountIncrement(&counts.EmailAccepted)
	case "delivery_failed":
		reportingCountIncrement(&counts.DeliveryFailed)
	case "delivery_unconfirmed":
		reportingCountIncrement(&counts.DeliveryUnconfirmed)
	case "successful_period":
		periods := store.Periods[event.ScheduleKey]
		if periods == nil {
			periods = map[string]string{}
			store.Periods[event.ScheduleKey] = periods
		}
		if _, seen := periods[event.PeriodKey]; !seen {
			if len(periods) > 0 {
				reportingCountIncrement(&counts.Repeated[index])
			}
			reportingCountIncrement(&counts.Successful[index])
			periods[event.PeriodKey] = day
		}
	}
	store.Daily[day] = counts
	if err := c.saveReportingActivityLocked(store, anchor); err != nil {
		return false, err
	}
	return true, nil
}

func reportingCountAdd(dst *int, value int) {
	if value <= 0 {
		return
	}
	if value > reportingActivityLimit {
		value = reportingActivityLimit
	}
	if *dst > reportingActivityLimit-value {
		*dst = reportingActivityLimit
	} else {
		*dst += value
	}
}

// ReportingActivitySnapshot returns aggregate counts for the current UTC day
// and previous 29 UTC days. An unreadable tally is unavailable, never evidence
// of zero usage. The first observation day is persisted even before first use.
func (c *ConfigPersistence) ReportingActivitySnapshot(now time.Time) (ReportingActivitySummary, error) {
	return c.reportingActivitySnapshot(now, false, false, 0)
}

// ReportingActivitySnapshotWithConsentGen persists pruned/initialized reporting
// activity ONLY inside AcquireTelemetryDiskWriteBarrier after re-confirming
// disk+generation consent at expectedConsentGen (strict lock order: c.mu ->
// root.telemetryWriteMu -> c.fsMu), so a background snapshot paused during
// opt-out can never create or rewrite reporting_activity.json after opt-out.
func (c *ConfigPersistence) ReportingActivitySnapshotWithConsentGen(now time.Time, expectedConsentGen uint64) (ReportingActivitySummary, error) {
	return c.reportingActivitySnapshot(now, false, true, expectedConsentGen)
}

// ReportingActivitySnapshotReadOnly reads reporting activity without ever
// creating or mutating reporting_activity.json on disk. Used by Settings
// telemetry preview and opted-out snapshots so preview writes zero bytes.
func (c *ConfigPersistence) ReportingActivitySnapshotReadOnly(now time.Time) (ReportingActivitySummary, error) {
	return c.reportingActivitySnapshot(now, true, false, 0)
}

func (c *ConfigPersistence) reportingActivitySnapshot(now time.Time, readOnly, checkConsent bool, expectedConsentGen uint64) (ReportingActivitySummary, error) {
	var result ReportingActivitySummary
	if c == nil || c.configDir == "" {
		return result, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Strict lock order: c.systemSettingsMu -> ... -> c.mu -> root.telemetryWriteMu -> c.fsMu.
	canWrite := !readOnly
	var releaseBarrier func()
	if canWrite && checkConsent {
		releaseBarrier = AcquireTelemetryDiskWriteBarrier(c.configDir)
		defer releaseBarrier()
		if !ConfirmTelemetryDiskConsentAtGen(c.configDir, expectedConsentGen) {
			canWrite = false
		}
	}
	store, existed, err := c.loadReportingActivityWithExistsLocked(now, false)
	if err != nil {
		return result, err
	}
	if !canWrite && !existed {
		return result, nil
	}
	pruneReportingActivity(store, now)
	if canWrite {
		if err := c.saveReportingActivityLocked(store, now); err != nil {
			return result, err
		}
	}
	day := now.UTC().Format(time.DateOnly)
	if store.DedupEvictedUntil != "" && day <= store.DedupEvictedUntil {
		// Deduplication evidence was evicted within the active 90-day window.
		// Fail closed as unavailable until the lost history ages out rather than
		// reporting potentially double-counted or under-classified repeat counts.
		return ReportingActivitySummary{}, nil
	}
	start, _ := time.Parse(time.DateOnly, store.ObservedSince)
	end, _ := time.Parse(time.DateOnly, day)
	result.Available = true
	result.ObservationDays = int(end.Sub(start)/(24*time.Hour)) + 1
	if result.ObservationDays > 30 {
		result.ObservationDays = 30
	}
	for _, daily := range store.Daily {
		for i := range daily.Generated {
			if daily.Generated[i] > 0 {
				result.ActiveDays[i]++
			}
			reportingCountAdd(&result.Counts.Generated[i], daily.Generated[i])
			reportingCountAdd(&result.Counts.Successful[i], daily.Successful[i])
			reportingCountAdd(&result.Counts.Repeated[i], daily.Repeated[i])
		}
		reportingCountAdd(&result.Counts.Saved, daily.Saved)
		reportingCountAdd(&result.Counts.EmailAccepted, daily.EmailAccepted)
		reportingCountAdd(&result.Counts.DeliveryFailed, daily.DeliveryFailed)
		reportingCountAdd(&result.Counts.DeliveryUnconfirmed, daily.DeliveryUnconfirmed)
		reportingCountAdd(&result.Counts.DataComplete, daily.DataComplete)
		reportingCountAdd(&result.Counts.DataIncomplete, daily.DataIncomplete)
		reportingCountAdd(&result.Counts.DataUnavailable, daily.DataUnavailable)
	}
	return result, nil
}
