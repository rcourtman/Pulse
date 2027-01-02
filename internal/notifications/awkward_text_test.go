package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// Names and messages come from the monitored machine, so any of these can turn
// up in an alert. None may cost the alert, or the others grouped with it.
var awkwardTexts = []struct{ name, text string }{
	{"quotes", `disk "main" can't 'mount'`},
	{"backslashes", `C:\new\table\u00zz\`},
	{"line breaks", "first\r\nsecond\n\n\tthird"},
	{"markdown", "poll_nodes *bold _it ~~x~~ `code` ```[a](b) # > - + = | {x} . !"},
	{"html", `<b>&amp;</i><script>alert(1)</script><!-- & &lt; &#x;`},
	{"mentions", "@everyone @here <!channel> <@U1> <@&2>"},
	{"emoji", "\U0001F468\u200d\U0001F469\u200d\U0001F467 \U0001F525 é 路径 \u2028 \u202e"},
	{"template", `{{.ID}} {{"x"}} ${x} %s %!d(MISSING) 100%`},
	{"controls", "a\x00b\x01c\x1b[31md\x7f"},
	{"long", strings.Repeat("long text & <more> ", 400)},
	{"long emoji", strings.Repeat("\U0001F525", 5000)},
	{"pipes", "Web | prod |"},
	{"empty", ""},
	{"spaces", " \t\n "},
}

func awkwardAlert(id, text string) *alerts.Alert {
	return &alerts.Alert{ID: id, Type: "disk", Level: "critical", ResourceID: "r:" + text, ResourceName: text, Node: text,
		NodeDisplayName: text, Instance: text, Message: text, Value: 91.2, Threshold: 90, StartTime: time.Now().Add(-time.Minute),
		Metadata: map[string]interface{}{"resourceType": text}}
}

type awkwardEvent struct {
	name     string
	resolved bool
	list     []*alerts.Alert
}

func awkwardEvents(text string) []awkwardEvent {
	var events []awkwardEvent
	for _, name := range []string{"firing", reasonReminder, reasonEscalation, "resolved"} {
		for _, size := range []int{1, 3, 20} {
			var list []*alerts.Alert
			for i := range size {
				alert := awkwardAlert(fmt.Sprintf("disk-%d-%.40s", i, text), text)
				if name == reasonReminder || name == reasonEscalation {
					alert.NotificationReason = name
				}
				list = append(list, alert)
			}
			events = append(events, awkwardEvent{fmt.Sprintf("%s/%d", name, size), name == "resolved", list})
		}
	}
	return events
}

type receivedRequest struct {
	query  url.Values
	header http.Header
	body   string
}

// awkwardReceiver returns a manager and a function that sends one message to a
// local receiver and returns the request it got.
func awkwardReceiver(t *testing.T) (*NotificationManager, string, *receivedRequest) {
	t.Helper()
	got := new(receivedRequest)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*got = receivedRequest{r.URL.Query(), r.Header, string(body)}
	}))
	t.Cleanup(server.Close)
	manager := &NotificationManager{webhookClient: server.Client(), publicURL: "https://pulse.example.test"}
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	return manager, server.URL, got
}

func sendAwkward(manager *NotificationManager, webhook WebhookConfig, event awkwardEvent) error {
	webhook.Enabled = true
	manager.webhookRateLimits = make(map[string]*webhookRateLimit)
	if event.resolved {
		return manager.sendResolvedWebhook(webhook, event.list, time.Now())
	}
	return manager.sendGroupedWebhook(webhook, event.list)
}

func textUpTo(value any, limit int) error {
	text, ok := value.(string)
	if n := utf8.RuneCountInString(text); !ok || strings.TrimSpace(text) == "" || n > limit {
		return fmt.Errorf("text must have 1 to %d characters, got %d", limit, n)
	}
	return nil
}

var telegramEntity = regexp.MustCompile(`&(lt|gt|amp|quot|#[0-9]+|#x[0-9a-fA-F]+);`)

