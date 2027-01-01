package notifications

import (
	"net/url"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// The Pulse routes notifications link to. The frontend owns the same
// addresses (ALERT_HISTORY_PATH and buildAlertHistoryAlertPath in
// frontend-modern/src/routing/resourceLinks.ts): the `alert` parameter opens
// Alert History narrowed to that alert with its latest timeline open.
const (
	alertHistoryPath     = "/alerts/history"
	alertHistoryAlertKey = "alert"
	alertsOverviewPath   = "/alerts/overview"
	// Patrol findings reach notifications as synthetic alerts that Alert
	// History never stores, so they link to the Patrol page instead.
	patrolPath = "/patrol"
	// The page opens the named organization first when the reader belongs to
	// it. The frontend reads the same parameter (ORGANIZATION_LINK_PARAM).
	organizationLinkKey = "org"
)

func trimmedPublicURL(publicURL string) string {
	return strings.TrimRight(strings.TrimSpace(publicURL), "/")
}

// organizationLinkBase adds the organization to the address notification
// links are built from. Someone who works for several organizations would
// otherwise open the link in whichever one they used last.
func organizationLinkBase(publicURL, orgID string) string {
	base := trimmedPublicURL(publicURL)
	if base == "" || orgID == "" {
		return base
	}
	return base + "/?" + url.Values{organizationLinkKey: {orgID}}.Encode()
}

// pulseLink joins a page and its parameters to a link base, keeping the
// organization when the base names one.
func pulseLink(publicURL, path string, params url.Values) string {
	address, query, _ := strings.Cut(publicURL, "?")
	base := trimmedPublicURL(address)
	if base == "" {
		return ""
	}
	if encoded := params.Encode(); encoded != "" {
		if query != "" {
			query += "&"
		}
		query += encoded
	}
	if query != "" {
		query = "?" + query
	}
	return base + path + query
}

// alertHistoryURL is the Pulse address that opens one alert in Alert
// History. It is empty when no public URL is configured or the alert has no
// identifier, so callers keep their existing fallback.
func alertHistoryURL(publicURL, alertID string) string {
	id := strings.TrimSpace(alertID)
	if id == "" {
		return ""
	}
	return pulseLink(publicURL, alertHistoryPath, url.Values{alertHistoryAlertKey: {id}})
}

// alertLinkURL is the Pulse address for one notified alert: its Alert
// History entry, or the Patrol page for a Patrol finding.
func alertLinkURL(publicURL string, alert *alerts.Alert) string {
	if alert == nil {
		return ""
	}
	if id := rehearsalID(alert); id != "" {
		return pulseLink(publicURL, "/alerts/notifications", url.Values{"rehearsal": {id}})
	}
	if isPatrolFindingAlert(alert) {
		return pulseLink(publicURL, patrolPath, nil)
	}
	if alert.DeliveryID != "" && alert.CanonicalState != "" {
		// Alert History lists a moved guest's alert under its current ID.
		return alertHistoryURL(publicURL, alert.CanonicalState)
	}
	return alertHistoryURL(publicURL, alert.ID)
}

// alertsPageURL is where a notification about these alerts links: one alert
// opens in Alert History; several open the page that lists them, the
// overview while they fire and History once they have resolved.
func alertsPageURL(publicURL string, alertList []*alerts.Alert, resolved bool) string {
	if trimmedPublicURL(publicURL) == "" {
		return ""
	}
	var first *alerts.Alert
	count := 0
	for _, alert := range alertList {
		if alert == nil {
			continue
		}
		count++
		if first == nil {
			first = alert
		}
	}
	if count == 1 {
		if link := alertLinkURL(publicURL, first); link != "" {
			return link
		}
	}
	// Alerts lists no Patrol findings, so a batch goes where its first entry,
	// which the message leads with, can be read.
	if isPatrolFindingAlert(first) {
		return pulseLink(publicURL, patrolPath, nil)
	}
	if resolved {
		return pulseLink(publicURL, alertHistoryPath, nil)
	}
	return pulseLink(publicURL, alertsOverviewPath, nil)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
