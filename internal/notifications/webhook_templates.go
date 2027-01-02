package notifications

// WebhookTemplate represents a webhook template for popular services
type WebhookTemplate struct {
	Service                 string            `json:"service"`
	Label                   string            `json:"label"`
	MentionPlaceholder      string            `json:"mentionPlaceholder"`
	MentionHelp             string            `json:"mentionHelp"`
	Name                    string            `json:"name"`
	Description             string            `json:"description"`
	URLPattern              string            `json:"urlPattern"`
	Method                  string            `json:"method"`
	Headers                 map[string]string `json:"headers"`
	PayloadTemplate         string            `json:"payloadTemplate"`
	ResolvedPayloadTemplate string            `json:"resolvedPayloadTemplate"`
	Instructions            string            `json:"instructions"`
}

// GetWebhookTemplates returns templates for popular webhook services
func GetWebhookTemplates() []WebhookTemplate {
	return []WebhookTemplate{
		{
			Service:            "discord",
			Label:              "Discord",
			MentionPlaceholder: "@everyone or <@USER_ID> or <@&ROLE_ID>",
			MentionHelp:        "Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>",
			Name:               "Discord Webhook",
			Description:        "Discord server webhook",
			URLPattern:         "https://discord.com/api/webhooks/{webhook_id}/{webhook_token}",
			Method:             "POST",
			Headers:            map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"username": "Pulse Monitoring",
				{{if .Mention}}"content": "{{.Mention | jsonString}}",{{end}}
				"embeds": [{
					"title": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}}",
					"description": "{{.Message | chatText | jsonString}}",
					"color": {{if eq .Level "critical"}}15158332{{else if eq .Level "warning"}}15105570{{else}}3447003{{end}},
					"fields": [
						{"name": "Resource", "value": "{{.ResourceName | chatText | jsonString}}", "inline": true},
						{{with .DetailNode}}{"name": "Node", "value": "{{. | chatText | jsonString}}", "inline": true},{{end}}
						{{if not .MessageShowsReading}}{"name": "Type", "value": "{{.Type | alertType | jsonString}}", "inline": true},
						{{if .HasReading}}{"name": "Value", "value": "{{.ValueFormatted | jsonString}}", "inline": true},{{end}}{{end}}
						{{if .HasReading}}{"name": "Threshold", "value": "{{.ThresholdFormatted | jsonString}}", "inline": true},{{end}}
						{"name": "Duration", "value": "{{.Duration | jsonString}}", "inline": true}
					],
					"timestamp": "{{.Timestamp | jsonString}}",
					"footer": {
						"text": "Pulse Monitoring"
					}
				}]
			}`,
			ResolvedPayloadTemplate: `{
				"username": "Pulse Monitoring",
				{{if .Mention}}"content": "{{.Mention | jsonString}}",{{end}}
				"embeds": [{
					"title": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | chatText | jsonString}}{{end}}",
					"description": "{{.Message | chatText | jsonString}}",
					"color": {{if .NotRecovered}}3447003{{else}}3066993{{end}},
					"fields": [
						{{if le .AlertCount 1}}{{if not .MessageNamesResource}}{"name": "Resource", "value": "{{.ResourceName | chatText | jsonString}}", "inline": true},
						{{with .DetailNode}}{"name": "Node", "value": "{{. | chatText | jsonString}}", "inline": true},{{end}}
						{"name": "Type", "value": "{{.Type | alertType | jsonString}}", "inline": true},{{end}}
						{"name": "Duration", "value": "{{.Duration | jsonString}}", "inline": true},{{end}}
						{"name": "Resolved At", "value": "{{.ResolvedAt | jsonString}}", "inline": true}
					],
					"timestamp": "{{.Timestamp | jsonString}}",
					"footer": {
						"text": "Pulse Monitoring"
					}
				}]
			}`,
			Instructions: "1. In Discord, go to Server Settings > Integrations > Webhooks\n2. Create a new webhook and copy the URL\n3. Paste the URL here (format: https://discord.com/api/webhooks/...)\n4. Optional: Add a mention in the Mention field (e.g., @everyone, <@USER_ID>, <@&ROLE_ID>)",
		},
		{
			Service:     "telegram",
			Label:       "Telegram",
			Name:        "Telegram Bot",
			Description: "Telegram bot notifications",
			URLPattern:  "https://api.telegram.org/bot{bot_token}/sendMessage",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"chat_id": "{{.ChatID | jsonString}}",
				"text": "<b>{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | html | jsonString}}</b>\n\n{{.Message | html | jsonString}}\n\n<b>Details:</b>\n• Resource: {{.ResourceName | html | jsonString}}\n{{with .DetailNode}}• Node: {{. | html | jsonString}}\n{{end}}{{if not .MessageShowsReading}}• Type: {{.Type | alertType | html | jsonString}}{{if .HasReading}}\n• Value: {{.ValueFormatted | html | jsonString}}{{end}}\n{{end}}{{if .HasReading}}• Threshold: {{.ThresholdFormatted | html | jsonString}}\n{{end}}• Duration: {{.Duration | html | jsonString}}\n\n{{if .AlertURL}}<a href=\"{{.AlertURL | html | jsonString}}\">View in Pulse</a>{{else}}View in Pulse{{end}}",
				"parse_mode": "HTML",
				"disable_web_page_preview": true
			}`,
			ResolvedPayloadTemplate: `{
				"chat_id": "{{.ChatID | jsonString}}",
				"text": "<b>{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | html | jsonString}}{{end}}</b>\n\n{{.Message | html | jsonString}}\n\n{{if le .AlertCount 1}}<b>Details:</b>\n{{if not .MessageNamesResource}}• Resource: {{.ResourceName | html | jsonString}}\n{{with .DetailNode}}• Node: {{. | html | jsonString}}\n{{end}}• Type: {{.Type | alertType | html | jsonString}}\n{{end}}• Duration: {{.Duration | html | jsonString}}\n{{end}}• Resolved At: {{.ResolvedAt | html | jsonString}}{{if .AlertURL}}\n\n<a href=\"{{.AlertURL | html | jsonString}}\">View in Pulse</a>{{end}}",
				"parse_mode": "HTML",
				"disable_web_page_preview": true
			}`,
			Instructions: "1. Create a bot with @BotFather on Telegram\n2. Get your bot token\n3. Get your chat ID by messaging the bot and visiting: https://api.telegram.org/bot<YOUR_BOT_TOKEN>/getUpdates\n4. URL format: https://api.telegram.org/bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>\n5. IMPORTANT: You MUST include ?chat_id=YOUR_CHAT_ID in the URL\n6. For a public channel or supergroup you can use its username instead, for example ?chat_id=@my_alerts_channel. Add the bot to the channel as an administrator so it can post.",
		},
		{
			Service:            "slack",
			Label:              "Slack",
			MentionPlaceholder: "@channel, @here, or <@USER_ID>",
			MentionHelp:        "Slack: Use @channel, @here, <@USER_ID>, or <!subteam^ID>",
			Name:               "Slack Incoming Webhook",
			Description:        "Slack incoming webhook",
			URLPattern:         "https://hooks.slack.com/services/{webhook_path}",
			Method:             "POST",
			Headers:            map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"unfurl_links": false,
				"unfurl_media": false,
				"text": "{{if .Mention}}{{.Mention | slackMention | jsonString}} {{end}}{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}} - {{.ResourceName | slackText | jsonString}}",
				"blocks": [
					{{if .Mention}}{
						"type": "section",
						"text": {
							"type": "mrkdwn",
							"text": "{{.Mention | slackMention | jsonString}}"
						}
					},{{end}}
					{
						"type": "header",
						"text": {
							"type": "plain_text",
							"text": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}}",
							"emoji": true
						}
					},
					{
						"type": "section",
						"text": {
							"type": "mrkdwn",
							"text": "{{.Message | slackText | jsonString}}"
						}
					},
					{
						"type": "section",
						"fields": [
							{"type": "mrkdwn", "text": "*Resource:*\n{{.ResourceName | slackText | jsonString}}"},
							{{with .DetailNode}}{"type": "mrkdwn", "text": "*Node:*\n{{. | slackText | jsonString}}"},{{end}}
							{{if not .MessageShowsReading}}{"type": "mrkdwn", "text": "*Type:*\n{{.Type | alertType | jsonString}}"},
							{{if .HasReading}}{"type": "mrkdwn", "text": "*Value:*\n{{.ValueFormatted | jsonString}}"},{{end}}{{end}}
							{{if .HasReading}}{"type": "mrkdwn", "text": "*Threshold:*\n{{.ThresholdFormatted | jsonString}}"},{{end}}
							{"type": "mrkdwn", "text": "*Duration:*\n{{.Duration | jsonString}}"}
						]
					}{{if .AlertURL}},
					{
						"type": "context",
						"elements": [
							{
								"type": "mrkdwn",
								"text": "<{{.AlertURL | jsonString}}|View in Pulse>"
							}
						]
					}{{end}}
				]
			}`,
			ResolvedPayloadTemplate: `{
				"unfurl_links": false,
				"unfurl_media": false,
				"text": "{{if .Mention}}{{.Mention | slackMention | jsonString}} {{end}}{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if and .NotRecovered (le .AlertCount 1)}}{{.ResourceName | slackText | jsonString}}. {{end}}{{.Message | slackText | jsonString}}",
				"blocks": [
					{{if .Mention}}{
						"type": "section",
						"text": {
							"type": "mrkdwn",
							"text": "{{.Mention | slackMention | jsonString}}"
						}
					},{{end}}
					{
						"type": "header",
						"text": {
							"type": "plain_text",
							"text": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | jsonString}}{{end}}",
							"emoji": true
						}
					},
					{
						"type": "section",
						"text": {
							"type": "mrkdwn",
							"text": "{{.Message | slackText | jsonString}}"
						}
					},
					{
						"type": "section",
						"fields": [
							{{if le .AlertCount 1}}{{if not .MessageNamesResource}}{"type": "mrkdwn", "text": "*Resource:*\n{{.ResourceName | slackText | jsonString}}"},
							{{with .DetailNode}}{"type": "mrkdwn", "text": "*Node:*\n{{. | slackText | jsonString}}"},{{end}}
							{"type": "mrkdwn", "text": "*Type:*\n{{.Type | alertType | jsonString}}"},{{end}}
							{"type": "mrkdwn", "text": "*Duration:*\n{{.Duration | jsonString}}"},{{end}}
							{"type": "mrkdwn", "text": "*Resolved At:*\n{{.ResolvedAt | jsonString}}"}
						]
					}
				]
			}`,
			Instructions: "1. In Slack, go to Apps > Incoming Webhooks\n2. Add to Slack and choose a channel\n3. Copy the webhook URL and paste it here (format: https://hooks.slack.com/services/...)\n4. Optional: Add a mention in the Mention field (e.g., @channel, @here, <@USER_ID>, <!subteam^ID>)",
		},
		{
			Service:            "teams",
			Label:              "Microsoft Teams",
			MentionPlaceholder: "@General or user email",
			MentionHelp:        "Teams: Use channel names like @General",
			Name:               "Microsoft Teams",
			Description:        "Microsoft Teams webhook",
			URLPattern:         "https://{tenant}.webhook.office.com/webhookb2/{webhook_path}",
			Method:             "POST",
			Headers:            map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"@type": "MessageCard",
				"@context": "http://schema.org/extensions",
				"themeColor": "{{if eq .Level "critical"}}FF0000{{else if eq .Level "warning"}}FFA500{{else}}00FF00{{end}}",
				"summary": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}} - {{.ResourceName | chatText | jsonString}}",
				{{if .Mention}}"text": "{{.Mention | jsonString}}",{{end}}
				"sections": [{
					"activityTitle": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}}",
					"activitySubtitle": "{{.Message | chatText | jsonString}}",
					"facts": [
						{"name": "Resource", "value": "{{.ResourceName | chatText | jsonString}}"},
						{"name": "Node", "value": "{{.Node | chatText | jsonString}}"},
						{"name": "Type", "value": "{{.Type | alertType | jsonString}}"},
						{{if .HasReading}}{"name": "Value", "value": "{{.ValueFormatted | jsonString}}"},
						{"name": "Threshold", "value": "{{.ThresholdFormatted | jsonString}}"},{{end}}
						{"name": "Duration", "value": "{{.Duration | jsonString}}"},
						{"name": "Instance", "value": "{{.Instance | jsonString}}"}
					],
					"markdown": true
				}]{{if .AlertURL}},
				"potentialAction": [{
					"@type": "OpenUri",
					"name": "View in Pulse",
					"targets": [{
						"os": "default",
						"uri": "{{.AlertURL | jsonString}}"
					}]
				}]{{end}}
			}`,
			ResolvedPayloadTemplate: `{
				"@type": "MessageCard",
				"@context": "http://schema.org/extensions",
				"themeColor": "{{if .NotRecovered}}0076D7{{else}}2DC72D{{end}}",
				"summary": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | chatText | jsonString}}{{end}}",
				{{if .Mention}}"text": "{{.Mention | jsonString}}",{{end}}
				"sections": [{
					"activityTitle": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | chatText | jsonString}}{{end}}",
					"activitySubtitle": "{{.Message | chatText | jsonString}}",
					"facts": [
						{{if le .AlertCount 1}}{"name": "Resource", "value": "{{.ResourceName | chatText | jsonString}}"},
						{"name": "Node", "value": "{{.Node | chatText | jsonString}}"},
						{"name": "Type", "value": "{{.Type | alertType | jsonString}}"},
						{"name": "Duration", "value": "{{.Duration | jsonString}}"},{{end}}
						{"name": "Resolved At", "value": "{{.ResolvedAt | jsonString}}"}
					],
					"markdown": true
				}]
			}`,
			Instructions: "1. In Teams channel, click ... > Connectors\n2. Configure Incoming Webhook\n3. Copy the URL and paste it here\n4. Optional: Add a mention in the Mention field (e.g., @General)\n\nNote: Microsoft has deprecated the MessageCard format used here. For new webhooks, choose Teams (Adaptive).",
		},
		{
			Service:     "pagerduty",
			Label:       "PagerDuty",
			Name:        "PagerDuty Events API v2",
			Description: "PagerDuty Events API v2",
			URLPattern:  "https://events.pagerduty.com/v2/enqueue",
			Method:      "POST",
			Headers: map[string]string{
				"Content-Type": "application/json",
				"Accept":       "application/vnd.pagerduty+json;version=2",
			},
			PayloadTemplate: `{
				"routing_key": "{{.CustomFields.routing_key | jsonString}}",
				"event_action": "trigger",
				"dedup_key": "{{.ID | jsonString}}",
				"payload": {
					"summary": "{{if .ResourceName}}{{.ResourceName | jsonString}}{{if and .Node (ne .Node .ResourceName)}} on {{.Node | jsonString}}{{end}}: {{end}}{{.Message | jsonString}}",
					"timestamp": "{{.Timestamp | jsonString}}",
					"severity": "{{if eq .Level "critical"}}critical{{else if eq .Level "warning"}}warning{{else}}info{{end}}",
					"source": "{{if .Node}}{{.Node | jsonString}}{{else if .ResourceName}}{{.ResourceName | jsonString}}{{else}}pulse-monitoring{{end}}",
					"component": "{{.ResourceName | jsonString}}",
					"group": "{{.Type | jsonString}}",
					"class": "{{.Type | jsonString}}",
					"custom_details": {
						"alert_identifier": "{{.ID | jsonString}}",
						"resource_type": "{{.Type | jsonString}}",
						{{if .HasReading}}"current_value": "{{.ValueFormatted | jsonString}}",
						"threshold": "{{.ThresholdFormatted | jsonString}}",{{end}}
						"duration": "{{.Duration | jsonString}}",
						"instance": "{{.Instance | jsonString}}",
						"reason": "{{.Reason | jsonString}}"
					}
				},
				{{if .AlertURL}}"client_url": "{{.AlertURL | jsonString}}",
				"links": [{
					"href": "{{.AlertURL | jsonString}}",
					"text": "View in Pulse"
				}],{{end}}
				"client": "Pulse Monitoring"
			}`,
			ResolvedPayloadTemplate: `{
				"routing_key": "{{.CustomFields.routing_key | jsonString}}",
				"event_action": "resolve",
				"dedup_key": "{{.ID | jsonString}}"
			}`,
			Instructions: "1. In PagerDuty, go to Configuration > Services\n2. Add an integration > Events API V2\n3. Copy the Integration Key\n4. Add the key as a custom field named 'routing_key'\n\nNote: PagerDuty recommends using Events API v2 for new integrations.",
		},
		{
			Service:     "teams-adaptive",
			Label:       "Teams (Adaptive)",
			Name:        "Microsoft Teams (Adaptive Card)",
			Description: "Teams with Adaptive Cards",
			URLPattern:  "https://{tenant}.webhook.office.com/webhookb2/{webhook_path}",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"type": "message",
				"attachments": [{
					"contentType": "application/vnd.microsoft.card.adaptive",
					"content": {
						"type": "AdaptiveCard",
						"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
						"version": "1.4",
						"body": [
							{
								"type": "TextBlock",
								"text": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}}",
								"weight": "Bolder",
								"size": "Large",
								"color": "{{if eq .Level "critical"}}Attention{{else if eq .Level "warning"}}Warning{{else}}Good{{end}}"
							},
							{
								"type": "TextBlock",
								"text": "{{.Message | chatText | jsonString}}",
								"wrap": true,
								"spacing": "Small"
							},
							{
								"type": "FactSet",
								"facts": [
									{"title": "Resource", "value": "{{.ResourceName | chatText | jsonString}}"},
									{"title": "Node", "value": "{{.Node | chatText | jsonString}}"},
									{"title": "Type", "value": "{{.Type | alertType | jsonString}}"},
									{{if .HasReading}}{"title": "Current Value", "value": "{{.ValueFormatted | jsonString}}"},
									{"title": "Threshold", "value": "{{.ThresholdFormatted | jsonString}}"},{{end}}
									{"title": "Duration", "value": "{{.Duration | jsonString}}"}
								]
							}
						]{{if .AlertURL}},
						"actions": [{
							"type": "Action.OpenUrl",
							"title": "View in Pulse",
							"url": "{{.AlertURL | jsonString}}"
						}]{{end}}
					}
				}]
			}`,
			ResolvedPayloadTemplate: `{
				"type": "message",
				"attachments": [{
					"contentType": "application/vnd.microsoft.card.adaptive",
					"content": {
						"type": "AdaptiveCard",
						"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
						"version": "1.4",
						"body": [
							{
								"type": "TextBlock",
								"text": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | chatText | jsonString}}{{end}}",
								"weight": "Bolder",
								"size": "Large",
								"color": "{{if .NotRecovered}}Accent{{else}}Good{{end}}"
							},
							{
								"type": "TextBlock",
								"text": "{{.Message | chatText | jsonString}}",
								"wrap": true,
								"spacing": "Small"
							},
							{
								"type": "FactSet",
								"facts": [
									{{if le .AlertCount 1}}{"title": "Resource", "value": "{{.ResourceName | chatText | jsonString}}"},
									{"title": "Node", "value": "{{.Node | chatText | jsonString}}"},
									{"title": "Type", "value": "{{.Type | alertType | jsonString}}"},
									{"title": "Duration", "value": "{{.Duration | jsonString}}"},{{end}}
									{"title": "Resolved At", "value": "{{.ResolvedAt | jsonString}}"}
								]
							}
						]
					}
				}]
			}`,
			Instructions: "1. In Teams channel, click ... > Connectors\n2. Configure Incoming Webhook\n3. Copy the URL and paste it here\n\nThis uses the modern Adaptive Card format recommended for new implementations.",
		},
		{
			Service:     "pushover",
			Label:       "Pushover",
			Name:        "Pushover",
			Description: "Mobile push notifications",
			URLPattern:  "https://api.pushover.net/1/messages.json",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"token": "{{.CustomFields.token | jsonString}}",
				"user": "{{.CustomFields.user | jsonString}}",
				"title": "{{.Reason | reasonPrefix}}Pulse Alert: {{.Level | title | jsonString}} - {{.ResourceName | jsonString}}",
				"message": "{{.Message | jsonString}}\n\n• Resource: {{.ResourceName | jsonString}}\n{{with .DetailNode}}• Node: {{. | jsonString}}\n{{end}}{{if not .MessageShowsReading}}• Type: {{.Type | alertType | jsonString}}{{if .HasReading}}\n• Value: {{.ValueFormatted | jsonString}}{{end}}\n{{end}}{{if .HasReading}}• Threshold: {{.ThresholdFormatted | jsonString}}\n{{end}}• Duration: {{.Duration | jsonString}}",
				"priority": {{if .CustomFields.priority}}"{{.CustomFields.priority | jsonString}}"{{else}}{{if eq .Level "critical"}}1{{else if eq .Level "warning"}}0{{else}}-1{{end}}{{end}},
				"sound": "{{if .CustomFields.sound}}{{.CustomFields.sound | jsonString}}{{else}}{{if eq .Level "critical"}}siren{{else if eq .Level "warning"}}tugboat{{else}}pushover{{end}}{{end}}",
				{{if .CustomFields.device}}"device": "{{.CustomFields.device | jsonString}}",{{end}}
				{{if .CustomFields.retry}}"retry": "{{.CustomFields.retry | jsonString}}",{{end}}
				{{if .CustomFields.expire}}"expire": "{{.CustomFields.expire | jsonString}}",{{end}}
				"timestamp": "{{.Timestamp | jsonString}}"
			}`,
			ResolvedPayloadTemplate: `{
				"token": "{{.CustomFields.token | jsonString}}",
				"user": "{{.CustomFields.user | jsonString}}",
				"title": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | jsonString}}{{end}}",
				"message": "{{.Message | jsonString}}\n\n{{if le .AlertCount 1}}{{if not .MessageNamesResource}}• Resource: {{.ResourceName | jsonString}}\n{{with .DetailNode}}• Node: {{. | jsonString}}\n{{end}}• Type: {{.Type | alertType | jsonString}}\n{{end}}• Duration: {{.Duration | jsonString}}\n{{end}}• Resolved At: {{.ResolvedAt | jsonString}}",
				"priority": -1,
				"sound": "pushover",
				{{if .CustomFields.device}}"device": "{{.CustomFields.device | jsonString}}",{{end}}
				"timestamp": "{{.Timestamp | jsonString}}"
			}`,
			Instructions: "1. Create an application at https://pushover.net/apps\n2. Copy your Application Token\n3. Get your User Key from your Pushover dashboard\n4. URL: https://api.pushover.net/1/messages.json\n5. Add custom fields:\n   • token: YOUR_APP_TOKEN (required)\n   • user: YOUR_USER_KEY (required)\n   • sound: notification sound (optional, e.g., spacealarm, siren, tugboat)\n   • priority: -2 to 2 (optional, overrides level-based default)\n   • device: specific device name (optional, defaults to all devices)\n   • retry: seconds between emergency retries for priority 2 (optional, default 60, min 30)\n   • expire: seconds before emergency retries stop for priority 2 (optional, default 3600, max 10800)",
		},
		{
			Service:     "gotify",
			Label:       "Gotify",
			Name:        "Gotify",
			Description: "Self-hosted push notifications",
			URLPattern:  "https://{your-gotify-server}/message?token={your-app-token}",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"message": "{{if gt .AlertCount 1}}**{{.Reason | reasonPrefix}}{{if eq .Level "critical"}}CRITICAL{{else if eq .Level "warning"}}WARNING{{else}}INFO{{end}}**: **{{.ResourceName | chatText | jsonString}}**{{with .DetailNode}} on **{{. | chatText | jsonString}}**{{end}}\n\n{{end}}{{.Message | chatText | jsonString}}\n\n**Alert Details:**\n{{if le .AlertCount 1}}- **Resource:** {{.ResourceName | chatText | jsonString}}\n{{with .DetailNode}}- **Node:** {{. | chatText | jsonString}}\n{{end}}{{end}}{{if not .MessageShowsReading}}- **Type:** {{.Type | alertType | jsonString}}{{if .HasReading}}\n- **Current:** {{.ValueFormatted | jsonString}}{{end}}\n{{end}}{{if .HasReading}}- **Threshold:** {{.ThresholdFormatted | jsonString}}\n{{end}}- **Duration:** {{.Duration | jsonString}}{{if .AlertURL}}\n\n[View in Pulse]({{.AlertURL | jsonString}}){{end}}",
				"title": "{{.Reason | reasonPrefix}}{{.ResourceName | jsonString}} - {{.Type | alertType | jsonString}} {{.Level | upper | jsonString}} Alert",
				"priority": {{if eq .Level "critical"}}10{{else if eq .Level "warning"}}5{{else}}2{{end}},
				"extras": {
					"client::display": {
						"contentType": "text/markdown"
					},
					"pulse::alert": {
						"id": "{{.ID | jsonString}}",
						"level": "{{.Level | jsonString}}",
						"type": "{{.Type | jsonString}}",
						"resource_name": "{{.ResourceName | jsonString}}",
						"node": "{{.Node | jsonString}}",
						"value": {{.Value}},
						"threshold": {{.Threshold}},
						"duration": "{{.Duration | jsonString}}",
						"instance": "{{.Instance | jsonString}}",
						"reason": "{{.Reason | jsonString}}"
					}
				}
			}`,
			ResolvedPayloadTemplate: `{
				"message": "{{if gt .AlertCount 1}}**{{if .NotRecovered}}CLOSED{{else}}RESOLVED{{end}}**: **{{.AlertCount}} alerts**\n\n{{end}}{{.Message | chatText | jsonString}}\n\n{{if le .AlertCount 1}}**Details:**\n{{if not .MessageNamesResource}}- **Resource:** {{.ResourceName | chatText | jsonString}}\n{{with .DetailNode}}- **Node:** {{. | chatText | jsonString}}\n{{end}}- **Type:** {{.Type | alertType | jsonString}}\n{{end}}- **Duration:** {{.Duration | jsonString}}\n{{end}}- **Resolved At:** {{.ResolvedAt | jsonString}}",
				"title": "{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{if gt .AlertCount 1}}{{.AlertCount}} alerts{{else}}{{.ResourceName | jsonString}}{{end}}{{if le .AlertCount 1}} - {{.Type | alertType | jsonString}}{{end}}",
				"priority": 2,
				"extras": {
					"client::display": {
						"contentType": "text/markdown"
					},
					"pulse::alert": {
						"id": "{{.ID | jsonString}}",
						"event": "resolved",
						"resource_name": "{{.ResourceName | jsonString}}",
						"node": "{{.Node | jsonString}}",
						"duration": "{{.Duration | jsonString}}",
						"resolved_at": "{{.ResolvedAt | jsonString}}"
					}
				}
			}`,
			Instructions: "1. In Gotify, create a new application\n2. Copy the application token\n3. URL format: https://your-gotify-server/message?token=YOUR_APP_TOKEN\n4. The token must be included in the URL as a parameter",
		},
		{
			Service:     "ntfy",
			Label:       "ntfy",
			Name:        "ntfy.sh",
			Description: "Push notifications via ntfy.sh",
			URLPattern:  "https://ntfy.sh/{topic}",
			Method:      "POST",
			Headers: map[string]string{
				"Content-Type": "text/plain",
				// withNtfyAlertHeaders sets the title, priority and tags for each alert.
			},
			PayloadTemplate: `{{if gt .AlertCount 1}}{{.Reason | reasonPrefix}}{{if eq .Level "critical"}}CRITICAL{{else if eq .Level "warning"}}WARNING{{else}}INFO{{end}}: {{.ResourceName}}{{with .DetailNode}} on {{.}}{{end}}

