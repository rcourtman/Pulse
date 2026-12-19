package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// validateSlackWebhookPayload enforces Slack's documented Block Kit limits and
// non-empty text rules, returning an error on any violation that Slack's
// Incoming Webhooks endpoint rejects with HTTP 400 (invalid_blocks / no_text).
func validateSlackWebhookPayload(raw []byte) error {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if text, ok := body["text"].(string); ok {
		if utf8.RuneCountInString(text) > slackTextLimit {
			return fmt.Errorf("text exceeds %d chars (%d)", slackTextLimit, utf8.RuneCountInString(text))
		}
	}

	validateBlocks := func(path string, blocks []any) error {
		if len(blocks) == 0 {
			return fmt.Errorf("%s must not be empty", path)
		}
		if len(blocks) > slackBlocksLimit {
			return fmt.Errorf("%s has %d blocks (max %d)", path, len(blocks), slackBlocksLimit)
		}
		for i, rawBlock := range blocks {
			block, ok := rawBlock.(map[string]any)
			if !ok {
				return fmt.Errorf("%s[%d] is not an object", path, i)
			}
			btype, _ := block["type"].(string)
			switch btype {
			case "header":
				textObj, ok := block["text"].(map[string]any)
				if !ok {
					return fmt.Errorf("%s[%d] header missing text object", path, i)
				}
				txt, _ := textObj["text"].(string)
				if strings.TrimSpace(txt) == "" {
					return fmt.Errorf("%s[%d] header text is blank", path, i)
				}
				if utf8.RuneCountInString(txt) > slackHeaderTextLimit {
					return fmt.Errorf("%s[%d] header text exceeds %d chars (%d)", path, i, slackHeaderTextLimit, utf8.RuneCountInString(txt))
				}
			case "section":
				_, hasText := block["text"]
				_, hasFields := block["fields"]
				if !hasText && !hasFields {
					return fmt.Errorf("%s[%d] section must have text or fields", path, i)
				}
				if hasText {
					textObj, ok := block["text"].(map[string]any)
					if !ok {
						return fmt.Errorf("%s[%d] section text is not an object", path, i)
					}
					txt, _ := textObj["text"].(string)
					if strings.TrimSpace(txt) == "" {
						return fmt.Errorf("%s[%d] section text is blank", path, i)
					}
					if utf8.RuneCountInString(txt) > slackSectionTextLimit {
						return fmt.Errorf("%s[%d] section text exceeds %d chars (%d)", path, i, slackSectionTextLimit, utf8.RuneCountInString(txt))
					}
				}
				if hasFields {
					fields, ok := block["fields"].([]any)
					if !ok || len(fields) == 0 {
						return fmt.Errorf("%s[%d] section fields empty", path, i)
					}
					if len(fields) > slackSectionFieldsLimit {
						return fmt.Errorf("%s[%d] section has %d fields (max %d)", path, i, len(fields), slackSectionFieldsLimit)
					}
					for j, rawField := range fields {
						fieldObj, ok := rawField.(map[string]any)
						if !ok {
							return fmt.Errorf("%s[%d].fields[%d] is not an object", path, i, j)
						}
						txt, _ := fieldObj["text"].(string)
						if strings.TrimSpace(txt) == "" {
							return fmt.Errorf("%s[%d].fields[%d] text is blank", path, i, j)
						}
						if utf8.RuneCountInString(txt) > slackSectionFieldTextLimit {
							return fmt.Errorf("%s[%d].fields[%d] exceeds %d chars (%d)", path, i, j, slackSectionFieldTextLimit, utf8.RuneCountInString(txt))
						}
					}
				}
			case "context":
				elems, ok := block["elements"].([]any)
				if !ok || len(elems) == 0 {
					return fmt.Errorf("%s[%d] context elements empty", path, i)
				}
				if len(elems) > slackContextElementsLimit {
					return fmt.Errorf("%s[%d] context has %d elements (max %d)", path, i, len(elems), slackContextElementsLimit)
				}
				for j, rawElem := range elems {
					elemObj, ok := rawElem.(map[string]any)
					if !ok {
						return fmt.Errorf("%s[%d].elements[%d] is not an object", path, i, j)
					}
					etype, _ := elemObj["type"].(string)
					if etype == "mrkdwn" || etype == "plain_text" {
						txt, _ := elemObj["text"].(string)
						if strings.TrimSpace(txt) == "" {
							return fmt.Errorf("%s[%d].elements[%d] text is blank", path, i, j)
						}
						if utf8.RuneCountInString(txt) > slackContextTextLimit {
							return fmt.Errorf("%s[%d].elements[%d] exceeds %d chars (%d)", path, i, j, slackContextTextLimit, utf8.RuneCountInString(txt))
						}
					}
				}
			}
		}
		return nil
	}

	if rawBlocks, exists := body["blocks"]; exists {
		blocks, ok := rawBlocks.([]any)
		if !ok {
			return fmt.Errorf("blocks is not an array")
		}
		if err := validateBlocks("blocks", blocks); err != nil {
			return err
		}
	}
	if rawAtts, exists := body["attachments"]; exists {
		if atts, ok := rawAtts.([]any); ok {
			for i, rawAtt := range atts {
				att, ok := rawAtt.(map[string]any)
				if !ok {
					continue
				}
				if rawAttBlocks, ok := att["blocks"].([]any); ok {
					if err := validateBlocks(fmt.Sprintf("attachments[%d].blocks", i), rawAttBlocks); err != nil {
						return err
					}
				}
			}
		}
	}
	_, hasBlocks := body["blocks"]
	_, hasAttachments := body["attachments"]
	text, _ := body["text"].(string)
	if !hasBlocks && !hasAttachments && strings.TrimSpace(text) == "" {
		return fmt.Errorf("no_text: message has no text, blocks, or attachments")
	}
	return nil
}

