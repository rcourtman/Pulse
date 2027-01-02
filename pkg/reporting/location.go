package reporting

import (
	"fmt"
	"time"
)

// reportLocation is the time zone a report prints its times in.
func reportLocation(location *time.Location) *time.Location {
	if location == nil {
		return time.Local
	}
	return location
}

func alertsInLocation(alerts []AlertInfo, location *time.Location) []AlertInfo {
	if len(alerts) == 0 {
		return alerts
	}
	out := make([]AlertInfo, len(alerts))
	for i, alert := range alerts {
		alert.StartTime = alert.StartTime.In(reportLocation(location))
		if alert.ResolvedTime != nil {
			resolved := alert.ResolvedTime.In(reportLocation(location))
			alert.ResolvedTime = &resolved
		}
		out[i] = alert
	}
	return out
}

func backupsInLocation(backups []BackupInfo, location *time.Location) []BackupInfo {
	if len(backups) == 0 {
		return backups
	}
	out := make([]BackupInfo, len(backups))
	for i, backup := range backups {
		backup.Timestamp = backup.Timestamp.In(reportLocation(location))
		out[i] = backup
	}
	return out
}

// reportPeriodLength is the length of a report window. Whole calendar days
// count as days even where the clocks changed between them, so a March report
// reads "31 days", not "30 days, 23 hours".
func reportPeriodLength(start, end time.Time) string {
	end = end.In(start.Location())
	if start.Format("15:04:05") == end.Format("15:04:05") {
		if days := calendarDay(end) - calendarDay(start); days > 0 {
			return formatDuration(time.Duration(days) * 24 * time.Hour)
		}
	}
	return formatDuration(end.Sub(start))
}

func calendarDay(t time.Time) int64 {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// reportPeriodNote is the line under a report's period: its length and the
// time zone every time in the report is printed in.
func reportPeriodNote(start, end time.Time) string {
	zone := end.Location().String()
	if zone == "Local" || zone == "" {
		zone = end.Format("MST")
	}
	return fmt.Sprintf("(%s, times in %s)", reportPeriodLength(start, end), zone)
}
