package notifications

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	pkgsecurityutil "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rs/zerolog/log"
)

// createSecureWebhookClient creates an HTTP client with security controls
func (n *NotificationManager) createSecureWebhookClient(timeout time.Duration) *http.Client {
	return n.createSecureWebhookClientWithTLS(timeout, false)
}

// createSecureWebhookClientWithTLS creates a secure HTTP client with optional TLS verification override.
func (n *NotificationManager) createSecureWebhookClientWithTLS(timeout time.Duration, skipTLSVerify bool) *http.Client {
	return n.createSecureWebhookClientWithURLDiagnostics(timeout, skipTLSVerify, RedactWebhookURLForLogs)
}

func (n *NotificationManager) createSecureWebhookClientWithURLDiagnostics(timeout time.Duration, skipTLSVerify bool, diagnosticURL func(string) string) *http.Client {
	// dedicated transport that pins DNS resolution to prevent rebinding
	transport := &http.Transport{
		// Proxy intentionally nil — outbound proxies would bypass DialContext
		// SSRF checks by resolving the target on the proxy side.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// Extract hostname and port
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, FailfWithClass(NotificationFailureConfiguration, "parse webhook address %q: %w", addr, err)
			}

			// Cloud metadata endpoints are refused ahead of the allowlist.
			if pkgsecurityutil.IsCloudMetadataHostname(host) {
				return nil, errCloudMetadataWebhook()
			}

			// Validate IP if it's already an IP
			if ip := net.ParseIP(host); ip != nil {
				if ip.IsUnspecified() {
					return nil, FailfWithClass(NotificationFailureConfiguration, "blocked unspecified IP: %s", ip)
				}
				if pkgsecurityutil.IsCloudMetadataIP(ip) {
					return nil, errCloudMetadataWebhook()
				}
				if isPrivateIP(ip) && !n.isIPInAllowlist(ip) {
					return nil, blockedPrivateWebhookAddress("blocked private IP: %s", ip)
				}
				return pkgsecurityutil.DialPinnedIPs(ctx, network, port, []net.IP{ip}, 10*time.Second)
			}

			// Resolve hostname
			ips, err := n.lookupWebhookHostIPs(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve webhook host %q: %w", host, err)
			}

			// Collect every permitted IP in resolution order
			var permittedIPs []net.IP
			sawMetadata := false
			for _, ip := range ips {
				if pkgsecurityutil.IsCloudMetadataIP(ip) {
					sawMetadata = true
					continue
				}
				if !isPrivateIP(ip) || n.isIPInAllowlist(ip) {
					permittedIPs = append(permittedIPs, ip)
				}
			}

			if len(permittedIPs) == 0 {
				if sawMetadata {
					return nil, errCloudMetadataWebhook()
				}
				return nil, blockedPrivateWebhookAddress("hostname %s resolves to blocked private IPs", host)
			}

			// Log if we filtered some IPs
			if len(ips) > 1 {
				log.Debug().
					Str("host", host).
					Int("resolved", len(ips)).
					Int("permitted", len(permittedIPs)).
					Msg("dns resolution pinned for webhook security")
			}

			return pkgsecurityutil.DialPinnedIPs(ctx, network, port, permittedIPs, 10*time.Second)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if skipTLSVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// SSRF admission is not permission to forward private alert bodies,
			// custom authentication headers or signatures to a different receiver.
			if len(via) == 0 || via[0] == nil || !sameNotificationOrigin(via[0].URL, req.URL) {
				return FailWithClass(NotificationFailureConfiguration, errNotificationRedirectOrigin)
			}
			if req.Method != via[0].Method {
				return FailWithClass(NotificationFailureConfiguration, errNotificationRedirectMethod)
			}
			// Origin refusal takes precedence even when the redirect budget is
			// exhausted: a foreign Location must not enter diagnostics or become
			// an unknown/retryable error instead of a local configuration failure.
			if len(via) >= WebhookMaxRedirects {
				return FailfWithClass(NotificationFailureConfiguration, "stopped after %d redirects", WebhookMaxRedirects)
			}
			// Re-validate strictly on an admitted redirect, including DNS/IP
			// changes. Foreign origins are rejected before resolution or logging.
			return n.validateWebhookURLWithContext(req.Context(), req.URL.String(), diagnosticURL)
		},
	}
}

type webhookRenderMode string

const (
	webhookRenderModeSingle   webhookRenderMode = "single"
	webhookRenderModeGrouped  webhookRenderMode = "grouped"
	webhookRenderModeResolved webhookRenderMode = "resolved"
)

func (n *NotificationManager) prepareWebhookDeliveryContext(webhook WebhookConfig, data WebhookPayloadData) (WebhookConfig, WebhookPayloadData, error) {
	renderedURL, renderErr := renderWebhookURL(webhook.URL, data)
	if renderErr != nil {
		return webhook, data, fmt.Errorf("render webhook URL template: %w", renderErr)
	}
	webhook.URL = renderedURL

	switch webhook.Service {
	case "telegram":
		chatID, chatErr := extractTelegramChatID(renderedURL)
		if chatErr != nil {
			return webhook, data, fmt.Errorf("extract Telegram chat_id: %w", chatErr)
		}
		if chatID != "" {
			data.ChatID = chatID
		}
	case "pagerduty":
		if data.CustomFields == nil {
			data.CustomFields = make(map[string]interface{})
		}
		if routingKey, ok := webhook.Headers["routing_key"]; ok {
			data.CustomFields["routing_key"] = routingKey
		}
	}

	// Without a custom template Pulse renders the service's built-in body, so
	// the template's headers describe that body. The stored headers are only a
	// copy the UI seeded at creation, and an edit can blank or replace them;
	// Telegram then ignores the JSON and answers "message text is empty"
	// (#2540). Test sends always applied these headers, so they passed while
	// every real alert failed.
	if strings.TrimSpace(webhook.Template) == "" {
		if tmpl, ok := builtInWebhookServiceTemplate(webhook.Service); ok {
			webhook = withWebhookTemplateHeaders(webhook, tmpl.Headers)
		}
	}

	return webhook, data, nil
}

// builtInWebhookServiceTemplate returns the template Pulse renders for a
// service without a custom template. Generic webhooks send the fallback
// payload instead, so they have none.
func builtInWebhookServiceTemplate(service string) (WebhookTemplate, bool) {
	if service == "" || service == "generic" {
		return WebhookTemplate{}, false
	}
	for _, tmpl := range GetWebhookTemplates() {
		if tmpl.Service == service {
			return tmpl, true
		}
	}
	return WebhookTemplate{}, false
}

// deleteWebhookHeadersCaseInsensitive removes any case-variant spellings of
// keys so map iteration in executeWebhookRequest cannot race on duplicates.
func deleteWebhookHeadersCaseInsensitive(headers map[string]string, keys ...string) {
	for existing := range headers {
		for _, key := range keys {
			if strings.EqualFold(existing, key) {
				delete(headers, existing)
				break
			}
		}
	}
}