// telegramHTML applies the Bot API's rules: known tags, properly nested, and
// every other <, > and & written as an entity.
func telegramHTML(text string) error {
	var open []string
	plain := strings.Builder{}
	for text != "" {
		i := strings.IndexAny(text, "<>&")
		if i < 0 {
			plain.WriteString(text)
			break
		}
		plain.WriteString(text[:i])
		text = text[i:]
		if text[0] == '&' {
			entity := telegramEntity.FindStringIndex(text)
			if entity == nil || entity[0] != 0 {
				return fmt.Errorf("bare & at %.30q", text)
			}
			plain.WriteString(html.UnescapeString(text[:entity[1]]))
			text = text[entity[1]:]
			continue
		}
		tag, rest, found := strings.Cut(text, ">")
		if text[0] == '>' || !found {
			return fmt.Errorf("bare bracket at %.30q", text)
		}
		text = rest
		switch {
		case tag == "<b" || strings.HasPrefix(tag, `<a href="`):
			open = append(open, tag[1:2])
		case len(open) > 0 && tag == "</"+open[len(open)-1]:
			open = open[:len(open)-1]
		default:
			return fmt.Errorf("unexpected tag %.30q", tag)
		}
	}
	if units := len(utf16.Encode([]rune(plain.String()))); len(open) > 0 || units == 0 || units > 4096 {
		return fmt.Errorf("%d open tags, %d units", len(open), units)
	}
	return nil
}

// checkAwkwardBody applies the documented limits of each service.
func checkAwkwardBody(service, body string) error {
	if !utf8.ValidString(body) {
		return fmt.Errorf("body is not UTF-8")
	}
	if service == "ntfy" {
		if len(body) == 0 || len(body) > 4096 {
			return fmt.Errorf("ntfy body has %d bytes", len(body))
		}
		return nil
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return err
	}
	switch service {
	case "telegram":
		return telegramHTML(v["text"].(string))
	case "slack":
		if strings.Contains(body, "<!") || strings.Contains(body, "<@") {
			return fmt.Errorf("a name can mention people")
		}
		for _, raw := range v["blocks"].([]any) {
			block := raw.(map[string]any)
			limit := 3000
			if block["type"] == "header" {
				limit = 150
			}
			if text, ok := block["text"].(map[string]any); ok {
				if err := textUpTo(text["text"], limit); err != nil {
					return err
				}
			}
			fields, _ := block["fields"].([]any)
			if len(fields) > 10 {
				return fmt.Errorf("%d fields", len(fields))
			}
			for _, field := range fields {
				if err := textUpTo(field.(map[string]any)["text"], 2000); err != nil {
					return err
				}
			}
		}
	case "discord":
		total := 0
		for _, raw := range v["embeds"].([]any) {
			embed := raw.(map[string]any)
			if err := textUpTo(embed["title"], 256); err != nil {
				return err
			}
			if description, _ := embed["description"].(string); utf8.RuneCountInString(description) > 4096 {
				return fmt.Errorf("description too long")
			}
			for _, raw := range embed["fields"].([]any) {
				field := raw.(map[string]any)
				if err := textUpTo(field["value"], 1024); err != nil {
					return fmt.Errorf("%v: %w", field["name"], err)
				}
			}
			total += discordEmbedTextLength([]any{embed})
		}
		if total > 6000 {
			return fmt.Errorf("%d characters in embeds", total)
		}
	case "teams", "teams-adaptive":
		if len(body) > 28*1024 {
			return fmt.Errorf("%d bytes", len(body))
		}
	case "mattermost":
		if err := textUpTo(v["text"], 16383); err != nil {
			return err
		}
		table := v["text"].(string)
		if strings.HasSuffix(table, "…") {
			return nil // cut to the limit
		}
		for _, row := range strings.Split(table[strings.LastIndex(table, "| Detail | Value |"):], "\n") {
			if row == "" || strings.HasPrefix(row, "[View in Pulse]") {
				continue
			}
			if !strings.HasPrefix(row, "|") || !strings.HasSuffix(row, "|") || strings.Count(strings.ReplaceAll(row, `\|`, ""), "|") != 3 {
				return fmt.Errorf("broken table row %.60q", row)
			}
		}
	case "gotify":
		return textUpTo(v["message"], 1<<20)
	case "pushover":
		if err := textUpTo(v["title"], 250); err != nil {
			return err
		}
		return textUpTo(v["message"], 1024)
	case "pagerduty":
		if payload, ok := v["payload"].(map[string]any); ok {
			if err := textUpTo(payload["summary"], 1024); err != nil {
				return err
			}
			if err := textUpTo(payload["source"], 1<<20); err != nil {
				return err
			}
		}
		return textUpTo(v["dedup_key"], 255)
	case "connectwise":
		return textUpTo(v["summary"], 100)
	}
	return nil
}

