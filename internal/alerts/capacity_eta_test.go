package alerts

import (
	"testing"
	"time"
)

// The Storage page rounds the same forecast to the nearest day.
func TestFormatCapacityETARoundsToTheNearestDay(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	for eta, want := range map[time.Duration]string{
		30 * time.Minute:     "about 1 hour",
		5*time.Hour + 1:      "about 5 hours",
		day + 5*time.Hour:    "about 1 day",
		3*day + 9*time.Hour:  "about 3 days",
		3*day + 15*time.Hour: "about 4 days",
	} {
		if got := formatCapacityETA(eta); got != want {
			t.Errorf("%s = %q, want %q", eta, got, want)
		}
	}
}