// withWebhookTemplateHeaders returns a copy of webhook whose headers carry the
// template's static headers, replacing stored values under any spelling of the
// same name. Templated values are skipped, as executeWebhookRequest skips them.
func withWebhookTemplateHeaders(webhook WebhookConfig, templateHeaders map[string]string) WebhookConfig {
	webhook = copyWebhookConfig(webhook)
	for key, value := range templateHeaders {
		if strings.Contains(value, "{{") {
			continue
		}
		if webhook.Headers == nil {
			webhook.Headers = make(map[string]string, len(templateHeaders))
		}
		deleteWebhookHeadersCaseInsensitive(webhook.Headers, key)
		webhook.Headers[key] = value
	}
	return webhook
}

func webhookServiceTemplate(webhook WebhookConfig, mode webhookRenderMode) (string, bool) {
	if webhook.Service == "" || webhook.Service == "generic" {
		return "", false
	}

	for _, tmpl := range GetWebhookTemplates() {
		if tmpl.Service != webhook.Service {
			continue
		}
		switch mode {
		case webhookRenderModeResolved:
			if tmpl.ResolvedPayloadTemplate != "" {
				return tmpl.ResolvedPayloadTemplate, true
			}
		default:
			if tmpl.PayloadTemplate != "" {
				return tmpl.PayloadTemplate, true
			}
		}
		break
	}

	return "", false
}

func (n *NotificationManager) renderWebhookPayloadJSON(webhook WebhookConfig, data WebhookPayloadData, mode webhookRenderMode, fallback func() ([]byte, error)) ([]byte, error) {
	jsonData, err := n.renderWebhookPayloadJSONForService(webhook, data, mode, fallback)
	if err != nil {
		return jsonData, err
	}
	switch webhook.Service {
	case "discord":
		// Every Discord send (live, grouped, resolved, enhanced and test) passes
		// here, so this is the one place that keeps the body within Discord's
		// embed limits instead of letting Discord reject the whole alert.
		return fitDiscordPayload(jsonData), nil
	case "pushover":
		// Every Pushover send (live, grouped, resolved, enhanced and test)
		// passes here so Pushover receives a valid Unix timestamp, bounded
		// fields, no blank device, and emergency retry/expire when priority=2.
		return fitPushoverPayload(jsonData), nil
	case "slack":
		// Every Slack send (live, grouped, resolved, enhanced and test) passes
		// here so Block Kit text lengths, block/field/context counts, and
		// non-empty text requirements stay within Slack's documented limits.
		return fitSlackPayload(jsonData), nil
	case "pagerduty":
		// Every PagerDuty send (live, grouped, resolved, enhanced and test)
		// passes here so Events API v2 receives non-empty source/summary within
		// 1,024 chars, deterministic dedup_key <= 255 chars, valid severity,
		// and only valid HTTP(S) client_url/links.
		return fitPagerDutyPayload(jsonData), nil
	case "ntfy":
		// Every templated ntfy send (live, grouped, enhanced and test) passes
		// here so ntfy receives valid UTF-8 within its 4,096-byte message limit
		// and publishes it as a message, not as an attachment or a 400.
		return fitNtfyBody(jsonData), nil
	case "teams":
		// Every Teams MessageCard send passes here so invalid/empty OpenUri
		// targets are stripped, summary is non-empty, and the body fits within
		// Microsoft Teams' 28 KB webhook payload limit.
		return fitTeamsPayload(jsonData), nil
	case "teams-adaptive":
		// Every Teams Adaptive Card / Workflows send passes here so
		// invalid/empty Action.OpenUrl actions are stripped and the card fits
		// within Microsoft Teams' 28 KB webhook payload limit.
		return fitTeamsAdaptivePayload(jsonData), nil
	case "mattermost":
		// Every Mattermost send passes here so post text stays non-empty and
		// within Mattermost's 16,383-rune post ceiling.
		return fitMattermostPayload(jsonData), nil
	case "gotify":
		// Every Gotify send passes here so message is never blank (Gotify binds
		// message as required and rejects empty strings with HTTP 400).
		return fitGotifyPayload(jsonData), nil
	case "connectwise":
		// Every ConnectWise send passes here because ConnectWise refuses a
		// ticket whose summary is longer than 100 characters.
		return fitConnectWisePayload(jsonData), nil
	default:
		return jsonData, nil
	}
}

// renderEscapedCustomTemplate renders a custom template that leaves jsonString
// out, with every value it prints escaped. It returns false when the template
// already produces JSON, or cannot be helped this way: the caller reports why.
func renderEscapedCustomTemplate(source string, data WebhookPayloadData) (payload []byte, valid, escaped bool) {
	tmpl, err := webhookPayloadTemplate(source)
	if err != nil {
		return nil, true, false
	}
	payload, err = executeWebhookTemplate(tmpl, data)
	if err != nil || json.Valid(payload) {
		return nil, true, false
	}
	// A custom template is limited to one render, so parse it again.
	if tmpl, err = parseCustomWebhookTemplate("webhook", source); err != nil {
		return nil, false, false
	}
	for _, defined := range tmpl.Templates() {
		if defined.Tree != nil {
			escapeWebhookTemplateText(defined.Root)
		}
	}
	payload, err = executeWebhookTemplate(tmpl, data)
	var decoded any
	return payload, false, err == nil && json.Unmarshal(payload, &decoded) == nil
}

func (n *NotificationManager) renderWebhookPayloadJSONForService(webhook WebhookConfig, data WebhookPayloadData, mode webhookRenderMode, fallback func() ([]byte, error)) ([]byte, error) {
	if webhook.Template != "" && strings.TrimSpace(webhook.Template) != "" {
		if webhook.Service != "ntfy" {
			// The template puts text into JSON without jsonString, so a line
			// break or quote in a message or name would lose the alert.
			payload, valid, escaped := renderEscapedCustomTemplate(webhook.Template, data)
			if escaped {
				return payload, nil
			}
			if !valid {
				// It may also insert raw JSON, which must stay as it is.
				if text, err := json.Marshal(data.Message); err == nil {
					data.Message = string(text[1 : len(text)-1])
				}
			}
		}
		jsonData, err := n.generatePayloadFromTemplateWithService(webhook.Template, data, webhook.Service)
		if err != nil {
			return nil, fmt.Errorf("generate webhook payload from custom template: %w", err)
		}
		return jsonData, nil
	}

	if templateStr, ok := webhookServiceTemplate(webhook, mode); ok {
		var jsonData []byte
		var err error
		if webhook.Service == "telegram" {
			jsonData, err = n.renderBuiltInTelegram(templateStr, data, mode)
		} else {
			jsonData, err = n.generatePayloadFromTemplateWithService(templateStr, data, webhook.Service)
		}
		if err != nil {
			return nil, fmt.Errorf("generate webhook payload for service %s: %w", webhook.Service, err)
		}
		return jsonData, nil
	}

	return fallback()
}

