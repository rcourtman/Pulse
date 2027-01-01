// Package eventlog is the append-only alert event log: every alert lifecycle
// transition and distinct notification-decision episode — including
// suppressions, with the mechanism that held them — is recorded as one
// immutable event. Re-evaluating an unchanged suppression or deferral does not
// create another episode. It exists so
// "why didn't I get notified?" is answerable from durable data instead of
// being reconstructed from logs (docs/ALERT_ENGINE_EVOLUTION.md, Phase 0).
//
// Every accepted event is journalled independently of events.db before the
// SQLite write. Storage failures never stop alert evaluation; unsettled events
// and explicit gaps remain visible until recovered or acknowledged.
package eventlog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	"github.com/rs/zerolog/log"
	_ "modernc.org/sqlite"
)

// Event types recorded by the alert manager.
const (
	// TypeFired marks a new occurrence activating; TypeRefired marks a
	// reactivation that resumed a recently resolved occurrence. Both come
	// from the reducer core's explicit activation events, so persisted
	// restores are never misreported as firings.
	TypeFired    = "fired"
	TypeRefired  = "refired"
	TypeResolved = "resolved"
	// TypeActiveMoved preserves an occurrence across an explicit identity re-key.
	TypeActiveMoved = "active_moved"
	// TypeActiveRetired records housekeeping/reset removal, never detector recovery.
	TypeActiveRetired          = "active_retired"
	TypeAcknowledged           = "acknowledged"
	TypeUnacknowledged         = "unacknowledged"
	TypeSnoozed                = "snoozed"
	TypeUnsnoozed              = "unsnoozed"
	TypeEscalated              = "escalated"
	TypeFlappingDetected       = "flapping_detected"
	TypeNotificationDispatched = "notification_dispatched"
	TypeNotificationDeferred   = "notification_deferred"
	TypeNotificationSuppressed = "notification_suppressed"
	// TypeHistoryImported carries one legacy JSON-history entry migrated
	// into the log when the log becomes the history authority. Its
	// snapshot is the entry's final state.
	TypeHistoryImported = "history_imported"
	// TypeHistoryCleared is the user's clear-history action. The log stays
	// append-only; the history projection ignores lifecycle events that
	// precede the newest tombstone.
	TypeHistoryCleared = "history_cleared"
)

