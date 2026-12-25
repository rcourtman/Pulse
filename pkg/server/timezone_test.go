package server

import (
	"testing"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
)

// Chrome reports these names. Ubuntu 24.04 keeps them in a package that is not
// installed by default, so without the zone data built into the server, quiet
// hours saved from such a browser were turned off.
func TestQuietHoursStayOnInTimezonesTheSystemDoesNotShip(t *testing.T) {
	for _, zone := range []string{
		"America/Buenos_Aires", "Asia/Calcutta", "Asia/Katmandu", "Asia/Rangoon", "Asia/Saigon", "Europe/Kiev",
	} {
		var config alertconfig.AlertConfig
		config.Schedule.QuietHours.Enabled = true
		config.Schedule.QuietHours.Timezone = zone
		alertconfig.ValidateQuietHoursTimezone(&config)
		if !config.Schedule.QuietHours.Enabled {
			t.Errorf("quiet hours in %s were turned off", zone)
		}
	}
}