func withNtfyAlertHeaders(webhook WebhookConfig, alertList []*alerts.Alert) WebhookConfig {
	webhook = copyWebhookConfig(webhook)
	if webhook.Headers == nil {
		webhook.Headers = make(map[string]string)
	}

	level := alerts.AlertLevelInfo
	var primary *alerts.Alert
	for _, alert := range alertList {
		if alert == nil {
			continue
		}
		if primary == nil {
			primary = alert
		}
		alertLevel := alerts.NormalizeAlertLevel(alert.Level)
		if alertLevel == alerts.AlertLevelCritical {
			level = alerts.AlertLevelCritical
			break
		}
		if alertLevel == alerts.AlertLevelWarning {
			level = alerts.AlertLevelWarning
		}
	}

	levelLabel := "INFO"
	priority := "default"
	severityTag := "information_source"
	if level == alerts.AlertLevelCritical {
		levelLabel = "CRITICAL"
		priority = "urgent"
		severityTag = "rotating_light"
	} else if level == alerts.AlertLevelWarning {
		levelLabel = "WARNING"
		priority = "high"
		severityTag = "warning"
	}

	titleSubject := fmt.Sprintf("%d alerts", len(alertList))
	typeTag := "grouped"
	if len(alertList) == 1 && primary != nil {
		titleSubject = alertNameOnNode(primary)
		if primary.Type != "" {
			typeTag = primary.Type
		}
	}

	deleteWebhookHeadersCaseInsensitive(webhook.Headers, "Content-Type", "Title", "Priority", "Tags")
	webhook.Headers["Content-Type"] = "text/plain"
	webhook.Headers["Title"] = webhookHeaderValue(fmt.Sprintf("%s%s: %s", reasonPrefix(groupReason(alertList)), levelLabel, titleSubject))
	webhook.Headers["Priority"] = priority
	webhook.Headers["Tags"] = fmt.Sprintf("%s,pulse,%s", severityTag, typeTag)
	return webhook
}

// Queue ownership and isolation belong to an attempt, never to saved settings.
type webhookDelivery struct {
	*NotificationManager
	queued         bool
	isolating      bool
	retryAttempts  int
	ntfySequenceID string
}

func groupedWebhookAlertLine(alert *alerts.Alert, withReason bool) string {
	label := alertNameOnNode(alert)
	if withReason {
		label = labelledName(label, alert)
	}
	if alert.Message != "" {
		return fmt.Sprintf("• %s: %s", label, alert.Message)
	}
	return fmt.Sprintf("• %s: %s", label, alertTypeDisplay(alert.Type))
}

// defaultFiringWebhookPayload is the JSON a firing sends when the webhook has
// neither its own template nor a built-in service format. Test sends it too.
func defaultFiringWebhookPayload(publicURL string, alertList []*alerts.Alert) ([]byte, error) {
	payload := map[string]interface{}{
		"event":     string(eventAlert),
		"reason":    groupReason(alertList),
		"alerts":    alertList,
		"count":     len(alertList),
		"timestamp": time.Now().Unix(),
		"source":    "pulse-monitoring",
		"grouped":   true,
	}
	if link := alertsPageURL(publicURL, alertList, false); link != "" {
		payload["alertUrl"] = link
	}
	return json.Marshal(payload)
}

func (n webhookDelivery) sendGroupedWebhook(webhook WebhookConfig, alertList []*alerts.Alert) error {
	alertList = compactAlerts(alertList)
	if len(alertList) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
	}

	groupLevel := string(worstFirst(alertList)[0].Level)
	if !firstAlertNamesIncident(webhook) {
		alertList = worstFirst(alertList)
	}

	// Create a shallow copy of the primary alert to avoid mutating the original memory
	// when we modify the message for grouped summaries.
	originalPrimary := alertList[0]
	alertCopy := *originalPrimary
	primaryAlert := &alertCopy
	usesRenderedAlert := strings.TrimSpace(webhook.Template) != "" || (webhook.Service != "" && webhook.Service != "generic")
	builtIn := strings.TrimSpace(webhook.Template) == "" // a user's own template keeps its message as it was
	reason := groupReason(alertList)
	if own := alertReason(primaryAlert); usesRenderedAlert && builtIn && own != reason {
		// The heading speaks for the group, so its first alert needs its own label.
		primaryAlert.Message = reasonPrefix(own) + primaryAlert.Message
	}
	primaryMessage := primaryAlert.Message
	var otherAlerts []string
	if usesRenderedAlert && len(alertList) > 1 {
		otherAlerts = make([]string, 0, len(alertList)-1)
		for _, a := range alertList[1:] {
			otherAlerts = append(otherAlerts, groupedWebhookAlertLine(a, builtIn))
		}
		if len(otherAlerts) > 0 {
			if webhook.Service == "discord" {
				primaryAlert.Message = discordGroupedMessage(primaryAlert.Message, len(alertList), otherAlerts)
			} else if strings.TrimSpace(webhook.Template) != "" {
				primaryAlert.Message = fmt.Sprintf("%s\n\n%s:\n%s", primaryAlert.Message, moreAlerts(len(otherAlerts)), strings.Join(otherAlerts, "\n"))
			} else if webhook.Service == "slack" {
				primaryAlert.Message = slackGroupedMessage(primaryAlert.Message, len(alertList), otherAlerts)
			} else if webhook.Service == "pagerduty" {
				primaryAlert.Message = pagerDutyGroupedSummary(primaryAlert.Message, len(alertList), otherAlerts)
			} else if webhook.Service == "teams" || webhook.Service == "teams-adaptive" {
				primaryAlert.Message = teamsGroupedMessage(primaryAlert.Message, len(alertList), otherAlerts)
			} else if webhook.Service == "gotify" {
				primaryAlert.Message = fmt.Sprintf("%s\n\n%s:\n\n%s", primaryAlert.Message, moreAlerts(len(otherAlerts)), strings.Join(otherAlerts, "\n\n"))
			} else if webhook.Service == "mattermost" {
				primaryAlert.Message = mattermostGroupedMessage(primaryAlert.Message, len(alertList), otherAlerts)
			} else {
				primaryAlert.Message = fmt.Sprintf("%s\n\n%s:\n%s", primaryAlert.Message, moreAlerts(len(otherAlerts)), strings.Join(otherAlerts, "\n"))
			}
		}
	}

	// Prepare template data only after enriching the primary alert. Preparing it
	// first captured the original message and silently omitted grouped alerts
	// from built-in service payloads.
	customFields := convertWebhookCustomFields(webhook.CustomFields)
	data := n.prepareWebhookData(primaryAlert, customFields)
	if webhook.Service == "pushover" && strings.TrimSpace(webhook.Template) == "" && len(otherAlerts) > 0 {
		detailsLen := pushoverBuiltInFiringDetailsLen(data)
		data.Message = pushoverGroupedMessage(primaryMessage, len(alertList), otherAlerts, pushoverMessageLimit-detailsLen)
	}
	data.Level = groupLevel
	data.Reason = reason
	data.AlertCount = len(alertList)
	data.Alerts = alertList
	publicURL := n.GetPublicURL()
	data.AlertURL = firstNonEmpty(alertsPageURL(publicURL, alertList, false), data.Instance)
	data.Mention = webhook.Mention
	if webhook.Service == "ntfy" {
		webhook = withNtfyAlertHeaders(webhook, alertList)
	}

	var err error
	webhook, data, err = n.prepareWebhookDeliveryContext(webhook, data)
	if err != nil {
		return fmt.Errorf("prepare grouped webhook context: %w", err)
	}
	if webhook.Service == "ntfy" && strings.TrimSpace(webhook.Template) == "" {
		// Size the message so the whole built-in body stays within ntfy's
		// 4,096-byte message limit, keeping the details block and Pulse link.
		data.Message = n.ntfyBuiltInFiringMessage(webhook, data, primaryMessage, len(alertList), otherAlerts)
	}

	jsonData, err := n.renderWebhookPayloadJSON(webhook, data, webhookRenderModeGrouped, func() ([]byte, error) {
		return defaultFiringWebhookPayload(publicURL, alertList)
	})
	if err != nil {
		return fmt.Errorf("render grouped webhook payload: %w", err)
	}

	// Send using same request logic
	return n.sendWebhookRequest(webhook, jsonData, "grouped", webhookEventID(data.ID, data.Event))
}