// Event is one immutable alert event.
type Event struct {
	ID              int64 `json:"id"`
	journalID       string
	journalSequence int64
	OccurredAt      time.Time         `json:"occurredAt"`
	Type            string            `json:"type"`
	AlertID         string            `json:"alertId"`
	ResourceID      string            `json:"resourceId,omitempty"`
	ResourceName    string            `json:"resourceName,omitempty"`
	AlertType       string            `json:"alertType,omitempty"`
	Level           string            `json:"level,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	Message         string            `json:"message,omitempty"`
	Details         map[string]string `json:"details,omitempty"`
	// Snapshot is the full alert state at the moment of the event, recorded
	// for lifecycle transitions (fired, refired, resolved, acknowledged,
	// unacknowledged, snoozed, unsnoozed) so alert history can be projected
	// from the log alone.
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
}

// Filter narrows a Query. Zero values mean "no constraint".
type Filter struct {
	AlertID string
	Types   []string
	Since   time.Time
	Until   time.Time
	Limit   int
	// AfterID restricts matches to events with a strictly greater durable id.
	// It is the projection-watermark cursor: replay consumers pass the highest
	// id they have fully applied so a walk visits only the un-projected tail
	// instead of the whole log.
	AfterID int64
	// JournalID and AfterJournalSequence replay facts admitted after a recovery checkpoint.
	JournalID            string
	AfterJournalSequence int64
	// ThroughID fixes an inclusive replay boundary while new events arrive.
	ThroughID int64
}

const (
	defaultQueryLimit = 200
	maxQueryLimit     = 1000
	appendBufferSize  = 1024
	// defaultRetention keeps events long enough to explain a past incident
	// without growing without bound.
	defaultRetention = 90 * 24 * time.Hour
	pruneInterval    = time.Hour
	eventLogFileName = "events.db"
	// maxRetainedSnapshotBytes bounds the total lifecycle-snapshot payload the
	// log keeps. Retention bounds how long an event lives; a single flapping
	// alert can still write hundreds of megabytes of full state snapshots
	// inside that window and fill the host disk. When the stored payload
	// exceeds this cap the sources storing the most give up their oldest
	// events first, removed exactly as age pruning removes them, so the
	// history projection rebuilds from what remains.
	maxRetainedSnapshotBytes = 256 << 20
)

// Store is the SQLite-backed event log. A nil *Store is valid: Append and
// Close are no-ops and Query returns no events.
type Store struct {
	targetReady bool
	db          *sql.DB
	readDB      *sql.DB
	dbPath      string
	wake        chan struct{}
	journalMu   sync.Mutex
	applyMu     sync.Mutex
	journal     *recoveryJournal
	closed      bool
	stop        chan struct{}
	wg          sync.WaitGroup
	closeOnce   sync.Once
	operations  sync.WaitGroup
	dropped     atomic.Int64
	appended    atomic.Int64
	written     atomic.Int64
	failed      atomic.Int64
	retention   time.Duration
	episodeMu   sync.Mutex
	episodes    map[string]string
}

const (
	busyTimeout = 30 * time.Second
	// unavailableBusyTimeout applies after the first wait for a locked database
	// timed out. Startup makes several more attempts, one after the other.
	unavailableBusyTimeout = time.Second
)

func busyTimeoutPragma(wait time.Duration) string {
	return fmt.Sprintf("busy_timeout(%d)", wait.Milliseconds())
}

func sqliteDSN(path string) string {
	return sqliteDSNWithWait(path, busyTimeout)
}

func sqliteDSNWithWait(path string, wait time.Duration) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + url.Values{
		"_pragma": []string{
			busyTimeoutPragma(wait),
			"journal_mode(WAL)",
			// Lifecycle transactions are restart authority, not disposable
			// telemetry. FULL keeps committed events and their active-state
			// projection durable across host power loss as well as process exit.
			"synchronous(FULL)",
			pdb.PageCachePragma,
		},
	}.Encode()
}

// Open creates or opens the event log inside dir (the manager's alerts data
// directory). The directory must already exist.
func Open(dir string) (*Store, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil, fmt.Errorf("event log directory is required")
	}
	if info, err := os.Stat(trimmed); err != nil {
		return nil, fmt.Errorf("event log directory: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("event log directory %q is not a directory", trimmed)
	}
	dbPath := trimmed + string(os.PathSeparator) + eventLogFileName
	return openDSN(dbPath, sqliteDSN(dbPath))
}

// OpenInMemory creates a non-persistent store with identical behavior, for
// tests and as a fallback owner when on-disk bootstrap fails.
func OpenInMemory() (*Store, error) {
	return openDSN(":memory:", sqliteDSN("file::memory:?mode=memory"))
}

// openWriter serializes durable transactions on their own connection. Disk-backed
// WAL readers use a separate, read-only pool so history cannot occupy the only
// connection while an alert transition holds the manager's state lock.
func openWriter(dsn string) (*sql.DB, error) {
	db, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return nil, fmt.Errorf("open alert event log: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

func openDSN(dbPath, dsn string) (*Store, error) {
	db, err := openWriter(dsn)
	if err != nil {
		return nil, err
	}

	s := &Store{
		db:        db,
		readDB:    db,
		dbPath:    dbPath,
		wake:      make(chan struct{}, 1),
		stop:      make(chan struct{}),
		retention: defaultRetention,
		episodes:  make(map[string]string),
	}
	schemaErr := s.initSchema()
	s.targetReady = schemaErr == nil
	readerWait := busyTimeout
	if schemaErr != nil {
		log.Error().Err(schemaErr).Msg("alert event database unavailable; retaining independent journal owner")
	}
	if schemaErr != nil && dbPath != ":memory:" {
		// Every attempt opens a new connection, and opening one already waits for
		// the lock, so the shorter wait has to be in the connection string.
		readerWait = unavailableBusyTimeout
		db.Close()
		shortWaitDSN := strings.Replace(dsn, url.QueryEscape(busyTimeoutPragma(busyTimeout)), url.QueryEscape(busyTimeoutPragma(unavailableBusyTimeout)), 1)
		if db, err = openWriter(shortWaitDSN); err != nil {
			return nil, err
		}
		s.db, s.readDB = db, db
	}
	if dbPath != ":memory:" {
		reader, err := pdb.OpenSQLite(sqliteDSNWithWait(dbPath, readerWait) + "&mode=ro&_pragma=query_only(1)")
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("open alert event reader: %w", err)
		}
		reader.SetMaxOpenConns(2)
		reader.SetMaxIdleConns(2)
		// Keep the read pool even while target bootstrap is unavailable. Its lazy
		// connection can recover without replacing a pool under active readers.
		s.readDB = reader
	}

	if err := s.openJournal(filepath.Dir(dbPath)); err != nil {
		if s.readDB != db {
			s.readDB.Close()
		}
		db.Close()
		return nil, fmt.Errorf("open event history recovery journal: %w", err)
	}
	// Recover before consumers bootstrap their projections. A database write
	// failure leaves the journal installed and visible, never discards it.
	if err := s.recoverThrough(0); err != nil {
		s.recordWriteFailure(err)
	}
	s.wg.Add(1)
	go s.writeLoop()

	log.Info().Str("dbPath", dbPath).Msg("alert event log initialized")
	return s, nil
}

// restoreBusyTimeout returns the single writing connection to the normal wait
// once a database that was unavailable at startup works.
func (s *Store) restoreBusyTimeout() {
	if _, err := s.db.Exec("PRAGMA " + busyTimeoutPragma(busyTimeout)); err != nil {
		log.Debug().Err(err).Msg("alert event log lock wait not changed")
	}
}

func (s *Store) initSchema() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS alert_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			occurred_at TEXT NOT NULL,
			event_type TEXT NOT NULL,
			alert_id TEXT NOT NULL,
			resource_id TEXT NOT NULL DEFAULT '',
			resource_name TEXT NOT NULL DEFAULT '',
			alert_type TEXT NOT NULL DEFAULT '',
			level TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			message TEXT NOT NULL DEFAULT '',
			details TEXT NOT NULL DEFAULT '',
			snapshot TEXT NOT NULL DEFAULT '',
 journal_id TEXT NOT NULL DEFAULT '',
 journal_sequence INTEGER NOT NULL DEFAULT 0
		);
		CREATE INDEX IF NOT EXISTS idx_alert_events_alert ON alert_events(alert_id, occurred_at);
		CREATE INDEX IF NOT EXISTS idx_alert_events_time ON alert_events(occurred_at);
		CREATE INDEX IF NOT EXISTS idx_alert_events_type ON alert_events(event_type, occurred_at);
		CREATE TABLE IF NOT EXISTS alert_active_state (
			alert_id TEXT PRIMARY KEY,
			occurrence_started_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			snapshot TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS alert_store_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
	`)
	if err != nil {
		return err
	}
	if err := s.ensureSnapshotColumn(); err != nil {
		return err
	}
	if err := s.ensureJournalColumns(); err != nil {
		return err
	}
	return s.ensureActiveCheckpointProtocol()
}

