package notifications

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestFitTeamsPayloadSanitizesURLsSummaryAndByteLimit(t *testing.T) {
	t.Parallel()

	t.Run("leaves valid payload unchanged byte for byte", func(t *testing.T) {
		valid := []byte(`{"@type":"MessageCard","summary":"Pulse Alert: Critical - vm-101","sections":[{"activityTitle":"Pulse Alert","activitySubtitle":"CPU high"}],"potentialAction":[{"@type":"OpenUri","name":"View in Pulse","targets":[{"os":"default","uri":"https://pulse.example.test/alerts"}]}]}`)
		got := fitTeamsPayload(valid)
		if !bytes.Equal(got, valid) {
			t.Fatalf("expected valid Teams MessageCard unchanged byte-for-byte,\ngot:  %s\nwant: %s", got, valid)
		}
	})

	t.Run("strips empty and non-HTTP OpenUri targets and supplies summary fallback", func(t *testing.T) {
		raw := []byte(`{
			"@type":"MessageCard",
			"summary":"   ",
			"sections":[{"activityTitle":"Pulse Alert","activitySubtitle":"disk full"}],
			"potentialAction":[
				{"@type":"OpenUri","name":"Empty","targets":[{"os":"default","uri":""},{"os":"iOS","uri":"ftp://bad.example"}]},
				{"@type":"OpenUri","name":"Mixed","targets":[{"os":"default","uri":"javascript:alert(1)"},{"os":"default","uri":"https://pulse.example.test/alerts/1"}]},
				{"@type":"HttpPOST","name":"Acknowledge","target":"https://pulse.example.test/ack"}
			]
		}`)
		got := fitTeamsPayload(raw)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(got, &decoded))
		require.Equal(t, teamsDefaultSummary, decoded["summary"])
		actions, ok := decoded["potentialAction"].([]any)
		require.True(t, ok)
		require.Len(t, actions, 2, "OpenUri with zero valid targets must be dropped while preserving mixed OpenUri and HttpPOST")
		first := actions[0].(map[string]any)
		targets := first["targets"].([]any)
		require.Len(t, targets, 1)
		require.Equal(t, "https://pulse.example.test/alerts/1", targets[0].(map[string]any)["uri"])
		second := actions[1].(map[string]any)
		require.Equal(t, "HttpPOST", second["@type"])
	})

	t.Run("removes potentialAction entirely when all OpenUri targets are invalid", func(t *testing.T) {
		raw := []byte(`{"@type":"MessageCard","summary":"Alert","potentialAction":[{"@type":"OpenUri","name":"View","targets":[{"os":"default","uri":""}]}]}`)
		got := fitTeamsPayload(raw)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(got, &decoded))
		_, exists := decoded["potentialAction"]
		require.False(t, exists)
	})

	t.Run("bounds oversized custom payload and excessive facts within 28 KB valid UTF-8 JSON", func(t *testing.T) {
		facts := make([]map[string]any, 0, 250)
		for i := range 250 {
			facts = append(facts, map[string]any{
				"name":  fmt.Sprintf("Metric %03d", i),
				"value": strings.Repeat("🔥alert-detail-", 12),
			})
		}
		huge, err := json.Marshal(map[string]any{
			"@type":   "MessageCard",
			"summary": "Huge alert burst",
			"sections": []map[string]any{{
				"activityTitle":    "Pulse Alert",
				"activitySubtitle": strings.Repeat("高負荷ノード警告 ", 3000),
				"facts":            facts,
			}},
		})
		require.NoError(t, err)
		require.Greater(t, len(huge), teamsPayloadByteLimit)

		got := fitTeamsPayload(huge)
		require.LessOrEqual(t, len(got), teamsPayloadByteLimit)
		require.True(t, utf8.Valid(got))
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(got, &decoded))
		require.Equal(t, "Huge alert burst", decoded["summary"])
	})
}

