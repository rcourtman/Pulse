package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// validatePagerDutyEventsV2Payload enforces PagerDuty Events API v2 rules that
// reject requests with HTTP 400 Bad Request on https://events.pagerduty.com/v2/enqueue.
func validatePagerDutyEventsV2Payload(raw []byte) error {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}

	action, _ := body["event_action"].(string)
	switch action {
	case "trigger", "acknowledge", "resolve":
	default:
		return fmt.Errorf("invalid event_action %q", action)
	}

	if dk, ok := body["dedup_key"].(string); ok {
		if utf8.RuneCountInString(dk) > pagerDutyDedupKeyLimit {
			return fmt.Errorf("dedup_key exceeds %d chars (%d)", pagerDutyDedupKeyLimit, utf8.RuneCountInString(dk))
		}
	}

	checkHTTPURL := func(field, rawURL string) error {
		u, err := url.Parse(rawURL)
		if err != nil || rawURL == "" || strings.TrimSpace(rawURL) != rawURL {
			return fmt.Errorf("%s is not a valid URL: %q", field, rawURL)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return fmt.Errorf("%s must be http(s) with host: %q", field, rawURL)
		}
		return nil
	}

	if rawClientURL, exists := body["client_url"]; exists {
		s, ok := rawClientURL.(string)
		if !ok {
			return fmt.Errorf("client_url must be a string")
		}
		if err := checkHTTPURL("client_url", s); err != nil {
			return err
		}
	}

	if rawLinks, exists := body["links"]; exists {
		links, ok := rawLinks.([]any)
		if !ok {
			return fmt.Errorf("links must be an array")
		}
		for i, rawLink := range links {
			link, ok := rawLink.(map[string]any)
			if !ok {
				return fmt.Errorf("links[%d] must be an object", i)
			}
			href, _ := link["href"].(string)
			if err := checkHTTPURL(fmt.Sprintf("links[%d].href", i), href); err != nil {
				return err
			}
		}
	}

	if rawImages, exists := body["images"]; exists {
		images, ok := rawImages.([]any)
		if !ok {
			return fmt.Errorf("images must be an array")
		}
		for i, rawImg := range images {
			img, ok := rawImg.(map[string]any)
			if !ok {
				return fmt.Errorf("images[%d] must be an object", i)
			}
			src, _ := img["src"].(string)
			if err := checkHTTPURL(fmt.Sprintf("images[%d].src", i), src); err != nil {
				return err
			}
			if rawHref, hasHref := img["href"]; hasHref {
				href, _ := rawHref.(string)
				if err := checkHTTPURL(fmt.Sprintf("images[%d].href", i), href); err != nil {
					return err
				}
			}
		}
	}

	if action == "trigger" {
		eventPayload, ok := body["payload"].(map[string]any)
		if !ok {
			return fmt.Errorf("trigger event requires payload object")
		}
		summary, _ := eventPayload["summary"].(string)
		if strings.TrimSpace(summary) == "" {
			return fmt.Errorf("payload.summary is missing or blank")
		}
		if utf8.RuneCountInString(summary) > pagerDutySummaryLimit {
			return fmt.Errorf("payload.summary exceeds %d chars (%d)", pagerDutySummaryLimit, utf8.RuneCountInString(summary))
		}
		source, _ := eventPayload["source"].(string)
		if strings.TrimSpace(source) == "" {
			return fmt.Errorf("payload.source is missing or blank")
		}
		sev, _ := eventPayload["severity"].(string)
		switch sev {
		case "critical", "error", "warning", "info":
		default:
			return fmt.Errorf("payload.severity invalid: %q", sev)
		}
		if rawTS, exists := eventPayload["timestamp"]; exists {
			ts, ok := rawTS.(string)
			if !ok {
				return fmt.Errorf("payload.timestamp must be a string")
			}
			if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
				return fmt.Errorf("payload.timestamp invalid RFC3339: %q", ts)
			}
		}
	}

	return nil
}

func TestFitPagerDutyPayloadLeavesValidBodyUnchanged(t *testing.T) {
	t.Parallel()
	valid := []byte(`{"routing_key":"rk","event_action":"trigger","dedup_key":"vm-101-cpu","payload":{"summary":"CPU high","source":"pve1","severity":"critical","timestamp":"2026-12-19T19:00:00Z"},"client":"Pulse Monitoring","client_url":"https://pulse.example/alerts/history?alert=vm-101-cpu","links":[{"href":"https://pulse.example/alerts/history?alert=vm-101-cpu","text":"View in Pulse"}]}`)
	got := fitPagerDutyPayload(valid)
	if !bytes.Equal(got, valid) {
		t.Fatalf("valid PagerDuty payload was modified:\ngot:  %s\nwant: %s", got, valid)
	}

	validResolve := []byte(`{"routing_key":"rk","event_action":"resolve","dedup_key":"vm-101-cpu"}`)
	if !bytes.Equal(fitPagerDutyPayload(validResolve), validResolve) {
		t.Fatal("valid PagerDuty resolve payload should be returned unchanged")
	}

	nonObject := []byte(`"plain-string"`)
	if !bytes.Equal(fitPagerDutyPayload(nonObject), nonObject) {
		t.Fatal("non-object PagerDuty payload should be returned unchanged")
	}
}

