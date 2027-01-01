package api

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A run time that the night the clocks go forward skips happens an hour late
// that night only. Walking a year, every other run is at its own time, none is
// missed and none comes twice.
func TestReportSchedulesKeepTheirTimeAcrossClockChanges(t *testing.T) {
	// In 2027 Berlin changes on Sundays 28 March and 31 October.
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		cadence config.ReportScheduleCadence
		runs    int
	}{
		{"weekly", config.ReportScheduleCadence{Type: config.ReportScheduleCadenceWeekly, Weekday: "sunday", Time: "02:30", Timezone: "Europe/Berlin"}, 52},
		{"monthly", config.ReportScheduleCadence{Type: config.ReportScheduleCadenceMonthly, DayOfMonth: 28, Time: "02:30", Timezone: "Europe/Berlin"}, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schedule := config.ReportSchedule{Cadence: tc.cadence}
			start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			_, lastKey, err := lastReportScheduleOccurrenceAt(schedule, start)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := nextReportScheduleRunAt(schedule, start)
			if err != nil {
				t.Fatal(err)
			}
			runs := 0
			for now := start; now.Before(start.AddDate(1, 0, 0)); now = now.Add(10 * time.Minute) {
				occurrence, key, err := lastReportScheduleOccurrenceAt(schedule, now)
				if err != nil {
					t.Fatal(err)
				}
				if key == lastKey {
					continue
				}
				lastKey = key
				runs++
				if !occurrence.Equal(expected) || !now.Equal(occurrence) {
					t.Errorf("at %s: run for %s, announced for %s", now.In(berlin), occurrence.In(berlin), expected.In(berlin))
				}
				want := "02:30"
				if occurrence.In(berlin).Format("01-02") == "03-28" {
					want = "03:30"
				}
				if got := occurrence.In(berlin).Format("15:04"); got != want {
					t.Errorf("run on %s, want %s", occurrence.In(berlin), want)
				}
				if expected, err = nextReportScheduleRunAt(schedule, now); err != nil {
					t.Fatal(err)
				}
			}
			if runs != tc.runs {
				t.Errorf("%d runs in the year, want %d", runs, tc.runs)
			}
		})
	}
}
