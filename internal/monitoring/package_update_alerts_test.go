//go:build !release

package monitoring

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestPackageUpdateWebhookWithoutCommandAccess(t *testing.T) {
	payloads := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		select {
		case payloads <- string(data):
		default:
			t.Error("unexpected extra webhook")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	notifier := notifications.NewNotificationManagerWithDataDir("http://pulse.example", t.TempDir())
	defer notifier.Stop()
	if err := notifier.UpdateAllowedPrivateCIDRs("127.0.0.1/32,::1/128"); err != nil {
		t.Fatal(err)
	}
	notifier.SetGroupingWindow(0)
	notifier.AddWebhook(notifications.WebhookConfig{ID: "updates", URL: server.URL, Service: "generic", Enabled: true})
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationActive
	cfg.PackageUpdateMinimum = 5
	cfg.Schedule.QuietHours.Enabled = false
	manager.UpdateConfig(cfg)
	monitor := &Monitor{state: models.NewState(), alertManager: manager, notificationMgr: notifier}
	defer monitor.notificationProducers.stop()
	notifier.SetOccurrenceLifecycleProvider(manager.NotificationOccurrenceLifecycle)
	manager.SetAlertCallback(monitor.handleAlertFired)
	now := time.Now()
	report := agentshost.Report{Host: agentshost.HostInfo{
		APTChecksEnabled: new(true),
		PackageUpdates: &agentshost.PackageUpdateStatus{
			Supported: true, Manager: "apt", PendingCount: 5, CheckedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour),
			Packages: []agentshost.PackageUpdate{{Name: "private-package", InstalledVersion: "1", AvailableVersion: "2"}},
		},
	}}
	host := models.Host{ID: "library", Hostname: "library", Status: "online", LastSeen: now, Platform: "linux",
		CommandsEnabled: false, APTCheckState: "enabled", PackageUpdates: convertHostPackageUpdateStatus(&report, now)}
	registry := unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())
	syncHost := func() {
		registry.IngestRecords(unifiedresources.SourceAgent, []unifiedresources.IngestRecord{unifiedresources.HostIngestRecord(host)})
		resources := registry.List()
		if len(resources) != 1 || len(resources[0].Capabilities) != 0 {
			t.Fatal("expected one monitoring-only machine")
		}
		monitor.syncUnifiedResourceAlertsToState(resources, monitor.mockModeFence.begin())
	}
	syncHost()
	syncHost()
	select {
	case body := <-payloads:
		if !strings.Contains(body, "library") || !strings.Contains(body, "5 package updates available") || strings.Contains(body, "private-package") {
			t.Fatalf("unexpected notification: %s", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("missing package notification, active alerts: %+v", manager.GetActiveAlerts())
	}
	report.Host.APTChecksEnabled = new(false)
	host.APTCheckState = "disabled"
	host.PackageUpdates = convertHostPackageUpdateStatus(&report, now)
	syncHost()
	if len(manager.GetActiveAlerts()) != 0 || len(manager.GetRecentlyResolved()) != 0 {
		t.Fatal("withdrawal should retire silently")
	}
}
