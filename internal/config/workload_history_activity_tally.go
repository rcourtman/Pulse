package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	WorkloadHistoryActivityPreview         = "preview"
	WorkloadHistoryActivityScrub           = "scrub"
	WorkloadHistoryActivityRangeChange     = "range_change"
	WorkloadHistoryActivityDetailsSelected = "details_selected"

	workloadHistoryActivityTallyFileName = "workload_history_activity_tally.json"
	workloadHistoryActivityTallyVersion  = 1
	workloadHistoryActivityRetentionDays = 31
)

// WorkloadHistoryActivityTallyData stores only daily counts for four closed,
// session-deduplicated UI milestones. It never receives a user, guest, route,
// browser, coordinate, duration, or other event-level identifier.
type WorkloadHistoryActivityTallyData struct {
	Version       int            `json:"version"`
	LastSaved     time.Time      `json:"last_saved"`
	DailyPreviews map[string]int `json:"daily_previews,omitempty"`
	DailyScrubs   map[string]int `json:"daily_scrubs,omitempty"`
	DailyRanges   map[string]int `json:"daily_range_changes,omitempty"`
	DailyDetails  map[string]int `json:"daily_details_selected,omitempty"`
}

func workloadHistoryActivityDayKey(at time.Time) string {
	return at.UTC().Format("2006-01-02")
}

func workloadHistoryActivityCountSince(daily map[string]int, since time.Time) int {
	sinceDay := workloadHistoryActivityDayKey(since)
	total := 0
	for day, count := range daily {
		if day >= sinceDay {
			total += count
		}
	}
	return total
}

func (data *WorkloadHistoryActivityTallyData) PreviewsSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return workloadHistoryActivityCountSince(data.DailyPreviews, since)
}

func (data *WorkloadHistoryActivityTallyData) ScrubsSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return workloadHistoryActivityCountSince(data.DailyScrubs, since)
}

func (data *WorkloadHistoryActivityTallyData) RangeChangesSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return workloadHistoryActivityCountSince(data.DailyRanges, since)
}

func (data *WorkloadHistoryActivityTallyData) DetailsSelectedSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return workloadHistoryActivityCountSince(data.DailyDetails, since)
}

func pruneWorkloadHistoryActivityTally(data *WorkloadHistoryActivityTallyData, now time.Time) {
	if data == nil {
		return
	}
	cutoff := workloadHistoryActivityDayKey(now.UTC().AddDate(0, 0, -workloadHistoryActivityRetentionDays))
	for _, daily := range []map[string]int{
		data.DailyPreviews,
		data.DailyScrubs,
		data.DailyRanges,
		data.DailyDetails,
	} {
		for day := range daily {
			if day < cutoff {
				delete(daily, day)
			}
		}
	}
}

func (c *ConfigPersistence) workloadHistoryActivityTallyPath() string {
	return filepath.Join(c.configDir, workloadHistoryActivityTallyFileName)
}

func (c *ConfigPersistence) loadWorkloadHistoryActivityTallyLocked() *WorkloadHistoryActivityTallyData {
	data := &WorkloadHistoryActivityTallyData{Version: workloadHistoryActivityTallyVersion}
	if raw, err := readLimitedRegularFileFS(c.fs, c.workloadHistoryActivityTallyPath(), maxActivityTallyFileSizeBytes); err == nil && len(raw) > 0 {
		decoded := &WorkloadHistoryActivityTallyData{}
		if err := json.Unmarshal(raw, decoded); err == nil {
			data = decoded
		} else {
			log.Warn().Err(err).Msg("Discarding unreadable workload history activity tally")
		}
	}
	if data.DailyPreviews == nil {
		data.DailyPreviews = make(map[string]int, workloadHistoryActivityRetentionDays)
	}
	if data.DailyScrubs == nil {
		data.DailyScrubs = make(map[string]int, workloadHistoryActivityRetentionDays)
	}
	if data.DailyRanges == nil {
		data.DailyRanges = make(map[string]int, workloadHistoryActivityRetentionDays)
	}
	if data.DailyDetails == nil {
		data.DailyDetails = make(map[string]int, workloadHistoryActivityRetentionDays)
	}
	return data
}

func (c *ConfigPersistence) LoadWorkloadHistoryActivityTally() (*WorkloadHistoryActivityTallyData, error) {
	if c == nil || c.configDir == "" {
		return &WorkloadHistoryActivityTallyData{}, nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loadWorkloadHistoryActivityTallyLocked(), nil
}

// RecordWorkloadHistoryActivity folds one allowlisted, browser-session-level
// milestone into a bounded daily counter. Unknown values are rejected before
// any write so this file can never become an event or content sink.
func (c *ConfigPersistence) RecordWorkloadHistoryActivity(activity string, now time.Time) error {
	_, err := c.recordWorkloadHistoryActivity(nil, activity, now, false, 0)
	return err
}

// RecordWorkloadHistoryActivityWithRootConsent records one allowlisted browser
// workload-history milestone into destination c while holding locks in the
// canonical import order (c.mu -> root.activityConsentMu) and confirming root
// consent at expectedConsentGen before reading and before publishing.
func (c *ConfigPersistence) RecordWorkloadHistoryActivityWithRootConsent(root *ConfigPersistence, activity string, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordWorkloadHistoryActivity(root, activity, now, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordWorkloadHistoryActivity(root *ConfigPersistence, activity string, now time.Time, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	switch activity {
	case WorkloadHistoryActivityPreview,
		WorkloadHistoryActivityScrub,
		WorkloadHistoryActivityRangeChange,
		WorkloadHistoryActivityDetailsSelected:
	default:
		return false, fmt.Errorf("unknown workload history activity")
	}
	if c == nil || c.configDir == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	c.mu.Lock()
	defer c.mu.Unlock()

	var consentOwner *ConfigPersistence
	if checkConsent {
		consentOwner = root
		if consentOwner == nil {
			consentOwner = c
		}
		releaseBarrier := AcquireRootActivityConsentBarrier(consentOwner.configDir)
		defer releaseBarrier()
		if consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			return false, nil
		}
	}

	data := c.loadWorkloadHistoryActivityTallyLocked()
	day := workloadHistoryActivityDayKey(now)
	switch activity {
	case WorkloadHistoryActivityPreview:
		data.DailyPreviews[day]++
	case WorkloadHistoryActivityScrub:
		data.DailyScrubs[day]++
	case WorkloadHistoryActivityRangeChange:
		data.DailyRanges[day]++
	case WorkloadHistoryActivityDetailsSelected:
		data.DailyDetails[day]++
	}

	pruneWorkloadHistoryActivityTally(data, now)
	data.Version = workloadHistoryActivityTallyVersion
	data.LastSaved = now
	encoded, err := json.Marshal(data)
	if err != nil {
		return false, fmt.Errorf("encode workload history activity tally: %w", err)
	}

	if consentOwner != nil && consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
		return false, nil
	}

	path := c.workloadHistoryActivityTallyPath()
	if err := c.fs.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create workload history activity tally directory: %w", err)
	}
	if err := writeConfigFileAtomic(c.fs, path, encoded, 0o600); err != nil {
		return false, fmt.Errorf("commit workload history activity tally: %w", err)
	}
	return true, nil
}
