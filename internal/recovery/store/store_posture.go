package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

const protectionRefreshChunkSize = 200

func sortedStringSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

// Reconcile the two ordered index ranges before applying the startup
// limit. DISTINCT over the whole index would sort every retained point,
// including all the backups of subjects outside the first page.
const backfillSubjectPartition = `
	SELECT subject_key FROM recovery_points
	WHERE subject_key IS NOT NULL AND TRIM(subject_key) != ''
	  AND ` + backupPartition

const backfillSubjectKeysSQL = backfillSubjectPartition + " = 0 UNION " +
	backfillSubjectPartition + " = 1 ORDER BY subject_key LIMIT ?"

func (s *Store) BackfillProtectionMetadata(ctx context.Context) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	const maxBackfillRows = 5000
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, provider, kind, mode, outcome,
		       started_at_ms, completed_at_ms, updated_at_ms,
		       subject_resource_id, subject_ref_json,
		       repository_resource_id, repository_ref_json, details_json,
		       evidence_id, evidence_json
		FROM recovery_points
		WHERE provider_scope IS NULL OR TRIM(provider_scope) = ''
		   OR (
		       (evidence_json IS NULL OR TRIM(evidence_json) = '')
		       AND COALESCE(completed_at_ms, started_at_ms, 0) > 0
		   )
		LIMIT `+fmt.Sprint(maxBackfillRows))
	if err != nil {
		return err
	}

	type backfillRow struct {
		id            string
		provider      string
		kind          string
		mode          string
		outcome       string
		startedMs     sql.NullInt64
		completedMs   sql.NullInt64
		updatedAtMs   int64
		subjectRID    sql.NullString
		subjectRefRaw sql.NullString
		repoRID       sql.NullString
		repoRefRaw    sql.NullString
		detailsRaw    sql.NullString
		evidenceID    sql.NullString
		evidenceRaw   sql.NullString
	}
	items := make([]backfillRow, 0, 256)
	for rows.Next() {
		var item backfillRow
		if err := rows.Scan(
			&item.id,
			&item.provider,
			&item.kind,
			&item.mode,
			&item.outcome,
			&item.startedMs,
			&item.completedMs,
			&item.updatedAtMs,
			&item.subjectRID,
			&item.subjectRefRaw,
			&item.repoRID,
			&item.repoRefRaw,
			&item.detailsRaw,
			&item.evidenceID,
			&item.evidenceRaw,
		); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	if len(items) > 0 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		stmt, err := tx.PrepareContext(
			ctx,
			`UPDATE recovery_points
			 SET provider_scope = ?,
			     evidence_id = CASE
			       WHEN evidence_id IS NULL OR TRIM(evidence_id) = '' THEN ?
			       ELSE evidence_id
			     END,
			     evidence_json = CASE
			       WHEN evidence_json IS NULL OR TRIM(evidence_json) = '' THEN ?
			       ELSE evidence_json
			     END
			 WHERE id = ?`,
		)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, item := range items {
			point := recovery.RecoveryPoint{
				ID:                   strings.TrimSpace(item.id),
				Provider:             recovery.Provider(strings.TrimSpace(item.provider)),
				Kind:                 recovery.Kind(strings.TrimSpace(item.kind)),
				Mode:                 recovery.Mode(strings.TrimSpace(item.mode)),
				Outcome:              recovery.Outcome(strings.TrimSpace(item.outcome)),
				StartedAt:            millisToTimePtr(item.startedMs),
				CompletedAt:          millisToTimePtr(item.completedMs),
				SubjectResourceID:    strings.TrimSpace(item.subjectRID.String),
				RepositoryResourceID: strings.TrimSpace(item.repoRID.String),
			}
			_ = unmarshalJSON(item.subjectRefRaw, &point.SubjectRef)
			_ = unmarshalJSON(item.repoRefRaw, &point.RepositoryRef)
			_ = unmarshalJSON(item.detailsRaw, &point.Details)
			var evidenceID any
			var evidenceJSON any
			if strings.TrimSpace(item.evidenceRaw.String) == "" {
				ingestedAt := time.UnixMilli(item.updatedAtMs).UTC()
				evidence, evidenceErr := recovery.NewRecoveryPointEvidence(
					point,
					"recovery-point-migration",
					ingestedAt,
				)
				if evidenceErr == nil {
					encoded, marshalErr := json.Marshal(evidence)
					if marshalErr != nil {
						return marshalErr
					}
					evidenceID = evidence.ID
					evidenceJSON = string(encoded)
				}
			}
			if _, err := stmt.ExecContext(
				ctx,
				recovery.ProviderScopeForPoint(point),
				evidenceID,
				evidenceJSON,
				point.ID,
			); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	keyRows, err := s.db.QueryContext(ctx, backfillSubjectKeysSQL, maxBackfillRows)
	if err != nil {
		return err
	}
	keys := make([]string, 0, 512)
	for keyRows.Next() {
		var key string
		if err := keyRows.Scan(&key); err != nil {
			_ = keyRows.Close()
			return err
		}
		if key = strings.TrimSpace(key); key != "" {
			keys = append(keys, key)
		}
	}
	if err := keyRows.Err(); err != nil {
		_ = keyRows.Close()
		return err
	}
	if err := keyRows.Close(); err != nil {
		return err
	}
	return s.RefreshProtectionPostures(ctx, keys)
}

// Stream each subject at most once per partition in scope index order.
// The caller's set combines the two partitions and all affected scopes.
const scopeSubjectsSQL = `
	SELECT subject_key FROM recovery_points
	WHERE provider = ? AND provider_scope = ?
	  AND subject_key IS NOT NULL AND TRIM(subject_key) != ''
	GROUP BY ` + backupPartition + `, subject_key`

func (s *Store) UpsertProtectionProviderObservations(
	ctx context.Context,
	observations []recovery.ProtectionProviderObservation,
) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if len(observations) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.maybePrune(ctx)

	nowMs := time.Now().UTC().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO protection_provider_observations (
			id, provider, source, scope, job_state,
			history_completeness, permissions, verification_expected,
			observed_at_ms, ingested_at_ms, evidence_json,
			unread_scopes_json, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider=excluded.provider,
			source=excluded.source,
			scope=excluded.scope,
			job_state=excluded.job_state,
			history_completeness=excluded.history_completeness,
			permissions=excluded.permissions,
			verification_expected=excluded.verification_expected,
			observed_at_ms=excluded.observed_at_ms,
			ingested_at_ms=excluded.ingested_at_ms,
			evidence_json=excluded.evidence_json,
			unread_scopes_json=excluded.unread_scopes_json,
			updated_at_ms=excluded.updated_at_ms
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	type providerScope struct {
		provider recovery.Provider
		scope    string
	}
	affectedScopes := make(map[providerScope]struct{}, len(observations))
	for _, observation := range observations {
		if err := observation.Validate(); err != nil {
			return err
		}
		evidenceJSON, err := json.Marshal(observation.Evidence)
		if err != nil {
			return err
		}
		var unreadScopesJSON any
		if scopes := recovery.NormalizeProtectionUnreadScopes(observation.UnreadScopes); len(scopes) > 0 {
			encoded, err := json.Marshal(scopes)
			if err != nil {
				return err
			}
			unreadScopesJSON = string(encoded)
		}
		verificationExpected := 0
		if observation.VerificationExpected {
			verificationExpected = 1
		}
		if _, err := stmt.ExecContext(
			ctx,
			observation.ID,
			string(observation.Provider),
			observation.Source,
			observation.Scope,
			string(observation.JobState),
			string(observation.HistoryCompleteness),
			string(observation.Permissions),
			verificationExpected,
			observation.ObservedAt.UTC().UnixMilli(),
			observation.IngestedAt.UTC().UnixMilli(),
			string(evidenceJSON),
			unreadScopesJSON,
			nowMs,
			nowMs,
		); err != nil {
			return err
		}
		affectedScopes[providerScope{
			provider: observation.Provider,
			scope:    strings.TrimSpace(observation.Scope),
		}] = struct{}{}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	affectedKeys := make(map[string]struct{})
	for scope := range affectedScopes {
		if err := s.addProviderScopeSubjectKeys(ctx, scope.provider, scope.scope, affectedKeys); err != nil {
			return err
		}
	}
	return s.RefreshProtectionPostures(ctx, sortedStringSet(affectedKeys))
}

// RefreshProviderScopeProtectionPostures re-evaluates every subject with a
// stored point from one provider connection against the current time. It covers
// subjects the connection's latest poll could not read, which that poll's own
// points cannot name.
func (s *Store) RefreshProviderScopeProtectionPostures(
	ctx context.Context,
	provider recovery.Provider,
	scope string,
) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	keys := make(map[string]struct{})
	if err := s.addProviderScopeSubjectKeys(ctx, provider, strings.TrimSpace(scope), keys); err != nil {
		return err
	}
	return s.RefreshProtectionPostures(ctx, sortedStringSet(keys))
}

func (s *Store) addProviderScopeSubjectKeys(
	ctx context.Context,
	provider recovery.Provider,
	scope string,
	keys map[string]struct{},
) error {
	rows, err := s.db.QueryContext(ctx, scopeSubjectsSQL, string(provider), scope)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return err
		}
		if key = strings.TrimSpace(key); key != "" {
			keys[key] = struct{}{}
		}
	}
	return rows.Err()
}

func (s *Store) loadUnsettledProtectionSubjects(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT scope, subject_resource_id FROM protection_unsettled_subjects`)
	if err != nil {
		return err
	}
	defer rows.Close()
	loaded := make(map[string]map[string]struct{})
	for rows.Next() {
		var scope, subjectResourceID string
		if err := rows.Scan(&scope, &subjectResourceID); err != nil {
			return err
		}
		if loaded[scope] == nil {
			loaded[scope] = make(map[string]struct{})
		}
		loaded[scope][subjectResourceID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.unsettledMu.Lock()
	s.unsettledSubjects = loaded
	s.unsettledMu.Unlock()
	return nil
}

// UpdateUnsettledProtectionSubjects records one provider connection's answer for
// the guests it could evaluate: those in unsettled might own one of its backups
// without the evidence saying which. A guest outside evaluated keeps its last
// answer, because a collection knows nothing about a guest that has not loaded.
func (s *Store) UpdateUnsettledProtectionSubjects(
	ctx context.Context,
	scope string,
	evaluated []string,
	unsettled []string,
) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	scope = strings.TrimSpace(scope)
	s.unsettledWriteMu.Lock()
	defer s.unsettledWriteMu.Unlock()

	answered := make(map[string]struct{}, len(evaluated))
	for _, id := range normalizeProtectionStrings(evaluated) {
		answered[id] = struct{}{}
	}
	next := make(map[string]struct{}, len(unsettled))
	for _, id := range normalizeProtectionStrings(unsettled) {
		next[id] = struct{}{}
	}
	s.unsettledMu.RLock()
	for id := range s.unsettledSubjects[scope] {
		if _, known := answered[id]; !known {
			next[id] = struct{}{}
		}
	}
	s.unsettledMu.RUnlock()
	return s.replaceUnsettledProtectionSubjectsLocked(ctx, scope, next)
}

