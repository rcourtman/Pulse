package notifications

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Pushover rejects a whole Messages API request with HTTP 400 when a field
// exceeds its documented length limit, when message is blank, when timestamp
// is not a Unix integer, or when emergency priority (2) omits retry/expire.
// The queue records HTTP 400 as a terminal rejected failure that retries
// cannot fix.
const (
	pushoverMessageLimit          = 1024
	pushoverTitleLimit            = 250
	pushoverURLLimit              = 512
	pushoverURLTitleLimit         = 100
	pushoverDeviceNameLimit       = 25
	pushoverMinPriority           = -2
	pushoverEmergencyPriority     = 2
	pushoverMinRetrySeconds       = 30
	pushoverDefaultRetrySeconds   = 60
	pushoverMaxExpireSeconds      = 10800
	pushoverDefaultExpireSeconds  = 3600
	pushoverGroupedOmissionBuffer = 36
)

// pushoverGroupedMessage builds the message body of a grouped Pushover firing
// alert within messageBudget Unicode code points (leaving room for the
// built-in details block that follows {{.Message}}). When every line fits it
// returns the ordinary multi-line format unchanged; otherwise it lists as many
// whole alert lines as fit and states how many were left out.
func pushoverGroupedMessage(primary string, total int, others []string, messageBudget int) string {
	if messageBudget <= 0 {
		return fmt.Sprintf("%s\n\n%s:\n%s", primary, moreAlerts(total-1), strings.Join(others, "\n"))
	}
	return fitGroupedAlertLines(primary, total, others, messageBudget, pushoverGroupedOmissionBuffer, webhookBudgetTruncationMarker, "\n\n", "\n", "\n", utf8.RuneCountInString)
}

// pushoverGroupedResolvedMessage builds the message body of a grouped Pushover
// recovery alert within messageBudget Unicode code points. When every entry
// fits it returns the ordinary semicolon-separated list unchanged; otherwise
// it keeps whole entries and states how many were omitted.
func pushoverGroupedResolvedMessage(verb string, total int, entries []string, messageBudget int) string {
	if messageBudget <= 0 {
		return fmt.Sprintf("%d alerts %s: %s", total, verb, strings.Join(entries, "; "))
	}
	return fitGroupedResolvedEntries(verb, total, entries, messageBudget, pushoverGroupedOmissionBuffer, utf8.RuneCountInString)
}

func writePushoverIdentity(b *strings.Builder, data WebhookPayloadData) {
	b.WriteString("• Resource: ")
	b.WriteString(data.ResourceName)
	b.WriteByte('\n')
	if node := data.DetailNode(); node != "" {
		b.WriteString("• Node: ")
		b.WriteString(node)
		b.WriteByte('\n')
	}
}

// pushoverBuiltInFiringDetailsLen returns the exact rune count of the details
// block appended after {{.Message}} in the built-in Pushover firing template.
func pushoverBuiltInFiringDetailsLen(data WebhookPayloadData) int {
	var b strings.Builder
	b.WriteString("\n\n")
	writePushoverIdentity(&b, data)
	if !data.MessageShowsReading {
		b.WriteString("• Type: ")
		b.WriteString(alertTypeDisplay(data.Type))
		b.WriteByte('\n')
		if data.HasReading {
			b.WriteString("• Value: ")
			b.WriteString(data.ValueFormatted)
			b.WriteByte('\n')
		}
	}
	if data.HasReading {
		b.WriteString("• Threshold: ")
		b.WriteString(data.ThresholdFormatted)
		b.WriteByte('\n')
	}
	b.WriteString("• Duration: ")
	b.WriteString(data.Duration)
	return utf8.RuneCountInString(b.String())
}

// pushoverBuiltInResolvedDetailsLen returns the exact rune count of the details
// block appended after {{.Message}} in the built-in Pushover resolved template.
func pushoverBuiltInResolvedDetailsLen(data WebhookPayloadData) int {
	var b strings.Builder
	b.WriteString("\n\n")
	if data.AlertCount <= 1 {
		if !data.MessageNamesResource {
			writePushoverIdentity(&b, data)
			b.WriteString("• Type: ")
			b.WriteString(alertTypeDisplay(data.Type))
			b.WriteByte('\n')
		}
		b.WriteString("• Duration: ")
		b.WriteString(data.Duration)
		b.WriteString("\n")
	}
	b.WriteString("• Resolved At: ")
	b.WriteString(data.ResolvedAt)
	return utf8.RuneCountInString(b.String())
}

