package notifications

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// titleCase capitalizes the first letter of each word (simple ASCII-safe version)
func titleCase(s string) string {
	var result strings.Builder
	capitalizeNext := true
	for _, r := range s {
		if unicode.IsSpace(r) {
			capitalizeNext = true
			result.WriteRune(r)
		} else if capitalizeNext {
			result.WriteRune(unicode.ToUpper(r))
			capitalizeNext = false
		} else {
			result.WriteRune(unicode.ToLower(r))
		}
	}
	return result.String()
}

// alertNodeDisplay returns the display name for an alert's node, falling back
// to the raw node name if no display name is set.
func alertNodeDisplay(alert *alerts.Alert) string {
	if alert.NodeDisplayName != "" {
		return alert.NodeDisplayName
	}
	return alert.Node
}

// Prefer the display name, but keep a distinct raw host if its display
// name happens to match the resource.
func alertDetailNode(alert *alerts.Alert) string {
	if node := distinctAlertNode(alert.ResourceName, alertNodeDisplay(alert)); node != "" {
		return node
	}
	return distinctAlertNode(alert.ResourceName, alert.Node)
}

func isPatrolFindingAlert(alert *alerts.Alert) bool {
	return alert != nil && strings.EqualFold(strings.TrimSpace(alert.Type), "patrol_finding")
}

// Use the complete reading once in human-readable text. The raw message,
// value, type and threshold stay available to templates and API clients.
func metricSummaryWithThreshold(alert *alerts.Alert, resolved bool) string {
	if !showsReading(alert) {
		return ""
	}
	reading := alert.DefaultMetricReading(resolved)
	if reading == "" {
		return ""
	}
	_, threshold := alertReading(alert)
	return reading + " (threshold " + threshold + ")"
}

// showsReading reports whether an alert carries a reading to print next to the
// limit it crossed. An offline node has none and showed as "0.0 (Threshold: 0)".
// Custom sensors and pool errors have a value but no limit, and RAID stores a
// failed disk count or rebuild progress there, so their message says it all.
func showsReading(alert *alerts.Alert) bool {
	return !isPatrolFindingAlert(alert) && alert.Threshold != 0 && !strings.EqualFold(alert.Type, "raid")
}

func alertTypeDisplay(alertType string) string {
	switch strings.ToLower(strings.TrimSpace(alertType)) {
	case "cpu":
		return "CPU"
	case "memory":
		return "Memory"
	case "disk":
		return "Disk"
	case "io":
		return "I/O"
	case "patrol_finding":
		return "Patrol Finding"
	case alerts.RequestedDownAlertType:
		return "Stopped"
	case alerts.RequestedDiskAlertType:
		return "Disk"
	case "connectivity":
		return "Offline"
	case "powered-off":
		return "Powered Off"
	case "usage":
		return "Storage Usage"
	case "diskread":
		return "Disk Read"
	case "diskwrite":
		return "Disk Write"
	case "networkin":
		return "Network In"
	case "networkout":
		return "Network Out"
	case "disktemperature", "disk_temperature":
		return "Disk Temperature"
	case alerts.RequestedDiskForecastAlertType:
		return "Disk filling up"
	case alerts.RequestedCPUAlertType:
		return "CPU"
	case alerts.RequestedMemoryAlertType:
		return "Memory"
	case alerts.RequestedTemperatureAlertType:
		return "Temperature"
	case alerts.RequestedAppAlertType:
		return "App"
	default:
		return plainTypeWords(alertType)
	}
}

// plainTypeWords turns a type identifier into words for a person, such as
// "docker-container-oom-kill" into "Docker container OOM kill".
func plainTypeWords(alertType string) string {
	words := strings.FieldsFunc(titleCase(strings.TrimSpace(alertType)), func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	})
	for i, word := range words {
		switch upper := strings.ToUpper(word); upper {
		case "RAID", "ZFS", "OOM":
			words[i] = upper
		}
	}
	return strings.Join(words, " ")
}

func patrolFindingCategory(alert *alerts.Alert) string {
	if alert == nil || alert.Metadata == nil {
		return ""
	}
	category, _ := alert.Metadata["category"].(string)
	return titleCase(strings.TrimSpace(category))
}

// patrolFindingTextLimit keeps one long finding from burying the rest of a
// message. Pulse shows the whole text.
const patrolFindingTextLimit = 600

