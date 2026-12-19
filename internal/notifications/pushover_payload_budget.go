package notifications

import (
	"bytes"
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
	pushoverEmergencyPriority     = 2
	pushoverMinRetrySeconds       = 30
	pushoverDefaultRetrySeconds   = 60
	pushoverMaxExpireSeconds      = 10800
	pushoverDefaultExpireSeconds  = 3600
	pushoverTruncationMarker      = "…"
	pushoverGroupedOmissionBuffer = 36
)

// pushoverGroupedMessage builds the message body of a grouped Pushover firing
// alert within messageBudget Unicode code points (leaving room for the
// built-in details block that follows {{.Message}}). When every line fits it
// returns the ordinary multi-line format unchanged; otherwise it lists as many
// whole alert lines as fit and states how many were left out.
func pushoverGroupedMessage(primary string, total int, others []string, messageBudget int) string {
	head := fmt.Sprintf("%s\n\nAll %d alerts:\n", primary, total)
	full := head + strings.Join(others, "\n")
	if messageBudget <= 0 || utf8.RuneCountInString(full) <= messageBudget {
		return full
	}

	used := utf8.RuneCountInString(head) + pushoverGroupedOmissionBuffer
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, line := range others {
		cost := utf8.RuneCountInString(line)
		if shown > 0 {
			cost++ // leading newline
		}
		if used+cost > messageBudget {
			break
		}
		if shown > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		used += cost
		shown++
	}
	if shown > 0 {
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "… and %d more not shown", len(others)-shown)
	return b.String()
}

// pushoverGroupedResolvedMessage builds the message body of a grouped Pushover
// recovery alert within messageBudget Unicode code points. When every entry
// fits it returns the ordinary semicolon-separated list unchanged; otherwise
// it keeps whole entries and states how many were omitted.
func pushoverGroupedResolvedMessage(total int, entries []string, messageBudget int) string {
	head := fmt.Sprintf("%d alerts resolved: ", total)
	full := head + strings.Join(entries, "; ")
	if messageBudget <= 0 || utf8.RuneCountInString(full) <= messageBudget {
		return full
	}

	used := utf8.RuneCountInString(head) + pushoverGroupedOmissionBuffer
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, entry := range entries {
		cost := utf8.RuneCountInString(entry)
		if shown > 0 {
			cost += 2 // "; "
		}
		if used+cost > messageBudget {
			break
		}
		if shown > 0 {
			b.WriteString("; ")
		}
		b.WriteString(entry)
		used += cost
		shown++
	}
	if shown > 0 {
		b.WriteString("; ")
	}
	fmt.Fprintf(&b, "… and %d more not shown", len(entries)-shown)
	return b.String()
}

// pushoverBuiltInFiringDetailsLen returns the exact rune count of the details
// block appended after {{.Message}} in the built-in Pushover firing template.
func pushoverBuiltInFiringDetailsLen(data WebhookPayloadData) int {
	var b strings.Builder
	b.WriteString("\n\n• Resource: ")
	b.WriteString(data.ResourceName)
	if data.Node != "" {
		b.WriteString("\n• Node: ")
		b.WriteString(data.Node)
	}
	b.WriteString("\n• Type: ")
	if data.Type != "" {
		b.WriteString(strings.ToUpper(data.Type[:1]) + strings.ToLower(data.Type[1:]))
	}
	if data.Type == "diskRead" || data.Type == "diskWrite" {
		fmt.Fprintf(&b, "\n• Value: %.1f MB/s\n• Threshold: %.0f MB/s", data.Value, data.Threshold)
	} else {
		fmt.Fprintf(&b, "\n• Value: %.1f%%\n• Threshold: %.0f%%", data.Value, data.Threshold)
	}
	b.WriteString("\n• Duration: ")
	b.WriteString(data.Duration)
	return utf8.RuneCountInString(b.String())
}

