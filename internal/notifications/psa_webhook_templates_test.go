package notifications

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestPSAWebhookTemplatesRenderValidJSONAndClientContext(t *testing.T) {
	services := []string{"halopsa", "connectwise"}

	templates := GetWebhookTemplates()
	byService := make(map[string]WebhookTemplate, len(templates))
	for _, tmpl := range templates {
		byService[tmpl.Service] = tmpl
	}

	for _, svc := range services {
		tmpl, ok := byService[svc]
		require.True(t, ok, "expected built-in template for %s", svc)
		require.NotEmpty(t, tmpl.PayloadTemplate)
		require.NotEmpty(t, tmpl.ResolvedPayloadTemplate)
		require.NotContains(t, tmpl.Instructions, "\u2014")
		require.NotContains(t, tmpl.Instructions, ";")
	}

	for _, svc := range services {
		svc := svc
		t.Run(svc, func(t *testing.T) {
			type captured struct {
				body      string
				signature string
				timestamp string
			}
			ch := make(chan captured, 8)
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				ch <- captured{
					body:      string(raw),
					signature: r.Header.Get("X-Pulse-Signature"),
					timestamp: r.Header.Get("X-Pulse-Timestamp"),
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)

			manager := NewNotificationManager("https://acme.cloud.pulserelay.pro")
			require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1"))
			manager.SetTenantIdentityResolver(func() (string, string) { return "t-ACME01", "Acme \"Dental\" Group" })

			webhook := WebhookConfig{
				ID:            "psa-" + svc,
				Name:          "PSA " + svc,
				URL:           server.URL,
				Enabled:       true,
				Service:       svc,
				SigningSecret: "psa-signing-secret",
			}

			alert := &alerts.Alert{
				ID:           "alert-pbs-001",
				Type:         "backup",
				Level:        alerts.AlertLevelCritical,
				ResourceID:   "pbs:datastore-01",
				ResourceName: `pbs-backup "primary"\n1`,
				Node:         "pve-client-01",
				Instance:     "client-pve",
				Message:      "Backup job failed with \"exit 255\"\nCheck datastore space",
				Value:        96.4,
				Threshold:    90,
				StartTime:    time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
			}

			// 1. Critical alert with tenant context and special JSON characters.
			require.NoError(t, manager.SendEnhancedWebhook(EnhancedWebhookConfig{WebhookConfig: webhook}, alert))
			req := <-ch
			var alertPayload map[string]any
			require.NoError(t, json.Unmarshal([]byte(req.body), &alertPayload), "alert payload must be valid JSON: %s", req.body)

			mac := hmac.New(sha256.New, []byte("psa-signing-secret"))
			_, err := mac.Write([]byte(req.timestamp + "." + req.body))
			require.NoError(t, err)
			require.Equal(t, "v1="+hex.EncodeToString(mac.Sum(nil)), req.signature)

			summary, _ := alertPayload["summary"].(string)
			require.Contains(t, summary, `[Acme "Dental" Group]`)
			require.Equal(t, "alert-pbs-001", alertPayload["pulse_alert_id"])
			if svc == "halopsa" {
				require.Equal(t, float64(1), alertPayload["priority_id"])
				require.Equal(t, "t-ACME01", alertPayload["client_id"])
				require.Equal(t, `Acme "Dental" Group`, alertPayload["client_name"])
			} else {
				require.Equal(t, "High", alertPayload["severity"])
				company, _ := alertPayload["company"].(map[string]any)
				require.Equal(t, `Acme "Dental" Group`, company["name"])
				require.Equal(t, "t-ACME01", alertPayload["tenant_id"])
			}

			// 2. Resolved notification.
			resolvedAt := time.Date(2026, 12, 7, 12, 15, 0, 0, time.UTC)
			require.NoError(t, manager.sendResolvedWebhook(webhook, []*alerts.Alert{alert}, resolvedAt))
			resReq := <-ch
			var resPayload map[string]any
			require.NoError(t, json.Unmarshal([]byte(resReq.body), &resPayload), "resolved payload must be valid JSON: %s", resReq.body)
			require.Equal(t, "resolved", resPayload["event"])
			require.Equal(t, true, resPayload["resolved"])
			require.Equal(t, false, resPayload["not_recovered"])
			resSummary, _ := resPayload["summary"].(string)
			require.True(t, strings.Contains(resSummary, "Resolved:"), "resolved summary=%q", resSummary)

			// 3. Plain single-tenant install (no tenant ID/name) still renders valid JSON.
			manager.SetTenantIdentityResolver(nil)
			require.NoError(t, manager.SendEnhancedWebhook(EnhancedWebhookConfig{WebhookConfig: webhook}, alert))
			plainReq := <-ch
			var plainPayload map[string]any
			require.NoError(t, json.Unmarshal([]byte(plainReq.body), &plainPayload), "plain payload must be valid JSON: %s", plainReq.body)
			_, hasClientID := plainPayload["client_id"]
			_, hasCompany := plainPayload["company"]
			require.False(t, hasClientID)
			require.False(t, hasCompany)
		})
	}
}
