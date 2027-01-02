package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	"github.com/rs/zerolog/log"

	_ "modernc.org/sqlite"
)

const (
	privateDirPerm = 0o700

	defaultLimit = recovery.DefaultListPageLimit
	maxLimit     = recovery.MaxListPageLimit

	defaultRetention = 90 * 24 * time.Hour
)

// Store persists recovery points in a per-tenant SQLite database.
// It is intentionally separate from unified resources (which are in-memory).
type Store struct {
	db        *sql.DB
	retention time.Duration

	pruneMu         sync.Mutex
	lastPrune       time.Time
	backupHistoryMu sync.Mutex

	// unsettledSubjects holds, per provider connection, the guests its latest
	// complete collection could not rule in or out as a backup's owner. It mirrors
	// protection_unsettled_subjects, so a restart keeps the answer until the next
	// complete collection replaces it.
	// unsettledMu guards only the map and is never held across a database call,
	// because a posture write reads the map inside its own transaction.
	// unsettledWriteMu serializes writers across the table and the map.
	unsettledMu       sync.RWMutex
	unsettledSubjects map[string]map[string]struct{}
	unsettledWriteMu  sync.Mutex

	// postureRefreshMu is held from reading a batch's evidence to storing its
	// postures, so a refresh never replaces a posture built from newer evidence.
	// It is the innermost store lock apart from unsettledMu.
	postureRefreshMu sync.Mutex
}

type historicalSubjectIdentity struct {
	subjectResourceID string
	subjectRef        *recovery.ExternalRef
	tsMs              int64
}

