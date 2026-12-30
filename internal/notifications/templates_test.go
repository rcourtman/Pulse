package notifications

import (
	"strings"
	"testing"
	"text/template"
)

const legacyPagerDutyAlertIdentifierField = `"alert_id": "{{.ID}}"`

func TestGetEmailProviders(t *testing.T) {
	t.Parallel()
	providers := GetEmailProviders()

	if len(providers) == 0 {
		t.Fatal("GetEmailProviders() returned empty slice")
	}

	// Track seen names to ensure uniqueness
	seenNames := make(map[string]bool)

	for i, p := range providers {
		t.Run(p.Name, func(t *testing.T) {
			// Name must be non-empty
			if p.Name == "" {
				t.Errorf("Provider %d has empty Name", i)
			}

			// Name must be unique
			if seenNames[p.Name] {
				t.Errorf("Duplicate provider name: %q", p.Name)
			}
			seenNames[p.Name] = true

			// Instructions must be non-empty
			if p.Instructions == "" {
				t.Errorf("Provider %q has empty Instructions", p.Name)
			}

			// Port must be valid (except custom which can be 0)
			if p.SMTPHost != "" && (p.SMTPPort < 0 || p.SMTPPort > 65535) {
				t.Errorf("Provider %q has invalid SMTPPort: %d", p.Name, p.SMTPPort)
			}

			// Non-custom providers should have a host
			if p.Name != "Custom SMTP Server" && p.SMTPHost == "" {
				t.Errorf("Provider %q has empty SMTPHost", p.Name)
			}
		})
	}
}

func TestGetEmailProviders_KnownProviders(t *testing.T) {
	t.Parallel()
	providers := GetEmailProviders()

	// Expected providers that should exist
	expectedProviders := []string{
		"Gmail / Google Workspace",
		"SendGrid",
		"Mailgun",
		"Amazon SES (US East)",
		"Microsoft 365 / Outlook",
		"Custom SMTP Server",
	}

	providerMap := make(map[string]EmailProvider)
	for _, p := range providers {
		providerMap[p.Name] = p
	}

	for _, name := range expectedProviders {
		if _, exists := providerMap[name]; !exists {
			t.Errorf("Expected provider %q not found", name)
		}
	}
}

func TestGetEmailProviders_GmailSettings(t *testing.T) {
	t.Parallel()
	providers := GetEmailProviders()

	var gmail *EmailProvider
	for i := range providers {
		if providers[i].Name == "Gmail / Google Workspace" {
			gmail = &providers[i]
			break
		}
	}

	if gmail == nil {
		t.Fatal("Gmail provider not found")
	}

	if gmail.SMTPHost != "smtp.gmail.com" {
		t.Errorf("Gmail SMTPHost = %q, want smtp.gmail.com", gmail.SMTPHost)
	}
	if gmail.SMTPPort != 587 {
		t.Errorf("Gmail SMTPPort = %d, want 587", gmail.SMTPPort)
	}
	if !gmail.StartTLS {
		t.Error("Gmail StartTLS should be true")
	}
	if !gmail.AuthRequired {
		t.Error("Gmail AuthRequired should be true")
	}
}

func TestGetEmailProviders_SendGridSettings(t *testing.T) {
	t.Parallel()
	providers := GetEmailProviders()

	var sendgrid *EmailProvider
	for i := range providers {
		if providers[i].Name == "SendGrid" {
			sendgrid = &providers[i]
			break
		}
	}

	if sendgrid == nil {
		t.Fatal("SendGrid provider not found")
	}

	if sendgrid.SMTPHost != "smtp.sendgrid.net" {
		t.Errorf("SendGrid SMTPHost = %q, want smtp.sendgrid.net", sendgrid.SMTPHost)
	}
	if sendgrid.SMTPPort != 587 {
		t.Errorf("SendGrid SMTPPort = %d, want 587", sendgrid.SMTPPort)
	}
	// Verify instructions mention apikey username
	if !strings.Contains(sendgrid.Instructions, "apikey") {
		t.Error("SendGrid instructions should mention 'apikey' as username")
	}
}

func TestGetEmailProviders_CustomServerSettings(t *testing.T) {
	t.Parallel()
	providers := GetEmailProviders()

	var custom *EmailProvider
	for i := range providers {
		if providers[i].Name == "Custom SMTP Server" {
			custom = &providers[i]
			break
		}
	}

	if custom == nil {
		t.Fatal("Custom SMTP Server provider not found")
	}

	// Custom server should have empty host (user fills it in)
	if custom.SMTPHost != "" {
		t.Errorf("Custom SMTP Server SMTPHost = %q, want empty", custom.SMTPHost)
	}
}

