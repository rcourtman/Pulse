package notifications

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Delivery errors carry text from mail servers and proxies in any encoding.
func FuzzDiagnosticRedaction(f *testing.F) {
	f.Add("535 \xb5\xc7\xc2\xbc\xb5\xc7\xc2\xbc see ", "token=secret")
	f.Add("ȺȺȺȺ HTTPS://", "a%zz")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, before, after string) {
		message := before + " https://hooks.example/help?token=s3cr3tVALUE " + after
		for _, redact := range []func(string) string{RedactWebhookDiagnosticSecrets, RedactWebhookDiagnosticForReader} {
			if got := redact(message); strings.Contains(got, "s3cr3tVALUE") && !strings.Contains(before+after, "s3cr3tVALUE") {
				t.Fatalf("redacted %q = %q", message, got)
			}
			redact(before)
		}
	})
}

// Templates can render any JSON, and trimming must not break it.
func FuzzFittedPayloadsStayValid(f *testing.F) {
	for _, s := range []string{
		`{"embeds":[{"title":"a","description":"b","fields":[{"name":"n","value":"v"}],"footer":{"text":"x"}}],"content":"c"}`,
		`{"text":"a","blocks":[{"type":"section","text":{"type":"mrkdwn","text":"&amp;"},"fields":[{"type":"mrkdwn","text":"x"}]},{"type":"context","elements":[{"type":"mrkdwn","text":"y"}]},{"type":"header","text":{"type":"plain_text","text":"h"}}]}`,
		`{"payload":{"summary":"s","source":"","severity":"x","timestamp":"bad"},"dedup_key":"k","links":[{"href":"x"}],"routing_key":"r","event_action":"trigger"}`,
		`{"message":"m","title":"t","timestamp":"1e99","priority":"2","retry":"0","expire":99999999999999999999,"url":"u"}`,
		`{"@type":"MessageCard","summary":"","sections":[{"facts":[{"name":"n","value":"v"}],"activityTitle":"t"}],"potentialAction":[{}]}`,
		`{"type":"message","attachments":[{"content":{"type":"AdaptiveCard","body":[{"type":"TextBlock","text":"t"}],"actions":[{"type":"Action.OpenUrl","url":"x"}]}}]}`,
		`{"text":"<b>x</b> &lt;","attachments":[{"text":"a","fields":[{"title":"t","value":"v"}]}]}`,
	} {
		f.Add([]byte(s), uint16(0))
		f.Add([]byte(s), uint16(40000))
	}
	f.Fuzz(func(t *testing.T, payload []byte, grow uint16) {
		if grow > 0 {
			payload = []byte(strings.Replace(string(payload), `"t`, `"`+strings.Repeat("é&<", int(grow))+"t", 1))
		}
		valid := json.Valid(payload)
		for name, fit := range map[string]func([]byte) []byte{"discord": fitDiscordPayload, "slack": fitSlackPayload, "pagerduty": fitPagerDutyPayload, "pushover": fitPushoverPayload, "teams": fitTeamsPayload, "adaptive": fitTeamsAdaptivePayload, "mattermost": fitMattermostPayload, "gotify": fitGotifyPayload} {
			if got := fit(payload); valid && !json.Valid(got) {
				t.Fatalf("%s: %q became invalid JSON %q", name, payload, got)
			}
		}
		fitNtfyBody(payload)
		_, _ = telegramVisibleUnits(payload)
	})
}

// Custom templates must neither stop Pulse nor run without end.
func FuzzCustomWebhookTemplate(f *testing.F) {
	for _, s := range []string{
		`{"text":"{{.Message}} {{printf "%.1f" .Value}}"}`,
		`{{range .Alerts}}{{.ID}}{{end}}{{title .Level}}{{upper .Node}}`,
		`{{define "a"}}{{template "a"}}{{end}}{{template "a"}}`,
		`{{printf "%999999999d" 1}}{{index .Metadata "x"}}{{slice .Message 1 2}}`,
		`{{range $i, $c := .Message}}{{$c}}{{end}}{{(index .Alerts 0).StartTime.Format "2006"}}`,
		`{{urlquery .Message}}{{js .}}{{html .}}{{len .Alerts}}{{call .Message}}{{break}}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, source string) {
		start := time.Now()
		tmpl, err := parseCustomWebhookTemplate("t", source)
		if err == nil {
			_, _ = executeWebhookTemplate(tmpl, WebhookPayloadData{Message: "hello", Level: "warning", Value: 1.5, Metadata: map[string]any{"x": []any{1, "y"}}})
		}
		_, _ = renderWebhookURL("https://x.example/"+source, WebhookPayloadData{Message: "a b"})
		if took := time.Since(start); took > 8*time.Second {
			t.Fatalf("took %s", took)
		}
	})
}