func TestAwkwardTextInBuiltInWebhooks(t *testing.T) {
	t.Parallel()
	manager, server, got := awkwardReceiver(t)
	for _, tmpl := range GetWebhookTemplates() {
		for _, tc := range awkwardTexts {
			for _, event := range awkwardEvents(tc.text) {
				webhook := WebhookConfig{Service: tmpl.Service, URL: server, CustomFields: map[string]string{"token": "t", "user": "u", "routing_key": "k"}}
				batches := [][]*alerts.Alert{event.list}
				if tmpl.Service == "telegram" {
					webhook.URL += "/bot/sendMessage?chat_id=-1"
					kind := eventAlert
					if event.resolved {
						kind = eventResolved
					}
					batches = telegramAlertBatches(event.list, kind)
				}
				for _, batch := range batches {
					*got = receivedRequest{}
					err := sendAwkward(manager, webhook, awkwardEvent{resolved: event.resolved, list: batch})
					if err == nil {
						err = checkAwkwardBody(tmpl.Service, got.body)
					}
					if title := got.header.Get("Title"); err == nil && !utf8.ValidString(title) {
						err = fmt.Errorf("title header is not UTF-8")
					}
					if err != nil {
						t.Errorf("%s/%s/%s: %v", tmpl.Service, tc.name, event.name, err)
						break
					}
				}
			}
		}
	}
}

func TestAwkwardTextInCustomTemplatesAndURLs(t *testing.T) {
	t.Parallel()
	manager, server, got := awkwardReceiver(t)
	for _, template := range []string{
		`{"m":"{{.Message | jsonString}}","n":"{{.ResourceName | jsonString}}"}`,
		`{"m":"{{.Message}}","n":"{{.ResourceName}}"}`,
		`{"m":"{{.Message | jsonString}}","n":"{{.ResourceName}}"}`,
		`{"m":{{printf "%s" .Message | printf "%s" | jsonString | printf "\"%s\""}},"n":"{{with .ResourceName}}{{.}}{{end}}"}`,
		`{"m":"{{.Message}}","n":"{{(index .Alerts 0).ResourceName}}"}`,
	} {
		for _, tc := range awkwardTexts {
			for _, event := range awkwardEvents(tc.text) {
				var body struct{ M, N string }
				err := sendAwkward(manager, WebhookConfig{Service: "generic", URL: server, Template: template}, event)
				if err == nil {
					err = json.Unmarshal([]byte(got.body), &body)
				}
				want := tc.text
				if err == nil && (!utf8.ValidString(got.body) || body.N != want || !strings.Contains(body.M, want)) {
					err = fmt.Errorf("receiver read %.60q", body.N)
				}
				if err != nil {
					t.Errorf("%s: %s/%s: %v", template, tc.name, event.name, err)
				}
			}
		}
	}
	for _, target := range []string{"/{{.ResourceName | urlpath}}?m={{.Message | urlquery}}", "/hook?m={{.Message}}"} {
		for _, tc := range awkwardTexts {
			for _, event := range awkwardEvents(tc.text) {
				if len(tc.text) > 4000 {
					continue // longer than a receiver accepts in a URL
				}
				if err := sendAwkward(manager, WebhookConfig{URL: server + target}, event); err != nil {
					t.Errorf("url %s: %s/%s: %v", target, tc.name, event.name, err)
				} else if strings.Contains(target, "urlquery") && !strings.Contains(got.query.Get("m"), tc.text) {
					t.Errorf("url %s: %s/%s: receiver read %q", target, tc.name, event.name, got.query.Get("m"))
				}
			}
		}
	}
}

