package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Discord rejects a whole webhook message with HTTP 400 when any embed breaks
// one of its documented limits. The queue records that as a rejected,
// terminal delivery, so nothing reaches the channel and a retry cannot help.
// These limits come from Discord's message and embed reference; character
// counts are Unicode code points.
const (
	discordContentLimit          = 2000
	discordEmbedsLimit           = 10
	discordEmbedTitleLimit       = 256
	discordEmbedDescriptionLimit = 4096
	discordEmbedFieldsLimit      = 25
	discordFieldNameLimit        = 256
	discordFieldValueLimit       = 1024
	discordFooterTextLimit       = 2048
	discordAuthorNameLimit       = 256
	// The title, description, field names and values, footer text and author
	// names of every embed in one message together share this budget.
	discordMessageEmbedTextLimit = 6000
)

const discordTruncationMarker = "…"

// discordGroupedOmissionReserve leaves room for the omission note below at any
// realistic group size.
const discordGroupedOmissionReserve = 40

// Fit whole recovery entries after accounting for Discord's text escaping.
// The final embed limiter cannot tell where one recovery ends and another starts.
func discordGroupedResolvedMessage(verb string, total int, entries []string) string {
	return fitGroupedResolvedEntries(verb, total, entries, discordEmbedDescriptionLimit, discordGroupedOmissionReserve, chatTextSize)
}

// discordGroupedMessage builds the embed description of a grouped Discord
// alert: the primary message, the group size and one line per other alert.
// When every line fits within the description limit the text is unchanged.
// Otherwise it lists as many whole lines as fit and states how many were left
// out, so the recipient knows the message is partial and the count still
// covers the whole group. The other alerts stay in Pulse's alert list.
func discordGroupedMessage(primary string, total int, others []string) string {
	head := fmt.Sprintf("%s | %s: ", primary, moreAlerts(total-1))
	full := head + strings.Join(others, ", ")
	if chatTextSize(full) <= discordEmbedDescriptionLimit {
		return full
	}
	omissionHead := fmt.Sprintf(" | %s: ", moreAlerts(total-1))
	maxPrimary := max(discordEmbedDescriptionLimit-chatTextSize(omissionHead)-discordGroupedOmissionReserve, 0)
	if chatTextSize(primary) > maxPrimary {
		orig := primary
		for keep := maxPrimary; chatTextSize(primary) > maxPrimary; {
			primary, _ = truncateWebhookText(orig, keep, discordTruncationMarker)
			keep = keep * maxPrimary / max(chatTextSize(primary), maxPrimary+1)
		}
		head = primary + omissionHead
	}
	used := chatTextSize(head) + discordGroupedOmissionReserve
	var b strings.Builder
	b.WriteString(head)
	shown := 0
	for _, line := range others {
		cost := chatTextSize(line)
		if shown > 0 {
			cost += 2
		}
		if used+cost > discordEmbedDescriptionLimit {
			break
		}
		if shown > 0 {
			b.WriteString(", ")
		}
		b.WriteString(line)
		used += cost
		shown++
	}
	if shown > 0 {
		b.WriteString(", ")
	}
	fmt.Fprintf(&b, "… and %d more not shown", len(others)-shown)
	return b.String()
}