func TestFitTeamsAdaptivePayloadSanitizesURLsAndByteLimit(t *testing.T) {
	t.Parallel()

	t.Run("leaves valid adaptive card unchanged byte for byte", func(t *testing.T) {
		valid := []byte(`{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","content":{"type":"AdaptiveCard","version":"1.4","body":[{"type":"TextBlock","text":"Pulse Alert"}],"actions":[{"type":"Action.OpenUrl","title":"View","url":"https://pulse.example.test/alerts"}]}}]}`)
		got := fitTeamsAdaptivePayload(valid)
		if !bytes.Equal(got, valid) {
			t.Fatalf("expected valid Adaptive Card unchanged byte-for-byte")
		}
	})

	t.Run("strips invalid Action.OpenUrl from card actions and body ActionSet", func(t *testing.T) {
		raw := []byte(`{
			"type":"message",
			"attachments":[{
				"contentType":"application/vnd.microsoft.card.adaptive",
				"content":{
					"type":"AdaptiveCard",
					"version":"1.4",
					"body":[
						{"type":"TextBlock","text":"Pulse Alert"},
						{"type":"ActionSet","actions":[{"type":"Action.OpenUrl","title":"Bad","url":""},{"type":"Action.OpenUrl","title":"Good","url":"https://pulse.example.test/a"}]}
					],
					"actions":[{"type":"Action.OpenUrl","title":"Empty","url":"   "}]
				}
			}]
		}`)
		got := fitTeamsAdaptivePayload(raw)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(got, &decoded))
		card := decoded["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
		_, hasActions := card["actions"]
		require.False(t, hasActions, "card actions with only empty OpenUrl must be omitted")
		actionSet := card["body"].([]any)[1].(map[string]any)
		kept := actionSet["actions"].([]any)
		require.Len(t, kept, 1)
		require.Equal(t, "https://pulse.example.test/a", kept[0].(map[string]any)["url"])
	})

	t.Run("bounds oversized adaptive card within 28 KB valid UTF-8 JSON", func(t *testing.T) {
		huge, err := json.Marshal(map[string]any{
			"type": "message",
			"attachments": []map[string]any{{
				"contentType": "application/vnd.microsoft.card.adaptive",
				"content": map[string]any{
					"type":    "AdaptiveCard",
					"version": "1.4",
					"body": []map[string]any{
						{"type": "TextBlock", "text": "Pulse Alert: Critical"},
						{"type": "TextBlock", "text": strings.Repeat("• node-α: CPU 99.5% sustained — ", 1500)},
					},
				},
			}},
		})
		require.NoError(t, err)
		require.Greater(t, len(huge), teamsPayloadByteLimit)

		got := fitTeamsAdaptivePayload(huge)
		require.LessOrEqual(t, len(got), teamsPayloadByteLimit)
		require.True(t, utf8.Valid(got))
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(got, &decoded))
		card := decoded["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
		msgText := card["body"].([]any)[1].(map[string]any)["text"].(string)
		require.True(t, strings.HasSuffix(msgText, webhookBudgetTruncationMarker))
	})
}

func TestFitMattermostAndGotifyPayloads(t *testing.T) {
	t.Parallel()

	t.Run("Mattermost leaves valid payload unchanged and bounds oversized text and attachments", func(t *testing.T) {
		valid := []byte(`{"username":"Pulse Monitoring","text":"CPU high on pve1"}`)
		require.Equal(t, valid, fitMattermostPayload(valid))

		blank := []byte(`{"username":"Pulse Monitoring","text":"  "}`)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(fitMattermostPayload(blank), &decoded))
		require.Equal(t, teamsDefaultSummary, decoded["text"])

		huge, err := json.Marshal(map[string]any{
			"text": strings.Repeat("警告", 10000),
			"attachments": []map[string]any{{
				"text":     strings.Repeat("b", 20000),
				"fallback": strings.Repeat("c", 20000),
			}},
		})
		require.NoError(t, err)
		fitted := fitMattermostPayload(huge)
		require.True(t, utf8.Valid(fitted))
		var out map[string]any
		require.NoError(t, json.Unmarshal(fitted, &out))
		require.LessOrEqual(t, utf8.RuneCountInString(out["text"].(string)), mattermostTextRuneLimit)
		att := out["attachments"].([]any)[0].(map[string]any)
		require.LessOrEqual(t, utf8.RuneCountInString(att["text"].(string)), mattermostTextRuneLimit)
		require.LessOrEqual(t, utf8.RuneCountInString(att["fallback"].(string)), mattermostTextRuneLimit)
	})

	t.Run("Gotify leaves valid payload unchanged and supplies non-empty message fallback", func(t *testing.T) {
		valid := []byte(`{"title":"Alert","message":"CPU 95%","priority":5}`)
		require.Equal(t, valid, fitGotifyPayload(valid))

		blank := []byte(`{"title":"pve1 CPU alert","message":"   ","priority":5}`)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(fitGotifyPayload(blank), &decoded))
		require.Equal(t, "pve1 CPU alert", decoded["message"])

		emptyBoth := []byte(`{"priority":5}`)
		var decodedEmpty map[string]any
		require.NoError(t, json.Unmarshal(fitGotifyPayload(emptyBoth), &decodedEmpty))
		require.Equal(t, gotifyDefaultMessage, decodedEmpty["message"])
	})
}