func (n webhookDelivery) sendResolvedWebhook(webhook WebhookConfig, alertList []*alerts.Alert, resolvedAt time.Time) error {
	if len(alertList) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
	}

	if !webhook.Enabled {
		return FailfWithClass(NotificationFailureConfiguration, "webhook is disabled")
	}

	if resolvedAt.IsZero() {
		resolvedAt = time.Now()
	}
	if !firstAlertNamesIncident(webhook) {
		alertList = worstFirst(alertList)
	}

	// Use the first non-nil alert for template data (most common case is single-alert recovery)
	var alert *alerts.Alert
	for _, a := range alertList {
		if a != nil {
			alert = a
			break
		}
	}
	if alert == nil {
		return FailfWithClass(NotificationFailureConfiguration, "all alerts in resolved list are nil")
	}

	// Prepare template data using the same pipeline as the firing path
	customFields := convertWebhookCustomFields(webhook.CustomFields)
	pulseBase := n.GetPublicURL()
	data := n.prepareWebhookDataAtPublicURL(alert, customFields, pulseBase)

	// Carry the configured mention into the resolved payload too, matching the
	// firing/grouped paths so a configured @everyone/@channel is not dropped on
	// resolved notifications (#1118).
	data.Mention = webhook.Mention

	// Override fields for resolved context
	data.Event = "resolved"
	data.Reason = ""
	data.ResolvedAt = resolvedAt.Format(time.RFC3339)
	data.ResolvedAtISO = resolvedAt.Format(time.RFC3339)
	data.Duration = formatWebhookDuration(resolvedAt.Sub(alert.StartTime))
	data.Message, data.MessageNamesResource = resolvedAlertMessage(alert)
	data.MessageShowsReading = false
	data.NotRecovered = resolvedAlertsIncludeNotRecovered(alertList)
	data.AlertCount = len(alertList)
	data.Alerts = alertList
	pulseAlertURL := alertsPageURL(pulseBase, alertList, true)
	data.AlertURL = firstNonEmpty(pulseAlertURL, data.Instance)

	// ntfy needs a plain-text body and headers, not JSON. Its URL can be a
	// template too, so the recovery follows the alert to the same topic.
	if webhook.Service == "ntfy" {
		renderedURL, err := renderWebhookURL(webhook.URL, data)
		if err != nil {
			return fmt.Errorf("render webhook URL template: %w", err)
		}
		webhook.URL = renderedURL
		return n.sendResolvedWebhookNtfy(webhook, alertList, resolvedAt)
	}

	if len(alertList) > 1 {
		data.MessageNamesResource = false
		names := make([]string, 0, len(alertList))
		for _, a := range alertList {
			if a != nil {
				names = append(names, resolvedAlertListEntry(a))
			}
		}
		builtIn := strings.TrimSpace(webhook.Template) == ""
		verb := resolvedGroupVerb(alertList)
		switch {
		case builtIn && webhook.Service == "discord":
			data.Message = discordGroupedResolvedMessage(verb, len(alertList), names)
		case builtIn && webhook.Service == "pushover":
			detailsLen := pushoverBuiltInResolvedDetailsLen(data)
			data.Message = pushoverGroupedResolvedMessage(verb, len(alertList), names, pushoverMessageLimit-detailsLen)
		case builtIn && webhook.Service == "slack":
			data.Message = slackGroupedResolvedMessage(verb, len(alertList), names)
		case builtIn && (webhook.Service == "teams" || webhook.Service == "teams-adaptive"):
			data.Message = teamsGroupedResolvedMessage(verb, len(alertList), names)
		case builtIn && webhook.Service == "mattermost":
			data.Message = mattermostGroupedResolvedMessage(verb, len(alertList), names)
		default:
			data.Message = fmt.Sprintf("%d alerts %s: %s", len(alertList), verb, strings.Join(names, "; "))
		}
	}

	var err error
	webhook, data, err = n.prepareWebhookDeliveryContext(webhook, data)
	if err != nil {
		return fmt.Errorf("prepare resolved webhook context: %w", err)
	}
	if usesBuiltInTelegramBody(webhook) {
		// Link only to the Pulse base, never a monitored instance. Keep
		// the existing template data for recipient selection and custom bodies.
		data.AlertURL = ""
		base, parseErr := url.Parse(pulseBase)
		if parseErr == nil && (base.Scheme == "http" || base.Scheme == "https") && base.Hostname() != "" &&
			base.User == nil && base.RawQuery == "" && !base.ForceQuery && !strings.Contains(pulseBase, "#") {
			data.AlertURL = pulseAlertURL
		}
	}

	jsonData, err := n.renderWebhookPayloadJSON(webhook, data, webhookRenderModeResolved, func() ([]byte, error) {
		payload := map[string]interface{}{
			"event":         string(eventResolved),
			"alerts":        alertList,
			"count":         len(alertList),
			"resolvedAt":    resolvedAt.Unix(),
			"resolvedAtIso": resolvedAt.Format(time.RFC3339),
			"source":        "pulse-monitoring",
		}

		if pulseBase != "" {
			payload["dashboard"] = pulseBase
		}

		if len(alertList) == 1 {
			payload["alertIdentifier"] = alert.ID
		}
		if pulseAlertURL != "" {
			payload["alertUrl"] = pulseAlertURL
		}
		return json.Marshal(payload)
	})
	if err != nil {
		return fmt.Errorf("render resolved webhook payload: %w", err)
	}

	return n.sendWebhookRequest(webhook, jsonData, "resolved", webhookEventID(data.ID, data.Event))
}