// fitPushoverPayload returns a rendered Pushover Messages API body that
// Pushover can accept:
//
//   - Blank or whitespace-only device values are omitted so Pushover delivers
//     to all user devices instead of rejecting an empty/invalid device.
//   - RFC3339 or numeric-string timestamps are normalized to Unix integer
//     seconds; unparseable string timestamps are omitted so Pushover uses
//     receive time.
//   - Text fields are bounded to Pushover's documented limits (message 1,024,
//     title 250, url_title 100 code points; url exceeding 512 chars is dropped
//     along with url_title rather than sending a broken link). A blank message
//     falls back to the title or "Pulse Alert".
//   - Emergency priority (2) supplies Pushover's required retry (>=30s) and
//     expire (1..10800s) integer parameters when missing or out of range.
//
// A JSON body that already satisfies Pushover's rules, or a non-object payload,
// is returned unchanged byte for byte.
func fitPushoverPayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	changed := false
	for _, key := range []string{"token", "user"} {
		if raw, ok := body[key].(string); ok {
			if trimmed := strings.TrimSpace(raw); trimmed != raw {
				body[key] = trimmed
				changed = true
			}
		}
	}
	if rawSound, exists := body["sound"]; exists {
		if sound, ok := rawSound.(string); ok {
			if trimmed := strings.TrimSpace(sound); trimmed == "" {
				delete(body, "sound")
				changed = true
			} else if trimmed != sound {
				body["sound"] = trimmed
				changed = true
			}
		} else if rawSound == nil {
			delete(body, "sound")
			changed = true
		}
	}

	// Title limit (250 characters).
	if title, ok := body["title"].(string); ok {
		if cut, truncated := truncateWebhookText(title, pushoverTitleLimit, webhookBudgetTruncationMarker); truncated {
			body["title"] = cut
			changed = true
		}
	}

	// Message must be non-empty and at most 1,024 characters.
	msgRaw, hasMsg := body["message"]
	if !hasMsg || msgRaw == nil {
		body["message"] = pushoverFallbackMessage(body["title"])
		changed = true
	} else if msg, ok := msgRaw.(string); ok {
		if strings.TrimSpace(msg) == "" {
			body["message"] = pushoverFallbackMessage(body["title"])
			changed = true
		} else if cut, truncated := truncateWebhookText(msg, pushoverMessageLimit, webhookBudgetTruncationMarker); truncated {
			body["message"] = cut
			changed = true
		}
	}

	// Normalize comma-separated Pushover device names (1..25 ASCII [A-Za-z0-9_-]);
	// omit blank or wholly invalid values so Pushover delivers to all user devices.
	if devRaw, exists := body["device"]; exists {
		if devRaw == nil {
			delete(body, "device")
			changed = true
		} else if dev, ok := devRaw.(string); ok {
			normalized := normalizePushoverDevices(dev)
			if normalized == "" {
				delete(body, "device")
				changed = true
			} else if normalized != dev {
				body["device"] = normalized
				changed = true
			}
		}
	}

	// Normalize timestamp to a non-negative Unix integer.
	if tsRaw, exists := body["timestamp"]; exists {
		if fitPushoverTimestamp(body, tsRaw) {
			changed = true
		}
	}

	// Bound url (512 chars) and url_title (100 chars). Drop an overlong URL
	// rather than truncating it into a broken destination.
	if urlRaw, exists := body["url"]; exists {
		if urlStr, ok := urlRaw.(string); ok {
			trimmed := strings.TrimSpace(urlStr)
			if trimmed == "" || utf8.RuneCountInString(trimmed) > pushoverURLLimit {
				delete(body, "url")
				delete(body, "url_title")
				changed = true
			} else if trimmed != urlStr {
				body["url"] = trimmed
				changed = true
			}
		}
	}
	if titleRaw, exists := body["url_title"]; exists {
		if _, hasURL := body["url"]; !hasURL {
			delete(body, "url_title")
			changed = true
		} else if urlTitle, ok := titleRaw.(string); ok {
			if strings.TrimSpace(urlTitle) == "" {
				delete(body, "url_title")
				changed = true
			} else if cut, truncated := truncateWebhookText(urlTitle, pushoverURLTitleLimit, webhookBudgetTruncationMarker); truncated {
				body["url_title"] = cut
				changed = true
			}
		}
	}

	// Normalize priority and enforce emergency retry/expire requirements.
	if fitPushoverPriorityAndEmergency(body) {
		changed = true
	}

	if !changed {
		return payload
	}
	if encoded, ok := encodeWebhookJSONBody(body); ok {
		return encoded
	}
	return payload
}

