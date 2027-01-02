package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chatgptaccount"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog/log"
)

// ChatGPTSignInResponse describes the ChatGPT sign-in. It never holds a token.
type ChatGPTSignInResponse struct {
	Connected bool `json:"connected"`
	// NeedsSignIn is true when Pulse is set to use the plan but the sign-in
	// has ended.
	NeedsSignIn bool   `json:"needs_sign_in"`
	Email       string `json:"email,omitempty"`
}

// ChatGPTSignOutResponse reports whether OpenAI confirmed the sign-out.
type ChatGPTSignOutResponse struct {
	Revoked bool `json:"revoked"`
}

// chatGPTAccount loads the settings and sign-in of the request's organization,
// or answers the request and returns false. OpenAI allows this sign-in for apps
// that people host themselves, so hosted Pulse doesn't offer it.
func (h *AISettingsHandler) chatGPTAccount(w http.ResponseWriter, r *http.Request) (*config.AIConfig, *chatgptaccount.Account, bool) {
	if h.hostedMode {
		writeErrorResponse(w, http.StatusNotFound, "chatgpt_sign_in_unavailable", "Sign in with ChatGPT is only available when you host Pulse yourself", nil)
		return nil, nil, false
	}
	settings, err := h.loadAIConfig(r.Context())
	if err == nil && settings == nil {
		err = errors.New("AI settings are unavailable")
	}
	var account *chatgptaccount.Account
	if err == nil {
		account, err = chatgptaccount.ForDir(settings.DataDir)
	}
	if err != nil {
		log.Error().Err(err).Msg("Failed to open the ChatGPT sign-in")
		writeErrorResponse(w, http.StatusInternalServerError, "chatgpt_sign_in_failed", "Pulse could not open the saved ChatGPT sign-in", nil)
		return nil, nil, false
	}
	return settings, account, true
}

func writeChatGPTResponse(w http.ResponseWriter, response any) {
	w.Header().Set("Cache-Control", "no-store")
	if err := utils.WriteJSONResponse(w, response); err != nil {
		log.Error().Err(err).Msg("Failed to write ChatGPT sign-in response")
	}
}

func (h *AISettingsHandler) chatGPTSignInResponse(ctx context.Context, settings *config.AIConfig, account *chatgptaccount.Account) ChatGPTSignInResponse {
	status := account.Status()
	// Anyone can look around a demo, so it doesn't say whose plan it uses.
	if cfg := h.getConfig(ctx); ai.IsDemoMode() || (cfg != nil && cfg.DemoMode) {
		status.Email = ""
	}
	return ChatGPTSignInResponse{
		Connected:   settings.ChatGPTConnected,
		NeedsSignIn: settings.ChatGPTConnected && !status.SignedIn,
		Email:       status.Email,
	}
}

// HandleChatGPTStatus reports the sign-in (GET /api/ai/chatgpt).
func (h *AISettingsHandler) HandleChatGPTStatus(w http.ResponseWriter, r *http.Request) {
	if !ensureSettingsReadScope(h.getConfig(r.Context()), w, r) {
		return
	}
	settings, account, ok := h.chatGPTAccount(w, r)
	if !ok {
		return
	}
	writeChatGPTResponse(w, h.chatGPTSignInResponse(r.Context(), settings, account))
}

// HandleChatGPTStart begins a sign-in (POST /api/ai/chatgpt/start).
func (h *AISettingsHandler) HandleChatGPTStart(w http.ResponseWriter, r *http.Request) {
	if !ensureSettingsWriteScope(h.getConfig(r.Context()), w, r) {
		return
	}
	_, account, ok := h.chatGPTAccount(w, r)
	if !ok {
		return
	}
	address, err := account.Start()
	if err != nil {
		log.Error().Err(err).Msg("Failed to start the ChatGPT sign-in")
		writeErrorResponse(w, http.StatusInternalServerError, "chatgpt_sign_in_failed", "Pulse could not start the ChatGPT sign-in", nil)
		return
	}
	writeChatGPTResponse(w, map[string]string{"url": address})
}