// sendResolvedWebhookNtfy sends a resolved webhook formatted for ntfy (plain text + headers)
func (n webhookDelivery) sendResolvedWebhookNtfy(webhook WebhookConfig, alertList []*alerts.Alert, resolvedAt time.Time) error {
	// Build plain-text body and title. A single alert that moved rather than
	// recovered says so in both, and no batch holding such a close carries
	// the green check.
	var body strings.Builder
	title := "RESOLVED"
	tags := "white_check_mark,pulse,resolved"
	if resolvedAlertsIncludeNotRecovered(alertList) {
		tags = "arrow_right,pulse,resolved"
	}
	if len(alertList) == 1 && alertList[0] != nil {
		a := alertList[0]
		title = fmt.Sprintf("RESOLVED: %s", a.ResourceName)
		if summary := resolvedAlertNotRecoveredSummary(a); summary != "" {
			title = fmt.Sprintf("%s: %s", strings.ToUpper(resolvedAlertVerb(a)), a.ResourceName)
			body.WriteString(summary)
		} else {
			message, _ := resolvedAlertMessage(a)
			body.WriteString("Resolved: " + message)
		}
	} else {
		verb := resolvedGroupVerb(alertList)
		title = fmt.Sprintf("%s: %d alerts", strings.ToUpper(verb), len(alertList))
		entries := make([]string, 0, len(alertList))
		for _, a := range alertList {
			if a != nil {
				entries = append(entries, resolvedAlertListEntry(a))
			}
		}
		header := fmt.Sprintf("%d alerts %s at %s:\n", len(alertList), verb, resolvedAt.Format(time.RFC822))
		body.WriteString(ntfyResolvedList(header, entries, ntfyMessageByteLimit))
	}

	// Fit before signing so the signature covers the exact bytes ntfy receives.
	payload := fitNtfyBody([]byte(body.String()))

	reqWebhook := copyWebhookConfig(webhook)
	reqWebhook.Service = "ntfy"
	headers := map[string]string{
		"Title":    webhookHeaderValue(title),
		"Priority": "default",
		"Tags":     tags,
	}
	for key, value := range webhook.Headers {
		if !strings.Contains(value, "{{") {
			deleteWebhookHeadersCaseInsensitive(headers, key)
			headers[key] = value
		}
	}
	reqWebhook.Headers = headers

	eventID := ""
	for _, alert := range alertList {
		if alert != nil {
			eventID = webhookEventID(alert.ID, "resolved")
			break
		}
	}

	return n.sendWebhookRequest(reqWebhook, payload, "resolved", eventID)
}

// localWebhookRateLimitError builds a NotificationFailureRateLimited error
// carrying a RetryAfter delay past the local rate-limit window reset so the
// notification queue waits for the window to clear instead of retrying inside
// the same exhausted window.
func localWebhookRateLimitError(webhookName string, retryAt time.Time) error {
	retryAfter := time.Until(retryAt).Truncate(time.Second) + 2*time.Second
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	if retryAfter > maxNotificationRetryAfter {
		retryAfter = maxNotificationRetryAfter
	}
	return FailfWithClassAndRetryAfter(NotificationFailureRateLimited, retryAfter, "rate limit exceeded for webhook %s", webhookName)
}

// checkWebhookRateLimit checks if a webhook can be sent based on rate limits
func (n *NotificationManager) checkWebhookRateLimit(webhookURL string) bool {
	return n.takeWebhookRateSlot(webhookURL).IsZero()
}

func (n *NotificationManager) takeWebhookRateSlot(webhookURL string) time.Time {
	return webhookDelivery{NotificationManager: n}.takeSlot(webhookURL)
}

func (n webhookDelivery) reserveSend(webhook WebhookConfig) error {
	retryAt := n.takeSlot(webhook.URL)
	if retryAt.IsZero() {
		return nil
	}
	// Queued deliveries have a durable row to defer until the local minute
	// window resets, so waiting for a slot never spends attempts or records
	// false rate-limit failures. Direct sends still return the typed error.
	if n.queued {
		return &webhookRateHold{retryAt: retryAt}
	}
	log.Warn().
		Str("webhook", webhook.Name).
		Str("url", RedactWebhookURLForLogs(webhook.URL)).
		Msg("Webhook request dropped due to rate limiting")
	return localWebhookRateLimitError(webhook.Name, retryAt)
}

// takeSlot returns the window reset time, or zero if a slot was consumed.
func (n webhookDelivery) takeSlot(webhookURL string) time.Time {
	// Leave the last send in this window available for an unrelated alert
	// or recovery. Every request still counts toward the same per-URL cap.
	maxSends := WebhookRateLimitMax
	if n.isolating {
		maxSends--
	}
	now := time.Now()
	n.webhookRateMu.Lock()
	cleaned, remaining := n.cleanupWebhookRateLimitsLocked(now)
	limit, exists := n.webhookRateLimits[webhookURL]

	var resetAt time.Time
	var exceededCount int
	switch {
	case !exists:
		// First time sending to this webhook
		n.webhookRateLimits[webhookURL] = &webhookRateLimit{
			lastSent:  now,
			sentCount: 1,
		}
	case now.Sub(limit.lastSent) > WebhookRateLimitWindow:
		// Window expired, reset counter
		limit.lastSent = now
		limit.sentCount = 1
	case limit.sentCount >= maxSends:
		exceededCount = limit.sentCount
		resetAt = limit.lastSent.Add(WebhookRateLimitWindow)
	default:
		// Increment counter and allow
		limit.sentCount++
	}
	n.webhookRateMu.Unlock()

	if cleaned > 0 {
		log.Debug().
			Int("cleaned", cleaned).
			Int("remaining", remaining).
			Msg("Cleaned up stale webhook rate limit entries")
	}
	if !resetAt.IsZero() {
		log.Warn().
			Str("webhookURL", RedactWebhookURLForLogs(webhookURL)).
			Int("sentCount", exceededCount).
			Dur("window", WebhookRateLimitWindow).
			Msg("webhook rate limit exceeded")
	}
	return resetAt
}

func (n *NotificationManager) cleanupWebhookRateLimitsLocked(now time.Time) (int, int) {
	if now.Sub(n.webhookRateCleanup) < WebhookRateLimitWindow {
		return 0, 0
	}

	cutoff := now.Add(-WebhookRateLimitWindow)
	cleaned := 0
	for webhookURL, limit := range n.webhookRateLimits {
		if limit.lastSent.Before(cutoff) {
			delete(n.webhookRateLimits, webhookURL)
			cleaned++
		}
	}
	n.webhookRateCleanup = now
	return cleaned, len(n.webhookRateLimits)
}

var discordExecutePath = regexp.MustCompile(`^/api/(v[0-9]+/)?webhooks/[0-9]+/[^/]+/?$`)

