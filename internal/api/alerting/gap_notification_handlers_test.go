package alerting

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

// gapNotificationMonitor pairs a notification manager with real storage, so the
// tests read back what a restart would load.
type gapNotificationMonitor struct {
	manager     NotificationManager
	persistence *config.ConfigPersistence
}

func (m *gapNotificationMonitor) GetNotificationManager() NotificationManager { return m.manager }
func (m *gapNotificationMonitor) GetConfigPersistence() NotificationConfigPersistence {
	return m.persistence
}

func newGapNotificationHandlers(t *testing.T) (*NotificationHandlers, *gapNotificationMonitor) {
	t.Helper()
	manager := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	// 192.0.2.0/24 is a documentation range; nothing here is ever contacted.
	if err := manager.UpdateAllowedPrivateCIDRs("192.0.2.0/24"); err != nil {
		t.Fatal(err)
	}
	monitor := &gapNotificationMonitor{manager: manager, persistence: config.NewConfigPersistence(t.TempDir())}
	return NewNotificationHandlers(nil, monitor), monitor
}

func gapNotificationRequest(t *testing.T, h *NotificationHandlers, method, path, body string, want int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.HandleNotifications(rec, httptest.NewRequest(method, "/api/notifications"+path, strings.NewReader(body)))
	if rec.Code != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	return rec.Body.String()
}

func (m *gapNotificationMonitor) savedWebhooks(t *testing.T) map[string]notifications.WebhookConfig {
	t.Helper()
	saved, err := m.persistence.LoadWebhooks()
	if err != nil {
		t.Fatalf("reload webhooks: %v", err)
	}
	byID := map[string]notifications.WebhookConfig{}
	for _, webhook := range saved {
		byID[webhook.ID] = webhook
	}
	return byID
}

// Someone who set a destination to critical only must not start getting every
// warning because an older client or a script saved without that setting.
func TestDestinationSavesKeepOmittedMinimumSeverity(t *testing.T) {
	h, monitor := newGapNotificationHandlers(t)
	const (
		email   = `"enabled":true,"provider":"","server":"smtp.example.test","port":587,"from":"pulse@example.test","to":["ops@example.test"]`
		apprise = `"enabled":true,"mode":"http","serverUrl":"https://192.0.2.10","targets":["ops"]`
		webhook = `"name":"hook","enabled":true,"method":"POST","url":"https://192.0.2.10/hook"`
	)
	gapNotificationRequest(t, h, http.MethodPost, "/webhooks", `{"id":"wh1",`+webhook+`,"minimumSeverity":"critical"}`, http.StatusOK)
	saved := func() [3]string {
		emailConfig, err := monitor.persistence.LoadEmailConfig()
		if err != nil {
			t.Fatal(err)
		}
		appriseConfig, err := monitor.persistence.LoadAppriseConfig()
		if err != nil {
			t.Fatal(err)
		}
		return [3]string{string(emailConfig.MinimumSeverity), string(appriseConfig.MinimumSeverity), string(monitor.savedWebhooks(t)["wh1"].MinimumSeverity)}
	}
	for _, step := range []struct{ name, extra, want string }{
		{"chosen", `,"minimumSeverity":"critical"`, "critical"},
		{"omitted", ``, "critical"},
		{"changed", `,"minimumSeverity":"warning"`, "warning"},
	} {
		gapNotificationRequest(t, h, http.MethodPut, "/email", `{`+email+step.extra+`}`, http.StatusOK)
		gapNotificationRequest(t, h, http.MethodPut, "/apprise", `{`+apprise+step.extra+`}`, http.StatusOK)
		gapNotificationRequest(t, h, http.MethodPut, "/webhooks/wh1", `{`+webhook+step.extra+`}`, http.StatusOK)
		if got := saved(); got != [3]string{step.want, step.want, step.want} {
			t.Fatalf("%s: saved email, Apprise and webhook minimum severity = %q, want %q", step.name, got, step.want)
		}
	}
}

