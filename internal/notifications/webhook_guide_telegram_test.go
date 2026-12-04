package notifications

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func webhookGuideTelegramTemplate(t *testing.T) string {
	t.Helper()
	sections := strings.SplitN(webhookGuide(t), "### Telegram formatting and long messages", 2)
	require.Len(t, sections, 2)
	section := strings.SplitN(sections[1], "\n## ", 2)[0]
	block := regexp.MustCompile("(?s)```json\\n(.*?)\\n```").FindStringSubmatch(section)
	require.Len(t, block, 2)
	return block[1]
}

// The guide's copyable Generic template for Telegram HTML must keep alert text
// as text through the real sender, including the underscore that broke #4332.
func TestWebhookGuideTelegramHTMLTemplateEscapesAlertText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, resource, message string }{
		{"underscore", "pve1", `Connection 'pve1' is unreachable: poll_nodes failed on pve1`},
		{"markup", "host<b>&co", `Value <script> & "quoted" 'single' *bold* _italic_`},
		{"multiline-backslash", "nas\\01", "first line\nsecond \\ line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, webhook, requests := webhookGuideSender(t, webhookGuideTelegramTemplate(t))
			alert := &alerts.Alert{ID: "synthetic-telegram", ResourceName: tc.resource,
				Level: alerts.AlertLevelCritical, Message: tc.message}
			require.NoError(t, manager.sendGroupedWebhook(webhook, []*alerts.Alert{alert}))
			request, _ := webhookGuideRead(t, requests)
			var payload map[string]string
			require.NoError(t, json.Unmarshal([]byte(request.body), &payload))
			require.Len(t, payload, 3, "alert text must not add JSON members")
			require.Equal(t, "123456789", payload["chat_id"])
			require.Equal(t, "HTML", payload["parse_mode"])
			want := "<b>Critical: " + html.EscapeString(tc.resource) + "</b>\n" + html.EscapeString(tc.message)
			require.Equal(t, want, payload["text"])

			// Only the template's own <b> tag may remain as markup.
			inner := strings.TrimPrefix(payload["text"], "<b>")
			inner = strings.Replace(inner, "</b>", "", 1)
			require.NotContains(t, inner, "<")
			require.NotContains(t, inner, ">")
		})
	}
}
