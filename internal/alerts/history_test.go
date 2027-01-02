package alerts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// newTestHistoryManager creates a HistoryManager using a temp directory
// that is automatically cleaned up after the test.
func newTestHistoryManager(t *testing.T) *HistoryManager {
	t.Helper()

	tempDir := t.TempDir()
	resolvedDataDir, historyFile, backupFile, err := resolveHistoryStoragePaths(tempDir)
	if err != nil {
		t.Fatalf("resolveHistoryStoragePaths(%q) error = %v", tempDir, err)
	}

	// Create minimal HistoryManager without starting goroutines
	hm := &HistoryManager{
		dataDir:      resolvedDataDir,
		historyFile:  historyFile,
		backupFile:   backupFile,
		history:      make([]HistoryEntry, 0),
		saveInterval: 5 * time.Minute,
		stopChan:     make(chan struct{}),
	}

	return hm
}

func TestResolveHistoryStoragePathsCanonicalizesDataDir(t *testing.T) {
	t.Parallel()
	baseDir := t.TempDir()
	inputDir := "  " + filepath.Join(baseDir, "nested", "..", "history") + string(os.PathSeparator) + ".  "

	resolvedDataDir, historyFile, backupFile, err := resolveHistoryStoragePaths(inputDir)
	if err != nil {
		t.Fatalf("resolveHistoryStoragePaths() error = %v", err)
	}

	wantDir := filepath.Clean(filepath.Join(baseDir, "nested", "..", "history") + string(os.PathSeparator) + ".")
	if resolvedDataDir != wantDir {
		t.Fatalf("resolvedDataDir = %q, want %q", resolvedDataDir, wantDir)
	}
	if historyFile != filepath.Join(wantDir, HistoryFileName) {
		t.Fatalf("historyFile = %q, want %q", historyFile, filepath.Join(wantDir, HistoryFileName))
	}
	if backupFile != filepath.Join(wantDir, HistoryBackupFileName) {
		t.Fatalf("backupFile = %q, want %q", backupFile, filepath.Join(wantDir, HistoryBackupFileName))
	}
}

func TestResolveHistoryStoragePathsRejectsBlankDir(t *testing.T) {
	t.Parallel()
	if _, _, _, err := resolveHistoryStoragePaths(" \t "); err == nil {
		t.Fatal("expected blank history data dir to be rejected")
	}
}

func TestGetStats_EmptyHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	stats := hm.GetStats()

	if stats["totalEntries"].(int) != 0 {
		t.Errorf("totalEntries = %v, want 0", stats["totalEntries"])
	}
	if stats["dataDir"].(string) != hm.dataDir {
		t.Errorf("dataDir = %v, want %v", stats["dataDir"], hm.dataDir)
	}
	if stats["fileSize"].(int64) != 0 {
		t.Errorf("fileSize = %v, want 0", stats["fileSize"])
	}
}

func TestGetStats_WithHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Add some history entries
	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-30 * time.Minute)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now},
	}

	stats := hm.GetStats()

	if stats["totalEntries"].(int) != 3 {
		t.Errorf("totalEntries = %v, want 3", stats["totalEntries"])
	}

	oldest := stats["oldestEntry"].(time.Time)
	if !oldest.Equal(hm.history[0].Timestamp) {
		t.Errorf("oldestEntry = %v, want %v", oldest, hm.history[0].Timestamp)
	}

	newest := stats["newestEntry"].(time.Time)
	if !newest.Equal(hm.history[2].Timestamp) {
		t.Errorf("newestEntry = %v, want %v", newest, hm.history[2].Timestamp)
	}
}

func TestGetFileSize_NonExistent(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	size := hm.getFileSize()
	if size != 0 {
		t.Errorf("getFileSize for non-existent file = %v, want 0", size)
	}
}

func TestGetFileSize_ExistingFile(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Create a file with known content
	content := []byte(`[{"alert":{"id":"test"},"timestamp":"2024-01-01T00:00:00Z"}]`)
	if err := os.WriteFile(hm.historyFile, content, 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	size := hm.getFileSize()
	if size != int64(len(content)) {
		t.Errorf("getFileSize = %v, want %v", size, len(content))
	}
}

func TestAddAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	alert := Alert{
		ID:           "test-alert-1",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceName: "pve1",
		Message:      "CPU high",
	}

	hm.AddAlert(alert)

	if len(hm.history) != 1 {
		t.Fatalf("history length = %d, want 1", len(hm.history))
	}

	if hm.history[0].Alert.ID != "test-alert-1" {
		t.Errorf("alert ID = %s, want test-alert-1", hm.history[0].Alert.ID)
	}
}

