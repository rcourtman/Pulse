package notifications

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// Built-in webhook templates must label the value and threshold with the
// alert type's own unit. They previously switched only on diskRead/diskWrite
// and appended "%" to everything else, so temperature alerts read "78.4%",
// network alerts lost "MB/s", and offline or backup-age alerts showed "0.0%".
func TestBuiltInWebhookTemplatesRenderAlertTypeUnits(t *testing.T) {
	t.Parallel()
	cases := []struct {
		alertType        string
		value, threshold float64
		want             []string
		forbid           []string
	}{
		{"cpu", 91.25, 80, []string{"91.3%", "80%"}, nil},
		{"temperature", 78.4, 75, []string{"78.4°C", "75°C"}, []string{"78.4%", "75%"}},
		{"diskTemperature", 61, 55, []string{"61.0°C", "55°C"}, []string{"61.0%", "55%"}},
		{"networkIn", 12.5, 10, []string{"12.5 MB/s", "10 MB/s"}, []string{"12.5%", "10%"}},
		{"diskRead", 240.04, 200, []string{"240.0 MB/s", "200 MB/s"}, []string{"240.0%"}},
		{"disk-wearout", 9, 10, []string{"9.0%", "10%"}, nil},
		{"docker-container-memory-limit", 95.5, 90, []string{"95.5%", "90%"}, nil},
		{"docker-service-health", 50, 25, []string{"50.0%", "25%"}, nil},
		{"offline", 0, 0, nil, []string{"0.0%", "0%"}},
	}

	manager := NewNotificationManager("")
	defer manager.Stop()
	start := time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)
	for _, provider := range GetWebhookTemplates() {
		if !strings.Contains(provider.PayloadTemplate, "ValueFormatted") {
			continue
		}
		for _, tc := range cases {
			t.Run(provider.Service+"/"+tc.alertType, func(t *testing.T) {
				alert := &alerts.Alert{
					ID: "synthetic::" + tc.alertType, Type: tc.alertType, Level: alerts.AlertLevelWarning,
					ResourceID: "synthetic-resource", ResourceName: "synthetic-resource", Node: "synthetic-node",
					Message: "synthetic alert", Value: tc.value, Threshold: tc.threshold, StartTime: start,
				}
				data := manager.prepareWebhookData(alert, map[string]interface{}{"routing_key": "synthetic"})
				payload, err := manager.generatePayloadFromTemplateWithService(provider.PayloadTemplate, data, provider.Service)
				if err != nil {
					t.Fatalf("render: %v", err)
				}
				rendered := string(payload)
				for _, want := range tc.want {
					if !strings.Contains(rendered, want) {
						t.Errorf("payload missing %q:\n%s", want, rendered)
					}
				}
				for _, forbid := range tc.forbid {
					if strings.Contains(rendered, forbid) {
						t.Errorf("payload contains wrong unit %q:\n%s", forbid, rendered)
					}
				}
			})
		}
	}
}

// Every built-in template that shows a value must use the formatted fields
// rather than re-deriving a unit from .Type, so units stay in one place.
func TestBuiltInWebhookTemplatesDoNotHardCodeMetricUnits(t *testing.T) {
	t.Parallel()
	for _, provider := range GetWebhookTemplates() {
		for _, source := range []string{provider.PayloadTemplate, provider.ResolvedPayloadTemplate} {
			for _, banned := range []string{`.Value}}%`, `.Threshold}}%`, `.Value}} MB/s`, `.Threshold}} MB/s`} {
				if strings.Contains(source, banned) {
					t.Errorf("%s template hard-codes a unit with %q", provider.Service, banned)
				}
			}
		}
	}
}
