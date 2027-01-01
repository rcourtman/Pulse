package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

func (n *NotificationManager) sendGroupedApprise(config AppriseConfig, alertList []*alerts.Alert) error {
	if len(alertList) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
	}

	cfg := NormalizeAppriseConfig(config)
	if !cfg.Enabled {
		return FailfWithClass(NotificationFailureConfiguration, "apprise not enabled")
	}

	title, body, notifyType := buildApprisePayload(alertList, n.GetPublicURL())
	if title == "" && body == "" {
		return FailfWithClass(NotificationFailureConfiguration, "failed to build apprise payload")
	}

	return n.deliverApprisePayload(cfg, title, body, notifyType, false)
}

func (n *NotificationManager) deliverApprisePayload(cfg AppriseConfig, title, body, notifyType string, resolved bool) error {
	kind := "Apprise"
	if resolved {
		kind = "resolved Apprise"
	}
	switch cfg.Mode {
	case AppriseModeHTTP:
		if err := n.sendAppriseViaHTTP(cfg, title, body, notifyType); err != nil {
			log.Warn().
				Err(err).
				Str("mode", string(cfg.Mode)).
				Msg("failed to send " + kind + " notification via API")
			return err
		}
	default:
		if err := n.sendAppriseViaCLI(cfg, title, body); err != nil {
			log.Warn().
				Err(err).
				Str("mode", string(cfg.Mode)).
				Int("targetCount", len(cfg.Targets)).
				Msg("failed to send " + kind + " notification")
			return err
		}
	}
	return nil
}

func buildApprisePayload(alertList []*alerts.Alert, publicURL string) (string, string, string) {
	validAlerts := compactAlerts(worstFirst(alertList))
	if len(validAlerts) == 0 {
		return "", "", "info"
	}
	primary := validAlerts[0]

	title := fmt.Sprintf("Pulse alert: %s", primary.ResourceName)
	if len(validAlerts) > 1 {
		title = fmt.Sprintf("Pulse alerts (%d)", len(validAlerts))
	}
	title = reasonPrefix(groupReason(validAlerts)) + title

	var bodyBuilder strings.Builder
	for _, alert := range validAlerts {
		bodyBuilder.WriteString(fmt.Sprintf("[%s] %s\n", strings.ToUpper(string(alert.Level)), labelledName(alert.ResourceName, alert)))
		if metric := metricSummaryWithThreshold(alert, false); metric != "" {
			bodyBuilder.WriteString(metric + "\n")
		} else {
			if alert.Message != "" {
				bodyBuilder.WriteString(alert.Message + "\n")
			}
			for _, line := range patrolFindingDetails(alert) {
				bodyBuilder.WriteString(line + "\n")
			}
			if alert.Type != "" {
				bodyBuilder.WriteString("Type: " + alertTypeDisplay(alert.Type) + "\n")
			}
			if showsReading(alert) {
				value, threshold := alertReading(alert)
				bodyBuilder.WriteString(fmt.Sprintf("Value: %s (threshold %s)\n", value, threshold))
			}
		}
		if node := alertDetailNode(alert); node != "" {
			bodyBuilder.WriteString("Node: " + node + "\n")
		}
		if alert.Instance != "" && alert.Instance != alert.Node {
			bodyBuilder.WriteString(fmt.Sprintf("Instance: %s\n", alert.Instance))
		}
		if link := alertLinkURL(publicURL, alert); link != "" {
			bodyBuilder.WriteString("View in Pulse: " + link + "\n")
		}
		bodyBuilder.WriteString("\n")
	}

	if publicURL != "" {
		bodyBuilder.WriteString("Dashboard: " + publicURL + "\n")
	}

	return title, bodyBuilder.String(), resolveAppriseNotificationType(validAlerts)
}

// Keep the human-readable parts together. Apprise and plain-text mail use
// the same text. Only the HTML part turns a resource name into a link.
type resolvedNoticeItem struct {
	Level, Resource, Type, Node, Instance string
	Message, Summary, Started, Cleared    string
	Value, Threshold, Link                string
}

func resolvedNoticeFor(alert *alerts.Alert, resolvedAt time.Time, publicURL string) resolvedNoticeItem {
	item := resolvedNoticeItem{
		Level:    strings.ToUpper(string(alert.Level)),
		Resource: alert.ResourceName,
		Node:     alertDetailNode(alert),
		Link:     alertLinkURL(publicURL, alert),
		Message:  alert.Message,
		Summary:  resolvedAlertNotRecoveredSummary(alert),
	}
	if alert.Type != "" {
		item.Type = alertTypeDisplay(alert.Type)
	}
	if item.Message != "" && !strings.HasPrefix(item.Message, "Resolved: ") && alert.Type != "package-updates" {
		// A previous outage is not the current state.
		item.Message = "Alert was: " + item.Message
	}
	if !alert.StartTime.IsZero() {
		item.Started = formatAlertStartTime(alert.StartTime)
	}
	// The members of a group can have cleared at different times.
	if _, known := alert.Metadata[metadataResolvedAt]; known {
		resolvedAt = resolvedTimeFromAlerts([]*alerts.Alert{alert})
	}
	item.Cleared = formatAlertStartTime(resolvedAt)
	if alert.Instance != alert.Node {
		item.Instance = alert.Instance
	}
	if metric := metricSummaryWithThreshold(alert, true); metric != "" {
		item.Type, item.Message = "", metric
	} else if showsReading(alert) {
		item.Value, item.Threshold = alertReading(alert)
	}
	return item
}

