package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

// gapAlertMonitor runs the handlers against real managers and real storage, so
// the tests read back what a restart would load.
type gapAlertMonitor struct {
	AlertMonitor
	manager     AlertManager
	persistence *gapAlertPersistence
	notifier    *notifications.NotificationManager
	synced      int
}

func (m *gapAlertMonitor) GetAlertManager() AlertManager           { return m.manager }
func (m *gapAlertMonitor) GetConfigPersistence() ConfigPersistence { return m.persistence }
func (m *gapAlertMonitor) GetNotificationManager() *notifications.NotificationManager {
	return m.notifier
}
func (m *gapAlertMonitor) SyncAlertState() { m.synced++ }

type gapAlertPersistence struct {
	*config.ConfigPersistence
	saveErr error
}

func (p *gapAlertPersistence) SaveAlertConfig(cfg alerts.AlertConfig) error {
	if p.saveErr != nil {
		return p.saveErr
	}
	return p.ConfigPersistence.SaveAlertConfig(cfg)
}

func newGapAlertHandlers(t *testing.T, state alerts.ActivationState) (*AlertHandlers, *gapAlertMonitor) {
	t.Helper()
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = state
	cfg.ActivationTime = nil
	manager.UpdateConfig(cfg)

	persistence := &gapAlertPersistence{ConfigPersistence: config.NewConfigPersistence(t.TempDir())}
	if err := persistence.SaveAlertConfig(manager.GetConfig()); err != nil {
		t.Fatalf("seed alert config: %v", err)
	}
	notifier := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(notifier.Stop)
	notifier.SetEnabled(state == alerts.ActivationActive)

	monitor := &gapAlertMonitor{manager: manager, persistence: persistence, notifier: notifier}
	return NewAlertHandlers(nil, monitor, nil), monitor
}