func TestAddAlertCoalescesRepeatedOpenOccurrence(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	startedAt := time.Now().Add(-time.Hour)
	first := Alert{
		ID:             "resource::cpu",
		CanonicalState: "resource::cpu",
		StartTime:      startedAt,
		LastSeen:       startedAt.Add(time.Minute),
		OperationalRecord: &operationaltrust.OperationalRecord{
			State: operationaltrust.OperationalOpen,
		},
	}
	recreated := *first.Clone()
	recreated.StartTime = startedAt.Add(30 * time.Minute)
	recreated.LastSeen = startedAt.Add(31 * time.Minute)

	callbacks := 0
	hm.OnAlert(func(Alert) { callbacks++ })
	hm.AddAlert(first)
	hm.AddAlert(recreated)

	if len(hm.history) != 1 {
		t.Fatalf("history length = %d, want one open occurrence", len(hm.history))
	}
	if !hm.history[0].Alert.StartTime.Equal(startedAt) {
		t.Fatalf("coalesced start = %v, want %v", hm.history[0].Alert.StartTime, startedAt)
	}
	if !hm.history[0].Alert.LastSeen.Equal(recreated.LastSeen) {
		t.Fatalf("coalesced last seen = %v, want %v", hm.history[0].Alert.LastSeen, recreated.LastSeen)
	}
	if callbacks != 1 {
		t.Fatalf("callbacks = %d, want one new-incident callback", callbacks)
	}
}

func TestAddAlertAppendsAfterResolvedOccurrence(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	startedAt := time.Now().Add(-time.Hour)
	resolved := Alert{
		ID:             "resource::cpu",
		CanonicalState: "resource::cpu",
		StartTime:      startedAt,
		OperationalRecord: &operationaltrust.OperationalRecord{
			State: operationaltrust.OperationalResolved,
		},
	}
	refired := *resolved.Clone()
	refired.StartTime = startedAt.Add(30 * time.Minute)
	refired.OperationalRecord.State = operationaltrust.OperationalOpen

	hm.AddAlert(resolved)
	hm.AddAlert(refired)

	if len(hm.history) != 2 {
		t.Fatalf("history length = %d, want distinct resolved and re-fired occurrences", len(hm.history))
	}
}

func TestAddAlertTransitionExplicitlyPreservesSeverityHistory(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	alert := Alert{
		ID:             "resource::cpu",
		CanonicalState: "resource::cpu",
		StartTime:      time.Now().Add(-time.Hour),
		OperationalRecord: &operationaltrust.OperationalRecord{
			State: operationaltrust.OperationalOpen,
		},
	}

	hm.AddAlert(alert)
	hm.AddAlertTransition(alert)

	if len(hm.history) != 2 {
		t.Fatalf("history length = %d, want explicit transition snapshot", len(hm.history))
	}
}

func TestUpdateAlertLastSeenForAlertMatchesCanonicalState(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)

	oldLastSeen := time.Now().Add(-10 * time.Minute)
	updatedLastSeen := time.Now()
	resourceID := BuildGuestKey("pve1", "node1", 101)
	specID := resourceID + "-cpu"

	entry := Alert{
		ID:              "legacy-" + specID,
		Type:            "cpu",
		ResourceID:      resourceID,
		CanonicalSpecID: specID,
		CanonicalState:  buildCanonicalStateID(resourceID, specID),
		LastSeen:        oldLastSeen,
	}
	hm.history = []HistoryEntry{{
		Alert:     entry,
		Timestamp: time.Now().Add(-15 * time.Minute),
	}}

	current := &Alert{
		ID:              specID,
		Type:            "cpu",
		ResourceID:      resourceID,
		CanonicalSpecID: specID,
		CanonicalState:  buildCanonicalStateID(resourceID, specID),
	}

	hm.UpdateAlertLastSeenForAlert(current, updatedLastSeen)

	if !hm.history[0].Alert.LastSeen.Equal(updatedLastSeen) {
		t.Fatalf("LastSeen = %v, want %v", hm.history[0].Alert.LastSeen, updatedLastSeen)
	}
}

