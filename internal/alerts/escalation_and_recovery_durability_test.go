package alerts

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

func TestReconcileActiveRecoveryHistoryPreservesDurableInternalFields(t *testing.T) {
	t.Parallel()

	t.Run("preserves durable internal fields on newer LastSeen and TypeEscalated", func(t *testing.T) {
		t.Parallel()
		store, err := eventlog.OpenInMemory()
		if err != nil {
			t.Fatalf("open in-memory event log: %v", err)
		}
		defer store.Close()

		base := time.Now().UTC().Truncate(time.Second).Add(-30 * time.Minute)
		flappingUntil := base.Add(45 * time.Minute)
		heldAt := base.Add(2 * time.Minute)
		escalationFrom := base.Add(3 * time.Minute)
		notifiedAt := base.Add(4 * time.Minute)

		existing := &Alert{
			ID:               "node-1-cpu",
			Type:             "cpu",
			Level:            AlertLevelCritical,
			ResourceID:       "node-1",
			StartTime:        base,
			LastSeen:         base.Add(5 * time.Minute),
			LastNotified:     &notifiedAt,
			NotificationHeld: true,
			FlappingUntil:    flappingUntil,
			HeldAt:           heldAt,
			EscalationFrom:   escalationFrom,
			CriticalNotice:   criticalNoticeSent,
		}
		boundary := store.JournalBoundary()

		// Simulate what recordAlertEvent writes: cloneAlertForOutput strips internal fields.
		escalatedAt := base.Add(15 * time.Minute)
		escalated := existing.Clone()
		escalated.Level = AlertLevelWarning
		escalated.LastSeen = escalatedAt
		escalated.LastEscalation = 1
		escalated.EscalationTimes = []time.Time{escalatedAt}
		escalated.CriticalNotice = criticalNoticeEased
		escalatedOut := cloneAlertForOutput(escalated)
		snapshot, err := json.Marshal(escalatedOut)
		if err != nil {
			t.Fatalf("marshal escalated snapshot: %v", err)
		}
		if err := store.AppendDurable(eventlog.Event{
			Type:       eventlog.TypeEscalated,
			AlertID:    escalatedOut.ID,
			OccurredAt: escalatedAt,
			Snapshot:   snapshot,
		}); err != nil {
			t.Fatalf("append escalated event: %v", err)
		}

		recovered, err := reconcileActiveRecoveryHistory([]*Alert{existing}, store, boundary)
		if err != nil || len(recovered) != 1 {
			t.Fatalf("reconcileActiveRecoveryHistory = (%+v, %v), want 1 alert", recovered, err)
		}
		got := recovered[0]
		if got.LastEscalation != 1 || len(got.EscalationTimes) != 1 || !got.EscalationTimes[0].Equal(escalatedAt) {
			t.Fatalf("lost escalation progress: %+v", got)
		}
		if got.CriticalNotice != criticalNoticeEased {
			t.Fatalf("CriticalNotice = %q, want %q", got.CriticalNotice, criticalNoticeEased)
		}
		if !got.NotificationHeld || !got.FlappingUntil.Equal(flappingUntil) || !got.HeldAt.Equal(heldAt) || !got.EscalationFrom.Equal(escalationFrom) {
			t.Fatalf("lost durable internal fields on newer LastSeen replay: held=%v flapping=%v heldAt=%v escFrom=%v",
				got.NotificationHeld, got.FlappingUntil, got.HeldAt, got.EscalationFrom)
		}
	})

	t.Run("preserves CriticalNotice on newer LastNotified and restores EscalationFrom on unack", func(t *testing.T) {
		t.Parallel()
		store, err := eventlog.OpenInMemory()
		if err != nil {
			t.Fatalf("open in-memory event log: %v", err)
		}
		defer store.Close()

		base := time.Now().UTC().Truncate(time.Second).Add(-25 * time.Minute)
		firstNotified := base.Add(1 * time.Minute)
		secondNotified := base.Add(6 * time.Minute)
		unackAt := base.Add(10 * time.Minute)

		existing := &Alert{
			ID:             "node-2-memory",
			Type:           "memory",
			Level:          AlertLevelCritical,
			ResourceID:     "node-2",
			StartTime:      base,
			LastSeen:       base.Add(2 * time.Minute),
			Acknowledged:   true,
			AckUser:        "operator",
			LastNotified:   &firstNotified,
			CriticalNotice: criticalNoticeSent,
			OperationalRecord: &operationaltrust.OperationalRecord{
				State: operationaltrust.OperationalOpen,
			},
		}
		boundary := store.JournalBoundary()

		unacked := existing.Clone()
		unacked.Acknowledged = false
		unacked.AckTime = nil
		unacked.AckUser = ""
		unacked.LastSeen = unackAt
		unacked.LastNotified = &secondNotified
		unackedOut := cloneAlertForOutput(unacked)
		snapshot, err := json.Marshal(unackedOut)
		if err != nil {
			t.Fatalf("marshal unack snapshot: %v", err)
		}
		if err := store.AppendDurable(eventlog.Event{
			Type:       eventlog.TypeUnacknowledged,
			AlertID:    unackedOut.ID,
			OccurredAt: unackAt,
			Snapshot:   snapshot,
		}); err != nil {
			t.Fatalf("append unack event: %v", err)
		}

		recovered, err := reconcileActiveRecoveryHistory([]*Alert{existing}, store, boundary)
		if err != nil || len(recovered) != 1 {
			t.Fatalf("reconcileActiveRecoveryHistory = (%+v, %v), want 1 alert", recovered, err)
		}
		got := recovered[0]
		if got.Acknowledged {
			t.Fatalf("expected unacknowledged state, got %+v", got)
		}
		if !got.EscalationFrom.Equal(unackAt) {
			t.Fatalf("EscalationFrom = %v, want %v", got.EscalationFrom, unackAt)
		}
		if got.CriticalNotice != criticalNoticeSent {
			t.Fatalf("CriticalNotice = %q, want %q", got.CriticalNotice, criticalNoticeSent)
		}
		if got.LastNotified == nil || !got.LastNotified.Equal(secondNotified) {
			t.Fatalf("LastNotified = %v, want %v", got.LastNotified, secondNotified)
		}
		if got.OperationalRecord == nil || got.OperationalRecord.State != operationaltrust.OperationalOpen {
			t.Fatalf("OperationalRecord lost on replay: %+v", got.OperationalRecord)
		}
	})
}

