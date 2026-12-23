package config

import (
	"time"
)

const (
	InfrastructureMapActivityOpen              = "open"
	InfrastructureMapActivityExport            = "export"
	InfrastructureMapActivityExportNamesHidden = "export_names_hidden"
)

// infrastructureMapActivityTally is the closed set of map milestones and the
// file that counts them.
var infrastructureMapActivityTally = activityTally{
	name:     "infrastructure map",
	fileName: "infrastructure_map_activity_tally.json",
	version:  1,
	activities: map[string]struct{}{
		InfrastructureMapActivityOpen:              {},
		InfrastructureMapActivityExport:            {},
		InfrastructureMapActivityExportNamesHidden: {},
	},
}

// InfrastructureMapActivityTallyData holds the map's daily counts.
type InfrastructureMapActivityTallyData = ActivityTallyData

// IsInfrastructureMapActivity reports whether activity is one of the closed
// map milestones.
func IsInfrastructureMapActivity(activity string) bool {
	return infrastructureMapActivityTally.has(activity)
}

func (c *ConfigPersistence) infrastructureMapActivityTallyPath() string {
	return infrastructureMapActivityTally.path(c)
}

func (c *ConfigPersistence) LoadInfrastructureMapActivityTally() (*InfrastructureMapActivityTallyData, error) {
	return infrastructureMapActivityTally.load(c), nil
}

// RecordInfrastructureMapActivity counts one map milestone for the day.
func (c *ConfigPersistence) RecordInfrastructureMapActivity(activity string, now time.Time) error {
	_, err := infrastructureMapActivityTally.record(c, nil, activity, now, false, 0)
	return err
}

// RecordInfrastructureMapActivityWithRootConsent counts one map milestone in c
// while root's telemetry consent still stands at expectedConsentGen.
func (c *ConfigPersistence) RecordInfrastructureMapActivityWithRootConsent(root *ConfigPersistence, activity string, now time.Time, expectedConsentGen uint64) (bool, error) {
	return infrastructureMapActivityTally.record(c, root, activity, now, true, expectedConsentGen)
}