// Discord can return 204 for a message it never saved. Ask for the posted
// message on native webhook calls, keeping any explicit wait setting and
// preserving the original query bytes for thread selection.
func requestDiscordConfirmation(target *url.URL) {
	host := strings.ToLower(target.Hostname())
	if host != "discord.com" && host != "discordapp.com" {
		return
	}
	if !discordExecutePath.MatchString(target.Path) || target.Query().Has("wait") {
		return
	}
	if target.RawQuery != "" {
		target.RawQuery += "&"
	}
	target.RawQuery += "wait=true"
}

func normalizeWebhookRequestURL(webhook WebhookConfig) string {
	// For Telegram webhooks, strip chat_id from URL if present.
	// The chat_id belongs in the payload, not in the request URL.
	if webhook.Service == "telegram" && strings.Contains(webhook.URL, "chat_id=") {
		if u, err := url.Parse(webhook.URL); err == nil {
			q := u.Query()
			q.Del("chat_id")
			u.RawQuery = q.Encode()
			return u.String()
		}
	}
	return webhook.URL
}

// An explicit sequence belongs to the user. ntfy also accepts the sequence
// in the URL path, which takes precedence over headers and query parameters.
func setNtfySequenceID(req *http.Request, id string) {
	if id == "" {
		return
	}
	for _, key := range []string{"X-Sequence-ID", "Sequence-ID", "SID"} {
		if req.Header.Get(key) != "" {
			return
		}
	}
	for key := range req.URL.Query() {
		switch strings.ToLower(key) {
		case "x-sequence-id", "sequence-id", "sid":
			return
		}
	}
	req.Header.Set("X-Sequence-ID", id)
}

func (n *NotificationManager) executeWebhookRequest(webhook WebhookConfig, payload []byte, opts webhookRequestOptions) (*webhookHTTPResult, error) {
	if opts.validateURL {
		if err := n.ValidateWebhookURL(webhook.URL); err != nil {
			return nil, fmt.Errorf("webhook URL validation failed: %w", err)
		}
	}

	method := webhook.Method
	if method == "" {
		method = "POST"
	}

	targetURL, err := securityutil.NormalizeAbsoluteHTTPURL(normalizeWebhookRequestURL(webhook))
	if err != nil {
		return nil, FailfWithClass(NotificationFailureConfiguration, "failed to normalize webhook request URL: %w", err)
	}
	if webhook.Service == "discord" && method == http.MethodPost {
		requestDiscordConfirmation(targetURL)
	}

	req, err := securityutil.NewValidatedRequestWithContext(context.Background(), method, targetURL, bytes.NewBuffer(payload))
	if err != nil {
		return nil, FailfWithClass(NotificationFailureConfiguration, "failed to create webhook request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", opts.userAgent)
	if webhook.Service == "ntfy" {
		req.Header.Set("Content-Type", "text/plain")
	}

	for key, value := range webhook.Headers {
		if strings.Contains(value, "{{") {
			continue
		}
		req.Header.Set(key, value)
	}

	if webhook.Service == "ntfy" {
		setNtfySequenceID(req, opts.ntfySequenceID)
	}
	setWebhookIntegrityHeaders(req, webhook.SigningSecret, opts.eventID, payload)

	client := n.webhookClient
	if client == nil || (opts.timeout > 0 && opts.timeout != WebhookTimeout) {
		client = n.createSecureWebhookClient(opts.timeout)
		// Release only the request-owned transport; ordinary sends reuse n.webhookClient.
		defer client.CloseIdleConnections()
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send webhook: %w", redactWebhookTransportError(err))
	}
	defer resp.Body.Close()

	result, err := readWebhookResponse(resp, webhook.Service)
	if result.responseLimitReached {
		log.Warn().
			Str("webhook", webhook.Name).
			Int64("responseBytes", result.responseBytes).
			Int("maxSize", WebhookMaxResponseSize).
			Msg("webhook response read limit reached; body withheld")
	}

	if opts.responseLogging || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Debug().
			Str("webhook", webhook.Name).
			Int("status", resp.StatusCode).
			Int64("responseBytes", result.responseBytes).
			Bool("responseLimitReached", result.responseLimitReached).
			Bool("responseIncomplete", result.responseIncomplete).
			Msg("webhook response")
	}
	return result, err
}

func (n webhookDelivery) sendWebhookRequest(webhook WebhookConfig, jsonData []byte, alertType string, eventID string) error {
	// Re-validate webhook URL to prevent DNS rebinding attacks
	if err := n.ValidateWebhookURL(webhook.URL); err != nil {
		log.Error().
			Err(err).
			Str("webhook", webhook.Name).
			Str("url", RedactWebhookURLForLogs(webhook.URL)).
			Msg("webhook URL validation failed at send time - possible DNS rebinding")
		err = fmt.Errorf("webhook URL validation failed: %w", err)
		n.recordAttempt(webhook, eventID, len(jsonData), nil, err)
		return err
	}

	if err := n.reserveSend(webhook); err != nil {
		return err
	}

	result, err := n.executeWebhookRequest(webhook, jsonData, webhookRequestOptions{
		ntfySequenceID:  n.ntfySequenceID,
		eventID:         eventID,
		timeout:         WebhookTimeout,
		userAgent:       "Pulse-Monitoring/2.0",
		responseLogging: false,
		validateURL:     false,
	})
	n.recordAttempt(webhook, eventID, len(jsonData), result, err)
	if err != nil {
		log.Error().
			Err(err).
			Str("webhook", webhook.Name).
			Str("type", alertType).
			Msg("failed to send webhook")
		return err
	}

	log.Info().
		Str("webhook", webhook.Name).
		Str("service", webhook.Service).
		Str("type", alertType).
		Int("status", result.statusCode).
		Int("payloadSize", len(jsonData)).
		Msg("webhook notification sent successfully")

	if result.responseBytes > 0 {
		log.Debug().
			Str("webhook", webhook.Name).
			Int64("responseBytes", result.responseBytes).
			Bool("responseLimitReached", result.responseLimitReached).
			Msg("webhook response body withheld")
	}
	return nil
}

func convertWebhookCustomFields(fields map[string]string) map[string]interface{} {
	if len(fields) == 0 {
		return nil
	}

	converted := make(map[string]interface{}, len(fields))
	for key, value := range fields {
		converted[key] = value
	}
	return converted
}

// setWebhookIntegrityHeaders applies the shared delivery contract after all
// custom headers. Both JSON webhooks and ntfy's plain-text recovery sign the
// actual wire payload, without changing empty-secret (unsigned) behavior.
func setWebhookIntegrityHeaders(req *http.Request, secret, eventID string, payload []byte) {
	if eventID != "" {
		req.Header.Set("X-Pulse-Event-ID", webhookHeaderValue(eventID))
	}
	if secret = strings.TrimSpace(secret); secret != "" {
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("X-Pulse-Timestamp", timestamp)
		req.Header.Set("X-Pulse-Signature", "v1="+signWebhookPayload(secret, timestamp, payload))
	}
}

