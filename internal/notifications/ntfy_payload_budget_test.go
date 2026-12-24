package notifications

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

type ntfyReceipt struct {
	header http.Header
	body   []byte
}

// newNtfyLimitServer behaves like an ntfy server without an attachment cache:
// a body over 4,096 bytes or not valid UTF-8 would become an attachment, which
// such a server refuses with HTTP 400.
func newNtfyLimitServer(t *testing.T) (*NotificationManager, string, chan ntfyReceipt) {
	t.Helper()
	receipts := make(chan ntfyReceipt, 8)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		receipts <- ntfyReceipt{r.Header.Clone(), body}
		if len(body) > ntfyMessageByteLimit || !utf8.Valid(body) {
			http.Error(w, `{"code":40012,"http":400,"error":"invalid request: attachments not allowed"}`, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	manager.webhookClient = server.Client()
	if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatal(err)
	}
	return manager, server.URL + "/topic", receipts
}

func ntfyBudgetAlerts(n int) []*alerts.Alert {
	list := make([]*alerts.Alert, 0, n)
	for i := 0; i < n; i++ {
		list = append(list, &alerts.Alert{
			ID:           fmt.Sprintf("guest-%03d-memory", i),
			Type:         "memory",
			Level:        alerts.AlertLevelWarning,
			ResourceID:   fmt.Sprintf("vm-%03d", i),
			ResourceName: fmt.Sprintf("workload-%03d", i),
			Node:         "pve-node-a",
			Message:      fmt.Sprintf("Memory usage at 91.%d%% exceeds 90%% threshold • héllo", i%10),
			Value:        91,
			Threshold:    90,
			StartTime:    time.Now().Add(-5 * time.Minute),
		})
	}
	return list
}

func TestNtfyGroupedFiringFitsMessageLimit(t *testing.T) {
	t.Parallel()
	manager, url, receipts := newNtfyLimitServer(t)
	webhook := WebhookConfig{Name: "ntfy", URL: url, Enabled: true, Service: "ntfy", SigningSecret: "secret"}

	if err := manager.sendGroupedWebhook(webhook, ntfyBudgetAlerts(200)); err != nil {
		t.Fatalf("grouped ntfy send failed: %v", err)
	}
	got := <-receipts
	body := string(got.body)
	if len(got.body) > ntfyMessageByteLimit || !utf8.Valid(got.body) {
		t.Fatalf("body is %d bytes (valid UTF-8 %v), want <= %d", len(got.body), utf8.Valid(got.body), ntfyMessageByteLimit)
	}
	for _, want := range []string{
		"WARNING: workload-000 on pve-node-a",
		"199 more alerts:\n• workload-001 on pve-node-a:",
		"more not shown",
		"Alert Details:",
		"- Alert Identifier: guest-000-memory",
		"View in Pulse:",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "workload-199") {
		t.Error("body lists every alert instead of fitting")
	}
	// Only whole alert lines are listed, and the omission count is accurate.
	shown := strings.Count(body, "\n• workload-")
	var omitted int
	if _, err := fmt.Sscanf(body[strings.Index(body, "… and "):], "… and %d more not shown", &omitted); err != nil {
		t.Fatalf("parse omission line: %v", err)
	}
	if shown+omitted != 199 {
		t.Fatalf("shown %d + omitted %d != 199 other alerts", shown, omitted)
	}
	if want := "v1=" + signWebhookPayload("secret", got.header.Get("X-Pulse-Timestamp"), got.body); got.header.Get("X-Pulse-Signature") != want {
		t.Fatal("signature does not cover the fitted body")
	}
}

func TestNtfyGroupedResolvedFitsMessageLimit(t *testing.T) {
	t.Parallel()
	manager, url, receipts := newNtfyLimitServer(t)
	webhook := WebhookConfig{Name: "ntfy", URL: url, Enabled: true, Service: "ntfy", SigningSecret: "secret"}

	if err := manager.sendResolvedWebhook(webhook, ntfyBudgetAlerts(200), time.Now()); err != nil {
		t.Fatalf("resolved ntfy send failed: %v", err)
	}
	got := <-receipts
	body := string(got.body)
	if len(got.body) > ntfyMessageByteLimit || !utf8.Valid(got.body) {
		t.Fatalf("body is %d bytes, want <= %d", len(got.body), ntfyMessageByteLimit)
	}
	if !strings.HasPrefix(body, "200 alerts resolved at ") || !strings.Contains(body, "\n- ") {
		t.Fatalf("unexpected resolved body:\n%s", body)
	}
	shown := strings.Count(body, "\n- ")
	var omitted int
	if _, err := fmt.Sscanf(body[strings.Index(body, "… and "):], "… and %d more not shown", &omitted); err != nil {
		t.Fatalf("parse omission line: %v", err)
	}
	if shown+omitted != 200 {
		t.Fatalf("shown %d + omitted %d != 200", shown, omitted)
	}
	if want := "v1=" + signWebhookPayload("secret", got.header.Get("X-Pulse-Timestamp"), got.body); got.header.Get("X-Pulse-Signature") != want {
		t.Fatal("signature does not cover the fitted body")
	}
}

func TestNtfySmallBodiesUnchanged(t *testing.T) {
	t.Parallel()
	manager, url, receipts := newNtfyLimitServer(t)
	webhook := WebhookConfig{Name: "ntfy", URL: url, Enabled: true, Service: "ntfy"}
	list := ntfyBudgetAlerts(3)

	if err := manager.sendGroupedWebhook(webhook, list); err != nil {
		t.Fatal(err)
	}
	got := <-receipts
	for _, a := range list[1:] {
		if !strings.Contains(string(got.body), groupedWebhookAlertLine(a)) {
			t.Errorf("small grouped body dropped %q", a.ResourceName)
		}
	}
	if strings.Contains(string(got.body), "more not shown") {
		t.Error("small grouped body was trimmed")
	}

	if err := manager.sendResolvedWebhook(webhook, list, time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	got = <-receipts
	want := "3 alerts resolved at 20 Dec 26 10:00 UTC:\n"
	for _, a := range list {
		want += "- " + resolvedAlertListEntry(a) + "\n"
	}
	if string(got.body) != want {
		t.Fatalf("small resolved body changed:\n got %q\nwant %q", got.body, want)
	}
}

func TestNtfySingleAlertLongMessageKeepsDetails(t *testing.T) {
	t.Parallel()
	manager, url, receipts := newNtfyLimitServer(t)
	webhook := WebhookConfig{Name: "ntfy", URL: url, Enabled: true, Service: "ntfy"}
	alert := ntfyBudgetAlerts(1)[0]
	alert.Message = strings.Repeat("disk ✓ error ", 600) // ~8 KB of multi-byte text

	if err := manager.sendGroupedWebhook(webhook, []*alerts.Alert{alert}); err != nil {
		t.Fatalf("single long ntfy send failed: %v", err)
	}
	got := <-receipts
	if len(got.body) > ntfyMessageByteLimit || !utf8.Valid(got.body) {
		t.Fatalf("body is %d bytes, want <= %d", len(got.body), ntfyMessageByteLimit)
	}
	for _, want := range []string{"…\n\nAlert Details:", "- Alert Identifier: guest-000-memory", "View in Pulse:"} {
		if !strings.Contains(string(got.body), want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestNtfyCustomTemplateBodyIsFitted(t *testing.T) {
	t.Parallel()
	manager, url, receipts := newNtfyLimitServer(t)
	webhook := WebhookConfig{Name: "ntfy", URL: url, Enabled: true, Service: "ntfy",
		Template: "{{.Message}}\n{{.Message}}\n{{.Message}}"}
	alert := ntfyBudgetAlerts(1)[0]
	alert.Message = strings.Repeat("é", 1000) + "\xff"

	if err := manager.sendGroupedWebhook(webhook, []*alerts.Alert{alert}); err != nil {
		t.Fatalf("custom-template ntfy send failed: %v", err)
	}
	got := <-receipts
	if len(got.body) > ntfyMessageByteLimit || !utf8.Valid(got.body) {
		t.Fatalf("body is %d bytes (valid UTF-8 %v)", len(got.body), utf8.Valid(got.body))
	}
	if !strings.HasSuffix(string(got.body), ntfyTruncationMarker) {
		t.Error("cut body does not end with the truncation marker")
	}
}

func TestFitNtfyBody(t *testing.T) {
	t.Parallel()
	exact := []byte(strings.Repeat("a", ntfyMessageByteLimit))
	if got := fitNtfyBody(exact); &got[0] != &exact[0] {
		t.Error("a body at the limit must be returned unchanged")
	}
	// A 3-byte rune straddling the limit is never split.
	straddle := []byte(strings.Repeat("a", ntfyMessageByteLimit-1) + "€tail")
	got := fitNtfyBody(straddle)
	if len(got) > ntfyMessageByteLimit || !utf8.Valid(got) || !strings.HasSuffix(string(got), ntfyTruncationMarker) {
		t.Fatalf("straddling body fitted badly: %d bytes, valid %v", len(got), utf8.Valid(got))
	}
	if got := fitNtfyBody([]byte("ok\xffok")); string(got) != "ok�ok" {
		t.Fatalf("invalid UTF-8 not replaced: %q", got)
	}
	if got := fitNtfyBody(nil); len(got) != 0 {
		t.Fatalf("empty body changed: %q", got)
	}
}

func TestNtfyGroupedMessageHugePrimaryKeepsCount(t *testing.T) {
	t.Parallel()
	others := []string{"• b: x", "• c: y"}
	got := ntfyGroupedMessage(strings.Repeat("p", 5000), 3, others, 1000)
	if len(got) > 1000 || !utf8.ValidString(got) {
		t.Fatalf("message is %d bytes, want <= 1000", len(got))
	}
	if !strings.Contains(got, "2 more alerts:") || !strings.Contains(got, "more not shown") && !strings.Contains(got, "• c: y") {
		t.Fatalf("count or alerts missing:\n%s", got)
	}
}
