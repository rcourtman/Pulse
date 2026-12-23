package config

import "time"

// SummaryActivityOpen is the one thing counted about the Summary page: a
// browser session opened it.
const SummaryActivityOpen = "open"

var summaryActivityTally = activityTally{
	name:       "summary",
	fileName:   "summary_activity_tally.json",
	version:    1,
	activities: map[string]struct{}{SummaryActivityOpen: {}},
}

// IsSummaryActivity reports whether activity is a closed Summary milestone.
func IsSummaryActivity(activity string) bool {
	return summaryActivityTally.has(activity)
}

// LoadSummaryActivityTally reads Summary's daily counts.
func (c *ConfigPersistence) LoadSummaryActivityTally() (*ActivityTallyData, error) {
	return summaryActivityTally.load(c), nil
}

// RecordSummaryActivity counts one Summary milestone for the day.
func (c *ConfigPersistence) RecordSummaryActivity(activity string, now time.Time) error {
	_, err := summaryActivityTally.record(c, nil, activity, now, false, 0)
	return err
}

// RecordSummaryActivityWithRootConsent counts one Summary milestone in c while
// root's telemetry consent still stands at expectedConsentGen.
func (c *ConfigPersistence) RecordSummaryActivityWithRootConsent(root *ConfigPersistence, activity string, now time.Time, expectedConsentGen uint64) (bool, error) {
	return summaryActivityTally.record(c, root, activity, now, true, expectedConsentGen)
}
