package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// pushoverLimitViolation reports the first way body breaks Pushover's
// documented Messages API rules, or "" when Pushover would accept it. Pushover
// answers any of these with HTTP 400 and rejects the whole message.
func pushoverLimitViolation(body []byte) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil || payload == nil {
		return "body is not a JSON object"
	}

	msg, ok := payload["message"].(string)
	if !ok || strings.TrimSpace(msg) == "" {
		return "message is missing or blank"
	}
	if utf8.RuneCountInString(msg) > pushoverMessageLimit {
		return fmt.Sprintf("message too long (%d)", utf8.RuneCountInString(msg))
	}

	if titleRaw, exists := payload["title"]; exists {
		title, ok := titleRaw.(string)
		if !ok {
			return "title is not a string"
		}
		if utf8.RuneCountInString(title) > pushoverTitleLimit {
			return fmt.Sprintf("title too long (%d)", utf8.RuneCountInString(title))
		}
	}

	if devRaw, exists := payload["device"]; exists {
		dev, ok := devRaw.(string)
		if !ok || strings.TrimSpace(dev) == "" {
			return "device is blank"
		}
		for _, part := range strings.Split(dev, ",") {
			if len(part) == 0 || len(part) > 25 {
				return fmt.Sprintf("device %q length invalid", part)
			}
			for i := 0; i < len(part); i++ {
				c := part[i]
				valid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
				if !valid {
					return fmt.Sprintf("device %q contains invalid character %q", part, c)
				}
			}
		}
	}

	if tsRaw, exists := payload["timestamp"]; exists {
		num, ok := tsRaw.(json.Number)
		if !ok {
			return fmt.Sprintf("timestamp must be Unix integer, got %T", tsRaw)
		}
		n, err := strconv.ParseInt(num.String(), 10, 64)
		if err != nil || n < 0 {
			return fmt.Sprintf("timestamp %q is not a valid Unix integer", num.String())
		}
	}

	if urlRaw, exists := payload["url"]; exists {
		u, ok := urlRaw.(string)
		if !ok || strings.TrimSpace(u) == "" || utf8.RuneCountInString(u) > pushoverURLLimit {
			return "url invalid or too long"
		}
	}
	if titleRaw, exists := payload["url_title"]; exists {
		if _, hasURL := payload["url"]; !hasURL {
			return "url_title present without url"
		}
		ut, ok := titleRaw.(string)
		if !ok || strings.TrimSpace(ut) == "" || utf8.RuneCountInString(ut) > pushoverURLTitleLimit {
			return "url_title invalid or too long"
		}
	}

	if prioRaw, exists := payload["priority"]; exists {
		num, ok := prioRaw.(json.Number)
		if !ok {
			return fmt.Sprintf("priority must be integer, got %T", prioRaw)
		}
		prio, err := strconv.ParseInt(num.String(), 10, 64)
		if err != nil || prio < -2 || prio > 2 {
			return fmt.Sprintf("priority %q out of range", num.String())
		}
		if prio == pushoverEmergencyPriority {
			retryNum, ok := payload["retry"].(json.Number)
			if !ok {
				return "emergency priority missing integer retry"
			}
			retry, err := strconv.ParseInt(retryNum.String(), 10, 64)
			if err != nil || retry < pushoverMinRetrySeconds {
				return fmt.Sprintf("emergency retry %q < %d", retryNum.String(), pushoverMinRetrySeconds)
			}
			expireNum, ok := payload["expire"].(json.Number)
			if !ok {
				return "emergency priority missing integer expire"
			}
			expire, err := strconv.ParseInt(expireNum.String(), 10, 64)
			if err != nil || expire <= 0 || expire > pushoverMaxExpireSeconds {
				return fmt.Sprintf("emergency expire %q out of range", expireNum.String())
			}
		}
	}

	return ""
}

type fakePushover struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (p *fakePushover) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.bodies = append(p.bodies, body)
	p.mu.Unlock()
	if violation := pushoverLimitViolation(body); violation != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"status":0,"errors":[%q]}`, violation)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":1,"request":"synthetic-request"}`))
}

func (p *fakePushover) lastBody(t *testing.T) map[string]any {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.bodies) == 0 {
		t.Fatal("fake Pushover received nothing")
	}
	dec := json.NewDecoder(bytes.NewReader(p.bodies[len(p.bodies)-1]))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		t.Fatalf("decode delivered body: %v", err)
	}
	return payload
}