// patrolFindingDetails returns the lines that explain a Patrol finding under
// its title: why it matters, then the next step. Other alerts have none.
func patrolFindingDetails(alert *alerts.Alert) []string {
	if !isPatrolFindingAlert(alert) {
		return nil
	}
	var lines []string
	for _, field := range []struct{ key, label string }{{"description", ""}, {"recommendation", "Next step: "}} {
		text, _ := alert.Metadata[field.key].(string)
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			text, _ = truncateWebhookText(text, patrolFindingTextLimit, "...")
			lines = append(lines, field.label+text)
		}
	}
	return lines
}

const (
	// DefaultEmailSubjectPrefix is used when EmailConfig.SubjectPrefix is empty.
	DefaultEmailSubjectPrefix = "[Pulse Alert]"
	// DefaultEmailBrandName is used in alert email headers and footers when EmailConfig.BrandName is empty.
	DefaultEmailBrandName = "Pulse Monitoring"

	MaxEmailSubjectPrefixRunes = 64
	MaxEmailBrandNameRunes     = 80
	MaxEmailFooterNoteRunes    = 240
)

// EmailBranding carries optional structured, plain-text branding overrides for
// compiled-in alert emails. All fields are strictly sanitized and escaped before
// rendering; raw HTML or arbitrary template files are intentionally not supported.
type EmailBranding struct {
	SubjectPrefix string
	BrandName     string
	FooterNote    string
}

func sanitizeEmailBrandingField(value string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, value)), " ")
	if maxRunes <= 0 || cleaned == "" {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}

// NormalizeEmailBranding removes control characters and line breaks, collapses
// whitespace, and bounds each branding field to its supported length.
func NormalizeEmailBranding(branding EmailBranding) EmailBranding {
	return EmailBranding{
		SubjectPrefix: sanitizeEmailBrandingField(branding.SubjectPrefix, MaxEmailSubjectPrefixRunes),
		BrandName:     sanitizeEmailBrandingField(branding.BrandName, MaxEmailBrandNameRunes),
		FooterNote:    sanitizeEmailBrandingField(branding.FooterNote, MaxEmailFooterNoteRunes),
	}
}

// Branding returns the normalized email branding settings configured on c.
func (c EmailConfig) Branding() EmailBranding {
	return NormalizeEmailBranding(EmailBranding{
		SubjectPrefix: c.SubjectPrefix,
		BrandName:     c.BrandName,
		FooterNote:    c.FooterNote,
	})
}

func (b EmailBranding) effectiveSubjectPrefix() string {
	if b.SubjectPrefix != "" {
		return b.SubjectPrefix
	}
	return DefaultEmailSubjectPrefix
}

func (b EmailBranding) effectiveBrandName() string {
	if b.BrandName != "" {
		return b.BrandName
	}
	return DefaultEmailBrandName
}

// Recovery links belong on the resource. Printing every URL in the
// message can hide the next recovery, even if the name itself fits.
var resolvedEmailTemplate = template.Must(template.New("resolved").Parse(`<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <style>
        body { margin: 0; color: #1a1a1a; background: #f5f5f5; font: 15px/1.5 -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; }
        .container { max-width: 640px; margin: 20px auto; background: white; word-wrap: break-word; overflow-wrap: anywhere; }
        h1 { margin: 0; padding: 14px 20px; font-size: 18px; font-weight: 500; background: #1a1a1a; color: white; }
        h2 { margin: 0; font-size: 16px; }
        a { color: #005dab; }
        p { margin: 4px 0 0; }
        .entry { padding: 16px 20px; border-bottom: 1px solid #e9ecef; }
        .detail, .footer { color: #505860; font-size: 13px; }
        .footer { padding: 12px 20px; background: #f8f9fa; }
        @media (max-width: 640px) { .container { margin: 0; } }
    </style>
</head>
<body>
<div class="container">
    <h1>{{.Status}} · {{.Brand}}</h1>
    {{range .Items}}
    <div class="entry">
        <h2>{{if .Link}}<a href="{{.Link}}">{{.Resource}}</a>{{else}}{{.Resource}}{{end}}</h2>
        <p class="detail">{{.Level}}{{if .Type}} · {{.Type}}{{end}}{{if .Node}} on {{.Node}}{{end}}{{if .Instance}} · {{.Instance}}{{end}}</p>
        {{if .Summary}}<p><strong>{{.Summary}}</strong></p>{{end}}
        {{if .Message}}<p>{{.Message}}</p>{{end}}
        {{if .Value}}<p>Last value {{.Value}} · Alert at {{.Threshold}}</p>{{end}}
        <p class="detail">{{if .Started}}Started {{.Started}}<br>{{end}}{{if .Summary}}Closed{{else}}Cleared{{end}} {{.Cleared}}</p>
    </div>
    {{end}}
    {{if or .URL .Note}}<div class="footer">
        {{if .URL}}<a href="{{.URL}}">Open dashboard</a>{{end}}
        {{if .Note}}<p>{{.Note}}</p>{{end}}
    </div>{{end}}
</div>
</body>
</html>`))

