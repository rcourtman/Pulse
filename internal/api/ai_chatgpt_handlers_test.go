package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func callChatGPT(handler http.HandlerFunc, method, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(method, "/api/ai/chatgpt", strings.NewReader(body)))
	return rec
}

func TestChatGPTSignInHandlers(t *testing.T) {
	persistence := config.NewConfigPersistence(t.TempDir())
	handler := newTestAISettingsHandler(&config.Config{DataPath: persistence.DataDir()}, persistence, nil)

	rec := callChatGPT(handler.HandleChatGPTStart, http.MethodPost, "")
	var started struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	if parsed, err := url.Parse(started.URL); err != nil || parsed.Host != "auth.openai.com" || parsed.Scheme != "https" {
		t.Fatalf("sign-in address = %q", started.URL)
	}

	rec = callChatGPT(handler.HandleChatGPTComplete, http.MethodPost, `{"address":"http://127.0.0.1:1/auth/callback?code=a&state=wrong"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "different sign-in") {
		t.Fatalf("wrong address = %d %s", rec.Code, rec.Body)
	}

	// A sign-in that ended leaves the setting on and the tokens gone.
	settings, err := persistence.LoadAIConfig()
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled, settings.ChatGPTConnected, settings.PatrolModel = true, true, "chatgpt:gpt-x"
	if err := persistence.SaveAIConfig(*settings); err != nil {
		t.Fatal(err)
	}
	rec = callChatGPT(handler.HandleChatGPTStatus, http.MethodGet, "")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"connected":true,"needs_sign_in":true}` {
		t.Fatalf("status = %s", got)
	}

	rec = callChatGPT(handler.HandleChatGPTSignOut, http.MethodPost, "")
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"revoked":true}` {
		t.Fatalf("sign out = %d %s", rec.Code, got)
	}
	if settings, err = persistence.LoadAIConfig(); err != nil {
		t.Fatal(err)
	}
	if settings.ChatGPTConnected || settings.PatrolModel != "" || settings.Enabled {
		t.Fatalf("still set to use ChatGPT: %+v", settings)
	}
}

func TestChatGPTSignInIsNotOfferedOnHostedPulse(t *testing.T) {
	t.Setenv("PULSE_HOSTED_MODE", "true")
	persistence := config.NewConfigPersistence(t.TempDir())
	handler := newTestAISettingsHandler(&config.Config{DataPath: persistence.DataDir()}, persistence, nil)
	handler.hostedMode = true
	for _, call := range []http.HandlerFunc{
		handler.HandleChatGPTStatus, handler.HandleChatGPTStart, handler.HandleChatGPTComplete, handler.HandleChatGPTSignOut,
	} {
		if rec := callChatGPT(call, http.MethodPost, "{}"); rec.Code != http.StatusNotFound {
			t.Errorf("hosted Pulse answered %d", rec.Code)
		}
	}
	for _, def := range aiProviderDefinitionResponses(nil) {
		if def.ID == config.AIProviderChatGPT {
			t.Error("hosted Pulse lists the ChatGPT plan")
		}
	}
}
