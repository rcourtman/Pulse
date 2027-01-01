package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestStoreProtectionPosturePersistsProviderAwareTruth(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Truncate(time.Millisecond)
	backupTime := now.Add(-time.Hour)
	verified := true
	point := recovery.RecoveryPoint{
		ID:                   "pbs-backup:vm-100",
		Provider:             recovery.ProviderProxmoxPBS,
		Kind:                 recovery.KindBackup,
		Mode:                 recovery.ModeRemote,
		Outcome:              recovery.OutcomeSuccess,
		CompletedAt:          &backupTime,
		Verified:             &verified,
		SubjectResourceID:    "resource:vm-100",
		RepositoryResourceID: "resource:pbs-store-a",
		ProviderScope:        "pbs-main",
	}
	evidence, err := recovery.NewRecoveryPointEvidence(
		point,
		"pbs-backup-inventory",
		now,
	)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	point.Evidence = evidence

	complete, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS,
		"pbs-backup-enumeration",
		"pbs-main",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		true,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("complete observation error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{complete},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	if err := store.UpsertPoints(
		context.Background(),
		[]recovery.RecoveryPoint{point},
	); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	got, total, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100", "resource:vm-404"},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if total != 2 || len(got) != 2 {
		t.Fatalf("postures total=%d len=%d, want 2/2", total, len(got))
	}
	byID := map[string]recovery.ProtectionPosture{}
	for _, posture := range got {
		byID[posture.SubjectResourceID] = posture
	}
	protected := byID["resource:vm-100"]
	if protected.State != recovery.ProtectionStateProtected {
		t.Fatalf("vm-100 state = %q, want protected; posture=%#v", protected.State, protected)
	}
	if protected.Coverage != recovery.ProtectionCoverageComplete {
		t.Fatalf("vm-100 coverage = %q, want complete", protected.Coverage)
	}
	if protected.Verification != recovery.ProtectionVerificationVerified {
		t.Fatalf("vm-100 verification = %q, want verified", protected.Verification)
	}
	if len(protected.ProviderStates) != 1 {
		t.Fatalf("vm-100 provider states = %d, want 1", len(protected.ProviderStates))
	}
	if byID["resource:vm-404"].State != recovery.ProtectionStateUnknown {
		t.Fatalf(
			"vm-404 state = %q, want unknown",
			byID["resource:vm-404"].State,
		)
	}

	attentionList, total, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			State: recovery.ProtectionStateProtected,
			Page:  1,
			Limit: 10,
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures(protected) error = %v", err)
	}
	if total != 1 || len(attentionList) != 1 {
		t.Fatalf("protected postures total=%d len=%d, want 1/1", total, len(attentionList))
	}

	partialAt := now.Add(time.Minute)
	partial, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS,
		"pbs-backup-enumeration",
		"pbs-main",
		recovery.OutcomeWarning,
		recovery.ProtectionHistoryPartial,
		operationaltrust.EvidencePermissionsPartial,
		true,
		partialAt,
		partialAt,
		&operationaltrust.EvidenceReason{
			Code:    "pbs_partial_enumeration",
			Message: "One PBS datastore could not be enumerated.",
		},
	)
	if err != nil {
		t.Fatalf("partial observation error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{partial},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations(partial) error = %v", err)
	}
	got, _, err = store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100"},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures(after partial) error = %v", err)
	}
	if got[0].State != recovery.ProtectionStateAttention {
		t.Fatalf("state after partial = %q, want attention", got[0].State)
	}
	if got[0].Coverage != recovery.ProtectionCoveragePartial {
		t.Fatalf("coverage after partial = %q, want partial", got[0].Coverage)
	}
}

func TestStoreProtectionPostureLoadsRC7NanosecondObservationEvidence(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Truncate(time.Millisecond)
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"homelab",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{observation},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}

	// Reproduce the RC7 representation: millisecond index columns alongside
	// the original nanosecond evidence timestamps from time.Now().
	legacyTime := now.Add(103663 * time.Nanosecond)
	legacyEvidence := observation.Evidence.Clone()
	legacyEvidence.ObservedAt = legacyTime
	legacyEvidence.IngestedAt = legacyTime
	legacyJSON, err := json.Marshal(legacyEvidence)
	if err != nil {
		t.Fatalf("marshal legacy evidence: %v", err)
	}
	if _, err := store.db.Exec(
		`UPDATE protection_provider_observations SET evidence_json = ? WHERE id = ?`,
		string(legacyJSON),
		observation.ID,
	); err != nil {
		t.Fatalf("write legacy observation representation: %v", err)
	}

	backupTime := now.Add(-time.Hour)
	point := recovery.RecoveryPoint{
		ID:                "pve-backup:homelab:vm-100",
		Provider:          recovery.ProviderProxmoxPVE,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeLocal,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &backupTime,
		SubjectResourceID: "resource:vm-100",
		ProviderScope:     "homelab",
	}
	point.Evidence, err = recovery.NewRecoveryPointEvidence(
		point,
		"pve-backup-inventory",
		now,
	)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	if err := store.UpsertPoints(
		context.Background(),
		[]recovery.RecoveryPoint{point},
	); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	postures, total, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100"},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if total != 1 || len(postures) != 1 {
		t.Fatalf("postures total=%d len=%d, want 1/1", total, len(postures))
	}
	if postures[0].State != recovery.ProtectionStateProtected {
		t.Fatalf("state = %q, want protected; posture=%#v", postures[0].State, postures[0])
	}
	if len(postures[0].ProviderStates) != 1 ||
		postures[0].ProviderStates[0].Source != "pve-backup-enumeration" ||
		postures[0].ProviderStates[0].HistoryCompleteness != recovery.ProtectionHistoryComplete ||
		postures[0].ProviderStates[0].Permissions != operationaltrust.EvidencePermissionsSufficient {
		t.Fatalf("provider state = %#v, want complete PVE enumeration", postures[0].ProviderStates)
	}
}

