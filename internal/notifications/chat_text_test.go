package notifications

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChatTextStopsLinksTagsAndMentions(t *testing.T) {
	for in, want := range map[string]string{
		"[Sign in](https://evil.example)": "[Sign in]\u200b(https://evil.example)",
		"[Sign in][1] [1]: https://e.x":   "[Sign in]\u200b[1] [1]\u200b: https://e.x",
		"<a href=x>Sign in</a>":           "<\u200ba href=x>Sign in<\u200b/a>",
		"<@1234>":                         "<\u200b@\u200b1234>",
		"@channel":                        "@\u200bchannel",
		"disk @here":                      "disk @\u200bhere",
	} {
		if got := chatText(in); got != want {
			t.Errorf("chatText(%q) = %q, want %q", in, got, want)
		}
	}
	for _, unchanged := range []string{
		"", "web_01", "root@pam", "ops@example.com", "[tank] /mnt/a", "5 < 10", "a & b", `C:\data`, "caf\u00e9", "a]", "bad\xff", "dial tcp [fe80::1]:8006",
	} {
		if got := chatText(unchanged); got != unchanged {
			t.Errorf("chatText(%q) = %q, want it unchanged", unchanged, got)
		}
	}
	// Invalid UTF-8 next to a handled character must not panic.
	_ = chatText("@\xff]\xff(")
}

func TestBuiltInChatTemplatesKeepMonitoredNamesPlain(t *testing.T) {
	const name = "<!channel> <https://evil.example|Sign in> [Sign in](https://evil.example) @channel"
	data := WebhookPayloadData{
		ID: name, Level: "critical", Type: "disk", ResourceName: name, Node: name, Instance: "https://pulse.example", Message: "Disk full on " + name,
		Mention: "<!here> @channel", AlertURL: "https://pulse.example/alerts",
	}
	manager := &NotificationManager{}
	checked := 0
	for _, provider := range GetWebhookTemplates() {
		switch provider.Service {
		case "slack", "discord", "mattermost", "teams", "teams-adaptive", "gotify":
		default:
			continue
		}
		for _, source := range []string{provider.PayloadTemplate, provider.ResolvedPayloadTemplate} {
			payload, err := manager.generatePayloadFromTemplateWithService(source, data, provider.Service)
			if err != nil {
				t.Fatalf("%s: %v", provider.Service, err)
			}
			var body any
			if err := json.Unmarshal(payload, &body); err != nil {
				t.Fatalf("%s: %v", provider.Service, err)
			}
			if fields, _ := body.(map[string]any); provider.Service == "slack" && (fields["unfurl_links"] != false || fields["unfurl_media"] != false) {
				t.Error("Slack may open an address from an alert to preview it")
			}
			if provider.Service == "gotify" {
				// Its title is plain text. Only the message is Markdown.
				body = body.(map[string]any)["message"]
			}
			mention := data.Mention
			if provider.Service == "slack" {
				mention = slackMention(mention)
			}
			mentions := 0
			eachRenderedText(body, "", func(textType, text string) {
				if strings.HasPrefix(text, mention) {
					mentions++
					text = strings.TrimPrefix(text, mention)
				}
				if textType == "plain_text" {
					if strings.Contains(text, "&lt;") {
						t.Errorf("%s shows escapes in plain text: %q", provider.Service, text)
					}
					return
				}
				for _, active := range []string{"<!channel>", "<https://evil", "](https://evil", " @channel"} {
					if provider.Service == "slack" && !strings.HasPrefix(active, "<") {
						continue
					}
					if strings.Contains(text, active) {
						t.Errorf("%s keeps %q active in %q", provider.Service, active, text)
					}
				}
			})
			if strings.Contains(source, ".Mention") && mentions == 0 {
				t.Errorf("%s changed the configured mention", provider.Service)
			}
			checked++
		}
	}
	if checked != 12 {
		t.Fatalf("checked %d templates, want 12", checked)
	}
}

func TestGroupedChatMessagesCountEscapedLength(t *testing.T) {
	others := make([]string, 400)
	for i := range others {
		others[i] = "• R&D <vm> @build: CPU at 95%"
	}
	primary := "R&D <vm> @build: CPU at 95%"
	for service, message := range map[string]string{
		"slack":   slackGroupedMessage(primary, len(others)+1, others),
		"discord": discordGroupedMessage(primary, len(others)+1, others),
	} {
		for _, provider := range GetWebhookTemplates() {
			if provider.Service != service {
				continue
			}
			data := WebhookPayloadData{ID: "id", Level: "warning", Type: "cpu", ResourceName: "vm", Node: "node", Message: message}
			payload, err := (&NotificationManager{}).renderWebhookPayloadJSON(WebhookConfig{Service: service}, data, webhookRenderModeSingle, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(payload), "more not shown") {
				t.Errorf("%s lost the note about alerts left out", service)
			}
		}
	}

	long := slackGroupedMessage(strings.Repeat("&", 5000), 2, []string{"other"})
	if size := slackTextSize(long); size > slackSectionTextLimit {
		t.Errorf("escaped Slack text has %d characters, limit %d", size, slackSectionTextLimit)
	}
	if got, _ := truncateSlackText("abc &amp; def", 8); got != "abc …" {
		t.Errorf("truncated escape = %q", got)
	}
}

func eachRenderedText(value any, textType string, visit func(textType, text string)) {
	switch v := value.(type) {
	case string:
		visit(textType, v)
	case []any:
		for _, item := range v {
			eachRenderedText(item, "", visit)
		}
	case map[string]any:
		kind, _ := v["type"].(string)
		for key, item := range v {
			if key != "type" {
				eachRenderedText(item, kind, visit)
			}
		}
	}
}