func newPushoverTestManager(t *testing.T, server *http.Client) *NotificationManager {
	t.Helper()
	manager := &NotificationManager{
		publicURL:         "https://pulse.example.test",
		webhookClient:     server,
		webhookRateLimits: make(map[string]*webhookRateLimit),
	}
	if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatal(err)
	}
	return manager
}

func TestPushoverBuiltInDeliverySatisfiesProviderRules(t *testing.T) {
	t.Parallel()
	receiver := &fakePushover{}
	server := newIPv4HTTPServer(t, http.HandlerFunc(receiver.handler))
	defer server.Close()
	manager := newPushoverTestManager(t, server.Client())

	baseHook := WebhookConfig{
		ID:      "pushover-ops",
		Name:    "pushover-ops",
		URL:     server.URL + "/1/messages.json",
		Service: "pushover",
		Enabled: true,
		CustomFields: map[string]string{
			"token": "synthetic-app-token",
			"user":  "synthetic-user-key",
		},
	}

	t.Run("firing alert without custom device omits device even when resource name has spaces and dots", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "vm-101-cpu",
			Type:         "cpu",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "pve1.home.arpa (Plex Media Server)",
			Node:         "pve1.home.arpa",
			Message:      "CPU usage exceeded 95% for 5 minutes",
			Value:        96.4,
			Threshold:    95,
			StartTime:    time.Now().Add(-5 * time.Minute),
		}
		if err := manager.sendGroupedWebhook(baseHook, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("Pushover rejected firing alert: %v", err)
		}
		body := receiver.lastBody(t)
		if _, hasDevice := body["device"]; hasDevice {
			t.Fatalf("device must be omitted when CustomFields.device is empty, got %#v", body["device"])
		}
		if _, isNum := body["timestamp"].(json.Number); !isNum {
			t.Fatalf("timestamp = %T (%v), want Unix integer", body["timestamp"], body["timestamp"])
		}
	})

	t.Run("system alert with no node succeeds on firing and resolved", func(t *testing.T) {
		systemAlert := &alerts.Alert{
			ID:           "system-monitoring-stalled",
			Type:         alerts.DeadManMonitoringStalledAlertType,
			Level:        alerts.AlertLevelCritical,
			ResourceName: "Pulse Monitoring",
			Node:         "",
			Message:      "Pulse monitoring has stopped making progress.",
			StartTime:    time.Now().Add(-10 * time.Minute),
		}
		if err := manager.sendGroupedWebhook(baseHook, []*alerts.Alert{systemAlert}); err != nil {
			t.Fatalf("Pushover rejected firing system alert: %v", err)
		}
		firingMsg, _ := receiver.lastBody(t)["message"].(string)
		if strings.Contains(firingMsg, "• Node:") {
			t.Fatalf("firing system alert kept empty Node bullet: %s", firingMsg)
		}
		if err := manager.sendResolvedWebhook(baseHook, []*alerts.Alert{systemAlert}, time.Now()); err != nil {
			t.Fatalf("Pushover rejected resolved system alert: %v", err)
		}
		resolvedMsg, _ := receiver.lastBody(t)["message"].(string)
		if strings.Contains(resolvedMsg, "• Node:") {
			t.Fatalf("resolved system alert kept empty Node bullet: %s", resolvedMsg)
		}
	})

	t.Run("configured device is sent on both firing and resolved alerts", func(t *testing.T) {
		hook := copyWebhookConfig(baseHook)
		hook.CustomFields["device"] = "iphone-ops,ipad-ops"
		alert := &alerts.Alert{
			ID:           "node-mem",
			Type:         "memory",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "db-primary",
			Node:         "pve-2",
			Message:      "Memory usage at 91%",
			Value:        91,
			Threshold:    85,
			StartTime:    time.Now().Add(-3 * time.Minute),
		}
		if err := manager.sendGroupedWebhook(hook, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("firing with device: %v", err)
		}
		if got := receiver.lastBody(t)["device"]; got != "iphone-ops,ipad-ops" {
			t.Fatalf("firing device = %#v, want iphone-ops,ipad-ops", got)
		}
		if err := manager.sendResolvedWebhook(hook, []*alerts.Alert{alert}, time.Now()); err != nil {
			t.Fatalf("resolved with device: %v", err)
		}
		if got := receiver.lastBody(t)["device"]; got != "iphone-ops,ipad-ops" {
			t.Fatalf("resolved device = %#v, want iphone-ops,ipad-ops", got)
		}
	})

	t.Run("emergency priority supplies valid retry and expire defaults and clamps out-of-range overrides", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "emergency-disk",
			Type:         "disk",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "storage-01",
			Node:         "pve-1",
			Message:      "Root disk 99% full",
			Value:        99,
			Threshold:    90,
			StartTime:    time.Now().Add(-time.Minute),
		}

		// No retry/expire provided: defaults kick in.
		hookDefault := copyWebhookConfig(baseHook)
		hookDefault.CustomFields["priority"] = "2"
		if err := manager.sendGroupedWebhook(hookDefault, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("emergency without retry/expire: %v", err)
		}
		body := receiver.lastBody(t)
		if body["retry"] != json.Number("60") || body["expire"] != json.Number("3600") {
			t.Fatalf("emergency defaults retry=%v expire=%v, want 60/3600", body["retry"], body["expire"])
		}

		// Out-of-range retry/expire clamped to Pushover bounds.
		hookClamped := copyWebhookConfig(baseHook)
		hookClamped.CustomFields["priority"] = "2"
		hookClamped.CustomFields["retry"] = "10"
		hookClamped.CustomFields["expire"] = "99999"
		if err := manager.sendGroupedWebhook(hookClamped, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("emergency clamped retry/expire: %v", err)
		}
		body = receiver.lastBody(t)
		if body["retry"] != json.Number("30") || body["expire"] != json.Number("10800") {
			t.Fatalf("clamped retry=%v expire=%v, want 30/10800", body["retry"], body["expire"])
		}

		// Valid custom retry/expire preserved.
		hookValid := copyWebhookConfig(baseHook)
		hookValid.CustomFields["priority"] = "2"
		hookValid.CustomFields["retry"] = "120"
		hookValid.CustomFields["expire"] = "1800"
		if err := manager.sendGroupedWebhook(hookValid, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("emergency custom retry/expire: %v", err)
		}
		body = receiver.lastBody(t)
		if body["retry"] != json.Number("120") || body["expire"] != json.Number("1800") {
			t.Fatalf("custom retry=%v expire=%v, want 120/1800", body["retry"], body["expire"])
		}
	})

	t.Run("named, invalid, or out-of-range priority and spaced/invalid devices stay valid Pushover JSON", func(t *testing.T) {
		freshManager := newPushoverTestManager(t, server.Client())
		alert := &alerts.Alert{
			ID:           "emergency-disk",
			Type:         "disk",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "storage-01",
			Node:         "pve-1",
			Message:      "Root disk 99% full",
			Value:        99,
			Threshold:    90,
			StartTime:    time.Now().Add(-time.Minute),
		}

		hookNamed := copyWebhookConfig(baseHook)
		hookNamed.CustomFields["priority"] = " Emergency "
		hookNamed.CustomFields["device"] = " iphone-ops, ipad-ops , "
		hookNamed.CustomFields["sound"] = "   "
		hookNamed.CustomFields["token"] = " synthetic-app-token "
		hookNamed.CustomFields["user"] = " synthetic-user-key\n"
		if err := freshManager.sendGroupedWebhook(hookNamed, []*alerts.Alert{alert}); err != nil {
			t.Fatalf("named priority + spaced device list rejected: %v", err)
		}
		body := receiver.lastBody(t)
		if body["priority"] != json.Number("2") || body["retry"] != json.Number("60") || body["expire"] != json.Number("3600") {
			t.Fatalf("named emergency priority=%v retry=%v expire=%v, want 2/60/3600", body["priority"], body["retry"], body["expire"])
		}
		if body["device"] != "iphone-ops,ipad-ops" {
			t.Fatalf("device = %#v, want iphone-ops,ipad-ops", body["device"])
		}
		if _, hasSound := body["sound"]; hasSound {
			t.Fatalf("blank sound should be omitted, got %#v", body["sound"])
		}
		if body["token"] != "synthetic-app-token" || body["user"] != "synthetic-user-key" {
			t.Fatalf("credentials not trimmed: token=%q user=%q", body["token"], body["user"])
		}

		for _, rawPriority := range []string{"   ", "5", "-9", "urgent"} {
			hookBad := copyWebhookConfig(baseHook)
			hookBad.CustomFields["priority"] = rawPriority
			hookBad.CustomFields["device"] = "My iPhone (Work)"
			if err := freshManager.sendGroupedWebhook(hookBad, []*alerts.Alert{alert}); err != nil {
				t.Fatalf("Pushover rejected priority=%q with invalid device: %v", rawPriority, err)
			}
			body = receiver.lastBody(t)
			if _, hasPriority := body["priority"]; hasPriority {
				t.Fatalf("out-of-range/invalid priority %q should be omitted, got %#v", rawPriority, body["priority"])
			}
			if _, hasDevice := body["device"]; hasDevice {
				t.Fatalf("invalid device should be omitted, got %#v", body["device"])
			}
		}
	})

	t.Run("large grouped firing and resolved batches keep whole lines and details footer within 1024 chars", func(t *testing.T) {
		now := time.Now()
		batch := make([]*alerts.Alert, 50)
		for i := range batch {
			batch[i] = &alerts.Alert{
				ID:           fmt.Sprintf("alert-%03d", i),
				Type:         "cpu",
				Level:        alerts.AlertLevelCritical,
				ResourceName: fmt.Sprintf("guest-%03d", i),
				Node:         fmt.Sprintf("pve-%02d", i%5+1),
				Message:      fmt.Sprintf("guest-%03d CPU usage at 96.5%% for 5 minutes", i),
				Value:        96.5,
				Threshold:    90,
				StartTime:    now.Add(-5 * time.Minute),
			}
		}

		if err := manager.sendGroupedWebhook(baseHook, batch); err != nil {
			t.Fatalf("Pushover rejected 50-alert firing group: %v", err)
		}
		msg, _ := receiver.lastBody(t)["message"].(string)
		if utf8.RuneCountInString(msg) > pushoverMessageLimit {
			t.Fatalf("firing group message length %d > %d", utf8.RuneCountInString(msg), pushoverMessageLimit)
		}
		if !strings.Contains(msg, "49 more alerts:") {
			t.Fatalf("firing group lost total count: %s", msg)
		}
		if !strings.Contains(msg, "more not shown") {
			t.Fatalf("firing group did not note omitted alerts: %s", msg)
		}
		if !strings.Contains(msg, "• Resource: guest-000") || !strings.Contains(msg, "• Duration:") {
			t.Fatalf("firing group lost built-in details footer: %s", msg)
		}

		if err := manager.sendResolvedWebhook(baseHook, batch, now); err != nil {
			t.Fatalf("Pushover rejected 50-alert resolved group: %v", err)
		}
		resolvedMsg, _ := receiver.lastBody(t)["message"].(string)
		if utf8.RuneCountInString(resolvedMsg) > pushoverMessageLimit {
			t.Fatalf("resolved group message length %d > %d", utf8.RuneCountInString(resolvedMsg), pushoverMessageLimit)
		}
		if !strings.Contains(resolvedMsg, "50 alerts resolved:") {
			t.Fatalf("resolved group lost total count: %s", resolvedMsg)
		}
		if !strings.Contains(resolvedMsg, "more not shown") {
			t.Fatalf("resolved group did not note omitted alerts: %s", resolvedMsg)
		}
		if !strings.Contains(resolvedMsg, "• Resolved At:") {
			t.Fatalf("resolved group lost built-in details footer: %s", resolvedMsg)
		}
	})

	t.Run("test webhook and enhanced send satisfy Pushover rules", func(t *testing.T) {
		if err := manager.SendTestWebhook(baseHook); err != nil {
			t.Fatalf("SendTestWebhook(pushover) rejected: %v", err)
		}
		body := receiver.lastBody(t)
		if _, hasDevice := body["device"]; hasDevice {
			t.Fatalf("test webhook emitted device %#v", body["device"])
		}
		if _, isNum := body["timestamp"].(json.Number); !isNum {
			t.Fatalf("test webhook timestamp = %T", body["timestamp"])
		}
	})
}