func TestGetWebhookTemplates(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	if len(templates) == 0 {
		t.Fatal("GetWebhookTemplates() returned empty slice")
	}

	// Track seen services to ensure uniqueness
	seenServices := make(map[string]bool)
	mentionServices := map[string]bool{
		"discord":    true,
		"slack":      true,
		"teams":      true,
		"mattermost": true,
	}

	for i, tmpl := range templates {
		t.Run(tmpl.Name, func(t *testing.T) {
			// Service must be non-empty
			if tmpl.Service == "" {
				t.Errorf("Template %d has empty Service", i)
			}

			// Service must be unique
			if seenServices[tmpl.Service] {
				t.Errorf("Duplicate template service: %q", tmpl.Service)
			}
			seenServices[tmpl.Service] = true

			// Name must be non-empty
			if tmpl.Name == "" {
				t.Errorf("Template %q has empty Name", tmpl.Service)
			}

			// Label must be non-empty so the frontend can derive the canonical service chooser
			if tmpl.Label == "" {
				t.Errorf("Template %q has empty Label", tmpl.Service)
			}

			if mentionServices[tmpl.Service] {
				if tmpl.MentionPlaceholder == "" {
					t.Errorf("Template %q has empty MentionPlaceholder", tmpl.Service)
				}
				if tmpl.MentionHelp == "" {
					t.Errorf("Template %q has empty MentionHelp", tmpl.Service)
				}
			}

			// A mention field is only offered where the built-in message sends it.
			if tmpl.MentionPlaceholder != "" && !strings.Contains(tmpl.PayloadTemplate, ".Mention") {
				t.Errorf("Template %q offers a mention it never sends", tmpl.Service)
			}

			// Description must be non-empty so the frontend can derive the service chooser
			if tmpl.Description == "" {
				t.Errorf("Template %q has empty Description", tmpl.Service)
			}

			// Method must be valid HTTP method
			validMethods := map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}
			if !validMethods[tmpl.Method] {
				t.Errorf("Template %q has invalid Method: %q", tmpl.Service, tmpl.Method)
			}

			// Instructions must be non-empty
			if tmpl.Instructions == "" {
				t.Errorf("Template %q has empty Instructions", tmpl.Service)
			}

			// PayloadTemplate must be non-empty
			if tmpl.PayloadTemplate == "" {
				t.Errorf("Template %q has empty PayloadTemplate", tmpl.Service)
			}

			// Headers must include Content-Type
			if _, hasContentType := tmpl.Headers["Content-Type"]; !hasContentType {
				t.Errorf("Template %q missing Content-Type header", tmpl.Service)
			}
		})
	}
}

func TestGetWebhookTemplates_KnownServices(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	// Expected services that should exist
	expectedServices := []string{
		"discord",
		"telegram",
		"slack",
		"teams",
		"pagerduty",
		"gotify",
		"generic",
	}

	serviceMap := make(map[string]WebhookTemplate)
	for _, tmpl := range templates {
		serviceMap[tmpl.Service] = tmpl
	}

	for _, service := range expectedServices {
		if _, exists := serviceMap[service]; !exists {
			t.Errorf("Expected service %q not found", service)
		}
	}
}

func TestGetWebhookTemplates_Descriptions(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()
	for _, tmpl := range templates {
		if tmpl.Description == "" {
			t.Fatalf("template %q has empty description", tmpl.Service)
		}
	}
}

func TestGetWebhookTemplates_DiscordSettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var discord *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "discord" {
			discord = &templates[i]
			break
		}
	}

	if discord == nil {
		t.Fatal("Discord template not found")
	}

	if discord.Label != "Discord" {
		t.Errorf("Discord Label = %q, want Discord", discord.Label)
	}
	if !strings.Contains(discord.URLPattern, "discord.com") {
		t.Errorf("Discord URLPattern should contain discord.com, got %q", discord.URLPattern)
	}
	if discord.MentionPlaceholder == "" || discord.MentionHelp == "" {
		t.Fatal("Discord mention metadata should be present")
	}
	if discord.Method != "POST" {
		t.Errorf("Discord Method = %q, want POST", discord.Method)
	}
	if discord.Headers["Content-Type"] != "application/json" {
		t.Errorf("Discord Content-Type = %q, want application/json", discord.Headers["Content-Type"])
	}
	// Verify payload contains Discord-specific fields
	if !strings.Contains(discord.PayloadTemplate, "embeds") {
		t.Error("Discord PayloadTemplate should contain 'embeds'")
	}
}