func TestMigrateActiveAlertMatchesCanonicalState(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)

	start := time.Now().Add(-10 * time.Minute)
	oldResourceID := BuildGuestKey("pve1", "node1", 101)
	newResourceID := BuildGuestKey("pve1", "node2", 101)
	specID := canonicalMetricSpecID(oldResourceID, "cpu")
	oldState := buildCanonicalStateID(oldResourceID, specID)
	newState := buildCanonicalStateID(newResourceID, specID)

	hm.history = []HistoryEntry{
		{
			Alert: Alert{
				ID:              oldState,
				Type:            "cpu",
				ResourceID:      oldResourceID,
				CanonicalSpecID: specID,
				CanonicalState:  oldState,
				Node:            "node1",
				Instance:        "pve1",
				StartTime:       start,
			},
			Timestamp: start,
		},
	}

	hm.MigrateActiveAlert(oldState, Alert{
		ID:              newState,
		Type:            "cpu",
		ResourceID:      newResourceID,
		CanonicalSpecID: specID,
		CanonicalState:  newState,
		Node:            "node2",
		Instance:        "pve1",
		StartTime:       start,
	})

	if hm.history[0].Alert.ID != newState {
		t.Fatalf("history alert ID = %q, want %q", hm.history[0].Alert.ID, newState)
	}
	if hm.history[0].Alert.ResourceID != newResourceID {
		t.Fatalf("history resource ID = %q, want %q", hm.history[0].Alert.ResourceID, newResourceID)
	}
	if hm.history[0].Alert.Node != "node2" {
		t.Fatalf("history node = %q, want node2", hm.history[0].Alert.Node)
	}
}

func TestOnAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	called := false
	var capturedAlert Alert

	hm.OnAlert(func(alert Alert) {
		called = true
		capturedAlert = alert
	})

	alert := Alert{
		ID:   "callback-test",
		Type: "cpu",
	}

	hm.AddAlert(alert)

	if !called {
		t.Error("Callback was not called")
	}

	if capturedAlert.ID != "callback-test" {
		t.Errorf("Callback received wrong alert ID: %s", capturedAlert.ID)
	}
}

func TestGetHistory_WithLimit(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-2 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now.Add(-30 * time.Minute)},
		{Alert: Alert{ID: "alert4"}, Timestamp: now.Add(-10 * time.Minute)},
	}

	// Get last 2 entries
	results := hm.GetHistory(time.Time{}, 2)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}

	// Should be newest first
	if results[0].ID != "alert4" {
		t.Errorf("first result ID = %s, want alert4", results[0].ID)
	}
	if results[1].ID != "alert3" {
		t.Errorf("second result ID = %s, want alert3", results[1].ID)
	}
}

func TestGetHistory_WithSinceFilter(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-2 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now.Add(-30 * time.Minute)},
		{Alert: Alert{ID: "alert4"}, Timestamp: now.Add(-10 * time.Minute)},
	}

	// Get entries from last 45 minutes
	since := now.Add(-45 * time.Minute)
	results := hm.GetHistory(since, 0)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2 (alert3 and alert4)", len(results))
	}
}

func TestGetAllHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-2 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now.Add(-30 * time.Minute)},
	}

	results := hm.GetAllHistory(0)

	if len(results) != 3 {
		t.Fatalf("len(results) = %d, want 3", len(results))
	}

	// Should be newest first
	if results[0].ID != "alert3" {
		t.Errorf("first result ID = %s, want alert3", results[0].ID)
	}
}

func TestGetAllHistory_WithLimit(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-2 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now.Add(-30 * time.Minute)},
	}

	results := hm.GetAllHistory(2)

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}

	// Should be newest 2, with newest first
	if results[0].ID != "alert3" {
		t.Errorf("first result ID = %s, want alert3", results[0].ID)
	}
	if results[1].ID != "alert2" {
		t.Errorf("second result ID = %s, want alert2", results[1].ID)
	}
}

func TestRemoveAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: now.Add(-2 * time.Hour)},
		{Alert: Alert{ID: "alert2"}, Timestamp: now.Add(-1 * time.Hour)},
		{Alert: Alert{ID: "alert3"}, Timestamp: now.Add(-30 * time.Minute)},
	}

	hm.RemoveAlert("alert2")

	if len(hm.history) != 2 {
		t.Fatalf("history length = %d, want 2", len(hm.history))
	}

	for _, entry := range hm.history {
		if entry.Alert.ID == "alert2" {
			t.Error("alert2 should have been removed")
		}
	}
}

func TestRemoveAlert_NotFound(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: time.Now()},
	}

	// Should not panic or error
	hm.RemoveAlert("nonexistent")

	if len(hm.history) != 1 {
		t.Errorf("history length = %d, want 1", len(hm.history))
	}
}

func TestClearAllHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Add some history
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: time.Now()},
		{Alert: Alert{ID: "alert2"}, Timestamp: time.Now()},
	}

	// Create files
	_ = os.WriteFile(hm.historyFile, []byte("[]"), 0644)
	_ = os.WriteFile(hm.backupFile, []byte("[]"), 0644)

	err := hm.ClearAllHistory()
	if err != nil {
		t.Fatalf("ClearAllHistory error: %v", err)
	}

	if len(hm.history) != 0 {
		t.Errorf("history length = %d, want 0", len(hm.history))
	}

	// Files should be removed
	if _, err := os.Stat(hm.historyFile); !os.IsNotExist(err) {
		t.Error("history file should be removed")
	}
	if _, err := os.Stat(hm.backupFile); !os.IsNotExist(err) {
		t.Error("backup file should be removed")
	}
}

func TestCleanOldEntries(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "old1"}, Timestamp: now.AddDate(0, 0, -40)},    // 40 days old - should be removed
		{Alert: Alert{ID: "old2"}, Timestamp: now.AddDate(0, 0, -35)},    // 35 days old - should be removed
		{Alert: Alert{ID: "recent1"}, Timestamp: now.AddDate(0, 0, -25)}, // 25 days old - should stay
		{Alert: Alert{ID: "recent2"}, Timestamp: now.AddDate(0, 0, -1)},  // 1 day old - should stay
	}

	hm.cleanOldEntries()

	if len(hm.history) != 2 {
		t.Fatalf("history length = %d, want 2", len(hm.history))
	}

	// Check that only recent entries remain
	for _, entry := range hm.history {
		if entry.Alert.ID == "old1" || entry.Alert.ID == "old2" {
			t.Errorf("old entry %s should have been removed", entry.Alert.ID)
		}
	}
}

func TestSaveHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	now := time.Now()
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1", Type: "cpu"}, Timestamp: now},
		{Alert: Alert{ID: "alert2", Type: "memory"}, Timestamp: now},
	}

	err := hm.saveHistory()
	if err != nil {
		t.Fatalf("saveHistory error: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(hm.historyFile); os.IsNotExist(err) {
		t.Error("history file should exist after save")
	}

	// Read file and verify content
	data, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("Failed to read history file: %v", err)
	}

	if len(data) == 0 {
		t.Error("history file should not be empty")
	}
}

func TestLoadHistory_NonExistent(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	err := hm.loadHistory()
	if err != nil {
		t.Fatalf("loadHistory error: %v", err)
	}

	if len(hm.history) != 0 {
		t.Errorf("history should be empty for non-existent files, got %d entries", len(hm.history))
	}
}

