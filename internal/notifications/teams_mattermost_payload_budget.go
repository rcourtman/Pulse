package notifications

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Microsoft Teams incoming webhooks (both MessageCard and Adaptive Card /
// Workflows) enforce a 28 KB (28,672-byte) payload ceiling and reject
// OpenUri / Action.OpenUrl entries whose URL is blank or not HTTP(S) with
// HTTP 400/413. Mattermost enforces model.POST_MESSAGE_MAX_RUNES_V2 (16,383
// Unicode code points) and requires non-empty text or attachments. Gotify
// requires a non-empty message string (binding:"required"). The notification
// queue settles HTTP 400/413 as terminal rejected failures that retries cannot
// fix.
const (
	teamsPayloadByteLimit          = 28 * 1024
	teamsGroupedMessageLimit       = 16000
	teamsGroupedOmissionBuffer     = 40
	teamsDefaultSummary            = "Pulse Alert"
	mattermostTextRuneLimit        = 16383
	mattermostGroupedMessageLimit  = 14000
	mattermostGroupedOmissionSpare = 40
	gotifyDefaultMessage           = "Pulse Alert"
	webhookBudgetTruncationMarker  = "…"
)

// teamsGroupedMessage builds a grouped firing alert summary sized to leave
// comfortable headroom inside Microsoft Teams' 28 KB webhook payload limit.
func teamsGroupedMessage(primary string, total int, others []string) string {
	return fitGroupedAlertLines(primary, total, others, teamsGroupedMessageLimit, teamsGroupedOmissionBuffer, webhookBudgetTruncationMarker, "\n\n", "\n\n", "\n\n", chatTextSize)
}

// teamsGroupedResolvedMessage builds a grouped resolved summary for Teams
// within teamsGroupedMessageLimit code points, keeping whole entries.
func teamsGroupedResolvedMessage(verb string, total int, entries []string) string {
	return fitGroupedResolvedEntries(verb, total, entries, teamsGroupedMessageLimit, teamsGroupedOmissionBuffer, chatTextSize)
}

// mattermostGroupedMessage builds a grouped firing alert summary sized to leave
// room for the built-in Markdown table and header inside Mattermost's
// 16,383-rune post limit.
func mattermostGroupedMessage(primary string, total int, others []string) string {
	return fitGroupedAlertLines(primary, total, others, mattermostGroupedMessageLimit, mattermostGroupedOmissionSpare, webhookBudgetTruncationMarker, "\n\n", "\n", "\n", chatTextSize)
}

// mattermostGroupedResolvedMessage builds a grouped resolved summary for
// Mattermost within mattermostGroupedMessageLimit code points.
func mattermostGroupedResolvedMessage(verb string, total int, entries []string) string {
	return fitGroupedResolvedEntries(verb, total, entries, mattermostGroupedMessageLimit, mattermostGroupedOmissionSpare, chatTextSize)
}

// fitTeamsPayload returns a rendered Microsoft Teams MessageCard JSON body
// that Teams can accept:
//
//   - OpenUri potentialAction targets without a valid http(s) uri are dropped;
//     OpenUri actions with no valid targets are dropped; empty potentialAction
//     arrays are removed.
//   - summary is guaranteed non-empty when text is also empty.
//   - Total serialized UTF-8 byte length is kept within Microsoft Teams' 28 KB
//     (28,672-byte) payload ceiling by shrinking long text fields first and
//     trimming excess facts/sections only if needed.
//
// A JSON body that already satisfies these rules, or a non-object body, is
// returned unchanged byte for byte.
func fitTeamsPayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	changed := sanitizeTeamsMessageCard(body)
	if !changed && len(payload) <= teamsPayloadByteLimit {
		return payload
	}

	encoded, ok := encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	if len(encoded) <= teamsPayloadByteLimit {
		return encoded
	}

	// Shrink text fields progressively until the encoded payload fits within 28 KB.
	shrinkTeamsMessageCardToByteLimit(body, teamsPayloadByteLimit)
	encoded, ok = encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	return encoded
}