func resolvedEmailHTML(items []resolvedNoticeItem, verb string, branding EmailBranding, publicURL, fallback string) string {
	status := titleCase(verb)
	if len(items) > 1 {
		status += fmt.Sprintf(" (%d)", len(items))
	}
	var body strings.Builder
	err := resolvedEmailTemplate.Execute(&body, struct {
		Status, Brand, URL, Note string
		Items                    []resolvedNoticeItem
	}{status, branding.effectiveBrandName(), publicURL, branding.FooterNote, items})
	if err != nil {
		return `<pre style="white-space: pre-wrap; overflow-wrap: anywhere;">` + html.EscapeString(fallback) + "</pre>"
	}
	return body.String()
}

// EmailTemplateWithBranding generates a professional HTML and plain-text alert
// email applying optional normalized structured branding overrides.
func EmailTemplateWithBranding(alertList []*alerts.Alert, isSingle bool, publicURL string, branding EmailBranding) (subject, htmlBody, textBody string) {
	normalized := NormalizeEmailBranding(branding)
	if isSingle && len(alertList) == 1 {
		return singleAlertTemplateWithBranding(alertList[0], publicURL, normalized)
	}
	return groupedAlertTemplateWithBranding(alertList, publicURL, normalized)
}

// emailFooterLinks is the closing line of an alert email: a link into Pulse
// when a public URL is configured, the old pointer to the dashboard without.
func emailFooterLinks(link, label string) (footerHTML, footerText string) {
	if link == "" {
		return "<p>View alerts and configure settings in your Pulse dashboard</p>",
			"View alerts and configure settings in your Pulse dashboard."
	}
	return fmt.Sprintf(`<p><a href="%s">%s</a></p>`, html.EscapeString(link), html.EscapeString(label)),
		label + ": " + link
}