func (s *Store) replaceUnsettledProtectionSubjectsLocked(
	ctx context.Context,
	scope string,
	next map[string]struct{},
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.unsettledMu.RLock()
	previous := s.unsettledSubjects[scope]
	changed := make([]string, 0, len(next)+len(previous))
	for id := range next {
		if _, held := previous[id]; !held {
			changed = append(changed, id)
		}
	}
	for id := range previous {
		if _, held := next[id]; !held {
			changed = append(changed, id)
		}
	}
	s.unsettledMu.RUnlock()
	if len(changed) == 0 {
		return nil
	}
	if err := s.writeUnsettledProtectionSubjects(ctx, scope, next); err != nil {
		return err
	}
	s.unsettledMu.Lock()
	if len(next) == 0 {
		delete(s.unsettledSubjects, scope)
	} else {
		if s.unsettledSubjects == nil {
			s.unsettledSubjects = make(map[string]map[string]struct{})
		}
		s.unsettledSubjects[scope] = next
	}
	s.unsettledMu.Unlock()

	sort.Strings(changed)
	subjectKeys := make([]string, 0, len(changed))
	for start := 0; start < len(changed); start += protectionRefreshChunkSize {
		end := start + protectionRefreshChunkSize
		if end > len(changed) {
			end = len(changed)
		}
		chunk := changed[start:end]
		args := make([]any, len(chunk))
		for i := range chunk {
			args[i] = chunk[i]
		}
		rows, err := s.db.QueryContext(ctx, `
			SELECT subject_key FROM protection_postures
			WHERE subject_resource_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)
		`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				_ = rows.Close()
				return err
			}
			subjectKeys = append(subjectKeys, key)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return s.RefreshProtectionPostures(ctx, subjectKeys)
}

func (s *Store) writeUnsettledProtectionSubjects(
	ctx context.Context,
	scope string,
	subjects map[string]struct{},
) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM protection_unsettled_subjects WHERE scope = ?`, scope); err != nil {
		return err
	}
	nowMs := time.Now().UTC().UnixMilli()
	for id := range subjects {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO protection_unsettled_subjects (scope, subject_resource_id, updated_at_ms) VALUES (?, ?, ?)`,
			scope,
			id,
			nowMs,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RetainUnsettledProtectionScopes drops the answers of connections that no
// longer exist, since nothing will collect from them again.
func (s *Store) RetainUnsettledProtectionScopes(ctx context.Context, scopes []string) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	keep := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		keep[strings.TrimSpace(scope)] = struct{}{}
	}
	s.unsettledWriteMu.Lock()
	defer s.unsettledWriteMu.Unlock()
	s.unsettledMu.RLock()
	retired := make([]string, 0, len(s.unsettledSubjects))
	for scope := range s.unsettledSubjects {
		if _, kept := keep[scope]; !kept {
			retired = append(retired, scope)
		}
	}
	s.unsettledMu.RUnlock()
	for _, scope := range retired {
		if err := s.replaceUnsettledProtectionSubjectsLocked(ctx, scope, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) qualifyUnsettledPosture(posture recovery.ProtectionPosture) recovery.ProtectionPosture {
	s.unsettledMu.RLock()
	defer s.unsettledMu.RUnlock()
	for _, subjects := range s.unsettledSubjects {
		if _, unsettled := subjects[posture.SubjectResourceID]; unsettled {
			return posture.WithUnsettledBackup()
		}
	}
	return posture
}

type preparedProtectionPosture struct {
	subjectResourceID string
	state             string
	postureJSON       string
	evaluatedAtMs     int64
}

// SQLite can leave identical overflow pages alone on a same-size update.
// The default time encoding trims trailing zeros. A single missing digit
// can make every subject in the refresh rewrite its entire evidence list.
// Keep all nine digits in storage. The ordinary JSON reader and the public
// time.Time representation stay unchanged.
func marshalStoredPosture(posture recovery.ProtectionPosture) ([]byte, error) {
	at := posture.EvaluatedAt.UTC()
	if year := at.Year(); year < 0 || year > 9999 {
		return nil, fmt.Errorf("posture evaluation year %d outside RFC 3339 range", year)
	}
	return json.Marshal(struct {
		recovery.ProtectionPosture
		EvaluatedAt string `json:"evaluatedAt"`
	}{posture, at.Format("2006-01-02T15:04:05.000000000Z")})
}

func (s *Store) RefreshProtectionPostures(ctx context.Context, subjectKeys []string) error {
	if err := s.ensureInitialized(); err != nil {
		return err
	}
	subjectKeys = normalizeProtectionStrings(subjectKeys)
	if len(subjectKeys) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	for start := 0; start < len(subjectKeys); start += protectionRefreshChunkSize {
		end := start + protectionRefreshChunkSize
		if end > len(subjectKeys) {
			end = len(subjectKeys)
		}
		if err := s.refreshProtectionPostureChunk(ctx, subjectKeys[start:end]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) refreshProtectionPostureChunk(ctx context.Context, chunk []string) error {
	s.postureRefreshMu.Lock()
	defer s.postureRefreshMu.Unlock()

	observations, err := s.listLatestProtectionProviderObservations(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	preparedByKey := make(map[string]preparedProtectionPosture, len(chunk))
	if err := s.forEachProtectionPointGroup(ctx, chunk, func(key string, points []recovery.RecoveryPoint) error {
		subjectResourceID := ""
		for _, point := range points {
			// The bucket's subject key already recognises Proxmox legacy
			// aliases. Publish that same canonical subject, not whichever
			// historical representation the newest point happened to carry.
			if value := recovery.CanonicalSubjectResourceID(point.Provider, point.SubjectResourceID, point.SubjectRef); value != "" {
				subjectResourceID = value
				break
			}
		}
		if subjectResourceID == "" {
			return nil
		}
		posture := s.qualifyUnsettledPosture(recovery.BuildProtectionPostureFromPointsAt(
			subjectResourceID,
			points,
			observations,
			recovery.DefaultProtectionPosturePolicy,
			now,
		))
		if err := posture.Validate(); err != nil {
			return err
		}
		postureJSON, err := marshalStoredPosture(posture)
		if err != nil {
			return err
		}
		preparedByKey[key] = preparedProtectionPosture{
			subjectResourceID: subjectResourceID,
			state:             string(posture.State),
			postureJSON:       string(postureJSON),
			evaluatedAtMs:     posture.EvaluatedAt.UTC().UnixMilli(),
		}
		return nil
	}); err != nil {
		return err
	}
	return s.writePreparedProtectionPostures(
		ctx,
		chunk,
		preparedByKey,
		now.UnixMilli(),
	)
}

type postureEvidenceProjection struct {
	ID         string                          `json:"id"`
	Source     operationaltrust.EvidenceSource `json:"source"`
	IngestedAt time.Time                       `json:"ingestedAt"`
}

// Seek one partition per arm so the index streams subjects in order.
// A single IN (0,1) on the leading column would sort the whole chunk of
// evidence JSON on disk. UNION ALL merges two disjoint ranges. SQLite
// then sorts only the points of one subject at a time in each range.
func protectionPointGroupSQL(n int) string {
	slots := make([]string, n)
	for i := range slots {
		slots[i] = fmt.Sprintf("?%d", i+1)
	}
	scope := " FROM recovery_points WHERE subject_key IN (" + strings.Join(slots, ",") + ") AND " + backupPartition
	// Posture derivation only reads repository_ref_json and details_json as a
	// fallback in ProviderScopeForPoint when provider_scope is empty. Skip
	// transferring and unmarshaling those JSON columns on rows that already
	// store provider_scope, and decode only the evidence fields posture reads.
	const projection = `
		SELECT
			subject_key, id, provider, kind, mode, outcome,
			started_at_ms, completed_at_ms, verified,
			subject_resource_id, repository_resource_id,
			subject_ref_json,
			CASE WHEN provider_scope IS NULL OR TRIM(provider_scope) = '' THEN repository_ref_json ELSE NULL END,
			CASE WHEN provider_scope IS NULL OR TRIM(provider_scope) = '' THEN details_json ELSE NULL END,
			provider_scope, evidence_json,
			COALESCE(completed_at_ms, started_at_ms, updated_at_ms) AS event_at_ms, updated_at_ms`
	arm := projection + scope
	return arm + " = 0 UNION ALL " + arm + " = 1" +
		" ORDER BY subject_key, event_at_ms DESC, updated_at_ms DESC, id DESC"
}

// forEachProtectionPointGroup lends one read-only group at a time to fn.
// The next subject reuses the slice. Adjacent rows with identical subject
// JSON can share a decoded reference, including its Extra map.
func (s *Store) forEachProtectionPointGroup(
	ctx context.Context,
	subjectKeys []string,
	fn func(subjectKey string, points []recovery.RecoveryPoint) error,
) error {
	if len(subjectKeys) == 0 {
		return nil
	}
	args := make([]any, len(subjectKeys))
	for i := range subjectKeys {
		args[i] = subjectKeys[i]
	}
	rows, err := s.db.QueryContext(ctx, protectionPointGroupSQL(len(subjectKeys)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	var (
		hasCurrent bool
		currentKey string
		group      []recovery.RecoveryPoint
		lastRefRaw sql.NullString
		lastRef    *recovery.ExternalRef

		// Rows.Scan assigns every destination on each successful call.
		// Keep those destinations off the per-point allocation path.
		subjectKey             string
		pointID                string
		provider, kind         string
		mode, outcome          string
		startedMs, completedMs sql.NullInt64
		verified               sql.NullInt64
		subjectRID, repoRID    sql.NullString
		subjectRefRaw          sql.NullString
		repoRefRaw, detailsRaw sql.NullString
		providerScope          sql.NullString
		evidenceRaw            sql.NullString
		// Compound SELECT requires the ordering columns in its projection.
		eventMs, updatedMs sql.NullInt64
	)
	for rows.Next() {
		if err := rows.Scan(
			&subjectKey,
			&pointID,
			&provider,
			&kind,
			&mode,
			&outcome,
			&startedMs,
			&completedMs,
			&verified,
			&subjectRID,
			&repoRID,
			&subjectRefRaw,
			&repoRefRaw,
			&detailsRaw,
			&providerScope,
			&evidenceRaw,
			&eventMs,
			&updatedMs,
		); err != nil {
			return err
		}
		point := recovery.RecoveryPoint{ID: pointID}
		point.Provider = recovery.Provider(provider)
		point.Kind = recovery.Kind(kind)
		point.Mode = recovery.Mode(mode)
		point.Outcome = recovery.Outcome(outcome)
		point.StartedAt = millisToTimePtr(startedMs)
		point.CompletedAt = millisToTimePtr(completedMs)
		point.Verified = dbToBoolPtr(verified)
		point.SubjectResourceID = strings.TrimSpace(subjectRID.String)
		point.RepositoryResourceID = strings.TrimSpace(repoRID.String)
		point.ProviderScope = strings.TrimSpace(providerScope.String)
		if subjectRefRaw != lastRefRaw {
			lastRef = nil
			_ = unmarshalJSON(subjectRefRaw, &lastRef)
			lastRefRaw = subjectRefRaw
		}
		point.SubjectRef = lastRef
		if point.ProviderScope == "" {
			_ = unmarshalJSON(repoRefRaw, &point.RepositoryRef)
			_ = unmarshalJSON(detailsRaw, &point.Details)
		}
		var evidence postureEvidenceProjection
		_ = unmarshalJSON(evidenceRaw, &evidence)
		if strings.TrimSpace(evidence.ID) != "" {
			point.Evidence = &operationaltrust.EvidenceEnvelope{
				ID:         evidence.ID,
				Source:     evidence.Source,
				IngestedAt: evidence.IngestedAt,
			}
		}
		subjectKey = strings.TrimSpace(subjectKey)
		if hasCurrent && subjectKey != currentKey {
			if err := fn(currentKey, group); err != nil {
				return err
			}
			clear(group)
			group = group[:0]
		}
		hasCurrent = true
		currentKey = subjectKey
		group = append(group, point)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if hasCurrent {
		if err := fn(currentKey, group); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) listLatestProtectionProviderObservations(
	ctx context.Context,
) ([]recovery.ProtectionProviderObservation, error) {
	// Enumerate narrow scope keys from the covering index, then seek the latest
	// row in each scope. Ranking SELECT * over 90 days of evidence holds the
	// sole recovery connection while reading every historical payload (#2465).
	// Keep the existing timestamp/ID tie-break and do not fall back from an
	// invalid latest observation to older, potentially reassuring evidence.
	rows, err := s.db.QueryContext(ctx, `
		WITH scopes AS (
			SELECT DISTINCT provider, scope
			FROM protection_provider_observations
		)
		SELECT
			observation.id, observation.provider, observation.source,
			observation.scope, observation.job_state,
			observation.history_completeness, observation.permissions,
			observation.verification_expected, observation.observed_at_ms,
			observation.ingested_at_ms, observation.evidence_json,
			observation.unread_scopes_json
		FROM scopes
		JOIN protection_provider_observations observation
		  ON observation.id = (
			SELECT candidate.id
			FROM protection_provider_observations candidate
			WHERE candidate.provider = scopes.provider AND candidate.scope = scopes.scope
			ORDER BY candidate.observed_at_ms DESC, candidate.id DESC
			LIMIT 1
		  )
		ORDER BY observation.provider, observation.scope
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]recovery.ProtectionProviderObservation, 0, 16)
	for rows.Next() {
		var (
			observation                      recovery.ProtectionProviderObservation
			provider, jobState               string
			historyCompleteness, permissions string
			verificationExpected             int
			observedAtMs, ingestedAtMs       int64
			evidenceRaw                      string
			unreadScopesRaw                  sql.NullString
		)
		if err := rows.Scan(
			&observation.ID,
			&provider,
			&observation.Source,
			&observation.Scope,
			&jobState,
			&historyCompleteness,
			&permissions,
			&verificationExpected,
			&observedAtMs,
			&ingestedAtMs,
			&evidenceRaw,
			&unreadScopesRaw,
		); err != nil {
			return nil, err
		}
		observation.Provider = recovery.Provider(provider)
		observation.JobState = recovery.Outcome(jobState)
		observation.HistoryCompleteness =
			recovery.ProtectionHistoryCompleteness(historyCompleteness)
		observation.Permissions = operationaltrust.EvidencePermissions(permissions)
		observation.VerificationExpected = verificationExpected != 0
		observation.ObservedAt = time.UnixMilli(observedAtMs).UTC()
		observation.IngestedAt = time.UnixMilli(ingestedAtMs).UTC()
		if err := json.Unmarshal([]byte(evidenceRaw), &observation.Evidence); err != nil {
			continue
		}
		// RC7 wrote the indexed timestamps at the schema's millisecond
		// precision while retaining nanoseconds in the evidence envelope. The
		// facts are the same when both representations fall in the same
		// millisecond; restore the envelope precision before exact validation so
		// those already-persisted observations remain usable after upgrade.
		if observation.Evidence.ObservedAt.UTC().UnixMilli() != observedAtMs ||
			observation.Evidence.IngestedAt.UTC().UnixMilli() != ingestedAtMs {
			continue
		}
		observation.ObservedAt = observation.Evidence.ObservedAt.UTC()
		observation.IngestedAt = observation.Evidence.IngestedAt.UTC()
		if err := observation.Validate(); err != nil {
			continue
		}
		// Unread scopes only explain a gap. An unreadable list must not drop
		// the observation, whose completeness still qualifies its points.
		var unreadScopes []recovery.ProtectionUnreadScope
		if unmarshalJSON(unreadScopesRaw, &unreadScopes) == nil {
			observation = observation.WithUnreadScopes(unreadScopes)
		}
		out = append(out, observation)
	}
	return out, rows.Err()
}

func (s *Store) writePreparedProtectionPostures(
	ctx context.Context,
	subjectKeys []string,
	preparedByKey map[string]preparedProtectionPosture,
	nowMs int64,
) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	upsert, err := tx.PrepareContext(ctx, `
		INSERT INTO protection_postures (
			subject_key, subject_resource_id, state,
			posture_json, evaluated_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(subject_key) DO UPDATE SET
			subject_resource_id=excluded.subject_resource_id,
			state=excluded.state,
			posture_json=excluded.posture_json,
			evaluated_at_ms=excluded.evaluated_at_ms,
			updated_at_ms=excluded.updated_at_ms
	`)
	if err != nil {
		return err
	}
	defer upsert.Close()

	for _, key := range subjectKeys {
		prepared, ok := preparedByKey[key]
		if !ok || prepared.subjectResourceID == "" {
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM protection_postures WHERE subject_key = ?`,
				key,
			); err != nil {
				return err
			}
			continue
		}
		// Old points can still name the guest under a retired subject key. Each
		// guest has one posture, and the one under its current key wins.
		currentKey := recovery.SubjectKey("", prepared.subjectResourceID, nil)
		if key != currentKey {
			var held int
			if err := tx.QueryRowContext(
				ctx,
				`SELECT COUNT(*) FROM protection_postures WHERE subject_key = ? AND subject_resource_id = ?`,
				currentKey,
				prepared.subjectResourceID,
			).Scan(&held); err != nil {
				return err
			}
			if held > 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM protection_postures WHERE subject_key = ?`, key); err != nil {
					return err
				}
				continue
			}
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM protection_postures WHERE subject_resource_id = ? AND subject_key <> ?`,
			prepared.subjectResourceID,
			key,
		); err != nil {
			return err
		}
		if _, err := upsert.ExecContext(
			ctx,
			key,
			prepared.subjectResourceID,
			prepared.state,
			prepared.postureJSON,
			prepared.evaluatedAtMs,
			nowMs,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListProtectionPostures(
	ctx context.Context,
	query recovery.ProtectionPostureQuery,
) ([]recovery.ProtectionPosture, int, error) {
	if err := s.ensureInitialized(); err != nil {
		return nil, 0, err
	}
	if query.State != "" && !query.State.Valid() {
		return nil, 0, fmt.Errorf("invalid protection posture state %q", query.State)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	requestedIDs := normalizeProtectionStrings(query.SubjectResourceIDs)
	if len(requestedIDs) > 0 {
		return s.listRequestedProtectionPostures(ctx, requestedIDs, query.ExcludedResourceIDs, query.State)
	}

	limit := normalizeLimit(query.Limit)
	page := normalizePage(query.Page)
	if len(query.ExcludedResourceIDs) > 0 {
		return s.listStoredProtectionPosturesWithExclusions(ctx, query.ExcludedResourceIDs, query.State, page, limit)
	}
	offset := (page - 1) * limit
	whereSQL := ""
	args := make([]any, 0, 3)
	if query.State != "" {
		whereSQL = "WHERE state = ?"
		args = append(args, string(query.State))
	}
	var total int
	if err := s.db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM protection_postures "+whereSQL,
		args...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT posture_json
		FROM protection_postures
		`+whereSQL+`
		ORDER BY
			CASE state
				WHEN 'attention' THEN 0
				WHEN 'unprotected' THEN 1
				WHEN 'unknown' THEN 2
				ELSE 3
			END,
			evaluated_at_ms DESC,
			subject_resource_id
		LIMIT ? OFFSET ?
	`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	postures := make([]recovery.ProtectionPosture, 0, limit)
	for rows.Next() {
		var postureJSON string
		if err := rows.Scan(&postureJSON); err != nil {
			return nil, 0, err
		}
		var posture recovery.ProtectionPosture
		if err := json.Unmarshal([]byte(postureJSON), &posture); err != nil {
			return nil, 0, err
		}
		postures = append(postures, posture)
	}
	return postures, total, rows.Err()
}

func (s *Store) listStoredProtectionPosturesWithExclusions(
	ctx context.Context,
	excludedIDs map[string]struct{},
	state recovery.ProtectionState,
	page int,
	limit int,
) ([]recovery.ProtectionPosture, int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT posture_json
		FROM protection_postures
		ORDER BY evaluated_at_ms DESC, subject_resource_id
	`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	matched := make([]recovery.ProtectionPosture, 0, limit)
	for rows.Next() {
		var postureJSON string
		if err := rows.Scan(&postureJSON); err != nil {
			return nil, 0, err
		}
		var posture recovery.ProtectionPosture
		if err := json.Unmarshal([]byte(postureJSON), &posture); err != nil {
			return nil, 0, err
		}
		if _, excluded := excludedIDs[posture.SubjectResourceID]; excluded {
			posture = posture.WithCoverageExcluded()
		}
		if state != "" && posture.State != state {
			continue
		}
		matched = append(matched, posture)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	sort.SliceStable(matched, func(i, j int) bool {
		iRank := protectionStoreStateRank(matched[i].State)
		jRank := protectionStoreStateRank(matched[j].State)
		if iRank != jRank {
			return iRank < jRank
		}
		if !matched[i].EvaluatedAt.Equal(matched[j].EvaluatedAt) {
			return matched[i].EvaluatedAt.After(matched[j].EvaluatedAt)
		}
		return matched[i].SubjectResourceID < matched[j].SubjectResourceID
	})

	total := len(matched)
	offset := (page - 1) * limit
	if offset >= total {
		return []recovery.ProtectionPosture{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return matched[offset:end], total, nil
}

func protectionStoreStateRank(state recovery.ProtectionState) int {
	switch state {
	case recovery.ProtectionStateAttention:
		return 0
	case recovery.ProtectionStateUnprotected:
		return 1
	case recovery.ProtectionStateUnknown:
		return 2
	case recovery.ProtectionStateProtected:
		return 3
	case recovery.ProtectionStateExcluded:
		return 4
	default:
		return 5
	}
}

func (s *Store) listRequestedProtectionPostures(
	ctx context.Context,
	requestedIDs []string,
	excludedIDs map[string]struct{},
	state recovery.ProtectionState,
) ([]recovery.ProtectionPosture, int, error) {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(requestedIDs)), ",")
	args := make([]any, len(requestedIDs))
	for i := range requestedIDs {
		args[i] = requestedIDs[i]
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT subject_key, subject_resource_id
		FROM protection_postures
		WHERE subject_resource_id IN (`+placeholders+`)
	`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	subjectKeyByID := make(map[string]string, len(requestedIDs))
	subjectKeys := make([]string, 0, len(requestedIDs))
	for rows.Next() {
		var subjectKey, subjectResourceID string
		if err := rows.Scan(&subjectKey, &subjectResourceID); err != nil {
			return nil, 0, err
		}
		subjectKey = strings.TrimSpace(subjectKey)
		subjectResourceID = strings.TrimSpace(subjectResourceID)
		if subjectKey == "" || subjectResourceID == "" {
			continue
		}
		subjectKeyByID[subjectResourceID] = subjectKey
		subjectKeys = append(subjectKeys, subjectKey)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}

	now := time.Now().UTC()
	posturesByID := make(map[string]recovery.ProtectionPosture, len(subjectKeyByID))
	var observations []recovery.ProtectionProviderObservation
	if len(subjectKeys) > 0 {
		observations, err = s.listLatestProtectionProviderObservations(ctx)
		if err != nil {
			return nil, 0, err
		}
		idsBySubjectKey := make(map[string][]string, len(subjectKeyByID))
		for subjectResourceID, subjectKey := range subjectKeyByID {
			idsBySubjectKey[subjectKey] = append(idsBySubjectKey[subjectKey], subjectResourceID)
		}
		if err := s.forEachProtectionPointGroup(ctx, normalizeProtectionStrings(subjectKeys), func(subjectKey string, points []recovery.RecoveryPoint) error {
			for _, subjectResourceID := range idsBySubjectKey[subjectKey] {
				posturesByID[subjectResourceID] = s.qualifyUnsettledPosture(recovery.BuildProtectionPostureFromPointsAt(
					subjectResourceID,
					points,
					observations,
					recovery.DefaultProtectionPosturePolicy,
					now,
				))
			}
			return nil
		}); err != nil {
			return nil, 0, err
		}
	}
	out := make([]recovery.ProtectionPosture, 0, len(requestedIDs))
	for _, subjectResourceID := range requestedIDs {
		subjectKey := subjectKeyByID[subjectResourceID]
		var posture recovery.ProtectionPosture
		if subjectKey == "" {
			posture = recovery.DeriveProtectionPostureAt(
				subjectResourceID,
				nil,
				recovery.DefaultProtectionPosturePolicy,
				now,
			)
		} else if existing, ok := posturesByID[subjectResourceID]; ok {
			posture = existing
		} else {
			posture = s.qualifyUnsettledPosture(recovery.BuildProtectionPostureFromPointsAt(
				subjectResourceID,
				nil,
				observations,
				recovery.DefaultProtectionPosturePolicy,
				now,
			))
		}
		if _, excluded := excludedIDs[subjectResourceID]; excluded {
			posture = posture.WithCoverageExcluded()
		}
		if state != "" && posture.State != state {
			continue
		}
		out = append(out, posture)
	}
	return out, len(out), nil
}

func normalizeProtectionStrings(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			set[value] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