func TestEscalationPersistsProgressAndRevalidatesCriticalRepeats(t *testing.T) {
	t.Parallel()

	t.Run("escalation progress survives restart without re-firing level 1", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		now := time.Now().UTC().Truncate(time.Second).Add(-30 * time.Minute)

		m := NewManagerWithDataDir(dataDir)
		m.now = func() time.Time { return now }
		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.Escalation = EscalationConfig{
			Enabled: true,
			Levels:  []EscalationLevel{{After: 5, Notify: "email"}},
		}
		m.UpdateConfig(cfg)

		alert := &Alert{
			ID:             "node-esc-persist",
			Type:           "cpu",
			Level:          AlertLevelWarning,
			ResourceID:     "node-esc",
			StartTime:      now.Add(-10 * time.Minute),
			LastSeen:       now,
			CriticalNotice: criticalNoticeSent,
		}
		m.mu.Lock()
		m.setActiveAlertNoLock(alert.ID, alert)
		m.mu.Unlock()
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("seed SaveActiveAlerts: %v", err)
		}

		m.checkEscalations()
		waitForActiveAlertsSaveIdle(t, m)
		// Do not call Stop before inspecting disk: verify the async checkpoint itself persisted escalation.
		restarted := NewManagerWithDataDir(dataDir)
		t.Cleanup(restarted.Stop)
		m.Stop()

		restarted.mu.RLock()
		restored := testRequireActiveAlert(t, restarted, alert.ID)
		lastEsc := restored.LastEscalation
		escTimes := len(restored.EscalationTimes)
		notice := restored.CriticalNotice
		restarted.mu.RUnlock()
		if lastEsc != 1 || escTimes != 1 || notice != criticalNoticeEased {
			t.Fatalf("restored escalation state = (last=%d times=%d notice=%q), want (1, 1, %q)", lastEsc, escTimes, notice, criticalNoticeEased)
		}
	})

	t.Run("PrepareEscalationNotification revalidates critical repeats", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		now := time.Now().UTC().Truncate(time.Second)
		m.now = func() time.Time { return now }

		m.mu.Lock()
		m.config.Enabled = true
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation = EscalationConfig{
			Enabled:        true,
			RepeatCritical: true,
			RepeatEvery:    15,
			Levels:         []EscalationLevel{{After: 5, Notify: "webhook"}},
		}
		active := &Alert{
			ID:        "critical-repeat-check",
			Type:      "cpu",
			Level:     AlertLevelCritical,
			StartTime: now.Add(-30 * time.Minute),
			LastSeen:  now,
		}
		m.setActiveAlertNoLock(active.ID, active)
		repeatSnapshot := cloneAlertForOutput(active)
		repeatSnapshot.Reminder = true
		m.mu.Unlock()

		out, _, ok := m.PrepareEscalationNotification(repeatSnapshot, 1)
		if !ok || !out.Reminder {
			t.Fatalf("expected eligible repeat with Reminder=true, got ok=%v reminder=%v", ok, out != nil && out.Reminder)
		}

		// Alert easing to warning must block an in-flight critical repeat.
		m.mu.Lock()
		active.Level = AlertLevelWarning
		m.mu.Unlock()
		if _, _, ok := m.PrepareEscalationNotification(repeatSnapshot, 1); ok {
			t.Fatal("critical repeat admitted after alert eased to warning")
		}

		// Restoring critical, disabling RepeatCritical must block repeat.
		m.mu.Lock()
		active.Level = AlertLevelCritical
		m.config.Schedule.Escalation.RepeatCritical = false
		m.mu.Unlock()
		if _, _, ok := m.PrepareEscalationNotification(repeatSnapshot, 1); ok {
			t.Fatal("critical repeat admitted after RepeatCritical disabled")
		}

		// Appending a higher escalation level invalidates a repeat for the old final level.
		m.mu.Lock()
		m.config.Schedule.Escalation.RepeatCritical = true
		m.config.Schedule.Escalation.Levels = append(m.config.Schedule.Escalation.Levels, EscalationLevel{After: 30, Notify: "email"})
		m.mu.Unlock()
		if _, _, ok := m.PrepareEscalationNotification(repeatSnapshot, 1); ok {
			t.Fatal("critical repeat admitted for non-final escalation level")
		}
	})
}