// HandleChatGPTComplete finishes a sign-in with the address the browser ended
// up on (POST /api/ai/chatgpt/complete).
func (h *AISettingsHandler) HandleChatGPTComplete(w http.ResponseWriter, r *http.Request) {
	if !ensureSettingsWriteScope(h.getConfig(r.Context()), w, r) {
		return
	}
	_, account, ok := h.chatGPTAccount(w, r)
	if !ok {
		return
	}
	var req struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if err := account.Complete(r.Context(), req.Address); err != nil {
		var refused *chatgptaccount.SignInError
		if errors.As(err, &refused) {
			writeErrorResponse(w, http.StatusBadRequest, "chatgpt_sign_in_refused", refused.Message, nil)
			return
		}
		log.Error().Err(err).Msg("Failed to save the ChatGPT sign-in")
		writeErrorResponse(w, http.StatusInternalServerError, "chatgpt_sign_in_failed", "Pulse could not save the ChatGPT sign-in", nil)
		return
	}
	// The exchange with OpenAI took a while, so read the settings again
	// rather than write back a copy from before it.
	settings, err := h.loadAIConfig(r.Context())
	if err == nil {
		loaded := *settings
		settings.ChatGPTConnected = true
		err = h.applyChatGPTSettings(r.Context(), loaded, settings)
	}
	if err != nil {
		log.Error().Err(err).Msg("Failed to save AI settings after the ChatGPT sign-in")
		writeErrorResponse(w, http.StatusInternalServerError, "ai_settings_save_failed", "Failed to save Pulse Intelligence settings", nil)
		return
	}
	h.auditChatGPT(r, "chatgpt_signed_in", "Signed in with ChatGPT")
	writeChatGPTResponse(w, h.chatGPTSignInResponse(r.Context(), settings, account))
}

// HandleChatGPTSignOut stops using the plan and forgets its tokens
// (POST /api/ai/chatgpt/sign-out).
func (h *AISettingsHandler) HandleChatGPTSignOut(w http.ResponseWriter, r *http.Request) {
	if !ensureSettingsWriteScope(h.getConfig(r.Context()), w, r) {
		return
	}
	settings, account, ok := h.chatGPTAccount(w, r)
	if !ok {
		return
	}
	loaded := *settings
	err := settings.RemoveProvider(config.AIProviderChatGPT)
	if err == nil {
		err = h.applyChatGPTSettings(r.Context(), loaded, settings)
	}
	if err != nil {
		log.Error().Err(err).Msg("Failed to save AI settings for the ChatGPT sign-out")
		writeErrorResponse(w, http.StatusInternalServerError, "ai_settings_save_failed", "Failed to save Pulse Intelligence settings", nil)
		return
	}
	revoked, err := account.SignOut(r.Context())
	if err != nil {
		log.Error().Err(err).Msg("Failed to delete the ChatGPT sign-in")
		writeErrorResponse(w, http.StatusInternalServerError, "chatgpt_sign_out_failed", "Pulse stopped using ChatGPT but could not delete the saved sign-in", nil)
		return
	}
	h.auditChatGPT(r, "chatgpt_signed_out", fmt.Sprintf("Signed out of ChatGPT: revoked=%t", revoked))
	writeChatGPTResponse(w, ChatGPTSignOutResponse{Revoked: revoked})
}

// applyChatGPTSettings saves the settings and moves the running services over.
func (h *AISettingsHandler) applyChatGPTSettings(ctx context.Context, loaded config.AIConfig, settings *config.AIConfig) error {
	if err := h.saveAISettingsConfig(ctx, loaded, settings); err != nil {
		return err
	}
	service := h.GetAIService(ctx)
	if err := service.Reload(); err != nil {
		log.Warn().Err(err).Msg("Failed to reload AI service after a ChatGPT sign-in change")
	}
	service.ReconfigurePatrol()
	if h.onAISettingsSaved != nil {
		h.onAISettingsSaved(GetOrgID(ctx))
	}
	if h.onModelChange != nil {
		h.onModelChange()
	}
	return nil
}

// forgetTenantChatGPT ends the ChatGPT sign-in of an organization that is being
// deleted. It runs before and after the organization's directory goes.
func (r *Router) forgetTenantChatGPT(orgID string) {
	if r.multiTenant == nil || orgID == "default" {
		return
	}
	dir, err := r.multiTenant.OrgDataDir(orgID)
	if err == nil {
		err = chatgptaccount.Forget(dir)
	}
	if err != nil {
		log.Warn().Err(err).Str("org_id", orgID).Msg("Failed to end the organization's ChatGPT sign-in")
	}
}

func (h *AISettingsHandler) auditChatGPT(r *http.Request, event, details string) {
	LogAuditEventForTenant(GetOrgID(r.Context()), event, getAuthUsername(h.getConfig(r.Context()), r), GetClientIP(r), r.URL.Path, true, details)
}
