package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	InfrastructureMapActivityOpen              = "open"
	InfrastructureMapActivityExport            = "export"
	InfrastructureMapActivityExportNamesHidden = "export_names_hidden"

	maxActivityTallyFileSizeBytes          int64 = 1 * 1024 * 1024
	infrastructureMapActivityTallyFileName       = "infrastructure_map_activity_tally.json"
	infrastructureMapActivityTallyVersion        = 1
	infrastructureMapActivityRetentionDays       = 31
)

// infrastructureMapActivities is the closed set this tally will hold. Anything
// else is refused on write and dropped on read.
var infrastructureMapActivities = map[string]struct{}{
	InfrastructureMapActivityOpen:              {},
	InfrastructureMapActivityExport:            {},
	InfrastructureMapActivityExportNamesHidden: {},
}

// IsInfrastructureMapActivity reports whether activity is one of the closed
// map milestones.
func IsInfrastructureMapActivity(activity string) bool {
	_, ok := infrastructureMapActivities[activity]
	return ok
}

// InfrastructureMapActivityTallyData stores only daily counts for the closed,
// session-deduplicated map milestones. It never receives a resource, name,
// address, network, user, browser or other event-level identifier.
type InfrastructureMapActivityTallyData struct {
	Version   int       `json:"version"`
	LastSaved time.Time `json:"last_saved"`
	// Daily maps a milestone to its count per UTC day (YYYY-MM-DD).
	Daily map[string]map[string]int `json:"daily,omitempty"`
}

func infrastructureMapActivityDayKey(at time.Time) string {
	return at.UTC().Format("2006-01-02")
}

// CountSince totals one milestone from the UTC day of since onwards.
func (data *InfrastructureMapActivityTallyData) CountSince(activity string, since time.Time) int {
	if data == nil {
		return 0
	}
	sinceDay := infrastructureMapActivityDayKey(since)
	total := 0
	for day, count := range data.Daily[activity] {
		if day >= sinceDay && count > 0 {
			total += count
		}
	}
	return total
}

func pruneInfrastructureMapActivityTally(data *InfrastructureMapActivityTallyData, now time.Time) {
	cutoff := infrastructureMapActivityDayKey(now.UTC().AddDate(0, 0, -infrastructureMapActivityRetentionDays))
	for activity, daily := range data.Daily {
		if !IsInfrastructureMapActivity(activity) {
			delete(data.Daily, activity)
			continue
		}
		for day := range daily {
			if day < cutoff {
				delete(daily, day)
			}
		}
	}
}

func (c *ConfigPersistence) infrastructureMapActivityTallyPath() string {
	return filepath.Join(c.configDir, infrastructureMapActivityTallyFileName)
}

func (c *ConfigPersistence) loadInfrastructureMapActivityTallyLocked() *InfrastructureMapActivityTallyData {
	data := &InfrastructureMapActivityTallyData{Version: infrastructureMapActivityTallyVersion}
	if raw, err := readLimitedRegularFileFS(c.fs, c.infrastructureMapActivityTallyPath(), maxActivityTallyFileSizeBytes); err == nil && len(raw) > 0 {
		decoded := &InfrastructureMapActivityTallyData{}
		if err := json.Unmarshal(raw, decoded); err == nil {
			data = decoded
		} else {
			log.Warn().Err(err).Msg("Discarding unreadable infrastructure map activity tally")
		}
	}
	if data.Daily == nil {
		data.Daily = make(map[string]map[string]int, len(infrastructureMapActivities))
	}
	for activity := range data.Daily {
		if !IsInfrastructureMapActivity(activity) {
			delete(data.Daily, activity)
		}
	}
	return data
}

func (c *ConfigPersistence) LoadInfrastructureMapActivityTally() (*InfrastructureMapActivityTallyData, error) {
	if c == nil || c.configDir == "" {
		return &InfrastructureMapActivityTallyData{}, nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loadInfrastructureMapActivityTallyLocked(), nil
}

// RecordInfrastructureMapActivity folds one allowlisted, browser-session-level
// milestone into a bounded daily counter. Unknown values are rejected before
// any write so this file can never become an event or content sink.
func (c *ConfigPersistence) RecordInfrastructureMapActivity(activity string, now time.Time) error {
	_, err := c.recordInfrastructureMapActivity(nil, activity, now, false, 0)
	return err
}

// RecordInfrastructureMapActivityWithRootConsent records one allowlisted
// browser activity milestone into destination c while holding locks in the
// canonical import order (c.mu -> root.activityConsentMu) and confirming root
// consent at expectedConsentGen before reading and before publishing.
func (c *ConfigPersistence) RecordInfrastructureMapActivityWithRootConsent(root *ConfigPersistence, activity string, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordInfrastructureMapActivity(root, activity, now, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordInfrastructureMapActivity(root *ConfigPersistence, activity string, now time.Time, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if !IsInfrastructureMapActivity(activity) {
		return false, fmt.Errorf("unknown infrastructure map activity")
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

	data := c.loadInfrastructureMapActivityTallyLocked()
	if data.Daily[activity] == nil {
		data.Daily[activity] = make(map[string]int, infrastructureMapActivityRetentionDays)
	}
	data.Daily[activity][infrastructureMapActivityDayKey(now)]++

	pruneInfrastructureMapActivityTally(data, now)
	data.Version = infrastructureMapActivityTallyVersion
	data.LastSaved = now
	encoded, err := json.Marshal(data)
	if err != nil {
		return false, fmt.Errorf("encode infrastructure map activity tally: %w", err)
	}

	if consentOwner != nil && consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
		return false, nil
	}

	path := c.infrastructureMapActivityTallyPath()
	if err := c.fs.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create infrastructure map activity tally directory: %w", err)
	}
	if err := writeConfigFileAtomic(c.fs, path, encoded, 0o600); err != nil {
		return false, fmt.Errorf("commit infrastructure map activity tally: %w", err)
	}
	return true, nil
}