func sanitizeTeamsMessageCard(body map[string]any) bool {
	changed := false

	if rawActions, exists := body["potentialAction"]; exists {
		if actions, ok := rawActions.([]any); ok {
			kept := make([]any, 0, len(actions))
			actionsChanged := false
			for _, rawAction := range actions {
				actionObj, ok := rawAction.(map[string]any)
				if !ok {
					kept = append(kept, rawAction)
					continue
				}
				actionType, _ := actionObj["@type"].(string)
				if !strings.EqualFold(actionType, "OpenUri") {
					kept = append(kept, actionObj)
					continue
				}
				rawTargets, hasTargets := actionObj["targets"]
				targets, ok := rawTargets.([]any)
				if !hasTargets || !ok {
					actionsChanged = true
					continue
				}
				validTargets := make([]any, 0, len(targets))
				targetsChanged := false
				for _, rawTarget := range targets {
					targetObj, ok := rawTarget.(map[string]any)
					if !ok {
						targetsChanged = true
						continue
					}
					uri, ok := targetObj["uri"].(string)
					if !ok || !isValidPagerDutyHTTPURL(uri) {
						targetsChanged = true
						continue
					}
					validTargets = append(validTargets, targetObj)
				}
				if len(validTargets) == 0 {
					actionsChanged = true
					continue
				}
				if targetsChanged {
					actionObj["targets"] = validTargets
					actionsChanged = true
				}
				kept = append(kept, actionObj)
			}
			if len(kept) == 0 {
				delete(body, "potentialAction")
				changed = true
			} else if actionsChanged {
				body["potentialAction"] = kept
				changed = true
			}
		} else if rawActions == nil {
			delete(body, "potentialAction")
			changed = true
		}
	}

	summary, _ := body["summary"].(string)
	text, _ := body["text"].(string)
	if strings.TrimSpace(summary) == "" && strings.TrimSpace(text) == "" {
		body["summary"] = teamsDefaultSummary
		changed = true
	}

	return changed
}

type webhookStringFieldRef struct {
	get func() string
	set func(string)
}

func collectTeamsMessageCardStringFields(body map[string]any) []webhookStringFieldRef {
	var refs []webhookStringFieldRef
	addKey := func(obj map[string]any, key string) {
		if _, ok := obj[key].(string); ok {
			refs = append(refs, webhookStringFieldRef{
				get: func() string { v, _ := obj[key].(string); return v },
				set: func(v string) { obj[key] = v },
			})
		}
	}
	if sections, ok := body["sections"].([]any); ok {
		for _, rawSec := range sections {
			sec, ok := rawSec.(map[string]any)
			if !ok {
				continue
			}
			addKey(sec, "activitySubtitle")
			addKey(sec, "text")
			addKey(sec, "activityTitle")
			if facts, ok := sec["facts"].([]any); ok {
				for _, rawFact := range facts {
					fact, ok := rawFact.(map[string]any)
					if !ok {
						continue
					}
					addKey(fact, "value")
				}
			}
		}
	}
	addKey(body, "text")
	addKey(body, "summary")
	return refs
}

func shrinkTeamsMessageCardToByteLimit(body map[string]any, limit int) {
	shrinkWebhookBodyStringsToByteLimit(body, collectTeamsMessageCardStringFields(body), limit)
	if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
		return
	}
	// If still over budget (for example hundreds of facts/sections), trim tails.
	if sections, ok := body["sections"].([]any); ok {
		for i := len(sections) - 1; i >= 0; i-- {
			if sec, ok := sections[i].(map[string]any); ok {
				if facts, ok := sec["facts"].([]any); ok && len(facts) > 0 {
					for len(facts) > 0 {
						facts = facts[:len(facts)-1]
						if len(facts) == 0 {
							delete(sec, "facts")
						} else {
							sec["facts"] = facts
						}
						if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
							return
						}
					}
				}
			}
			if i > 0 {
				sections = sections[:i]
				body["sections"] = sections
				if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
					return
				}
			}
		}
	}
	shrinkWebhookBodyStringsToByteLimit(body, collectTeamsMessageCardStringFields(body), limit)
}

// fitTeamsAdaptivePayload returns a rendered Microsoft Teams Adaptive Card
// (Message/Workflows) JSON body that Teams can accept:
//
//   - Action.OpenUrl entries (in card actions or body ActionSet elements)
//     without a valid http(s) url are dropped, and empty actions arrays are
//     removed.
//   - Total serialized UTF-8 byte length is kept within Microsoft Teams' 28 KB
//     (28,672-byte) payload ceiling by shrinking long TextBlock / FactSet text
//     fields first and trimming trailing elements only if needed.
//
// A JSON body that already satisfies these rules, or a non-object body, is
// returned unchanged byte for byte.
func fitTeamsAdaptivePayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	changed := sanitizeTeamsAdaptiveBody(body)
	if !changed && len(payload) <= teamsPayloadByteLimit {
		return payload
	}

	encoded, ok := encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	if len(encoded) <= teamsPayloadByteLimit {
		return encoded
	}

	shrinkTeamsAdaptiveToByteLimit(body, teamsPayloadByteLimit)
	encoded, ok = encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	return encoded
}