// maxWebhookHeaderValueBytes caps alert-derived header values so an oversized
// agent-reported identifier cannot exceed HTTP receiver header line limits.
const maxWebhookHeaderValueBytes = 2048

// webhookHeaderValue makes a value built from alert data safe to send as a
// request header. Alert IDs and resource names carry identifiers reported by
// agents and monitored systems, and net/http refuses a whole request when a
// header value holds a control byte other than tab, so one such alert would
// dead-letter every alert grouped with it. Those bytes are percent-encoded,
// which stays stable across retries, and oversized values are deterministically
// shortened with a SHA-256 suffix.
func webhookHeaderValue(value string) string {
	var safe strings.Builder
	for i := 0; i < len(value); i++ {
		if c := value[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			fmt.Fprintf(&safe, "%%%02X", c)
		} else {
			safe.WriteByte(c)
		}
	}
	encoded := safe.String()
	if len(encoded) <= maxWebhookHeaderValueBytes {
		return encoded
	}
	sum := sha256.Sum256([]byte(encoded))
	suffix := ":" + hex.EncodeToString(sum[:8])
	prefixLen := maxWebhookHeaderValueBytes - len(suffix)
	return strings.ToValidUTF8(encoded[:prefixLen], "") + suffix
}

// signWebhookPayload computes the hex HMAC-SHA256 of "timestamp.body" with
// the webhook's signing secret. Binding the timestamp into the MAC lets
// receivers reject replayed deliveries.
func signWebhookPayload(secret, timestamp string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// webhookEventID builds the legacy correlation header, stable across retries.
// It omits occurrence start, severity and grouped membership, so it is not a
// unique incident/delivery identity or a sufficient durable deduplication key.
func webhookEventID(alertID, event string) string {
	if alertID == "" {
		return ""
	}
	if event == "" {
		event = "alert"
	}
	return alertID + ":" + event
}

// prepareWebhookData prepares data for template rendering
func (n *NotificationManager) prepareWebhookData(alert *alerts.Alert, customFields map[string]interface{}) WebhookPayloadData {
	return n.prepareWebhookDataAtPublicURL(alert, customFields, n.GetPublicURL())
}

func (n *NotificationManager) prepareWebhookDataAtPublicURL(alert *alerts.Alert, customFields map[string]interface{}, publicURL string) WebhookPayloadData {
	duration := time.Since(alert.StartTime)

	// The links in a message lead to Pulse itself, so they need its own public
	// URL. An alert's instance is text from the monitored system.
	instance := ""
	if publicURL != "" {
		// Remove trailing slash from publicURL if present
		instance = strings.TrimRight(publicURL, "/")
	}

	resourceType := ""
	messageKey := strings.TrimSpace(alert.Type)
	if alert.Metadata != nil {
		if rt, ok := alert.Metadata["resourceType"].(string); ok {
			resourceType = rt
		}
		if kind, ok := alert.Metadata["canonicalAlertKind"].(string); ok && strings.TrimSpace(kind) != "" {
			messageKey = strings.TrimSpace(kind)
			if alertType := strings.TrimSpace(alert.Type); alertType != "" {
				messageKey += "." + alertType
			}
		}
	}

	var metadataCopy map[string]interface{}
	if alert.Metadata != nil {
		metadataCopy = make(map[string]interface{}, len(alert.Metadata))
		for k, v := range alert.Metadata {
			metadataCopy[k] = v
		}
	}

	var ackTime string
	if alert.AckTime != nil {
		ackTime = alert.AckTime.Format(time.RFC3339)
	}

	// Round Value and Threshold to 1 decimal place for cleaner webhook payloads
	roundedValue := math.Round(alert.Value*10) / 10
	roundedThreshold := math.Round(alert.Threshold*10) / 10

	valueFormatted, thresholdFormatted := alertReading(alert)
	hasReading := showsReading(alert)

	tenantID, tenantName := n.TenantIdentity()

	return WebhookPayloadData{
		ID:                 alert.ID,
		MessageKey:         messageKey,
		Level:              string(alert.Level),
		Type:               alert.Type,
		ResourceName:       alert.ResourceName,
		ResourceID:         alert.ResourceID,
		Node:               alert.Node,
		NodeDisplayName:    alertNodeDisplay(alert),
		Instance:           instance,
		AlertURL:           firstNonEmpty(alertLinkURL(publicURL, alert), instance),
		Message:            alert.Message,
		Value:              roundedValue,
		Threshold:          roundedThreshold,
		ValueFormatted:     valueFormatted,
		ThresholdFormatted: thresholdFormatted,
		HasReading:         hasReading,
		StartTime:          alert.StartTime.Format(time.RFC3339),
		Duration:           formatWebhookDuration(duration),
		Timestamp:          time.Now().Format(time.RFC3339),
		ResourceType:       resourceType,
		Acknowledged:       alert.Acknowledged,
		AckTime:            ackTime,
		AckUser:            alert.AckUser,
		Event:              "alert",
		Reason:             alertReason(alert),
		TenantID:           tenantID,
		TenantName:         tenantName,
		Metadata:           metadataCopy,
		CustomFields:       customFields,
		AlertCount:         1,

		MessageShowsReading: hasReading && alert.DefaultMetricReading(false) != "",
	}
}

func templateFuncMap() template.FuncMap {
	return template.FuncMap{
		"alertType":      alertTypeDisplay,
		"reasonPrefix":   reasonPrefix,
		"reasonSentence": reasonSentence,
		"title": func(s string) string {
			if s == "" {
				return s
			}
			return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
		},
		"jsonString": func(v interface{}) string {
			encoded, err := json.Marshal(v)
			if err != nil {
				return ""
			}
			if len(encoded) >= 2 && encoded[0] == '"' && encoded[len(encoded)-1] == '"' {
				return string(encoded[1 : len(encoded)-1])
			}
			return string(encoded)
		},
		"slackText":    slackText,
		"slackMention": slackMention,
		"chatText":     chatText,
		"tableText":    tableText,
		"upper":        strings.ToUpper,
		"lower":        strings.ToLower,
		"printf":       fmt.Sprintf,
		"urlquery":     template.URLQueryEscaper,
		"urlencode":    template.URLQueryEscaper,
		"urlpath":      url.PathEscape,
		"pathescape": func(s string) string {
			return url.PathEscape(s)
		},
	}
}

// generatePayloadFromTemplateWithService renders the payload using Go templates with service-specific handling
func (n *NotificationManager) generatePayloadFromTemplateWithService(templateStr string, data WebhookPayloadData, service string) ([]byte, error) {
	tmpl, err := webhookPayloadTemplate(templateStr)
	if err != nil {
		return nil, failNotificationConfiguration("invalid template", err)
	}

	payload, err := executeWebhookTemplate(tmpl, data)
	if err != nil {
		return nil, failNotificationConfiguration("template execution failed", err)
	}

	// Skip JSON validation for services that use plain text payloads
	if service == "ntfy" {
		// ntfy uses plain text, not JSON
		return payload, nil
	}

	// Validate that the generated payload is valid JSON for other services
	var jsonCheck interface{}
	if err := json.Unmarshal(payload, &jsonCheck); err != nil {
		log.Error().
			Int("payloadBytes", len(payload)).
			Msg("generated webhook payload is invalid JSON")
		return nil, failNotificationConfiguration("template produced invalid JSON", err)
	}

	return payload, nil
}

// renderWebhookURL applies template rendering to webhook URLs and ensures the result is a valid URL
func renderWebhookURL(urlTemplate string, data WebhookPayloadData) (string, error) {
	trimmed := strings.TrimSpace(urlTemplate)
	if trimmed == "" {
		return "", FailfWithClass(NotificationFailureConfiguration, "webhook URL cannot be empty")
	}

	if !strings.Contains(trimmed, "{{") {
		return trimmed, nil
	}

	tmpl, err := parseCustomWebhookTemplate("webhook_url", trimmed)
	if err != nil {
		return "", FailfWithClass(NotificationFailureConfiguration, "invalid webhook URL template: %w", err)
	}

	output, err := executeWebhookTemplate(tmpl, data)
	if err != nil {
		return "", FailfWithClass(NotificationFailureConfiguration, "webhook URL template execution failed: %w", err)
	}

	// A grouped message has several lines, which a URL cannot hold.
	rendered := encodeWebhookURLText(strings.ReplaceAll(strings.TrimSpace(string(output)), "\n", `\n`))
	if rendered == "" {
		return "", FailfWithClass(NotificationFailureConfiguration, "webhook URL template produced empty URL")
	}

	parsed, err := url.Parse(rendered)
	if err != nil {
		return "", FailfWithClass(NotificationFailureConfiguration, "webhook URL template produced invalid URL: %w", pkgsecurityutil.WebhookURLParseReason(err))
	}

	if parsed.Scheme == "" || parsed.Host == "" {
		return "", FailfWithClass(NotificationFailureConfiguration, "webhook URL template produced invalid URL: missing scheme or host")
	}

	return parsed.String(), nil
}

// encodeWebhookURLText percent-encodes what a URL cannot hold: spaces, control
// characters, quotes, angle brackets, other scripts and a % that starts no
// escape. A receiver refuses a request line with a space in it.
func encodeWebhookURLText(raw string) string {
	isHex := func(c byte) bool {
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"<>`, c) >= 0 ||
			c == '%' && !(i+2 < len(raw) && isHex(raw[i+1]) && isHex(raw[i+2])) {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// formatWebhookDuration formats a duration in a human-readable way
func formatWebhookDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	} else if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	} else if d < 24*time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	} else {
		days := int(d.Hours()) / 24
		hours := int(d.Hours()) % 24
		return fmt.Sprintf("%dd %dh", days, hours)
	}
}

