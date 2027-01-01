package notifications

import (
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// EnhancedWebhookConfig extends WebhookConfig with template support
type EnhancedWebhookConfig struct {
	WebhookConfig
	Service         string                 `json:"service"`         // discord, slack, teams, pagerduty, generic
	PayloadTemplate string                 `json:"payloadTemplate"` // Go template for payload
	CustomFields    map[string]interface{} `json:"customFields"`    // For template variables
	ResponseLogging bool                   `json:"responseLogging"` // Log structured response metadata, never provider text

	// sendsDefaultPayload marks a webhook that has no template, whose real
	// alerts carry defaultFiringPayload.
	sendsDefaultPayload bool
}

// WebhookPayloadData contains all data available for templates
type WebhookPayloadData struct {
	// Alert fields
	ID              string
	MessageKey      string
	Level           string
	Type            string
	ResourceName    string
	ResourceID      string
	Node            string
	NodeDisplayName string
	Instance        string
	// AlertURL opens this alert in Pulse's Alert History, or the Alerts page
	// for a grouped notification; it falls back to Instance when no public
	// URL is configured.
	AlertURL           string
	Message            string
	Value              float64
	Threshold          float64
	ValueFormatted     string
	ThresholdFormatted string
	// HasReading is false when the alert has no value to compare with a limit,
	// such as an offline machine, so built-in messages leave both out.
	HasReading   bool
	StartTime    string
	Duration     string
	Timestamp    string
	ResourceType string
	Acknowledged bool
	AckTime      string
	AckUser      string

	// Event context (alert vs resolved)
	Event string // "alert" or "resolved"
	// Reason says why a firing goes out: "new", "reminder" or "escalation". It
	// is empty when the alert resolves. A group with a new alert in it is "new".
	Reason        string
	ResolvedAt    string // RFC3339 timestamp when alert was resolved
	ResolvedAtISO string // Same as ResolvedAt (alias for template consistency)
	// NotRecovered marks a resolved notification in which at least one close
	// was not a recovery (an alert that moved to a linked Pulse agent), so
	// templates can drop recovery colours and check marks.
	NotRecovered bool
	// The standard recovery sentence already identifies the resource and node.
	MessageNamesResource bool `json:"-"`
	// The default metric message already gives the type and current value.
	MessageShowsReading bool `json:"-"`

	// Tenant identity (multi-tenant orgs and MSP client runtimes).
	// Empty on plain single-tenant installs.
	TenantID   string
	TenantName string

	// Additional context
	Metadata     map[string]interface{}
	CustomFields map[string]interface{}
	AlertCount   int
	Alerts       []*alerts.Alert // For grouped alerts
	ChatID       string          // For Telegram webhooks
	Mention      string          // Platform-specific mention text
}

// DetailNode is the separate host label in human-readable built-in messages.
func (d WebhookPayloadData) DetailNode() string {
	return distinctAlertNode(d.ResourceName, d.Node)
}

func canonicalWebhookConfigForEnhanced(webhook EnhancedWebhookConfig) WebhookConfig {
	canonical := webhook.WebhookConfig
	if strings.TrimSpace(webhook.Service) != "" {
		canonical.Service = webhook.Service
	}
	if strings.TrimSpace(webhook.PayloadTemplate) != "" {
		canonical.Template = webhook.PayloadTemplate
	}
	return canonical
}

func BuildEnhancedWebhookTestConfig(basicWebhook WebhookConfig, requestedService string) EnhancedWebhookConfig {
	webhook := EnhancedWebhookConfig{
		WebhookConfig: basicWebhook,
		Service:       "generic",
	}

	if len(basicWebhook.CustomFields) > 0 {
		customFields := make(map[string]interface{}, len(basicWebhook.CustomFields))
		for key, value := range basicWebhook.CustomFields {
			customFields[key] = value
		}
		webhook.CustomFields = customFields
	}

	if basicWebhook.Template != "" {
		webhook.PayloadTemplate = basicWebhook.Template
	}

	if strings.TrimSpace(requestedService) != "" {
		webhook.Service = requestedService
		webhook.WebhookConfig.Service = requestedService
	} else if strings.TrimSpace(basicWebhook.Service) != "" {
		webhook.Service = basicWebhook.Service
	}

	if strings.TrimSpace(basicWebhook.Template) == "" {
		_, hasTemplate := webhookServiceTemplate(webhook.WebhookConfig, webhookRenderModeSingle)
		webhook.sendsDefaultPayload = !hasTemplate
	}

	if webhook.PayloadTemplate == "" {
		templates := GetWebhookTemplates()
		for _, tmpl := range templates {
			if tmpl.Service != webhook.Service {
				continue
			}
			webhook.PayloadTemplate = tmpl.PayloadTemplate
			webhook.WebhookConfig = withWebhookTemplateHeaders(webhook.WebhookConfig, tmpl.Headers)
			break
		}
	}

	if webhook.PayloadTemplate == "" {
		webhook.PayloadTemplate = `{
			"alert": {
				"id": "{{.ID | jsonString}}",
				"type": "{{.Type | jsonString}}",
				"level": "{{.Level | jsonString}}",
				"resourceName": "{{.ResourceName | jsonString}}",
				"node": "{{.Node | jsonString}}",
				"message": "{{.Message | jsonString}}",
				"value": {{.Value}},
				"threshold": {{.Threshold}}
			},
			"source": "pulse-monitoring",
			"timestamp": "{{.Timestamp | jsonString}}"
		}`
	}

	return webhook
}

func (n *NotificationManager) prepareEnhancedWebhookExecution(webhook EnhancedWebhookConfig, alert *alerts.Alert) (EnhancedWebhookConfig, []byte, error) {
	data := n.prepareWebhookData(alert, webhook.CustomFields)
	canonical := canonicalWebhookConfigForEnhanced(webhook)
	data.Mention = canonical.Mention

	var err error
	canonical, data, err = n.prepareWebhookDeliveryContext(canonical, data)
	if err != nil {
		return webhook, nil, fmt.Errorf("prepare enhanced webhook context: %w", err)
	}
	if canonical.Service == "ntfy" {
		canonical = withNtfyAlertHeaders(canonical, []*alerts.Alert{alert})
	}
	webhook.WebhookConfig = canonical

	payload, err := n.renderWebhookPayloadJSON(canonical, data, webhookRenderModeSingle, func() ([]byte, error) {
		if strings.TrimSpace(webhook.PayloadTemplate) == "" {
			return nil, FailfWithClass(NotificationFailureConfiguration, "enhanced webhook requires payload template or known service template")
		}
		return n.generatePayloadFromTemplateWithService(webhook.PayloadTemplate, data, webhook.Service)
	})
	if err != nil {
		return webhook, nil, fmt.Errorf("render enhanced webhook payload: %w", err)
	}

	return webhook, payload, nil
}

// executeEnhancedWebhookRequest sends a single enhanced webhook request and returns response metadata.
func (n *NotificationManager) executeEnhancedWebhookRequest(webhook EnhancedWebhookConfig, payload []byte, timeout time.Duration, userAgent string, eventID string) (*webhookHTTPResult, error) {
	canonical := canonicalWebhookConfigForEnhanced(webhook)
	return n.executeWebhookRequest(canonical, payload, webhookRequestOptions{
		eventID:         eventID,
		timeout:         timeout,
		userAgent:       userAgent,
		responseLogging: webhook.ResponseLogging,
		validateURL:     true,
	})
}

// NOTE: formatWebhookDuration is now defined in notifications.go to avoid duplication

// TestEnhancedWebhook tests a webhook with a specific payload
func (n *NotificationManager) TestEnhancedWebhook(webhook EnhancedWebhookConfig) (int, string, error) {
	testAlert := buildNotificationTestAlert()
	testAlert.ID = "test-" + time.Now().Format("20060102-150405")
	if publicURL := n.GetPublicURL(); publicURL != "" {
		testAlert.Instance = publicURL
	}

	var err error
	webhook, payload, err := n.prepareEnhancedWebhookExecution(webhook, testAlert)
	if err != nil {
		return 0, "", err
	}

	if webhook.sendsDefaultPayload {
		// A receiver set up against the test has to recognise real alerts.
		tested := []*alerts.Alert{testAlert}
		if payload, err = defaultFiringPayload(tested, groupReason(tested), n.GetPublicURL()); err != nil {
			return 0, "", fmt.Errorf("render default webhook payload: %w", err)
		}
	}

	result, err := n.executeEnhancedWebhookRequest(webhook, payload, WebhookTestTimeout, "Pulse-Monitoring/2.0 (Test)", webhookEventID(testAlert.ID, "alert"))
	if err != nil {
		if result != nil {
			return result.statusCode, result.responseSummary(), err
		}
		return 0, "", err
	}
	if resolvedResult, err := n.resolvePagerDutyTest(webhook, testAlert); err != nil {
		status := 0
		if resolvedResult != nil {
			status = resolvedResult.statusCode
		}
		return status, "", fmt.Errorf("PagerDuty opened the test incident but Pulse could not resolve it, so resolve it in PagerDuty: %w", err)
	}

	return result.statusCode, result.responseSummary(), nil
}

// resolvePagerDutyTest closes the incident a built-in PagerDuty test opened,
// so a test does not leave somebody on call paged. A custom template decides
// for itself what it sends, so its test stays a single request.
func (n *NotificationManager) resolvePagerDutyTest(webhook EnhancedWebhookConfig, testAlert *alerts.Alert) (*webhookHTTPResult, error) {
	builtIn, ok := builtInWebhookServiceTemplate(webhook.Service)
	if !ok || webhook.Service != "pagerduty" || webhook.PayloadTemplate != builtIn.PayloadTemplate {
		return nil, nil
	}
	webhook.PayloadTemplate = builtIn.ResolvedPayloadTemplate
	webhook, payload, err := n.prepareEnhancedWebhookExecution(webhook, testAlert)
	if err != nil {
		return nil, err
	}
	return n.executeEnhancedWebhookRequest(webhook, payload, WebhookTestTimeout, "Pulse-Monitoring/2.0 (Test)", webhookEventID(testAlert.ID, "resolved"))
}
