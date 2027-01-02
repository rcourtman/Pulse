package alerts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// waitForActiveAlertsSaveIdle waits until any background saveActiveAlertsAsync
// worker queued by setup mutations (such as checkPBSOffline or AcknowledgeAlert)
// has finished so later filesystem/store assertions and fault injection run
// deterministically without racing an in-flight async checkpoint.
func waitForActiveAlertsSaveIdle(t *testing.T, m *Manager) {
	t.Helper()
	// Only a hang should end this wait. A busy disk can hold one save for seconds.
	deadline := time.Now().Add(time.Minute)
	for {
		m.stopMu.RLock()
		idle := !m.activeSaveRunning && !m.activeSavePending
		m.stopMu.RUnlock()
		if idle {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for async active alert save worker to become idle")
		}
		time.Sleep(time.Millisecond)
	}
}

// Refreshing one of many open outages updates SQLite sparsely without rewriting
// active-alerts.json on every poll, while preserving crash recovery from SQLite,
// immediate mirror updates on structural changes, full mirror flush on clean
// shutdown (downgrade safety), and atomic fallback if SQLite fails (#1966).
func TestSteadyOutageRefreshSkipsMirrorRewriteAndPreservesSafety(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	alertsDir := filepath.Join(dataDir, "alerts")
	var syncCalls atomic.Int32

	m := NewManagerWithDataDir(dataDir, WithDurableAlertStore())
	m.activeRecoveryDirSync = func(path string) error {
		syncCalls.Add(1)
		return syncActiveAlertsDirectory(path)
	}
	t.Cleanup(m.Stop)
	if !m.activeStateAuthoritative.Load() {
		t.Fatal("durable manager did not establish SQLite authority")
	}

	const totalOutages = 128
	pbsInstances := make([]models.PBSInstance, totalOutages)
	for i := range totalOutages {
		pbsInstances[i] = models.PBSInstance{
			ID:     fmt.Sprintf("pbs-%03d", i),
			Name:   fmt.Sprintf("Backup Server %03d", i),
			Host:   fmt.Sprintf("pbs-%03d.example.local", i),
			Status: "offline",
		}
		// Three observations satisfy the PBS offline confirmation rule.
		for range 3 {
			m.checkPBSOffline(pbsInstances[i])
		}
	}
	if got := len(m.GetActiveAlerts()); got != totalOutages {
		t.Fatalf("opened %d PBS outage alerts, want %d", got, totalOutages)
	}
	// Acknowledge one outage so we verify acknowledgements survive every path.
	ackTargetID := canonicalConnectivityStateID(pbsInstances[1].ID)
	if err := m.AcknowledgeAlert(ackTargetID, "operator"); err != nil {
		t.Fatalf("AcknowledgeAlert(%s): %v", ackTargetID, err)
	}
	waitForActiveAlertsSaveIdle(t, m)
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("baseline SaveActiveAlerts: %v", err)
	}

	mirrorPath := filepath.Join(alertsDir, "active-alerts.json")
	capturePath := filepath.Join(alertsDir, "active-alerts.capture.json")
	walPath := filepath.Join(alertsDir, "events.db-wal")

	mirrorBefore, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatalf("stat baseline mirror: %v", err)
	}
	captureBefore, err := os.Stat(capturePath)
	if err != nil {
		t.Fatalf("stat baseline capture: %v", err)
	}
	walSize := func() int64 {
		info, err := os.Stat(walPath)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatalf("stat wal: %v", err)
		}
		return info.Size()
	}
	walBefore := walSize()
	syncsBefore := syncCalls.Load()

	// Refresh one of the 128 open outages 10 times and advance disabled-escalation
	// EscalationFrom ticks; SQLite records the volatile timestamps sparsely without
	// rewriting active-alerts.json or re-syncing the alerts directory.
	const refreshes = 10
	refreshedID := canonicalConnectivityStateID(pbsInstances[0].ID)
	var latestObserved time.Time
	for i := range refreshes {
		time.Sleep(2 * time.Millisecond)
		m.checkPBSOffline(pbsInstances[0])
		if i == refreshes/2 {
			m.applyEscalations()
		}
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("steady refresh SaveActiveAlerts #%d: %v", i+1, err)
		}
	}
	m.mu.RLock()
	liveRefreshed, ok := testLookupActiveAlert(t, m, refreshedID)
	if !ok {
		m.mu.RUnlock()
		t.Fatalf("refreshed alert %s missing", refreshedID)
	}
	latestObserved = liveRefreshed.LastSeen
	latestEscalationFrom := liveRefreshed.EscalationFrom
	m.mu.RUnlock()

	mirrorAfter, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatalf("stat mirror after refreshes: %v", err)
	}
	captureAfter, err := os.Stat(capturePath)
	if err != nil {
		t.Fatalf("stat capture after refreshes: %v", err)
	}
	if !os.SameFile(mirrorBefore, mirrorAfter) {
		t.Fatalf("steady outage refreshes replaced active-alerts.json (size=%d bytes)", mirrorAfter.Size())
	}
	if !os.SameFile(captureBefore, captureAfter) {
		t.Fatal("steady outage refreshes replaced active-alerts.capture.json")
	}
	if got := syncCalls.Load(); got != syncsBefore {
		t.Fatalf("steady outage refreshes synced alerts directory %d extra times", got-syncsBefore)
	}
	walAfter := walSize()
	t.Logf("128 outages x %d refreshes: mirror_size=%d mirror_rewrites=0 dir_syncs=0 wal_delta=%d bytes",
		refreshes, mirrorBefore.Size(), walAfter-walBefore)

	// Simulate crash restart (halt background workers and close SQLite without
	// Stop flushing the mirror): SQLite must restore all 128 outages with the
	// latest LastSeen/EscalationFrom/Evidence and acknowledgement.
	m.stopOnce.Do(func() {
		m.stopMu.Lock()
		m.stopping = true
		closeSignalChannel(m.escalationStop)
		closeSignalChannel(m.cleanupStop)
		m.stopMu.Unlock()
		m.workerWG.Wait()
		m.stopMu.Lock()
		m.callbacksClosed = true
		m.stopMu.Unlock()
		m.callbackWG.Wait()
		if m.historyManager != nil {
			m.historyManager.Stop()
		}
		m.SetEventLog(nil)
	})
	crashRestarted := NewManagerWithDataDir(dataDir, WithDurableAlertStore())
	t.Cleanup(crashRestarted.Stop)
	if !crashRestarted.activeStateAuthoritative.Load() {
		t.Fatal("crash-restarted manager did not restore SQLite authority")
	}
	crashRestarted.mu.RLock()
	if got := len(crashRestarted.activeAlerts); got != totalOutages {
		crashRestarted.mu.RUnlock()
		t.Fatalf("crash restart restored %d alerts, want %d", got, totalOutages)
	}
	restored0, ok0 := testLookupActiveAlert(t, crashRestarted, refreshedID)
	restoredAck, okAck := testLookupActiveAlert(t, crashRestarted, ackTargetID)
	crashRestarted.mu.RUnlock()
	if !ok0 || !restored0.LastSeen.Equal(latestObserved) || !restored0.EscalationFrom.Equal(latestEscalationFrom) {
		t.Fatalf("crash restart lost latest observation on %s: ok=%v lastSeen=%v (want %v) escalationFrom=%v (want %v)",
			refreshedID, ok0, restored0.LastSeen, latestObserved, restored0.EscalationFrom, latestEscalationFrom)
	}
	if !okAck || !restoredAck.Acknowledged || restoredAck.AckUser != "operator" {
		t.Fatalf("crash restart lost acknowledgement on %s: %+v", ackTargetID, restoredAck)
	}

	// Structural change (acknowledging another outage) must update active-alerts.json immediately.
	secondAckID := canonicalConnectivityStateID(pbsInstances[2].ID)
	if err := crashRestarted.AcknowledgeAlert(secondAckID, "second-op"); err != nil {
		t.Fatalf("AcknowledgeAlert(%s): %v", secondAckID, err)
	}
	waitForActiveAlertsSaveIdle(t, crashRestarted)
	if err := crashRestarted.SaveActiveAlerts(); err != nil {
		t.Fatalf("SaveActiveAlerts after structural change: %v", err)
	}
	mirrorAfterAck, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatalf("stat mirror after ack: %v", err)
	}
	if os.SameFile(mirrorBefore, mirrorAfterAck) {
		t.Fatal("structural acknowledgement change did not update active-alerts.json")
	}

	// One more steady refresh skips the mirror, then clean Stop() must flush
	// the latest observation into active-alerts.json for downgrade safety.
	time.Sleep(2 * time.Millisecond)
	crashRestarted.checkPBSOffline(pbsInstances[0])
	if err := crashRestarted.SaveActiveAlerts(); err != nil {
		t.Fatalf("steady refresh before stop: %v", err)
	}
	mirrorBeforeStop, err := os.Stat(mirrorPath)
	if err != nil {
		t.Fatalf("stat mirror before stop: %v", err)
	}
	if !os.SameFile(mirrorAfterAck, mirrorBeforeStop) {
		t.Fatal("steady refresh after ack unexpectedly rewrote active-alerts.json")
	}
	crashRestarted.mu.RLock()
	finalAlert, okFinal := testLookupActiveAlert(t, crashRestarted, refreshedID)
	crashRestarted.mu.RUnlock()
	if !okFinal {
		t.Fatalf("refreshed alert %s missing before stop", refreshedID)
	}
	finalObserved := finalAlert.LastSeen

	crashRestarted.Stop()
	rawMirror, err := os.ReadFile(mirrorPath)
	if err != nil {
		t.Fatalf("read mirror after stop: %v", err)
	}
	var mirrored []*Alert
	if err := json.Unmarshal(rawMirror, &mirrored); err != nil {
		t.Fatalf("unmarshal mirror after stop: %v", err)
	}
	if len(mirrored) != totalOutages {
		t.Fatalf("mirror after stop holds %d alerts, want %d", len(mirrored), totalOutages)
	}
	foundFinal := false
	for _, a := range mirrored {
		if a.ID == refreshedID && a.LastSeen.Equal(finalObserved) {
			foundFinal = true
			break
		}
	}
	if !foundFinal {
		t.Fatalf("clean Stop() did not flush latest observation %v for %s to active-alerts.json", finalObserved, refreshedID)
	}
}