// ensureSnapshotColumn upgrades a pre-snapshot database in place. ALTER TABLE
// ADD COLUMN on SQLite is metadata-only, so the upgrade is cheap and existing
// rows read back with an empty snapshot.
func (s *Store) ensureSnapshotColumn() error {
	rows, err := s.db.Query(`PRAGMA table_info(alert_events)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == "snapshot" {
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE alert_events ADD COLUMN snapshot TEXT NOT NULL DEFAULT ''`)
	return err
}

// Append retains one diagnostic event independently of SQLite, then wakes the
// background committer. Admission performs bounded journal I/O; it never waits
// for the SQLite writer. Unchanged decision episodes are coalesced. Capacity or
// I/O refusal records a gap rather than claiming successful retention.
func (s *Store) Append(event Event) {
	if msg, err := s.AppendDiagnostic(event); err != nil {
		log.Error().Err(err).Msg(msg)
	}
}

// AppendDiagnostic retains one diagnostic event independently of SQLite, then
// wakes the background committer. On admission or journal failure it records
// the dropped/gap state, releases store locks and operation tracking, and
// returns the diagnostic message and error so callers holding their own locks
// can write the log after unlocking.
func (s *Store) AppendDiagnostic(event Event) (string, error) {
	if s == nil {
		return "", nil
	}
	if err := s.beginOperation(1, true); err != nil {
		s.dropped.Add(1)
		return "closed event log rejected diagnostic event", err
	}
	defer s.operations.Done()
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	s.episodeMu.Lock()
	signature := ""
	if event.AlertID != "" && coalescesUnchangedDeliveryEpisode(event.Type) {
		signature = deliveryEpisodeSignature(event)
		if s.episodes[event.AlertID] == signature {
			s.episodeMu.Unlock()
			return "", nil
		}
	}
	if _, err := s.journalEvents([]Event{event}, true); err != nil {
		s.dropped.Add(1)
		s.episodeMu.Unlock()
		return "alert event not retained; history gap recorded", err
	}
	if signature != "" {
		s.episodes[event.AlertID] = signature
	} else {
		delete(s.episodes, event.AlertID)
	}
	s.appended.Add(1)
	s.signalWriter()
	s.episodeMu.Unlock()
	return "", nil
}

// AppendDurable journals and commits one lifecycle fact. An error means the
// SQLite commit is unsettled (the journal can still retain it for recovery),
// or admission itself failed and is reported as a persistent gap.
func (s *Store) AppendDurable(event Event) error {
	if s == nil {
		return fmt.Errorf("event log is not enabled")
	}
	if err := s.beginOperation(1, true); err != nil {
		return err
	}
	defer s.operations.Done()
	s.episodeMu.Lock()
	delete(s.episodes, event.AlertID)
	seq, err := s.journalEvents([]Event{event}, false)
	s.episodeMu.Unlock()
	if err != nil {
		return err
	}
	if err := s.recoverThrough(seq); err != nil {
		s.recordWriteFailure(err)
		return err
	}
	return nil
}

// ImportEvents uses the same ordered recovery boundary as lifecycle writes.
// Legacy history's own immutable identity also deduplicates caller retries.
func (s *Store) ImportEvents(events []Event) error {
	if s == nil {
		return fmt.Errorf("event log is not enabled")
	}
	if len(events) == 0 {
		return nil
	}
	if err := s.beginOperation(len(events), false); err != nil {
		return err
	}
	defer s.operations.Done()
	for start := 0; start < len(events); {
		end := min(start+128, len(events))
		var seq int64
		for {
			var err error
			seq, err = s.journalEvents(events[start:end], false, true)
			if err == nil {
				break
			}
			if errors.Is(err, errJournalCapacity) && end-start > 1 {
				end = start + (end-start)/2
				continue
			}
			return err // the caller retains the migration source until full success
		}
		if err := s.recoverThrough(seq); err != nil {
			s.recordWriteFailure(err)
			return err
		}
		start = end
	}
	return nil
}

func (s *Store) signalWriter() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Dropped counts diagnostic admissions refused by the bounded journal in this
// process. Durable gap metadata, rather than this counter, defines completeness.
func (s *Store) Dropped() int64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

