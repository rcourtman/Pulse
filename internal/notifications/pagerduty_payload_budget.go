package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// PagerDuty Events API v2 rejects a request with HTTP 400 when required fields
// (payload.summary, payload.source, payload.severity) are missing or blank,
// when payload.summary exceeds 1,024 characters, when dedup_key exceeds 255
// characters, or when client_url or links[].href is not a valid HTTP(S) URL.
// The notification queue settles HTTP 400 as a terminal rejected failure that
// retries cannot fix.
const (
	pagerDutySummaryLimit          = 1024
	pagerDutyDedupKeyLimit         = 255
	pagerDutyDefaultSource         = "pulse-monitoring"
	pagerDutyDefaultSummary        = "Pulse Alert"
	pagerDutyGroupedOmissionBuffer = 40
)

// pagerDutyGroupedSummary builds payload.summary for a grouped PagerDuty
// firing alert within PagerDuty's 1,024-character limit. When every alert line
// fits it returns the ordinary multi-line format unchanged; otherwise it keeps
// whole alert lines and states how many were omitted.
func pagerDutyGroupedSummary(primary string, total int, others []string) string {
	return fitGroupedAlertLines(primary, total, others, pagerDutySummaryLimit, pagerDutyGroupedOmissionBuffer, webhookBudgetTruncationMarker, "\n\n", "\n", "\n", utf8.RuneCountInString)
}

// fitPagerDutyPayload returns a rendered PagerDuty Events API v2 JSON body
// that PagerDuty can accept:
//
//   - dedup_key exceeding 255 Unicode code points is deterministically shortened
//     with a SHA-256 suffix so trigger and resolve events keep the exact same
//     dedup_key and still auto-resolve the incident.
//   - client_url is omitted when blank or not a valid http(s) URL.
//   - links entries without a valid http(s) href are dropped, and links is
//     omitted if none remain.
//   - images entries without a valid http(s) src (or with an invalid non-empty
//     href) are normalized/dropped.
//   - For trigger events carrying a payload object, payload.summary is required
//     non-empty and bounded to 1,024 code points, payload.source is required
//     non-empty (falling back to component, custom_details.instance, or
//     "pulse-monitoring"), payload.severity is normalized to PagerDuty's closed
//     enum (critical, error, warning, info), and payload.timestamp is omitted
//     when blank or not valid RFC3339 so PagerDuty uses receive time instead of
//     rejecting with HTTP 400.
//
// A JSON body that already satisfies PagerDuty's rules, or a non-object body,
// is returned unchanged byte for byte.
func fitPagerDutyPayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	changed := false
	if rk, ok := body["routing_key"].(string); ok {
		if trimmed := strings.TrimSpace(rk); trimmed != rk {
			body["routing_key"] = trimmed
			changed = true
		}
	}

	if dedupKey, ok := body["dedup_key"].(string); ok {
		if fittedKey, shortened := fitPagerDutyDedupKey(dedupKey); shortened {
			body["dedup_key"] = fittedKey
			changed = true
		}
	}

	if rawClientURL, exists := body["client_url"]; exists {
		if clientURL, ok := rawClientURL.(string); !ok || !isValidPagerDutyHTTPURL(clientURL) {
			delete(body, "client_url")
			changed = true
		}
	}
	if fitPagerDutyURLObjects(body, "links", "href", "") {
		changed = true
	}
	if fitPagerDutyURLObjects(body, "images", "src", "href") {
		changed = true
	}

	if eventPayload, ok := body["payload"].(map[string]any); ok {
		if fitPagerDutyEventPayload(eventPayload) {
			changed = true
		}
	}

	if !changed {
		return payload
	}
	if encoded, ok := encodeWebhookJSONBody(body); ok {
		return encoded
	}
	return payload
}

func fitPagerDutyURLObjects(body map[string]any, key, requiredURLKey, optionalURLKey string) bool {
	rawItems, exists := body[key]
	if !exists {
		return false
	}
	items, ok := rawItems.([]any)
	if !ok {
		if rawItems == nil {
			delete(body, key)
			return true
		}
		return false
	}
	kept := make([]any, 0, len(items))
	changed := false
	for _, rawItem := range items {
		obj, ok := rawItem.(map[string]any)
		if !ok {
			changed = true
			continue
		}
		if required, ok := obj[requiredURLKey].(string); !ok || !isValidPagerDutyHTTPURL(required) {
			changed = true
			continue
		}
		if optionalURLKey != "" {
			if rawOpt, hasOpt := obj[optionalURLKey]; hasOpt {
				if opt, ok := rawOpt.(string); !ok || !isValidPagerDutyHTTPURL(opt) {
					delete(obj, optionalURLKey)
					changed = true
				}
			}
		}
		kept = append(kept, obj)
	}
	if len(kept) == 0 {
		delete(body, key)
		return true
	}
	if changed {
		body[key] = kept
	}
	return changed
}

func fitPagerDutyEventPayload(eventPayload map[string]any) bool {
	changed := false

	// source is required and non-empty on trigger events.
	source, okSource := eventPayload["source"].(string)
	if !okSource || strings.TrimSpace(source) == "" {
		eventPayload["source"] = pagerDutyFallbackSource(eventPayload)
		changed = true
	}

	// summary is required, non-empty, and at most 1,024 characters.
	summary, okSummary := eventPayload["summary"].(string)
	if !okSummary || strings.TrimSpace(summary) == "" {
		eventPayload["summary"] = pagerDutyFallbackSummary(eventPayload)
		changed = true
	} else if cut, truncated := truncateWebhookText(summary, pagerDutySummaryLimit, webhookBudgetTruncationMarker); truncated {
		eventPayload["summary"] = cut
		changed = true
	}

	// severity must be one of critical, error, warning, info.
	rawSev, hasSev := eventPayload["severity"]
	sev, _ := rawSev.(string)
	normalizedSev := normalizePagerDutySeverity(sev)
	if !hasSev || sev != normalizedSev {
		eventPayload["severity"] = normalizedSev
		changed = true
	}

	// timestamp is optional; if present it must be valid ISO 8601 / RFC3339.
	if fitWebhookRFC3339Timestamp(eventPayload, "timestamp") {
		changed = true
	}

	return changed
}