func cloneExternalRef(ref *recovery.ExternalRef) *recovery.ExternalRef {
	if ref == nil {
		return nil
	}
	cloned := &recovery.ExternalRef{
		Type:      strings.TrimSpace(ref.Type),
		Namespace: strings.TrimSpace(ref.Namespace),
		Name:      strings.TrimSpace(ref.Name),
		UID:       strings.TrimSpace(ref.UID),
		ID:        strings.TrimSpace(ref.ID),
		Class:     strings.TrimSpace(ref.Class),
	}
	if len(ref.Extra) > 0 {
		cloned.Extra = make(map[string]string, len(ref.Extra))
		for k, v := range ref.Extra {
			cloned.Extra[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return cloned
}

func pointLatestMillis(p recovery.RecoveryPoint) int64 {
	if p.CompletedAt != nil {
		return p.CompletedAt.UTC().UnixMilli()
	}
	if p.StartedAt != nil {
		return p.StartedAt.UTC().UnixMilli()
	}
	return 0
}

func isLikelyUnresolvedProxmoxPBSGuestRef(ref *recovery.ExternalRef) bool {
	if ref == nil {
		return true
	}
	if strings.TrimSpace(ref.Class) != "" {
		return false
	}

	id := strings.TrimSpace(ref.ID)
	if id == "" {
		return true
	}
	if strings.Contains(id, ":") {
		return false
	}
	if strings.HasPrefix(id, "vm-") || strings.HasPrefix(id, "system-container-") || strings.HasPrefix(id, "lxc-") {
		return false
	}
	return true
}

func historicalSubjectIdentityFromPoint(p recovery.RecoveryPoint) (string, historicalSubjectIdentity) {
	key := recovery.ProxmoxPBSGuestContinuityKeyForPoint(p)
	if key == "" {
		return "", historicalSubjectIdentity{}
	}
	rid := strings.TrimSpace(p.SubjectResourceID)
	if rid == "" {
		return "", historicalSubjectIdentity{}
	}
	return key, historicalSubjectIdentity{
		subjectResourceID: rid,
		subjectRef:        cloneExternalRef(p.SubjectRef),
		tsMs:              pointLatestMillis(p),
	}
}

func adoptHistoricalProxmoxPBSGuestIdentity(
	p *recovery.RecoveryPoint,
	identities map[string]historicalSubjectIdentity,
	looseIdentities map[string]historicalSubjectIdentity,
) {
	if p == nil || p.SubjectUnsettled || (len(identities) == 0 && len(looseIdentities) == 0) {
		return
	}
	if strings.TrimSpace(string(p.Provider)) != string(recovery.ProviderProxmoxPBS) {
		return
	}

	key := recovery.ProxmoxPBSGuestContinuityKeyForPoint(*p)
	identity, ok := identities[key]
	if !ok {
		idx := recovery.DeriveIndex(*p)
		looseKey := recovery.ProxmoxPBSGuestLooseContinuityKey(
			idx.SubjectLabel,
			idx.ItemType,
			idx.EntityIDLabel,
		)
		identity, ok = looseIdentities[looseKey]
	}
	if !ok || strings.TrimSpace(identity.subjectResourceID) == "" {
		return
	}
	if strings.TrimSpace(p.SubjectResourceID) != "" && !isLikelyUnresolvedProxmoxPBSGuestRef(p.SubjectRef) {
		return
	}

	p.SubjectResourceID = identity.subjectResourceID
	if identity.subjectRef != nil {
		p.SubjectRef = cloneExternalRef(identity.subjectRef)
	}
}

func needsHistoricalProxmoxPBSIdentity(points []recovery.RecoveryPoint) bool {
	for i := range points {
		p := &points[i]
		if p.SubjectUnsettled {
			continue
		}
		if strings.TrimSpace(string(p.Provider)) != string(recovery.ProviderProxmoxPBS) {
			continue
		}
		if strings.TrimSpace(p.SubjectResourceID) == "" || isLikelyUnresolvedProxmoxPBSGuestRef(p.SubjectRef) {
			return true
		}
	}
	return false
}

func (s *Store) loadHistoricalProxmoxPBSGuestIdentities(ctx context.Context) (map[string]historicalSubjectIdentity, map[string]historicalSubjectIdentity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			subject_resource_id,
			subject_ref_json,
			subject_label,
			item_type,
			namespace_label,
			entity_id_label,
			completed_at_ms,
			started_at_ms,
			updated_at_ms
		FROM recovery_points
		WHERE provider = 'proxmox-pbs'
		  AND subject_resource_id IS NOT NULL
		  AND TRIM(subject_resource_id) != ''
	`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	type looseCandidateState struct {
		seen      bool
		ambiguous bool
		identity  historicalSubjectIdentity
	}

	identities := make(map[string]historicalSubjectIdentity)
	looseStates := make(map[string]looseCandidateState)
	for rows.Next() {
		var (
			subjectRID    string
			subjectRefRaw sql.NullString
			subjectLabel  sql.NullString
			itemType      sql.NullString
			namespace     sql.NullString
			entityID      sql.NullString
			completedAtMs sql.NullInt64
			startedAtMs   sql.NullInt64
			updatedAtMs   sql.NullInt64
		)
		if err := rows.Scan(
			&subjectRID,
			&subjectRefRaw,
			&subjectLabel,
			&itemType,
			&namespace,
			&entityID,
			&completedAtMs,
			&startedAtMs,
			&updatedAtMs,
		); err != nil {
			return nil, nil, err
		}

		key := recovery.ProxmoxPBSGuestContinuityKey(
			subjectLabel.String,
			itemType.String,
			namespace.String,
			entityID.String,
		)
		if key == "" {
			continue
		}

		tsMs := updatedAtMs.Int64
		if completedAtMs.Valid && completedAtMs.Int64 > tsMs {
			tsMs = completedAtMs.Int64
		}
		if startedAtMs.Valid && startedAtMs.Int64 > tsMs {
			tsMs = startedAtMs.Int64
		}

		current, exists := identities[key]
		if exists && current.tsMs > tsMs {
			continue
		}

		var subjectRef recovery.ExternalRef
		_ = unmarshalJSON(subjectRefRaw, &subjectRef)
		var refPtr *recovery.ExternalRef
		if strings.TrimSpace(subjectRef.Type) != "" {
			refPtr = cloneExternalRef(&subjectRef)
		}

		rid := strings.TrimSpace(subjectRID)
		entry := historicalSubjectIdentity{
			subjectResourceID: rid,
			subjectRef:        refPtr,
			tsMs:              tsMs,
		}
		identities[key] = entry

		if rid == "" {
			continue
		}
		looseKey := recovery.ProxmoxPBSGuestLooseContinuityKey(
			subjectLabel.String,
			itemType.String,
			entityID.String,
		)
		if looseKey == "" {
			continue
		}
		state := looseStates[looseKey]
		if !state.seen {
			state = looseCandidateState{seen: true, identity: entry}
		} else if !state.ambiguous {
			if state.identity.subjectResourceID != rid {
				state.ambiguous = true
				state.identity = historicalSubjectIdentity{}
			} else if state.identity.tsMs < tsMs {
				state.identity = entry
			}
		}
		looseStates[looseKey] = state
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	looseIdentities := make(map[string]historicalSubjectIdentity, len(looseStates))
	for key, state := range looseStates {
		if state.seen && !state.ambiguous {
			looseIdentities[key] = state.identity
		}
	}

	return identities, looseIdentities, nil
}

func ensureOwnerOnlyDir(dir string) error {
	if err := os.MkdirAll(dir, privateDirPerm); err != nil {
		return err
	}
	return os.Chmod(dir, privateDirPerm)
}

func Open(dbPath string) (*Store, error) {
	dbPath = filepath.Clean(strings.TrimSpace(dbPath))
	if dbPath == "" {
		return nil, fmt.Errorf("recovery db path is required")
	}

	dir := filepath.Dir(dbPath)
	if err := ensureOwnerOnlyDir(dir); err != nil {
		return nil, fmt.Errorf("failed to create recovery db directory: %w", err)
	}
	if err := pdb.RejectUnsafeSQLitePath(dbPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	dsn := dbPath + "?" + url.Values{
		"_pragma": []string{
			// Set the page size before WAL materializes the first page.
			fmt.Sprintf("page_size(%d)", recoveryPageSize),
			"busy_timeout(30000)",
			"synchronous(NORMAL)",
			"foreign_keys(ON)",
			// Fewer dirty pages per poll would delay the next WAL sync.
			// Set the conservative large-page limit on every connection.
			"wal_autocheckpoint(500)",
		},
		// The driver applies _journal_mode after its sorted pragmas.
		"_journal_mode": []string{"WAL"},
	}.Encode()
	db, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open recovery db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	if err := prepareRecoveryPages(db, dbPath); err != nil {
		return nil, errors.Join(fmt.Errorf("prepare recovery pages: %w", err), db.Close())
	}

	store := &Store{db: db, retention: defaultRetention}
	if err := store.initSchema(); err != nil {
		initErr := fmt.Errorf("initialize recovery schema: %w", err)
		if closeErr := db.Close(); closeErr != nil {
			return nil, errors.Join(initErr, fmt.Errorf("close recovery db after init failure: %w", closeErr))
		}
		return nil, initErr
	}
	if err := store.loadUnsettledProtectionSubjects(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("load unsettled protection subjects: %w", err)
	}
	// Best-effort backfill for deployments that wrote points before subject_key existed.
	// This should never block startup; missing backfills only affect rollup completeness.
	_ = store.BackfillKeys(context.Background())
	// Best-effort backfill for deployments that wrote points before index columns existed.
	// This should never block startup; missing backfills only affect filter UX.
	_ = store.BackfillIndex(context.Background())
	// Best-effort backfill for PBS guest rows that predate canonical historical continuity.
	// This should never block startup; missing backfills only affect protected-item accuracy.
	_ = store.BackfillHistoricalProxmoxPBSGuestIdentity(context.Background())
	// Best-effort backfill for provider scopes and the materialized canonical
	// protection posture read model.
	_ = store.BackfillProtectionMetadata(context.Background())
	if err := pdb.SecureSQLiteFiles(dbPath); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to secure recovery db files: %w", err)
	}

	return store, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) ensureInitialized() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("recovery store is not initialized")
	}
	return nil
}

// PurgeStalePVEPBSBackups removes legacy PVE-proxied PBS backup entries.
// It is safe to call repeatedly.
func (s *Store) PurgeStalePVEPBSBackups(ctx context.Context) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT subject_key
		FROM recovery_points
		WHERE id LIKE 'pve-backup:%'
		  AND json_extract(details_json, '$.isPBS') = 1
		  AND subject_key IS NOT NULL AND TRIM(subject_key) != ''
	`)
	if err != nil {
		return err
	}
	affectedSubjectKeys := make(map[string]struct{})
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			return err
		}
		if key = strings.TrimSpace(key); key != "" {
			affectedSubjectKeys[key] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	res, err := s.db.ExecContext(ctx, `
		DELETE FROM recovery_points
		WHERE id LIKE 'pve-backup:%'
		  AND json_extract(details_json, '$.isPBS') = 1
	`)
	if err != nil {
		return err
	}

	deleted, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if deleted > 0 {
		if err := s.RefreshProtectionPostures(
			ctx,
			sortedStringSet(affectedSubjectKeys),
		); err != nil {
			return fmt.Errorf(
				"refresh protection postures after stale PVE/PBS purge: %w",
				err,
			)
		}
		log.Info().
			Int64("deleted", deleted).
			Msg("Purged stale PVE-sourced PBS backup entries - PBS direct is now authoritative")
	}

	return nil
}

// ReconcileInstancePoints removes recovery points of one class (idPrefix) for
// one polled connection (instance) that are absent from the latest complete
// enumeration (keepIDs). Ingest is otherwise upsert-only, so points for
// backups or snapshots deleted at the source lingered until the retention
// prune and kept re-raising age alerts (#1580). Callers must only pass
// enumerations that fully succeeded (or carried forward unpolled entries).
func (s *Store) ReconcileInstancePoints(ctx context.Context, provider, idPrefix, instance string, keepIDs []string) (int64, error) {
	return s.reconcileInstancePoints(ctx, provider, idPrefix, instance, keepIDs, nil)
}

// PVESnapshotGuest is the exact node, native kind and VMID used to list
// snapshots for one guest on a PVE connection.
type PVESnapshotGuest struct {
	Node string
	Kind string
	VMID int
}

// ReconcilePVESnapshotPoints removes absent points only for guests whose
// snapshot inventories were accepted. A guest missing from the monitor's
// current inventory did not supply an empty listing.
func (s *Store) ReconcilePVESnapshotPoints(ctx context.Context, instance string, readGuests map[PVESnapshotGuest]struct{}, keepIDs []string) (int64, error) {
	if len(readGuests) == 0 {
		return 0, nil
	}
	return s.reconcileInstancePoints(ctx, string(recovery.ProviderProxmoxPVE), "pve-snapshot:", instance, keepIDs, readGuests)
}

func (s *Store) reconcileInstancePoints(ctx context.Context, provider, idPrefix, instance string, keepIDs []string, snapshotGuests map[PVESnapshotGuest]struct{}) (int64, error) {
	if err := s.ensureInitialized(); err != nil {
		return 0, err
	}
	provider = strings.TrimSpace(provider)
	idPrefix = strings.TrimSpace(idPrefix)
	instance = strings.TrimSpace(instance)
	if provider == "" || idPrefix == "" || instance == "" {
		return 0, fmt.Errorf("reconcile requires provider, id prefix, and instance")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	keep := make(map[string]struct{}, len(keepIDs))
	for _, id := range keepIDs {
		if id = strings.TrimSpace(id); id != "" {
			keep[id] = struct{}{}
		}
	}

	// PVE points carry the connection in details_json.instance; PBS points in
	// repository_ref_json.namespace. The id prefix keeps the classes apart, so
	// matching either field never crosses providers.
	query := `
		SELECT id, subject_key FROM recovery_points
		WHERE provider = ?
		  AND id LIKE ? || '%'
		  AND (
			json_extract(details_json, '$.instance') = ?
			OR json_extract(repository_ref_json, '$.namespace') = ?
		  )
	`
	args := []any{provider, idPrefix, instance, instance}
	if snapshotGuests != nil {
		// Use the observed identity fields, not names, the guest's current
		// placement or a split of the opaque persisted ID. Legacy rows with
		// unknown origin cannot be claimed by a successful guest listing.
		query = `
			SELECT id, subject_key, json_extract(details_json, '$.node'),
			       json_extract(details_json, '$.type'), json_extract(details_json, '$.vmid')
			FROM recovery_points
			WHERE provider = ?
			  AND id LIKE ? || '%'
			  AND kind = 'snapshot'
			  AND json_extract(details_json, '$.instance') = ?
			  AND json_type(details_json, '$.node') = 'text'
			  AND json_extract(details_json, '$.node') <> ''
			  AND json_extract(details_json, '$.type') IN ('qemu', 'lxc')
			  AND json_type(details_json, '$.vmid') = 'integer'
			  AND json_extract(details_json, '$.vmid') > 0
		`
		args = args[:3]
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var stale []string
	affectedSubjectKeys := make(map[string]struct{})
	for rows.Next() {
		var id string
		var subjectKey sql.NullString
		if snapshotGuests != nil {
			var guest PVESnapshotGuest
			if err := rows.Scan(&id, &subjectKey, &guest.Node, &guest.Kind, &guest.VMID); err != nil {
				return 0, err
			}
			if _, read := snapshotGuests[guest]; !read {
				continue
			}
		} else if err := rows.Scan(&id, &subjectKey); err != nil {
			return 0, err
		}
		if _, ok := keep[id]; !ok {
			stale = append(stale, id)
			if key := strings.TrimSpace(subjectKey.String); key != "" {
				affectedSubjectKeys[key] = struct{}{}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(stale) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	const chunkSize = 200
	var deleted int64
	for start := 0; start < len(stale); start += chunkSize {
		end := start + chunkSize
		if end > len(stale) {
			end = len(stale)
		}
		chunk := stale[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		res, execErr := tx.ExecContext(ctx, "DELETE FROM recovery_points WHERE id IN ("+placeholders+")", args...)
		if execErr != nil {
			err = execErr
			return 0, err
		}
		if n, raErr := res.RowsAffected(); raErr == nil {
			deleted += n
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if err := s.RefreshProtectionPostures(
		ctx,
		sortedStringSet(affectedSubjectKeys),
	); err != nil {
		return deleted, fmt.Errorf(
			"refresh protection postures after recovery point reconciliation: %w",
			err,
		)
	}

	if deleted > 0 {
		log.Info().
			Str("provider", provider).
			Str("idPrefix", idPrefix).
			Str("instance", instance).
			Int64("deleted", deleted).
			Msg("Reconciled recovery points against latest source enumeration")
	}

	return deleted, nil
}

func (s *Store) initSchema() error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if err := s.migrateSchema(context.Background()); err != nil {
		return err
	}
	return s.correctTrueNASSnapshotCollectionTimes()
}

// Active snapshots share subjects with deep backup histories. Separating
// the two in the index keeps updates to those snapshots on nearby pages.
// IS (unlike =) always returns either 0 or 1. Seek both partitions for
// subject queries, including legacy and future kinds, without relying on
// ANALYZE to choose a skip-scan. Keep the expression identical to the DDL.
const (
	backupPartition    = "(kind IS 'backup')"
	allPointPartitions = backupPartition + " IN (0, 1)"
)

func (s *Store) migrateSchema(ctx context.Context) (err error) {
	// Enrollment and backup cleanup can open independent handles to the same
	// database. Reserve the writer before inspecting columns so no other
	// opener can add a column between table_info and ALTER TABLE.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, rollbackErr := conn.ExecContext(context.Background(), "ROLLBACK")
			err = errors.Join(err, rollbackErr)
		}
	}()

	schema := backupHistorySchema + `
		CREATE TABLE IF NOT EXISTS recovery_points (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			kind TEXT NOT NULL,
			mode TEXT NOT NULL,
			outcome TEXT NOT NULL,
			started_at_ms INTEGER,
			completed_at_ms INTEGER,
			size_bytes INTEGER,
			verified INTEGER,
			encrypted INTEGER,
			immutable INTEGER,
			provider_scope TEXT,
			evidence_id TEXT,
			evidence_json TEXT,
			subject_key TEXT,
			repository_key TEXT,
			subject_resource_id TEXT,
			repository_resource_id TEXT,
			subject_ref_json TEXT,
			repository_ref_json TEXT,
			details_json TEXT,
			subject_label TEXT,
			subject_type TEXT,
			item_type TEXT,
			is_workload INTEGER,
			cluster_label TEXT,
			node_host_label TEXT,
			namespace_label TEXT,
			entity_id_label TEXT,
			repository_label TEXT,
			details_summary TEXT,
			created_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_completed
		ON recovery_points(completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_provider_completed
		ON recovery_points(provider, completed_at_ms);

		CREATE TABLE IF NOT EXISTS protection_provider_observations (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			source TEXT NOT NULL,
			scope TEXT NOT NULL,
			job_state TEXT NOT NULL,
			history_completeness TEXT NOT NULL,
			permissions TEXT NOT NULL,
			verification_expected INTEGER NOT NULL DEFAULT 0,
			observed_at_ms INTEGER NOT NULL,
			ingested_at_ms INTEGER NOT NULL,
			evidence_json TEXT NOT NULL,
			unread_scopes_json TEXT,
			created_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_protection_provider_observations_scope
		ON protection_provider_observations(provider, scope, observed_at_ms DESC);

		CREATE TABLE IF NOT EXISTS protection_postures (
			subject_key TEXT PRIMARY KEY,
			subject_resource_id TEXT NOT NULL UNIQUE,
			state TEXT NOT NULL,
			posture_json TEXT NOT NULL,
			evaluated_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS idx_protection_postures_state
		ON protection_postures(state, evaluated_at_ms DESC, subject_resource_id);

		CREATE TABLE IF NOT EXISTS protection_unsettled_subjects (
			scope TEXT NOT NULL,
			subject_resource_id TEXT NOT NULL,
			updated_at_ms INTEGER NOT NULL,
			PRIMARY KEY (scope, subject_resource_id)
		);
	`
	if _, err := conn.ExecContext(ctx, schema); err != nil {
		return err
	}

	// Migration: subject_key/repository_key were added after initial rollout.
	if err := ensureColumn(ctx, conn, "recovery_points", "subject_key", "TEXT"); err != nil {
		return err
	}
	if err := ensureColumn(ctx, conn, "recovery_points", "repository_key", "TEXT"); err != nil {
		return err
	}
	if err := ensureColumn(ctx, conn, "recovery_points", "provider_scope", "TEXT"); err != nil {
		return err
	}
	if err := ensureColumn(ctx, conn, "recovery_points", "evidence_id", "TEXT"); err != nil {
		return err
	}
	if err := ensureColumn(ctx, conn, "recovery_points", "evidence_json", "TEXT"); err != nil {
		return err
	}
	if err := ensureColumn(ctx, conn, "protection_provider_observations", "unread_scopes_json", "TEXT"); err != nil {
		return err
	}

	// Migration: normalized index columns for efficient filtering/searching and consistent UI display.
	for _, col := range []struct {
		name string
		typ  string
	}{
		{"subject_label", "TEXT"},
		{"subject_type", "TEXT"},
		{"item_type", "TEXT"},
		{"is_workload", "INTEGER"},
		{"cluster_label", "TEXT"},
		{"node_host_label", "TEXT"},
		{"namespace_label", "TEXT"},
		{"entity_id_label", "TEXT"},
		{"repository_label", "TEXT"},
		{"details_summary", "TEXT"},
	} {
		if err := ensureColumn(ctx, conn, "recovery_points", col.name, col.typ); err != nil {
			return err
		}
	}

	// Indexes on migrated columns — must run AFTER ensureColumn so pre-existing
	// databases that lack these columns don't crash with "no such column".
	postMigrationIndexes := `
		CREATE INDEX IF NOT EXISTS idx_recovery_points_subject_by_kind
		ON recovery_points(` + backupPartition + `, subject_resource_id, completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_subject_key_by_kind
		ON recovery_points(` + backupPartition + `, subject_key, completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_item_type_completed
		ON recovery_points(item_type, completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_cluster_completed
		ON recovery_points(cluster_label, completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_node_completed
		ON recovery_points(node_host_label, completed_at_ms);

		CREATE INDEX IF NOT EXISTS idx_recovery_points_namespace_completed
		ON recovery_points(namespace_label, completed_at_ms);

		-- Observation refresh lists distinct subjects by provider and scope.
		-- Neither it nor replication cleanup filters that lookup by time.
		CREATE INDEX IF NOT EXISTS idx_recovery_points_scope_subject
		ON recovery_points(provider, provider_scope, ` + backupPartition + `, subject_key);

		DROP INDEX IF EXISTS idx_recovery_points_subject_completed;
		DROP INDEX IF EXISTS idx_recovery_points_subject_key_completed;
		DROP INDEX IF EXISTS idx_recovery_points_subject_provider_scope;
		DROP INDEX IF EXISTS idx_recovery_points_provider_scope;
	`
	if _, err := conn.ExecContext(ctx, postMigrationIndexes); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	committed = err == nil
	return err
}

func ensureColumn(ctx context.Context, conn *sql.Conn, table string, column string, typeSQL string) error {
	table = strings.TrimSpace(table)
	column = strings.TrimSpace(column)
	typeSQL = strings.TrimSpace(typeSQL)
	if table == "" || column == "" || typeSQL == "" {
		return fmt.Errorf("invalid column migration: table=%q column=%q type=%q", table, column, typeSQL)
	}

	rows, err := conn.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			dfltValue  sql.NullString
			isPKColumn int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &isPKColumn); err != nil {
			return err
		}
		if strings.EqualFold(strings.TrimSpace(name), column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	_, err = conn.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+column+" "+typeSQL)
	return err
}

// BackfillKeys populates subject_key and repository_key for rows that predate those columns.
// It is safe to call multiple times.
func (s *Store) BackfillKeys(ctx context.Context) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	const maxBackfillRows = 5000

	if err := s.backfillSubjectKeys(ctx, maxBackfillRows); err != nil {
		return err
	}

	_, _ = s.db.ExecContext(ctx, `
		UPDATE recovery_points
		SET repository_key = 'res:' || repository_resource_id
		WHERE (repository_key IS NULL OR repository_key = '')
		  AND repository_resource_id IS NOT NULL
		  AND TRIM(repository_resource_id) != ''
	`)

	// External repository refs require JSON decode + hashing in Go. Keep it bounded.

	backfillExternal := func(selectSQL string, targetCol string, keyFn func(provider recovery.Provider, rid string, ref *recovery.ExternalRef) string) error {
		rows, err := s.db.QueryContext(ctx, selectSQL)
		if err != nil {
			return err
		}
		defer rows.Close()

		type row struct {
			id       string
			provider string
			rid      string
			refRaw   sql.NullString
		}

		items := make([]row, 0, 256)
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.provider, &r.rid, &r.refRaw); err != nil {
				return err
			}
			items = append(items, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		stmt, err := tx.PrepareContext(ctx, "UPDATE recovery_points SET "+targetCol+" = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, item := range items {
			var ref recovery.ExternalRef
			_ = unmarshalJSON(item.refRaw, &ref) // best-effort
			var refPtr *recovery.ExternalRef
			if strings.TrimSpace(ref.Type) != "" {
				refPtr = &ref
			}

			key := keyFn(recovery.Provider(strings.TrimSpace(item.provider)), strings.TrimSpace(item.rid), refPtr)
			if strings.TrimSpace(key) == "" {
				continue
			}
			if _, err := stmt.ExecContext(ctx, key, item.id); err != nil {
				return err
			}
		}

		if err := tx.Commit(); err != nil {
			return err
		}
		return nil
	}

	_ = backfillExternal(
		`
			SELECT id, provider, repository_resource_id, repository_ref_json
			FROM recovery_points
			WHERE (repository_key IS NULL OR repository_key = '')
			LIMIT `+fmt.Sprint(maxBackfillRows)+`
		`,
		"repository_key",
		func(provider recovery.Provider, rid string, ref *recovery.ExternalRef) string {
			return recovery.RepositoryKey(provider, rid, ref)
		},
	)

	return nil
}

// subjectKeyDerivation is stored as the database's user_version once every row
// has been through backfillSubjectKeys. Raise it when subject keys or canonical
// resource IDs are derived differently, so that the next start goes through the
// whole history again.
const subjectKeyDerivation = 1

// backfillSubjectKeys re-derives subject keys page by page, in ID order, over every
// row whose key can be out of date. Current rows cannot be told from outdated ones in
// SQL, so a bound on the whole pass would select the same rows on every start and
// leave the rest under retired keys. A guest split across a retired and a current key
// has two buckets for one resource, and protection posture refuses the second.
//
// Reading a long history takes seconds, so once a pass has reached the end the
// database remembers it, and later starts check one page only.
func (s *Store) backfillSubjectKeys(ctx context.Context, pageSize int) error {
	var derivation int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&derivation); err != nil {
		return err
	}
	complete := derivation >= subjectKeyDerivation

	afterID := ""
	found := false
	for {
		lastID, count, err := s.backfillSubjectKeyPage(ctx, afterID, pageSize)
		if err != nil {
			return err
		}
		found = found || count > 0
		if count < pageSize || complete {
			break
		}
		afterID = lastID
	}
	if !complete {
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", subjectKeyDerivation)); err != nil {
			return err
		}
	}
	if !found {
		return nil
	}

	// Subject re-keys can strand materialized posture rows under keys no
	// point references anymore; sweep them so retired-era subjects do not
	// linger as ghost protected items.
	_, _ = s.db.ExecContext(ctx, `
		DELETE FROM protection_postures
		WHERE subject_key NOT IN (
			SELECT DISTINCT subject_key FROM recovery_points
			WHERE subject_key IS NOT NULL AND TRIM(subject_key) != ''
		)
	`)
	return nil
}

func (s *Store) backfillSubjectKeyPage(ctx context.Context, afterID string, pageSize int) (string, int, error) {
	// Subject keys own rollup truth, so proxmox guest rows need canonical Go-side normalization
	// even when a subject key already exists in the DB. Kubernetes and TrueNAS rows are re-keyed
	// too: keys written before the provider scope joined the external key merge same-named
	// subjects of different clusters or connections into one rollup.
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, provider, subject_key, subject_resource_id, subject_ref_json, provider_scope, details_json
		FROM recovery_points
		WHERE id > ? AND (
			subject_key IS NULL OR subject_key = '' OR
			provider IN ('proxmox-pve', 'proxmox-pbs', 'kubernetes', 'truenas')
		)
		ORDER BY id
		LIMIT ?
	`, afterID, pageSize)
	if err != nil {
		return "", 0, err
	}
	defer rows.Close()

	type subjectRow struct {
		id            string
		provider      string
		subjectKey    sql.NullString
		rid           string
		refRaw        sql.NullString
		providerScope sql.NullString
		detailsRaw    sql.NullString
	}

	subjectItems := make([]subjectRow, 0, 256)
	for rows.Next() {
		var item subjectRow
		if err := rows.Scan(&item.id, &item.provider, &item.subjectKey, &item.rid, &item.refRaw, &item.providerScope, &item.detailsRaw); err != nil {
			return "", 0, err
		}
		subjectItems = append(subjectItems, item)
	}
	if err := rows.Err(); err != nil {
		return "", 0, err
	}

	if len(subjectItems) == 0 {
		return "", 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, "UPDATE recovery_points SET subject_key = ? WHERE id = ?")
	if err != nil {
		return "", 0, err
	}
	defer stmt.Close()

	ridStmt, err := tx.PrepareContext(ctx, "UPDATE recovery_points SET subject_resource_id = ? WHERE id = ?")
	if err != nil {
		return "", 0, err
	}
	defer ridStmt.Close()

	for _, item := range subjectItems {
		var ref recovery.ExternalRef
		_ = unmarshalJSON(item.refRaw, &ref) // best-effort
		var refPtr *recovery.ExternalRef
		if strings.TrimSpace(ref.Type) != "" {
			refPtr = &ref
		}

		provider := recovery.Provider(strings.TrimSpace(item.provider))
		rid := strings.TrimSpace(item.rid)

		// Converge historical guest rows onto the node-independent
		// canonical derivation (#1669) so pre-migration history keeps
		// joining the live resource.
		if canonicalRID := recovery.CanonicalSubjectResourceID(provider, rid, refPtr); canonicalRID != "" && canonicalRID != rid {
			if _, err := ridStmt.ExecContext(ctx, canonicalRID, item.id); err != nil {
				return "", 0, err
			}
			rid = canonicalRID
		}

		point := recovery.RecoveryPoint{
			Provider:          provider,
			SubjectResourceID: rid,
			SubjectRef:        refPtr,
			ProviderScope:     strings.TrimSpace(item.providerScope.String),
		}
		if point.ProviderScope == "" {
			// Rows that predate provider_scope still name their cluster or
			// connection in the details.
			_ = unmarshalJSON(item.detailsRaw, &point.Details) // best-effort
		}

		key := recovery.SubjectKeyForPoint(point)
		if strings.TrimSpace(key) == "" || strings.TrimSpace(item.subjectKey.String) == key {
			continue
		}
		if _, err := stmt.ExecContext(ctx, key, item.id); err != nil {
			return "", 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return "", 0, err
	}

	return subjectItems[len(subjectItems)-1].id, len(subjectItems), nil
}

func boolPtrToDB(v *bool) any {
	if v == nil {
		return nil
	}
	if *v {
		return 1
	}
	return 0
}

func dbToBoolPtr(v sql.NullInt64) *bool {
	if !v.Valid {
		return nil
	}
	b := v.Int64 != 0
	return &b
}

func timePtrToMillis(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().UnixMilli()
}

func millisToTimePtr(v sql.NullInt64) *time.Time {
	if !v.Valid || v.Int64 <= 0 {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	if y := t.Year(); y < 0 || y > 9999 {
		return nil
	}
	return &t
}

func marshalJSON(v any) (sql.NullString, error) {
	if v == nil {
		return sql.NullString{}, nil
	}
	switch typed := v.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return sql.NullString{}, nil
		}
		return sql.NullString{String: typed, Valid: true}, nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return sql.NullString{}, err
		}
		if len(b) == 0 {
			return sql.NullString{}, nil
		}
		return sql.NullString{String: string(b), Valid: true}, nil
	}
}

func unmarshalJSON[T any](raw sql.NullString, target *T) error {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw.String), target)
}

func decodeRecoveryJSONField[T any](rowID string, field string, raw sql.NullString, target *T) bool {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return false
	}
	if err := json.Unmarshal([]byte(raw.String), target); err != nil {
		log.Warn().
			Err(err).
			Str("row_id", strings.TrimSpace(rowID)).
			Str("field", strings.TrimSpace(field)).
			Msg("Ignoring malformed recovery JSON field")
		var zero T
		*target = zero
		return false
	}
	return true
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}

func normalizePage(page int) int {
	if page <= 0 {
		return 1
	}
	// Keep the row offset of a huge caller-supplied page from overflowing.
	return min(page, math.MaxInt/recovery.MaxListPageLimit)
}

func (s *Store) existingSubjectKeysByPointID(
	ctx context.Context,
	points []recovery.RecoveryPoint,
) (map[string]string, error) {
	const chunkSize = 200

	ids := make([]string, 0, len(points))
	seen := make(map[string]struct{}, len(points))
	for _, point := range points {
		id := strings.TrimSpace(point.ID)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	out := make(map[string]string, len(ids))
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.QueryContext(
			ctx,
			"SELECT id, subject_key FROM recovery_points WHERE id IN ("+placeholders+")",
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var subjectKey sql.NullString
			if err := rows.Scan(&id, &subjectKey); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if key := strings.TrimSpace(subjectKey.String); key != "" {
				out[strings.TrimSpace(id)] = key
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpsertPoints inserts or updates recovery points by ID.
func (s *Store) UpsertPoints(ctx context.Context, points []recovery.RecoveryPoint) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if len(points) == 0 {
		return nil
	}

	s.maybePrune(ctx)

	var (
		proxmoxPBSIdentities      map[string]historicalSubjectIdentity
		proxmoxPBSLooseIdentities map[string]historicalSubjectIdentity
		err                       error
	)
	if needsHistoricalProxmoxPBSIdentity(points) {
		proxmoxPBSIdentities, proxmoxPBSLooseIdentities, err = s.loadHistoricalProxmoxPBSGuestIdentities(ctx)
		if err != nil {
			return err
		}
	}

	existingSubjectKeys, err := s.existingSubjectKeysByPointID(ctx, points)
	if err != nil {
		return err
	}

	nowMs := time.Now().UTC().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Always release the transaction on an early return, including errors
	// scoped inside the point loop. Rollback after Commit is harmless.
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO recovery_points (
				id, provider, kind, mode, outcome,
				started_at_ms, completed_at_ms, size_bytes,
				verified, encrypted, immutable,
				provider_scope, evidence_id, evidence_json,
				subject_key, repository_key,
				subject_resource_id, repository_resource_id,
				subject_ref_json, repository_ref_json, details_json,
				subject_label, subject_type, item_type, is_workload,
				cluster_label, node_host_label, namespace_label, entity_id_label,
				repository_label, details_summary,
				created_at_ms, updated_at_ms
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				provider=excluded.provider,
				kind=excluded.kind,
				mode=excluded.mode,
				outcome=excluded.outcome,
				started_at_ms=excluded.started_at_ms,
				completed_at_ms=excluded.completed_at_ms,
				size_bytes=excluded.size_bytes,
				verified=excluded.verified,
				encrypted=excluded.encrypted,
				immutable=excluded.immutable,
				provider_scope=excluded.provider_scope,
				evidence_id=excluded.evidence_id,
				evidence_json=excluded.evidence_json,
				subject_key=excluded.subject_key,
				repository_key=excluded.repository_key,
				subject_resource_id=excluded.subject_resource_id,
				repository_resource_id=excluded.repository_resource_id,
				subject_ref_json=excluded.subject_ref_json,
				repository_ref_json=excluded.repository_ref_json,
				details_json=excluded.details_json,
				subject_label=excluded.subject_label,
				subject_type=excluded.subject_type,
				item_type=excluded.item_type,
				is_workload=excluded.is_workload,
				cluster_label=excluded.cluster_label,
				node_host_label=excluded.node_host_label,
				namespace_label=excluded.namespace_label,
				entity_id_label=excluded.entity_id_label,
				repository_label=excluded.repository_label,
				details_summary=excluded.details_summary,
				updated_at_ms=excluded.updated_at_ms
		`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	affectedSubjectKeys := make(map[string]struct{}, len(points)*2)
	var replicationEvidence trueNASReplicationEvidence
	for _, p := range points {
		adoptHistoricalProxmoxPBSGuestIdentity(&p, proxmoxPBSIdentities, proxmoxPBSLooseIdentities)

		id := strings.TrimSpace(p.ID)
		if id == "" {
			continue
		}
		provider := strings.TrimSpace(string(p.Provider))
		kind := strings.TrimSpace(string(p.Kind))
		mode := strings.TrimSpace(string(p.Mode))
		outcome := strings.TrimSpace(string(p.Outcome))
		if provider == "" || kind == "" || mode == "" || outcome == "" {
			continue
		}
		if previousKey := strings.TrimSpace(existingSubjectKeys[id]); previousKey != "" {
			affectedSubjectKeys[previousKey] = struct{}{}
		}

		subjectRef, err := marshalJSON(p.SubjectRef)
		if err != nil {
			return err
		}
		repoRef, err := marshalJSON(p.RepositoryRef)
		if err != nil {
			return err
		}
		details, err := marshalJSON(p.Details)
		if err != nil {
			return err
		}
		evidence, err := marshalJSON(p.Evidence)
		if err != nil {
			return err
		}

		var size any
		if p.SizeBytes != nil {
			size = *p.SizeBytes
		}

		subjectRID := strings.TrimSpace(p.SubjectResourceID)
		repoRID := strings.TrimSpace(p.RepositoryResourceID)
		subjectKey := recovery.SubjectKeyForPoint(p)
		if strings.TrimSpace(subjectKey) != "" {
			affectedSubjectKeys[strings.TrimSpace(subjectKey)] = struct{}{}
		}
		repoKey := recovery.RepositoryKey(p.Provider, repoRID, p.RepositoryRef)
		providerScope := recovery.ProviderScopeForPoint(p)
		evidenceID := ""
		if p.Evidence != nil {
			evidenceID = strings.TrimSpace(p.Evidence.ID)
		}
		idx := recovery.DeriveIndex(p)

		if _, err := stmt.ExecContext(
			ctx,
			id,
			provider,
			kind,
			mode,
			outcome,
			timePtrToMillis(p.StartedAt),
			timePtrToMillis(p.CompletedAt),
			size,
			boolPtrToDB(p.Verified),
			boolPtrToDB(p.Encrypted),
			boolPtrToDB(p.Immutable),
			providerScope,
			evidenceID,
			nullStringToAny(evidence),
			strings.TrimSpace(subjectKey),
			strings.TrimSpace(repoKey),
			subjectRID,
			repoRID,
			nullStringToAny(subjectRef),
			nullStringToAny(repoRef),
			nullStringToAny(details),
			strings.TrimSpace(idx.SubjectLabel),
			strings.TrimSpace(idx.SubjectType),
			strings.TrimSpace(idx.ItemType),
			func() any {
				if idx.IsWorkload {
					return 1
				}
				// Persist 0 rather than NULL so filters are deterministic.
				return 0
			}(),
			strings.TrimSpace(idx.ClusterLabel),
			strings.TrimSpace(idx.NodeHostLabel),
			strings.TrimSpace(idx.NamespaceLabel),
			strings.TrimSpace(idx.EntityIDLabel),
			strings.TrimSpace(idx.RepositoryLabel),
			strings.TrimSpace(idx.DetailsSummary),
			nowMs,
			nowMs,
		); err != nil {
			return err
		}

		replicationEvidence.record(p, providerScope)

		if proxmoxPBSIdentities != nil {
			if key, identity := historicalSubjectIdentityFromPoint(p); key != "" {
				current, exists := proxmoxPBSIdentities[key]
				if !exists || current.tsMs <= identity.tsMs {
					proxmoxPBSIdentities[key] = identity
				}
			}
		}
	}

	if err := replicationEvidence.retireSuperseded(ctx, tx, affectedSubjectKeys); err != nil {
		return fmt.Errorf("reconcile TrueNAS running replication: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := s.RefreshProtectionPostures(
		ctx,
		sortedStringSet(affectedSubjectKeys),
	); err != nil {
		return fmt.Errorf("refresh protection postures after recovery point upsert: %w", err)
	}
	return nil
}

// BackfillHistoricalProxmoxPBSGuestIdentity relinks older or unresolved PBS guest rows to the
// strongest known linked identity when the same namespace/type/vmid/label has already been seen.
func (s *Store) BackfillHistoricalProxmoxPBSGuestIdentity(ctx context.Context) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	identities, looseIdentities, err := s.loadHistoricalProxmoxPBSGuestIdentities(ctx)
	if err != nil {
		return err
	}
	if len(identities) == 0 && len(looseIdentities) == 0 {
		return nil
	}

	const maxBackfillRows = 5000
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			id, provider, kind, mode, outcome,
			subject_resource_id, repository_resource_id,
			subject_ref_json, repository_ref_json, details_json,
			subject_label, item_type, namespace_label, entity_id_label,
			subject_key
		FROM recovery_points
		WHERE provider = 'proxmox-pbs'
		LIMIT `+fmt.Sprint(maxBackfillRows)+`
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type item struct {
		id             string
		provider       string
		kind           string
		mode           string
		outcome        string
		subjectRID     sql.NullString
		repositoryRID  sql.NullString
		subjectRefRaw  sql.NullString
		repositoryRaw  sql.NullString
		detailsRaw     sql.NullString
		subjectLabel   sql.NullString
		itemType       sql.NullString
		namespaceLabel sql.NullString
		entityIDLabel  sql.NullString
		subjectKey     sql.NullString
	}

	items := make([]item, 0, 256)
	for rows.Next() {
		var r item
		if err := rows.Scan(
			&r.id,
			&r.provider,
			&r.kind,
			&r.mode,
			&r.outcome,
			&r.subjectRID,
			&r.repositoryRID,
			&r.subjectRefRaw,
			&r.repositoryRaw,
			&r.detailsRaw,
			&r.subjectLabel,
			&r.itemType,
			&r.namespaceLabel,
			&r.entityIDLabel,
			&r.subjectKey,
		); err != nil {
			return err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		UPDATE recovery_points
		SET
			subject_key = ?,
			subject_resource_id = ?,
			subject_ref_json = ?,
			subject_label = ?,
			subject_type = ?,
			item_type = ?,
			is_workload = ?,
			cluster_label = ?,
			node_host_label = ?,
			namespace_label = ?,
			entity_id_label = ?,
			repository_label = ?,
			details_summary = ?
		WHERE id = ?
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	affectedSubjectKeys := make(map[string]struct{})
	for _, item := range items {
		key := recovery.ProxmoxPBSGuestContinuityKey(
			item.subjectLabel.String,
			item.itemType.String,
			item.namespaceLabel.String,
			item.entityIDLabel.String,
		)
		identity, ok := identities[key]
		if !ok {
			looseKey := recovery.ProxmoxPBSGuestLooseContinuityKey(
				item.subjectLabel.String,
				item.itemType.String,
				item.entityIDLabel.String,
			)
			identity, ok = looseIdentities[looseKey]
		}
		if !ok || strings.TrimSpace(identity.subjectResourceID) == "" {
			continue
		}

		var subjectRef recovery.ExternalRef
		_ = unmarshalJSON(item.subjectRefRaw, &subjectRef)
		var subjectRefPtr *recovery.ExternalRef
		if strings.TrimSpace(subjectRef.Type) != "" {
			subjectRefPtr = &subjectRef
		}

		currentRID := strings.TrimSpace(item.subjectRID.String)
		if currentRID == identity.subjectResourceID && !isLikelyUnresolvedProxmoxPBSGuestRef(subjectRefPtr) {
			continue
		}

		var repositoryRef recovery.ExternalRef
		_ = unmarshalJSON(item.repositoryRaw, &repositoryRef)
		var repositoryRefPtr *recovery.ExternalRef
		if strings.TrimSpace(repositoryRef.Type) != "" {
			repositoryRefPtr = &repositoryRef
		}

		var details map[string]any
		_ = unmarshalJSON(item.detailsRaw, &details)

		p := recovery.RecoveryPoint{
			ID:                   strings.TrimSpace(item.id),
			Provider:             recovery.Provider(strings.TrimSpace(item.provider)),
			Kind:                 recovery.Kind(strings.TrimSpace(item.kind)),
			Mode:                 recovery.Mode(strings.TrimSpace(item.mode)),
			Outcome:              recovery.Outcome(strings.TrimSpace(item.outcome)),
			SubjectResourceID:    identity.subjectResourceID,
			RepositoryResourceID: strings.TrimSpace(item.repositoryRID.String),
			SubjectRef:           cloneExternalRef(identity.subjectRef),
			RepositoryRef:        repositoryRefPtr,
			Details:              details,
		}

		idx := recovery.DeriveIndex(p)
		isWorkload := 0
		if idx.IsWorkload {
			isWorkload = 1
		}

		subjectRefJSON, err := marshalJSON(p.SubjectRef)
		if err != nil {
			return err
		}

		nextSubjectKey := recovery.SubjectKeyForPoint(p)
		if _, err := stmt.ExecContext(
			ctx,
			nextSubjectKey,
			p.SubjectResourceID,
			nullStringToAny(subjectRefJSON),
			strings.TrimSpace(idx.SubjectLabel),
			strings.TrimSpace(idx.SubjectType),
			strings.TrimSpace(idx.ItemType),
			isWorkload,
			strings.TrimSpace(idx.ClusterLabel),
			strings.TrimSpace(idx.NodeHostLabel),
			strings.TrimSpace(idx.NamespaceLabel),
			strings.TrimSpace(idx.EntityIDLabel),
			strings.TrimSpace(idx.RepositoryLabel),
			strings.TrimSpace(idx.DetailsSummary),
			p.ID,
		); err != nil {
			return err
		}
		if key := strings.TrimSpace(item.subjectKey.String); key != "" {
			affectedSubjectKeys[key] = struct{}{}
		}
		if key := strings.TrimSpace(nextSubjectKey); key != "" {
			affectedSubjectKeys[key] = struct{}{}
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if err := s.RefreshProtectionPostures(
		ctx,
		sortedStringSet(affectedSubjectKeys),
	); err != nil {
		return fmt.Errorf(
			"refresh protection postures after PBS identity backfill: %w",
			err,
		)
	}
	return nil
}

// expiredPointsSQL selects points past retention. It takes the cutoff four
// times.
//
// A backup the server still lists stays, whatever its age. Polling writes only
// changed points, so one deleted here would not return until a restart. A
// complete read of its connection within retention vouches for the row, because
// it also removes the rows it no longer lists. A partial read removes nothing,
// so there the row itself must have been written within retention.
const expiredPointsSQL = `
	COALESCE(completed_at_ms, started_at_ms, updated_at_ms) < ?
	AND NOT (
		(id LIKE 'pve-backup:%' OR id LIKE 'pbs-backup:%')
		AND (
			(provider, COALESCE(provider_scope, '')) IN (
				SELECT provider, scope FROM protection_provider_observations
				WHERE observed_at_ms >= ? AND history_completeness = 'complete'
			)
			OR (updated_at_ms >= ? AND (provider, COALESCE(provider_scope, '')) IN (
				SELECT provider, scope FROM protection_provider_observations
				WHERE observed_at_ms >= ?
			))
		)
	)
`

func (s *Store) maybePrune(ctx context.Context) {
	if s == nil || s.db == nil || s.retention <= 0 {
		return
	}

	// Keep pruning overhead low: at most once per hour per store.
	const minInterval = 1 * time.Hour

	s.pruneMu.Lock()
	defer s.pruneMu.Unlock()

	now := time.Now().UTC()
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < minInterval {
		return
	}
	s.lastPrune = now

	cutoffMs := now.Add(-s.retention).UnixMilli()
	// Best-effort cleanup; never block writes if pruning fails. Capture every
	// subject whose posture can change before deleting either source points or
	// the provider evidence used to qualify their history.
	affectedSubjectKeys := make(map[string]struct{})
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT subject_key
		FROM recovery_points
		WHERE `+expiredPointsSQL+`
		  AND subject_key IS NOT NULL AND TRIM(subject_key) != ''
		UNION
		SELECT DISTINCT rp.subject_key
		FROM recovery_points rp
		JOIN protection_provider_observations observation
		  ON observation.provider = rp.provider
		 AND observation.scope = rp.provider_scope
		WHERE observation.observed_at_ms < ?
		  AND rp.subject_key IS NOT NULL AND TRIM(rp.subject_key) != ''
	`, cutoffMs, cutoffMs, cutoffMs, cutoffMs, cutoffMs)
	if err == nil {
		for rows.Next() {
			var key string
			if scanErr := rows.Scan(&key); scanErr != nil {
				err = scanErr
				break
			}
			if key = strings.TrimSpace(key); key != "" {
				affectedSubjectKeys[key] = struct{}{}
			}
		}
		if rowsErr := rows.Err(); err == nil {
			err = rowsErr
		}
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return
	}
	if _, err = s.db.ExecContext(ctx, `
		DELETE FROM recovery_points
		WHERE `+expiredPointsSQL+`
	`, cutoffMs, cutoffMs, cutoffMs, cutoffMs); err != nil {
		return
	}
	if _, err = s.db.ExecContext(ctx, `
		DELETE FROM protection_provider_observations
		WHERE observed_at_ms < ?
	`, cutoffMs); err != nil {
		return
	}
	_ = s.RefreshProtectionPostures(ctx, sortedStringSet(affectedSubjectKeys))
}

func nullStringToAny(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return s.String
}

// ListPoints returns recovery points matching filters, ordered by completed_at desc (NULLS last).
// repositoryFilterSQL keeps points kept in any of the named repositories,
// matching recovery.RepositoryFilter.Matches. A filter without a type or
// name matches nothing, so a list of only those returns no points rather
// than every point.
func repositoryFilterSQL(filters []recovery.RepositoryFilter) (string, []any) {
	if len(filters) == 0 {
		return "", nil
	}
	clauses := make([]string, 0, len(filters))
	args := make([]any, 0, len(filters)*4)
	for _, f := range filters {
		typ, name := strings.TrimSpace(f.Type), strings.TrimSpace(f.Name)
		if typ == "" || name == "" {
			continue
		}
		clause := "(TRIM(json_extract(repository_ref_json, '$.type')) = ? AND TRIM(json_extract(repository_ref_json, '$.name')) = ?"
		args = append(args, typ, name)
		if ns := strings.TrimSpace(f.Namespace); ns != "" {
			clause += " AND TRIM(json_extract(repository_ref_json, '$.namespace')) = ?"
			args = append(args, ns)
		}
		if class := strings.TrimSpace(f.Class); class != "" {
			clause += " AND TRIM(json_extract(repository_ref_json, '$.class')) = ?"
			args = append(args, class)
		}
		clauses = append(clauses, clause+")")
	}
	if len(clauses) == 0 {
		return "0", nil
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args
}

func appendCommonPointFilters(where []string, args []any, opts recovery.ListPointsOptions, tsExpr string, nullableCompleted bool) ([]string, []any) {
	if strings.TrimSpace(string(opts.Provider)) != "" {
		where = append(where, "provider = ?")
		args = append(args, string(opts.Provider))
	}
	if strings.TrimSpace(string(opts.Kind)) != "" {
		where = append(where, "kind = ?")
		args = append(args, string(opts.Kind))
	}
	if strings.TrimSpace(string(opts.Mode)) != "" {
		where = append(where, "mode = ?")
		args = append(args, string(opts.Mode))
	}
	if strings.TrimSpace(string(opts.Outcome)) != "" {
		where = append(where, "outcome = ?")
		args = append(args, string(opts.Outcome))
	}
	if strings.TrimSpace(opts.RollupID) != "" {
		rid := strings.TrimSpace(opts.RollupID)
		if !strings.HasPrefix(rid, "res:") && !strings.HasPrefix(rid, "ext:") {
			rid = "res:" + rid
		}
		where = append(where, allPointPartitions, "subject_key = ?")
		args = append(args, rid)
	} else if strings.TrimSpace(opts.SubjectResourceID) != "" {
		where = append(where, allPointPartitions, "subject_resource_id = ?")
		args = append(args, strings.TrimSpace(opts.SubjectResourceID))
	}
	if nullableCompleted {
		if opts.From != nil && !opts.From.IsZero() {
			where = append(where, "(completed_at_ms IS NULL OR completed_at_ms >= ?)")
			args = append(args, opts.From.UTC().UnixMilli())
		}
		if opts.To != nil && !opts.To.IsZero() {
			where = append(where, "(completed_at_ms IS NULL OR completed_at_ms <= ?)")
			args = append(args, opts.To.UTC().UnixMilli())
		}
	} else {
		if opts.From != nil && !opts.From.IsZero() {
			where = append(where, tsExpr+" >= ?")
			args = append(args, opts.From.UTC().UnixMilli())
		}
		if opts.To != nil && !opts.To.IsZero() {
			where = append(where, tsExpr+" <= ?")
			args = append(args, opts.To.UTC().UnixMilli())
		}
	}
	if strings.TrimSpace(opts.ClusterLabel) != "" {
		where = append(where, "cluster_label = ?")
		args = append(args, strings.TrimSpace(opts.ClusterLabel))
	}
	if strings.TrimSpace(opts.NodeHostLabel) != "" {
		where = append(where, "node_host_label = ?")
		args = append(args, strings.TrimSpace(opts.NodeHostLabel))
	}
	if strings.TrimSpace(opts.NamespaceLabel) != "" {
		where = append(where, "namespace_label = ?")
		args = append(args, strings.TrimSpace(opts.NamespaceLabel))
	}
	if strings.TrimSpace(opts.ItemType) != "" {
		where = append(where, "item_type = ?")
		args = append(args, strings.TrimSpace(opts.ItemType))
	}
	if clause, clauseArgs := repositoryFilterSQL(opts.Repositories); clause != "" {
		where = append(where, clause)
		args = append(args, clauseArgs...)
	}
	if opts.WorkloadOnly {
		where = append(where, "is_workload = 1")
	}
	if v := strings.ToLower(strings.TrimSpace(opts.Verification)); v != "" {
		switch v {
		case "verified":
			where = append(where, "verified = 1")
		case "unverified":
			where = append(where, "verified = 0")
		case "unknown":
			where = append(where, "verified IS NULL")
		}
	}
	return where, args
}

func (s *Store) ListPoints(ctx context.Context, opts recovery.ListPointsOptions) ([]recovery.RecoveryPoint, int, error) {
	if err := s.ensureInitialized(); err != nil {
		return nil, 0, err
	}

	limit := normalizeLimit(opts.Limit)
	page := normalizePage(opts.Page)
	offset := (page - 1) * limit

	where, args := appendCommonPointFilters(make([]string, 0, 8), make([]any, 0, 16), opts, "", true)
	if q := strings.ToLower(strings.TrimSpace(opts.Query)); q != "" {
		// Best-effort search across normalized columns (keep it deterministic).
		needle := "%" + q + "%"
		where = append(where, `
			(
				LOWER(id) LIKE ? OR
				LOWER(subject_label) LIKE ? OR
				LOWER(subject_type) LIKE ? OR
				LOWER(item_type) LIKE ? OR
				LOWER(cluster_label) LIKE ? OR
				LOWER(node_host_label) LIKE ? OR
				LOWER(namespace_label) LIKE ? OR
				LOWER(entity_id_label) LIKE ? OR
				LOWER(repository_label) LIKE ? OR
				LOWER(details_summary) LIKE ?
			)
		`)
		for i := 0; i < 10; i++ {
			args = append(args, needle)
		}
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	countQuery := "SELECT COUNT(*) FROM recovery_points " + whereSQL
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := `
		SELECT
			id, provider, kind, mode, outcome,
			started_at_ms, completed_at_ms, size_bytes,
			verified, encrypted, immutable,
			provider_scope, evidence_json,
			subject_resource_id, repository_resource_id,
			subject_ref_json, repository_ref_json, details_json
			, subject_label, subject_type, item_type, is_workload,
			cluster_label, node_host_label, namespace_label, entity_id_label,
			repository_label, details_summary
		FROM recovery_points
	` + whereSQL + `
		ORDER BY (completed_at_ms IS NULL) ASC, completed_at_ms DESC, updated_at_ms DESC
		LIMIT ? OFFSET ?
	`

	argsWithPaging := append(append([]any(nil), args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, query, argsWithPaging...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	points := make([]recovery.RecoveryPoint, 0, limit)
	for rows.Next() {
		var p recovery.RecoveryPoint
		var provider, kind, mode, outcome string
		var startedMs, completedMs sql.NullInt64
		var sizeBytes sql.NullInt64
		var verified, encrypted, immutable sql.NullInt64
		var providerScope, evidenceRaw sql.NullString
		var subjectRID, repoRID sql.NullString
		var subjectRefRaw, repoRefRaw, detailsRaw sql.NullString
		var subjectLabel, subjectType sql.NullString
		var itemType sql.NullString
		var isWorkload sql.NullInt64
		var clusterLabel, nodeHostLabel, namespaceLabel, entityIDLabel sql.NullString
		var repositoryLabel, detailsSummary sql.NullString

		if err := rows.Scan(
			&p.ID,
			&provider,
			&kind,
			&mode,
			&outcome,
			&startedMs,
			&completedMs,
			&sizeBytes,
			&verified,
			&encrypted,
			&immutable,
			&providerScope,
			&evidenceRaw,
			&subjectRID,
			&repoRID,
			&subjectRefRaw,
			&repoRefRaw,
			&detailsRaw,
			&subjectLabel,
			&subjectType,
			&itemType,
			&isWorkload,
			&clusterLabel,
			&nodeHostLabel,
			&namespaceLabel,
			&entityIDLabel,
			&repositoryLabel,
			&detailsSummary,
		); err != nil {
			return nil, 0, err
		}

		p.Provider = recovery.Provider(provider)
		p.Kind = recovery.Kind(kind)
		p.Mode = recovery.Mode(mode)
		p.Outcome = recovery.Outcome(outcome)

		p.StartedAt = millisToTimePtr(startedMs)
		p.CompletedAt = millisToTimePtr(completedMs)

		if sizeBytes.Valid {
			v := sizeBytes.Int64
			p.SizeBytes = &v
		}
		p.Verified = dbToBoolPtr(verified)
		p.Encrypted = dbToBoolPtr(encrypted)
		p.Immutable = dbToBoolPtr(immutable)
		p.ProviderScope = strings.TrimSpace(providerScope.String)
		var evidence operationaltrust.EvidenceEnvelope
		_ = decodeRecoveryJSONField(p.ID, "evidence_json", evidenceRaw, &evidence)
		if strings.TrimSpace(evidence.ID) != "" {
			p.Evidence = &evidence
		}

		if subjectRID.Valid {
			p.SubjectResourceID = subjectRID.String
		}
		if repoRID.Valid {
			p.RepositoryResourceID = repoRID.String
		}

		var subjectRef recovery.ExternalRef
		_ = decodeRecoveryJSONField(p.ID, "subject_ref_json", subjectRefRaw, &subjectRef)
		if subjectRef.Type != "" {
			p.SubjectRef = &subjectRef
		}
		var repoRef recovery.ExternalRef
		_ = decodeRecoveryJSONField(p.ID, "repository_ref_json", repoRefRaw, &repoRef)
		if repoRef.Type != "" {
			p.RepositoryRef = &repoRef
		}

		var details map[string]any
		_ = decodeRecoveryJSONField(p.ID, "details_json", detailsRaw, &details)
		if len(details) > 0 {
			p.Details = details
		}

		idx := recovery.PointIndex{
			SubjectLabel:    strings.TrimSpace(subjectLabel.String),
			SubjectType:     strings.TrimSpace(subjectType.String),
			ItemType:        strings.TrimSpace(itemType.String),
			IsWorkload:      isWorkload.Valid && isWorkload.Int64 != 0,
			ClusterLabel:    strings.TrimSpace(clusterLabel.String),
			NodeHostLabel:   strings.TrimSpace(nodeHostLabel.String),
			NamespaceLabel:  strings.TrimSpace(namespaceLabel.String),
			EntityIDLabel:   strings.TrimSpace(entityIDLabel.String),
			RepositoryLabel: strings.TrimSpace(repositoryLabel.String),
			DetailsSummary:  strings.TrimSpace(detailsSummary.String),
		}
		p.Display = idx.ToDisplay()

		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return points, total, nil
}

// ListRollups returns per-subject protection rollups derived from recovery points.
// Rollups are grouped by a stable subject key:
// - linked resources: "res:<resource-id>" (returns resourceId without the prefix)
// - external refs: "ext:<hash>" (returns the ext key as resourceId)
func (s *Store) ListRollups(ctx context.Context, opts recovery.ListPointsOptions) ([]recovery.ProtectionRollup, int, error) {
	if err := s.ensureInitialized(); err != nil {
		return nil, 0, err
	}

	limit := normalizeLimit(opts.Limit)
	page := normalizePage(opts.Page)
	offset := (page - 1) * limit

	// An undated TrueNAS snapshot has no native attempt time. Its insertion
	// time is collection evidence, not a snapshot creation or backup attempt.
	// Preserve the historical fallback for other recovery producers.
	tsExpr := `CASE WHEN provider = 'truenas' AND kind = 'snapshot' AND mode = 'snapshot'
		THEN COALESCE(completed_at_ms, started_at_ms)
		ELSE COALESCE(completed_at_ms, started_at_ms, created_at_ms) END`
	where, args := appendCommonPointFilters(
		[]string{"subject_key IS NOT NULL", "subject_key != ''"},
		make([]any, 0, 16),
		opts,
		tsExpr,
		false,
	)
	if q := strings.ToLower(strings.TrimSpace(opts.Query)); q != "" {
		needle := "%" + q + "%"
		where = append(where, `
			(
				LOWER(subject_key) LIKE ? OR
				LOWER(subject_resource_id) LIKE ? OR
				LOWER(provider) LIKE ? OR
				LOWER(outcome) LIKE ? OR
				LOWER(subject_label) LIKE ? OR
				LOWER(subject_type) LIKE ? OR
				LOWER(item_type) LIKE ? OR
				LOWER(cluster_label) LIKE ? OR
				LOWER(node_host_label) LIKE ? OR
				LOWER(namespace_label) LIKE ? OR
				LOWER(entity_id_label) LIKE ? OR
				LOWER(repository_label) LIKE ? OR
				LOWER(details_summary) LIKE ?
			)
		`)
		for i := 0; i < 13; i++ {
			args = append(args, needle)
		}
	}

	whereSQL := "WHERE " + strings.Join(where, " AND ")

	countQuery := `
		WITH filtered AS (
			SELECT subject_key
			FROM recovery_points
			` + whereSQL + `
		)
		SELECT COUNT(*) FROM (SELECT subject_key FROM filtered GROUP BY subject_key)
	`

	var total int
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []recovery.ProtectionRollup{}, 0, nil
	}

	query := `
		WITH filtered AS (
			SELECT
				subject_key,
				subject_resource_id,
				subject_ref_json,
				subject_label,
				subject_type,
				item_type,
				is_workload,
				cluster_label,
				node_host_label,
				namespace_label,
				entity_id_label,
				repository_label,
				details_summary,
				provider,
				outcome,
				verified,
				` + tsExpr + ` AS ts_ms,
				updated_at_ms,
				id
			FROM recovery_points
			` + whereSQL + `
		),
		agg AS (
			SELECT
				subject_key,
				MAX(ts_ms) AS last_attempt_ms,
				MAX(CASE WHEN outcome = 'success' THEN ts_ms END) AS last_success_ms,
				MAX(CASE WHEN verified = 1 THEN ts_ms END) AS last_verified_ms
			FROM filtered
			GROUP BY subject_key
		),
		ranked AS (
			SELECT
				subject_key,
				outcome,
				ROW_NUMBER() OVER (PARTITION BY subject_key ORDER BY ts_ms DESC, updated_at_ms DESC, id DESC) AS rn
			FROM filtered
		),
		latest AS (
			SELECT
				subject_key,
				subject_resource_id,
				subject_ref_json,
				subject_label,
				subject_type,
				item_type,
				is_workload,
				cluster_label,
				node_host_label,
				namespace_label,
				entity_id_label,
				repository_label,
				details_summary
			FROM (
				SELECT
					subject_key,
					subject_resource_id,
					subject_ref_json,
					subject_label,
					subject_type,
					item_type,
					is_workload,
					cluster_label,
					node_host_label,
					namespace_label,
					entity_id_label,
					repository_label,
					details_summary,
					ROW_NUMBER() OVER (PARTITION BY subject_key ORDER BY ts_ms DESC, updated_at_ms DESC, id DESC) AS rn
				FROM filtered
			) x
			WHERE x.rn = 1
		),
		providers AS (
			SELECT subject_key, GROUP_CONCAT(DISTINCT provider) AS providers_csv
			FROM filtered
			GROUP BY subject_key
		)
		SELECT
			agg.subject_key,
			latest.subject_resource_id,
			latest.subject_ref_json,
			latest.subject_label,
			latest.subject_type,
			latest.item_type,
			latest.is_workload,
			latest.cluster_label,
			latest.node_host_label,
			latest.namespace_label,
			latest.entity_id_label,
			latest.repository_label,
			latest.details_summary,
			agg.last_attempt_ms,
			agg.last_success_ms,
			agg.last_verified_ms,
			(SELECT outcome FROM ranked r WHERE r.subject_key = agg.subject_key AND r.rn = 1) AS last_outcome,
			providers.providers_csv
		FROM agg
		LEFT JOIN latest USING(subject_key)
		LEFT JOIN providers USING(subject_key)
		ORDER BY (agg.last_attempt_ms IS NULL) ASC, agg.last_attempt_ms DESC, agg.subject_key ASC
		LIMIT ? OFFSET ?
	`

	argsWithPaging := append(append([]any(nil), args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, query, argsWithPaging...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]recovery.ProtectionRollup, 0, limit)
	for rows.Next() {
		var subjectKey string
		var subjectRID sql.NullString
		var subjectRefRaw sql.NullString
		var subjectLabel sql.NullString
		var subjectType sql.NullString
		var itemType sql.NullString
		var isWorkload sql.NullInt64
		var clusterLabel sql.NullString
		var nodeHostLabel sql.NullString
		var namespaceLabel sql.NullString
		var entityIDLabel sql.NullString
		var repositoryLabel sql.NullString
		var detailsSummary sql.NullString
		var lastAttemptMs sql.NullInt64
		var lastSuccessMs sql.NullInt64
		var lastVerifiedMs sql.NullInt64
		var lastOutcome string
		var providersRaw sql.NullString

		if err := rows.Scan(
			&subjectKey,
			&subjectRID,
			&subjectRefRaw,
			&subjectLabel,
			&subjectType,
			&itemType,
			&isWorkload,
			&clusterLabel,
			&nodeHostLabel,
			&namespaceLabel,
			&entityIDLabel,
			&repositoryLabel,
			&detailsSummary,
			&lastAttemptMs,
			&lastSuccessMs,
			&lastVerifiedMs,
			&lastOutcome,
			&providersRaw,
		); err != nil {
			return nil, 0, err
		}

		var lastAttemptAt *time.Time
		if lastAttemptMs.Valid && lastAttemptMs.Int64 > 0 {
			t := time.UnixMilli(lastAttemptMs.Int64).UTC()
			lastAttemptAt = &t
		}
		var lastSuccessAt *time.Time
		if lastSuccessMs.Valid && lastSuccessMs.Int64 > 0 {
			t := time.UnixMilli(lastSuccessMs.Int64).UTC()
			lastSuccessAt = &t
		}
		var lastSuccessMsValue int64
		if lastSuccessMs.Valid {
			lastSuccessMsValue = lastSuccessMs.Int64
		}
		var lastVerifiedMsValue int64
		if lastVerifiedMs.Valid {
			lastVerifiedMsValue = lastVerifiedMs.Int64
		}
		verifyIntent, lastVerifiedAt := recovery.ComputeVerifyIntentAt(
			lastSuccessMsValue, lastVerifiedMsValue, time.Now(),
		)

		var subjectRef recovery.ExternalRef
		_ = decodeRecoveryJSONField(subjectKey, "subject_ref_json", subjectRefRaw, &subjectRef)
		var subjectRefPtr *recovery.ExternalRef
		if subjectRef.Type != "" {
			subjectRefPtr = &subjectRef
		}

		providers := make([]recovery.Provider, 0, 2)
		if providersRaw.Valid && strings.TrimSpace(providersRaw.String) != "" {
			for _, part := range strings.Split(providersRaw.String, ",") {
				p := strings.TrimSpace(part)
				if p == "" {
					continue
				}
				providers = append(providers, recovery.Provider(p))
			}
		}

		outcome := recovery.Outcome(strings.TrimSpace(lastOutcome))
		if outcome == "" {
			outcome = recovery.OutcomeUnknown
		}

		display := recovery.PointIndex{
			SubjectLabel:    strings.TrimSpace(subjectLabel.String),
			SubjectType:     strings.TrimSpace(subjectType.String),
			ItemType:        strings.TrimSpace(itemType.String),
			IsWorkload:      isWorkload.Valid && isWorkload.Int64 != 0,
			ClusterLabel:    strings.TrimSpace(clusterLabel.String),
			NodeHostLabel:   strings.TrimSpace(nodeHostLabel.String),
			NamespaceLabel:  strings.TrimSpace(namespaceLabel.String),
			EntityIDLabel:   strings.TrimSpace(entityIDLabel.String),
			RepositoryLabel: strings.TrimSpace(repositoryLabel.String),
			DetailsSummary:  strings.TrimSpace(detailsSummary.String),
		}.ToDisplay()

		out = append(out, recovery.ProtectionRollup{
			RollupID:          strings.TrimSpace(subjectKey),
			SubjectResourceID: strings.TrimSpace(subjectRID.String),
			SubjectRef:        subjectRefPtr,
			Display:           display,
			LastAttemptAt:     lastAttemptAt,
			LastSuccessAt:     lastSuccessAt,
			LastOutcome:       outcome,
			Providers:         providers,
			VerifyIntent:      verifyIntent,
			LastVerifiedAt:    lastVerifiedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return out, total, nil
}