func TestSteadyRefreshStillRepairsTamperedMirrorAndFallsBackOnSQLiteFailure(t *testing.T) {
	t.Parallel()
	t.Run("repairs removed or insecure mirror on steady refresh", func(t *testing.T) {
		dataDir := t.TempDir()
		m := NewManagerWithDataDir(dataDir, WithDurableAlertStore())
		t.Cleanup(m.Stop)

		pbs := models.PBSInstance{ID: "pbs-repair", Name: "PBS Repair", Host: "pbs.local", Status: "offline"}
		for range 3 {
			m.checkPBSOffline(pbs)
		}
		waitForActiveAlertsSaveIdle(t, m)
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("baseline SaveActiveAlerts: %v", err)
		}

		mirrorPath := filepath.Join(dataDir, "alerts", "active-alerts.json")
		if runtime.GOOS != "windows" {
			if err := os.Chmod(mirrorPath, 0o644); err != nil {
				t.Fatalf("chmod mirror: %v", err)
			}
			time.Sleep(2 * time.Millisecond)
			m.checkPBSOffline(pbs)
			if err := m.SaveActiveAlerts(); err != nil {
				t.Fatalf("SaveActiveAlerts after chmod: %v", err)
			}
			info, err := os.Lstat(mirrorPath)
			if err != nil || info.Mode().Perm() != alertsFilePerm {
				t.Fatalf("mirror permissions after steady refresh = (%v, %v), want %v", info.Mode(), err, alertsFilePerm)
			}
		}

		if err := os.Remove(mirrorPath); err != nil {
			t.Fatalf("remove mirror: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
		m.checkPBSOffline(pbs)
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("SaveActiveAlerts after remove: %v", err)
		}
		if info, err := os.Lstat(mirrorPath); err != nil || !info.Mode().IsRegular() {
			t.Fatalf("removed mirror was not recreated on steady refresh: %v", err)
		}
	})

	t.Run("falls back atomically to mirror and degraded marker when SQLite fails", func(t *testing.T) {
		dataDir := t.TempDir()
		m := NewManagerWithDataDir(dataDir, WithDurableAlertStore())
		t.Cleanup(m.Stop)

		pbs := models.PBSInstance{ID: "pbs-fallback", Name: "PBS Fallback", Host: "pbs.local", Status: "offline"}
		for range 3 {
			m.checkPBSOffline(pbs)
		}
		waitForActiveAlertsSaveIdle(t, m)
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("baseline SaveActiveAlerts: %v", err)
		}

		// Close SQLite to inject a checkpoint failure on a steady refresh.
		store := m.eventLogStore()
		if store == nil {
			t.Fatal("event log store unavailable")
		}
		if m.activeStateDegraded() {
			t.Fatal("manager entered degraded state before SQLite close")
		}
		store.Close()

		time.Sleep(2 * time.Millisecond)
		m.checkPBSOffline(pbs)
		alertID := canonicalConnectivityStateID(pbs.ID)
		m.mu.RLock()
		fallbackAlert, okFallback := testLookupActiveAlert(t, m, alertID)
		m.mu.RUnlock()
		if !okFallback {
			t.Fatalf("alert %s missing before fallback save", alertID)
		}
		wantSeen := fallbackAlert.LastSeen

		if err := m.SaveActiveAlerts(); err == nil {
			t.Fatal("SaveActiveAlerts succeeded after SQLite store closed")
		}
		if _, err := os.Stat(filepath.Join(dataDir, "alerts", activeStateDegradedMarker)); err != nil {
			t.Fatalf("degraded marker missing after SQLite failure: %v", err)
		}
		rawMirror, err := os.ReadFile(filepath.Join(dataDir, "alerts", "active-alerts.json"))
		if err != nil {
			t.Fatalf("read fallback mirror: %v", err)
		}
		var alerts []*Alert
		if err := json.Unmarshal(rawMirror, &alerts); err != nil {
			t.Fatalf("unmarshal fallback mirror: %v", err)
		}
		if len(alerts) != 1 || alerts[0].ID != alertID || !alerts[0].LastSeen.Equal(wantSeen) {
			t.Fatalf("fallback mirror did not capture latest steady refresh: got %+v want lastSeen=%v", alerts, wantSeen)
		}
	})
}