// fitWebhookRFC3339Timestamp trims a valid RFC3339 string timestamp or deletes
// an absent/invalid one so strict receivers (PagerDuty, Discord) do not reject
// the payload with HTTP 400.
func fitWebhookRFC3339Timestamp(obj map[string]any, key string) bool {
	rawTS, exists := obj[key]
	if !exists {
		return false
	}
	ts, ok := rawTS.(string)
	trimmed := strings.TrimSpace(ts)
	if !ok || trimmed == "" {
		delete(obj, key)
		return true
	}
	if _, err := time.Parse(time.RFC3339Nano, trimmed); err != nil {
		delete(obj, key)
		return true
	}
	if trimmed != ts {
		obj[key] = trimmed
		return true
	}
	return false
}

func pagerDutyFallbackSource(eventPayload map[string]any) string {
	if component, ok := eventPayload["component"].(string); ok {
		if trimmed := strings.TrimSpace(component); trimmed != "" {
			return trimmed
		}
	}
	if details, ok := eventPayload["custom_details"].(map[string]any); ok {
		if instance, ok := details["instance"].(string); ok {
			if trimmed := strings.TrimSpace(instance); trimmed != "" {
				return trimmed
			}
		}
	}
	return pagerDutyDefaultSource
}

func pagerDutyFallbackSummary(eventPayload map[string]any) string {
	for _, key := range []string{"component", "source"} {
		if val, ok := eventPayload[key].(string); ok {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				cut, _ := truncateWebhookText(trimmed, pagerDutySummaryLimit, webhookBudgetTruncationMarker)
				return cut
			}
		}
	}
	return pagerDutyDefaultSummary
}

func normalizePagerDutySeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "fatal", "emergency":
		return "critical"
	case "error", "err":
		return "error"
	case "warning", "warn":
		return "warning"
	case "info", "informational":
		return "info"
	default:
		return "info"
	}
}

func isValidPagerDutyHTTPURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed != raw {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Hostname() != ""
}

// fitPagerDutyDedupKey deterministically shortens a dedup_key exceeding 255
// code points by keeping a prefix plus a 16-hex SHA-256 hash suffix, so
// trigger and resolve events for the same alert ID still correlate.
func fitPagerDutyDedupKey(key string) (string, bool) {
	if utf8.RuneCountInString(key) <= pagerDutyDedupKeyLimit {
		return key, false
	}
	sum := sha256.Sum256([]byte(key))
	suffix := ":" + hex.EncodeToString(sum[:8])
	prefixRunes := pagerDutyDedupKeyLimit - utf8.RuneCountInString(suffix)
	end := 0
	for i := 0; i < prefixRunes && end < len(key); i++ {
		_, size := utf8.DecodeRuneInString(key[end:])
		end += size
	}
	return key[:end] + suffix, true
}

var templateAlertID = regexp.MustCompile(`\.ID\b`)

// firstAlertNamesIncident reports a webhook whose receiver can open an incident or
// ticket under the first alert's ID. Reordering the group for a later message
// would leave one that is already open unresolved. A custom template counts when
// it sends the ID.
func firstAlertNamesIncident(webhook WebhookConfig) bool {
	switch webhook.Service {
	case "pagerduty", "halopsa", "connectwise":
		return true
	}
	return templateAlertID.MatchString(webhook.Template) || strings.Contains(strings.ToLower(webhook.URL), "pagerduty.com")
}

func usesBuiltInPagerDutyBody(webhook WebhookConfig) bool {
	return webhook.Service == "pagerduty" && strings.TrimSpace(webhook.Template) == ""
}

// unansweredFiringEpoch finds a firing that this destination may have accepted
// although it did not answer in time. PagerDuty can then have an open incident
// that nobody closes. Resolving an incident it never opened does nothing there,
// so its recovery is sent. Other receivers would show such a recovery as news,
// and get one only after a confirmed firing. It returns the receipt generation
// that the firing was sent under.
func (nq *NotificationQueue) unansweredFiringEpoch(alert *alerts.Alert, destination string) (string, bool, error) {
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	rows, err := nq.db.Query(`SELECT n.config, n.alerts, s.epoch FROM notification_queue n
  JOIN notification_destination_state s ON s.destination_key = ? AND s.epoch = n.receipt_epoch
  WHERE n.type = 'webhook'
   AND EXISTS (SELECT 1 FROM notification_audit a WHERE a.notification_id = n.id AND a.success = 0
    AND a.error_message LIKE '%exceeded while awaiting headers%')`, destination)
	if err != nil {
		return "", false, fmt.Errorf("read unanswered notifications: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var config, raw []byte
		var epoch string
		if err := rows.Scan(&config, &raw, &epoch); err != nil {
			return "", false, fmt.Errorf("scan unanswered notification: %w", err)
		}
		var batch []*alerts.Alert
		if json.Unmarshal(raw, &batch) != nil || flightDestination("webhook", config) != destination {
			continue
		}
		for _, sent := range batch {
			if sent != nil && sent.ID == alert.ID && sent.StartTime.Equal(alert.StartTime) {
				return epoch, true, nil
			}
		}
	}
	return "", false, rows.Err()
}