func TestFitPushoverPayloadPassThroughAndLimits(t *testing.T) {
	t.Parallel()

	t.Run("already valid payload is returned byte-for-byte unchanged", func(t *testing.T) {
		valid := `{"token":"tok","user":"usr","title":"Alert","message":"Disk full","priority":1,"device":"iphone","timestamp":1766165000}`
		if got := fitPushoverPayload([]byte(valid)); string(got) != valid {
			t.Fatalf("valid payload changed:\n got: %s\nwant: %s", got, valid)
		}

		validEmergency := `{"token":"tok","user":"usr","message":"Down","priority":2,"retry":60,"expire":3600,"timestamp":1766165000}`
		if got := fitPushoverPayload([]byte(validEmergency)); string(got) != validEmergency {
			t.Fatalf("valid emergency payload changed:\n got: %s\nwant: %s", got, validEmergency)
		}
	})

	t.Run("non-object JSON passes through unchanged", func(t *testing.T) {
		for _, raw := range []string{`[1,2,3]`, `"hello"`, `not json`} {
			if got := fitPushoverPayload([]byte(raw)); string(got) != raw {
				t.Fatalf("non-object %q changed to %q", raw, got)
			}
		}
	})

	t.Run("enforces every Pushover field limit and normalizes bad types without splitting UTF-8", func(t *testing.T) {
		raw, err := json.Marshal(map[string]any{
			"token":     "tok",
			"user":      "usr",
			"title":     strings.Repeat("界", 300),
			"message":   strings.Repeat("é", 1500),
			"device":    "   ",
			"timestamp": "2026-12-19T17:42:00Z",
			"url":       "https://pulse.example.test/" + strings.Repeat("a", 600),
			"url_title": strings.Repeat("x", 150),
			"priority":  "2",
		})
		if err != nil {
			t.Fatal(err)
		}
		fitted := fitPushoverPayload(raw)
		if violation := pushoverLimitViolation(fitted); violation != "" {
			t.Fatalf("fitted payload still violates Pushover rules: %s\nbody: %s", violation, fitted)
		}
		var decoded map[string]any
		if err := json.Unmarshal(fitted, &decoded); err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(decoded["title"].(string)) || !utf8.ValidString(decoded["message"].(string)) {
			t.Fatal("truncation broke UTF-8")
		}
		if _, hasURL := decoded["url"]; hasURL {
			t.Fatalf("overlong url should be dropped rather than truncated, got %v", decoded["url"])
		}
		if _, hasURLTitle := decoded["url_title"]; hasURLTitle {
			t.Fatalf("url_title should be dropped when url is dropped, got %v", decoded["url_title"])
		}
	})

	t.Run("valid url with oversized url_title truncates only url_title and trims url whitespace", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"token":     "tok",
			"user":      "usr",
			"message":   "OK",
			"url":       "  https://pulse.example.test/alerts  ",
			"url_title": strings.Repeat("A", 140),
			"timestamp": "not-a-timestamp",
			"priority":  "high",
		})
		fitted := fitPushoverPayload(raw)
		if violation := pushoverLimitViolation(fitted); violation != "" {
			t.Fatalf("violation: %s", violation)
		}
		var decoded map[string]any
		dec := json.NewDecoder(bytes.NewReader(fitted))
		dec.UseNumber()
		_ = dec.Decode(&decoded)
		if decoded["url"] != "https://pulse.example.test/alerts" {
			t.Fatalf("url = %v", decoded["url"])
		}
		if decoded["priority"] != json.Number("1") {
			t.Fatalf("priority = %v, want 1", decoded["priority"])
		}
		if utf8.RuneCountInString(decoded["url_title"].(string)) != pushoverURLTitleLimit {
			t.Fatalf("url_title len = %d, want %d", utf8.RuneCountInString(decoded["url_title"].(string)), pushoverURLTitleLimit)
		}
		if _, hasTS := decoded["timestamp"]; hasTS {
			t.Fatalf("unparseable timestamp should be dropped, got %v", decoded["timestamp"])
		}
	})

	t.Run("blank message falls back to title or default", func(t *testing.T) {
		withTitle := fitPushoverPayload([]byte(`{"token":"t","user":"u","title":"Node offline","message":"   "}`))
		if violation := pushoverLimitViolation(withTitle); violation != "" {
			t.Fatalf("withTitle violation: %s", violation)
		}
		var dec map[string]any
		_ = json.Unmarshal(withTitle, &dec)
		if dec["message"] != "Node offline" {
			t.Fatalf("message = %v, want Node offline", dec["message"])
		}

		noTitle := fitPushoverPayload([]byte(`{"token":"t","user":"u","message":""}`))
		if violation := pushoverLimitViolation(noTitle); violation != "" {
			t.Fatalf("noTitle violation: %s", violation)
		}
		dec = nil
		_ = json.Unmarshal(noTitle, &dec)
		if dec["message"] != "Pulse Alert" {
			t.Fatalf("message = %v, want Pulse Alert", dec["message"])
		}
	})
}