func collectAdaptiveCardObjects(body map[string]any) []map[string]any {
	var cards []map[string]any
	if cardType, _ := body["type"].(string); strings.EqualFold(cardType, "AdaptiveCard") {
		cards = append(cards, body)
	}
	if attachments, ok := body["attachments"].([]any); ok {
		for _, rawAtt := range attachments {
			att, ok := rawAtt.(map[string]any)
			if !ok {
				continue
			}
			if content, ok := att["content"].(map[string]any); ok {
				cards = append(cards, content)
			}
		}
	}
	return cards
}

func sanitizeTeamsAdaptiveBody(body map[string]any) bool {
	changed := false
	for _, card := range collectAdaptiveCardObjects(body) {
		if sanitizeAdaptiveCardActions(card) {
			changed = true
		}
		if elements, ok := card["body"].([]any); ok {
			for _, rawEl := range elements {
				el, ok := rawEl.(map[string]any)
				if !ok {
					continue
				}
				if elType, _ := el["type"].(string); strings.EqualFold(elType, "ActionSet") {
					if sanitizeAdaptiveCardActions(el) {
						changed = true
					}
				}
			}
		}
	}
	return changed
}

func sanitizeAdaptiveCardActions(container map[string]any) bool {
	rawActions, exists := container["actions"]
	if !exists {
		return false
	}
	actions, ok := rawActions.([]any)
	if !ok {
		if rawActions == nil {
			delete(container, "actions")
			return true
		}
		return false
	}

	kept := make([]any, 0, len(actions))
	actionsChanged := false
	for _, rawAction := range actions {
		actionObj, ok := rawAction.(map[string]any)
		if !ok {
			kept = append(kept, rawAction)
			continue
		}
		actionType, _ := actionObj["type"].(string)
		if !strings.EqualFold(actionType, "Action.OpenUrl") {
			kept = append(kept, actionObj)
			continue
		}
		rawURL, ok := actionObj["url"].(string)
		if !ok || !isValidPagerDutyHTTPURL(rawURL) {
			actionsChanged = true
			continue
		}
		kept = append(kept, actionObj)
	}
	if len(kept) == 0 {
		delete(container, "actions")
		return true
	}
	if actionsChanged {
		container["actions"] = kept
		return true
	}
	return false
}

func collectTeamsAdaptiveStringFields(body map[string]any) []webhookStringFieldRef {
	var refs []webhookStringFieldRef
	addKey := func(obj map[string]any, key string) {
		if _, ok := obj[key].(string); ok {
			refs = append(refs, webhookStringFieldRef{
				get: func() string { v, _ := obj[key].(string); return v },
				set: func(v string) { obj[key] = v },
			})
		}
	}
	for _, card := range collectAdaptiveCardObjects(body) {
		if elements, ok := card["body"].([]any); ok {
			for _, rawEl := range elements {
				el, ok := rawEl.(map[string]any)
				if !ok {
					continue
				}
				addKey(el, "text")
				if facts, ok := el["facts"].([]any); ok {
					for _, rawFact := range facts {
						fact, ok := rawFact.(map[string]any)
						if !ok {
							continue
						}
						addKey(fact, "value")
					}
				}
			}
		}
	}
	return refs
}

func shrinkTeamsAdaptiveToByteLimit(body map[string]any, limit int) {
	shrinkWebhookBodyStringsToByteLimit(body, collectTeamsAdaptiveStringFields(body), limit)
	if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
		return
	}
	// If still over budget (for example hundreds of facts/elements), trim tails.
	for _, card := range collectAdaptiveCardObjects(body) {
		elements, ok := card["body"].([]any)
		if !ok {
			continue
		}
		for i := len(elements) - 1; i >= 0; i-- {
			if el, ok := elements[i].(map[string]any); ok {
				if facts, ok := el["facts"].([]any); ok && len(facts) > 0 {
					for len(facts) > 0 {
						facts = facts[:len(facts)-1]
						if len(facts) == 0 {
							delete(el, "facts")
						} else {
							el["facts"] = facts
						}
						if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
							return
						}
					}
				}
			}
			if i > 1 {
				elements = elements[:i]
				card["body"] = elements
				if encoded, ok := encodeWebhookJSONBody(body); ok && len(encoded) <= limit {
					return
				}
			}
		}
	}
	shrinkWebhookBodyStringsToByteLimit(body, collectTeamsAdaptiveStringFields(body), limit)
}

