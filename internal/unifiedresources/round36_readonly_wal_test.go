package unifiedresources

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRound37_ReadOnlyOpenZeroWriteActiveWALSkippedAndCleanWALImmutable(t *testing.T) {
	baseDir := t.TempDir()
	orgID := "dormant-wal-zero-write"

	writer, err := NewSQLiteResourceStore(baseDir, orgID)
	if err != nil {
		t.Fatalf("open writable store: %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-r37-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request: ActionRequest{
			ResourceID:     "res-r37-1",
			CapabilityName: "pulse.control",
			RequestedBy:    "operator",
		},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("record action audit: %v", err)
	}

	// Isolate TMPDIR to prove zero temp-directory copies are created.
	isolatedTmp := t.TempDir()
	t.Setenv("TMPDIR", isolatedTmp)

	// While an in-process writer is active, NewSQLiteResourceStoreReadOnly borrows
	// that writer safely (full WAL visibility, zero new files, zero TMPDIR writes).
	roActive, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil || roActive == nil {
		_ = writer.Close()
		t.Fatalf("expected in-process active writer borrow to succeed, got store=%v err=%v", roActive, err)
	}
	activeRecs, err := roActive.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if closeErr := roActive.Close(); closeErr != nil {
		_ = writer.Close()
		t.Fatalf("close borrowed read-only store: %v", closeErr)
	}
	if err != nil || len(activeRecs) != 1 || activeRecs[0].ID != "act-r37-1" {
		_ = writer.Close()
		t.Fatalf("expected borrowed reader to see live WAL commit, got recs=%+v err=%v", activeRecs, err)
	}
	if tmpEntries, readErr := os.ReadDir(isolatedTmp); readErr != nil || len(tmpEntries) != 0 {
		_ = writer.Close()
		t.Fatalf("borrowed read-only open must not write into TMPDIR: entries=%v err=%v", tmpEntries, readErr)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	// An external or orphaned non-empty -wal file with no in-process writer must
	// be skipped (os.ErrNotExist) with zero writes anywhere.
	extWAL := resourceDBPath(baseDir, orgID) + "-wal"
	if err := os.WriteFile(extWAL, []byte("external-active-wal"), 0o600); err != nil {
		t.Fatalf("seed external wal: %v", err)
	}
	roExt, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if !errors.Is(err, ErrReadOnlyStoreUnavailable) || errors.Is(err, os.ErrNotExist) {
		if roExt != nil {
			_ = roExt.Close()
		}
		t.Fatalf("expected ErrReadOnlyStoreUnavailable (not os.ErrNotExist) for external active-WAL store, got store=%v err=%v", roExt, err)
	}
	if tmpEntries, readErr := os.ReadDir(isolatedTmp); readErr != nil || len(tmpEntries) != 0 {
		t.Fatalf("external active-WAL skip must not write into TMPDIR: entries=%v err=%v", tmpEntries, readErr)
	}
	if err := os.Remove(extWAL); err != nil {
		t.Fatalf("remove synthetic external wal: %v", err)
	}

	// Once cleanly closed with no -wal, read-only open uses immutable=1, returns
	// the row, and creates zero -wal/-shm sidecars or temp files.
	roStore, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly after clean close: %v", err)
	}
	records, err := roStore.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if err != nil {
		_ = roStore.Close()
		t.Fatalf("GetActionAudits on read-only store: %v", err)
	}
	if err := roStore.Close(); err != nil {
		t.Fatalf("close read-only store: %v", err)
	}
	if len(records) != 1 || records[0].ID != "act-r37-1" {
		t.Fatalf("expected 1 committed action audit row, got %+v", records)
	}

	resDir := filepath.Join(baseDir, "orgs", orgID, "resources")
	entries, err := os.ReadDir(resDir)
	if err != nil {
		t.Fatalf("ReadDir tenant resources: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != resourceDBFileName {
		t.Fatalf("read-only open recreated WAL/SHM sidecars: %v", entries)
	}
	if tmpEntries, readErr := os.ReadDir(isolatedTmp); readErr != nil || len(tmpEntries) != 0 {
		t.Fatalf("clean read-only open wrote into TMPDIR: entries=%v err=%v", tmpEntries, readErr)
	}
}

func TestRound38_ReadOnlyOpenEncodesSpecialPathChars(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dir?mode=rwc#frag")
	orgID := "default"

	writer, err := NewSQLiteResourceStore(baseDir, orgID)
	if err != nil {
		t.Fatalf("open writable store with special path chars: %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-uri-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request: ActionRequest{
			ResourceID:     "res-uri-1",
			CapabilityName: "pulse.control",
			RequestedBy:    "operator",
		},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("record action audit: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	roStore, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly special path: %v", err)
	}
	defer roStore.Close()
	records, err := roStore.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(records) != 1 || records[0].ID != "act-uri-1" {
		t.Fatalf("expected 1 record from special-char path, got %+v", records)
	}
}

func TestRound39_RelativeDataDirWithURISpecialCharsMatchesAcrossOpenAndReadOnly(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	relDir := "rel?mode=rwc#frag"
	writer, err := NewSQLiteResourceStore(relDir, "default")
	if err != nil {
		t.Fatalf("open writable store with relative special path: %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-rel-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request: ActionRequest{
			ResourceID:     "res-rel-1",
			CapabilityName: "pulse.control",
			RequestedBy:    "operator",
		},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("record action audit: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	// Verify DB was created inside workDir/relDir, not at filesystem root.
	expectedDB := filepath.Join(workDir, resourceDBPath(relDir, "default"))
	if _, err := os.Stat(expectedDB); err != nil {
		t.Fatalf("expected DB at %q, stat err=%v", expectedDB, err)
	}

	roStore, err := NewSQLiteResourceStoreReadOnly(relDir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly relative special path: %v", err)
	}
	defer roStore.Close()
	records, err := roStore.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(records) != 1 || records[0].ID != "act-rel-1" {
		t.Fatalf("expected 1 record from relative special-char path, got %+v", records)
	}
}

// Round 40 Medium #4 regression: NewSQLiteResourceStoreReadOnly must coordinate
// per canonical database path across all in-process callers (QueryService,
// internal/ai, internal/ai/chat):
//  1. When an immutable cold reader is open, a concurrent writable open on the
//     same DB path blocks until the cold reader closes.
//  2. When an active in-process writer is already open and commits new rows,
//     NewSQLiteResourceStoreReadOnly borrows that writer cleanly, sees live WAL
//     commits without violating immutable=1, and blocks writer.Close until done.
func TestRound40_ReadOnlyCoordinatesCrossServiceWriterAndBorrowsActiveWriter(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()

	// Seed cleanly closed DB first.
	writer, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatalf("seed NewSQLiteResourceStore: %v", err)
	}
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-seed-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request:   ActionRequest{ResourceID: "res-1", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("RecordActionAudit(seed): %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close seed writer: %v", err)
	}

	// Case 1: Cold read-only handle uses an isolated in-memory deserialized
	// snapshot (never asserting immutable=1 on a live file), so a concurrent
	// writer opening, committing, and checkpointing does not corrupt or mutate
	// the cold snapshot's view.
	roCold, err := NewSQLiteResourceStoreReadOnly(dir, "default")
	if err != nil {
		t.Fatalf("cold NewSQLiteResourceStoreReadOnly: %v", err)
	}
	liveWriter, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		_ = roCold.Close()
		t.Fatalf("independent NewSQLiteResourceStore: %v", err)
	}
	if err := liveWriter.RecordActionAudit(ActionAuditRecord{
		ID:        "act-concurrent-after-snapshot",
		CreatedAt: now.Add(30 * time.Second),
		UpdatedAt: now.Add(30 * time.Second),
		State:     ActionStateCompleted,
		Request:   ActionRequest{ResourceID: "res-conc", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = roCold.Close()
		_ = liveWriter.Close()
		t.Fatalf("RecordActionAudit(concurrent): %v", err)
	}
	coldRecs, err := roCold.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if closeErr := roCold.Close(); closeErr != nil {
		_ = liveWriter.Close()
		t.Fatalf("close cold snapshot: %v", closeErr)
	}
	if err != nil || len(coldRecs) != 1 || coldRecs[0].ID != "act-seed-1" {
		_ = liveWriter.Close()
		t.Fatalf("cold snapshot was not isolated from concurrent writer: recs=%+v err=%v", coldRecs, err)
	}

	// Case 2: While liveWriter is open and commits a second row (WAL active),
	// NewSQLiteResourceStoreReadOnly borrows liveWriter, reads the fresh row,
	// and holds writer.Close until the borrowed reader closes.
	if err := liveWriter.RecordActionAudit(ActionAuditRecord{
		ID:        "act-live-2",
		CreatedAt: now.Add(time.Minute),
		UpdatedAt: now.Add(time.Minute),
		State:     ActionStateCompleted,
		Request:   ActionRequest{ResourceID: "res-2", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = liveWriter.Close()
		t.Fatalf("RecordActionAudit(live): %v", err)
	}

	borrowed, err := NewSQLiteResourceStoreReadOnly(dir, "default")
	if err != nil {
		_ = liveWriter.Close()
		t.Fatalf("borrowed NewSQLiteResourceStoreReadOnly: %v", err)
	}
	records, err := borrowed.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if err != nil {
		_ = borrowed.Close()
		_ = liveWriter.Close()
		t.Fatalf("borrowed GetActionAudits: %v", err)
	}
	if len(records) != 3 {
		_ = borrowed.Close()
		_ = liveWriter.Close()
		t.Fatalf("expected borrowed reader to see seed plus live WAL commits, got %d", len(records))
	}

	closeWriterDone := make(chan error, 1)
	go func() {
		closeWriterDone <- liveWriter.Close()
	}()
	select {
	case cErr := <-closeWriterDone:
		_ = borrowed.Close()
		t.Fatalf("writer.Close returned while borrowed reader was still open (err=%v)", cErr)
	case <-time.After(80 * time.Millisecond):
	}
	if err := borrowed.Close(); err != nil {
		t.Fatalf("close borrowed reader: %v", err)
	}
	select {
	case cErr := <-closeWriterDone:
		if cErr != nil {
			t.Fatalf("writer.Close after borrowed release failed: %v", cErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("writer.Close did not unblock after borrowed reader closed")
	}
}

// Round 41 Medium #2 & Low #1 regression:
//  1. Symlinked and real data directories share the exact same canonical path
//     gate (so an active writer opened on the real path is borrowed when read
//     through a symlink).
//  2. Closing the last handle evicts the entry from sqlitePathGates (zero leak).
func TestRound41_SymlinkPathGateSharingAndEvictionOnClose(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	linkDir := filepath.Join(root, "link")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir realDir: %v", err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	writer, err := NewSQLiteResourceStore(realDir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore(realDir): %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-sym-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request:   ActionRequest{ResourceID: "res-sym", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("RecordActionAudit: %v", err)
	}

	// Opening read-only via the symlink must share the canonical gate and borrow
	// the live writer instead of falling through to a cold disk read.
	roViaLink, err := NewSQLiteResourceStoreReadOnly(linkDir, "default")
	if err != nil {
		_ = writer.Close()
		t.Fatalf("NewSQLiteResourceStoreReadOnly(linkDir): %v", err)
	}
	wrapViaLink, wrapOK := roViaLink.(*readOnlyResourceStore)
	innerViaLink, innerOK := (*SQLiteResourceStore)(nil), false
	if wrapOK {
		innerViaLink, innerOK = wrapViaLink.inner.(*SQLiteResourceStore)
	}
	if !innerOK || innerViaLink.borrowedFrom != writer {
		_ = roViaLink.Close()
		_ = writer.Close()
		t.Fatal("expected symlinked read-only open to borrow live writer via shared canonical gate")
	}
	recs, err := roViaLink.GetActionAudits("", now.AddDate(0, 0, -1), 0)
	if err != nil || len(recs) != 1 || recs[0].ID != "act-sym-1" {
		_ = roViaLink.Close()
		_ = writer.Close()
		t.Fatalf("expected 1 audit row via symlink borrow, got recs=%+v err=%v", recs, err)
	}
	gateKey := writer.pathGate.key
	if err := roViaLink.Close(); err != nil {
		_ = writer.Close()
		t.Fatalf("close roViaLink: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	// Low #1: Once the last handle closes, the path gate must be evicted.
	sqlitePathGatesMu.Lock()
	_, stillPresent := sqlitePathGates[gateKey]
	sqlitePathGatesMu.Unlock()
	if stillPresent {
		t.Fatalf("expected sqlitePathGates entry %q to be evicted after last close", gateKey)
	}
}

// Round 42 Medium #1 & Medium #2 regression:
//  1. When the .db file itself is a symlink to a target in another directory,
//     NewSQLiteResourceStoreReadOnly must inspect the canonical target's -wal
//     and refuse a stale snapshot when the target has active WAL data.
//  2. An oversized regular SQLite file must return ErrReadOnlyStoreTooLarge
//     (distinct from os.ErrNotExist) so telemetry does not treat it as absent.
func TestRound42_DatabaseFileSymlinkChecksTargetWALAndOversizedReturnsTooLarge(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	aliasDir := filepath.Join(root, "alias")

	writer, err := NewSQLiteResourceStore(targetDir, "default")
	if err != nil {
		t.Fatalf("seed target store: %v", err)
	}
	now := time.Now().UTC()
	if err := writer.RecordActionAudit(ActionAuditRecord{
		ID:        "act-dbsym-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateCompleted,
		Request:   ActionRequest{ResourceID: "res-1", CapabilityName: "pulse.control", RequestedBy: "op"},
	}); err != nil {
		_ = writer.Close()
		t.Fatalf("RecordActionAudit: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close target writer: %v", err)
	}

	targetDB := resourceDBPath(targetDir, "default")
	aliasDB := resourceDBPath(aliasDir, "default")
	if err := os.MkdirAll(filepath.Dir(aliasDB), 0o700); err != nil {
		t.Fatalf("mkdir alias resources dir: %v", err)
	}
	if err := os.Symlink(targetDB, aliasDB); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	// Seed a non-empty -wal next to the REAL target DB (not next to aliasDB).
	targetWAL := targetDB + "-wal"
	if err := os.WriteFile(targetWAL, []byte("active-target-wal"), 0o600); err != nil {
		t.Fatalf("seed target wal: %v", err)
	}
	ro, err := NewSQLiteResourceStoreReadOnly(aliasDir, "default")
	if !errors.Is(err, ErrReadOnlyStoreUnavailable) || errors.Is(err, os.ErrNotExist) {
		if ro != nil {
			_ = ro.Close()
		}
		t.Fatalf("expected symlinked DB with active target -wal to return ErrReadOnlyStoreUnavailable (not os.ErrNotExist), got ro=%v err=%v", ro, err)
	}
	_ = os.Remove(targetWAL)

	// Medium #2: oversized regular DB returns ErrReadOnlyStoreTooLarge (not os.ErrNotExist).
	_, _, sizeErr := readRegularSQLiteSnapshotFile(targetDB, 16)
	if !errors.Is(sizeErr, ErrReadOnlyStoreTooLarge) || errors.Is(sizeErr, os.ErrNotExist) {
		t.Fatalf("expected ErrReadOnlyStoreTooLarge (not os.ErrNotExist), got %v", sizeErr)
	}
}

// Round 44 Medium #3 regression: both a zero-byte truncated SQLite database
// file and a directory occupying the database path must return
// ErrReadOnlyStoreUnavailable (NOT os.ErrNotExist) so multi-org telemetry
// fails closed instead of publishing partial totals.
func TestRound44_ZeroByteDBAndDirectoryPathReturnReadOnlyStoreUnavailable(t *testing.T) {
	// 1) Zero-byte DB file.
	dir1 := t.TempDir()
	db1 := resourceDBPath(dir1, "default")
	if err := os.MkdirAll(filepath.Dir(db1), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(db1, nil, 0o600); err != nil {
		t.Fatalf("write empty db: %v", err)
	}
	if ro, err := NewSQLiteResourceStoreReadOnly(dir1, "default"); !errors.Is(err, ErrReadOnlyStoreUnavailable) || errors.Is(err, os.ErrNotExist) {
		if ro != nil {
			_ = ro.Close()
		}
		t.Fatalf("expected ErrReadOnlyStoreUnavailable for 0-byte db, got ro=%v err=%v", ro, err)
	}

	// 2) Directory occupying DB path.
	dir2 := t.TempDir()
	db2 := resourceDBPath(dir2, "default")
	if err := os.MkdirAll(db2, 0o700); err != nil {
		t.Fatalf("mkdir db dir: %v", err)
	}
	if ro, err := NewSQLiteResourceStoreReadOnly(dir2, "default"); !errors.Is(err, ErrReadOnlyStoreUnavailable) || errors.Is(err, os.ErrNotExist) {
		if ro != nil {
			_ = ro.Close()
		}
		t.Fatalf("expected ErrReadOnlyStoreUnavailable for directory at db path, got ro=%v err=%v", ro, err)
	}
}

// Round 45 Medium #5 regression: a SQLite store observed during discovery that
// disappears before snapshot read completes must return ErrReadOnlyStoreUnavailable
// (not os.ErrNotExist), so callers mark the tenant unavailable rather than empty.
func TestRound45_DisappearingSQLiteStoreReturnsUnavailableNotNotExist(t *testing.T) {
	dir := t.TempDir()
	w, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	origHook := testHookBeforeReadOnlySQLiteRead
	testHookBeforeReadOnlySQLiteRead = func(path string) {
		_ = os.Remove(path)
	}
	t.Cleanup(func() { testHookBeforeReadOnlySQLiteRead = origHook })

	ro, err := NewSQLiteResourceStoreReadOnly(dir, "default")
	if ro != nil {
		_ = ro.Close()
	}
	if !errors.Is(err, ErrReadOnlyStoreUnavailable) {
		t.Fatalf("expected ErrReadOnlyStoreUnavailable for disappearing store, got %v", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disappearing store must not match os.ErrNotExist: %v", err)
	}
}

// Round 45 Medium #6 regression: borrowed read-only SQLite handles must not
// expose mutating ResourceStore methods, and even the underlying borrowed
// *SQLiteResourceStore must refuse writes with ErrReadOnlyStore.
func TestRound45_BorrowedReadOnlyStoreRefusesWritesAndHidesWriter(t *testing.T) {
	dir := t.TempDir()
	writer, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	defer func() { _ = writer.Close() }()

	ro, err := NewSQLiteResourceStoreReadOnly(dir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly: %v", err)
	}
	defer func() { _ = ro.Close() }()

	if _, isWritable := any(ro).(ResourceStore); isWritable {
		t.Fatal("ReadOnlyResourceStore handle must not satisfy writable ResourceStore interface")
	}
	wrapper, ok := ro.(*readOnlyResourceStore)
	if !ok {
		t.Fatalf("expected *readOnlyResourceStore wrapper, got %T", ro)
	}
	inner, ok := wrapper.inner.(*SQLiteResourceStore)
	if !ok {
		t.Fatalf("expected inner *SQLiteResourceStore, got %T", wrapper.inner)
	}
	if err := inner.UpsertResourceIdentityPins([]ResourceIdentityPin{{CanonicalID: "c1", ResourceType: "host"}}); !errors.Is(err, ErrReadOnlyStore) {
		t.Fatalf("expected ErrReadOnlyStore on borrowed UpsertResourceIdentityPins, got %v", err)
	}
	if err := inner.RecordActionAudit(ActionAuditRecord{ID: "act-ro-deny", State: ActionStatePending}); !errors.Is(err, ErrReadOnlyStore) {
		t.Fatalf("expected ErrReadOnlyStore on borrowed RecordActionAudit, got %v", err)
	}
}

// Round 46 Medium #4: Borrowed and cold read-only SQLite handles must preserve
// legacy resource_changes schema flags (timestamp/source fallback) so GetRecentChanges
// returns identical rows to the writer on upgraded databases.
func TestRound46_LegacyResourceChangesSchemaPreservedInBorrowedAndColdReadOnlyStores(t *testing.T) {
	baseDir := t.TempDir()
	orgID := "legacy-schema-r46"
	dbPath := resourceDBPath(baseDir, orgID)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// Seed a legacy database with resource_changes having timestamp + source columns
	// (no observed_at or source_type/source_adapter yet).
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacyTS := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	if _, err := rawDB.Exec(`
		CREATE TABLE resource_changes (
			id TEXT PRIMARY KEY,
			canonical_id TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			kind TEXT NOT NULL,
			from_state TEXT,
			to_state TEXT,
			source TEXT,
			confidence TEXT,
			reason TEXT
		);
		INSERT INTO resource_changes (id, canonical_id, timestamp, kind, from_state, to_state, source, reason)
		VALUES ('chg-legacy-1', 'host:node-1', ?, 'status_changed', 'offline', 'online', 'platform_event', 'legacy boot');
	`, legacyTS); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy resource_changes: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	// Open writer (runs migration, leaving legacy timestamp/source columns + NULL observed_at
	// on pre-existing row -> sets fallback flags).
	writer, err := NewSQLiteResourceStore(baseDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	// Clear observed_at and set source_type to default 'pulse_diff' on the
	// legacy row so GetRecentChanges must genuinely exercise BOTH the legacy
	// timestamp fallback and the legacy source->source_type fallback.
	if _, err := writer.db.Exec(`UPDATE resource_changes SET observed_at = NULL, source_type = 'pulse_diff' WHERE id = 'chg-legacy-1'`); err != nil {
		_ = writer.Close()
		t.Fatalf("reset legacy columns: %v", err)
	}
	since := legacyTS.Add(-time.Minute)
	writerChanges, err := writer.GetRecentChanges("", since, 10)
	if err != nil {
		_ = writer.Close()
		t.Fatalf("writer GetRecentChanges: %v", err)
	}
	if len(writerChanges) != 1 || writerChanges[0].ID != "chg-legacy-1" || writerChanges[0].SourceType != ChangeSourceType("platform_event") {
		_ = writer.Close()
		t.Fatalf("expected 1 legacy change from writer, got %+v", writerChanges)
	}

	// Borrowed read-only view while writer is open must match writer identically.
	borrowed, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		_ = writer.Close()
		t.Fatalf("borrowed NewSQLiteResourceStoreReadOnly: %v", err)
	}
	borrowedChanges, err := borrowed.GetRecentChanges("", since, 10)
	_ = borrowed.Close()
	if err != nil {
		_ = writer.Close()
		t.Fatalf("borrowed GetRecentChanges: %v", err)
	}
	if len(borrowedChanges) != 1 || borrowedChanges[0].ID != writerChanges[0].ID || borrowedChanges[0].SourceType != writerChanges[0].SourceType || borrowedChanges[0].SourceAdapter != writerChanges[0].SourceAdapter {
		_ = writer.Close()
		t.Fatalf("borrowed read-only mismatch: writer=%+v borrowed=%+v", writerChanges, borrowedChanges)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("writer.Close: %v", err)
	}

	// Cold read-only snapshot after writer closes must ALSO detect schema flags and match writer.
	cold, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		t.Fatalf("cold NewSQLiteResourceStoreReadOnly: %v", err)
	}
	defer cold.Close()
	coldChanges, err := cold.GetRecentChanges("", since, 10)
	if err != nil {
		t.Fatalf("cold GetRecentChanges: %v", err)
	}
	if len(coldChanges) != 1 || coldChanges[0].ID != writerChanges[0].ID || coldChanges[0].SourceType != writerChanges[0].SourceType || coldChanges[0].SourceAdapter != writerChanges[0].SourceAdapter {
		t.Fatalf("cold read-only mismatch: writer=%+v cold=%+v", writerChanges, coldChanges)
	}
}

// Round 47 Medium #5: Cold read-only snapshot must read a TRULY unmigrated
// legacy resource_changes table directly (without opening a writable store first).
func TestRound47_ColdReadOnlyStoreReadsTrulyUnmigratedLegacyResourceChangesSchema(t *testing.T) {
	baseDir := t.TempDir()
	orgID := "legacy-unmigrated-cold-r47"
	dbPath := resourceDBPath(baseDir, orgID)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacyTS := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)
	// Intentionally minimal legacy schema: NO observed_at, occurred_at, source_type,
	// source_adapter, actor, confidence, related_resources, or metadata_json columns!
	if _, err := rawDB.Exec(`
		CREATE TABLE resource_changes (
			id TEXT PRIMARY KEY,
			canonical_id TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			kind TEXT NOT NULL,
			from_state TEXT,
			to_state TEXT,
			source TEXT,
			reason TEXT
		);
		INSERT INTO resource_changes (id, canonical_id, timestamp, kind, from_state, to_state, source, reason)
		VALUES ('chg-unmigrated-1', 'host:legacy-node', ?, 'status_changed', 'offline', 'online', 'platform_event', 'pre-migration boot');
	`, legacyTS); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed unmigrated legacy schema: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	// Open cold read-only store DIRECTLY without ever opening a writable store!
	cold, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly: %v", err)
	}
	defer cold.Close()

	changes, err := cold.GetRecentChanges("", legacyTS.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("cold GetRecentChanges on unmigrated legacy schema: %v", err)
	}
	if len(changes) != 1 || changes[0].ID != "chg-unmigrated-1" || changes[0].SourceType != ChangeSourceType("platform_event") {
		t.Fatalf("unexpected cold unmigrated legacy changes: %+v", changes)
	}
}

func TestRound48_M6_ColdLegacyUnmigratedNamedResourceAndFilterQueriesSucceed(t *testing.T) {
	baseDir := t.TempDir()
	orgID := "cold-legacy-named-filters"
	dbPath := resourceDBPath(baseDir, orgID)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacyTS := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)
	// Minimal untouched legacy DB: ONLY resource_changes without modern columns,
	// and NO resource_history_aliases, canonical_id_successions, or resource_identities tables!
	if _, err := rawDB.Exec(`
		CREATE TABLE resource_changes (
			id TEXT PRIMARY KEY,
			canonical_id TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			kind TEXT NOT NULL,
			from_state TEXT,
			to_state TEXT,
			source TEXT,
			reason TEXT
		);
		INSERT INTO resource_changes (id, canonical_id, timestamp, kind, from_state, to_state, source, reason)
		VALUES ('chg-r48-m6', 'host:legacy-node', ?, 'status_changed', 'offline', 'online', 'platform_event', 'pre-migration boot');
	`, legacyTS); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	cold, err := NewSQLiteResourceStoreReadOnly(baseDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStoreReadOnly: %v", err)
	}
	defer cold.Close()

	// 1. Named resource lookup (exercises resourceChangeIDSet + expandHistoryAliases + ownedAlertRowsCondition).
	named, err := cold.GetRecentChanges("host:legacy-node", legacyTS.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("cold named GetRecentChanges: %v", err)
	}
	if len(named) != 1 || named[0].ID != "chg-r48-m6" {
		t.Fatalf("unexpected cold named changes: %+v", named)
	}

	// 2. IncludeRelated=true without related_resources column.
	related, err := cold.GetRecentChangesFiltered("host:legacy-node", legacyTS.Add(-time.Minute), 10, ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("cold IncludeRelated GetRecentChangesFiltered: %v", err)
	}
	if len(related) != 1 || related[0].ID != "chg-r48-m6" {
		t.Fatalf("unexpected cold related changes: %+v", related)
	}

	// 3. AlertIdentifiers filter without metadata_json column -> empty result, NO SQL error.
	alerts, err := cold.GetRecentChangesFiltered("host:legacy-node", legacyTS.Add(-time.Minute), 10, ResourceChangeFilters{AlertIdentifiers: []string{"alert-1"}})
	if err != nil {
		t.Fatalf("cold AlertIdentifiers GetRecentChangesFiltered: %v", err)
	}
	if len(alerts) != 0 {
		t.Fatalf("expected 0 alert matches without metadata_json, got %+v", alerts)
	}
}
