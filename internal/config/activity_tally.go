package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	maxActivityTallyFileSizeBytes int64 = 1 * 1024 * 1024
	activityTallyRetentionDays          = 31
)

// activityTally describes one local file of daily counts for a closed set of
// browser-session milestones. Anything outside the set is refused on write and
// dropped on read, so the file can never become an event or content sink.
type activityTally struct {
	name       string
	fileName   string
	version    int
	activities map[string]struct{}
}

// ActivityTallyData stores only daily counts. It never receives a resource,
// name, address, network, user, browser or other event-level identifier.
type ActivityTallyData struct {
	Version   int       `json:"version"`
	LastSaved time.Time `json:"last_saved"`
	// Daily maps a milestone to its count per UTC day (YYYY-MM-DD).
	Daily map[string]map[string]int `json:"daily,omitempty"`
}

func activityTallyDayKey(at time.Time) string {
	return at.UTC().Format("2006-01-02")
}

// CountSince totals one milestone from the UTC day of since onwards.
func (data *ActivityTallyData) CountSince(activity string, since time.Time) int {
	if data == nil {
		return 0
	}
	sinceDay := activityTallyDayKey(since)
	total := 0
	for day, count := range data.Daily[activity] {
		if day >= sinceDay && count > 0 {
			total += count
		}
	}
	return total
}

func (t activityTally) has(activity string) bool {
	_, ok := t.activities[activity]
	return ok
}

func (t activityTally) path(c *ConfigPersistence) string {
	return filepath.Join(c.configDir, t.fileName)
}

func (t activityTally) load(c *ConfigPersistence) *ActivityTallyData {
	if c == nil || c.configDir == "" {
		return &ActivityTallyData{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return t.loadLocked(c)
}

func (t activityTally) loadLocked(c *ConfigPersistence) *ActivityTallyData {
	data := &ActivityTallyData{Version: t.version}
	if raw, err := readLimitedRegularFileFS(c.fs, t.path(c), maxActivityTallyFileSizeBytes); err == nil && len(raw) > 0 {
		decoded := &ActivityTallyData{}
		if err := json.Unmarshal(raw, decoded); err == nil {
			data = decoded
		} else {
			log.Warn().Err(err).Msgf("Discarding unreadable %s activity tally", t.name)
		}
	}
	if data.Daily == nil {
		data.Daily = make(map[string]map[string]int, len(t.activities))
	}
	for activity := range data.Daily {
		if !t.has(activity) {
			delete(data.Daily, activity)
		}
	}
	return data
}

func (t activityTally) prune(data *ActivityTallyData, now time.Time) {
	cutoff := activityTallyDayKey(now.UTC().AddDate(0, 0, -activityTallyRetentionDays))
	for _, daily := range data.Daily {
		for day := range daily {
			if day < cutoff {
				delete(daily, day)
			}
		}
	}
}

// record counts one milestone for the day in c's directory. With checkConsent
// it holds locks in the canonical import order (c.mu -> root.activityConsentMu)
// and confirms root's telemetry consent at expectedConsentGen before reading and
// again before publishing. It reports whether the count was saved.
func (t activityTally) record(c, root *ConfigPersistence, activity string, now time.Time, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if !t.has(activity) {
		return false, fmt.Errorf("unknown %s activity", t.name)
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

	data := t.loadLocked(c)
	if data.Daily[activity] == nil {
		data.Daily[activity] = make(map[string]int, activityTallyRetentionDays)
	}
	data.Daily[activity][activityTallyDayKey(now)]++

	t.prune(data, now)
	data.Version = t.version
	data.LastSaved = now
	encoded, err := json.Marshal(data)
	if err != nil {
		return false, fmt.Errorf("encode %s activity tally: %w", t.name, err)
	}

	if consentOwner != nil && consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
		return false, nil
	}

	path := t.path(c)
	if err := c.fs.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create %s activity tally directory: %w", t.name, err)
	}
	if err := writeConfigFileAtomic(c.fs, path, encoded, 0o600); err != nil {
		return false, fmt.Errorf("commit %s activity tally: %w", t.name, err)
	}
	return true, nil
}