func (item resolvedNoticeItem) writeText(b *strings.Builder) {
	fmt.Fprintf(b, "[%s] %s\n", item.Level, item.Resource)
	if item.Type != "" {
		b.WriteString("Type: " + item.Type + "\n")
	}
	if item.Message != "" {
		b.WriteString(item.Message + "\n")
	}
	if item.Summary != "" {
		b.WriteString(item.Summary + "\n")
	}
	if item.Started != "" {
		b.WriteString("Started: " + item.Started + "\n")
	}
	b.WriteString("Cleared: " + item.Cleared + "\n")
	if item.Node != "" {
		b.WriteString("Node: " + item.Node + "\n")
	}
	if item.Instance != "" {
		b.WriteString("Instance: " + item.Instance + "\n")
	}
	if item.Value != "" {
		fmt.Fprintf(b, "Last value %s (threshold %s)\n", item.Value, item.Threshold)
	}
	if item.Link != "" {
		b.WriteString("View in Pulse: " + item.Link + "\n")
	}
	b.WriteByte('\n')
}

func buildResolvedNotificationContent(alertList []*alerts.Alert, resolvedAt time.Time, publicURL string) (string, string, string) {
	return resolvedContentWithBranding(alertList, resolvedAt, publicURL, EmailBranding{})
}

func resolvedContentWithBranding(alertList []*alerts.Alert, resolvedAt time.Time, publicURL string, branding EmailBranding) (string, string, string) {
	validAlerts := compactAlerts(worstFirst(alertList))
	if len(validAlerts) == 0 {
		return "", "", ""
	}
	primary := validAlerts[0]

	if resolvedAt.IsZero() {
		resolvedAt = time.Now()
	}
	resolvedLabel := formatAlertStartTime(resolvedAt)

	verb := resolvedAlertVerb(primary)
	title := fmt.Sprintf("Pulse alert %s: %s", verb, primary.ResourceName)
	if len(validAlerts) > 1 {
		verb = resolvedGroupVerb(validAlerts)
		title = fmt.Sprintf("Pulse alerts %s (%d)", verb, len(validAlerts))
	}

	var bodyBuilder strings.Builder
	bodyBuilder.WriteString("Resolved at ")
	bodyBuilder.WriteString(resolvedLabel)
	bodyBuilder.WriteString("\n\n")

	items := make([]resolvedNoticeItem, 0, len(validAlerts))
	for _, alert := range validAlerts {
		item := resolvedNoticeFor(alert, resolvedAt, publicURL)
		item.writeText(&bodyBuilder)
		items = append(items, item)
	}

	if publicURL != "" {
		bodyBuilder.WriteString("Dashboard: " + publicURL + "\n")
	}
	if branding.FooterNote != "" {
		bodyBuilder.WriteString(branding.FooterNote + "\n")
	}

	textBody := bodyBuilder.String()
	htmlBody := resolvedEmailHTML(items, verb, branding, publicURL, textBody)

	return title, htmlBody, textBody
}

func resolveAppriseNotificationType(alertList []*alerts.Alert) string {
	notifyType := "info"
	for _, alert := range alertList {
		if alert == nil {
			continue
		}
		switch alert.Level {
		case alerts.AlertLevelCritical:
			return "failure"
		case alerts.AlertLevelWarning:
			notifyType = "warning"
		}
	}
	return notifyType
}

func (n *NotificationManager) sendAppriseViaCLI(cfg AppriseConfig, title, body string) error {
	if len(cfg.Targets) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no Apprise targets configured for CLI delivery")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()

	// Without -b the CLI reads the body from standard input.
	args := []string{"-t", appriseCLITitle(title)}
	args = append(args, cfg.Targets...)

	execFn := n.appriseExec
	if execFn == nil {
		execFn = defaultAppriseExec
	}

	outputBytes, err := execFn(ctx, args, appriseCLIBody(body))
	if err != nil {
		if outputBytes > 0 {
			log.Debug().
				Str("cliPath", "apprise").
				Int("targetCount", len(cfg.Targets)).
				Int64("outputBytes", outputBytes).
				Msg("apprise CLI output (error)")
		}
		return safeAppriseError("execute apprise CLI", err)
	}

	if outputBytes > 0 {
		log.Debug().
			Str("cliPath", "apprise").
			Int("targetCount", len(cfg.Targets)).
			Int64("outputBytes", outputBytes).
			Msg("apprise CLI output")
	}
	return nil
}