// No answer from the destination settings, including the answer to a save, may
// repeat a stored credential; the credentials themselves must still be saved.
func TestDestinationResponsesNeverRepeatCredentials(t *testing.T) {
	h, monitor := newGapNotificationHandlers(t)
	const webhook = `{"id":"wh1","name":"hook","enabled":true,"method":"POST","url":"https://192.0.2.10/hook",` +
		`"headers":{"Authorization":"SECRET-header"},"customFields":{"token":"SECRET-field"},"signingSecret":"SECRET-signing"}`
	var answers []string
	call := func(method, path, body string) {
		answers = append(answers, gapNotificationRequest(t, h, method, path, body, http.StatusOK))
	}
	call(http.MethodPut, "/email", `{"enabled":true,"server":"smtp.example.test","port":587,"username":"pulse","password":"SECRET-smtp","from":"pulse@example.test","to":["ops@example.test"]}`)
	call(http.MethodPut, "/apprise", `{"enabled":true,"mode":"http","serverUrl":"https://192.0.2.10","targets":["ops"],"apiKey":"SECRET-apprise"}`)
	call(http.MethodPost, "/webhooks", webhook)
	call(http.MethodPut, "/webhooks/wh1", webhook)
	for _, path := range []string{"/email", "/apprise", "/webhooks", "/health"} {
		call(http.MethodGet, path, "")
	}
	for _, answer := range answers {
		if strings.Contains(answer, "SECRET-") {
			t.Errorf("answer repeats a stored credential: %s", answer)
		}
	}

	email, err := monitor.persistence.LoadEmailConfig()
	if err != nil {
		t.Fatal(err)
	}
	apprise, err := monitor.persistence.LoadAppriseConfig()
	if err != nil {
		t.Fatal(err)
	}
	hook := monitor.savedWebhooks(t)["wh1"]
	if email.Password != "SECRET-smtp" || apprise.APIKey != "SECRET-apprise" ||
		hook.Headers["Authorization"] != "SECRET-header" || hook.CustomFields["token"] != "SECRET-field" || hook.SigningSecret != "SECRET-signing" {
		t.Fatal("a credential was not saved as entered")
	}
}

// Editing or removing one webhook must not touch the others, and a refused edit
// must change nothing at all.
func TestWebhookChangesTouchOnlyTheirOwnDestination(t *testing.T) {
	h, monitor := newGapNotificationHandlers(t)
	for _, id := range []string{"wh1", "wh2", "wh3"} {
		gapNotificationRequest(t, h, http.MethodPost, "/webhooks", `{"id":"`+id+`","name":"`+id+`","enabled":true,"method":"POST","url":"https://192.0.2.10/`+id+`"}`, http.StatusOK)
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		live := map[string]string{}
		for _, webhook := range monitor.manager.GetWebhooks() {
			live[webhook.ID] = webhook.Name + " " + webhook.URL
		}
		saved := map[string]string{}
		for id, webhook := range monitor.savedWebhooks(t) {
			saved[id] = webhook.Name + " " + webhook.URL
		}
		for name, got := range map[string]map[string]string{"live": live, "saved": saved} {
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("%s: %s webhooks = %s, want %s", step, name, gotJSON, wantJSON)
			}
		}
	}
	want := map[string]string{"wh1": "wh1 https://192.0.2.10/wh1", "wh2": "wh2 https://192.0.2.10/wh2", "wh3": "wh3 https://192.0.2.10/wh3"}

	gapNotificationRequest(t, h, http.MethodPut, "/webhooks/wh2", `{"name":"broken","enabled":true,"method":"POST","url":"ftp://192.0.2.10/wh2"}`, http.StatusBadRequest)
	check("refused edit", want)
	gapNotificationRequest(t, h, http.MethodPut, "/webhooks/missing", `{"name":"x","enabled":true,"method":"POST","url":"https://192.0.2.10/x"}`, http.StatusNotFound)
	gapNotificationRequest(t, h, http.MethodDelete, "/webhooks/missing", "", http.StatusNotFound)
	check("unknown webhook", want)

	// The address in the path decides which webhook changes, not the body.
	gapNotificationRequest(t, h, http.MethodPut, "/webhooks/wh2", `{"id":"wh3","name":"renamed","enabled":true,"method":"POST","url":"https://192.0.2.10/wh2"}`, http.StatusOK)
	want["wh2"] = "renamed https://192.0.2.10/wh2"
	check("edit", want)
	gapNotificationRequest(t, h, http.MethodDelete, "/webhooks/wh1", "", http.StatusOK)
	delete(want, "wh1")
	check("delete", want)
}

