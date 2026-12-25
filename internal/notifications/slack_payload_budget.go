package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Slack Incoming Webhooks reject a whole Block Kit payload with HTTP 400
// (invalid_blocks) when any block breaks its documented text length, element
// count, or non-empty requirement. The notification queue settles HTTP 400 as
// a terminal rejected failure that retries cannot fix.
//
// Limits follow Slack's Block Kit reference (counted in Unicode code points):
//   - top-level blocks / attachment blocks: max 50
//   - header text: non-empty, max 150
//   - section text: non-empty, max 3,000
//   - section fields: max 10 items, each non-empty, max 2,000
//   - context elements: max 10 items, each text object non-empty, max 3,000
//   - top-level fallback text: max 40,000
const (
	slackBlocksLimit           = 50
	slackHeaderTextLimit       = 150
	slackSectionTextLimit      = 3000
	slackSectionFieldsLimit    = 10
	slackSectionFieldTextLimit = 2000
	slackContextElementsLimit  = 10
	slackContextTextLimit      = 3000
	slackTextLimit             = 40000
	slackTruncationMarker      = "…"
	slackGroupedOmissionBuffer = 40
)

// slackTextSize is the length of text once the template has escaped it.
func slackTextSize(text string) int { return utf8.RuneCountInString(slackText(text)) }

// slackGroupedMessage builds the section text of a grouped Slack firing alert
// within Slack's 3,000-character section.text limit. When every alert line fits
// it returns the ordinary multi-line format unchanged; otherwise it keeps as
// many whole alert lines as fit and states how many were left out.
func slackGroupedMessage(primary string, total int, others []string) string {
	return fitGroupedAlertLines(primary, total, others, slackSectionTextLimit, slackGroupedOmissionBuffer, slackTruncationMarker, "\n", slackTextSize)
}

// fitGroupedAlertLines builds a multi-line grouped firing alert summary within
// limit Unicode code points, keeping whole alert lines and stating how many
// were omitted when the full list exceeds limit. separator goes between lines:
// Slack and Mattermost show a line break, Markdown needs a blank line. size measures text as the
// service will receive it, after the template has escaped it.
func fitGroupedAlertLines(primary string, total int, others []string, limit, omissionBuffer int, marker, separator string, size func(string) int) string {
	head := fmt.Sprintf("%s\n\n%s:%s", primary, moreAlerts(total-1), separator)
	full := head + strings.Join(others, separator)
	if size(full) <= limit {
		return full
	}

	omissionHead := fmt.Sprintf("\n\n%s:%s", moreAlerts(total-1), separator)
	maxPrimary := limit - size(omissionHead) - omissionBuffer
	if maxPrimary < 0 {
		maxPrimary = 0
	}
	if size(primary) > maxPrimary {
		full := primary
		for keep := maxPrimary; size(primary) > maxPrimary; {
			primary, _ = truncateWebhookText(full, keep, marker)
			keep = keep * maxPrimary / max(size(primary), maxPrimary+1)
		}
		head = fmt.Sprintf("%s\n\n%s:%s", primary, moreAlerts(total-1), separator)
	}

	used := size(head) + omissionBuffer
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, line := range others {
		cost := size(line)
		if shown > 0 {
			cost += len(separator)
		}
		if used+cost > limit {
			break
		}
		if shown > 0 {
			b.WriteString(separator)
		}
		b.WriteString(line)
		used += cost
		shown++
	}
	if shown > 0 {
		b.WriteString(separator)
	}
	fmt.Fprintf(&b, "… and %d more not shown", len(others)-shown)
	return b.String()
}

// slackGroupedResolvedMessage builds the section text of a grouped Slack
// recovery notification within Slack's 3,000-character section.text limit.
// When every entry fits it returns the ordinary semicolon-separated list
// unchanged; otherwise it keeps whole entries and states how many were omitted.
func slackGroupedResolvedMessage(verb string, total int, entries []string) string {
	return fitGroupedResolvedEntries(verb, total, entries, slackSectionTextLimit, slackGroupedOmissionBuffer, slackTextSize)
}

