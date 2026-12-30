package notifications

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// builtInText renders the built-in firing message of every service.
func builtInText(t *testing.T, alert *alerts.Alert) map[string]string {
	t.Helper()
	manager := &NotificationManager{}
	texts := make(map[string]string)
	for _, provider := range GetWebhookTemplates() {
		body, err := manager.generatePayloadFromTemplateWithService(provider.PayloadTemplate, manager.prepareWebhookData(alert, nil), provider.Service)
		if err != nil {
			t.Fatalf("%s: %v", provider.Service, err)
		}
		texts[provider.Service] = string(body)
	}
	return texts
}

func TestAlertTypesAndReadingsReadAsWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		alert        alerts.Alert
		label        string
		want, forbid []string
	}{
		{alerts.Alert{Type: "raid", Level: "critical", Message: "RAID array /dev/md0 has 1 failed device(s)", Value: 1}, "RAID", nil, []string{"1.0"}},
		{alerts.Alert{Type: "raid", Level: "warning", Message: "RAID array /dev/md0 is rebuilding", Value: 30, Threshold: 100}, "RAID", nil, []string{"30.0", "100"}},
		{alerts.Alert{Type: "custom-sensor", Message: "UPS load is high", Value: 95}, "Custom sensor", nil, []string{"95.0"}},
		{alerts.Alert{Type: "docker-container-oom-kill", Message: "Killed"}, "Docker container OOM kill", nil, []string{"0.0"}},
		{alerts.Alert{Type: "host-offline", Message: "Stopped reporting"}, "Host offline", nil, []string{"0.0"}},
		{alerts.Alert{Type: "backup-age", Message: "Backup is old", Value: 8.34, Threshold: 7}, "Backup age", []string{"8.3 days", "7 days"}, nil},
		{alerts.Alert{Type: "message-age", Message: "Mail is queued", Value: 45, Threshold: 30}, "Message age", []string{"45.0 minutes", "30 minutes"}, nil},
		{alerts.Alert{Type: "snapshot-age", Message: "Snapshot is old", Value: 3, Threshold: 1, Metadata: map[string]any{"primaryMetric": "age"}}, "Snapshot age", []string{"3.0 days", "1 day"}, []string{"1 days"}},
		{alerts.Alert{Type: "snapshot-age", Message: "Snapshot is big", Value: 3, Threshold: 2.5, Metadata: map[string]any{"primaryMetric": "size"}}, "Snapshot age", []string{"3.0 GiB", "2.5 GiB"}, nil},
	} {
		alert := tc.alert
		alert.ID, alert.ResourceID = "docker:dk/cid::raw", "docker:dk/cid"
		alert.ResourceName, alert.Node, alert.StartTime = "disk one", "nas", time.Now()

		texts := builtInText(t, &alert)
		_, texts["email html"], texts["email"] = EmailTemplateWithBranding([]*alerts.Alert{&alert}, true, "", EmailBranding{})
		_, texts["group email html"], texts["group email"] = EmailTemplateWithBranding([]*alerts.Alert{&alert, &alert}, false, "", EmailBranding{})
		_, _, texts["resolved"] = buildResolvedNotificationContent([]*alerts.Alert{&alert}, time.Now(), "")
		for channel, text := range texts {
			switch channel {
			case "generic", "halopsa", "connectwise", "pagerduty":
				continue // structured data keeps the identifiers
			}
			if channel == "gotify" {
				text, _, _ = strings.Cut(text, `"extras"`)
			}
			if !strings.Contains(text, tc.label) {
				t.Errorf("%s, %s: no %q in %s", alert.Type, channel, tc.label, text)
			}
			if strings.Contains(text, "docker:dk") {
				t.Errorf("%s, %s: shows an internal ID: %s", alert.Type, channel, text)
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("%s, %s: no %q in %s", alert.Type, channel, want, text)
				}
			}
			if strings.HasSuffix(channel, "html") {
				continue // the style sheet is full of numbers
			}
			for _, forbid := range tc.forbid {
				if strings.Contains(text, forbid) {
					t.Errorf("%s, %s: %q in %s", alert.Type, channel, forbid, text)
				}
			}
		}
	}
}

func TestPagerDutyNamesTheMachineAndLeavesOutAMissingReading(t *testing.T) {
	t.Parallel()
	cpu := builtInText(t, &alerts.Alert{ID: "id", Type: "cpu", ResourceName: "tower", Node: "tower", Message: "Agent CPU at 99.4%", Value: 99.4, Threshold: 80, StartTime: time.Now()})["pagerduty"]
	for _, want := range []string{`"summary": "tower: Agent CPU at 99.4%"`, `"dedup_key": "id"`, `"current_value": "99.4%"`} {
		if !strings.Contains(cpu, want) {
			t.Errorf("no %s in %s", want, cpu)
		}
	}
	offline := builtInText(t, &alerts.Alert{ID: "id", Type: "offline", ResourceName: "web", Node: "pve1", Message: "Stopped", StartTime: time.Now()})["pagerduty"]
	if !strings.Contains(offline, `"summary": "web on pve1: Stopped"`) || strings.Contains(offline, "current_value") {
		t.Errorf("offline: %s", offline)
	}
}