func pushoverFallbackMessage(title any) string {
	if s, ok := title.(string); ok {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			cut, _ := truncateWebhookText(trimmed, pushoverMessageLimit, webhookBudgetTruncationMarker)
			return cut
		}
	}
	return "Pulse Alert"
}

func normalizePushoverDevices(raw string) string {
	var valid []string
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" || len(name) > pushoverDeviceNameLimit {
			continue
		}
		ok := true
		for i := 0; i < len(name); i++ {
			c := name[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
				ok = false
				break
			}
		}
		if ok {
			valid = append(valid, name)
		}
	}
	return strings.Join(valid, ",")
}

func fitPushoverTimestamp(body map[string]any, raw any) bool {
	switch v := raw.(type) {
	case json.Number:
		if n, err := strconv.ParseInt(v.String(), 10, 64); err == nil && n >= 0 {
			return false
		}
		delete(body, "timestamp")
		return true
	case string:
		trimmed := strings.TrimSpace(v)
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil && n >= 0 {
			body["timestamp"] = n
			return true
		}
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil && parsed.Unix() >= 0 {
			body["timestamp"] = parsed.Unix()
			return true
		}
		delete(body, "timestamp")
		return true
	default:
		delete(body, "timestamp")
		return true
	}
}

func fitPushoverPriorityAndEmergency(body map[string]any) bool {
	changed := false
	rawPriority, hasPriorityKey := body["priority"]
	priority, hasPriority, convertedPriority := parsePushoverPriority(rawPriority)
	if hasPriorityKey && !hasPriority {
		delete(body, "priority")
		changed = true
	} else if convertedPriority {
		body["priority"] = priority
		changed = true
	}

	if !hasPriority || priority != pushoverEmergencyPriority {
		for _, key := range []string{"retry", "expire"} {
			raw, exists := body[key]
			if !exists {
				continue
			}
			val, ok, converted := parsePushoverIntField(raw)
			if !ok {
				delete(body, key)
				changed = true
			} else if converted {
				body[key] = val
				changed = true
			}
		}
		return changed
	}

	if fitPushoverEmergencyParam(body, "retry", pushoverDefaultRetrySeconds, pushoverMinRetrySeconds, 0) {
		changed = true
	}
	if fitPushoverEmergencyParam(body, "expire", pushoverDefaultExpireSeconds, 1, pushoverMaxExpireSeconds) {
		changed = true
	}
	return changed
}

func fitPushoverEmergencyParam(body map[string]any, key string, fallback, minVal, maxVal int64) bool {
	val, ok, converted := parsePushoverIntField(body[key])
	target := val
	if !ok || val <= 0 {
		target = fallback
	} else if minVal > 0 && val < minVal {
		target = minVal
	} else if maxVal > 0 && val > maxVal {
		target = maxVal
	}
	if !ok || converted || target != val {
		body[key] = target
		return true
	}
	return false
}

func parsePushoverPriority(raw any) (int64, bool, bool) {
	if val, ok, converted := parsePushoverIntField(raw); ok {
		if val < pushoverMinPriority || val > pushoverEmergencyPriority {
			return 0, false, false
		}
		return val, true, converted
	}
	if s, ok := raw.(string); ok {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "lowest":
			return -2, true, true
		case "low":
			return -1, true, true
		case "normal":
			return 0, true, true
		case "high":
			return 1, true, true
		case "emergency":
			return 2, true, true
		}
	}
	return 0, false, false
}

// parsePushoverIntField reads a Pushover integer parameter from a JSON number
// or numeric string. converted is true when the input was a string and should
// be rewritten as a JSON integer.
func parsePushoverIntField(raw any) (value int64, ok bool, converted bool) {
	switch v := raw.(type) {
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, 64)
		return n, err == nil, false
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil, err == nil
	default:
		return 0, false, false
	}
}