func TestConfigPolicyResolutionsAndSeverityUpdatesPersistAcrossRestart(t *testing.T) {
	t.Parallel()

	t.Run("global offline disable, backup disable, and discrete recovery persist resolutions", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		m := NewManagerWithDataDir(dataDir)

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		m.UpdateConfig(cfg)

		nodeA := models.Node{ID: "pve1-nodeA", Name: "nodeA", Instance: "pve1", Status: "offline"}
		nodeB := models.Node{ID: "pve1-nodeB", Name: "nodeB", Instance: "pve1", Status: "offline"}
		for range 3 {
			m.CheckNode(nodeA)
			m.CheckNode(nodeB)
		}
		rollup, guests, byVMID := backupDateFixture("pve")
		m.CheckBackupsWithInventory([]recovery.ProtectionRollup{rollup}, guests, byVMID, nil)
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("seed SaveActiveAlerts: %v", err)
		}
		if got := len(m.GetActiveAlerts()); got != 3 {
			t.Fatalf("seeded active alerts = %d, want 3", got)
		}

		// Discrete recovery clears nodeA.
		nodeA.Status = "online"
		for range offlineRecoveryConfirmationsDefault {
			m.CheckNode(nodeA)
		}
		// Config update clears nodeB via DisableAllNodesOffline and backup-age via BackupDefaults.Enabled=false.
		cfg = m.GetConfig()
		cfg.DisableAllNodesOffline = true
		cfg.BackupDefaults.Enabled = false
		m.UpdateConfig(cfg)
		waitForActiveAlertsSaveIdle(t, m)

		// Verify disk state before calling Stop().
		restarted := NewManagerWithDataDir(dataDir)
		t.Cleanup(restarted.Stop)
		m.Stop()

		if got := restarted.GetActiveAlerts(); len(got) != 0 {
			t.Fatalf("resolved alerts resurrected on restart: %+v", got)
		}
	})

	t.Run("powered-off severity change persists across restart", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		m := NewManagerWithDataDir(dataDir)

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.GuestDefaults.PoweredOffSeverity = AlertLevelWarning
		m.UpdateConfig(cfg)

		guestID := "pve1:node1:101"
		stateKey, alert := testNewCanonicalAlert(guestID, canonicalPoweredStateSpecID(guestID), string(alertspecs.AlertSpecKindPoweredState), "powered-off")
		alert.Level = AlertLevelWarning
		alert.Metadata = map[string]interface{}{"resourceType": "vm"}
		m.mu.Lock()
		m.setActiveAlertNoLock(stateKey, alert)
		m.mu.Unlock()
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatalf("seed SaveActiveAlerts: %v", err)
		}

		cfg = m.GetConfig()
		cfg.GuestDefaults.PoweredOffSeverity = AlertLevelCritical
		m.UpdateConfig(cfg)
		waitForActiveAlertsSaveIdle(t, m)

		restarted := NewManagerWithDataDir(dataDir)
		t.Cleanup(restarted.Stop)
		m.Stop()

		restored := testRequireActiveAlert(t, restarted, stateKey)
		if restored.Level != AlertLevelCritical {
			t.Fatalf("restored powered-off severity = %q, want %q", restored.Level, AlertLevelCritical)
		}
	})
}