// fitGroupedResolvedEntries builds a semicolon-separated grouped recovery
// summary within limit Unicode code points, keeping whole entries and stating
// how many were omitted when the full list exceeds limit.
func fitGroupedResolvedEntries(verb string, total int, entries []string, limit, omissionBuffer int, size func(string) int) string {
	head := fmt.Sprintf("%d alerts %s: ", total, verb)
	full := head + strings.Join(entries, "; ")
	if size(full) <= limit {
		return full
	}

	used := size(head) + omissionBuffer
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, entry := range entries {
		cost := size(entry)
		if shown > 0 {
			cost += 2 // "; "
		}
		if used+cost > limit {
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

// fitSlackPayload returns a rendered Slack webhook JSON body that Slack's
// Block Kit validator can accept. It bounds block counts, text object lengths,
// field/context element counts, and drops empty text objects or empty blocks
// that would otherwise fail with HTTP 400 invalid_blocks.
//
// A JSON body that already satisfies Slack's limits, or a non-object body, is
// returned unchanged byte for byte so valid custom templates stay intact.
func fitSlackPayload(payload []byte) []byte {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil || body == nil {
		return payload
	}

	changed := false

	if text, ok := body["text"].(string); ok {
		if cut, truncated := truncateSlackText(text, slackTextLimit); truncated {
			body["text"] = cut
			changed = true
		}
	}

	if rawBlocks, hasBlocks := body["blocks"]; hasBlocks {
		if blocks, ok := rawBlocks.([]any); ok {
			fitted, blocksChanged := fitSlackBlocks(blocks)
			if blocksChanged {
				if len(fitted) == 0 {
					delete(body, "blocks")
				} else {
					body["blocks"] = fitted
				}
				changed = true
			}
		}
	}

	if rawAttachments, hasAttachments := body["attachments"]; hasAttachments {
		if attachments, ok := rawAttachments.([]any); ok {
			for _, rawAtt := range attachments {
				att, ok := rawAtt.(map[string]any)
				if !ok {
					continue
				}
				if rawAttBlocks, ok := att["blocks"].([]any); ok {
					fitted, blocksChanged := fitSlackBlocks(rawAttBlocks)
					if blocksChanged {
						if len(fitted) == 0 {
							delete(att, "blocks")
						} else {
							att["blocks"] = fitted
						}
						changed = true
					}
				}
			}
		}
	}

	// If fitting removed all blocks and no attachments remain, ensure top-level
	// text is non-empty so Slack does not reject an empty message with no_text.
	_, hasBlocks := body["blocks"]
	_, hasAttachments := body["attachments"]
	if changed && !hasBlocks && !hasAttachments {
		text, _ := body["text"].(string)
		if strings.TrimSpace(text) == "" {
			body["text"] = "Pulse Alert"
		}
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

func fitSlackBlocks(blocks []any) ([]any, bool) {
	if len(blocks) == 0 {
		return blocks, true
	}

	changed := false
	kept := make([]any, 0, len(blocks))
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		keep, blockChanged := fitSlackBlock(block)
		if blockChanged {
			changed = true
		}
		if keep {
			kept = append(kept, block)
		} else {
			changed = true
		}
	}

	if len(kept) > slackBlocksLimit {
		kept = kept[:slackBlocksLimit]
		changed = true
	}

	return kept, changed
}

func fitSlackBlock(block map[string]any) (keep bool, changed bool) {
	blockType, _ := block["type"].(string)
	switch blockType {
	case "header":
		textObj, ok := block["text"].(map[string]any)
		if !ok {
			return false, true
		}
		valid, textChanged := fitSlackTextObject(textObj, slackHeaderTextLimit)
		if !valid {
			return false, true
		}
		return true, textChanged

	case "section":
		hasValidText := false
		if rawText, exists := block["text"]; exists {
			if textObj, ok := rawText.(map[string]any); ok {
				valid, textChanged := fitSlackTextObject(textObj, slackSectionTextLimit)
				if textChanged {
					changed = true
				}
				if valid {
					hasValidText = true
				} else {
					delete(block, "text")
					changed = true
				}
			} else if rawText == nil {
				delete(block, "text")
				changed = true
			} else {
				hasValidText = true
			}
		}

		hasValidFields := false
		if rawFields, exists := block["fields"]; exists {
			if fields, ok := rawFields.([]any); ok {
				keptFields := make([]any, 0, len(fields))
				for _, rawField := range fields {
					fieldObj, ok := rawField.(map[string]any)
					if !ok {
						keptFields = append(keptFields, rawField)
						continue
					}
					valid, fieldChanged := fitSlackTextObject(fieldObj, slackSectionFieldTextLimit)
					if fieldChanged {
						changed = true
					}
					if valid {
						keptFields = append(keptFields, fieldObj)
					} else {
						changed = true
					}
				}
				if len(keptFields) > slackSectionFieldsLimit {
					keptFields = keptFields[:slackSectionFieldsLimit]
					changed = true
				}
				if len(keptFields) == 0 {
					delete(block, "fields")
					changed = true
				} else {
					if len(keptFields) != len(fields) {
						block["fields"] = keptFields
						changed = true
					}
					hasValidFields = true
				}
			} else if rawFields == nil {
				delete(block, "fields")
				changed = true
			} else {
				hasValidFields = true
			}
		}

		if !hasValidText && !hasValidFields {
			return false, true
		}
		return true, changed

	case "context":
		rawElements, exists := block["elements"]
		if !exists {
			return false, true
		}
		elements, ok := rawElements.([]any)
		if !ok {
			return true, false
		}
		keptElements := make([]any, 0, len(elements))
		for _, rawElem := range elements {
			elemObj, ok := rawElem.(map[string]any)
			if !ok {
				keptElements = append(keptElements, rawElem)
				continue
			}
			elemType, _ := elemObj["type"].(string)
			_, hasTextKey := elemObj["text"]
			if elemType == "mrkdwn" || elemType == "plain_text" || hasTextKey {
				valid, elemChanged := fitSlackTextObject(elemObj, slackContextTextLimit)
				if elemChanged {
					changed = true
				}
				if valid {
					keptElements = append(keptElements, elemObj)
				} else {
					changed = true
				}
			} else {
				keptElements = append(keptElements, elemObj)
			}
		}
		if len(keptElements) > slackContextElementsLimit {
			keptElements = keptElements[:slackContextElementsLimit]
			changed = true
		}
		if len(keptElements) == 0 {
			return false, true
		}
		if len(keptElements) != len(elements) {
			block["elements"] = keptElements
			changed = true
		}
		return true, changed

	default:
		return true, false
	}
}

func fitSlackTextObject(obj map[string]any, limit int) (valid bool, changed bool) {
	rawText, exists := obj["text"]
	if !exists || rawText == nil {
		return false, true
	}
	text, ok := rawText.(string)
	if !ok {
		return true, false
	}
	if strings.TrimSpace(text) == "" {
		return false, true
	}
	if cut, truncated := truncateSlackText(text, limit); truncated {
		obj["text"] = cut
		return true, true
	}
	return true, false
}

// truncateSlackText cuts text to at most limit Unicode code points, ending
// with an ellipsis when anything was removed. It never splits a UTF-8 sequence.
func truncateSlackText(text string, limit int) (string, bool) {
	cut, truncated := truncateWebhookText(text, limit, slackTruncationMarker)
	if !truncated {
		return cut, false
	}
	// Do not leave half of an escaped character, such as "&am", before the marker.
	body := strings.TrimSuffix(cut, slackTruncationMarker)
	if i := strings.LastIndexByte(body, '&'); i >= 0 {
		for _, entity := range []string{"&amp;", "&lt;", "&gt;"} {
			if tail := body[i:]; len(tail) < len(entity) && strings.HasPrefix(entity, tail) {
				return body[:i] + slackTruncationMarker, true
			}
		}
	}
	return cut, true
}

// truncateWebhookText cuts text to at most limit Unicode code points, ending
// with marker when anything was removed. It never splits a UTF-8 sequence.
func truncateWebhookText(text string, limit int, marker string) (string, bool) {
	if len(text) <= limit || utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	markerLen := utf8.RuneCountInString(marker)
	if limit <= markerLen {
		end := 0
		for i := 0; i < limit && end < len(text); i++ {
			_, size := utf8.DecodeRuneInString(text[end:])
			end += size
		}
		return text[:end], true
	}
	keep := limit - markerLen
	end := 0
	for i := 0; i < keep && end < len(text); i++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	trimmed := strings.TrimRight(text[:end], " \t\r\n,")
	if trimmed == "" {
		trimmed = text[:end]
	}
	return trimmed + marker, true
}