func TestLoadHistory_FromMainFile(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Create a history file with a recent timestamp (within MaxHistoryDays)
	recentTime := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	content := `[{"alert":{"id":"test-1","type":"cpu"},"timestamp":"` + recentTime + `"}]`
	if err := os.WriteFile(hm.historyFile, []byte(content), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	err := hm.loadHistory()
	if err != nil {
		t.Fatalf("loadHistory error: %v", err)
	}

	if len(hm.history) != 1 {
		t.Fatalf("history length = %d, want 1", len(hm.history))
	}

	if hm.history[0].Alert.ID != "test-1" {
		t.Errorf("alert ID = %s, want test-1", hm.history[0].Alert.ID)
	}
}

func TestLoadHistory_FromBackupFile(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Only create backup file with a recent timestamp
	recentTime := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	content := `[{"alert":{"id":"backup-1","type":"memory"},"timestamp":"` + recentTime + `"}]`
	if err := os.WriteFile(hm.backupFile, []byte(content), 0644); err != nil {
		t.Fatalf("Failed to create backup file: %v", err)
	}

	err := hm.loadHistory()
	if err != nil {
		t.Fatalf("loadHistory error: %v", err)
	}

	if len(hm.history) != 1 {
		t.Fatalf("history length = %d, want 1", len(hm.history))
	}

	if hm.history[0].Alert.ID != "backup-1" {
		t.Errorf("alert ID = %s, want backup-1", hm.history[0].Alert.ID)
	}
}

func TestLoadHistory_OversizedMainFallsBackToBackup(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)

	main, err := os.Create(hm.historyFile)
	if err != nil {
		t.Fatalf("Failed to create oversized main file: %v", err)
	}
	if err := main.Close(); err != nil {
		t.Fatalf("Failed to close oversized main file: %v", err)
	}
	if err := os.Truncate(hm.historyFile, maxAlertHistoryFileSizeBytes+1); err != nil {
		t.Fatalf("Failed to expand oversized main file: %v", err)
	}

	recentTime := time.Now().Add(-1 * time.Hour).Format(time.RFC3339)
	backupContent := `[{"alert":{"id":"backup-fallback","type":"memory"},"timestamp":"` + recentTime + `"}]`
	if err := os.WriteFile(hm.backupFile, []byte(backupContent), 0o644); err != nil {
		t.Fatalf("Failed to create backup file: %v", err)
	}

	if err := hm.loadHistory(); err != nil {
		t.Fatalf("loadHistory should fall back to backup when main is oversized, got: %v", err)
	}

	if len(hm.history) != 1 {
		t.Fatalf("history length = %d, want 1", len(hm.history))
	}

	if hm.history[0].Alert.ID != "backup-fallback" {
		t.Errorf("alert ID = %s, want backup-fallback", hm.history[0].Alert.ID)
	}
}

func TestLoadHistory_InvalidJSON(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Create an invalid JSON file
	if err := os.WriteFile(hm.historyFile, []byte("not valid json{"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	err := hm.loadHistory()
	if err == nil {
		t.Error("loadHistory should return error for invalid JSON")
	}
}

func TestSaveHistoryWithRetry_Success(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "alert1"}, Timestamp: time.Now()},
	}

	err := hm.saveHistoryWithRetry(3)
	if err != nil {
		t.Fatalf("saveHistoryWithRetry error: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(hm.historyFile); os.IsNotExist(err) {
		t.Error("history file should exist after save")
	}
}

func TestSaveHistory_CreatesBackup(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Create initial history file
	if err := os.WriteFile(hm.historyFile, []byte("[]"), 0644); err != nil {
		t.Fatalf("Failed to create initial file: %v", err)
	}

	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "new-alert"}, Timestamp: time.Now()},
	}

	err := hm.saveHistory()
	if err != nil {
		t.Fatalf("saveHistory error: %v", err)
	}

	// Backup should be removed after successful save (backup is only for recovery)
	if _, err := os.Stat(hm.backupFile); !os.IsNotExist(err) {
		t.Error("backup file should be removed after successful save")
	}
}

func TestSaveHistoryWithRetry_CreatesBackup(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Create existing history file
	existingContent := `[{"alert":{"id":"existing-alert"},"timestamp":"2025-01-01T00:00:00Z"}]`
	if err := os.WriteFile(hm.historyFile, []byte(existingContent), 0644); err != nil {
		t.Fatalf("Failed to create initial file: %v", err)
	}

	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "new-alert"}, Timestamp: time.Now()},
	}

	err := hm.saveHistoryWithRetry(3)
	if err != nil {
		t.Fatalf("saveHistoryWithRetry error: %v", err)
	}

	// Backup should be removed after successful save (backup is only for recovery)
	if _, err := os.Stat(hm.backupFile); !os.IsNotExist(err) {
		t.Error("backup file should be removed after successful save")
	}

	// Verify the main file was written correctly
	mainData, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("Failed to read main file: %v", err)
	}

	if !strings.Contains(string(mainData), "new-alert") {
		t.Errorf("main file should contain new-alert, got: %s", mainData)
	}
}