func TestBuiltInTeamsMattermostGotifyTemplatesOmitEmptyAlertURLAndFitLargeGroups(t *testing.T) {
	t.Parallel()

	captureGrouped := func(t *testing.T, service, publicURL string, batch []*alerts.Alert, resolved bool) []byte {
		t.Helper()
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager(publicURL)
		defer nm.Stop()
		nm.webhookClient = server.Client()
		require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

		hook := WebhookConfig{
			Name:    "test-" + service,
			URL:     server.URL + "/hook",
			Service: service,
			Enabled: true,
		}
		if resolved {
			require.NoError(t, nm.sendResolvedWebhook(hook, batch, time.Now()))
		} else {
			require.NoError(t, nm.sendGroupedWebhook(hook, batch))
		}
		return gotBody
	}

	singleAlert := []*alerts.Alert{{
		ID:           "alert-empty-url",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "vm-100",
		ResourceName: "vm-100",
		Node:         "pve1",
		Instance:     "pve-cluster-1", // Not an HTTP URL -> AlertURL is empty when publicURL is ""
		Message:      "CPU usage 95%",
		Value:        95,
		Threshold:    80,
		StartTime:    time.Now().Add(-5 * time.Minute),
	}}

	t.Run("default install without publicURL omits invalid Teams actions and empty Markdown links", func(t *testing.T) {
		teamsBody := captureGrouped(t, "teams", "", singleAlert, false)
		var teamsJSON map[string]any
		require.NoError(t, json.Unmarshal(teamsBody, &teamsJSON))
		_, hasPotentialAction := teamsJSON["potentialAction"]
		require.False(t, hasPotentialAction, "Teams MessageCard must omit potentialAction when AlertURL is empty")

		adaptiveBody := captureGrouped(t, "teams-adaptive", "", singleAlert, false)
		var adaptiveJSON map[string]any
		require.NoError(t, json.Unmarshal(adaptiveBody, &adaptiveJSON))
		card := adaptiveJSON["attachments"].([]any)[0].(map[string]any)["content"].(map[string]any)
		_, hasActions := card["actions"]
		require.False(t, hasActions, "Teams Adaptive Card must omit actions when AlertURL is empty")

		mmBody := captureGrouped(t, "mattermost", "", singleAlert, false)
		var mmJSON map[string]any
		require.NoError(t, json.Unmarshal(mmBody, &mmJSON))
		require.NotContains(t, mmJSON["text"].(string), "[View in Pulse]()")

		gotifyBody := captureGrouped(t, "gotify", "", singleAlert, false)
		var gotifyJSON map[string]any
		require.NoError(t, json.Unmarshal(gotifyBody, &gotifyJSON))
		require.NotContains(t, gotifyJSON["message"].(string), "[View in Pulse]()")
	})

	t.Run("large grouped firing and resolved bursts stay within provider caps", func(t *testing.T) {
		now := time.Now()
		largeBatch := make([]*alerts.Alert, 0, 500)
		for i := range 500 {
			largeBatch = append(largeBatch, &alerts.Alert{
				ID:           fmt.Sprintf("burst-%03d", i),
				Type:         "cpu",
				Level:        alerts.AlertLevelCritical,
				ResourceID:   fmt.Sprintf("guest-%03d", i),
				ResourceName: fmt.Sprintf("production-workload-guest-%03d", i),
				Node:         "pve-node-01",
				Instance:     "pve-cluster",
				Message:      fmt.Sprintf("CPU usage at 98.4%% on production-workload-guest-%03d (exceeded threshold 80.0%% for 5m)", i),
				Value:        98.4,
				Threshold:    80,
				StartTime:    now.Add(-10 * time.Minute),
			})
		}

		for _, service := range []string{"teams", "teams-adaptive"} {
			for _, resolved := range []bool{false, true} {
				body := captureGrouped(t, service, "https://pulse.example.test", largeBatch, resolved)
				require.LessOrEqual(t, len(body), teamsPayloadByteLimit, "%s resolved=%t exceeded 28 KB", service, resolved)
				require.True(t, utf8.Valid(body))
				require.Contains(t, string(body), "more not shown")
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(body, &decoded))
			}
		}

		for _, resolved := range []bool{false, true} {
			body := captureGrouped(t, "mattermost", "https://pulse.example.test", largeBatch, resolved)
			var decoded map[string]any
			require.NoError(t, json.Unmarshal(body, &decoded))
			text := decoded["text"].(string)
			require.LessOrEqual(t, utf8.RuneCountInString(text), mattermostTextRuneLimit)
			require.Contains(t, text, "more not shown")
		}
	})
}

