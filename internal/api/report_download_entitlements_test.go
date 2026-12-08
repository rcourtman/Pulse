package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
	"github.com/stretchr/testify/require"
)

func TestReportDownloadsRequireEntitlements(t *testing.T) {
	// Unlike the browser suite's dev mock runtime, this fixture must exercise
	// the real licence gate. Seed two VMs in the real inventory and metrics store.
	t.Setenv("PULSE_DEV", "false")
	t.Setenv("PULSE_MOCK_MODE", "false")
	t.Setenv("PULSE_LICENSE_DEV_MODE", "false")

	token := "report-download-entitlements.12345678"
	cfg := newTestConfigWithTokens(t, newTokenRecord(t, token, []string{config.ScopeSettingsRead}, nil))
	cfg.AuthUser = "operator"
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "test")
	cleanupTestRouter(t, router)
	inventory, _, _, _, setVMCount := inventoryScheduleFixture(t)
	setVMCount(2)
	router.reportingHandlers.mtMonitor.Store(inventory.reportMonitorManager())

	store, err := metrics.NewStore(metrics.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	now := time.Now().UTC()
	targets := []multiReportResourceEntry{
		{ResourceType: "vm", ResourceID: "fixture-node-100"},
		{ResourceType: "vm", ResourceID: "fixture-node-101"},
	}
	for i, target := range targets {
		for _, tier := range []metrics.Tier{metrics.TierRaw, metrics.TierMinute, metrics.TierHourly, metrics.TierDaily} {
			store.WriteWithTier("vm", target.ResourceID, "cpu", float64(11+i*10), now.Add(-30*time.Minute), tier)
		}
	}
	store.Flush()
	original := reporting.GetEngine()
	reporting.SetEngine(reporting.NewReportEngine(reporting.EngineConfig{
		MetricsStoreForOrg: func(string) (*metrics.Store, error) { return store, nil },
	}))
	t.Cleanup(func() { reporting.SetEngine(original) })

	single, err := json.Marshal(map[string]string{
		"resourceType": targets[0].ResourceType, "resourceId": targets[0].ResourceID,
		"format": "csv", "metricType": "cpu",
	})
	require.NoError(t, err)
	fleet, err := json.Marshal(multiReportRequestBody{Resources: targets, Format: "csv", MetricType: "cpu"})
	require.NoError(t, err)

	for _, tc := range []struct {
		name, path, prefix string
		body               []byte
	}{
		{"single", "/api/admin/reports/generate", "report-", single},
		{"fleet", "/api/admin/reports/generate-multi", "fleet-report-", fleet},
	} {
		generate := func() *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-API-Token", token)
			w := httptest.NewRecorder()
			router.Handler().ServeHTTP(w, req)
			return w
		}

		t.Run(tc.name+"/community", func(t *testing.T) {
			setLicenseTierForHandlersForTests(t, router.licenseHandlers, "default", licensing.TierFree)
			w := generate()
			require.Equal(t, http.StatusPaymentRequired, w.Code, w.Body.String())
			var gate struct {
				Feature    string `json:"feature"`
				UpgradeURL string `json:"upgrade_url"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gate))
			require.Equal(t, licensing.FeatureAdvancedReporting, gate.Feature)
			require.NotEmpty(t, gate.UpgradeURL)
			require.Empty(t, w.Header().Get("Content-Disposition"))
		})

		t.Run(tc.name+"/pro", func(t *testing.T) {
			setLicenseTierForHandlersForTests(t, router.licenseHandlers, "default", licensing.TierPro)
			w := generate()
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			mediaType, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
			require.NoError(t, err)
			require.Equal(t, "text/csv", mediaType)
			disposition, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
			require.NoError(t, err)
			require.Equal(t, "attachment", disposition)
			require.Regexp(t, "^"+tc.prefix+".+\\.csv$", params["filename"])
			parser := csv.NewReader(w.Body)
			parser.FieldsPerRecord = -1 // Report metadata, summary and data have distinct columns.
			rows, err := parser.ReadAll()
			require.NoError(t, err)
			if tc.name == "single" {
				require.Contains(t, rows, []string{"# Resource ID:", targets[0].ResourceID})
				require.Contains(t, rows, []string{"# Total Data Points:", "1"})
			} else {
				require.Contains(t, rows, []string{"# Resources:", "2"})
				require.Contains(t, rows, []string{"# Total Data Points:", "2"})
			}
		})
	}
}