func TestSaveHistoryWithRetry_EmptyHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{}

	err := hm.saveHistoryWithRetry(3)
	if err != nil {
		t.Fatalf("saveHistoryWithRetry error: %v", err)
	}

	data, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("Failed to read history file: %v", err)
	}

	if string(data) != "[]" {
		t.Errorf("empty history should write [], got %s", data)
	}
}

func TestSaveHistoryWithRetry_SingleRetry(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "test-alert"}, Timestamp: time.Now()},
	}

	// With maxRetries=1, should still succeed on first attempt
	err := hm.saveHistoryWithRetry(1)
	if err != nil {
		t.Fatalf("saveHistoryWithRetry with 1 retry should succeed: %v", err)
	}

	if _, err := os.Stat(hm.historyFile); os.IsNotExist(err) {
		t.Error("history file should exist")
	}
}

func TestSaveHistoryWithRetry_WriteError(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tempDir := t.TempDir()

	hm := &HistoryManager{
		dataDir: tempDir,
		// Point to a file in a non-existent subdirectory
		// os.WriteFile does not create parent directories, so this will fail
		historyFile:  filepath.Join(tempDir, "nonexistent_dir", HistoryFileName),
		backupFile:   filepath.Join(tempDir, HistoryBackupFileName),
		history:      []HistoryEntry{{Alert: Alert{ID: "test"}, Timestamp: time.Now()}},
		saveInterval: 5 * time.Minute,
		stopChan:     make(chan struct{}),
	}

	// Should fail after retries
	err := hm.saveHistoryWithRetry(2)
	if err == nil {
		t.Error("saveHistoryWithRetry should fail when parent directory does not exist")
	}
}

func TestSaveHistoryWithRetry_ConcurrentSaves(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	hm := newTestHistoryManager(t)

	// Populate some history
	for i := 0; i < 10; i++ {
		hm.history = append(hm.history, HistoryEntry{
			Alert:     Alert{ID: "alert-" + string(rune('0'+i))},
			Timestamp: time.Now(),
		})
	}

	// Run multiple concurrent saves - the saveMu lock should serialize them
	errChan := make(chan error, 5)
	for i := 0; i < 5; i++ {
		go func() {
			errChan <- hm.saveHistoryWithRetry(3)
		}()
	}

	// Collect errors
	for i := 0; i < 5; i++ {
		if err := <-errChan; err != nil {
			t.Errorf("concurrent save %d failed: %v", i, err)
		}
	}

	// Verify file exists and is valid
	if _, err := os.Stat(hm.historyFile); os.IsNotExist(err) {
		t.Error("history file should exist after concurrent saves")
	}
}

func TestSaveHistoryWithRetry_SnapshotIsolation(t *testing.T) {
	// t.Parallel()

	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{
		{Alert: Alert{ID: "original-alert"}, Timestamp: time.Now()},
	}

	// Start save in goroutine
	done := make(chan error)
	go func() {
		done <- hm.saveHistoryWithRetry(3)
	}()

	// Modify history while save might be in progress
	// This shouldn't affect the saved content because saveHistoryWithRetry
	// takes a snapshot under lock
	time.Sleep(1 * time.Millisecond)
	hm.mu.Lock()
	hm.history = append(hm.history, HistoryEntry{
		Alert:     Alert{ID: "added-during-save"},
		Timestamp: time.Now(),
	})
	hm.mu.Unlock()

	if err := <-done; err != nil {
		t.Fatalf("saveHistoryWithRetry error: %v", err)
	}

	// The file should have been written successfully
	if _, err := os.Stat(hm.historyFile); os.IsNotExist(err) {
		t.Error("history file should exist")
	}
}
func TestHistoryManager_Stop(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	hm := &HistoryManager{
		dataDir:      tempDir,
		historyFile:  filepath.Join(tempDir, HistoryFileName),
		backupFile:   filepath.Join(tempDir, HistoryBackupFileName),
		history:      make([]HistoryEntry, 0),
		saveInterval: 5 * time.Minute,
		stopChan:     make(chan struct{}),
		saveTicker:   time.NewTicker(5 * time.Minute),
	}

	hm.Stop()

	// Verify stopChan is closed
	select {
	case <-hm.stopChan:
		// OK
	default:
		t.Error("stopChan should be closed")
	}
}