// notificationBody separates a message from its independent title, preview,
// link and machine-readable fields, as a recipient would see it.
func notificationBody(t *testing.T, service string, a *alerts.Alert, resolved bool) string {
	t.Helper()
	cfg := WebhookConfig{Service: service, URL: "/topic?chat_id=-1"}
	raw := sendWording(t, cfg, []*alerts.Alert{a}, resolved).body
	if service == "ntfy" {
		return raw
	}
	var payload struct {
		Message string
		Text    string
		Embeds  []struct {
			Description string
			Fields      json.RawMessage
		}
		Blocks []json.RawMessage
		Extras map[string]map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &payload))
	switch service {
	case "telegram":
		_, body, found := strings.Cut(payload.Text, "\n\n")
		require.True(t, found, payload.Text)
		return body
	case "discord":
		require.Len(t, payload.Embeds, 1)
		return payload.Embeds[0].Description + string(payload.Embeds[0].Fields)
	case "slack":
		require.NotEmpty(t, payload.Blocks)
		body, err := json.Marshal(payload.Blocks[1:])
		require.NoError(t, err)
		return string(body)
	case "gotify":
		require.Equal(t, a.Node, payload.Extras["pulse::alert"]["node"])
		require.Equal(t, a.ResourceName, payload.Extras["pulse::alert"]["resource_name"])
	}
	return payload.Message
}

func TestNotificationBodyNamesTheMachineOnce(t *testing.T) {
	t.Parallel()
	for _, node := range []string{"vault", "cluster", ""} {
		a := &alerts.Alert{
			ID: "a", Type: "cpu", Level: "critical", ResourceName: "vault", Node: node,
			Message: "CPU at 96%", Value: 96, Threshold: 80, StartTime: time.Now(),
		}
		list := []*alerts.Alert{a}
		for _, service := range []string{"discord", "slack", "telegram", "ntfy", "gotify", "pushover"} {
			t.Run(service+"/"+node, func(t *testing.T) {
				for _, resolved := range []bool{false, true} {
					body := notificationBody(t, service, a, resolved)
					require.Equal(t, 1, strings.Count(body, "vault"), "machine name in %s", body)
					require.Contains(t, body, "CPU")
					if node == "cluster" {
						require.Equal(t, 1, strings.Count(body, node), body)
					} else {
						require.NotContains(t, body, "Node")
					}
					if resolved {
						require.Contains(t, body, "has cleared")
					} else {
						require.Contains(t, body, "80%")
					}
				}
			})
		}
		t.Run("email and Apprise/"+node, func(t *testing.T) {
			_, html, plain := EmailTemplateWithBranding(list, true, "", EmailBranding{})
			_, groupHTML, groupText := EmailTemplateWithBranding([]*alerts.Alert{a, wordingGroup()[0]}, false, "", EmailBranding{})
			_, apprise, _ := buildApprisePayload(list, "")
			_, clearedHTML, cleared := buildResolvedNotificationContent(list, time.Now(), "")
			for _, body := range []string{html, plain, groupHTML, groupText, apprise, clearedHTML, cleared} {
				require.Equal(t, 1, strings.Count(body, "vault"), "machine name in %s", body)
				require.Contains(t, body, "CPU")
				if node == "cluster" {
					require.Equal(t, 1, strings.Count(body, node), body)
				}
			}
			require.Contains(t, groupHTML, ">Alert at 80%<")
		})
	}
}

func TestNotificationBodyKeepsSeparateHostAndTemplateData(t *testing.T) {
	t.Parallel()
	a := &alerts.Alert{ID: "a", Type: "cpu", Level: "warning", ResourceName: "lab", Node: "lab", NodeDisplayName: "upstairs & west", StartTime: time.Now()}
	list := []*alerts.Alert{a}
	_, html, plain := EmailTemplateWithBranding(list, true, "", EmailBranding{})
	require.Contains(t, html, "upstairs &amp; west")
	require.Contains(t, plain, "Node: upstairs & west")
	_, apprise, _ := buildApprisePayload(list, "")
	require.Contains(t, apprise, "Node: upstairs & west")
	custom := WebhookConfig{Template: `{"resource":"{{.ResourceName}}","machine":"{{.Node}}"}`}
	for _, resolved := range []bool{false, true} {
		require.JSONEq(t, `{"resource":"lab","machine":"lab"}`, sendWording(t, custom, list, resolved).body)
	}
	a.Node, a.NodeDisplayName = "upstairs", "lab"
	_, _, plain = EmailTemplateWithBranding(list, true, "", EmailBranding{})
	require.Contains(t, plain, "Node: upstairs")
	for _, service := range []string{"discord", "slack", "telegram", "gotify", "pushover"} {
		moved := movedNodeMemoryAlert()
		moved.ResourceName, moved.Node = "original", "separate"
		body := notificationBody(t, service, moved, true)
		require.Contains(t, body, "original")
		require.Contains(t, body, "separate")
		require.NotContains(t, body, "has cleared")
	}
}