func TestStoreProtectionPostureMovesWhenPointIdentityIsCorrected(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Truncate(time.Millisecond)
	completedAt := now.Add(-time.Hour)
	point := recovery.RecoveryPoint{
		ID:                "pbs-backup:vm-100",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &completedAt,
		SubjectResourceID: "vm-double-hashed",
		ProviderScope:     "pbs-main",
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints(old identity) error = %v", err)
	}

	point.SubjectResourceID = "vm-canonical"
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints(corrected identity) error = %v", err)
	}

	var oldCount int
	if err := store.db.QueryRow(
		`SELECT COUNT(*) FROM protection_postures WHERE subject_resource_id = ?`,
		"vm-double-hashed",
	).Scan(&oldCount); err != nil {
		t.Fatalf("count obsolete posture: %v", err)
	}
	if oldCount != 0 {
		t.Fatalf("obsolete posture count = %d, want 0", oldCount)
	}

	var newCount int
	if err := store.db.QueryRow(
		`SELECT COUNT(*) FROM protection_postures WHERE subject_resource_id = ?`,
		"vm-canonical",
	).Scan(&newCount); err != nil {
		t.Fatalf("count corrected posture: %v", err)
	}
	if newCount != 1 {
		t.Fatalf("corrected posture count = %d, want 1", newCount)
	}
}

func TestStoreProtectionSchemaMigratesLegacyRecoveryDatabase(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "recovery.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	for _, table := range []string{
		"protection_provider_observations",
		"protection_postures",
	} {
		var name string
		if err := store.db.QueryRow(
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`,
			table,
		).Scan(&name); err != nil {
			t.Fatalf("lookup table %s: %v", table, err)
		}
		if name != table {
			t.Fatalf("table = %q, want %q", name, table)
		}
	}

	columns := map[string]bool{}
	rows, err := store.db.Query(`PRAGMA table_info(recovery_points)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue any
			primaryKey   int
		)
		if err := rows.Scan(
			&cid,
			&name,
			&columnType,
			&notNull,
			&defaultValue,
			&primaryKey,
		); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		columns[name] = true
	}
	for _, column := range []string{"provider_scope", "evidence_id", "evidence_json"} {
		if !columns[column] {
			t.Fatalf("missing migrated recovery_points column %q", column)
		}
	}
}

func TestStoreRequestedProtectionPosturesReevaluateAtReadTime(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	now := time.Now().UTC().Truncate(time.Millisecond)
	oldBackup := now.Add(-8 * 24 * time.Hour)
	verified := true
	point := recovery.RecoveryPoint{
		ID:                "pbs-backup:stale-vm",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &oldBackup,
		Verified:          &verified,
		SubjectResourceID: "resource:stale-vm",
		ProviderScope:     "pbs-main",
	}
	evidence, err := recovery.NewRecoveryPointEvidence(point, "pbs-backup-inventory", now)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	point.Evidence = evidence
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS,
		"pbs-backup-enumeration",
		"pbs-main",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		true,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{observation},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	// Corrupt the materialized snapshot into a reassuring answer. A requested
	// batch must derive from points + current provider evidence instead of
	// trusting a posture that can age between collection cycles.
	fake := recovery.DeriveProtectionPostureAt(
		point.SubjectResourceID,
		nil,
		recovery.DefaultProtectionPosturePolicy,
		now,
	)
	fake.State = recovery.ProtectionStateProtected
	fake.Freshness = recovery.ProtectionFreshnessCurrent
	fake.Verification = recovery.ProtectionVerificationVerified
	fake.Coverage = recovery.ProtectionCoverageComplete
	fake.Explanation = "incorrect stored posture"
	fakeJSON, err := json.Marshal(fake)
	if err != nil {
		t.Fatalf("json.Marshal(fake) error = %v", err)
	}
	if _, err := store.db.Exec(
		`UPDATE protection_postures SET state = 'protected', posture_json = ?`,
		string(fakeJSON),
	); err != nil {
		t.Fatalf("update materialized posture: %v", err)
	}

	got, _, err := store.ListProtectionPostures(
		context.Background(),
		recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{point.SubjectResourceID},
		},
	)
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("postures len = %d, want 1", len(got))
	}
	if got[0].State != recovery.ProtectionStateAttention {
		t.Fatalf("state = %q, want attention; posture=%#v", got[0].State, got[0])
	}
	if got[0].Freshness != recovery.ProtectionFreshnessStale {
		t.Fatalf("freshness = %q, want stale", got[0].Freshness)
	}
	if got[0].Explanation == "incorrect stored posture" {
		t.Fatal("requested posture trusted stale materialized JSON")
	}
}

func TestStoreProtectionPostureBatchUsesIndexedBoundedReads(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	rows, err := store.db.Query(`
		EXPLAIN QUERY PLAN
		SELECT subject_key, subject_resource_id
		FROM protection_postures
		WHERE subject_resource_id IN (?, ?, ?)
	`, "resource:a", "resource:b", "resource:c")
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN error = %v", err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan query plan: %v", err)
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("query plan rows: %v", err)
	}
	plan := strings.Join(details, "\n")
	if !strings.Contains(plan, "SEARCH protection_postures") ||
		!strings.Contains(plan, "subject_resource_id=?") {
		t.Fatalf("posture batch query is not index-backed:\n%s", plan)
	}
}

