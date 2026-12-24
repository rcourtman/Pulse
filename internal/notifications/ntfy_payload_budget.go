package notifications

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ntfy publishes a request body as the message only when it is valid UTF-8
// and at most the server's message-size-limit, which defaults to 4,096 bytes
// (ntfy keeps that default because FCM and APNS cap payloads near 4 KB).
// A larger or non-UTF-8 body is treated as a file attachment instead: on
// ntfy.sh the phone shows "You received a file: attachment.txt" rather than
// the alert, and a self-hosted server without an attachment cache rejects the
// whole publish with HTTP 400, which the queue records as a terminal rejected
// failure that retries cannot fix. Budgets here are counted in bytes, not code
// points, because that is what ntfy measures.
const (
	ntfyMessageByteLimit  = 4096
	ntfyTruncationMarker  = "…"
	ntfyOmissionByteSpare = 40 // "\n… and NNNNN more not shown" plus margin
)

// ntfyGroupedMessage builds the {{.Message}} of a grouped ntfy firing alert
// within budget bytes, leaving room for the built-in heading, details block
// and Pulse link around it. When every line fits it returns the ordinary
// multi-line format unchanged; otherwise it lists as many whole alert lines
// as fit and states how many were left out.
func ntfyGroupedMessage(primary string, total int, others []string, budget int) string {
	head := fmt.Sprintf("%s\n\n%s:\n", primary, moreAlerts(total-1))
	full := head + strings.Join(others, "\n")
	if budget <= 0 || len(full) <= budget {
		return full
	}

	// A primary message that alone exhausts the budget is cut so the count
	// of alerts in the batch still reaches the phone.
	if len(head)+ntfyOmissionByteSpare > budget {
		suffix := fmt.Sprintf("\n\n%s:\n", moreAlerts(total-1))
		primary, _ = truncateNtfyText(primary, budget-len(suffix)-ntfyOmissionByteSpare)
		head = primary + suffix
	}

	used := len(head) + ntfyOmissionByteSpare
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, line := range others {
		cost := len(line)
		if shown > 0 {
			cost++ // leading newline
		}
		if used+cost > budget {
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

// ntfyResolvedList builds the plain-text body of a grouped ntfy recovery
// within budget bytes: the header line followed by one "- entry" line per
// resolved alert. When every entry fits the ordinary list is returned
// unchanged; otherwise whole entries are kept and the omitted count is stated.
func ntfyResolvedList(header string, entries []string, budget int) string {
	var full strings.Builder
	full.WriteString(header)
	for _, entry := range entries {
		full.WriteString("- ")
		full.WriteString(entry)
		full.WriteByte('\n')
	}
	if budget <= 0 || full.Len() <= budget {
		return full.String()
	}

	used := len(header) + ntfyOmissionByteSpare
	var b strings.Builder
	b.WriteString(header)
	shown := 0
	for _, entry := range entries {
		cost := len(entry) + 3 // "- " + "\n"
		if used+cost > budget {
			break
		}
		b.WriteString("- ")
		b.WriteString(entry)
		b.WriteByte('\n')
		used += cost
		shown++
	}
	fmt.Fprintf(&b, "… and %d more not shown\n", len(entries)-shown)
	return b.String()
}

// fitNtfyBody returns an ntfy publish body that ntfy delivers as a message:
// valid UTF-8 of at most ntfyMessageByteLimit bytes. A body that already
// qualifies is returned unchanged byte for byte. Invalid UTF-8 sequences are
// replaced with U+FFFD, and an oversized body is cut at a rune boundary and
// ends with an ellipsis. This is the backstop for every ntfy send, including
// custom templates; built-in grouped bodies are fitted line by line first.
func fitNtfyBody(payload []byte) []byte {
	if len(payload) <= ntfyMessageByteLimit && utf8.Valid(payload) {
		return payload
	}
	text := strings.ToValidUTF8(string(payload), "�")
	cut, _ := truncateNtfyText(text, ntfyMessageByteLimit)
	return []byte(cut)
}

// truncateNtfyText cuts valid UTF-8 text to at most limit bytes, ending with
// an ellipsis when anything was removed. It never splits a UTF-8 sequence.
func truncateNtfyText(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	keep := limit - len(ntfyTruncationMarker)
	if keep <= 0 {
		if limit >= len(ntfyTruncationMarker) {
			return ntfyTruncationMarker, true
		}
		return "", true
	}
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return strings.TrimRight(text[:keep], " \t\r\n,;") + ntfyTruncationMarker, true
}

// ntfyBuiltInFiringMessage returns the {{.Message}} for a built-in ntfy firing
// body sized so the whole rendered body stays within ntfyMessageByteLimit.
// It measures the exact bytes the built-in template adds around the message by
// rendering it with an empty message. On any render problem, or when the
// surrounding text alone leaves no room, data.Message is returned unchanged and
// fitNtfyBody remains the backstop.
func (n *NotificationManager) ntfyBuiltInFiringMessage(webhook WebhookConfig, data WebhookPayloadData, primary string, total int, others []string) string {
	templateStr, ok := webhookServiceTemplate(webhook, webhookRenderModeGrouped)
	if !ok {
		return data.Message
	}
	probe := data
	probe.Message = ""
	rendered, err := n.generatePayloadFromTemplateWithService(templateStr, probe, "ntfy")
	if err != nil {
		return data.Message
	}
	budget := ntfyMessageByteLimit - len(rendered)
	if budget <= 0 {
		return data.Message
	}
	if len(others) > 0 {
		return ntfyGroupedMessage(primary, total, others, budget)
	}
	cut, _ := truncateNtfyText(strings.ToValidUTF8(data.Message, "�"), budget)
	return cut
}