func TestFitSlackPayloadLeavesValidBodyUnchanged(t *testing.T) {
	t.Parallel()
	valid := []byte(`{"text":"Pulse Alert","blocks":[{"type":"header","text":{"type":"plain_text","text":"Pulse Alert: Critical"}},{"type":"section","text":{"type":"mrkdwn","text":"CPU above 90%"}}]}`)
	got := fitSlackPayload(valid)
	if !bytes.Equal(got, valid) {
		t.Fatalf("valid Slack body was modified:\ngot:  %s\nwant: %s", got, valid)
	}

	nonObject := []byte(`["not-an-object"]`)
	if !bytes.Equal(fitSlackPayload(nonObject), nonObject) {
		t.Fatal("non-object Slack body should be returned unchanged")
	}
}

func TestFitSlackPayloadEnforcesBlockKitLimitsAndUTF8(t *testing.T) {
	t.Parallel()

	blocks := make([]any, 0, 55)
	blocks = append(blocks,
		map[string]any{"type": "header", "text": map[string]any{"type": "plain_text", "text": "Resolved: " + strings.Repeat("é", 200)}},
		map[string]any{"type": "header", "text": map[string]any{"type": "plain_text", "text": "   "}},
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": ""}},
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": strings.Repeat("🔥", 3500)}},
		map[string]any{
			"type": "section",
			"fields": []any{
				map[string]any{"type": "mrkdwn", "text": ""},
				map[string]any{"type": "mrkdwn", "text": strings.Repeat("a", 2500)},
				map[string]any{"type": "mrkdwn", "text": "f2"},
				map[string]any{"type": "mrkdwn", "text": "f3"},
				map[string]any{"type": "mrkdwn", "text": "f4"},
				map[string]any{"type": "mrkdwn", "text": "f5"},
				map[string]any{"type": "mrkdwn", "text": "f6"},
				map[string]any{"type": "mrkdwn", "text": "f7"},
				map[string]any{"type": "mrkdwn", "text": "f8"},
				map[string]any{"type": "mrkdwn", "text": "f9"},
				map[string]any{"type": "mrkdwn", "text": "f10"},
				map[string]any{"type": "mrkdwn", "text": "f11-dropped"},
			},
		},
		map[string]any{
			"type": "context",
			"elements": []any{
				map[string]any{"type": "mrkdwn", "text": "  "},
				map[string]any{"type": "mrkdwn", "text": strings.Repeat("c", 3200)},
				map[string]any{"type": "plain_text", "text": "e2"},
				map[string]any{"type": "plain_text", "text": "e3"},
				map[string]any{"type": "plain_text", "text": "e4"},
				map[string]any{"type": "plain_text", "text": "e5"},
				map[string]any{"type": "plain_text", "text": "e6"},
				map[string]any{"type": "plain_text", "text": "e7"},
				map[string]any{"type": "plain_text", "text": "e8"},
				map[string]any{"type": "plain_text", "text": "e9"},
				map[string]any{"type": "plain_text", "text": "e10"},
				map[string]any{"type": "plain_text", "text": "e11-dropped"},
			},
		},
	)
	for i := 0; i < 52; i++ {
		blocks = append(blocks, map[string]any{
			"type": "section",
			"text": map[string]any{"type": "mrkdwn", "text": fmt.Sprintf("extra %d", i)},
		})
	}

	raw, err := json.Marshal(map[string]any{
		"text":   strings.Repeat("x", slackTextLimit+100),
		"blocks": blocks,
		"attachments": []any{
			map[string]any{
				"blocks": []any{
					map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": "   "}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}

	fitted := fitSlackPayload(raw)
	if !utf8.Valid(fitted) {
		t.Fatal("fitted Slack payload contains invalid UTF-8")
	}
	if err := validateSlackWebhookPayload(fitted); err != nil {
		t.Fatalf("fitted Slack payload rejected by strict validator: %v\npayload: %s", err, fitted)
	}

	var decoded map[string]any
	if err := json.Unmarshal(fitted, &decoded); err != nil {
		t.Fatalf("unmarshal fitted payload: %v", err)
	}
	outBlocks := decoded["blocks"].([]any)
	if len(outBlocks) != slackBlocksLimit {
		t.Fatalf("expected %d blocks, got %d", slackBlocksLimit, len(outBlocks))
	}
	headerText := outBlocks[0].(map[string]any)["text"].(map[string]any)["text"].(string)
	if utf8.RuneCountInString(headerText) != slackHeaderTextLimit || !strings.HasSuffix(headerText, slackTruncationMarker) {
		t.Fatalf("header not cleanly truncated: len=%d text=%q", utf8.RuneCountInString(headerText), headerText)
	}
	att := decoded["attachments"].([]any)[0].(map[string]any)
	if _, hasAttBlocks := att["blocks"]; hasAttBlocks {
		t.Fatal("empty attachment blocks array should be removed")
	}
}

func TestFitSlackPayloadEmptyBlocksFallsBackToText(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"text":"","blocks":[{"type":"section","text":{"type":"mrkdwn","text":"   "}}]}`)
	fitted := fitSlackPayload(raw)
	if err := validateSlackWebhookPayload(fitted); err != nil {
		t.Fatalf("fitted payload failed validation: %v\npayload: %s", err, fitted)
	}
	var decoded map[string]any
	if err := json.Unmarshal(fitted, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, hasBlocks := decoded["blocks"]; hasBlocks {
		t.Fatal("empty blocks should be omitted")
	}
	if decoded["text"] != "Pulse Alert" {
		t.Fatalf("fallback text = %v, want Pulse Alert", decoded["text"])
	}
}

func TestSlackStrictReceiverAcceptsGroupedResolvedBlankAndNoPublicURL(t *testing.T) {
	t.Parallel()

	var received [][]byte
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := validateSlackWebhookPayload(body); err != nil {
			http.Error(w, "invalid_blocks: "+err.Error(), http.StatusBadRequest)
			return
		}
		received = append(received, body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	nm := NewNotificationManager("")
	defer nm.Stop()
	nm.webhookClient = server.Client()
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatalf("allowlist: %v", err)
	}

	webhook := WebhookConfig{
		Name:    "strict-slack",
		URL:     server.URL + "/services/T000/B000/secret",
		Service: "slack",
		Enabled: true,
		Mention: "   ", // whitespace mention must not emit a blank section block
	}

	// 1. Oversized grouped firing alert (> 3,000 chars) with no public URL.
	now := time.Now()
	batch := make([]*alerts.Alert, 0, 80)
	for i := 0; i < 80; i++ {
		batch = append(batch, &alerts.Alert{
			ID:           fmt.Sprintf("vm-%03d-cpu", i),
			Type:         "cpu",
			Level:        alerts.AlertLevelCritical,
			ResourceID:   fmt.Sprintf("vm-%03d", i),
			ResourceName: fmt.Sprintf("prod-workload-instance-%03d.cluster.internal", i),
			Node:         "pve-node-01",
			Message:      fmt.Sprintf("CPU usage at 98.4%% on prod-workload-instance-%03d.cluster.internal (threshold 80%%)", i),
			Value:        98.4,
			Threshold:    80,
			StartTime:    now.Add(-5 * time.Minute),
		})
	}
	if err := nm.sendGroupedWebhook(webhook, batch); err != nil {
		t.Fatalf("grouped firing Slack webhook rejected: %v", err)
	}
	if !strings.Contains(string(received[0]), "more not shown") {
		t.Fatalf("oversized Slack group should state omitted count: %s", received[0])
	}
	if strings.Contains(string(received[0]), "View in <|Pulse>") {
		t.Fatalf("Slack payload with empty AlertURL must not emit broken <|Pulse> link: %s", received[0])
	}

	// 2. Oversized grouped resolved alert with very long primary ResourceName (> 150 chars header).
	batch[0].ResourceName = "long-resource-" + strings.Repeat("r", 200)
	if err := nm.sendResolvedWebhook(webhook, batch, now); err != nil {
		t.Fatalf("grouped resolved Slack webhook rejected: %v", err)
	}
	if !strings.Contains(string(received[1]), "more not shown") {
		t.Fatalf("oversized Slack resolved group should state omitted count: %s", received[1])
	}

	// 3. Single alert with blank Message and empty Node (system alert).
	blankAlert := &alerts.Alert{
		ID:           "system-heartbeat",
		Type:         "system",
		Level:        alerts.AlertLevelWarning,
		ResourceID:   "pulse-server",
		ResourceName: "Pulse Server",
		Node:         "",
		Message:      "",
		StartTime:    now.Add(-time.Minute),
	}
	if err := nm.sendGroupedWebhook(webhook, []*alerts.Alert{blankAlert}); err != nil {
		t.Fatalf("blank-message Slack alert rejected: %v", err)
	}

	// 4. SendTestWebhook path with empty public URL must pass strict receiver.
	if err := nm.SendTestWebhook(webhook); err != nil {
		t.Fatalf("SendTestWebhook Slack rejected: %v", err)
	}

	// 5. Oversized primary message in grouped batch stays within 3,000 runes.
	hugePrimary := strings.Repeat("p", 3500)
	gotGrouped := slackGroupedMessage(hugePrimary, 3, []string{"• a", "• b"})
	if utf8.RuneCountInString(gotGrouped) > slackSectionTextLimit {
		t.Fatalf("slackGroupedMessage exceeded limit: %d > %d", utf8.RuneCountInString(gotGrouped), slackSectionTextLimit)
	}
	if !strings.Contains(gotGrouped, "more not shown") {
		t.Fatalf("expected omission marker when primary overflows: %q", gotGrouped)
	}
}
