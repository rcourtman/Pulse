package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A datastore closed on purpose must not silence alerts about old backups. In the
// control case PBS refuses the same way but does not say why.
func TestClosedDatastoreStillRaisesBackupAge(t *testing.T) {
	for _, control := range []bool{true, false} {
		f := newPBSNamespacePollFixture(t)
		f.backupAt.Store(time.Now().Add(-10 * 24 * time.Hour).Unix())
		f.poll(t, "pbs-main")
		manager := alerts.NewManagerWithDataDir(t.TempDir())
		t.Cleanup(manager.Stop)
		manager.UpdateConfig(alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationActive,
			BackupDefaults: alerts.BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}})
		f.m.alertManager = manager
		listing := `{"data":[{"store":"archive","maintenance":"offline"}]}`
		if control {
			listing = `{"data":[{"store":"archive"}]}`
		}
		reason := "datastore 'archive' is in offline maintenance mode"
		f.datastoreBody.Store(&listing)
		f.closed.Store(&reason)
		f.poll(t, "pbs-main")
		n := 0
		for _, a := range manager.GetActiveAlerts() {
			t.Logf("control=%v %s %s %s", control, a.Type, a.Level, a.Message)
			if strings.Contains(a.Type, "backup") {
				n++
			}
		}
		if n == 0 {
			t.Errorf("control=%v: no backup-age alert for a 10 day old backup", control)
		}
	}
}

func closedDatastoreGCEvidence(t *testing.T, closedWhy bool) []models.PBSJobHealthEvidence {
	closed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var data any = []any{}
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if closed && strings.HasPrefix(p, "/admin/datastore/") {
			http.Error(w, "datastore is not mounted", 400)
			return
		}
		switch p {
		case "/version":
			data = map[string]any{"version": "3.4.2"}
		case "/admin/datastore":
			row := map[string]any{"store": "archive", "mount-status": "mounted"}
			if closed && closedWhy {
				row["mount-status"] = "notmounted"
			}
			data = []any{row}
		case "/admin/datastore/archive/status":
			data = map[string]any{"total": 4096, "used": 1024, "avail": 3072}
		case "/admin/datastore/archive/gc":
			data = map[string]any{"store": "archive", "schedule": "daily", "last-run-state": "unable to open chunk store", "last-run-endtime": time.Now().Add(-36 * 24 * time.Hour).Unix(), "last-run-upid": "UPID:old"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(server.Close)
	inst := config.PBSInstance{Name: "pbs", Host: server.URL, MonitorDatastores: true, MonitorGarbageJobs: true}
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{inst})
	c := newPBSHealthTestClient(t, server.URL)
	m.pollPBSInstance(context.Background(), "pbs", c)
	if got := m.state.GetSnapshot().PBSInstances[0].JobHealthEvidence; len(got) != 1 || got[0].Posture != "critical" {
		t.Fatalf("before: %+v", got)
	}
	closed = true
	m.pollPBSInstance(context.Background(), "pbs", c)
	return m.state.GetSnapshot().PBSInstances[0].JobHealthEvidence
}

func TestClosedDatastoreKeepsGCFailure(t *testing.T) {
	for _, why := range []bool{false, true} {
		failed := 0
		for _, e := range closedDatastoreGCEvidence(t, why) {
			if e.Posture == "critical" {
				failed++
			}
		}
		if failed != 1 {
			t.Errorf("listing names closure=%v: failed GC jobs = %d, want the failure kept", why, failed)
		}
	}
}