func singleAlertTemplateWithBranding(alert *alerts.Alert, publicURL string, branding EmailBranding) (subject, htmlBody, textBody string) {
	footerHTML, footerText := emailFooterLinks(alertLinkURL(publicURL, alert), "View this alert in Pulse")
	if branding.FooterNote != "" {
		footerHTML += fmt.Sprintf("\n            <p>%s</p>", html.EscapeString(branding.FooterNote))
		footerText += "\n" + branding.FooterNote
	}
	brandName := branding.effectiveBrandName()
	escapedBrandName := html.EscapeString(brandName)
	level := alerts.NormalizeAlertLevel(alert.Level)
	levelColor := "#1755a3"
	levelBg := "#eff6ff"
	switch level {
	case alerts.AlertLevelCritical:
		levelColor = "#b42318"
		levelBg = "#fee"
	case alerts.AlertLevelWarning:
		levelColor = "#854900"
		levelBg = "#fffaeb"
	}

	alertType := alertTypeDisplay(alert.Type)

	reason := alertReason(alert)
	subject = fmt.Sprintf("%s %s%s: %s on %s",
		branding.effectiveSubjectPrefix(), reasonPrefix(reason), titleCase(string(level)), boundEmailSubjectLabel(emailSubjectLabel(alertType)), emailSubjectIdentities([]*alerts.Alert{alert}))

	escapedLevel := html.EscapeString(string(level))
	escapedResourceName := html.EscapeString(alert.ResourceName)
	message := alert.Message
	metric := metricSummaryWithThreshold(alert, false)
	currentValue, thresholdValue := alertReading(alert)
	escapedAlertType := html.EscapeString(alertType)
	nodeHTML, nodeText := "", ""
	if node := alertDetailNode(alert); node != "" {
		nodeHTML = fmt.Sprintf(`<div class="detail-row">
                    <span class="detail-label">Node</span>
                    <span class="detail-value">%s</span>
                </div>`, html.EscapeString(node))
		nodeText = "- Node: " + node + "\n"
	}
	escapedInstance := html.EscapeString(alert.Instance)
	escapedStarted := html.EscapeString(formatAlertStartTime(alert.StartTime))
	escapedDuration := html.EscapeString(formatDuration(time.Since(alert.StartTime)))

	metricsHTML := fmt.Sprintf(`
            <div class="metrics">
                <div class="metric">
                    <div class="metric-label">Current Value</div>
                    <div class="metric-value">%s</div>
                </div>
                <div class="metric">
                    <div class="metric-label">Threshold</div>
                    <div class="metric-value">%s</div>
                </div>
            </div>`,
		html.EscapeString(currentValue),
		html.EscapeString(thresholdValue),
	)
	typeHTML := fmt.Sprintf(`<div class="detail-row">
                    <span class="detail-label">Alert Type</span>
                    <span class="detail-value">%s</span>
                </div>`, escapedAlertType)
	if !showsReading(alert) {
		metricsHTML = ""
	} else if metric != "" {
		message = metric
		typeHTML, metricsHTML = "", ""
	}

	detailsHTML, detailsText := "", ""
	for _, line := range patrolFindingDetails(alert) {
		detailsHTML += fmt.Sprintf(`
                <div style="margin-top: 10px;">%s</div>`, html.EscapeString(line))
		detailsText += "\n\n" + line
	}

	reasonHTML, reasonText := "", ""
	if sentence := reasonSentence(reason); sentence != "" {
		reasonHTML = fmt.Sprintf(`
                <div style="margin-top: 10px;">%s</div>`, sentence)
		reasonText = sentence + "\n\n"
	}

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <style>
        body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; line-height: 1.6; color: #333; background: #f5f5f5; margin: 0; padding: 0; }
        .container { max-width: 600px; margin: 20px auto; background: #fff; border-radius: 8px; overflow: hidden; word-wrap: break-word; overflow-wrap: anywhere; box-shadow: 0 2px 4px rgba(0,0,0,0.1); }
        .header { background: #1a1a1a; color: #fff; padding: 14px 16px; text-align: center; }
        .header h1 { display: inline; margin: 0; font-size: 17px; font-weight: 500; vertical-align: middle; }
        .pulse-logo { width: 24px; height: 24px; margin-right: 4px; vertical-align: middle; }
        .content { padding: 30px; }
        .alert-box { background: %s; border-left: 4px solid %s; padding: 20px; margin: 20px 0; border-radius: 4px; }
        .alert-level { color: %s; font-weight: bold; text-transform: uppercase; font-size: 14px; }
        .alert-resource { font-size: 18px; font-weight: 500; margin: 10px 0; color: #1a1a1a; }
        .metrics { display: grid; grid-template-columns: 1fr 1fr; gap: 20px; margin: 20px 0; }
        .metric { background: #f8f9fa; padding: 15px; border-radius: 4px; }
        .metric-label { color: #666; font-size: 12px; text-transform: uppercase; letter-spacing: 0.5px; }
        .metric-value { font-size: 24px; font-weight: 500; color: #1a1a1a; margin-top: 5px; }
        .details { background: #f8f9fa; padding: 20px; border-radius: 4px; margin: 20px 0; }
        .detail-row { display: flex; justify-content: space-between; align-items: center; margin: 10px 0; padding-bottom: 10px; border-bottom: 1px solid #e9ecef; gap: 20px; }
        .detail-row:last-child { border-bottom: none; padding-bottom: 0; }
        .detail-label { color: #666; min-width: 120px; }
        .detail-value { min-width: 0; font-weight: 500; color: #1a1a1a; text-align: right; flex: 1; }
        .footer { background: #f8f9fa; padding: 20px; text-align: center; color: #666; font-size: 12px; }
        .footer a { color: #0066cc; text-decoration: none; }
        @media (max-width: 600px) {
            .container { margin: 0; border-radius: 0; }
            .content { padding: 16px; }
            .alert-box, .details { margin: 0; padding: 16px; }
            .alert-box { margin-bottom: 16px; }
            .alert-resource { font-size: 16px; line-height: 1.4; }
            .metrics { gap: 10px; margin: 16px 0; }
            .metric { padding: 10px; }
            .metric-value { font-size: 20px; }
            .detail-label { min-width: 0; flex-shrink: 0; }
            .detail-row { font-size: 14px; gap: 12px; }
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <svg class="pulse-logo" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg">
                <path d="M10 50 L30 50 L35 30 L40 70 L45 10 L50 90 L55 30 L60 70 L65 50 L90 50" 
                      stroke="#4ade80" stroke-width="3" fill="none"/>
            </svg>
            <h1>%s Alert</h1>
        </div>
        <div class="content">
            <div class="alert-box">
                <div class="alert-level">%s%s Alert</div>
                <div class="alert-resource">%s</div>
                <div>%s</div>%s
            </div>
            %s
            
            <div class="details">
                %s
                %s
                <div class="detail-row">
                    <span class="detail-label">Instance</span>
                    <span class="detail-value">%s</span>
                </div>
                <div class="detail-row">
                    <span class="detail-label">Started</span>
                    <span class="detail-value">%s</span>
                </div>
                <div class="detail-row">
                    <span class="detail-label">Duration</span>
                    <span class="detail-value">%s</span>
                </div>
            </div>
        </div>
        <div class="footer">
            <p>This is an automated notification from %s</p>
            %s
        </div>
    </div>
</body>
</html>`,
		levelBg, levelColor, levelColor,
		escapedBrandName,
		reasonPrefix(reason), escapedLevel,
		escapedResourceName,
		html.EscapeString(message),
		detailsHTML+reasonHTML,
		metricsHTML,
		typeHTML,
		nodeHTML,
		escapedInstance,
		escapedStarted,
		escapedDuration,
		escapedBrandName,
		footerHTML,
	)

	condition := metric
	if condition == "" {
		condition = "Type: " + alertType + "\n"
		if showsReading(alert) {
			condition += fmt.Sprintf("Current Value: %s (Threshold: %s)\n", currentValue, thresholdValue)
		}
		condition += "Message: " + alert.Message + detailsText
	}
	textBody = fmt.Sprintf(`%s ALERT

%s%s ALERT: %s

%s%s

Details:
%s- Instance: %s
- Started: %s
- Duration: %s

This is an automated notification from %s.
%s`,
		strings.ToUpper(brandName),
		reasonPrefix(reason), strings.ToUpper(string(level)), alert.ResourceName,
		reasonText, condition,
		nodeText, alert.Instance,
		formatAlertStartTime(alert.StartTime),
		formatDuration(time.Since(alert.StartTime)),
		brandName,
		footerText,
	)

	return subject, htmlBody, textBody
}

func groupedAlertTemplateWithBranding(alertList []*alerts.Alert, publicURL string, branding EmailBranding) (subject, htmlBody, textBody string) {
	alertList = worstFirst(alertList)
	footerHTML, footerText := emailFooterLinks(alertsPageURL(publicURL, alertList, false), "Open these alerts in Pulse")
	if branding.FooterNote != "" {
		footerHTML += fmt.Sprintf("\n            <p>%s</p>", html.EscapeString(branding.FooterNote))
		footerText += "\n" + branding.FooterNote
	}
	brandName := branding.effectiveBrandName()
	escapedBrandName := html.EscapeString(brandName)
	critical := 0
	warning := 0
	info := 0
	patrolFindings := 0
	for _, alert := range alertList {
		switch alerts.NormalizeAlertLevel(alert.Level) {
		case alerts.AlertLevelCritical:
			critical++
		case alerts.AlertLevelWarning:
			warning++
		case alerts.AlertLevelInfo:
			info++
		}
		if isPatrolFindingAlert(alert) {
			patrolFindings++
		}
	}

	// Subject line preserves every severity represented in the group. Treating
	// informational alerts as warnings here would undo destination severity
	// routing at the final user-visible boundary.
	severityParts := make([]string, 0, 3)
	if critical > 0 {
		severityParts = append(severityParts, fmt.Sprintf("%d Critical", critical))
	}
	if warning > 0 {
		severityParts = append(severityParts, fmt.Sprintf("%d Warning", warning))
	}
	if info > 0 {
		severityParts = append(severityParts, fmt.Sprintf("%d Info", info))
	}
	subject = fmt.Sprintf("%s %s%s alert%s", branding.effectiveSubjectPrefix(), reasonPrefix(groupReason(alertList)), strings.Join(severityParts, ", "), pluralize(len(alertList)))
	if identities := emailSubjectIdentities(alertList); identities != "" {
		subject += ": " + identities
	}

	summary := strings.Join(severityParts, " · ")
	if len(severityParts) > 1 {
		summary = fmt.Sprintf("%d Alerts · %s", len(alertList), summary)
	} else {
		summary += " Alert" + pluralize(len(alertList))
	}

	// Build alert rows
	var alertRows strings.Builder
	for _, alert := range alertList {
		level := alerts.NormalizeAlertLevel(alert.Level)
		levelColor := "#1755a3"
		switch level {
		case alerts.AlertLevelCritical:
			levelColor = "#b42318"
		case alerts.AlertLevelWarning:
			levelColor = "#854900"
		}

		escapedResourceName := html.EscapeString(alert.ResourceName)
		nameHTML := escapedResourceName
		if link := alertLinkURL(publicURL, alert); link != "" {
			nameHTML = fmt.Sprintf(`<a href="%s" style="color: #1a1a1a;">%s</a>`, html.EscapeString(link), escapedResourceName)
		}
		escapedType := html.EscapeString(alertTypeDisplay(alert.Type))
		escapedLevel := html.EscapeString(string(level))
		if reason := alertReason(alert); reason != reasonNew {
			escapedLevel += fmt.Sprintf(`<div style="color: #666; font-weight: 400;">%s</div>`, reason)
		}
		currentValue, thresholdValue := alertReading(alert)
		escapedDuration := html.EscapeString(formatDuration(time.Since(alert.StartTime)))
		escapedDetail := escapedType
		if node := alertDetailNode(alert); node != "" {
			escapedDetail += " on " + html.EscapeString(node)
		}
		value := fmt.Sprintf(`<div style="font-weight: 500;">%s</div>
                        <div style="font-size: 12px; color: #666;">Alert at %s</div>`, html.EscapeString(currentValue), html.EscapeString(thresholdValue))
		if !showsReading(alert) {
			value = ""
		}
		if isPatrolFindingAlert(alert) {
			escapedDetail = html.EscapeString(alert.Message)
			for _, line := range patrolFindingDetails(alert) {
				escapedDetail += fmt.Sprintf(`<div style="margin-top: 4px;">%s</div>`, html.EscapeString(line))
			}
			category := html.EscapeString(patrolFindingCategory(alert))
			value = `<div style="font-weight: 500;">Patrol</div>`
			if category != "" {
				value += fmt.Sprintf(`
                        <div style="font-size: 12px; color: #666;">%s</div>`, category)
			}
		}

		alertRows.WriteString(fmt.Sprintf(`
                <tr>
                    <td style="padding: 12px; border-bottom: 1px solid #e9ecef;">
                        <div style="display: flex; align-items: flex-start;">
                            <span style="display: inline-block; margin-top: 7px; flex-shrink: 0; width: 8px; height: 8px; background: %s; border-radius: 50%%; margin-right: 10px;"></span>
                            <div style="min-width: 0;">
                                <div style="font-weight: 500; color: #1a1a1a;">%s</div>
                                <div style="font-size: 12px; color: #666; margin-top: 2px;">%s</div>
                            </div>
                        </div>
                    </td>
                    <td style="padding: 12px; border-bottom: 1px solid #e9ecef; text-align: center;">
                        <div style="color: %s; font-weight: 500; text-transform: uppercase; font-size: 12px;">%s</div>
                    </td>
                    <td style="padding: 12px; border-bottom: 1px solid #e9ecef; text-align: right;">
                        %s
                    </td>
                    <td style="padding: 12px; border-bottom: 1px solid #e9ecef; text-align: right; color: #666; font-size: 12px;">
                        %s ago
                    </td>
                </tr>`,
			levelColor,
			nameHTML,
			escapedDetail,
			levelColor, escapedLevel,
			value,
			escapedDuration,
		))
	}

	valueHeading := "Value"
	if patrolFindings == len(alertList) {
		valueHeading = "Finding"
	} else if patrolFindings > 0 {
		valueHeading = "Value / Finding"
	}

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <style>
        body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; line-height: 1.6; color: #333; background: #f5f5f5; margin: 0; padding: 0; }
        .container { max-width: 800px; margin: 20px auto; background: #fff; border-radius: 8px; overflow: hidden; word-wrap: break-word; overflow-wrap: anywhere; box-shadow: 0 2px 4px rgba(0,0,0,0.1); }
        .header { background: #1a1a1a; color: #fff; padding: 14px 16px; text-align: center; }
        .header h1 { display: inline; margin: 0; font-size: 17px; font-weight: 500; vertical-align: middle; }
        .pulse-logo { width: 24px; height: 24px; margin-right: 4px; vertical-align: middle; }
        .content { padding: 30px; }
        .summary { margin: 0 0 12px; font-size: 18px; font-weight: 600; }
        .alerts-table { width: 100%%; border-collapse: collapse; table-layout: fixed; }
        .alerts-table th:first-child { width: 40%%; }
        .alerts-table td { vertical-align: top; }
        .alerts-table th { text-align: left; padding: 12px; border-bottom: 2px solid #e9ecef; color: #666; font-weight: 500; font-size: 12px; text-transform: uppercase; letter-spacing: 0.5px; }
        .footer { background: #f8f9fa; padding: 20px; text-align: center; color: #666; font-size: 12px; }
        .footer a { color: #0066cc; text-decoration: none; }
        @media (max-width: 600px) {
            .container { margin: 0; border-radius: 0; }
            .content { padding: 16px; }
            .summary { margin: 0; font-size: 16px; }
            .alerts-table { font-size: 14px; }
            .alerts-table, .alerts-table tbody, .alerts-table tr { display: block; }
            .alerts-table thead { display: none; }
            .alerts-table tr { padding: 12px 0; border-bottom: 1px solid #e9ecef; }
            .alerts-table td { display: inline-block; vertical-align: top; padding: 6px 0 0 !important; border: 0 !important; width: 32%%; }
            .alerts-table td:first-child { display: block; width: auto; padding: 0 !important; }
            .alerts-table td:nth-child(2) { text-align: left !important; }
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <svg class="pulse-logo" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg">
                <path d="M10 50 L30 50 L35 30 L40 70 L45 10 L50 90 L55 30 L60 70 L65 50 L90 50" 
                      stroke="#4ade80" stroke-width="3" fill="none"/>
            </svg>
            <h1>%s Alert Summary</h1>
        </div>
        <div class="content">
            <p class="summary">%s</p>
            <table class="alerts-table">
                <thead>
                    <tr>
                        <th>Resource</th>
                        <th style="text-align: center;">Level</th>
                        <th style="text-align: right;">%s</th>
                        <th style="text-align: right;">Started</th>
                    </tr>
                </thead>
                <tbody>%s
                </tbody>
            </table>
        </div>
        <div class="footer">
            <p>This is an automated notification from %s</p>
            %s
        </div>
    </div>
</body>
</html>`, escapedBrandName, html.EscapeString(summary), valueHeading, alertRows.String(), escapedBrandName, footerHTML)

	// Plain text version
	var textBuilder strings.Builder
	textBuilder.WriteString(strings.ToUpper(brandName) + " ALERT SUMMARY\n\n")
	textBuilder.WriteString(fmt.Sprintf("%d Alert%s\n", len(alertList), pluralize(len(alertList))))
	if critical > 0 {
		textBuilder.WriteString(fmt.Sprintf("Critical: %d\n", critical))
	}
	if warning > 0 {
		textBuilder.WriteString(fmt.Sprintf("Warning: %d\n", warning))
	}
	if info > 0 {
		textBuilder.WriteString(fmt.Sprintf("Info: %d\n", info))
	}
	textBuilder.WriteString("\nAlert Details:\n")
	textBuilder.WriteString("─────────────────────────────────────────────────────────────\n")

	for i, alert := range alertList {
		level := alerts.NormalizeAlertLevel(alert.Level)
		textBuilder.WriteString(fmt.Sprintf("\n%d. %s\n", i+1, labelledName(alert.ResourceName, alert)))
		metric := metricSummaryWithThreshold(alert, false)
		if metric != "" {
			fmt.Fprintf(&textBuilder, "   %s | %s\n", strings.ToUpper(string(level)), metric)
		} else {
			fmt.Fprintf(&textBuilder, "   Level: %s | Type: %s\n", strings.ToUpper(string(level)), alertTypeDisplay(alert.Type))
			if showsReading(alert) {
				value, threshold := alertReading(alert)
				fmt.Fprintf(&textBuilder, "   Value: %s (Threshold: %s)\n", value, threshold)
			}
		}
		textBuilder.WriteString("   ")
		if node := alertDetailNode(alert); node != "" {
			textBuilder.WriteString("Node: " + node + " | ")
		}
		textBuilder.WriteString("Started: " + formatDuration(time.Since(alert.StartTime)) + " ago\n")
		if metric == "" {
			fmt.Fprintf(&textBuilder, "   Message: %s\n", alert.Message)
			for _, line := range patrolFindingDetails(alert) {
				textBuilder.WriteString("   " + line + "\n")
			}
		}
		if link := alertLinkURL(publicURL, alert); link != "" {
			textBuilder.WriteString("   View in Pulse: " + link + "\n")
		}
	}

	textBuilder.WriteString("\n─────────────────────────────────────────────────────────────\n")
	textBuilder.WriteString("This is an automated notification from " + brandName + ".\n")
	textBuilder.WriteString(footerText)

	textBody = textBuilder.String()
	return subject, htmlBody, textBody
}

// formatAlertStartTime renders in the server's local zone with the zone name
// visible. Alert start times are stored in UTC; without the conversion and
// label the email showed a bare UTC clock that read as local time (#1582).
func formatAlertStartTime(t time.Time) string {
	return t.Local().Format("Jan 2, 2006 at 3:04 PM MST")
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		seconds := int(d.Seconds())
		return fmt.Sprintf("%d second%s", seconds, pluralize(seconds))
	} else if d < time.Hour {
		minutes := int(d.Minutes())
		return fmt.Sprintf("%d minute%s", minutes, pluralize(minutes))
	} else if d < 24*time.Hour {
		return fmt.Sprintf("%.1f hours", d.Hours())
	}
	return fmt.Sprintf("%.1f days", d.Hours()/24)
}

func pluralize(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

// metricUnit returns the display unit for an alert type, matching the units
// the alerts package writes into metric alert messages. Types that do not
// carry a percentage, rate, temperature or age return "" so email and webhook
// notifications never label a count or state alert with a unit it lacks.
func metricUnit(metricType string) string {
	switch strings.ToLower(metricType) {
	case "diskread", "diskwrite", "networkin", "networkout":
		return " MB/s"
	case "temperature", "disktemperature", "disk_temperature", alerts.RequestedTemperatureAlertType:
		return "°C"
	case "cpu", "memory", "disk", "usage", "disk-wearout", "docker-container-memory-limit", "docker-service-health",
		alerts.RequestedDiskAlertType, alerts.RequestedCPUAlertType, alerts.RequestedMemoryAlertType:
		return "%"
	case "backup-age":
		return " days"
	case "message-age":
		return " minutes"
	default:
		return ""
	}
}

// alertUnit is metricUnit for one alert. A snapshot alert is about the age or
// the size of the snapshot, and only its metadata says which.
func alertUnit(alert *alerts.Alert) string {
	if strings.EqualFold(alert.Type, "snapshot-age") {
		switch alert.Metadata["primaryMetric"] {
		case "age":
			return " days"
		case "size":
			return " GiB"
		}
	}
	return metricUnit(alert.Type)
}

// alertReading formats an alert's value and the limit it crossed.
func alertReading(alert *alerts.Alert) (value, threshold string) {
	unit := alertUnit(alert)
	return formatValue(alert.Value, unit), formatThreshold(alert.Threshold, unit)
}

func formatValue(value float64, unit string) string {
	return fmt.Sprintf("%.1f", math.Round(value*10)/10) + unit
}

func formatThreshold(threshold float64, unit string) string {
	text := strconv.FormatFloat(math.Round(threshold*10)/10, 'f', -1, 64)
	if text == "1" && (unit == " days" || unit == " minutes") {
		unit = strings.TrimSuffix(unit, "s")
	}
	return text + unit
}