// pushoverBuiltInResolvedDetailsLen returns the exact rune count of the details
// block appended after {{.Message}} in the built-in Pushover resolved template.
func pushoverBuiltInResolvedDetailsLen(data WebhookPayloadData) int {
	var b strings.Builder
	b.WriteString("\n\n• Resource: ")
	b.WriteString(data.ResourceName)
	if data.Node != "" {
		b.WriteString("\n• Node: ")
		b.WriteString(data.Node)
	}
	b.WriteString("\n• Type: ")
	if data.Type != "" {
		b.WriteString(strings.ToUpper(data.Type[:1]) + strings.ToLower(data.Type[1:]))
	}
	b.WriteString("\n• Duration: ")
	b.WriteString(data.Duration)
	b.WriteString("\n• Resolved At: ")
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
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil || body == nil {
		return payload
	}

	changed := false

	// Title limit (250 characters).
	if title, ok := body["title"].(string); ok {
		if cut, truncated := truncatePushoverText(title, pushoverTitleLimit); truncated {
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
		} else if cut, truncated := truncatePushoverText(msg, pushoverMessageLimit); truncated {
			body["message"] = cut
			changed = true
		}
	}

	// Omit blank device rather than sending an empty device name.
	if devRaw, exists := body["device"]; exists {
		if devRaw == nil {
			delete(body, "device")
			changed = true
		} else if dev, ok := devRaw.(string); ok {
			trimmed := strings.TrimSpace(dev)
			if trimmed == "" {
				delete(body, "device")
				changed = true
			} else if trimmed != dev {
				body["device"] = trimmed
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
				if _, hasURLTitle := body["url_title"]; hasURLTitle {
					delete(body, "url_title")
				}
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
			} else if cut, truncated := truncatePushoverText(urlTitle, pushoverURLTitleLimit); truncated {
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

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(body); err != nil {
		return payload
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func pushoverFallbackMessage(title any) string {
	if s, ok := title.(string); ok {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			cut, _ := truncatePushoverText(trimmed, pushoverMessageLimit)
			return cut
		}
	}
	return "Pulse Alert"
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
		if trimmed == "" {
			delete(body, "timestamp")
			return true
		}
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
	priority, hasPriority, convertedPriority := parsePushoverIntField(body["priority"])
	if convertedPriority {
		body["priority"] = priority
		changed = true
	}

	if !hasPriority || priority != pushoverEmergencyPriority {
		// Normalize string retry/expire if present from custom fields, or drop blank.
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

	// Emergency priority (2) requires integer retry >= 30 and 1 <= expire <= 10800.
	retry, okRetry, convertedRetry := parsePushoverIntField(body["retry"])
	switch {
	case !okRetry || retry <= 0:
		body["retry"] = pushoverDefaultRetrySeconds
		changed = true
	case retry < pushoverMinRetrySeconds:
		body["retry"] = pushoverMinRetrySeconds
		changed = true
	case convertedRetry:
		body["retry"] = retry
		changed = true
	}

	expire, okExpire, convertedExpire := parsePushoverIntField(body["expire"])
	switch {
	case !okExpire || expire <= 0:
		body["expire"] = pushoverDefaultExpireSeconds
		changed = true
	case expire > pushoverMaxExpireSeconds:
		body["expire"] = pushoverMaxExpireSeconds
		changed = true
	case convertedExpire:
		body["expire"] = expire
		changed = true
	}

	return changed
}

// parsePushoverIntField reads a Pushover integer parameter from a JSON number
// or numeric string. converted is true when the input was a string and should
// be rewritten as a JSON integer.
func parsePushoverIntField(raw any) (value int64, ok bool, converted bool) {
	switch v := raw.(type) {
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, 64)
		if err != nil {
			return 0, false, false
		}
		return n, true, false
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0, false, false
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return 0, false, false
		}
		return n, true, true
	default:
		return 0, false, false
	}
}

// truncatePushoverText cuts text to at most limit code points, ending with an
// ellipsis when anything was removed. It never splits a UTF-8 sequence.
func truncatePushoverText(text string, limit int) (string, bool) {
	if len(text) <= limit || utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	keep := limit - utf8.RuneCountInString(pushoverTruncationMarker)
	if keep < 0 {
		keep = 0
	}
	end := 0
	for i := 0; i < keep; i++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	return strings.TrimRight(text[:end], " \t\r\n,;") + pushoverTruncationMarker, true
}