func TestLocalWebhookRateLimitPropagatesRetryAfterAndWaitsForWindowReset(t *testing.T) {
	t.Run("direct senders attach RetryAfter past window reset on local rate limit", func(t *testing.T) {
		t.Parallel()
		nm := NewNotificationManager("")
		defer nm.Stop()
		require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

		target := "http://127.0.0.1/hook"
		for range WebhookRateLimitMax {
			require.True(t, nm.checkWebhookRateLimit(target))
		}

		// 1. sendWebhookRequest (non-Telegram)
		err := nm.sendWebhookRequest(WebhookConfig{Name: "ops", Service: "generic", URL: target}, []byte(`{}`), "alert", "evt-1")
		require.Error(t, err)
		require.Equal(t, NotificationFailureRateLimited, ClassifyNotificationFailureError(err))
		wait, ok := RetryAfterFromError(err)
		require.True(t, ok, "sendWebhookRequest must attach RetryAfter on local rate limit")
		require.GreaterOrEqual(t, wait, WebhookRateLimitWindow-2*time.Second)

		// 2. sendResolvedWebhookNtfy
		err = nm.sendResolvedWebhookNtfy(WebhookConfig{Name: "ntfy-ops", Service: "ntfy", URL: target}, nil, time.Now())
		require.Error(t, err)
		require.Equal(t, NotificationFailureRateLimited, ClassifyNotificationFailureError(err))
		wait, ok = RetryAfterFromError(err)
		require.True(t, ok, "sendResolvedWebhookNtfy must attach RetryAfter on local rate limit")
		require.GreaterOrEqual(t, wait, WebhookRateLimitWindow-2*time.Second)

		// 3. SendEnhancedWebhook
		err = nm.SendEnhancedWebhook(EnhancedWebhookConfig{
			WebhookConfig:   WebhookConfig{Name: "enh-ops", Service: "generic", URL: target},
			Service:         "generic",
			PayloadTemplate: `{"text":"{{.Message | jsonString}}"}`,
		}, &alerts.Alert{ID: "a1", Type: "cpu", Level: alerts.AlertLevelWarning, ResourceName: "vm1", Message: "high"})
		require.Error(t, err)
		require.Equal(t, NotificationFailureRateLimited, ClassifyNotificationFailureError(err))
		wait, ok = RetryAfterFromError(err)
		require.True(t, ok, "SendEnhancedWebhook must attach RetryAfter on local rate limit")
		require.GreaterOrEqual(t, wait, WebhookRateLimitWindow-2*time.Second)
	})

	t.Run("queued webhook holds for local rate-limit reset and succeeds on attempt 1 without spending attempts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			start := time.Now()
			accepted := make(chan int, 4)
			endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				accepted <- 1
				w.WriteHeader(http.StatusOK)
			}))
			defer endpoint.Close()

			m := NewNotificationManagerWithDeferredQueue("", dir)
			defer m.Stop()
			m.webhookClient = endpoint.Client()
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			m.AddWebhook(WebhookConfig{ID: "ops-hook", Name: "ops-hook", URL: endpoint.URL, Enabled: true})
			m.SetGroupingConfig(false, 0, false, false)

			// Exhaust the local per-webhook 1-minute window before enqueuing the 11th alert.
			for range WebhookRateLimitMax {
				require.True(t, m.checkWebhookRateLimit(endpoint.URL))
			}

			alert := quietReplayAlert("burst-11", alerts.AlertLevelWarning, start)
			m.SendAlert(alert)
			require.NoError(t, m.StartQueueProcessing())

			// After 10 seconds, the queue must hold the row past the 1-minute window
			// without spending any delivery attempt or recording a failed audit.
			time.Sleep(10 * time.Second)
			rows := quietReplayRows(t, m.queue)
			require.Len(t, rows, 1)
			require.Equal(t, QueueStatusPending, rows[0].Status)
			require.Zero(t, rows[0].Attempts, "must wait for window reset without spending attempts")
			require.NotNil(t, rows[0].LastError)
			require.Equal(t, webhookRateHoldMessage, *rows[0].LastError)
			require.NotNil(t, rows[0].NextRetryAt)
			require.True(t, rows[0].NextRetryAt.After(start.Add(WebhookRateLimitWindow-time.Second)))
			require.Empty(t, accepted)

			// Once the 1-minute local window clears, attempt 1 succeeds cleanly.
			require.Eventually(t, func() bool {
				stats, err := m.queue.GetQueueStats()
				return err == nil && stats["sent"] == 1
			}, 2*time.Minute, time.Second)

			rows = quietReplayRows(t, m.queue)
			require.Len(t, rows, 1)
			require.Equal(t, QueueStatusSent, rows[0].Status)
			require.Equal(t, 1, rows[0].Attempts, "expected delivery on attempt 1 right after local window reset")
			require.Len(t, accepted, 1)
		})
	})
}