func TestGetWebhookTemplates_SlackSettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var slack *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "slack" {
			slack = &templates[i]
			break
		}
	}

	if slack == nil {
		t.Fatal("Slack template not found")
	}

	if slack.Label != "Slack" {
		t.Errorf("Slack Label = %q, want Slack", slack.Label)
	}
	if !strings.Contains(slack.URLPattern, "hooks.slack.com") {
		t.Errorf("Slack URLPattern should contain hooks.slack.com, got %q", slack.URLPattern)
	}
	if slack.MentionPlaceholder == "" || slack.MentionHelp == "" {
		t.Fatal("Slack mention metadata should be present")
	}
	if slack.Method != "POST" {
		t.Errorf("Slack Method = %q, want POST", slack.Method)
	}
	// Verify payload contains Slack-specific fields
	if !strings.Contains(slack.PayloadTemplate, "blocks") {
		t.Error("Slack PayloadTemplate should contain 'blocks'")
	}
}

func TestGetWebhookTemplates_TelegramSettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var telegram *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "telegram" {
			telegram = &templates[i]
			break
		}
	}

	if telegram == nil {
		t.Fatal("Telegram template not found")
	}

	if telegram.Label != "Telegram" {
		t.Errorf("Telegram Label = %q, want Telegram", telegram.Label)
	}
	if !strings.Contains(telegram.URLPattern, "api.telegram.org") {
		t.Errorf("Telegram URLPattern should contain api.telegram.org, got %q", telegram.URLPattern)
	}
	if telegram.Method != "POST" {
		t.Errorf("Telegram Method = %q, want POST", telegram.Method)
	}
	// Verify payload contains Telegram-specific fields
	if !strings.Contains(telegram.PayloadTemplate, "chat_id") {
		t.Error("Telegram PayloadTemplate should contain 'chat_id'")
	}
	if !strings.Contains(telegram.PayloadTemplate, "parse_mode") {
		t.Error("Telegram PayloadTemplate should contain 'parse_mode'")
	}
}

func TestGetWebhookTemplates_PagerDutySettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var pagerduty *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "pagerduty" {
			pagerduty = &templates[i]
			break
		}
	}

	if pagerduty == nil {
		t.Fatal("PagerDuty template not found")
	}

	if pagerduty.Label != "PagerDuty" {
		t.Errorf("PagerDuty Label = %q, want PagerDuty", pagerduty.Label)
	}
	if !strings.Contains(pagerduty.URLPattern, "pagerduty.com") {
		t.Errorf("PagerDuty URLPattern should contain pagerduty.com, got %q", pagerduty.URLPattern)
	}
	if pagerduty.Method != "POST" {
		t.Errorf("PagerDuty Method = %q, want POST", pagerduty.Method)
	}
	// PagerDuty requires specific Accept header
	if pagerduty.Headers["Accept"] == "" {
		t.Error("PagerDuty should have Accept header")
	}
	// Verify payload contains PagerDuty-specific fields
	if !strings.Contains(pagerduty.PayloadTemplate, "routing_key") {
		t.Error("PagerDuty PayloadTemplate should contain 'routing_key'")
	}
	if !strings.Contains(pagerduty.PayloadTemplate, "event_action") {
		t.Error("PagerDuty PayloadTemplate should contain 'event_action'")
	}
	if !strings.Contains(pagerduty.PayloadTemplate, `"alert_identifier":`) ||
		!strings.Contains(pagerduty.PayloadTemplate, `{{.ID | jsonString}}`) {
		t.Error("PagerDuty PayloadTemplate should contain canonical 'alert_identifier'")
	}
	if strings.Contains(pagerduty.PayloadTemplate, legacyPagerDutyAlertIdentifierField) {
		t.Error("PagerDuty PayloadTemplate should not contain legacy 'alert_id'")
	}
}

