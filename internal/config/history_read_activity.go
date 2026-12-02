package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const historyReadActivityFile = "history_read_activity.json"

// HistoryReadActivity retains daily counts only. Requests, ranges, metric
// values, resources, actors and individual read timestamps are never stored.
type HistoryReadActivity struct {
	DailySuccessfulReads map[string]int `json:"daily_successful_reads_over_7d"`
}

func (c *ConfigPersistence) loadHistoryReadActivityLocked() (*HistoryReadActivity, error) {
	activity := &HistoryReadActivity{DailySuccessfulReads: map[string]int{}}
	raw, err := readLimitedRegularFileFS(c.fs, filepath.Join(c.configDir, historyReadActivityFile), maxSmallTallyFileSizeBytes)
	if os.IsNotExist(err) {
		return activity, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, activity); err != nil {
		return nil, err
	}
	if activity.DailySuccessfulReads == nil {
		activity.DailySuccessfulReads = map[string]int{}
	}
	return activity, nil
}

// RecordSuccessfulExtendedHistoryRead folds one successfully written response
// containing a genuine metric older than seven days into its UTC-day count.
func (c *ConfigPersistence) RecordSuccessfulExtendedHistoryRead(now time.Time) error {
	_, err := c.recordSuccessfulExtendedHistoryRead(nil, now, false, 0)
	return err
}

// RecordSuccessfulExtendedHistoryReadWithRootConsent persists the extended
// history read count ONLY inside AcquireRootActivityConsentBarrier after
// re-confirming root telemetry consent at expectedConsentGen.
func (c *ConfigPersistence) RecordSuccessfulExtendedHistoryReadWithRootConsent(root *ConfigPersistence, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordSuccessfulExtendedHistoryRead(root, now, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordSuccessfulExtendedHistoryRead(root *ConfigPersistence, now time.Time, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if c == nil || c.configDir == "" {
		return false, nil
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
	activity, err := c.loadHistoryReadActivityLocked()
	if err != nil {
		return false, fmt.Errorf("load history read activity: %w", err)
	}
	day := now.UTC().Format("2006-01-02")
	cutoff := now.UTC().AddDate(0, 0, -30).Format("2006-01-02")
	for retainedDay := range activity.DailySuccessfulReads {
		if retainedDay < cutoff || retainedDay > day {
			delete(activity.DailySuccessfulReads, retainedDay)
		}
	}
	activity.DailySuccessfulReads[day]++
	raw, err := json.Marshal(activity)
	if err != nil {
		return false, err
	}
	path := filepath.Join(c.configDir, historyReadActivityFile)
	if err := c.fs.MkdirAll(c.configDir, 0o700); err != nil {
		return false, err
	}
	if err := writeConfigFileAtomic(c.fs, path, raw, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func (c *ConfigPersistence) CountSuccessfulExtendedHistoryReadsSince(since, now time.Time) int {
	if c == nil || c.configDir == "" {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	activity, err := c.loadHistoryReadActivityLocked()
	if err != nil {
		return 0
	}
	first, last := since.UTC().Format("2006-01-02"), now.UTC().Format("2006-01-02")
	count := 0
	for day, reads := range activity.DailySuccessfulReads {
		if day >= first && day <= last && reads > 0 {
			count += reads
		}
	}
	return count
}