func (s *Store) writeLoop() {
	defer s.wg.Done()
	retry := time.NewTicker(time.Second)
	defer retry.Stop()
	prune := time.NewTicker(pruneInterval)
	defer prune.Stop()
	s.pruneOld()
	for {
		select {
		case <-s.wake:
		case <-retry.C:
		case <-prune.C:
			s.pruneOld()
			continue
		case <-s.stop:
			if err := s.recoverThrough(0); err != nil {
				s.recordWriteFailure(err)
			}
			return
		}
		if err := s.recoverThrough(0); err != nil {
			s.recordWriteFailure(err)
		}
	}
}

func (s *Store) recordWriteFailure(err error) {
	if s == nil || err == nil {
		return
	}
	s.failed.Add(1)
}

func (s *Store) insertJournalBatch(batch []Event, cursor string) error {
	if cursor != "" {
		split := strings.LastIndex(cursor, ":")
		if split < 0 {
			return fmt.Errorf("invalid journal cursor")
		}
		sequence, err := strconv.ParseInt(cursor[split+1:], 10, 64)
		if err != nil {
			return err
		}
		for i := range batch {
			if batch[i].journalID == "" {
				batch[i].journalID = cursor[:split]
				batch[i].journalSequence = sequence
			}
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO alert_events
			(occurred_at, event_type, alert_id, resource_id, resource_name, alert_type, level, reason, message, details, snapshot, journal_id, journal_sequence)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	decisionStmt, err := tx.Prepare(`
		INSERT INTO alert_events
			(occurred_at, event_type, alert_id, resource_id, resource_name, alert_type, level, reason, message, details, snapshot, journal_id, journal_sequence)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE NOT EXISTS (
			SELECT 1 FROM alert_events AS latest
			WHERE latest.id = (
				SELECT candidate.id FROM alert_events AS candidate
				WHERE candidate.alert_id = ?
				ORDER BY candidate.occurred_at DESC, candidate.id DESC
				LIMIT 1
			)
			AND latest.event_type = ?
			AND latest.resource_id = ?
			AND latest.resource_name = ?
			AND latest.alert_type = ?
			AND latest.level = ?
			AND latest.reason = ?
			AND latest.message = ?
			AND latest.details = ?
			AND latest.snapshot = ?
		)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer decisionStmt.Close()
	var importStmt *sql.Stmt
	for _, event := range batch {
		if event.Type != TypeHistoryImported {
			continue
		}
		importStmt, err = tx.Prepare(`
			INSERT INTO alert_events
				(occurred_at, event_type, alert_id, resource_id, resource_name, alert_type, level, reason, message, details, snapshot, journal_id, journal_sequence)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			WHERE NOT EXISTS (
				SELECT 1 FROM alert_events
				WHERE event_type = ? AND alert_id = ? AND occurred_at = ? AND snapshot = ?
			)
		`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		defer importStmt.Close()
		break
	}
	for _, event := range batch {
		details := ""
		if len(event.Details) > 0 {
			encoded, err := json.Marshal(event.Details)
			if err == nil {
				details = string(encoded)
			}
		}
		occurredAt := event.OccurredAt.UTC().Format(time.RFC3339Nano)
		snapshot := string(event.Snapshot)
		args := []any{
			occurredAt,
			event.Type,
			event.AlertID,
			event.ResourceID,
			event.ResourceName,
			event.AlertType,
			event.Level,
			event.Reason,
			event.Message,
			details,
			snapshot,
			event.journalID,
			event.journalSequence,
		}
		var insertErr error
		if event.Type == TypeHistoryImported {
			_, insertErr = importStmt.Exec(append(args,
				TypeHistoryImported,
				event.AlertID,
				occurredAt,
				snapshot,
			)...)
		} else if event.AlertID != "" && coalescesUnchangedDeliveryEpisode(event.Type) {
			_, insertErr = decisionStmt.Exec(append(args,
				event.AlertID,
				event.Type,
				event.ResourceID,
				event.ResourceName,
				event.AlertType,
				event.Level,
				event.Reason,
				event.Message,
				details,
				snapshot,
			)...)
		} else {
			_, insertErr = stmt.Exec(args...)
		}
		if insertErr != nil {
			_ = tx.Rollback()
			return insertErr
		}
		if err := projectLifecycleActiveState(tx, event); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if cursor != "" {
		if _, err := tx.Exec(`INSERT INTO alert_store_meta(key,value) VALUES ('history_journal_cursor',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, cursor); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func coalescesUnchangedDeliveryEpisode(eventType string) bool {
	return eventType == TypeNotificationSuppressed || eventType == TypeNotificationDeferred
}

type deliveryEpisodeIdentity struct {
	Type         string            `json:"type"`
	ResourceID   string            `json:"resourceId"`
	ResourceName string            `json:"resourceName"`
	AlertType    string            `json:"alertType"`
	Level        string            `json:"level"`
	Reason       string            `json:"reason"`
	Message      string            `json:"message"`
	Details      map[string]string `json:"details"`
	Snapshot     string            `json:"snapshot"`
}

func deliveryEpisodeSignature(event Event) string {
	details := event.Details
	if len(details) == 0 {
		details = nil
	}
	encoded, _ := json.Marshal(deliveryEpisodeIdentity{
		Type:         event.Type,
		ResourceID:   event.ResourceID,
		ResourceName: event.ResourceName,
		AlertType:    event.AlertType,
		Level:        event.Level,
		Reason:       event.Reason,
		Message:      event.Message,
		Details:      details,
		Snapshot:     string(event.Snapshot),
	})
	return string(encoded)
}

func (s *Store) pruneOld() {
	if s.retention > 0 {
		s.pruneEventsBefore(time.Now().Add(-s.retention))
	}
	s.pruneSnapshotVolume(maxRetainedSnapshotBytes)
}

// pruneSnapshotVolume removes events until the total stored snapshot payload is
// within maxBytes. Age retention alone cannot bound disk use: one flapping
// alert can write thousands of full state snapshots inside the retention
// window. The cap is shared between the monitored sources rather than spent
// oldest-first across the whole log: a source decides how large and how
// frequent its own snapshots are, so only the sources storing more than a fair
// share lose events, each its own oldest first. Otherwise one host's reports
// could push every other host's history out of the log. Deleting rows raises
// the retention revision so the history projection rebuilds from the remaining
// log.
func (s *Store) pruneSnapshotVolume(maxBytes int64) {
	if s == nil || maxBytes <= 0 {
		return
	}
	var total int64
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(length(snapshot)), 0) FROM alert_events`).Scan(&total); err != nil {
		log.Error().Err(err).Msg("alert event log volume check failed")
		return
	}
	if total <= maxBytes {
		return
	}
	// Read only ids, resource ids, recorded hostId (when present in the
	// snapshot metadata) and payload lengths, oldest first. Events without a
	// snapshot hold none of the payload and are left to age retention. That
	// keeps the clear-history tombstone for as long as any older event it
	// hides. The cursor must be closed before deleting because the store
	// serializes writes on a single connection.
	rows, err := s.db.Query(`SELECT id, resource_id, COALESCE(CASE WHEN json_valid(snapshot) THEN CAST(json_extract(snapshot, '$.metadata.hostId') AS TEXT) ELSE '' END, ''), length(snapshot) FROM alert_events WHERE snapshot != '' ORDER BY occurred_at ASC, id ASC`)
	if err != nil {
		log.Error().Err(err).Msg("alert event log volume scan failed")
		return
	}
	type storedSnapshot struct{ id, size int64 }
	snapshots := make(map[string][]storedSnapshot)
	stored := make(map[string]int64)
	for rows.Next() {
		var snapshot storedSnapshot
		var resourceID, hostID string
		if scanErr := rows.Scan(&snapshot.id, &resourceID, &hostID, &snapshot.size); scanErr != nil {
			rows.Close()
			log.Error().Err(scanErr).Msg("alert event log volume scan failed")
			return
		}
		source := snapshotVolumeSource(resourceID, hostID)
		snapshots[source] = append(snapshots[source], snapshot)
		stored[source] += snapshot.size
	}
	scanErr := rows.Err()
	rows.Close()
	if scanErr != nil {
		log.Error().Err(scanErr).Msg("alert event log volume scan failed")
		return
	}
	share := snapshotVolumeShare(stored, maxBytes)
	ids := make([]int64, 0)
	for source, kept := range stored {
		for _, snapshot := range snapshots[source] {
			if kept <= share {
				break
			}
			ids = append(ids, snapshot.id)
			kept -= snapshot.size
		}
	}
	if len(ids) == 0 {
		return
	}
	s.deleteEventsByID(ids)
}

// snapshotVolumeSource names the monitored source whose share of the snapshot
// cap an event counts against. When the alert snapshot records a metadata
// hostId, it is preferred over splitting resourceID at the first "/", so a
// Docker agent reporting an ID containing "/" (such as "nas01/x") cannot
// charge its snapshots to another host ("nas01"). Otherwise, the part before
// the first "/" charges a host for all of its containers, services and devices.
func snapshotVolumeSource(resourceID, hostID string) string {
	if trimmedHostID := strings.TrimSpace(hostID); trimmedHostID != "" {
		if prefix, _, ok := strings.Cut(resourceID, ":"); ok && prefix != "" {
			return prefix + ":" + trimmedHostID
		}
		return "host:" + trimmedHostID
	}
	source, _, _ := strings.Cut(resourceID, "/")
	return source
}

// snapshotVolumeShare returns the most snapshot payload one source may keep for
// all of them together to stay within maxBytes. A source storing less than an
// equal split keeps everything, and what it leaves unused is split between the
// sources storing more.
func snapshotVolumeShare(stored map[string]int64, maxBytes int64) int64 {
	sizes := make([]int64, 0, len(stored))
	for _, size := range stored {
		sizes = append(sizes, size)
	}
	slices.Sort(sizes)
	share := maxBytes
	for i, size := range sizes {
		share = maxBytes / int64(len(sizes)-i)
		if size > share {
			break
		}
		maxBytes -= size
	}
	return share
}

func (s *Store) deleteEventsByID(ids []int64) {
	tx, err := s.db.Begin()
	if err != nil {
		log.Error().Err(err).Msg("alert event log volume prune failed")
		return
	}
	defer tx.Rollback()
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		placeholders := make([]string, 0, end-start)
		args := make([]any, 0, end-start)
		for _, id := range ids[start:end] {
			placeholders = append(placeholders, "?")
			args = append(args, id)
		}
		if _, err = tx.Exec("DELETE FROM alert_events WHERE id IN ("+strings.Join(placeholders, ",")+")", args...); err != nil {
			log.Error().Err(err).Msg("alert event log volume prune failed")
			return
		}
	}
	if _, err = tx.Exec(`INSERT INTO alert_store_meta (key, value) VALUES ('retention_revision', '1')
		ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1`); err != nil {
		log.Error().Err(err).Msg("alert event log volume prune failed")
		return
	}
	if err = tx.Commit(); err != nil {
		log.Error().Err(err).Msg("alert event log volume prune failed")
	}
}

func (s *Store) pruneEventsBefore(cutoff time.Time) {
	cutoffValue := cutoff.UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		log.Error().Err(err).Msg("alert event log prune failed")
		return
	}
	defer tx.Rollback()
	result, err := tx.Exec(`DELETE FROM alert_events WHERE occurred_at < ?`, cutoffValue)
	if err == nil {
		var deleted int64
		deleted, err = result.RowsAffected()
		if err == nil && deleted > 0 {
			_, err = tx.Exec(`INSERT INTO alert_store_meta (key, value) VALUES ('retention_revision', '1')
				ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1`)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Error().Err(err).Msg("alert event log prune failed")
	}
}

// ReplayBoundary identifies the durable append tail and any removal of retained
// events. Projections can reuse a fold and read only new IDs. Retention changes
// invalidate that fold, including deletion of older events below its cursor.
type ReplayBoundary struct {
	LastID            int64
	RetentionRevision int64
}

func (s *Store) ReplayBoundary() (ReplayBoundary, error) {
	var boundary ReplayBoundary
	if s == nil {
		return boundary, fmt.Errorf("event log is not enabled")
	}
	err := s.readDB.QueryRow(`SELECT
		COALESCE((SELECT MAX(id) FROM alert_events), 0),
		COALESCE((SELECT CAST(value AS INTEGER) FROM alert_store_meta WHERE key = 'retention_revision'), 0)
	`).Scan(&boundary.LastID, &boundary.RetentionRevision)
	return boundary, err
}

// Settle commits the captured accepted prefix without certifying completeness.
// Reads can use the retained rows while reporting missing facts separately.
func (s *Store) Settle() error {
	if s == nil {
		return nil
	}
	if err := s.beginOperation(0, false); err != nil {
		return err
	}
	defer s.operations.Done()
	s.journalMu.Lock()
	target := s.journal.next
	s.journalMu.Unlock()
	return s.recoverThrough(target)
}

// Flush settles the captured prefix and certifies that no unacknowledged gap
// remains. Reopen and unrelated writes never clear missing-fact evidence.
func (s *Store) Flush() error {
	if s == nil {
		return nil
	}
	if err := s.Settle(); err != nil {
		return err
	}
	return s.gapError()
}

// deliveryEpisodeQuerySource projects legacy poll-frequency duplicates as the
// single decision episode they represent. It compares each diagnostic hold to
// the immediately preceding event for that alert, including events outside the
// caller's filter, so a lifecycle or dispatch transition always opens a new
// episode. New writes are already coalesced in insertJournalBatch; this read projection
// keeps upgraded stores immediately useful without rewriting immutable rows.
const deliveryEpisodeQuerySource = `(
	SELECT current.*
	FROM alert_events AS current
	WHERE NOT (
		current.alert_id <> ''
		AND current.event_type IN ('notification_suppressed', 'notification_deferred')
		AND EXISTS (
			SELECT 1
			FROM alert_events AS previous
			WHERE previous.id = (
				SELECT candidate.id
				FROM alert_events AS candidate
				WHERE candidate.alert_id = current.alert_id
					AND (
						candidate.occurred_at < current.occurred_at
						OR (candidate.occurred_at = current.occurred_at AND candidate.id < current.id)
					)
				ORDER BY candidate.occurred_at DESC, candidate.id DESC
				LIMIT 1
			)
			AND previous.event_type = current.event_type
			AND previous.resource_id = current.resource_id
			AND previous.resource_name = current.resource_name
			AND previous.alert_type = current.alert_type
			AND previous.level = current.level
			AND previous.reason = current.reason
			AND previous.message = current.message
			AND previous.details = current.details
			AND previous.snapshot = current.snapshot
		)
	)
) AS alert_events`

// Query returns matching events, newest first. Repeated unchanged suppression
// and deferral rows written by earlier versions are projected as one episode.
func (s *Store) Query(filter Filter) ([]Event, error) {
	if s == nil {
		return nil, nil
	}

	where, args := eventFilterWhere(filter)

	limit := filter.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}

	query := "SELECT id, occurred_at, event_type, alert_id, resource_id, resource_name, alert_type, level, reason, message, details, snapshot FROM " + deliveryEpisodeQuerySource
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY occurred_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.readDB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query alert event log: %w", err)
	}
	defer rows.Close()

	// Do not use the request-derived limit as an allocation hint. The SQL
	// query is capped above, but keeping the result slice allocation independent
	// of caller input makes that memory-safety boundary explicit and prevents a
	// future query refactor from turning an oversized limit into an eager
	// allocation.
	return scanEventRows(rows, defaultQueryLimit)
}

// WalkOldest visits every matching event oldest first. It uses bounded keyset
// pages so a complete history projection is not truncated by Query's public
// safety cap or retain a reader connection for the full scan.
// A positive filter Limit caps the total visits; zero walks all
// matching rows.
func (s *Store) WalkOldest(filter Filter, visit func(Event) error) error {
	if s == nil {
		return nil
	}
	if visit == nil {
		return fmt.Errorf("event visitor is required")
	}

	visited := 0
	cursorOccurredAt := ""
	var cursorID int64

	for {
		pageLimit := maxQueryLimit
		if filter.Limit > 0 {
			remaining := filter.Limit - visited
			if remaining <= 0 {
				return nil
			}
			if remaining < pageLimit {
				pageLimit = remaining
			}
		}

		query, args := historyPageQuery(filter, cursorOccurredAt, cursorID, pageLimit)

		rows, err := s.readDB.Query(query, args...)
		if err != nil {
			return fmt.Errorf("walk alert event log: %w", err)
		}
		page, scanErr := scanEventRows(rows, pageLimit)
		closeErr := rows.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return fmt.Errorf("close alert event page: %w", closeErr)
		}

		for _, event := range page {
			if err := visit(event); err != nil {
				return err
			}
			visited++
		}
		if len(page) < pageLimit {
			return nil
		}

		last := page[len(page)-1]
		cursorOccurredAt = last.OccurredAt.UTC().Format(time.RFC3339Nano)
		cursorID = last.ID
	}
}

// WalkByID visits every matching event in ascending durable-ID order. It is
// the projection-repair seam. The serialized writer assigns and commits IDs in
// order, so a consumer that persists the highest ID it has applied holds a
// contiguous-prefix cursor. A chronological walk cannot provide that cursor:
// occurred_at need not follow commit order (imported history, clock steps), so
// an interrupted time-ordered pass could record an ID above events it never
// visited and a later pass from that cursor would skip them.
//
// The walk captures the committed high-water ID once, inclusively, and never
// reads beyond it (or beyond a lower filter.ThroughID), so appends committed
// during the walk are left for the next pass instead of extending this one. It
// reads bounded ID-keyset pages, closes each page's reader before visiting its
// events, and stops at the first visitor error, returning it unchanged.
// AlertID, Types, Since, Until, AfterID and ThroughID filter as they do for
// WalkOldest, and a positive Limit caps the total visits. Events carry their
// stored timestamps; WalkOldest remains the chronological history walk.
func (s *Store) WalkByID(filter Filter, visit func(Event) error) error {
	if s == nil {
		return nil
	}
	if visit == nil {
		return fmt.Errorf("event visitor is required")
	}

	var highWater int64
	if err := s.readDB.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM alert_events`).Scan(&highWater); err != nil {
		return fmt.Errorf("read alert event high-water mark: %w", err)
	}
	if filter.ThroughID > 0 && filter.ThroughID < highWater {
		highWater = filter.ThroughID
	}
	cursor := filter.AfterID
	if cursor < 0 {
		cursor = 0
	}

	visited := 0
	for cursor < highWater {
		pageLimit := maxQueryLimit
		if filter.Limit > 0 {
			remaining := filter.Limit - visited
			if remaining <= 0 {
				return nil
			}
			if remaining < pageLimit {
				pageLimit = remaining
			}
		}

		query, args := idPageQuery(filter, cursor, highWater, pageLimit)
		rows, err := s.readDB.Query(query, args...)
		if err != nil {
			return fmt.Errorf("walk alert event log by id: %w", err)
		}
		page, scanErr := scanEventRows(rows, pageLimit, filter.JournalID != "")
		closeErr := rows.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return fmt.Errorf("close alert event id page: %w", closeErr)
		}

		for _, event := range page {
			if err := visit(event); err != nil {
				return err
			}
			visited++
		}
		if len(page) < pageLimit {
			return nil
		}
		cursor = page[len(page)-1].ID
	}
	return nil
}

// idPageQuery reads one bounded page in primary-key order between an
// exclusive cursor and an inclusive high-water ID. NOT INDEXED keeps SQLite on
// the INTEGER PRIMARY KEY range, which is already in ID order, so a page stops
// after pageLimit matches instead of sorting the remaining log.
func idPageQuery(filter Filter, afterID, throughID int64, pageLimit int) (string, []any) {
	bounded := filter
	bounded.AfterID = afterID
	bounded.ThroughID = throughID
	where, args := eventFilterWhere(bounded)
	columns := "id, occurred_at, event_type, alert_id, resource_id, resource_name, alert_type, level, reason, message, details, snapshot"
	if filter.JournalID != "" {
		columns += ", COALESCE(journal_id,''), COALESCE(journal_sequence,0)"
	}
	query := "SELECT " + columns + " FROM alert_events NOT INDEXED"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id ASC LIMIT ?"
	return query, append(args, pageLimit)
}

// historyPageQuery selects bounded IDs before reading wide event payloads.
// ID-bounded history catch-up seeks the primary key before ordering its
// candidates by occurrence time. That ID bound is not a resumable projection
// cursor; WalkByID owns that seam. Alert-specific reads use their chronological
// index. Full-history walks seek by event time between pages.
func historyPageQuery(filter Filter, cursorOccurredAt string, cursorID int64, pageLimit int) (string, []any) {
	where, args := eventFilterWhere(filter)
	if cursorOccurredAt != "" {
		where = append(where, "(occurred_at, id) > (?, ?)")
		args = append(args, cursorOccurredAt, cursorID)
	}
	index := " INDEXED BY idx_alert_events_time"
	if filter.AfterID > 0 {
		index = " NOT INDEXED" // SQLite seeks the INTEGER PRIMARY KEY for id > ?.
	} else if strings.TrimSpace(filter.AlertID) != "" {
		index = " INDEXED BY idx_alert_events_alert"
	}
	query := "WITH page AS MATERIALIZED (SELECT id, occurred_at FROM alert_events" + index
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY occurred_at ASC, id ASC LIMIT ?) SELECT e.id, e.occurred_at, e.event_type, e.alert_id, e.resource_id, e.resource_name, e.alert_type, e.level, e.reason, e.message, e.details, e.snapshot FROM page JOIN alert_events AS e ON e.id = page.id ORDER BY page.occurred_at ASC, page.id ASC"
	return query, append(args, pageLimit)
}