// When the running sender refuses a webhook change, the saved list must go back
// too, or the refused change would appear after the next restart.
func TestWebhookPublicationFailureRestoresSavedInventory(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			existing := []notifications.WebhookConfig{
				{ID: "wh1", Name: "one", URL: "https://192.0.2.10/1", Method: "POST", Enabled: true},
				{ID: "wh2", Name: "two", URL: "https://192.0.2.10/2", Method: "POST", Enabled: true},
			}
			manager := new(MockNotificationManager)
			manager.On("GetWebhooks").Return(existing)
			manager.On("ValidateWebhookURL", mock.Anything).Return(nil)
			manager.On("UpdateWebhook", mock.Anything, mock.Anything).Return(errors.New("changed elsewhere"))
			manager.On("DeleteWebhook", mock.Anything).Return(errors.New("changed elsewhere"))
			monitor := &gapNotificationMonitor{manager: manager, persistence: config.NewConfigPersistence(t.TempDir())}
			if err := monitor.persistence.SaveWebhooks(existing); err != nil {
				t.Fatal(err)
			}
			h := NewNotificationHandlers(nil, monitor)

			gapNotificationRequest(t, h, method, "/webhooks/wh1", `{"name":"new","url":"https://192.0.2.10/1","method":"POST","enabled":true}`, http.StatusInternalServerError)
			saved := monitor.savedWebhooks(t)
			if len(saved) != 2 || saved["wh1"].Name != "one" || saved["wh2"].Name != "two" {
				t.Fatalf("saved webhooks after a refused change = %+v", saved)
			}
		})
	}
}

// A test message that did not go out must never be shown as sent.
func TestFailedTestNotificationIsNotReportedAsSent(t *testing.T) {
	for name, body := range map[string]string{
		"saved webhook":  `{"method":"webhook","webhookId":"wh2"}`,
		"saved email":    `{"type":"email"}`,
		"edited email":   `{"method":"email","config":{"server":"smtp.example.test","port":587}}`,
		"edited Apprise": `{"method":"apprise","config":{"mode":"http","serverUrl":"https://192.0.2.10"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			failure := errors.New("dial tcp 192.0.2.10: connection refused")
			manager := new(MockNotificationManager)
			manager.On("GetWebhooks").Return([]notifications.WebhookConfig{{ID: "wh1"}, {ID: "wh2"}})
			manager.On("GetEmailConfig").Return(notifications.EmailConfig{})
			manager.On("GetAppriseConfig").Return(notifications.AppriseConfig{})
			// Testing the wrong webhook would succeed and hide the failure.
			manager.On("SendTestWebhook", mock.MatchedBy(func(webhook notifications.WebhookConfig) bool { return webhook.ID == "wh2" })).Return(failure)
			manager.On("SendTestWebhook", mock.Anything).Return(nil)
			manager.On("SendTestNotification", "email").Return(failure)
			manager.On("SendTestNotificationWithConfig", "email", mock.Anything, mock.Anything).Return(failure)
			manager.On("SendTestAppriseWithConfig", mock.Anything).Return(failure)
			h := NewNotificationHandlers(nil, &gapNotificationMonitor{manager: manager, persistence: config.NewConfigPersistence(t.TempDir())})

			answer := gapNotificationRequest(t, h, http.MethodPost, "/test", body, http.StatusBadRequest)
			var got map[string]string
			if err := json.Unmarshal([]byte(answer), &got); err != nil {
				t.Fatal(err)
			}
			if got["error"] == "" || got["status"] == "success" {
				t.Fatalf("answer to a failed test = %s", answer)
			}
		})
	}
}

// Retrying from a page that is out of date must not send a message twice.
func TestRetryRefusesNotificationThatAlreadyWentOut(t *testing.T) {
	h, queue := newNotificationQueueHandlers(t)
	enqueueDLQNotification(t, queue, "delivered-1")
	if err := queue.UpdateStatus("delivered-1", notifications.QueueStatusSent, ""); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.HandleNotificationQueue(rec, httptest.NewRequest(http.MethodPost, "/api/notifications/dlq/retry", strings.NewReader(`{"id":"delivered-1"}`)))
	if rec.Code < 400 {
		t.Fatalf("retry of a delivered notification = %d: %s", rec.Code, rec.Body)
	}
	stats, err := queue.GetQueueStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats["sent"] != 1 || stats["pending"] != 0 {
		t.Fatalf("queue after the refused retry = %v, want the message still counted as sent", stats)
	}
}