func TestFitPagerDutyPayloadNormalizesInvalidFieldsAndDedupKey(t *testing.T) {
	t.Parallel()

	longDedup := "alert:" + strings.Repeat("λ", 300)
	triggerRaw, err := json.Marshal(map[string]any{
		"routing_key":  "rk-1",
		"event_action": "trigger",
		"dedup_key":    longDedup,
		"client_url":   "not-a-url",
		"links": []any{
			map[string]any{"href": "", "text": "Empty"},
			map[string]any{"href": "ftp://example.com/nope", "text": "FTP"},
			map[string]any{"href": "https://pulse.example/ok", "text": "Valid"},
		},
		"images": []any{
			map[string]any{"src": "", "alt": "bad"},
			map[string]any{"src": "https://pulse.example/img.png", "href": "javascript:alert(1)"},
		},
		"payload": map[string]any{
			"summary":   strings.Repeat("é", 1200),
			"source":    "   ",
			"component": "pbs-backup-01",
			"severity":  "WARN",
			"timestamp": "not-rfc3339",
		},
	})
	if err != nil {
		t.Fatalf("marshal trigger: %v", err)
	}

	fittedTrigger := fitPagerDutyPayload(triggerRaw)
	if !utf8.Valid(fittedTrigger) {
		t.Fatal("fitted PagerDuty trigger contains invalid UTF-8")
	}
	if err := validatePagerDutyEventsV2Payload(fittedTrigger); err != nil {
		t.Fatalf("fitted PagerDuty trigger failed strict validator: %v\npayload: %s", err, fittedTrigger)
	}

	resolveRaw, _ := json.Marshal(map[string]any{
		"routing_key":  "rk-1",
		"event_action": "resolve",
		"dedup_key":    longDedup,
	})
	fittedResolve := fitPagerDutyPayload(resolveRaw)
	if err := validatePagerDutyEventsV2Payload(fittedResolve); err != nil {
		t.Fatalf("fitted PagerDuty resolve failed strict validator: %v\npayload: %s", err, fittedResolve)
	}

	var trigMap, resMap map[string]any
	_ = json.Unmarshal(fittedTrigger, &trigMap)
	_ = json.Unmarshal(fittedResolve, &resMap)
	if trigMap["dedup_key"] != resMap["dedup_key"] {
		t.Fatalf("trigger dedup_key %q != resolve dedup_key %q", trigMap["dedup_key"], resMap["dedup_key"])
	}
	if _, hasClientURL := trigMap["client_url"]; hasClientURL {
		t.Fatal("invalid client_url should be omitted")
	}
	links := trigMap["links"].([]any)
	if len(links) != 1 || links[0].(map[string]any)["href"] != "https://pulse.example/ok" {
		t.Fatalf("unexpected links after fitting: %#v", links)
	}
	images := trigMap["images"].([]any)
	if len(images) != 1 {
		t.Fatalf("unexpected images after fitting: %#v", images)
	}
	if _, hasBadHref := images[0].(map[string]any)["href"]; hasBadHref {
		t.Fatal("invalid image href should be stripped")
	}
	pl := trigMap["payload"].(map[string]any)
	if pl["source"] != "pbs-backup-01" {
		t.Fatalf("source fallback = %v, want pbs-backup-01", pl["source"])
	}
	if pl["severity"] != "warning" {
		t.Fatalf("severity = %v, want warning", pl["severity"])
	}
	if _, hasTS := pl["timestamp"]; hasTS {
		t.Fatal("unparseable timestamp should be omitted")
	}

	// Whitespace around routing_key and a valid RFC3339 timestamp must be trimmed.
	paddedRaw, _ := json.Marshal(map[string]any{
		"routing_key":  "  rk-padded  \n",
		"event_action": "trigger",
		"dedup_key":    "alert-1",
		"payload": map[string]any{
			"summary":   "Disk full",
			"source":    "pve1",
			"severity":  "critical",
			"timestamp": "  2026-12-19T19:00:00Z  ",
		},
	})
	fittedPadded := fitPagerDutyPayload(paddedRaw)
	if err := validatePagerDutyEventsV2Payload(fittedPadded); err != nil {
		t.Fatalf("fitted padded PagerDuty trigger failed strict validator: %v\npayload: %s", err, fittedPadded)
	}
	var paddedMap map[string]any
	_ = json.Unmarshal(fittedPadded, &paddedMap)
	if paddedMap["routing_key"] != "rk-padded" {
		t.Fatalf("routing_key = %q, want rk-padded", paddedMap["routing_key"])
	}
	if paddedMap["payload"].(map[string]any)["timestamp"] != "2026-12-19T19:00:00Z" {
		t.Fatalf("timestamp = %#v, want trimmed RFC3339", paddedMap["payload"].(map[string]any)["timestamp"])
	}
}