// shrinkWebhookBodyStringsToByteLimit shrinks the longest string fields in
// body using exact binary search on the longest field until the encoded JSON
// fits within limit bytes (or no shrinkable text remains).
func shrinkWebhookBodyStringsToByteLimit(body map[string]any, fields []webhookStringFieldRef, limit int) {
	for range len(fields) + 4 {
		encoded, ok := encodeWebhookJSONBody(body)
		if !ok || len(encoded) <= limit {
			return
		}
		bestIdx := -1
		bestRunes := 0
		for i, ref := range fields {
			if n := utf8.RuneCountInString(ref.get()); n > bestRunes {
				bestRunes = n
				bestIdx = i
			}
		}
		if bestIdx < 0 || bestRunes <= 1 {
			return
		}
		ref := fields[bestIdx]
		original := ref.get()

		// Check whether truncating this single field can bring the whole body
		// under limit; if so, binary search for the longest prefix that fits.
		ref.set(webhookBudgetTruncationMarker)
		minEncoded, ok := encodeWebhookJSONBody(body)
		if !ok {
			ref.set(original)
			return
		}
		if len(minEncoded) > limit {
			// Even at minimum length this field alone wasn't enough; keep it
			// short (e.g. 64 runes if it was huge, or marker if tiny) and
			// continue shrinking the next largest field.
			if bestRunes > 64 {
				cut, _ := truncateWebhookText(original, 64, webhookBudgetTruncationMarker)
				ref.set(cut)
			}
			continue
		}

		lo, hi := 1, bestRunes
		bestFit := webhookBudgetTruncationMarker
		for lo <= hi {
			mid := lo + (hi-lo)/2
			candidate, _ := truncateWebhookText(original, mid, webhookBudgetTruncationMarker)
			ref.set(candidate)
			trial, ok := encodeWebhookJSONBody(body)
			if !ok {
				ref.set(original)
				return
			}
			if len(trial) <= limit {
				bestFit = candidate
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		ref.set(bestFit)
		return
	}
}

// fitMattermostPayload returns a rendered Mattermost incoming webhook JSON body
// within Mattermost's 16,383-rune post limit (model.POST_MESSAGE_MAX_RUNES_V2)
// and with non-empty text when no attachments are present. A JSON body that
// already qualifies, or a non-object body, is returned unchanged byte for byte.
func fitMattermostPayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	changed := false

	if text, ok := body["text"].(string); ok {
		if cut, truncated := truncateWebhookText(text, mattermostTextRuneLimit, webhookBudgetTruncationMarker); truncated {
			body["text"] = cut
			changed = true
		}
	}

	hasAttachments := false
	if rawAttachments, exists := body["attachments"]; exists {
		if attachments, ok := rawAttachments.([]any); ok && len(attachments) > 0 {
			hasAttachments = true
			for _, rawAtt := range attachments {
				att, ok := rawAtt.(map[string]any)
				if !ok {
					continue
				}
				for _, field := range []string{"text", "fallback"} {
					if val, ok := att[field].(string); ok {
						if cut, truncated := truncateWebhookText(val, mattermostTextRuneLimit, webhookBudgetTruncationMarker); truncated {
							att[field] = cut
							changed = true
						}
					}
				}
			}
		}
	}

	if !hasAttachments {
		text, _ := body["text"].(string)
		if strings.TrimSpace(text) == "" {
			body["text"] = teamsDefaultSummary
			changed = true
		}
	}

	if !changed {
		return payload
	}
	encoded, ok := encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	return encoded
}

// fitGotifyPayload ensures a Gotify JSON body always carries a non-empty
// message string, since Gotify's POST /message endpoint binds message as
// required and rejects blank messages with HTTP 400. A JSON body that already
// carries a non-empty message, or a non-object body, is returned unchanged byte
// for byte.
func fitGotifyPayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}

	msg, ok := body["message"].(string)
	if ok && strings.TrimSpace(msg) != "" {
		return payload
	}

	fallback := gotifyDefaultMessage
	if title, ok := body["title"].(string); ok && strings.TrimSpace(title) != "" {
		fallback = strings.TrimSpace(title)
	}
	body["message"] = fallback

	encoded, ok := encodeWebhookJSONBody(body)
	if !ok {
		return payload
	}
	return encoded
}

// connectWiseSummaryLimit is the longest ticket summary ConnectWise accepts.
const connectWiseSummaryLimit = 100

// fitConnectWisePayload shortens a ticket summary ConnectWise would refuse. The
// built-in description still names the client, resource and node in full. A
// body with a shorter summary is returned unchanged byte for byte.
func fitConnectWisePayload(payload []byte) []byte {
	body, ok := decodeWebhookJSONBody(payload)
	if !ok {
		return payload
	}
	summary, _ := body["summary"].(string)
	cut, truncated := truncateWebhookText(summary, connectWiseSummaryLimit, webhookBudgetTruncationMarker)
	if !truncated {
		return payload
	}
	body["summary"] = cut
	if encoded, ok := encodeWebhookJSONBody(body); ok {
		return encoded
	}
	return payload
}

func decodeWebhookJSONBody(payload []byte) (map[string]any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil || body == nil {
		return nil, false
	}
	return body, true
}

func encodeWebhookJSONBody(body map[string]any) ([]byte, bool) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(body); err != nil {
		return nil, false
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true
}