func TestStoreProtectionEvidenceRetentionRefreshesMaterializedPosture(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	store.retention = time.Hour
	store.lastPrune = time.Now().UTC()

	now := time.Now().UTC().Truncate(time.Millisecond)
	old := now.Add(-2 * time.Hour)
	point := recovery.RecoveryPoint{
		ID:                "pbs-backup:expired",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &old,
		SubjectResourceID: "resource:expired",
		ProviderScope:     "pbs-main",
	}
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS,
		"pbs-backup-enumeration",
		"pbs-main",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		old,
		old,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{observation},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	store.lastPrune = time.Time{}
	store.maybePrune(context.Background())

	for _, table := range []string{
		"recovery_points",
		"protection_provider_observations",
		"protection_postures",
	} {
		var count int
		if err := store.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s count = %d, want 0 after retention prune", table, count)
		}
	}
}

func TestStoreProtectionMetadataBackfillAddsScopeAndTypedEvidence(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	observedAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	updatedAt := observedAt.Add(time.Minute)
	if _, err := store.db.Exec(`
		INSERT INTO recovery_points (
			id, provider, kind, mode, outcome,
			completed_at_ms, subject_key, subject_resource_id,
			repository_ref_json, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		"pbs-backup:legacy",
		string(recovery.ProviderProxmoxPBS),
		string(recovery.KindBackup),
		string(recovery.ModeRemote),
		string(recovery.OutcomeSuccess),
		observedAt.UnixMilli(),
		"res:resource:legacy",
		"resource:legacy",
		`{"type":"proxmox-pbs-datastore","namespace":"pbs-main","name":"store-a"}`,
		observedAt.UnixMilli(),
		updatedAt.UnixMilli(),
	); err != nil {
		t.Fatalf("insert legacy recovery point: %v", err)
	}

	if err := store.BackfillProtectionMetadata(context.Background()); err != nil {
		t.Fatalf("BackfillProtectionMetadata() error = %v", err)
	}

	var providerScope, evidenceID, evidenceRaw string
	if err := store.db.QueryRow(`
		SELECT provider_scope, evidence_id, evidence_json
		FROM recovery_points
		WHERE id = 'pbs-backup:legacy'
	`).Scan(&providerScope, &evidenceID, &evidenceRaw); err != nil {
		t.Fatalf("read migrated recovery point: %v", err)
	}
	if providerScope != "pbs-main" {
		t.Fatalf("provider_scope = %q, want pbs-main", providerScope)
	}
	var evidence operationaltrust.EvidenceEnvelope
	if err := json.Unmarshal([]byte(evidenceRaw), &evidence); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if evidenceID == "" || evidence.ID != evidenceID {
		t.Fatalf("evidence id mismatch column=%q payload=%q", evidenceID, evidence.ID)
	}
	if evidence.Source.Collector != "recovery-point-migration" {
		t.Fatalf("collector = %q, want recovery-point-migration", evidence.Source.Collector)
	}
	if !evidence.ObservedAt.Equal(observedAt) {
		t.Fatalf("observedAt = %s, want %s", evidence.ObservedAt, observedAt)
	}
	if !evidence.IngestedAt.Equal(updatedAt) {
		t.Fatalf("ingestedAt = %s, want %s", evidence.IngestedAt, updatedAt)
	}
}

func TestLatestProtectionObservationsKeepScopeAndTieSemantics(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Millisecond)
	old := observationForHistoryTest(t, recovery.ProviderProxmoxPVE, "same-scope", now.Add(-time.Hour))
	latest := observationForHistoryTest(t, recovery.ProviderProxmoxPVE, "same-scope", now)
	tie := latest
	tie.ID = "zz-latest-tie"
	tie.Evidence.ID = tie.ID
	tie.Evidence.PayloadRef = &operationaltrust.EvidencePayloadRef{Kind: "protection-provider-observation", ID: tie.ID}
	otherProvider := observationForHistoryTest(t, recovery.ProviderProxmoxPBS, "same-scope", now.Add(-time.Minute))
	otherScope := observationForHistoryTest(t, recovery.ProviderProxmoxPVE, "same-scope-2", now.Add(-time.Minute))
	if err := s.UpsertProtectionProviderObservations(context.Background(), []recovery.ProtectionProviderObservation{tie, otherScope, old, latest, otherProvider}); err != nil {
		t.Fatal(err)
	}
	got, err := s.listLatestProtectionProviderObservations(context.Background())
	if err != nil || len(got) != 3 {
		t.Fatalf("observations=%+v error=%v", got, err)
	}
	want := map[string]string{
		string(tie.Provider) + "/" + tie.Scope:                     tie.ID,
		string(otherScope.Provider) + "/" + otherScope.Scope:       otherScope.ID,
		string(otherProvider.Provider) + "/" + otherProvider.Scope: otherProvider.ID,
	}
	previous := ""
	for _, o := range got {
		key := string(o.Provider) + "/" + o.Scope
		if want[key] != o.ID {
			t.Errorf("scope %q chose %q, want %q", key, o.ID, want[key])
		}
		if previous > key {
			t.Errorf("provider/scope ordering lost: %q > %q", previous, key)
		}
		previous = key
	}
	// A corrupt latest row must not resurrect an older reassuring observation.
	if _, err := s.db.Exec("UPDATE protection_provider_observations SET evidence_json='{' WHERE id=?", tie.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.listLatestProtectionProviderObservations(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("corrupt latest observations=%+v error=%v", got, err)
	}
	for _, o := range got {
		if o.Provider == tie.Provider && o.Scope == tie.Scope {
			t.Fatal("fell back from corrupt latest to older evidence")
		}
	}
	// Empty and cancelled reads retain their existing meanings.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.listLatestProtectionProviderObservations(cancelled); err == nil {
		t.Fatal("cancelled read succeeded")
	}
	if _, err := s.db.Exec("DELETE FROM protection_provider_observations"); err != nil {
		t.Fatal(err)
	}
	got, err = s.listLatestProtectionProviderObservations(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("empty observations=%+v error=%v", got, err)
	}
}

func TestLatestProtectionObservationHistoryRemainsRetained(t *testing.T) {
	t.Parallel()
	s := observationHistoryStore(t, 70949)
	got, err := s.listLatestProtectionProviderObservations(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("observations=%d error=%v", len(got), err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM protection_provider_observations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 70949 {
		t.Fatalf("retained observations=%d, want 70949", count)
	}
}

func TestBackupRollupConnectionWaitingHonoursDeadline(t *testing.T) {
	t.Parallel()
	s := observationHistoryStore(t, 1000)
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := s.ListRollups(ctx, recovery.ListPointsOptions{Kind: recovery.KindBackup}); err != context.DeadlineExceeded {
		t.Fatalf("pool wait error=%v, want deadline exceeded", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ListRollups(context.Background(), recovery.ListPointsOptions{Kind: recovery.KindBackup}); err != nil {
		t.Fatalf("rollups after releasing held connection: %v", err)
	}
}

func TestStoreProtectionPosturePublishesCanonicalLegacySubject(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC().Truncate(time.Second)
	stale, fresh := now.Add(-17*24*time.Hour), now.Add(-time.Hour)
	canonical := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, "estate-a", 101)
	legacy := unifiedresources.SourceSpecificID(unifiedresources.ResourceTypeSystemContainer, unifiedresources.SourceProxmox, "estate-a:old-node:101")
	observation, err := recovery.NewProtectionProviderObservation(recovery.ProviderProxmoxPVE, "pve-backup-enumeration", "estate-a", recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, false, now, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertProtectionProviderObservations(context.Background(), []recovery.ProtectionProviderObservation{observation}); err != nil {
		t.Fatal(err)
	}
	points := []recovery.RecoveryPoint{
		{ID: "pve-backup:old", Provider: recovery.ProviderProxmoxPVE, ProviderScope: "estate-a", Kind: recovery.KindBackup, Mode: recovery.ModeLocal, Outcome: recovery.OutcomeSuccess, CompletedAt: &stale, SubjectResourceID: canonical},
		{ID: "pve-backup:fresh", Provider: recovery.ProviderProxmoxPVE, ProviderScope: "estate-a", Kind: recovery.KindBackup, Mode: recovery.ModeLocal, Outcome: recovery.OutcomeSuccess, CompletedAt: &fresh, SubjectResourceID: legacy, SubjectRef: &recovery.ExternalRef{Type: "proxmox-lxc", ID: "estate-a:old-node:101", Namespace: "estate-a"}},
	}
	if err := store.UpsertPoints(context.Background(), points); err != nil {
		t.Fatal(err)
	}
	for _, q := range []recovery.ProtectionPostureQuery{{SubjectResourceIDs: []string{canonical}}, {State: recovery.ProtectionStateProtected}} {
		got, total, err := store.ListProtectionPostures(context.Background(), q)
		if err != nil || total != 1 || len(got) != 1 {
			t.Fatalf("postures total=%d len=%d err=%v", total, len(got), err)
		}
		p := got[0]
		if p.SubjectResourceID != canonical || p.State != recovery.ProtectionStateProtected || p.LastSuccessfulPointAt == nil || !p.LastSuccessfulPointAt.Equal(fresh) {
			t.Fatalf("legacy point forked canonical posture: %+v", p)
		}
	}
	attention, total, err := store.ListProtectionPostures(context.Background(), recovery.ProtectionPostureQuery{State: recovery.ProtectionStateAttention})
	if err != nil || total != 0 || len(attention) != 0 {
		t.Fatalf("obsolete attention posture remains: %+v total=%d err=%v", attention, total, err)
	}
}

// A partial collection persists which scope it could not read, and a point it
// re-read keeps its standing while one it only retained does not.
func TestStoreProtectionPostureKeepsReReadPointsUnderPartialCollection(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Millisecond)
	backupTime := now.Add(-time.Hour)
	point := recovery.RecoveryPoint{
		ID:                "pve-backup:cluster:archive:vm-100",
		Provider:          recovery.ProviderProxmoxPVE,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeLocal,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &backupTime,
		SubjectResourceID: "resource:vm-100",
		ProviderScope:     "cluster",
	}
	unread := []recovery.ProtectionUnreadScope{{
		Kind:    recovery.ProtectionUnreadScopeStorage,
		Node:    "delly",
		Storage: "pbs-energy-offsite",
	}}
	collect := func(at time.Time, reRead bool) {
		t.Helper()
		observation, err := recovery.NewProtectionProviderObservation(
			recovery.ProviderProxmoxPVE, "pve-backup-enumeration", "cluster",
			recovery.OutcomeWarning, recovery.ProtectionHistoryPartial,
			operationaltrust.EvidencePermissionsUnknown, false, at, at, nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		if reRead {
			evidence, err := recovery.NewRecoveryPointEvidence(point, "pve-storage-backup-inventory", at)
			if err != nil {
				t.Fatal(err)
			}
			read := point
			read.Evidence = evidence
			if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{read}); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.UpsertProtectionProviderObservations(
			ctx,
			[]recovery.ProtectionProviderObservation{observation.WithUnreadScopes(unread)},
		); err != nil {
			t.Fatal(err)
		}
	}
	posture := func() recovery.ProtectionPosture {
		t.Helper()
		got, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
			SubjectResourceIDs: []string{"resource:vm-100"},
		})
		if err != nil || len(got) != 1 {
			t.Fatalf("ListProtectionPostures() = %d, %v", len(got), err)
		}
		return got[0]
	}

	collect(now, true)
	got := posture()
	if got.State != recovery.ProtectionStateProtected || got.Coverage != recovery.ProtectionCoveragePartial {
		t.Fatalf("re-read point under partial collection = %s/%s, want protected/partial: %+v", got.State, got.Coverage, got)
	}
	if len(got.ProviderStates) != 1 || len(got.ProviderStates[0].UnreadScopes) != 1 ||
		got.ProviderStates[0].UnreadScopes[0] != unread[0] {
		t.Fatalf("unread scopes did not survive persistence: %+v", got.ProviderStates)
	}
	if !strings.Contains(got.Explanation, "pbs-energy-offsite on delly") {
		t.Fatalf("explanation does not name the unread storage: %q", got.Explanation)
	}

	collect(now.Add(time.Minute), false)
	if got := posture(); got.State != recovery.ProtectionStateAttention {
		t.Fatalf("retained point the latest collection did not read = %s, want attention", got.State)
	}
}

// A guest with its own backup keeps its verdict; one that only might own a
// backup reads unknown, on both read paths, until the evidence settles (#2681).
func TestStoreUnsettledBackupReadsUnknownUntilSettled(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Millisecond)
	observed := now.Add(-time.Minute)
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"Home",
		recovery.OutcomeUnknown,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		observed,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(ctx, []recovery.ProtectionProviderObservation{observation}); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	taskTime := now.Add(-time.Hour)
	backupTime := now.Add(-time.Hour)
	points := []recovery.RecoveryPoint{
		{
			ID: "pve-task:web1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
			Outcome: recovery.OutcomeSuccess, CompletedAt: &taskTime, SubjectResourceID: "resource:web1", ProviderScope: "Home",
		},
		{
			ID: "pve-backup:owned", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindBackup, Mode: recovery.ModeLocal,
			Outcome: recovery.OutcomeSuccess, CompletedAt: &backupTime, SubjectResourceID: "resource:owned", ProviderScope: "Home",
		},
	}
	if err := store.UpsertPoints(ctx, points); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}
	read := func(id string) recovery.ProtectionPosture {
		t.Helper()
		postures, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{SubjectResourceIDs: []string{id}, Page: 1, Limit: 1})
		if err != nil || len(postures) != 1 {
			t.Fatalf("ListProtectionPostures(%s) = %v, %v", id, postures, err)
		}
		return postures[0]
	}
	stored := func(state recovery.ProtectionState) []recovery.ProtectionPosture {
		t.Helper()
		postures, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{State: state, Page: 1, Limit: 10})
		if err != nil {
			t.Fatalf("ListProtectionPostures(%s) error = %v", state, err)
		}
		return postures
	}
	if got := read("resource:web1"); got.State != recovery.ProtectionStateUnprotected {
		t.Fatalf("before any snapshot: state = %s, want unprotected", got.State)
	}

	if err := store.UpdateUnsettledProtectionSubjects(ctx, "shared-pbs", []string{"resource:web1", "resource:owned"}, []string{"resource:web1", "resource:owned"}); err != nil {
		t.Fatalf("UpdateUnsettledProtectionSubjects() error = %v", err)
	}
	got := read("resource:web1")
	if got.State != recovery.ProtectionStateUnknown || got.Reason != recovery.ProtectionReasonNoHistory || got.Coverage != recovery.ProtectionCoverageUnknown {
		t.Fatalf("unsettled guest = %s/%s/%s, want unknown/no-history/unknown", got.State, got.Reason, got.Coverage)
	}
	if !strings.Contains(got.Explanation, "cannot tell which guest") {
		t.Fatalf("explanation = %q", got.Explanation)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("qualified posture is invalid: %v", err)
	}
	if owned := read("resource:owned"); owned.State == recovery.ProtectionStateUnknown {
		t.Fatalf("a guest with its own backup must keep its verdict, got %s", owned.State)
	}
	if rows := stored(recovery.ProtectionStateUnprotected); len(rows) != 0 {
		t.Fatalf("materialized unprotected rows = %d, want 0", len(rows))
	}

	// Another connection's empty answer leaves this one's standing.
	if err := store.UpdateUnsettledProtectionSubjects(ctx, "other-pbs", []string{"resource:web1"}, nil); err != nil {
		t.Fatalf("UpdateUnsettledProtectionSubjects(other) error = %v", err)
	}
	if got := read("resource:web1"); got.State != recovery.ProtectionStateUnknown {
		t.Fatalf("after another connection's empty answer: state = %s, want unknown", got.State)
	}

	// A collection that could not evaluate this guest has no answer for it.
	if err := store.UpdateUnsettledProtectionSubjects(ctx, "shared-pbs", []string{"resource:owned"}, nil); err != nil {
		t.Fatalf("UpdateUnsettledProtectionSubjects(not evaluated) error = %v", err)
	}
	if got := read("resource:web1"); got.State != recovery.ProtectionStateUnknown {
		t.Fatalf("guest not evaluated: state = %s, want its last answer, unknown", got.State)
	}

	if err := store.UpdateUnsettledProtectionSubjects(ctx, "shared-pbs", []string{"resource:web1"}, nil); err != nil {
		t.Fatalf("UpdateUnsettledProtectionSubjects(clear) error = %v", err)
	}
	if got := read("resource:web1"); got.State != recovery.ProtectionStateUnprotected {
		t.Fatalf("once settled elsewhere: state = %s, want unprotected", got.State)
	}
	if rows := stored(recovery.ProtectionStateUnprotected); len(rows) != 1 {
		t.Fatalf("materialized unprotected rows after settling = %d, want 1", len(rows))
	}
}

func TestStoreUnsettledBackupSurvivesRestartAndFollowsItsConnection(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "recovery.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Millisecond)
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE,
		"pve-backup-enumeration",
		"Home",
		recovery.OutcomeUnknown,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		false,
		now.Add(-time.Minute),
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(ctx, []recovery.ProtectionProviderObservation{observation}); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	taskTime := now.Add(-time.Hour)
	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{{
		ID: "pve-task:web1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
		Outcome: recovery.OutcomeSuccess, CompletedAt: &taskTime, SubjectResourceID: "resource:web1", ProviderScope: "Home",
	}}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}
	state := func(s *Store) recovery.ProtectionState {
		t.Helper()
		postures, _, err := s.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{SubjectResourceIDs: []string{"resource:web1"}, Page: 1, Limit: 1})
		if err != nil || len(postures) != 1 {
			t.Fatalf("ListProtectionPostures() = %v, %v", postures, err)
		}
		return postures[0].State
	}
	if err := store.UpdateUnsettledProtectionSubjects(ctx, "shared-pbs", []string{"resource:web1"}, []string{"resource:web1"}); err != nil {
		t.Fatalf("UpdateUnsettledProtectionSubjects() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := state(reopened); got != recovery.ProtectionStateUnknown {
		t.Fatalf("after restart: state = %s, want unknown", got)
	}
	if err := reopened.RetainUnsettledProtectionScopes(ctx, []string{"shared-pbs", "other-pbs"}); err != nil {
		t.Fatalf("RetainUnsettledProtectionScopes(kept) error = %v", err)
	}
	if got := state(reopened); got != recovery.ProtectionStateUnknown {
		t.Fatalf("connection still configured: state = %s, want unknown", got)
	}
	if err := reopened.RetainUnsettledProtectionScopes(ctx, []string{"other-pbs"}); err != nil {
		t.Fatalf("RetainUnsettledProtectionScopes(removed) error = %v", err)
	}
	if got := state(reopened); got != recovery.ProtectionStateUnprotected {
		t.Fatalf("connection removed: state = %s, want unprotected", got)
	}
}

// A posture write holds the store's one database connection while it reads the
// set. An update must not hold the set while it waits for that connection.
func TestStoreUnsettledUpdatesDoNotDeadlockAgainstPostureRefreshes(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	now := time.Now().UTC().Truncate(time.Millisecond)
	taskTime := now.Add(-time.Hour)
	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{{
		ID: "pve-task:web1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindOther, Mode: recovery.ModeLocal,
		Outcome: recovery.OutcomeSuccess, CompletedAt: &taskTime, SubjectResourceID: "resource:web1", ProviderScope: "Home",
	}}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}
	errs := make(chan error, 2)
	go func() {
		for i := 0; i < 200; i++ {
			unsettled := []string{"resource:web1"}
			if i%2 == 0 {
				unsettled = nil
			}
			if err := store.UpdateUnsettledProtectionSubjects(ctx, "shared-pbs", []string{"resource:web1"}, unsettled); err != nil {
				errs <- err
				return
			}
		}
		errs <- nil
	}()
	go func() {
		for i := 0; i < 200; i++ {
			if err := store.RefreshProtectionPostures(ctx, []string{"res:resource:web1"}); err != nil {
				errs <- err
				return
			}
		}
		errs <- nil
	}()
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent update and refresh: %v", err)
		}
	}
}

func TestStore_RefreshProtectionPosturesStreamsMultipleSubjectsAndClearsMissing(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	tOld := now.Add(-24 * time.Hour)
	tNew := now.Add(-1 * time.Hour)

	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{
		{
			ID: "pbs-a-old", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
			Outcome: recovery.OutcomeSuccess, StartedAt: &tOld, CompletedAt: &tOld, SubjectResourceID: "resource:alpha", ProviderScope: "pbs-1",
		},
		{
			ID: "pbs-a-new", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
			Outcome: recovery.OutcomeSuccess, StartedAt: &tNew, CompletedAt: &tNew, SubjectResourceID: "resource:alpha", ProviderScope: "pbs-1",
		},
		{
			ID: "pbs-b-new", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
			Outcome: recovery.OutcomeFailed, StartedAt: &tNew, CompletedAt: &tNew, SubjectResourceID: "resource:beta", ProviderScope: "pbs-1",
		},
	}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	// Delete beta's points directly and refresh both keys plus an absent key.
	if _, err := store.db.ExecContext(ctx, `DELETE FROM recovery_points WHERE subject_resource_id = 'resource:beta'`); err != nil {
		t.Fatalf("DELETE beta points error = %v", err)
	}
	if err := store.RefreshProtectionPostures(ctx, []string{"res:resource:alpha", "res:resource:beta", "res:resource:missing"}); err != nil {
		t.Fatalf("RefreshProtectionPostures() error = %v", err)
	}

	postures, total, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{Page: 1, Limit: 20})
	if err != nil {
		t.Fatalf("ListProtectionPostures() error = %v", err)
	}
	if total != 1 || len(postures) != 1 || postures[0].SubjectResourceID != "resource:alpha" {
		t.Fatalf("ListProtectionPostures() = %+v (total=%d), want only resource:alpha", postures, total)
	}

	queried, queriedTotal, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
		SubjectResourceIDs: []string{"resource:alpha", "resource:beta"},
	})
	if err != nil {
		t.Fatalf("ListProtectionPostures(subject filter) error = %v", err)
	}
	if queriedTotal != 2 || len(queried) != 2 {
		t.Fatalf("subject-filtered postures = %d/%d, want 2/2", len(queried), queriedTotal)
	}
	if queried[0].SubjectResourceID != "resource:alpha" || queried[0].LastSuccessfulPointAt == nil || !queried[0].LastSuccessfulPointAt.Equal(tNew) {
		t.Fatalf("alpha posture = %+v, want LastSuccessfulPointAt=%v", queried[0], tNew)
	}
	if queried[1].SubjectResourceID != "resource:beta" || queried[1].State != recovery.ProtectionStateUnknown {
		t.Fatalf("beta posture = %+v, want unknown after point removal", queried[1])
	}
}

func TestStore_ForEachProtectionPointGroupSkipsDetailsWhenProviderScopePresent(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	tBackup := now.Add(-30 * time.Minute)

	scopedPoint := recovery.RecoveryPoint{
		ID:                "pbs:scoped",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		StartedAt:         &tBackup,
		CompletedAt:       &tBackup,
		SubjectResourceID: "resource:scoped",
		ProviderScope:     "pbs-1",
		RepositoryRef:     &recovery.ExternalRef{Type: "pbs-datastore", ID: "pbs-1:store1", Namespace: "pbs-1"},
		Details:           map[string]any{"comment": "large-unused-payload", "files": []string{"a", "b", "c"}},
	}
	ev, err := recovery.NewRecoveryPointEvidence(scopedPoint, "pbs-inventory", now)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	scopedPoint.Evidence = ev

	legacyPoint := recovery.RecoveryPoint{
		ID:                "pve:legacy-empty-scope",
		Provider:          recovery.ProviderProxmoxPVE,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeLocal,
		Outcome:           recovery.OutcomeSuccess,
		StartedAt:         &tBackup,
		CompletedAt:       &tBackup,
		SubjectResourceID: "resource:legacy",
		Details:           map[string]any{"instance": "pve-cluster-a"},
	}

	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{scopedPoint, legacyPoint}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}
	// Simulate a legacy row persisted before provider_scope was populated.
	if _, err := store.db.ExecContext(ctx, `UPDATE recovery_points SET provider_scope = '' WHERE id = 'pve:legacy-empty-scope'`); err != nil {
		t.Fatalf("UPDATE legacy provider_scope error = %v", err)
	}

	gotByKey := make(map[string][]recovery.RecoveryPoint)
	if err := store.forEachProtectionPointGroup(ctx, []string{"res:resource:scoped", "res:resource:legacy"}, func(key string, points []recovery.RecoveryPoint) error {
		gotByKey[key] = append([]recovery.RecoveryPoint(nil), points...)
		return nil
	}); err != nil {
		t.Fatalf("forEachProtectionPointGroup() error = %v", err)
	}

	scopedGot := gotByKey["res:resource:scoped"]
	if len(scopedGot) != 1 {
		t.Fatalf("scoped points len = %d, want 1", len(scopedGot))
	}
	if scopedGot[0].Details != nil || scopedGot[0].RepositoryRef != nil {
		t.Fatalf("expected Details and RepositoryRef to be skipped when provider_scope is set, got details=%v repoRef=%v", scopedGot[0].Details, scopedGot[0].RepositoryRef)
	}
	if scopedGot[0].Evidence == nil || scopedGot[0].Evidence.ID != ev.ID ||
		scopedGot[0].Evidence.Source.Collector != "pbs-inventory" ||
		scopedGot[0].Evidence.Source.Provider != string(recovery.ProviderProxmoxPBS) ||
		!scopedGot[0].Evidence.IngestedAt.Equal(now) {
		t.Fatalf("evidence projection mismatch: got %+v, want ID=%q collector=pbs-inventory ingestedAt=%v", scopedGot[0].Evidence, ev.ID, now)
	}

	legacyGot := gotByKey["res:resource:legacy"]
	if len(legacyGot) != 1 {
		t.Fatalf("legacy points len = %d, want 1", len(legacyGot))
	}
	if scope := recovery.ProviderScopeForPoint(legacyGot[0]); scope != "pve-cluster-a" {
		t.Fatalf("legacy ProviderScopeForPoint() = %q, want pve-cluster-a", scope)
	}
}

func TestStore_ListProtectionPosturesWithCoverageExclusions(t *testing.T) {
	t.Parallel()

	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	recent := now.Add(-1 * time.Hour)
	verified := true

	obs, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS, "pbs-backup-enumeration", "pbs-1",
		recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient, true, now, now, nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(ctx, []recovery.ProtectionProviderObservation{obs}); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	point := recovery.RecoveryPoint{
		ID: "pbs:vm-backed-excluded", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup,
		Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, StartedAt: &recent, CompletedAt: &recent,
		Verified: &verified, SubjectResourceID: "resource:backed-excluded", ProviderScope: "pbs-1",
	}
	ev, err := recovery.NewRecoveryPointEvidence(point, "pbs-backup-enumeration", now)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	point.Evidence = ev
	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	excluded := map[string]struct{}{
		"resource:backed-excluded":   {},
		"resource:unbacked-excluded": {},
	}

	// Requested-ID batch: both excluded resources report State=excluded while backed-excluded keeps backup evidence.
	batch, total, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
		SubjectResourceIDs:  []string{"resource:backed-excluded", "resource:unbacked-excluded", "resource:ordinary-unbacked"},
		ExcludedResourceIDs: excluded,
	})
	if err != nil || total != 3 || len(batch) != 3 {
		t.Fatalf("batch query = (%+v, %d, %v), want 3", batch, total, err)
	}
	past, total, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
		ExcludedResourceIDs: excluded, Page: math.MaxInt/100 + 2, Limit: 100,
	})
	if err != nil || total != 1 || len(past) != 0 {
		t.Fatalf("page past the end = (%+v, %d, %v), want no rows of 1", past, total, err)
	}
	byID := make(map[string]recovery.ProtectionPosture, len(batch))
	for _, p := range batch {
		byID[p.SubjectResourceID] = p
	}
	if p := byID["resource:backed-excluded"]; p.State != recovery.ProtectionStateExcluded || p.Reason != recovery.ProtectionReasonExcluded || p.LastSuccessfulPointAt == nil || len(p.ProviderStates) != 1 {
		t.Fatalf("backed-excluded posture = %+v, want excluded with preserved evidence", p)
	}
	if p := byID["resource:unbacked-excluded"]; p.State != recovery.ProtectionStateExcluded || p.Reason != recovery.ProtectionReasonExcluded {
		t.Fatalf("unbacked-excluded posture = %+v, want excluded", p)
	}
	if p := byID["resource:ordinary-unbacked"]; p.State != recovery.ProtectionStateUnknown {
		t.Fatalf("ordinary-unbacked posture = %+v, want unknown", p)
	}

	// Unfiltered state=protected query must omit backed-excluded; state=excluded must return it.
	protRows, protTotal, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
		ExcludedResourceIDs: excluded,
		State:               recovery.ProtectionStateProtected,
		Page:                1,
		Limit:               20,
	})
	if err != nil || protTotal != 0 || len(protRows) != 0 {
		t.Fatalf("protected filtered query = (%+v, %d, %v), want 0", protRows, protTotal, err)
	}
	exclRows, exclTotal, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{
		ExcludedResourceIDs: excluded,
		State:               recovery.ProtectionStateExcluded,
		Page:                1,
		Limit:               20,
	})
	if err != nil || exclTotal != 1 || len(exclRows) != 1 || exclRows[0].SubjectResourceID != "resource:backed-excluded" {
		t.Fatalf("excluded filtered query = (%+v, %d, %v), want [resource:backed-excluded]", exclRows, exclTotal, err)
	}
}

// Backups of one guest can sit under a retired subject key next to its current
// one: startup re-keys only a bounded number of old rows. Both groups name the
// same guest, and that must not stop the postures of every guest in the batch.
func TestStoreProtectionPosturePrefersCurrentKeyOverRetiredOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	canonical := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, "estate-a", 101)
	legacy := unifiedresources.SourceSpecificID(unifiedresources.ResourceTypeSystemContainer, unifiedresources.SourceProxmox, "estate-a:old-node:101")
	currentKey := "res:" + canonical

	// The retired key can sort on either side of the current one.
	for name, retiredKey := range map[string]string{"retired first": "res:!" + legacy, "retired last": "res:~" + legacy} {
		t.Run(name, func(t *testing.T) {
			store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()

			now := time.Now().UTC().Truncate(time.Second)
			old, fresh := now.Add(-17*24*time.Hour), now.Add(-time.Hour)
			ref := &recovery.ExternalRef{Type: "proxmox-lxc", ID: "estate-a:old-node:101", Namespace: "estate-a"}
			point := func(id, subject string, ref *recovery.ExternalRef, at *time.Time) recovery.RecoveryPoint {
				return recovery.RecoveryPoint{
					ID: id, Provider: recovery.ProviderProxmoxPVE, ProviderScope: "estate-a", Kind: recovery.KindBackup,
					Mode: recovery.ModeLocal, Outcome: recovery.OutcomeSuccess, CompletedAt: at, SubjectResourceID: subject, SubjectRef: ref,
				}
			}
			if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{point("pve-backup:old", legacy, ref, &old)}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(`UPDATE recovery_points SET subject_key = ?`, retiredKey); err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(`UPDATE protection_postures SET subject_key = ?`, retiredKey); err != nil {
				t.Fatal(err)
			}

			if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{point("pve-backup:fresh", canonical, ref, &fresh)}); err != nil {
				t.Fatalf("new backup beside a retired key: %v", err)
			}
			if err := store.RefreshProtectionPostures(ctx, []string{retiredKey, currentKey}); err != nil {
				t.Fatalf("refresh both keys: %v", err)
			}
			if err := store.RefreshProtectionPostures(ctx, []string{retiredKey}); err != nil {
				t.Fatalf("refresh retired key: %v", err)
			}

			postures, total, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{})
			if err != nil || total != 1 || len(postures) != 1 {
				t.Fatalf("postures total=%d len=%d err=%v, want one", total, len(postures), err)
			}
			if at := postures[0].LastSuccessfulPointAt; at == nil || !at.Equal(fresh) {
				t.Fatalf("last successful backup = %v, want %v", at, fresh)
			}
		})
	}
}

// postureWriteHook is a context that runs hook once, when a posture refresh
// starts writing its first batch.
type postureWriteHook struct {
	context.Context
	once sync.Once
	hook func()
}

func (c *postureWriteHook) Done() <-chan struct{} {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for more := true; more; {
		var frame runtime.Frame
		frame, more = frames.Next()
		if strings.HasSuffix(frame.Function, ".writePreparedProtectionPostures") {
			c.once.Do(c.hook)
			break
		}
	}
	return c.Context.Done()
}

// A refresh of many guests runs in batches. Another connection's answer that
// arrives between two of them must not be undone by the batches that follow.
func TestStoreProtectionPostureKeepsNewerConcurrentRefresh(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	fresh := now.Add(-time.Hour)
	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{{
		ID: "pbs-backup:web1", Provider: recovery.ProviderProxmoxPBS, ProviderScope: "pbs-main", Kind: recovery.KindBackup,
		Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, CompletedAt: &fresh, SubjectResourceID: "zz-web1",
	}}); err != nil {
		t.Fatal(err)
	}
	observation, err := recovery.NewProtectionProviderObservation(recovery.ProviderProxmoxPBS, "pbs-backup-enumeration", "pbs-main", recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete, operationaltrust.EvidencePermissionsSufficient, false, now, now, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Guests of the earlier batches; the one with a backup is refreshed last.
	keys := make([]string, 0, 10*protectionRefreshChunkSize+1)
	for i := 0; i < 10*protectionRefreshChunkSize; i++ {
		keys = append(keys, fmt.Sprintf("res:guest-%05d", i))
	}
	keys = append(keys, "res:zz-web1")

	observed := make(chan error, 1)
	large := &postureWriteHook{Context: ctx, hook: func() {
		go func() {
			observed <- store.UpsertProtectionProviderObservations(ctx, []recovery.ProtectionProviderObservation{observation})
		}()
	}}
	if err := store.RefreshProtectionPostures(large, keys); err != nil {
		t.Fatal(err)
	}
	if err := <-observed; err != nil {
		t.Fatal(err)
	}

	postures, _, err := store.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{})
	if err != nil || len(postures) != 1 {
		t.Fatalf("postures = %+v err=%v, want one", postures, err)
	}
	if postures[0].State != recovery.ProtectionStateProtected {
		t.Fatalf("stored state = %q, want %q from the newer observation", postures[0].State, recovery.ProtectionStateProtected)
	}
}