func TestPagerDutyStrictReceiverAcceptsSystemAlertGroupedAndLongDedup(t *testing.T) {
	t.Parallel()

	var received [][]byte
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := validatePagerDutyEventsV2Payload(body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		received = append(received, body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"success","message":"Event processed"}`))
	}))
	defer server.Close()

	// Empty public URL: built-in PagerDuty template must omit client_url/links
	// instead of sending empty strings that PagerDuty rejects with HTTP 400.
	nm := NewNotificationManager("")
	defer nm.Stop()
	nm.webhookClient = server.Client()
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatalf("allowlist: %v", err)
	}

	webhook := WebhookConfig{
		Name:         "strict-pagerduty",
		URL:          server.URL + "/v2/enqueue",
		Service:      "pagerduty",
		Enabled:      true,
		CustomFields: map[string]string{"routing_key": "pd-key-123"},
	}

	now := time.Now()
	longID := "system-alert-" + strings.Repeat("k", 280)

	// 1. System alert with empty Node, empty Message, empty public URL, and >255-char alert ID.
	systemAlert := &alerts.Alert{
		ID:           longID,
		Type:         "availability",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "check-homepage",
		ResourceName: "Homepage HTTPS",
		Node:         "",
		Message:      "",
		StartTime:    now.Add(-2 * time.Minute),
	}
	if err := nm.sendGroupedWebhook(webhook, []*alerts.Alert{systemAlert}); err != nil {
		t.Fatalf("PagerDuty system alert without node/publicURL rejected: %v", err)
	}

	// 2. Resolve the same >255-char alert ID and verify dedup_key matches trigger.
	if err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{systemAlert}, now); err != nil {
		t.Fatalf("PagerDuty resolve for long alert ID rejected: %v", err)
	}

	var trigPayload, resPayload map[string]any
	_ = json.Unmarshal(received[0], &trigPayload)
	_ = json.Unmarshal(received[1], &resPayload)
	if trigPayload["dedup_key"] != resPayload["dedup_key"] {
		t.Fatalf("trigger dedup_key %v != resolve dedup_key %v", trigPayload["dedup_key"], resPayload["dedup_key"])
	}
	if _, hasClientURL := trigPayload["client_url"]; hasClientURL {
		t.Fatalf("empty AlertURL should not emit client_url: %s", received[0])
	}
	if _, hasLinks := trigPayload["links"]; hasLinks {
		t.Fatalf("empty AlertURL should not emit links: %s", received[0])
	}

	// 3. Oversized grouped alert (> 1,024 chars) must fit summary with omission count.
	batch := make([]*alerts.Alert, 0, 30)
	for i := 0; i < 30; i++ {
		batch = append(batch, &alerts.Alert{
			ID:           fmt.Sprintf("pd-vm-%02d-mem", i),
			Type:         "memory",
			Level:        alerts.AlertLevelWarning,
			ResourceID:   fmt.Sprintf("vm-%02d", i),
			ResourceName: fmt.Sprintf("app-worker-%02d.prod.internal", i),
			Node:         "pve-01",
			Message:      fmt.Sprintf("Memory usage 94.2%% on app-worker-%02d.prod.internal exceeds 85%%", i),
			Value:        94.2,
			Threshold:    85,
			StartTime:    now.Add(-5 * time.Minute),
		})
	}
	if err := nm.sendGroupedWebhook(webhook, batch); err != nil {
		t.Fatalf("oversized grouped PagerDuty webhook rejected: %v", err)
	}
	if !strings.Contains(string(received[2]), "more not shown") {
		t.Fatalf("oversized PagerDuty group should state omitted count: %s", received[2])
	}

	// 4. SendTestWebhook path with empty public URL must pass strict receiver.
	if err := nm.SendTestWebhook(webhook); err != nil {
		t.Fatalf("SendTestWebhook PagerDuty rejected: %v", err)
	}

	// 5. Oversized primary message in grouped batch stays within 1,024 runes.
	hugePrimary := strings.Repeat("p", 1500)
	gotGrouped := pagerDutyGroupedSummary(hugePrimary, 3, []string{"• a", "• b"})
	if utf8.RuneCountInString(gotGrouped) > pagerDutySummaryLimit {
		t.Fatalf("pagerDutyGroupedSummary exceeded limit: %d > %d", utf8.RuneCountInString(gotGrouped), pagerDutySummaryLimit)
	}
	if !strings.Contains(gotGrouped, "more not shown") {
		t.Fatalf("expected omission marker when primary overflows: %q", gotGrouped)
	}
}