func TestAwkwardTextInDefaultPayload(t *testing.T) {
	t.Parallel()
	manager, server, got := awkwardReceiver(t)
	for _, tc := range awkwardTexts {
		want := tc.text
		for _, event := range awkwardEvents(tc.text) {
			require.NoError(t, sendAwkward(manager, WebhookConfig{URL: server}, event), tc.name)
			var body struct{ Alerts []alerts.Alert }
			require.NoError(t, json.Unmarshal([]byte(got.body), &body))
			require.True(t, utf8.ValidString(got.body))
			require.Len(t, body.Alerts, len(event.list))
			require.Equal(t, want, body.Alerts[0].Message)
			require.Equal(t, want, body.Alerts[0].ResourceName)
		}
		for _, service := range []string{"generic", "unknown-service", "slack"} {
			config := BuildEnhancedWebhookTestConfig(WebhookConfig{URL: server + "/?chat_id=-1"}, service)
			_, payload, err := manager.prepareEnhancedWebhookExecution(config, awkwardAlert("x", tc.text))
			require.NoError(t, err, "%s/%s", service, tc.name)
			require.NoError(t, checkAwkwardBody(service, string(payload)), "%s/%s", service, tc.name)
		}
	}
}

func TestAwkwardTextInApprise(t *testing.T) {
	t.Parallel()
	manager, server, got := awkwardReceiver(t)
	var args []string
	var stdin string
	manager.appriseExec = func(_ context.Context, a []string, body string) (int64, error) {
		args, stdin = a, body
		return 0, nil
	}
	for _, tc := range awkwardTexts {
		want := tc.text
		for _, event := range awkwardEvents(tc.text) {
			send := func(config AppriseConfig) error {
				config.Enabled = true
				if event.resolved {
					return manager.sendResolvedApprise(config, event.list, time.Now())
				}
				return manager.sendGroupedApprise(config, event.list)
			}
			name := tc.name + "/" + event.name
			require.NoError(t, send(AppriseConfig{Mode: AppriseModeHTTP, ServerURL: server, Targets: []string{"json://x"}}), name)
			var body struct{ Title, Body string }
			require.NoError(t, json.Unmarshal([]byte(got.body), &body), name)
			require.Contains(t, body.Body, want, name)
			require.NotEmpty(t, body.Title, name)

			require.NoError(t, send(AppriseConfig{Mode: AppriseModeCLI, Targets: []string{"json://x"}}), name)
			require.NotContains(t, args[1], "\n", name)
			require.NotContains(t, args[1], "\x00", name)
			require.True(t, utf8.ValidString(args[1]) && utf8.ValidString(stdin), name)
			require.Contains(t, stdin, strings.ReplaceAll(want, "\x00", ""), name)
		}
	}
}

func TestAwkwardTextInEmail(t *testing.T) {
	t.Parallel()
	from := &mail.Address{Address: "pulse@example.test"}
	addresses := resolvedEmailAddresses{from: from, to: []*mail.Address{from}}
	for _, tc := range awkwardTexts {
		for _, event := range awkwardEvents(tc.text) {
			name := tc.name + "/" + event.name
			subject, htmlBody, textBody := EmailTemplateWithBranding(event.list, len(event.list) == 1, "https://pulse.example.test", EmailBranding{})
			if event.resolved {
				_, htmlBody, textBody = buildResolvedNotificationContent(event.list, time.Now(), "https://pulse.example.test")
				subject = resolvedEmailSubjectWithBranding(event.list, EmailBranding{})
			}
			raw, err := buildMultipartEmailMessage(addresses, subject, htmlBody, textBody, emailMessageIdentity{threadID: alertListThreadID(event.list)}, time.Now())
			require.NoError(t, err, name)
			for _, line := range strings.Split(string(raw), "\r\n") {
				if len(line) > 998 || strings.ContainsAny(line, "\r\n\x00") || strings.IndexFunc(line, func(r rune) bool { return r > 126 }) >= 0 {
					t.Fatalf("%s: line cannot travel by SMTP: %.80q", name, line)
				}
			}
			message, err := mail.ReadMessage(strings.NewReader(string(raw)))
			require.NoError(t, err, name)
			decoded, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			require.NoError(t, err, name)
			require.True(t, utf8.ValidString(decoded), name)
			_, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
			require.NoError(t, err, name)
			parts := multipart.NewReader(message.Body, params["boundary"])
			for i := range 2 {
				part, err := parts.NextRawPart()
				require.NoError(t, err, name)
				text, err := io.ReadAll(quotedprintable.NewReader(part))
				require.NoError(t, err, name)
				if !utf8.Valid(text) {
					t.Errorf("%s: part %d is not clean UTF-8 text", name, i)
				}
				if i == 1 {
					require.NotContains(t, string(text), "<script>alert", name)
				}
			}
		}
	}
}