func gapAlertRequest(h *AlertHandlers, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.HandleAlerts(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func (m *gapAlertMonitor) savedConfig(t *testing.T) alerts.AlertConfig {
	t.Helper()
	saved, err := m.persistence.LoadAlertConfig()
	if err != nil {
		t.Fatalf("reload alert config: %v", err)
	}
	return *saved
}

// Activating must keep the thresholds and schedule the user already saved.
func TestActivateAlertsKeepsSavedSettings(t *testing.T) {
	h, monitor := newGapAlertHandlers(t, alerts.ActivationPending)
	if rec := gapAlertRequest(h, http.MethodPut, "/api/alerts/config",
		`{"schedule":{"cooldown":42},"overrides":{"guest-1":{"disabled":true}}}`); rec.Code != http.StatusOK {
		t.Fatalf("save = %d: %s", rec.Code, rec.Body)
	}
	if rec := gapAlertRequest(h, http.MethodPost, "/api/alerts/activate", ""); rec.Code != http.StatusOK {
		t.Fatalf("activate = %d: %s", rec.Code, rec.Body)
	}
	saved := monitor.savedConfig(t)
	if saved.Schedule.Cooldown != 42 || !saved.Overrides["guest-1"].Disabled {
		t.Fatalf("activation lost saved settings: cooldown=%d overrides=%v", saved.Schedule.Cooldown, saved.Overrides)
	}
}

// A refused save must change nothing, even when a valid field comes first.
func TestUpdateAlertConfigRefusesInvalidInputWithoutPartialChange(t *testing.T) {
	for name, body := range map[string]string{
		"wrong type after a valid field": `{"enabled":false,"schedule":{"cooldown":"soon"}}`,
		"truncated body":                 `{"enabled":false,"schedule":{"cooldown":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, monitor := newGapAlertHandlers(t, alerts.ActivationActive)
			before, _ := json.Marshal(monitor.manager.GetConfig())
			savedBefore, _ := json.Marshal(monitor.savedConfig(t))

			if rec := gapAlertRequest(h, http.MethodPut, "/api/alerts/config", body); rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
			if after, _ := json.Marshal(monitor.manager.GetConfig()); !bytes.Equal(before, after) {
				t.Fatalf("refused update changed the running config\nbefore %s\nafter  %s", before, after)
			}
			if after, _ := json.Marshal(monitor.savedConfig(t)); !bytes.Equal(savedBefore, after) {
				t.Fatal("refused update changed the saved config")
			}
			if !monitor.notifier.IsEnabled() {
				t.Fatal("refused update turned delivery off")
			}
		})
	}
}

// Schedule choices saved on the alerts page must reach the sender at once;
// otherwise recovery messages keep arriving, or stop, until a restart.
func TestUpdateAlertConfigAppliesScheduleToDelivery(t *testing.T) {
	h, monitor := newGapAlertHandlers(t, alerts.ActivationActive)
	for _, notifyOnResolve := range []bool{true, false, true} {
		body := fmt.Sprintf(`{"schedule":{"notifyOnResolve":%t}}`, notifyOnResolve)
		if rec := gapAlertRequest(h, http.MethodPut, "/api/alerts/config", body); rec.Code != http.StatusOK {
			t.Fatalf("save = %d: %s", rec.Code, rec.Body)
		}
		if got := monitor.notifier.GetNotifyOnResolve(); got != notifyOnResolve {
			t.Fatalf("sender notifyOnResolve = %t, want %t", got, notifyOnResolve)
		}
		if got := monitor.savedConfig(t).Schedule.NotifyOnResolve; got != notifyOnResolve {
			t.Fatalf("saved notifyOnResolve = %t, want %t", got, notifyOnResolve)
		}
	}
	if !monitor.notifier.IsEnabled() {
		t.Fatal("a schedule edit turned delivery off")
	}
	if rec := gapAlertRequest(h, http.MethodPut, "/api/alerts/config", `{"enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("disable = %d: %s", rec.Code, rec.Body)
	}
	if monitor.notifier.IsEnabled() {
		t.Fatal("delivery stayed on after alerts were turned off")
	}
}

type gapAckManager struct {
	AlertManager
	acknowledged map[string]string
}

func (m *gapAckManager) AcknowledgeAlert(id, user string) error {
	if id == "gone" {
		return fmt.Errorf("%w: %s", alerts.ErrAlertNotFound, id)
	}
	m.acknowledged[id] = user
	return nil
}

func (m *gapAckManager) ClearAlert(id string) bool { return id != "gone" }

// Acknowledging several alerts must say which failed, and record the signed-in
// person rather than a name typed into the request.
func TestBulkAlertActionsReportEachOutcome(t *testing.T) {
	for _, action := range []string{"acknowledge", "clear"} {
		t.Run(action, func(t *testing.T) {
			manager := &gapAckManager{acknowledged: map[string]string{}}
			monitor := &gapAlertMonitor{manager: manager}
			h := NewAlertHandlers(nil, monitor, nil)
			send := func(body string) map[string]bool {
				rec := httptest.NewRecorder()
				rec.Header().Set("X-Authenticated-User", "alice")
				h.HandleAlerts(rec, httptest.NewRequest(http.MethodPost, "/api/alerts/bulk/"+action, strings.NewReader(body)))
				var resp struct {
					Results []struct {
						AlertIdentifier string `json:"alertIdentifier"`
						Success         bool   `json:"success"`
						Error           string `json:"error"`
					} `json:"results"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
				}
				outcomes := map[string]bool{}
				for _, result := range resp.Results {
					outcomes[result.AlertIdentifier] = result.Success
					if result.Success != (result.Error == "") {
						t.Errorf("%s: success=%t with error %q", result.AlertIdentifier, result.Success, result.Error)
					}
				}
				return outcomes
			}

			got := send(`{"alertIdentifiers":["open-1","gone","open-2"],"user":"mallory"}`)
			if len(got) != 3 || !got["open-1"] || got["gone"] || !got["open-2"] {
				t.Fatalf("outcomes = %v", got)
			}
			if monitor.synced == 0 {
				t.Fatal("open pages were not told about the change")
			}
			if action == "acknowledge" && (manager.acknowledged["open-1"] != "alice" || manager.acknowledged["open-2"] != "alice") {
				t.Fatalf("acknowledged by %v, want the signed-in user", manager.acknowledged)
			}
		})
	}
}

// One organization's alert settings must never be read or changed through
// another organization's request.
func TestAlertConfigStaysWithinTheRequestOrganization(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	tenants := config.NewMultiTenantPersistence(dir)
	for _, org := range []string{"org-a", "org-b"} {
		if err := tenants.SaveOrganization(&models.Organization{ID: org, DisplayName: org}); err != nil {
			t.Fatal(err)
		}
	}
	monitors := monitoring.NewMultiTenantMonitor(&config.Config{DataPath: dir, ConfigPath: dir}, tenants, nil)
	t.Cleanup(monitors.Stop)
	h := NewAlertHandlers(monitors, nil, nil)

	do := func(org, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), apicontext.OrgIDContextKey, org))
		rec := httptest.NewRecorder()
		h.HandleAlerts(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s in %s = %d: %s", method, path, org, rec.Code, rec.Body)
		}
		return rec
	}
	cooldown := func(org string) int {
		var cfg alerts.AlertConfig
		if err := json.Unmarshal(do(org, http.MethodGet, "/api/alerts/config", "").Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg.Schedule.Cooldown
	}

	cooldowns := map[string]int{"default": 11, "org-a": 22, "org-b": 33}
	for org, minutes := range cooldowns {
		do(org, http.MethodPut, "/api/alerts/config", fmt.Sprintf(`{"schedule":{"cooldown":%d}}`, minutes))
	}
	for org, want := range cooldowns {
		if got := cooldown(org); got != want {
			t.Errorf("%s cooldown = %d, want its own %d", org, got, want)
		}
	}
}