func TestGlobalDisableSwitchesDropPendingConfirmationAndIntentRuns(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Now().UTC().Truncate(time.Second)
	m.now = func() time.Time { return now }

	cfg := m.GetConfig()
	cfg.Enabled = true
	m.UpdateConfig(cfg)

	doc := NewAlertIntentPolicyDocument()
	grace := 120
	doc.ResourceTypes["node"] = map[string]AlertIntentRule{
		string(AlertIntentSignalOffline): {GraceSeconds: &grace},
	}
	if err := m.LoadIntentPolicies(doc); err != nil {
		t.Fatalf("LoadIntentPolicies: %v", err)
	}

	// 1) Seed a pending node offline intent + reducer run.
	node := models.Node{ID: "pve1-node-pending", Name: "node-pending", Instance: "pve1", Status: "offline"}
	for range 3 {
		m.CheckNode(node)
	}
	nodeConnStateID := canonicalConnectivityStateID(node.ID)
	m.mu.RLock()
	_, hasNodeIntent := m.intentPending[nodeConnStateID]
	m.mu.RUnlock()
	if !hasNodeIntent {
		t.Fatal("expected pending offline intent for node before disable")
	}

	// 2) Seed a pending Docker host offline confirmation (2 of 3).
	dockerHost := models.DockerHost{ID: "dh-pending", Hostname: "dh-pending", DisplayName: "dh-pending", Status: "offline"}
	dockerHostResourceID := DockerHostResourceID(dockerHost.ID)
	dockerHostConnSpec := canonicalConnectivitySpecID(dockerHostResourceID)
	m.HandleDockerHostOffline(dockerHost)
	m.HandleDockerHostOffline(dockerHost)
	if got := testCoreConfirmations(m, dockerHostResourceID, dockerHostConnSpec); got != 2 {
		t.Fatalf("docker host pending confirmations = %d, want 2", got)
	}

	// 3) Seed an unrelated availability intent that must survive offline disablement.
	availKey := "avail-probe-1::availability"
	m.mu.Lock()
	m.intentPending[availKey] = IntentPendingState{
		TrackingKey:  availKey,
		ResourceID:   "pve1-node-pending",
		ResourceType: "node",
		Signal:       string(AlertIntentSignalAvailability),
	}
	m.mu.Unlock()

	// Disable node and Docker host offline alerts, then re-enable before next poll.
	cfg = m.GetConfig()
	cfg.DisableAllNodesOffline = true
	cfg.DisableAllDockerHostsOffline = true
	m.UpdateConfig(cfg)

	m.mu.RLock()
	_, nodeIntentAfter := m.intentPending[nodeConnStateID]
	_, availIntentAfter := m.intentPending[availKey]
	m.mu.RUnlock()
	if nodeIntentAfter {
		t.Fatal("DisableAllNodesOffline left stale node offline intent pending")
	}
	if !availIntentAfter {
		t.Fatal("DisableAllNodesOffline cleared independent availability intent")
	}
	if testCoreHasIncident(m, dockerHostResourceID, dockerHostConnSpec) {
		t.Fatal("DisableAllDockerHostsOffline left stale docker host offline confirmation pending")
	}

	// Re-enabling and sending one offline poll must not immediately fire from stale count.
	cfg = m.GetConfig()
	cfg.DisableAllDockerHostsOffline = false
	m.UpdateConfig(cfg)
	m.HandleDockerHostOffline(dockerHost)
	if testHasActiveAlert(t, m, canonicalConnectivityStateID(dockerHostResourceID)) {
		t.Fatal("re-enabled docker host offline fired on first poll from stale pre-disable count")
	}
}