// Apprise answers 424 when at least one target could not be reached, which often
// clears by itself. It does not say which one. With a single target nobody got
// the message, so it keeps the ordinary retries. Otherwise a repeat can reach
// targets that did get it, so there are only two, a minute apart.
func appriseCouldNotSend(cfg AppriseConfig, cause error) error {
	failure := &NotificationFailureError{Class: NotificationFailureServerError, Err: cause, HTTPStatus: http.StatusFailedDependency}
	if cfg.ConfigKey != "" || len(cfg.Targets) != 1 {
		failure.MaxAttempts = 3
		failure.RetryAfter = time.Minute
	}
	return failure
}

func (n *NotificationManager) sendAppriseViaHTTP(cfg AppriseConfig, title, body, notifyType string) error {
	if cfg.ServerURL == "" {
		return FailfWithClass(NotificationFailureConfiguration, "apprise server URL is not configured")
	}

	serverURL := cfg.ServerURL
	lowerURL := strings.ToLower(serverURL)
	if !strings.HasPrefix(lowerURL, "http://") && !strings.HasPrefix(lowerURL, "https://") {
		return FailfWithClass(NotificationFailureConfiguration, "apprise server URL must start with http or https")
	}

	validatedBaseURL, err := securityutil.NormalizeHTTPBaseURL(serverURL, "")
	if err == nil {
		err = n.validateWebhookURL(validatedBaseURL.String(), appriseDiagnosticURL)
	}
	if err != nil {
		err = safeAppriseError("apprise server URL validation failed", err)
		log.Error().
			Err(err).
			Msg("apprise server URL validation failed - possible SSRF attempt")
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()

	notifyEndpoint := "/notify"
	if cfg.ConfigKey != "" {
		notifyEndpoint = "/notify/" + url.PathEscape(cfg.ConfigKey)
	}

	targetURL, err := securityutil.ResolveRelativeURL(validatedBaseURL, notifyEndpoint)
	if err != nil {
		return safeAppriseError("apprise server URL validation failed", err)
	}

	payload := map[string]any{
		"body":  body,
		"title": title,
	}
	if len(cfg.Targets) > 0 {
		payload["urls"] = cfg.Targets
	}
	if notifyType != "" {
		payload["type"] = notifyType
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return FailfWithClass(NotificationFailureConfiguration, "failed to marshal Apprise payload: %w", err)
	}

	req, err := securityutil.NewValidatedRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return safeAppriseError("failed to create Apprise request", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	if cfg.APIKey != "" {
		if cfg.APIKeyHeader == "" {
			req.Header.Set("X-API-KEY", cfg.APIKey)
		} else {
			req.Header.Set(cfg.APIKeyHeader, cfg.APIKey)
		}
	}

	client := n.createSecureWebhookClientWithURLDiagnostics(
		time.Duration(cfg.TimeoutSeconds)*time.Second,
		validatedBaseURL.Scheme == "https" && cfg.SkipTLSVerify,
		appriseDiagnosticURL,
	)
	// This client owns one delivery, not a reusable manager pool.
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		return safeAppriseError("failed to reach Apprise server", err)
	}
	defer resp.Body.Close()

	// Share the bounded response verdict with webhooks. Receiving 2xx headers
	// does not make a failed body read successful delivery or a durable receipt.
	result, err := readWebhookResponse(resp, "apprise")
	if resp.StatusCode == http.StatusFailedDependency {
		err = appriseCouldNotSend(cfg, err)
	}
	if err != nil {
		operation := "read Apprise server response"
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			operation = fmt.Sprintf("apprise server returned HTTP %d", resp.StatusCode)
		}
		return safeAppriseError(operation, err)
	}

	if resp.StatusCode == http.StatusNoContent {
		// Older Apprise servers answer 204 when they had nothing to send to.
		operation := "apprise server has no targets to send to (HTTP 204)"
		if cfg.ConfigKey != "" {
			operation = "apprise server has nothing saved under this config key (HTTP 204)"
		}
		return safeAppriseError(operation, FailfWithClass(NotificationFailureConfiguration, "nothing was sent"))
	}

	if result.responseBytes > 0 {
		log.Debug().
			Str("mode", string(cfg.Mode)).
			Int("statusCode", resp.StatusCode).
			Int64("responseBytes", result.responseBytes).
			Msg("apprise API response")
	}

	return nil
}

func (n *NotificationManager) sendResolvedApprise(config AppriseConfig, alertList []*alerts.Alert, resolvedAt time.Time) error {
	if len(alertList) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
	}

	cfg := NormalizeAppriseConfig(config)
	if !cfg.Enabled {
		return FailfWithClass(NotificationFailureConfiguration, "apprise not enabled")
	}

	title, _, body := buildResolvedNotificationContent(alertList, resolvedAt, n.GetPublicURL())
	if title == "" && body == "" {
		return FailfWithClass(NotificationFailureConfiguration, "failed to build resolved apprise payload")
	}

	return n.deliverApprisePayload(cfg, title, body, "info", true)
}