func TestGetWebhookTemplates_PushoverSettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var pushover *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "pushover" {
			pushover = &templates[i]
			break
		}
	}

	if pushover == nil {
		t.Fatal("Pushover template not found")
	}

	if pushover.Label != "Pushover" {
		t.Errorf("Pushover Label = %q, want Pushover", pushover.Label)
	}
	if pushover.URLPattern != "https://api.pushover.net/1/messages.json" {
		t.Errorf("Pushover URLPattern = %q, want https://api.pushover.net/1/messages.json", pushover.URLPattern)
	}
	if pushover.Method != "POST" {
		t.Errorf("Pushover Method = %q, want POST", pushover.Method)
	}
	if strings.Contains(pushover.Instructions, "overrides ResourceName") {
		t.Errorf("Pushover Instructions still contain stale ResourceName device claim: %q", pushover.Instructions)
	}
	for _, expected := range []string{
		"device: specific device name (optional, defaults to all devices)",
		"retry: seconds between emergency retries for priority 2 (optional, default 60, min 30)",
		"expire: seconds before emergency retries stop for priority 2 (optional, default 3600, max 10800)",
	} {
		if !strings.Contains(pushover.Instructions, expected) {
			t.Errorf("Pushover Instructions missing %q; got %q", expected, pushover.Instructions)
		}
	}
	for _, field := range []string{
		`{{if .CustomFields.device}}"device": "{{.CustomFields.device | jsonString}}",{{end}}`,
		`{{if .CustomFields.retry}}"retry": "{{.CustomFields.retry | jsonString}}",{{end}}`,
		`{{if .CustomFields.expire}}"expire": "{{.CustomFields.expire | jsonString}}",{{end}}`,
	} {
		if !strings.Contains(pushover.PayloadTemplate, field) {
			t.Errorf("Pushover PayloadTemplate missing %s", field)
		}
	}
	if !strings.Contains(pushover.ResolvedPayloadTemplate, `{{if .CustomFields.device}}"device": "{{.CustomFields.device | jsonString}}",{{end}}`) {
		t.Error("Pushover ResolvedPayloadTemplate missing conditional device field")
	}
}

func TestGetWebhookTemplates_GenericSettings(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	var generic *WebhookTemplate
	for i := range templates {
		if templates[i].Service == "generic" {
			generic = &templates[i]
			break
		}
	}

	if generic == nil {
		t.Fatal("Generic template not found")
	}

	if generic.Label != "Generic" {
		t.Errorf("Generic Label = %q, want Generic", generic.Label)
	}
	if generic.MentionPlaceholder != "" || generic.MentionHelp != "" {
		t.Fatal("Generic template should not carry mention metadata")
	}
	// Generic should have empty URL pattern (user fills it in)
	if generic.URLPattern != "" {
		t.Errorf("Generic URLPattern = %q, want empty", generic.URLPattern)
	}
	if generic.Method != "POST" {
		t.Errorf("Generic Method = %q, want POST", generic.Method)
	}
	for _, field := range []string{
		`"event": "{{.Event | jsonString}}"`,
		`"message_key": "{{.MessageKey | jsonString}}"`,
		`"resource_type": "{{.ResourceType | jsonString}}"`,
		`"node_display_name": "{{.NodeDisplayName | jsonString}}"`,
		`"value_formatted": "{{.ValueFormatted | jsonString}}"`,
		`"threshold_formatted": "{{.ThresholdFormatted | jsonString}}"`,
	} {
		if !strings.Contains(generic.PayloadTemplate, field) {
			t.Errorf("Generic PayloadTemplate missing %s", field)
		}
	}
	if !strings.Contains(generic.ResolvedPayloadTemplate, `"message_key": "{{.MessageKey | jsonString}}"`) {
		t.Error("Generic ResolvedPayloadTemplate missing message_key")
	}
}

func TestGetWebhookTemplates_PayloadTemplatesHaveRequiredFields(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	t.Cleanup(nm.Stop)

	for _, tmpl := range GetWebhookTemplates() {
		t.Run(tmpl.Service, func(t *testing.T) {
			// Check the result, including templates that hide a duplicate node.
			data := WebhookPayloadData{
				AlertCount: 1, ResourceName: "guest102", Node: "host709", Type: "cpu",
				CustomFields: map[string]interface{}{"routing_key": "route", "token": "app", "user": "user"},
			}
			// ntfy uses the Title header for one alert and a heading in
			// the body to identify the first alert in a group.
			if tmpl.Service == "ntfy" {
				data.AlertCount = 2
			}
			render := func(level string) string {
				t.Helper()
				data.Level = level
				body, err := nm.generatePayloadFromTemplateWithService(tmpl.PayloadTemplate, data, tmpl.Service)
				if err != nil {
					t.Fatal(err)
				}
				return strings.ToLower(string(body))
			}

			warning, critical := render("warning"), render("critical")
			if warning == critical {
				t.Error("changing the alert level did not change the payload")
			}
			for _, field := range []string{data.ResourceName, data.Node, data.Type} {
				if !strings.Contains(warning, field) || !strings.Contains(critical, field) {
					t.Errorf("rendered payload missing %q", field)
				}
			}
		})
	}
}