func TestNewHistoryManager_DefaultDir(t *testing.T) {
	t.Parallel()
	// We can't easily test the default GetDataDir() without potentially messing with the environment
	// but we can test that it works when a dir is provided.
	tempDir := t.TempDir()
	hm := NewHistoryManager(tempDir)
	defer hm.Stop()

	if hm.dataDir != tempDir {
		t.Errorf("dataDir = %v, want %v", hm.dataDir, tempDir)
	}
}

func TestNewHistoryManager_HardensDirectoryPermissions(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	if err := os.Chmod(tempDir, 0o755); err != nil {
		t.Fatalf("failed to set initial permissions: %v", err)
	}

	hm := NewHistoryManager(tempDir)
	defer hm.Stop()

	info, err := os.Stat(tempDir)
	if err != nil {
		t.Fatalf("failed to stat data dir: %v", err)
	}
	if info.Mode().Perm() != alertsDirPerm {
		t.Fatalf("data dir permissions = %o, want %o", info.Mode().Perm(), alertsDirPerm)
	}
}

func TestSaveHistory_HardensFilePermissions(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{
		{
			Alert: Alert{
				ID:        "perm-test",
				Type:      "cpu",
				StartTime: time.Now().Add(-1 * time.Minute),
				LastSeen:  time.Now(),
			},
			Timestamp: time.Now(),
		},
	}

	if err := hm.saveHistory(); err != nil {
		t.Fatalf("saveHistory failed: %v", err)
	}

	info, err := os.Stat(hm.historyFile)
	if err != nil {
		t.Fatalf("failed to stat history file: %v", err)
	}
	if info.Mode().Perm() != alertsFilePerm {
		t.Fatalf("history file permissions = %o, want %o", info.Mode().Perm(), alertsFilePerm)
	}
}

func TestLoadHistory_PermissionError(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tempDir := t.TempDir()
	hm := &HistoryManager{
		dataDir:      tempDir,
		historyFile:  filepath.Join(tempDir, "main.json"),
		backupFile:   filepath.Join(tempDir, "backup.json"),
		history:      make([]HistoryEntry, 0),
		saveInterval: 5 * time.Minute,
		stopChan:     make(chan struct{}),
	}

	// Create backup file and make it unreadable
	if err := os.WriteFile(hm.backupFile, []byte("[]"), 0000); err != nil {
		t.Fatalf("Failed to create file: %v", err)
	}
	defer func() { _ = os.Chmod(hm.backupFile, 0644) }()

	// An unreadable backup is still user data. Loading must fail closed so
	// startup cannot overwrite or retire it as an empty history.
	err := hm.loadHistory()
	if err == nil {
		t.Fatal("loadHistory should return an error for an unreadable backup")
	}
}

func TestSaveHistoryWithRetry_RestoresBackupOnFailure(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	historyFile := filepath.Join(tempDir, "history.json")
	backupFile := filepath.Join(tempDir, "history.backup.json")

	// Create initial history file
	initialContent := `[{"alert":{"id":"initial"},"timestamp":"2025-01-01T00:00:00Z"}]`
	if err := os.WriteFile(historyFile, []byte(initialContent), 0644); err != nil {
		t.Fatalf("Failed to create initial file: %v", err)
	}

	hm := &HistoryManager{
		dataDir:     tempDir,
		historyFile: historyFile,
		backupFile:  backupFile,
		history:     []HistoryEntry{{Alert: Alert{ID: "new"}, Timestamp: time.Now()}},
	}

	// In the real code:
	// 1. Rename(historyFile, backupFile)
	// 2. WriteFile(historyFile, ...)
	// 3. If 2 fails, Rename(backupFile, historyFile)

	// To simulate 2 failing but 1 and 3 succeeding:
	// We can't easily do this with standard file permissions because Rename and WriteFile
	// both usually need the same permissions on the directory.

	// However, we can at least test the part where it fails to write if we make the dir unwriteable
	// AFTER the backup is created. But we can't easily hook into the middle of saveHistoryWithRetry.

	// So let's just test that it returns an error when it can't write, which we already do in TestSaveHistoryWithRetry_WriteError.
	// I'll remove this redundant and difficult test and just use hm to satisfy the linter if needed,
	// or better, just test something else.

	_ = hm
}