// fitDiscordPayload returns a rendered Discord webhook body that Discord can
// accept. Two shapes are rejected otherwise and reach nobody:
//
//   - an embed field with an empty value. The built-in template always emits
//     a Node field, and alerts with no node (Pulse's own system alerts, such
//     as stalled monitoring or a missed heartbeat) render it as "".
//   - a grouped alert whose description lists more alerts than 4,096
//     characters can hold.
//
// Empty fields carry no information and are dropped; oversized text is cut
// with a trailing ellipsis. A body that is already within limits, or that is
// not a JSON object, is returned unchanged byte for byte, so custom templates
// that Discord already accepts are left exactly as the user wrote them.
func fitDiscordPayload(payload []byte) []byte {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var message map[string]any
	if err := decoder.Decode(&message); err != nil || message == nil {
		return payload
	}

	changed := false
	if content, ok := message["content"].(string); ok {
		if cut, truncated := truncateDiscordText(content, discordContentLimit); truncated {
			message["content"] = cut
			changed = true
		}
	}

	if embeds, ok := message["embeds"].([]any); ok {
		if len(embeds) > discordEmbedsLimit {
			embeds = embeds[:discordEmbedsLimit]
			message["embeds"] = embeds
			changed = true
		}
		for _, raw := range embeds {
			if embed, ok := raw.(map[string]any); ok && fitDiscordEmbed(embed) {
				changed = true
			}
		}
		if fitted, ok := fitDiscordMessageEmbedText(embeds); ok {
			message["embeds"] = fitted
			changed = true
		}
	}

	if !changed {
		return payload
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(message); err != nil {
		return payload
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func fitDiscordEmbed(embed map[string]any) bool {
	changed := fitDiscordStringKey(embed, "title", discordEmbedTitleLimit)
	if fitDiscordStringKey(embed, "description", discordEmbedDescriptionLimit) {
		changed = true
	}
	if footer, ok := embed["footer"].(map[string]any); ok && fitDiscordStringKey(footer, "text", discordFooterTextLimit) {
		changed = true
	}
	if author, ok := embed["author"].(map[string]any); ok && fitDiscordStringKey(author, "name", discordAuthorNameLimit) {
		changed = true
	}

	fields, ok := embed["fields"].([]any)
	if !ok {
		return changed
	}
	kept := make([]any, 0, len(fields))
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		if discordFieldTextEmpty(field["name"]) || discordFieldTextEmpty(field["value"]) {
			changed = true
			continue
		}
		if fitDiscordStringKey(field, "name", discordFieldNameLimit) {
			changed = true
		}
		if fitDiscordStringKey(field, "value", discordFieldValueLimit) {
			changed = true
		}
		kept = append(kept, field)
	}
	if len(kept) > discordEmbedFieldsLimit {
		kept = kept[:discordEmbedFieldsLimit]
		changed = true
	}
	if len(kept) != len(fields) {
		embed["fields"] = kept
	}
	return changed
}

// discordFieldTextEmpty reports a field name or value that Discord rejects as
// missing. Non-string values (a number from a custom template, say) are left
// for Discord to judge.
func discordFieldTextEmpty(value any) bool {
	if value == nil {
		return true
	}
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) == ""
}

// fitDiscordMessageEmbedText keeps the combined embed text within Discord's
// per-message budget. Descriptions carry the variable alert list, so they are
// shortened first, from the last embed back; trailing fields go only if that
// is not enough, and trailing embeds only after that. A single embed always
// fits once its description and fields are gone, because its title, footer
// and author are each already capped.
func fitDiscordMessageEmbedText(embeds []any) ([]any, bool) {
	over := discordEmbedTextLength(embeds) - discordMessageEmbedTextLimit
	if over <= 0 {
		return embeds, false
	}
	for i := len(embeds) - 1; i >= 0 && over > 0; i-- {
		embed, ok := embeds[i].(map[string]any)
		if !ok {
			continue
		}
		description, ok := embed["description"].(string)
		if !ok {
			continue
		}
		length := utf8.RuneCountInString(description)
		keep := length - over
		if keep <= utf8.RuneCountInString(discordTruncationMarker) {
			delete(embed, "description")
			over -= length
			continue
		}
		embed["description"], _ = truncateDiscordText(description, keep)
		over -= length - utf8.RuneCountInString(embed["description"].(string))
	}
	for i := len(embeds) - 1; i >= 0 && over > 0; i-- {
		embed, ok := embeds[i].(map[string]any)
		if !ok {
			continue
		}
		fields, ok := embed["fields"].([]any)
		for ok && len(fields) > 0 && over > 0 {
			last := fields[len(fields)-1]
			fields = fields[:len(fields)-1]
			if field, isMap := last.(map[string]any); isMap {
				over -= discordTextLength(field["name"]) + discordTextLength(field["value"])
			}
		}
		if ok {
			embed["fields"] = fields
		}
	}
	for len(embeds) > 1 && discordEmbedTextLength(embeds) > discordMessageEmbedTextLimit {
		embeds = embeds[:len(embeds)-1]
	}
	return embeds, true
}

func discordEmbedTextLength(embeds []any) int {
	total := 0
	for _, raw := range embeds {
		embed, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		total += discordTextLength(embed["title"]) + discordTextLength(embed["description"])
		if footer, ok := embed["footer"].(map[string]any); ok {
			total += discordTextLength(footer["text"])
		}
		if author, ok := embed["author"].(map[string]any); ok {
			total += discordTextLength(author["name"])
		}
		if fields, ok := embed["fields"].([]any); ok {
			for _, rawField := range fields {
				if field, ok := rawField.(map[string]any); ok {
					total += discordTextLength(field["name"]) + discordTextLength(field["value"])
				}
			}
		}
	}
	return total
}

func discordTextLength(value any) int {
	text, _ := value.(string)
	return utf8.RuneCountInString(text)
}

func fitDiscordStringKey(object map[string]any, key string, limit int) bool {
	text, ok := object[key].(string)
	if !ok {
		return false
	}
	cut, truncated := truncateDiscordText(text, limit)
	if truncated {
		object[key] = cut
	}
	return truncated
}

// truncateDiscordText cuts text to at most limit code points, ending with an
// ellipsis when anything was removed. It never splits a UTF-8 sequence.
func truncateDiscordText(text string, limit int) (string, bool) {
	return truncateWebhookText(text, limit, discordTruncationMarker)
}
