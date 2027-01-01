package alerting

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	tmock "github.com/stretchr/testify/mock"
)

func newDestinationMaskingFixture() (*NotificationHandlers, *MockNotificationManager) {
	monitor := new(MockNotificationMonitor)
	manager := new(MockNotificationManager)
	monitor.On("GetNotificationManager").Return(manager)
	monitor.On("GetConfigPersistence").Return(new(MockNotificationConfigPersistence))
	manager.On("GetWebhooks").Return([]notifications.WebhookConfig{{
		ID: "w1", Name: "Team chat", Service: "generic",
		URL:      "https://user-secret:pw-secret@chat.example.com/path-secret?q=query-secret",
		Template: `{"routing_key":"template-secret"}`,
	}})
	manager.On("GetAppriseConfig").Return(notifications.AppriseConfig{
		Enabled: true, Mode: "http", APIKey: "api-secret", ConfigKey: "config-secret",
		ServerURL: "https://apprise.example.com",
		Targets:   []string{"tgram://bot-secret/chat-secret", "bare-secret", "word-secret:rest"},
	})
	manager.On("GetWebhookHistory").Return([]notifications.WebhookDelivery{{
		WebhookName: "Team chat", WebhookURL: "https://chat.example.com/history-secret",
		ErrorMessage: `Post "https://chat.example.com/history-secret?sig=query-secret": connection refused`,
	}})
	manager.On("ValidateWebhookURL", tmock.Anything).Return(nil)
	return NewNotificationHandlers(nil, monitor), manager
}

func destinationRequest(method, path, body string, scopes ...string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if len(scopes) > 0 {
		req = req.WithContext(internalauth.WithAPIToken(req.Context(), &config.APITokenRecord{Scopes: scopes}))
	}
	return req
}

func TestReadOnlyTokenSeesNoDestinationSecrets(t *testing.T) {
	h, _ := newDestinationMaskingFixture()
	for path, wants := range map[string][]string{
		"/api/notifications/webhooks":        {"https://chat.example.com/***REDACTED***"},
		"/api/notifications/apprise":         {"tgram://***REDACTED***", "https://apprise.example.com\""},
		"/api/notifications/webhook-history": {"https://chat.example.com/***REDACTED***", "connection refused"},
	} {
		rec := httptest.NewRecorder()
		h.HandleNotifications(rec, destinationRequest(http.MethodGet, path, "", config.ScopeSettingsRead))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, "-secret") {
			t.Errorf("%s: status %d, body %s", path, rec.Code, body)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not contain %q: %s", path, want, body)
			}
		}
	}
}

// Entries saved before addresses were kept out of errors still hold them.
func TestReadOnlyTokenSeesNoAddressInDeliveryErrors(t *testing.T) {
	for _, tc := range []struct {
		scopes []string
		shown  bool
	}{{[]string{config.ScopeSettingsRead}, false}, {[]string{config.ScopeSettingsWrite, config.ScopeSettingsRead}, true}} {
		h, manager := newDestinationMaskingFixture()
		manager.On("GetDeliveryLog", tmock.Anything, tmock.Anything).Return([]notifications.DeliveryLogEntry{{
			ErrorMessage: `Post "https://chat.example.com/path-secret?sig=query-secret": connection refused`,
		}}, nil)
		rec := httptest.NewRecorder()
		h.HandleNotifications(rec, destinationRequest(http.MethodGet, "/api/notifications/delivery-log", "", tc.scopes...))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, "path-secret") != tc.shown || !strings.Contains(body, "chat.example.com") || !strings.Contains(body, "connection refused") {
			t.Errorf("%v: status %d, body %s", tc.scopes, rec.Code, body)
		}
	}
}

func TestEditorsStillSeeWholeDestinations(t *testing.T) {
	h, _ := newDestinationMaskingFixture()
	for _, scopes := range [][]string{nil, {config.ScopeSettingsRead, config.ScopeSettingsWrite}, {config.ScopeWildcard}} {
		for path, want := range map[string]string{
			"/api/notifications/webhooks": "path-secret",
			"/api/notifications/apprise":  "tgram://bot-secret/chat-secret",
		} {
			rec := httptest.NewRecorder()
			h.HandleNotifications(rec, destinationRequest(http.MethodGet, path, "", scopes...))
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%v %s: %s", scopes, path, rec.Body.String())
			}
		}
	}
}

func TestMaskedDestinationIsNeverSaved(t *testing.T) {
	h, manager := newDestinationMaskingFixture()
	webhook := `{"id":"w1","name":"Team chat","service":"generic","url":"https://chat.example.com/***REDACTED***"}`
	apprise := `{"enabled":true,"mode":"http","serverUrl":"https://apprise.example.com","targets":["tgram://***REDACTED***"]}`
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/notifications/webhooks", webhook},
		{http.MethodPut, "/api/notifications/webhooks/w1", webhook},
		{http.MethodPost, "/api/notifications/webhooks/test", webhook},
		{http.MethodPut, "/api/notifications/apprise", apprise},
		{http.MethodPost, "/api/notifications/test", `{"method":"apprise","config":` + apprise + `}`},
	} {
		rec := httptest.NewRecorder()
		h.HandleNotifications(rec, destinationRequest(tc.method, tc.path, tc.body, config.ScopeSettingsWrite))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "enter the full address") {
			t.Errorf("%s %s: status %d, body %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	manager.AssertNotCalled(t, "UpdateWebhook", tmock.Anything, tmock.Anything)
	manager.AssertNotCalled(t, "SetAppriseConfig", tmock.Anything)
}
