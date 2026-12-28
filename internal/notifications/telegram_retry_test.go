package notifications

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTelegramRetryAfterQueue(t *testing.T) {
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"private text","parameters":{"retry_after":75}}`)
	}))
	defer server.Close()
	manager := createTestNotificationManager(t)
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := queue.Stop(); err != nil {
			t.Errorf("stop notification queue: %v", err)
		}
	}()
	future := time.Now().Add(time.Hour)
	row := &QueuedNotification{ID: "telegram-limit", Type: "webhook", Status: QueueStatusPending, MaxAttempts: 5, Config: []byte(`{}`), CreatedAt: time.Now(), NextRetryAt: &future}
	if err := queue.Enqueue(row); err != nil {
		t.Fatal(err)
	}
	queue.SetProcessor(func(*QueuedNotification) error {
		_, err := manager.executeWebhookRequest(WebhookConfig{Service: "telegram", URL: server.URL}, []byte(`{}`), webhookRequestOptions{timeout: WebhookTimeout})
		return err
	})
	start := time.Now()
	queue.processNotification(row)
	var deadline int64
	var message string
	if err := queue.db.QueryRow("SELECT next_retry_at,last_error FROM notification_queue WHERE id=? AND status='pending'", row.ID).Scan(&deadline, &message); err != nil {
		t.Fatal(err)
	}
	delay := time.Unix(deadline, 0).Sub(start)
	t.Logf("scheduled retry in %s", delay)
	if delay < 75*time.Second || time.Unix(deadline, 0).After(time.Now().Add(76*time.Second)) || strings.Contains(message, "private text") {
		t.Errorf("expected withheld 75s retry; delay=%s", delay)
	}
}

func TestTelegramRetryAfterScope(t *testing.T) {
	const body = `{"parameters":{"retry_after":75}}`
	for _, tc := range []struct {
		name, service, body, header string
		status, want                int
	}{
		{"header wins", "telegram", body, "90", 429, 90},
		{"body wins", "telegram", body, "5", 429, 75},
		{"other service", "generic", body, "", 429, 0},
		{"other status", "telegram", body, "", 503, 0},
		{"bounded", "telegram", `{"parameters":{"retry_after":99999999999}}`, "", 429, 900},
		{"negative", "telegram", `{"parameters":{"retry_after":-5}}`, "", 429, 0},
		{"invalid", "telegram", body + "!", "15", 429, 15},
		{"oversize", "telegram", body + strings.Repeat(" ", webhookVerdictBytes), "", 429, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := readWebhookResponse(&http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {tc.header}}, Body: io.NopCloser(strings.NewReader(tc.body))}, tc.service)
			delay, _ := RetryAfterFromError(err)
			if delay != time.Duration(tc.want)*time.Second || result.responseBytes != int64(len(tc.body)) || ClassifyNotificationFailureError(err) != ClassFromHTTPStatus(tc.status) {
				t.Errorf("delay %s bytes %d error %v", delay, result.responseBytes, err)
			}
		})
	}
}