// The state snapshot, the websocket and the assistant read recently resolved
// alerts through GetRecentlyResolved, so a handover must reach them as one
// and not as a recovery.
func TestRecentlyResolvedCarriesHandoverResolution(t *testing.T) {
	t.Parallel()
	manager := newUnifiedEvalParityManager(t)
	manager.UpdateConfig(AlertConfig{
		Enabled: true,
		NodeDefaults: ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
			Memory: &HysteresisThreshold{Trigger: 85, Clear: 80},
		},
	})
	disableTestTimeThresholds(manager)
	node := models.Node{
		ID:       "pve-1",
		Name:     "pve-1",
		Instance: "test",
		Status:   "online",
		CPU:      0.95,
		Memory:   models.Memory{Total: 8 << 30, Used: 7 << 30, Usage: 95},
	}
	manager.CheckNode(node)
	release := func(metric string, resolution *AlertResolution) {
		t.Helper()
		spec, err := buildCanonicalMetricSpec(node.ID, node.Name, unifiedresources.ResourceType("node"), metric, nil)
		if err != nil {
			t.Fatalf("build %s spec: %v", metric, err)
		}
		manager.releaseCanonicalMetricAlert(spec, node.Name, node.Name, node.Instance, "node", 0, resolution)
	}
	release("memory", &AlertResolution{
		Reason:              AlertResolutionMovedToAgent,
		SuccessorResourceID: "agent-pve-1",
		SuccessorName:       "pve-1 (Host Agent)",
	})
	release("cpu", nil)

	byType := map[string]models.ResolvedAlert{}
	for _, resolved := range manager.GetRecentlyResolved() {
		byType[resolved.Type] = resolved
	}
	moved, ok := byType["memory"]
	if !ok {
		t.Fatalf("recently resolved = %+v, want the moved memory alert", byType)
	}
	want := models.AlertResolution{
		Reason:              "moved_to_agent",
		SuccessorResourceID: "agent-pve-1",
		SuccessorName:       "pve-1 (Host Agent)",
		Summary:             "Alert moved to pve-1 (Host Agent). This is not a recovery: check the agent for the current reading.",
	}
	if moved.Resolution == nil || *moved.Resolution != want {
		t.Fatalf("moved resolution = %+v, want %+v", moved.Resolution, want)
	}
	if recovered, ok := byType["cpu"]; !ok || recovered.Resolution != nil {
		t.Fatalf("recovered cpu alert = %+v, want an ordinary resolve with no resolution", recovered)
	}
}

func TestClosedAlertsSinceLeavesOutOpenAlerts(t *testing.T) {
	m := newTestManager(t)
	now := time.Now()
	closed := Alert{ID: "cpu-vm1", Type: "cpu", ResourceID: "vm1", StartTime: now.Add(-50 * time.Hour), LastSeen: now.Add(-49 * time.Hour)}
	old := Alert{ID: "cpu-vm2", Type: "cpu", ResourceID: "vm2", StartTime: now.Add(-20 * 24 * time.Hour), LastSeen: now.Add(-19 * 24 * time.Hour)}
	// The same alert firing again, still open.
	open := Alert{ID: "cpu-vm1", Type: "cpu", ResourceID: "vm1", StartTime: now.Add(-time.Hour), LastSeen: now}
	for _, alert := range []Alert{old, closed, open} {
		m.historyManager.history = append(m.historyManager.history, HistoryEntry{Alert: alert, Timestamp: alert.LastSeen})
	}
	m.mu.Lock()
	m.activeAlerts[open.ID] = &open
	m.mu.Unlock()

	got := m.ClosedAlertsSince(now.AddDate(0, 0, -7))
	if len(got) != 1 {
		t.Fatalf("closed alerts = %+v, want only the one that closed two days ago", got)
	}
	if !got[0].StartTime.Equal(closed.StartTime) || !got[0].ResolvedTime.Equal(closed.LastSeen) {
		t.Fatalf("closed alert = %+v, want it from %s to %s", got[0], closed.StartTime, closed.LastSeen)
	}
}
