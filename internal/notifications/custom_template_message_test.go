package notifications

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// A group's message has several lines. jsonString must not show them as a
// literal \n, and a template without it must still send valid JSON.
func TestCustomTemplateShowsGroupedMessageOnSeparateLines(t *testing.T) {
	t.Parallel()
	const want = "RAID array has 1 failed device(s)\n\n2 more alerts:\n• db on dock1: Container was killed\n• nas (/) on nas: Disk at 91.2%"
	for _, template := range []string{
		`{"text":"{{.Message | jsonString}}"}`,
		`{"text":"{{.Message}}"}`,
		`{"text":{{printf "%q" .Message}}}`,
	} {
		var got struct{ Text string }
		body := sendWording(t, WebhookConfig{Service: "generic", Template: template}, wordingGroup(), false).body
		require.NoError(t, json.Unmarshal([]byte(body), &got), body)
		require.Equal(t, want, got.Text, template)
	}
	require.Equal(t, want, sendWording(t, WebhookConfig{Service: "ntfy", Template: "{{.Message}}"}, wordingGroup(), false).body)

	rendered, err := renderWebhookURL("http://receiver.test/?text={{.Message}}", WebhookPayloadData{Message: "a\nb"})
	require.NoError(t, err)
	require.Equal(t, `http://receiver.test/?text=a\nb`, rendered)
}

func TestTemplatesKeepAlertsWithQuotesAndLineBreaks(t *testing.T) {
	t.Parallel()
	alert := &alerts.Alert{ID: "a", Type: "backup", ResourceName: `pbs "main"`, Node: "pbs", Level: alerts.AlertLevelWarning,
		Message: "job \"s-1\" failed:\n\tcan't open 'C:\\x'", StartTime: time.Now()}

	var custom struct{ Message string }
	body := sendWording(t, WebhookConfig{Service: "generic", Template: `{"message":"{{.Message}}"}`}, []*alerts.Alert{alert}, false).body
	require.NoError(t, json.Unmarshal([]byte(body), &custom), body)
	require.Equal(t, alert.Message, custom.Message)

	manager := &NotificationManager{}
	_, payload, err := manager.prepareEnhancedWebhookExecution(BuildEnhancedWebhookTestConfig(WebhookConfig{URL: "http://receiver.test/"}, "unknown-service"), alert)
	require.NoError(t, err)
	var fallback struct {
		Alerts    []struct{ ResourceName, Message string }
		Timestamp int64
	}
	require.NoError(t, json.Unmarshal(payload, &fallback))
	require.Len(t, fallback.Alerts, 1)
	require.Equal(t, alert.ResourceName, fallback.Alerts[0].ResourceName)
	require.Equal(t, alert.Message, fallback.Alerts[0].Message)
	require.NotEmpty(t, fallback.Timestamp)
}

// Receivers tell a new alert from a recovery by the event field.
func TestDefaultPayloadNamesItsEvent(t *testing.T) {
	t.Parallel()
	for resolved, want := range map[bool]string{false: "alert", true: "resolved"} {
		var got struct {
			Event string
			Count int
		}
		require.NoError(t, json.Unmarshal([]byte(sendWording(t, WebhookConfig{}, wordingGroup(), resolved).body), &got))
		require.Equal(t, want, got.Event)
		require.Equal(t, 3, got.Count)
	}
}