func TestEmailProviderConfig_Fields(t *testing.T) {
	t.Parallel()
	cfg := EmailProviderConfig{
		Provider:      "gmail",
		ReplyTo:       "reply@example.com",
		MaxRetries:    3,
		RetryDelay:    5,
		RateLimit:     60,
		StartTLS:      true,
		SkipTLSVerify: false,
		AuthRequired:  true,
	}

	if cfg.Provider != "gmail" {
		t.Errorf("Provider = %q, want gmail", cfg.Provider)
	}
	if cfg.ReplyTo != "reply@example.com" {
		t.Errorf("ReplyTo = %q, want reply@example.com", cfg.ReplyTo)
	}
	if cfg.MaxRetries != 3 {
		t.Errorf("MaxRetries = %d, want 3", cfg.MaxRetries)
	}
	if cfg.RetryDelay != 5 {
		t.Errorf("RetryDelay = %d, want 5", cfg.RetryDelay)
	}
	if cfg.RateLimit != 60 {
		t.Errorf("RateLimit = %d, want 60", cfg.RateLimit)
	}
	if !cfg.StartTLS {
		t.Error("StartTLS should be true")
	}
	if cfg.SkipTLSVerify {
		t.Error("SkipTLSVerify should be false")
	}
	if !cfg.AuthRequired {
		t.Error("AuthRequired should be true")
	}
}

func TestWebhookTemplate_Fields(t *testing.T) {
	t.Parallel()
	tmpl := WebhookTemplate{
		Service:         "test",
		Label:           "Test",
		Name:            "Test Webhook",
		URLPattern:      "https://example.com/webhook",
		Method:          "POST",
		Headers:         map[string]string{"Content-Type": "application/json"},
		PayloadTemplate: `{"message": "test"}`,
		Instructions:    "Test instructions",
	}

	if tmpl.Service != "test" {
		t.Errorf("Service = %q, want test", tmpl.Service)
	}
	if tmpl.Label != "Test" {
		t.Errorf("Label = %q, want Test", tmpl.Label)
	}
	if tmpl.Name != "Test Webhook" {
		t.Errorf("Name = %q, want Test Webhook", tmpl.Name)
	}
	if tmpl.URLPattern != "https://example.com/webhook" {
		t.Errorf("URLPattern = %q, want https://example.com/webhook", tmpl.URLPattern)
	}
	if tmpl.Method != "POST" {
		t.Errorf("Method = %q, want POST", tmpl.Method)
	}
	if tmpl.Headers["Content-Type"] != "application/json" {
		t.Errorf("Headers[Content-Type] = %q, want application/json", tmpl.Headers["Content-Type"])
	}
	if tmpl.PayloadTemplate != `{"message": "test"}` {
		t.Errorf("PayloadTemplate mismatch")
	}
	if tmpl.Instructions != "Test instructions" {
		t.Errorf("Instructions = %q, want Test instructions", tmpl.Instructions)
	}
}

func TestEmailProvider_Fields(t *testing.T) {
	t.Parallel()
	provider := EmailProvider{
		Name:         "Test Provider",
		SMTPHost:     "smtp.test.com",
		SMTPPort:     587,
		TLS:          false,
		StartTLS:     true,
		AuthRequired: true,
		Instructions: "Test instructions",
	}

	if provider.Name != "Test Provider" {
		t.Errorf("Name = %q, want Test Provider", provider.Name)
	}
	if provider.SMTPHost != "smtp.test.com" {
		t.Errorf("SMTPHost = %q, want smtp.test.com", provider.SMTPHost)
	}
	if provider.SMTPPort != 587 {
		t.Errorf("SMTPPort = %d, want 587", provider.SMTPPort)
	}
	if provider.TLS {
		t.Error("TLS should be false")
	}
	if !provider.StartTLS {
		t.Error("StartTLS should be true")
	}
	if !provider.AuthRequired {
		t.Error("AuthRequired should be true")
	}
}

func TestGetWebhookTemplates_TemplatesAreValid(t *testing.T) {
	t.Parallel()
	templates := GetWebhookTemplates()

	for _, tmpl := range templates {
		t.Run(tmpl.Service, func(t *testing.T) {
			_, err := template.New("test").Funcs(templateFuncMap()).Parse(tmpl.PayloadTemplate)
			if err != nil {
				t.Errorf("Template for service %q is invalid: %v", tmpl.Service, err)
			}
		})
	}
}
