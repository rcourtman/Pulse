package alerting

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/apihttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

// Alert destinations often carry their own credential: a Slack or Discord
// webhook address is one, and an Apprise target can hold a bot token. People
// signed in, and tokens that can change settings, see them in full because
// they edit them. A token that can only read settings sees where alerts go,
// but not enough to send there itself.

var errMaskedDestination = errors.New("the address contains " + maskedWebhookSecret + ", which stands in for a hidden value; enter the full address")

// maskDestination keeps the scheme, and the host when keepHost is set. Many
// Apprise targets carry their credential where a web address has its host.
func maskDestination(raw string, keepHost bool) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || !strings.Contains(raw, "://") {
		return maskedWebhookSecret
	}
	if !keepHost || parsed.Host == "" {
		return parsed.Scheme + "://" + maskedWebhookSecret
	}
	base := parsed.Scheme + "://" + parsed.Host
	if parsed.User == nil && strings.Trim(parsed.Path, "/") == "" && parsed.RawQuery == "" && parsed.Fragment == "" {
		return base
	}
	return base + "/" + maskedWebhookSecret
}

// maskWebhookForReader hides the address, and the template because people
// write keys into it. The rest of response is already free of secrets.
func maskWebhookForReader(r *http.Request, response map[string]interface{}) map[string]interface{} {
	if !apihttp.TokenOnlyReadsSettings(r) {
		return response
	}
	if address, ok := response["url"].(string); ok {
		response["url"] = maskDestination(address, true)
	}
	if _, ok := response["template"]; ok {
		response["template"] = maskedWebhookSecret
	}
	return response
}

func maskAppriseForReader(r *http.Request, response appriseConfigResponse) appriseConfigResponse {
	if !apihttp.TokenOnlyReadsSettings(r) {
		return response
	}
	targets := make([]string, len(response.Targets))
	for i, target := range response.Targets {
		targets[i] = maskDestination(target, false)
	}
	response.Targets = targets
	response.ServerURL = maskDestination(response.ServerURL, true)
	if response.ConfigKey != "" {
		response.ConfigKey = maskedWebhookSecret
	}
	return response
}

// rejectMaskedWebhook and rejectMaskedApprise stop a script that reads with
// one token and writes with another from saving a mask over a real address.
func rejectMaskedWebhook(webhook notifications.WebhookConfig) error {
	if strings.Contains(webhook.URL, maskedWebhookSecret) || webhook.Template == maskedWebhookSecret {
		return errMaskedDestination
	}
	return nil
}

func rejectMaskedApprise(config notifications.AppriseConfig) error {
	for _, value := range append([]string{config.ServerURL, config.ConfigKey}, config.Targets...) {
		if strings.Contains(value, maskedWebhookSecret) {
			return errMaskedDestination
		}
	}
	return nil
}