func eventFilterWhere(filter Filter) ([]string, []any) {
	where := make([]string, 0, 4)
	args := make([]any, 0, 6)
	if filter.JournalID != "" {
		where = append(where, "journal_id = ? AND journal_sequence > ?")
		args = append(args, filter.JournalID, filter.AfterJournalSequence)
	}
	if trimmed := strings.TrimSpace(filter.AlertID); trimmed != "" {
		where = append(where, "alert_id = ?")
		args = append(args, trimmed)
	}
	if len(filter.Types) > 0 {
		placeholders := make([]string, 0, len(filter.Types))
		for _, eventType := range filter.Types {
			trimmed := strings.TrimSpace(eventType)
			if trimmed == "" {
				continue
			}
			placeholders = append(placeholders, "?")
			args = append(args, trimmed)
		}
		if len(placeholders) > 0 {
			where = append(where, "event_type IN ("+strings.Join(placeholders, ",")+")")
		}
	}
	if !filter.Since.IsZero() {
		where = append(where, "occurred_at >= ?")
		args = append(args, filter.Since.UTC().Format(time.RFC3339Nano))
	}
	if !filter.Until.IsZero() {
		where = append(where, "occurred_at <= ?")
		args = append(args, filter.Until.UTC().Format(time.RFC3339Nano))
	}
	if filter.AfterID > 0 {
		where = append(where, "id > ?")
		args = append(args, filter.AfterID)
	}
	if filter.ThroughID > 0 {
		where = append(where, "id <= ?")
		args = append(args, filter.ThroughID)
	}
	return where, args
}