func TestPushoverDetailLengthMatchesRenderedIdentity(t *testing.T) {
	t.Parallel()
	manager := &NotificationManager{}
	for _, provider := range GetWebhookTemplates() {
		if provider.Service != "pushover" {
			continue
		}
		for _, node := range []string{"主機", "parent", ""} {
			data := WebhookPayloadData{ResourceName: "主機", Node: node, Type: "cpu", AlertCount: 1, Duration: "5m"}
			check := func(template string, size int) {
				t.Helper()
				body, err := manager.generatePayloadFromTemplateWithService(template, data, provider.Service)
				require.NoError(t, err)
				var payload struct{ Message string }
				require.NoError(t, json.Unmarshal(body, &payload))
				require.Equal(t, utf8.RuneCountInString(payload.Message), size, payload.Message)
			}
			check(provider.PayloadTemplate, pushoverBuiltInFiringDetailsLen(data))
			data.HasReading, data.ValueFormatted, data.ThresholdFormatted = true, "96.0%", "80%"
			for _, shown := range []bool{true, false} {
				data.MessageShowsReading = shown
				check(provider.PayloadTemplate, pushoverBuiltInFiringDetailsLen(data))
			}
			for _, named := range []bool{true, false} {
				data.MessageNamesResource = named
				check(provider.ResolvedPayloadTemplate, pushoverBuiltInResolvedDetailsLen(data))
			}
		}
		return
	}
	t.Fatal("Pushover template missing")
}

func TestNotificationBodyKeepsRecoveryLinksWithFooter(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 2, 10, 10, 0, 0, time.UTC)
	base := "https://pulse.example.com/ops"
	first := &alerts.Alert{ID: "a&1", ResourceName: "box <1>", Type: "cpu", StartTime: start, Message: "Load > 80%"}
	second := &alerts.Alert{ID: "b", ResourceName: "box 2", Type: "cpu", StartTime: start}
	annotateResolvedMetadata(first, start.Add(time.Minute))
	last := start.Add(4 * time.Minute)
	branding := EmailBranding{BrandName: "Team & Co", FooterNote: "Check <ops> & confirm"}
	_, body, plain := resolvedContentWithBranding([]*alerts.Alert{first, second}, last, base, branding)

	require.Contains(t, body, "Resolved (2) · Team &amp; Co")
	require.NotContains(t, body, "<pre")
	require.NotContains(t, body, "<ops>")
	require.Contains(t, body, "Load &gt; 80%")
	require.Equal(t, 1, strings.Count(body, "Check &lt;ops&gt; &amp; confirm"))
	require.Equal(t, 1, strings.Count(plain, branding.FooterNote))
	for _, alert := range []*alerts.Alert{first, second} {
		link := alertLinkURL(base, alert)
		require.Contains(t, body, `href="`+link+`"`)
		require.Equal(t, 1, strings.Count(body, link))
		require.Contains(t, plain, "View in Pulse: "+link)
	}
	require.Contains(t, body, ">box &lt;1&gt;</a>")
	for _, when := range []time.Time{start.Add(time.Minute), last} {
		require.Contains(t, body, "Cleared "+formatAlertStartTime(when))
	}
}

func TestNotificationBodyShowsTheStandardReadingOnce(t *testing.T) {
	t.Parallel()
	a := &alerts.Alert{
		ID: "a", Type: "cpu", Level: "critical", ResourceName: "vault", Node: "vault",
		Message: "Agent CPU at 96.0%", Value: 96, Threshold: 80, StartTime: time.Now(),
		Metadata: map[string]interface{}{"resourceType": "agent"},
	}
	list := []*alerts.Alert{a}
	check := func(body, reading string) {
		t.Helper()
		require.Equal(t, 1, strings.Count(body, "CPU"), body)
		require.Equal(t, 1, strings.Count(body, reading), body)
		require.Contains(t, body, "80%")
	}
	services := []string{"discord", "slack", "telegram", "ntfy", "gotify", "pushover"}
	for _, service := range services {
		check(notificationBody(t, service, a, false), "96.0%")
	}
	_, html, plain := EmailTemplateWithBranding(list, true, "", EmailBranding{})
	_, apprise, _ := buildApprisePayload(list, "")
	for _, body := range []string{html, plain, apprise} {
		check(body, "96.0%")
	}
	a.Message, a.Value = "Resolved: Agent CPU at 12.0%", 12
	for _, service := range services {
		body := notificationBody(t, service, a, true)
		require.Equal(t, 1, strings.Count(body, "CPU"), body)
		require.Contains(t, body, "has cleared")
	}
	_, html, plain = buildResolvedNotificationContent(list, time.Now(), "")
	for _, body := range []string{html, plain} {
		check(body, "12.0%")
	}

	a.Message, a.Value = "Peak load during backup", 96
	_, html, plain = EmailTemplateWithBranding(list, true, "", EmailBranding{})
	_, apprise, _ = buildApprisePayload(list, "")
	bodies := []string{html, plain, apprise}
	for _, service := range services {
		bodies = append(bodies, notificationBody(t, service, a, false))
	}
	for _, body := range bodies {
		require.Contains(t, body, a.Message)
		check(body, "96.0%")
	}
}
