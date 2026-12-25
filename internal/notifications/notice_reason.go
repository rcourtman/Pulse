package notifications

import (
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// Why a firing message goes out. A receiver that already heard about the alert
// must not read a repeat as a new problem.
const (
	reasonNew        = "new"
	reasonReminder   = "reminder"
	reasonEscalation = "escalation"

	// reasonSuffixUnits is the most that labelledName adds to a name.
	reasonSuffixUnits = len(" (" + reasonEscalation + ")")
)

// alertsWithReason returns copies of the job's alerts that say why they go to
// this destination. It asks for the delivery receipt just before the send, so a
// first message that waited or was retried is never called a reminder. An alert
// that became more serious since the last message is news, not a reminder.
func (n *NotificationManager) alertsWithReason(job notificationDeliveryJob) []*alerts.Alert {
	destination := notificationDeliveryDestinationKey(job)
	labelled := make([]*alerts.Alert, len(job.Alerts))
	for i, alert := range job.Alerts {
		if alert == nil {
			continue
		}
		clone := *alert
		escalated := clone.NotificationReason == reasonEscalation
		// Critical repeats come after the last level and add only a time.
		repeated := len(clone.EscalationTimes) > clone.LastEscalation
		if !escalated || repeated {
			switch told, err := n.toldAbout(alert, destination); {
			case err != nil:
				log.Error().Err(err).Str("alertID", alert.ID).Msg("Failed to read whether a destination knows the alert")
			case told:
				clone.NotificationReason = reasonReminder
			case !escalated:
				clone.NotificationReason = ""
			}
		}
		labelled[i] = &clone
	}
	return labelled
}

// toldAbout reports whether the destination got a message about this firing of
// the alert that was at least as serious.
func (n *NotificationManager) toldAbout(alert *alerts.Alert, destination string) (bool, error) {
	record, found, err := n.deliveryRecord(alert, destination)
	return err == nil && found && !record.resolved && record.alertStart.Equal(alert.StartTime) &&
		notificationSeverityRank(alert.Level) <= notificationSeverityRank(record.level), err
}

func alertReason(alert *alerts.Alert) string {
	if alert == nil || alert.NotificationReason == "" {
		return reasonNew
	}
	return alert.NotificationReason
}

// groupReason is what the heading of a message says: a group with anything new
// in it is new, and one that is not all escalations is a reminder.
func groupReason(alertList []*alerts.Alert) string {
	reason := ""
	for _, alert := range alertList {
		if alert == nil {
			continue
		}
		switch own := alertReason(alert); {
		case own == reasonNew:
			return reasonNew
		case reason == "":
			reason = own
		case reason != own:
			reason = reasonReminder
		}
	}
	if reason == "" {
		return reasonNew
	}
	return reason
}

// reasonPrefix goes before a heading, which stays as it is for a new alert.
func reasonPrefix(reason string) string {
	switch reason {
	case reasonReminder:
		return "Reminder - "
	case reasonEscalation:
		return "Escalated - "
	}
	return ""
}

func reasonSentence(reason string) string {
	switch reason {
	case reasonReminder:
		return "Reminder: this alert is still open."
	case reasonEscalation:
		return "Escalated: nobody acknowledged this alert in time."
	}
	return ""
}

// labelledName adds the reason to a name in a list, where alerts can differ.
func labelledName(name string, alert *alerts.Alert) string {
	if reason := alertReason(alert); reason != reasonNew {
		return name + " (" + strings.ToLower(reason) + ")"
	}
	return name
}