func scanEventRows(rows *sql.Rows, capacity int, withOrigin ...bool) ([]Event, error) {
	if capacity < 0 || capacity > maxQueryLimit {
		capacity = maxQueryLimit
	}
	events := make([]Event, 0, capacity)
	for rows.Next() {
		var event Event
		var occurredAt, details, snapshot string
		targets := []any{
			&event.ID,
			&occurredAt,
			&event.Type,
			&event.AlertID,
			&event.ResourceID,
			&event.ResourceName,
			&event.AlertType,
			&event.Level,
			&event.Reason,
			&event.Message,
			&details,
			&snapshot,
		}
		if len(withOrigin) > 0 && withOrigin[0] {
			targets = append(targets, &event.journalID, &event.journalSequence)
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("scan alert event: %w", err)
		}
		if snapshot != "" {
			event.Snapshot = json.RawMessage(snapshot)
		}
		if parsed, err := time.Parse(time.RFC3339Nano, occurredAt); err == nil {
			event.OccurredAt = parsed
		}
		if details != "" {
			decoded := map[string]string{}
			if err := json.Unmarshal([]byte(details), &decoded); err == nil && len(decoded) > 0 {
				event.Details = decoded
			}
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// Close drains buffered events and closes the database.
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.journalMu.Lock()
		s.closed = true
		s.journalMu.Unlock()
		close(s.stop)
		s.wg.Wait()
		s.operations.Wait()
		s.closeJournal()
		if s.readDB != s.db {
			if err := s.readDB.Close(); err != nil {
				log.Error().Err(err).Msg("alert event reader close failed")
			}
		}
		if err := s.db.Close(); err != nil {
			log.Error().Err(err).Msg("alert event log close failed")
		}
	})
}

// ensureJournalColumns upgrades the durable origin used to reconcile active
// recovery checkpoints. Origin is retained with the event through compaction.
func (s *Store) ensureJournalColumns() error {
	rows, err := s.db.Query(`PRAGMA table_info(alert_events)`)
	if err != nil {
		return err
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{{"journal_id", "TEXT NOT NULL DEFAULT ''"}, {"journal_sequence", "INTEGER NOT NULL DEFAULT 0"}} {
		if !columns[column.name] {
			if _, err := s.db.Exec("ALTER TABLE alert_events ADD COLUMN " + column.name + " " + column.definition); err != nil {
				return err
			}
		}
	}
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_alert_events_journal ON alert_events(journal_id,journal_sequence)`)
	return err
}
