package alerting

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

var errDestinationUpdateNotObject = errors.New("the request body must be a JSON object")

// decodeDestinationUpdate reads a client's save, and the settings it contains.
func decodeDestinationUpdate[T any](body []byte) (requested T, sent map[string]json.RawMessage, err error) {
	if err = json.Unmarshal(body, &requested); err != nil {
		return requested, nil, err
	}
	if err = json.Unmarshal(body, &sent); err == nil && sent == nil {
		err = errDestinationUpdateNotObject
	}
	return requested, sent, err
}

// keepUnsentSettings fills in the saved value of each setting the client left
// out, because a script that only turns a destination off must not also erase
// its server and recipients. An explicit empty value or null still clears a
// setting. The caller decides about the settings named in except.
func keepUnsentSettings[T any](requested *T, saved T, sent map[string]json.RawMessage, except ...string) {
	into, from := reflect.ValueOf(requested).Elem(), reflect.ValueOf(saved)
	for i := 0; i < into.NumField(); i++ {
		key, _, _ := strings.Cut(into.Type().Field(i).Tag.Get("json"), ",")
		if !slices.Contains(except, key) && !sentKey(sent, key) {
			into.Field(i).Set(from.Field(i))
		}
	}
}

// sentKey matches names the way encoding/json matches them to fields.
func sentKey(sent map[string]json.RawMessage, key string) bool {
	for name := range sent {
		if strings.EqualFold(name, key) {
			return true
		}
	}
	return false
}

// checkMinimumSeverity refuses a level Pulse would otherwise read as "all".
func checkMinimumSeverity(value string) error {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "all", "warning", "warning-only", "critical":
		return nil
	}
	return fmt.Errorf("minimumSeverity %q is not supported; use all, warning, warning-only or critical", value)
}

func checkTagFilterMode(value string) error {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "all", "any":
		return nil
	}
	return fmt.Errorf("tagFilterMode %q is not supported; use all or any", value)
}

func checkEmailUpdate(config notifications.EmailConfig) error {
	// 0 means the default port.
	if config.SMTPPort < 0 || config.SMTPPort > 65535 {
		return fmt.Errorf("port %d is not valid; use 1 to 65535", config.SMTPPort)
	}
	if config.RateLimit < 0 {
		return errors.New("rateLimit must not be negative")
	}
	if err := checkTagFilterMode(config.TagMode); err != nil {
		return err
	}
	return checkMinimumSeverity(config.MinimumSeverity)
}

func checkAppriseUpdate(config notifications.AppriseConfig) error {
	switch notifications.AppriseMode(strings.ToLower(strings.TrimSpace(string(config.Mode)))) {
	case "", notifications.AppriseModeCLI, notifications.AppriseModeHTTP:
	default:
		return fmt.Errorf("mode %q is not supported; use cli or http", config.Mode)
	}
	return checkMinimumSeverity(config.MinimumSeverity)
}

var webhookMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// prepareWebhookSave puts the service and method names in the form delivery
// expects and refuses settings that no real alert could be sent with. Values
// that are already saved pass, so an old one never blocks an unrelated edit.
func prepareWebhookSave(webhook, saved notifications.WebhookConfig) (notifications.WebhookConfig, error) {
	if service := strings.ToLower(strings.TrimSpace(webhook.Service)); notifications.IsWebhookService(service) {
		webhook.Service = service
	}
	if webhook.Method != saved.Method {
		// Empty means POST.
		webhook.Method = strings.ToUpper(strings.TrimSpace(webhook.Method))
		if webhook.Method != "" && !slices.Contains(webhookMethods, webhook.Method) {
			return webhook, fmt.Errorf("method %q is not supported; use %s", webhook.Method, strings.Join(webhookMethods, ", "))
		}
	}
	if webhook.Template != saved.Template {
		if err := notifications.ValidateWebhookTemplate(webhook.Template); err != nil {
			return webhook, fmt.Errorf("template is not valid: %w", err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(webhook.Headers)) {
		value := webhook.Headers[name]
		if savedValue, ok := saved.Headers[name]; ok && savedValue == value {
			continue
		}
		// Blank headers are dropped and placeholders are never sent.
		if strings.TrimSpace(name) == "" || strings.TrimSpace(value) == "" || strings.Contains(value, "{{") {
			continue
		}
		if !httpguts.ValidHeaderFieldName(name) {
			return webhook, fmt.Errorf("header name %q is not valid", name)
		}
		if !httpguts.ValidHeaderFieldValue(value) {
			return webhook, fmt.Errorf("the value of header %q contains characters a header cannot carry", name)
		}
	}
	if err := checkTagFilterMode(webhook.TagMode); err != nil {
		return webhook, err
	}
	return webhook, checkMinimumSeverity(webhook.MinimumSeverity)
}
