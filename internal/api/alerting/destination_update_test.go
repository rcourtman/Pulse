package alerting

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/mock"
)

func TestEmailUpdateKeepsSettingsLeftOut(t *testing.T) {
	saved := notifications.EmailConfig{
		Enabled: true, Provider: "custom", SMTPHost: "smtp.example.test", SMTPPort: 587, StartTLS: true,
		Username: "pulse", Password: "saved-password", From: "pulse@example.test", To: []string{"ops@example.test"},
		RateLimit: 30, TagFilter: []string{"prod"}, MinimumSeverity: "critical",
	}
	with := func(change func(*notifications.EmailConfig)) notifications.EmailConfig {
		config := saved
		change(&config)
		return config
	}
	for body, want := range map[string]notifications.EmailConfig{
		`{"enabled":false}`:                     with(func(c *notifications.EmailConfig) { c.Enabled = false }),
		`{"ENABLED":false,"to":["a@b.test"]}`:   with(func(c *notifications.EmailConfig) { c.Enabled, c.To = false, []string{"a@b.test"} }),
		`{"from":"","to":null,"username":null}`: with(func(c *notifications.EmailConfig) { c.From, c.To = "", nil; c.Username = "" }),
	} {
		h, manager, persistence := savedCredentialHandlers()
		manager.On("GetEmailConfig").Return(saved)
		var stored notifications.EmailConfig
		persistence.On("SaveEmailConfig", mock.Anything).Run(func(args mock.Arguments) {
			stored = args.Get(0).(notifications.EmailConfig)
		}).Return(nil)
		manager.On("SetEmailConfig", mock.Anything)
		rec := httptest.NewRecorder()
		h.UpdateEmailConfig(rec, httptest.NewRequest(http.MethodPut, "/api/notifications/email", strings.NewReader(body)))
		stored.OutboundPolicy = ""
		if want.To == nil && len(stored.To) == 0 {
			stored.To = nil
		}
		if rec.Code != http.StatusOK || !reflect.DeepEqual(stored, want) {
			t.Errorf("%s: status %d, stored %+v, want %+v", body, rec.Code, stored, want)
		}
	}
}

func TestPartialUpdateNeverMovesASavedCredential(t *testing.T) {
	h, manager, _ := savedCredentialHandlers()
	manager.On("GetEmailConfig").Return(notifications.EmailConfig{SMTPHost: "smtp.example.test", SMTPPort: 587, StartTLS: true, Password: "saved-password"})
	manager.On("GetAppriseConfig").Return(notifications.AppriseConfig{Mode: notifications.AppriseModeHTTP, ServerURL: "https://apprise.example.test", APIKey: "saved-key"})
	rec := httptest.NewRecorder()
	h.UpdateEmailConfig(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"server":"other.example.test"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("email: status %d: %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.UpdateAppriseConfig(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"serverUrl":"https://other.example.test"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("apprise: status %d: %s", rec.Code, rec.Body)
	}
}

func TestAppriseUpdateKeepsSettingsLeftOut(t *testing.T) {
	saved := notifications.AppriseConfig{
		Enabled: true, Mode: notifications.AppriseModeHTTP, Targets: []string{"ops"}, ServerURL: "https://apprise.example.test",
		ConfigKey: "pulse", APIKey: "saved-key", APIKeyHeader: "X-Key", TimeoutSeconds: 20, MinimumSeverity: "critical",
	}
	h, manager, persistence := savedCredentialHandlers()
	manager.On("GetAppriseConfig").Return(saved)
	var stored notifications.AppriseConfig
	persistence.On("SaveAppriseConfig", mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(0).(notifications.AppriseConfig)
	}).Return(nil)
	manager.On("SetAppriseConfig", mock.Anything)
	rec := httptest.NewRecorder()
	h.UpdateAppriseConfig(rec, httptest.NewRequest(http.MethodPut, "/api/notifications/apprise", strings.NewReader(`{"enabled":false}`)))
	want := saved
	want.Enabled = false
	if rec.Code != http.StatusOK || !reflect.DeepEqual(stored, want) {
		t.Errorf("status %d, stored %+v, want %+v", rec.Code, stored, want)
	}
}

func TestDestinationUpdatesRefuseUnusableSettings(t *testing.T) {
	for _, tc := range []struct{ kind, body, want string }{
		{"email", `null`, "JSON object"},
		{"email", `{"port":99999}`, "port"},
		{"email", `{"port":-1}`, "port"},
		{"email", `{"rateLimit":-3}`, "rateLimit"},
		{"email", `{"minimumSeverity":"bogus"}`, "minimumSeverity"},
		{"email", `{"tagFilterMode":"sideways"}`, "tagFilterMode"},
		{"apprise", `null`, "JSON object"},
		{"apprise", `{"mode":"zzz"}`, "mode"},
		{"apprise", `{"minimumSeverity":"bogus"}`, "minimumSeverity"},
		{"webhook", `{"url":"https://hook.example.test","minimumSeverity":"bogus"}`, "minimumSeverity"},
		{"webhook", `{"url":"https://hook.example.test","tagFilterMode":"sideways"}`, "tagFilterMode"},
		{"webhook", `{"url":"https://hook.example.test","method":"FETCH"}`, "method"},
		{"webhook", `{"url":"https://hook.example.test","template":"{\"a\":\"{{.Nope\"}"}`, "template"},
		{"webhook", `{"url":"https://hook.example.test","headers":{"X Bad":"1"}}`, "header name"},
		{"webhook", `{"url":"https://hook.example.test","headers":{"X-Bad":"1\n2"}}`, "header"},
	} {
		h, manager, _ := savedCredentialHandlers()
		manager.On("GetWebhooks").Return([]notifications.WebhookConfig{{ID: "w1", URL: "https://hook.example.test"}})
		handlers := map[string][]http.HandlerFunc{
			"email": {h.UpdateEmailConfig}, "apprise": {h.UpdateAppriseConfig}, "webhook": {h.CreateWebhook, h.UpdateWebhook},
		}[tc.kind]
		for _, handler := range handlers {
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodPut, "/api/notifications/webhooks/w1", strings.NewReader(tc.body)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("%s %s: status %d, body %s", tc.kind, tc.body, rec.Code, rec.Body)
			}
		}
	}
}

func TestPrepareWebhookSaveAcceptsUsableSettings(t *testing.T) {
	old := notifications.WebhookConfig{Method: "FETCH", Template: "{{.Nope", Headers: map[string]string{"X Bad": "1"}}
	if _, err := prepareWebhookSave(old, old); err != nil {
		t.Errorf("settings that were already saved blocked an unrelated edit: %v", err)
	}
	got, err := prepareWebhookSave(notifications.WebhookConfig{
		Method: " put ", Service: "Discord", Template: `{"text": {{.Message | jsonString}}}`,
		MinimumSeverity: "warning-only", TagMode: "Any", Headers: map[string]string{"X-Team": "ops", "": ""},
	}, notifications.WebhookConfig{})
	if err != nil || got.Method != "PUT" || got.Service != "discord" {
		t.Errorf("got %+v, %v", got, err)
	}
	// Names Pulse has no template for stay as sent and use the generic payload.
	if got, err := prepareWebhookSave(notifications.WebhookConfig{Service: "Home"}, notifications.WebhookConfig{}); err != nil || got.Service != "Home" {
		t.Errorf("got %+v, %v", got, err)
	}
}