{{end}}{{.Message}}

Alert Details:
{{if le .AlertCount 1}}- Resource: {{.ResourceName}}
{{with .DetailNode}}- Node: {{.}}
{{end}}{{end}}{{if not .MessageShowsReading}}- Type: {{.Type | alertType}}
{{if .HasReading}}- Current: {{.ValueFormatted}}
{{end}}{{end}}{{if .HasReading}}- Threshold: {{.ThresholdFormatted}}
{{end}}- Duration: {{.Duration}}{{if .AlertURL}}

View in Pulse: {{.AlertURL}}{{end}}`,
			Instructions: "1. Choose a topic name (e.g., 'my-pulse-alerts')\n2. URL format: https://ntfy.sh/YOUR_TOPIC\n   Or for self-hosted: https://your-ntfy-server/YOUR_TOPIC\n3. For authentication, add a custom header:\n   • Header Name: Authorization\n   • Header Value: Bearer YOUR_TOKEN (or Basic base64_encoded_credentials)\n4. Subscribe to the topic in your ntfy app using the same topic name",
		},
		{
			Service:            "mattermost",
			Label:              "Mattermost",
			MentionPlaceholder: "@channel, @all, or @username",
			MentionHelp:        "Mattermost: Use @channel, @all, or @username",
			Name:               "Mattermost Incoming Webhook",
			Description:        "Mattermost incoming webhook",
			URLPattern:         "https://{your-mattermost-server}/hooks/{webhook_id}",
			Method:             "POST",
			Headers:            map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"username": "Pulse Monitoring",
				"icon_url": "https://raw.githubusercontent.com/rcourtman/Pulse/main/frontend-modern/public/android-chrome-192x192.png",
				"text": "{{if .Mention}}{{.Mention | jsonString}}\n\n{{end}}{{if eq .Level "critical"}}:rotating_light: **{{.Reason | reasonPrefix}}CRITICAL ALERT**{{else if eq .Level "warning"}}:warning: **{{.Reason | reasonPrefix}}WARNING ALERT**{{else}}:information_source: **{{.Reason | reasonPrefix}}INFO**{{end}}\n\n**{{.ResourceName | chatText | jsonString}}**{{if and .Node (ne .Node .ResourceName)}} on **{{.Node | chatText | jsonString}}**{{end}}\n\n{{.Message | chatText | jsonString}}\n\n| Detail | Value |\n|:-------|:------|\n| Resource | {{.ResourceName | chatText | tableText | jsonString}} |\n| Node | {{.Node | chatText | tableText | jsonString}} |\n| Type | {{.Type | alertType | jsonString}} |{{if .HasReading}}\n| Current | {{.ValueFormatted | jsonString}} |\n| Threshold | {{.ThresholdFormatted | jsonString}} |{{end}}\n| Duration | {{.Duration | jsonString}} |{{if .AlertURL}}\n\n[View in Pulse]({{.AlertURL | jsonString}}){{end}}"
			}`,
			ResolvedPayloadTemplate: `{
				"username": "Pulse Monitoring",
				"icon_url": "https://raw.githubusercontent.com/rcourtman/Pulse/main/frontend-modern/public/android-chrome-192x192.png",
				"text": "{{if .Mention}}{{.Mention | jsonString}}\n\n{{end}}{{if .NotRecovered}}:arrow_right:{{else}}:white_check_mark:{{end}} **{{if .NotRecovered}}CLOSED{{else}}RESOLVED{{end}}**\n\n{{if gt .AlertCount 1}}**{{.AlertCount}} alerts**{{else}}**{{.ResourceName | chatText | jsonString}}**{{if and .Node (ne .Node .ResourceName)}} on **{{.Node | chatText | jsonString}}**{{end}}{{end}}\n\n{{.Message | chatText | jsonString}}\n\n| Detail | Value |\n|:-------|:------|\n{{if le .AlertCount 1}}| Resource | {{.ResourceName | chatText | tableText | jsonString}} |\n| Node | {{.Node | chatText | tableText | jsonString}} |\n| Type | {{.Type | alertType | jsonString}} |\n| Duration | {{.Duration | jsonString}} |\n{{end}}| Resolved At | {{.ResolvedAt | jsonString}} |"
			}`,
			Instructions: "1. In Mattermost, go to Integrations > Incoming Webhooks\n2. Create a new webhook and select the channel\n3. Copy the webhook URL and paste it here\n\nNote: This template uses Markdown formatting which is fully supported by Mattermost.",
		},
		{
			Service:     "halopsa",
			Label:       "HaloPSA",
			Name:        "HaloPSA Ticket Webhook",
			Description: "Create and update HaloPSA service tickets with client and resource context",
			URLPattern:  "https://{your-tenant}.halopsa.com/api/tickets",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"summary": "{{if .TenantName}}[{{.TenantName | jsonString}}] {{end}}Pulse {{.Level | title | jsonString}}: {{.ResourceName | jsonString}} ({{.Type | jsonString}})",
				"details": "{{with .Reason | reasonSentence}}{{.}}\n\n{{end}}{{.Message | jsonString}}\n\nResource: {{.ResourceName | jsonString}}\nNode: {{.Node | jsonString}}\nType: {{.Type | jsonString}}{{if .HasReading}}\nValue: {{.ValueFormatted | jsonString}} (threshold {{.ThresholdFormatted | jsonString}}){{end}}\nDuration: {{.Duration | jsonString}}\nAlert ID: {{.ID | jsonString}}{{if .AlertURL}}\nPulse URL: {{.AlertURL | jsonString}}{{end}}",
				"priority_id": {{if eq .Level "critical"}}1{{else if eq .Level "warning"}}2{{else}}3{{end}},
				"event": "{{.Event | jsonString}}",
				"reason": "{{.Reason | jsonString}}",
				"pulse_alert_id": "{{.ID | jsonString}}",
				"pulse_message_key": "{{.MessageKey | jsonString}}",
				"pulse_level": "{{.Level | jsonString}}",
				"pulse_resource": "{{.ResourceName | jsonString}}",
				"pulse_node": "{{.Node | jsonString}}",{{if .TenantID}}
				"client_id": "{{.TenantID | jsonString}}",
				"client_name": "{{.TenantName | jsonString}}",{{end}}
				"timestamp": "{{.Timestamp | jsonString}}",
				"source": "pulse-monitoring"
			}`,
			ResolvedPayloadTemplate: `{
				"summary": "{{if .TenantName}}[{{.TenantName | jsonString}}] {{end}}{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{.ResourceName | jsonString}} ({{.Type | jsonString}})",
				"details": "{{.Message | jsonString}}\n\nResource: {{.ResourceName | jsonString}}\nNode: {{.Node | jsonString}}\nDuration: {{.Duration | jsonString}}\nResolved At: {{.ResolvedAt | jsonString}}\nAlert ID: {{.ID | jsonString}}{{if .AlertURL}}\nPulse URL: {{.AlertURL | jsonString}}{{end}}",
				"event": "resolved",
				"resolved": true,
				"not_recovered": {{.NotRecovered}},
				"pulse_alert_id": "{{.ID | jsonString}}",
				"pulse_message_key": "{{.MessageKey | jsonString}}",
				"pulse_resource": "{{.ResourceName | jsonString}}",
				"pulse_node": "{{.Node | jsonString}}",{{if .TenantID}}
				"client_id": "{{.TenantID | jsonString}}",
				"client_name": "{{.TenantName | jsonString}}",{{end}}
				"resolved_at": "{{.ResolvedAt | jsonString}}",
				"timestamp": "{{.Timestamp | jsonString}}",
				"source": "pulse-monitoring"
			}`,
			Instructions: "1. In HaloPSA, create an Incoming Webhook or API application with ticket permissions\n2. Paste your HaloPSA webhook or /api/tickets URL above\n3. Add an Authorization custom header (Bearer YOUR_TOKEN) or your runbook secret header\n4. Pulse tags each payload with client_id and client_name when sent from a client workspace so HaloPSA rules can map tickets to the right customer",
		},
		{
			Service:     "connectwise",
			Label:       "ConnectWise PSA",
			Name:        "ConnectWise Manage Ticket Webhook",
			Description: "Create and update ConnectWise PSA service tickets with client and resource context",
			URLPattern:  "https://{region}.myconnectwise.net/v4_6_release/apis/3.0/service/tickets",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"summary": "{{if .TenantName}}[{{.TenantName | jsonString}}] {{end}}Pulse {{.Level | title | jsonString}}: {{.ResourceName | jsonString}} ({{.Type | jsonString}})",
				"initialDescription": "{{with .Reason | reasonSentence}}{{.}}\n\n{{end}}{{.Message | jsonString}}\n\nResource: {{.ResourceName | jsonString}}\nNode: {{.Node | jsonString}}\nType: {{.Type | jsonString}}{{if .HasReading}}\nValue: {{.ValueFormatted | jsonString}} (threshold {{.ThresholdFormatted | jsonString}}){{end}}\nDuration: {{.Duration | jsonString}}\nAlert ID: {{.ID | jsonString}}{{if .AlertURL}}\nPulse URL: {{.AlertURL | jsonString}}{{end}}",
				"severity": "{{if eq .Level "critical"}}High{{else if eq .Level "warning"}}Medium{{else}}Low{{end}}",
				"impact": "{{if eq .Level "critical"}}High{{else}}Medium{{end}}",
				"priority": {
					"name": "{{if eq .Level "critical"}}Priority 1 - Emergency Response{{else if eq .Level "warning"}}Priority 2 - Quick Response{{else}}Priority 3 - Normal Response{{end}}"
				},
				"source": {
					"name": "Pulse Monitoring"
				},{{if .TenantName}}
				"company": {
					"name": "{{.TenantName | jsonString}}"
				},{{end}}
				"event": "{{.Event | jsonString}}",
				"reason": "{{.Reason | jsonString}}",
				"pulse_alert_id": "{{.ID | jsonString}}",
				"pulse_message_key": "{{.MessageKey | jsonString}}",{{if .TenantID}}
				"tenant_id": "{{.TenantID | jsonString}}",{{end}}
				"timestamp": "{{.Timestamp | jsonString}}"
			}`,
			ResolvedPayloadTemplate: `{
				"summary": "{{if .TenantName}}[{{.TenantName | jsonString}}] {{end}}{{if .NotRecovered}}Closed{{else}}Resolved{{end}}: {{.ResourceName | jsonString}} ({{.Type | jsonString}})",
				"initialDescription": "{{.Message | jsonString}}\n\nResource: {{.ResourceName | jsonString}}\nNode: {{.Node | jsonString}}\nDuration: {{.Duration | jsonString}}\nResolved At: {{.ResolvedAt | jsonString}}\nAlert ID: {{.ID | jsonString}}{{if .AlertURL}}\nPulse URL: {{.AlertURL | jsonString}}{{end}}",
				"event": "resolved",
				"resolved": true,
				"not_recovered": {{.NotRecovered}},
				"source": {
					"name": "Pulse Monitoring"
				},{{if .TenantName}}
				"company": {
					"name": "{{.TenantName | jsonString}}"
				},{{end}}
				"pulse_alert_id": "{{.ID | jsonString}}",
				"pulse_message_key": "{{.MessageKey | jsonString}}",{{if .TenantID}}
				"tenant_id": "{{.TenantID | jsonString}}",{{end}}
				"resolved_at": "{{.ResolvedAt | jsonString}}",
				"timestamp": "{{.Timestamp | jsonString}}"
			}`,
			Instructions: "1. In ConnectWise PSA, create an API Member and generate Public and Private API keys, or configure an alert intake webhook URL\n2. Add custom headers for Authorization (Basic base64(company+publicKey:privateKey)) and clientId (your ConnectWise Client ID)\n3. Paste your service tickets or intake URL above\n4. Pulse populates company.name and tenant_id automatically from client workspaces so tickets route to the right client board",
		},
		{
			Service:     "generic",
			Label:       "Generic",
			Name:        "Generic JSON Webhook",
			Description: "Custom webhook endpoint",
			URLPattern:  "",
			Method:      "POST",
			Headers:     map[string]string{"Content-Type": "application/json"},
			PayloadTemplate: `{
				"event": "{{.Event | jsonString}}",
				"reason": "{{.Reason | jsonString}}",
				"alert": {
					"id": "{{.ID | jsonString}}",
					"message_key": "{{.MessageKey | jsonString}}",
					"level": "{{.Level | jsonString}}",
					"type": "{{.Type | jsonString}}",
					"resource_type": "{{.ResourceType | jsonString}}",
					"resource_name": "{{.ResourceName | jsonString}}",
					"node": "{{.Node | jsonString}}",
					"node_display_name": "{{.NodeDisplayName | jsonString}}",
					"message": "{{.Message | jsonString}}",
					"value": {{.Value}},
					"value_formatted": "{{.ValueFormatted | jsonString}}",
					"threshold": {{.Threshold}},
					"threshold_formatted": "{{.ThresholdFormatted | jsonString}}",
					"start_time": "{{.StartTime | jsonString}}",
					"duration": "{{.Duration | jsonString}}"
				},{{if .TenantID}}
				"tenant": {
					"id": "{{.TenantID | jsonString}}",
					"name": "{{.TenantName | jsonString}}"
				},{{end}}
				"timestamp": "{{.Timestamp | jsonString}}",
				"source": "pulse-monitoring"
			}`,
			ResolvedPayloadTemplate: `{
				"event": "resolved",
				"alert": {
					"id": "{{.ID | jsonString}}",
					"message_key": "{{.MessageKey | jsonString}}",
					"type": "{{.Type | jsonString}}",
					"resource_type": "{{.ResourceType | jsonString}}",
					"resource_name": "{{.ResourceName | jsonString}}",
					"node": "{{.Node | jsonString}}",
					"node_display_name": "{{.NodeDisplayName | jsonString}}",
					"message": "{{.Message | jsonString}}",
					"start_time": "{{.StartTime | jsonString}}",
					"duration": "{{.Duration | jsonString}}"
				},{{if .TenantID}}
				"tenant": {
					"id": "{{.TenantID | jsonString}}",
					"name": "{{.TenantName | jsonString}}"
				},{{end}}
				"resolved_at": "{{.ResolvedAt | jsonString}}",
				"timestamp": "{{.Timestamp | jsonString}}",
				"source": "pulse-monitoring"
			}`,
			Instructions: "Configure with your custom webhook endpoint",
		},
	}
}
