package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
		Alert     struct{ ResourceName, Message string }
		Timestamp string
	}
	require.NoError(t, json.Unmarshal(payload, &fallback))
	require.Equal(t, alert.ResourceName, fallback.Alert.ResourceName)
	require.Equal(t, alert.Message, fallback.Alert.Message)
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

// A name with a quote in it must not lose the alert, and a value the template
// escapes itself must not be escaped twice.
func TestCustomTemplateKeepsEveryValueThatBreaksJSON(t *testing.T) {
	t.Parallel()
	const name, node = `nas "main"`, `C:\host`
	group := []*alerts.Alert{
		{ID: "a", Type: "cpu", ResourceName: name, Node: node, Level: alerts.AlertLevelWarning, Message: "line 1\nline \"2\" <b>", StartTime: time.Now()},
		{ID: "b", Type: "cpu", ResourceName: `tab	"x"`, Node: "n", Level: alerts.AlertLevelWarning, Message: "plain", StartTime: time.Now()},
	}
	template := `{"name":"{{.ResourceName}}","again":"{{.ResourceName}}","node":"{{.Node | jsonString}}","message":"{{.Message}}",
		"all":[{{range $i, $a := .Alerts}}{{if $i}},{{end}}"{{$a.ResourceName}}"{{end}}]}`
	for _, resolved := range []bool{false, true} {
		var got struct {
			Name, Again, Node, Message string
			All                        []string
		}
		body := sendWording(t, WebhookConfig{Service: "generic", Template: template}, group, resolved).body
		require.NoError(t, json.Unmarshal([]byte(body), &got), body)
		require.Equal(t, name, got.Name)
		require.Equal(t, name, got.Again)
		require.Equal(t, node, got.Node, "escaped once")
		require.NotContains(t, got.Message, `\"`)
		require.Equal(t, []string{name, `tab	"x"`}, got.All)
	}
	require.Equal(t, name, group[0].ResourceName, "the alert itself is unchanged")
}

// A ticket is opened under the first alert's ID, so the recovery of the same
// group has to lead with the same alert whatever order it arrives in.
func TestGroupedTicketClosesUnderTheIDItWasOpenedWith(t *testing.T) {
	t.Parallel()
	start := time.Now().Add(-time.Hour)
	alert := func(id string, level alerts.AlertLevel, after time.Duration) *alerts.Alert {
		return &alerts.Alert{ID: id, Type: "cpu", ResourceName: id, Level: level, Message: id, StartTime: start.Add(after)}
	}
	first, second, third := alert("z-first", alerts.AlertLevelWarning, 0), alert("m", alerts.AlertLevelCritical, time.Second), alert("a", alerts.AlertLevelWarning, time.Second)
	webhook := WebhookConfig{Service: "generic", Template: `{"id":"{{.ID}}"}`}
	for _, group := range [][]*alerts.Alert{{first, second, third}, {third, second, first}, {second, third, first}} {
		for _, resolved := range []bool{false, true} {
			require.JSONEq(t, `{"id":"z-first"}`, sendWording(t, webhook, group, resolved).body)
		}
	}
}

func TestDefaultPayloadTestMatchesRealAlerts(t *testing.T) {
	t.Parallel()
	keys := func(body []byte) (top []string) {
		var payload map[string]any
		require.NoError(t, json.Unmarshal(body, &payload), string(body))
		for key := range payload {
			top = append(top, key)
		}
		members, _ := payload["alerts"].([]any)
		require.Len(t, members, 1, string(body))
		require.NotEmpty(t, members[0].(map[string]any)["resourceName"])
		return top
	}
	var tested []byte
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		tested, _ = io.ReadAll(r.Body)
	}))
	defer server.Close()
	manager := NewNotificationManager("")
	defer manager.Stop()
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1"))

	realTop := keys([]byte(sendWording(t, WebhookConfig{Service: "generic"}, wordingGroup()[:1], false).body))
	for _, service := range []string{"", "generic", "unknown-service"} {
		status, _, err := manager.TestEnhancedWebhook(BuildEnhancedWebhookTestConfig(WebhookConfig{URL: server.URL}, service))
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status)
		top := keys(tested)
		require.ElementsMatch(t, realTop, top, service)
	}
}