// extractTelegramChatID extracts and validates the chat_id from a Telegram webhook URL
func extractTelegramChatID(webhookURL string) (string, error) {
	if !strings.Contains(webhookURL, "chat_id=") {
		return "", FailfWithClass(NotificationFailureConfiguration, "telegram webhook URL missing chat_id parameter")
	}

	u, err := url.Parse(webhookURL)
	if err != nil {
		return "", FailfWithClass(NotificationFailureConfiguration, "invalid URL format: %w", err)
	}

	chatID := u.Query().Get("chat_id")
	if chatID == "" {
		return "", FailfWithClass(NotificationFailureConfiguration, "chat_id parameter is empty")
	}

	// The Bot API accepts either a numeric chat identifier (negative for
	// groups and channels, positive for private chats) or the public username
	// of a channel or supergroup in the form @channelusername. Anything else
	// would only be rejected by Telegram on every alert.
	if strings.HasPrefix(chatID, "@") {
		if !isTelegramPublicUsername(chatID[1:]) {
			return "", FailfWithClass(NotificationFailureConfiguration, "chat_id must be a numeric chat ID or a public @username (letters, digits and underscores, starting with a letter), got: %s", chatID)
		}
		return chatID, nil
	}
	if strings.HasPrefix(chatID, "-") {
		if !isNumeric(chatID[1:]) {
			return "", FailfWithClass(NotificationFailureConfiguration, "chat_id must be a numeric chat ID or a public @username, got: %s", chatID)
		}
	} else if !isNumeric(chatID) {
		return "", FailfWithClass(NotificationFailureConfiguration, "chat_id must be a numeric chat ID or a public @username, got: %s", chatID)
	}

	return chatID, nil
}

// isTelegramPublicUsername reports whether name (without the leading @) has
// the shape of a Telegram public username: it starts with a letter and holds
// only ASCII letters, digits and underscores. Ordinary usernames are at least
// five characters; four-character collectible usernames also exist, so four
// is the floor. Telegram caps usernames at 32 characters.
func isTelegramPublicUsername(name string) bool {
	if len(name) < 4 || len(name) > 32 {
		return false
	}
	for i, char := range name {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z':
		case i > 0 && (char >= '0' && char <= '9' || char == '_'):
		default:
			return false
		}
	}
	return true
}

// isNumeric checks if a string contains only digits
func isNumeric(s string) bool {
	for _, char := range s {
		if char < '0' || char > '9' {
			return false
		}
	}
	return len(s) > 0
}

// recordAttempt puts one live send in the webhook history. Waiting for a
// rate-limit slot is not an attempt, and neither is the Test button.
func (n webhookDelivery) recordAttempt(webhook WebhookConfig, eventID string, payloadSize int, result *webhookHTTPResult, err error) {
	delivery := WebhookDelivery{
		WebhookName:     webhook.Name,
		WebhookURL:      webhook.URL,
		Service:         webhook.Service,
		AlertIdentifier: eventID[:max(strings.LastIndexByte(eventID, ':'), 0)],
		Timestamp:       time.Now(),
		Success:         err == nil,
		RetryAttempts:   n.retryAttempts,
		PayloadSize:     payloadSize,
	}
	if result != nil {
		delivery.StatusCode = result.statusCode
	}
	if err != nil {
		delivery.ErrorMessage = err.Error()
	}
	n.addWebhookDelivery(delivery)
}

// addWebhookDelivery adds a webhook delivery record to the history
func (n *NotificationManager) addWebhookDelivery(delivery WebhookDelivery) {
	n.mu.Lock()
	defer n.mu.Unlock()

	// Add to history
	n.webhookHistory = append(n.webhookHistory, delivery)

	if len(n.webhookHistory) > WebhookHistoryMaxSize {
		// Remove oldest entry
		n.webhookHistory = n.webhookHistory[1:]
	}
}

// GetWebhookHistory returns recent webhook delivery history
func (n *NotificationManager) GetWebhookHistory() []WebhookDelivery {
	n.mu.RLock()
	defer n.mu.RUnlock()

	// Return a copy to avoid concurrent access issues
	history := make([]WebhookDelivery, len(n.webhookHistory))
	copy(history, n.webhookHistory)
	return history
}
