package unifiedresources

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	_ "modernc.org/sqlite"
)

var testHookBeforeReadOnlySQLiteRead func(path string)

// ErrReadOnlyStore is returned when a caller attempts to mutate through a
// read-only resource store handle.
var ErrReadOnlyStore = errors.New("unified resource store is read-only")

// ReadOnlyResourceStore exposes only read queries over a resource store.
// Returning this interface backed by an opaque wrapper ensures neither warm
// cache hits nor borrowed writer handles can invoke mutating methods.
type ReadOnlyResourceStore interface {
	GetLinks() ([]ResourceLink, error)
	GetExclusions() ([]ResourceExclusion, error)
	ListResourceIdentityPins() ([]ResourceIdentityPin, error)
	ResourceHistoryIDs(resourceID string) ([]string, error)
	GetRecentChanges(canonicalID string, since time.Time, limit int) ([]ResourceChange, error)
	GetRecentChangesFiltered(canonicalID string, since time.Time, limit int, filters ResourceChangeFilters) ([]ResourceChange, error)
	CountRecentChanges(canonicalID string, since time.Time) (int, error)
	CountRecentChangesFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (int, error)
	CountRecentChangesByKind(canonicalID string, since time.Time) (map[ChangeKind]int, error)
	CountRecentChangesByKindFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeKind]int, error)
	CountRecentChangesBySourceType(canonicalID string, since time.Time) (map[ChangeSourceType]int, error)
	CountRecentChangesBySourceTypeFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceType]int, error)
	CountRecentChangesBySourceAdapter(canonicalID string, since time.Time) (map[ChangeSourceAdapter]int, error)
	CountRecentChangesBySourceAdapterFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceAdapter]int, error)
	GetActionAudit(actionID string) (ActionAuditRecord, bool, error)
	GetActionAuditByRequest(req ActionRequest, origin *ActionOrigin) (ActionAuditRecord, bool, error)
	GetActionAudits(canonicalID string, since time.Time, limit int) ([]ActionAuditRecord, error)
	GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]ActionLifecycleEvent, error)
	GetActionDispatchAttempt(actionID string) (ActionDispatchAttempt, bool, error)
	GetActionDispatchReceipt(attemptID string) (ActionDispatchReceipt, bool, error)
	GetActionAuditsByStates(states []ActionState, limit int) ([]ActionAuditRecord, error)
	GetPendingActionAudits(limit int) ([]ActionAuditRecord, error)
	GetExportAudits(since time.Time, limit int) ([]ExportAuditRecord, error)
	GetResourceOperatorState(canonicalID string) (ResourceOperatorState, bool, error)
	ListResourceOperatorStates() ([]ResourceOperatorState, error)
	GetLoopReport(reportID string) (LoopReport, bool, error)
	ListLoopReportsForResource(reportType LoopReportType, canonicalID string, limit int) ([]LoopReport, error)
	FindLoopReportByWindow(reportType LoopReportType, canonicalID string, windowEndedAt time.Time) (LoopReport, bool, error)
	Close() error
}

type readOnlyResourceStore struct {
	inner     ResourceStore
	closeNoOp bool
}

// NewReadOnlyResourceStore wraps a live ResourceStore in a strictly read-only
// view whose Close is a no-op (for cached stores whose lifecycle is managed by
// the caller's release callback).
func NewReadOnlyResourceStore(inner ResourceStore) ReadOnlyResourceStore {
	if inner == nil {
		return nil
	}
	return &readOnlyResourceStore{inner: inner, closeNoOp: true}
}

func (r *readOnlyResourceStore) GetLinks() ([]ResourceLink, error) { return r.inner.GetLinks() }
func (r *readOnlyResourceStore) GetExclusions() ([]ResourceExclusion, error) {
	return r.inner.GetExclusions()
}
func (r *readOnlyResourceStore) ListResourceIdentityPins() ([]ResourceIdentityPin, error) {
	return r.inner.ListResourceIdentityPins()
}
func (r *readOnlyResourceStore) ResourceHistoryIDs(resourceID string) ([]string, error) {
	return r.inner.ResourceHistoryIDs(resourceID)
}
func (r *readOnlyResourceStore) GetRecentChanges(canonicalID string, since time.Time, limit int) ([]ResourceChange, error) {
	return r.inner.GetRecentChanges(canonicalID, since, limit)
}
func (r *readOnlyResourceStore) GetRecentChangesFiltered(canonicalID string, since time.Time, limit int, filters ResourceChangeFilters) ([]ResourceChange, error) {
	return r.inner.GetRecentChangesFiltered(canonicalID, since, limit, filters)
}
func (r *readOnlyResourceStore) CountRecentChanges(canonicalID string, since time.Time) (int, error) {
	return r.inner.CountRecentChanges(canonicalID, since)
}
func (r *readOnlyResourceStore) CountRecentChangesFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (int, error) {
	return r.inner.CountRecentChangesFiltered(canonicalID, since, filters)
}
func (r *readOnlyResourceStore) CountRecentChangesByKind(canonicalID string, since time.Time) (map[ChangeKind]int, error) {
	return r.inner.CountRecentChangesByKind(canonicalID, since)
}
func (r *readOnlyResourceStore) CountRecentChangesByKindFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeKind]int, error) {
	return r.inner.CountRecentChangesByKindFiltered(canonicalID, since, filters)
}
func (r *readOnlyResourceStore) CountRecentChangesBySourceType(canonicalID string, since time.Time) (map[ChangeSourceType]int, error) {
	return r.inner.CountRecentChangesBySourceType(canonicalID, since)
}
func (r *readOnlyResourceStore) CountRecentChangesBySourceTypeFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceType]int, error) {
	return r.inner.CountRecentChangesBySourceTypeFiltered(canonicalID, since, filters)
}
func (r *readOnlyResourceStore) CountRecentChangesBySourceAdapter(canonicalID string, since time.Time) (map[ChangeSourceAdapter]int, error) {
	return r.inner.CountRecentChangesBySourceAdapter(canonicalID, since)
}
func (r *readOnlyResourceStore) CountRecentChangesBySourceAdapterFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceAdapter]int, error) {
	return r.inner.CountRecentChangesBySourceAdapterFiltered(canonicalID, since, filters)
}
func (r *readOnlyResourceStore) GetActionAudit(actionID string) (ActionAuditRecord, bool, error) {
	return r.inner.GetActionAudit(actionID)
}
func (r *readOnlyResourceStore) GetActionAuditByRequest(req ActionRequest, origin *ActionOrigin) (ActionAuditRecord, bool, error) {
	return r.inner.GetActionAuditByRequest(req, origin)
}
func (r *readOnlyResourceStore) GetActionAudits(canonicalID string, since time.Time, limit int) ([]ActionAuditRecord, error) {
	return r.inner.GetActionAudits(canonicalID, since, limit)
}
func (r *readOnlyResourceStore) GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]ActionLifecycleEvent, error) {
	return r.inner.GetActionLifecycleEvents(actionID, since, limit)
}
func (r *readOnlyResourceStore) GetActionDispatchAttempt(actionID string) (ActionDispatchAttempt, bool, error) {
	return r.inner.GetActionDispatchAttempt(actionID)
}
func (r *readOnlyResourceStore) GetActionDispatchReceipt(attemptID string) (ActionDispatchReceipt, bool, error) {
	return r.inner.GetActionDispatchReceipt(attemptID)
}
func (r *readOnlyResourceStore) GetActionAuditsByStates(states []ActionState, limit int) ([]ActionAuditRecord, error) {
	return r.inner.GetActionAuditsByStates(states, limit)
}
func (r *readOnlyResourceStore) GetPendingActionAudits(limit int) ([]ActionAuditRecord, error) {
	return r.inner.GetPendingActionAudits(limit)
}
func (r *readOnlyResourceStore) GetExportAudits(since time.Time, limit int) ([]ExportAuditRecord, error) {
	return r.inner.GetExportAudits(since, limit)
}
func (r *readOnlyResourceStore) GetResourceOperatorState(canonicalID string) (ResourceOperatorState, bool, error) {
	return r.inner.GetResourceOperatorState(canonicalID)
}
func (r *readOnlyResourceStore) ListResourceOperatorStates() ([]ResourceOperatorState, error) {
	return r.inner.ListResourceOperatorStates()
}
func (r *readOnlyResourceStore) GetLoopReport(reportID string) (LoopReport, bool, error) {
	return r.inner.GetLoopReport(reportID)
}
func (r *readOnlyResourceStore) ListLoopReportsForResource(reportType LoopReportType, canonicalID string, limit int) ([]LoopReport, error) {
	return r.inner.ListLoopReportsForResource(reportType, canonicalID, limit)
}
func (r *readOnlyResourceStore) FindLoopReportByWindow(reportType LoopReportType, canonicalID string, windowEndedAt time.Time) (LoopReport, bool, error) {
	return r.inner.FindLoopReportByWindow(reportType, canonicalID, windowEndedAt)
}
func (r *readOnlyResourceStore) Close() error {
	if r.closeNoOp || r.inner == nil {
		return nil
	}
	return r.inner.Close()
}

// ResourceStore persists identity overrides and manual links.
type ResourceStore interface {
	AddLink(link ResourceLink) error
	AddExclusion(exclusion ResourceExclusion) error
	// TakeExclusion deletes the pair's exclusion, either way round, and
	// returns the row it deleted (false when the pair has none), so a newer
	// operator decision recorded outside this store (the agents API's node
	// link) replaces it, and the caller holds exactly what it replaced.
	TakeExclusion(resourceA, resourceB string) (ResourceExclusion, bool, error)
	// RestoreExclusion records an exclusion that TakeExclusion took away,
	// unless the pair has been decided since: it declines a pair that has an
	// exclusion in either order or a link at or after this exclusion's time, and
	// reports whether it recorded it. An older link row left alongside the
	// exclusion (older data, canonical-ID succession) is superseded by it, as
	// it was before the take.
	RestoreExclusion(exclusion ResourceExclusion) (bool, error)
	GetLinks() ([]ResourceLink, error)
	GetExclusions() ([]ResourceExclusion, error)
	// Identity pins keep canonical IDs for merged-source hosts stable across
	// restarts. See ResourceIdentityPin.
	UpsertResourceIdentityPins(pins []ResourceIdentityPin) error
	// ReplaceResourceIdentityPins writes each pin as its row's whole
	// content, clearing fields the pin leaves empty, where an upsert keeps
	// them. Strong-key conflicts resolve as for an upsert.
	ReplaceResourceIdentityPins(pins []ResourceIdentityPin) error
	ListResourceIdentityPins() ([]ResourceIdentityPin, error)
	RecordChange(change ResourceChange) error
	ResourceHistoryIDs(resourceID string) ([]string, error)
	GetRecentChanges(canonicalID string, since time.Time, limit int) ([]ResourceChange, error)
	GetRecentChangesFiltered(canonicalID string, since time.Time, limit int, filters ResourceChangeFilters) ([]ResourceChange, error)
	CountRecentChanges(canonicalID string, since time.Time) (int, error)
	CountRecentChangesFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (int, error)
	CountRecentChangesByKind(canonicalID string, since time.Time) (map[ChangeKind]int, error)
	CountRecentChangesByKindFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeKind]int, error)
	CountRecentChangesBySourceType(canonicalID string, since time.Time) (map[ChangeSourceType]int, error)
	CountRecentChangesBySourceTypeFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceType]int, error)
	CountRecentChangesBySourceAdapter(canonicalID string, since time.Time) (map[ChangeSourceAdapter]int, error)
	CountRecentChangesBySourceAdapterFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceAdapter]int, error)
	CreateActionAudit(record ActionAuditRecord, initialEvents []ActionLifecycleEvent) (ActionAuditRecord, bool, error)
	RecordActionAudit(record ActionAuditRecord) error
	GetActionAudit(actionID string) (ActionAuditRecord, bool, error)
	GetActionAuditByRequest(req ActionRequest, origin *ActionOrigin) (ActionAuditRecord, bool, error)
	GetActionAudits(canonicalID string, since time.Time, limit int) ([]ActionAuditRecord, error)
	RecordActionDecision(record ActionAuditRecord, event ActionLifecycleEvent) error
	RecordActionExpiry(record ActionAuditRecord, event ActionLifecycleEvent) error
	RecordActionExecutionStart(record ActionAuditRecord, event ActionLifecycleEvent) error
	RecordActionPolicyExecutionStart(record ActionAuditRecord, approvalEvent, executionEvent ActionLifecycleEvent) error
	RecordActionExecutionAdmission(record ActionAuditRecord, event ActionLifecycleEvent, attempt ActionDispatchAttempt) error
	RecordActionPolicyExecutionAdmission(record ActionAuditRecord, approvalEvent, executionEvent ActionLifecycleEvent, attempt ActionDispatchAttempt) error
	RecordActionExecutionResult(record ActionAuditRecord, event ActionLifecycleEvent) error
	RecordActionExecutionRefusal(record ActionAuditRecord, event ActionLifecycleEvent) error
	RecordActionLifecycleEvent(event ActionLifecycleEvent) error
	GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]ActionLifecycleEvent, error)
	GetActionDispatchAttempt(actionID string) (ActionDispatchAttempt, bool, error)
	GetActionDispatchReceipt(attemptID string) (ActionDispatchReceipt, bool, error)
	ClaimActionDispatch(actionID, owner string, now time.Time, lease time.Duration) (ActionDispatchAttempt, bool, error)
	MarkActionDispatchStarted(attemptID, owner string, now time.Time) (ActionDispatchAttempt, error)
	RecordActionDispatchReceipt(receipt ActionDispatchReceipt) (ActionDispatchAttempt, error)
	RecordActionDispatchCompletion(receipt ActionDispatchReceipt, record ActionAuditRecord, event ActionLifecycleEvent) error
	RecoverActionDispatch(actionID string, now time.Time) (ActionDispatchAttempt, bool, error)
	ExpireActionAudits(now time.Time, limit int) ([]ActionAuditRecord, error)
	GetActionAuditsByStates(states []ActionState, limit int) ([]ActionAuditRecord, error)
	GetPendingActionAudits(limit int) ([]ActionAuditRecord, error)
	RecordExportAudit(record ExportAuditRecord) error
	GetExportAudits(since time.Time, limit int) ([]ExportAuditRecord, error)
	// Operator-set per-resource state. See ResourceOperatorState.
	GetResourceOperatorState(canonicalID string) (ResourceOperatorState, bool, error)
	SetResourceOperatorState(state ResourceOperatorState) error
	ClearResourceOperatorState(canonicalID string) error
	// ListResourceOperatorStates returns every persisted operator-set
	// state row. Used by background loops (e.g. the maintenance
	// verification sentinel) that need to sweep the full set on each
	// tick. Order is implementation-defined; the caller sorts if it
	// cares.
	ListResourceOperatorStates() ([]ResourceOperatorState, error)
	// Loop reports — durable summaries written by background loops
	// (currently only the maintenance-verification sentinel).
	RecordLoopReport(report LoopReport) error
	GetLoopReport(reportID string) (LoopReport, bool, error)
	ListLoopReportsForResource(reportType LoopReportType, canonicalID string, limit int) ([]LoopReport, error)
	UpdateLoopReportUserOutcome(reportID string, outcome LoopReportUserOutcome, reviewedBy, note string, reviewedAt time.Time) error
	// FindLoopReportByWindow looks up an existing report by the
	// (type, scope, window-end) triple so the sentinel can dedupe
	// on each tick without scanning the whole table.
	FindLoopReportByWindow(reportType LoopReportType, canonicalID string, windowEndedAt time.Time) (LoopReport, bool, error)
	Close() error
}

// ActionAuditOriginReader is the optional origin-indexed lookup used by
// proposing surfaces to repair missed transition callbacks at read time. It is
// separate from ResourceStore so external/test stores that do not support
// broker-origin recovery remain source-compatible.
type ActionAuditOriginReader interface {
	GetLatestActionAuditByOrigin(surface, investigationID string) (ActionAuditRecord, bool, error)
}

// OperationalActionAuditOriginReader is the bounded origin lookup used by the
// Operational Trust attention read model. The operational record identifier is
// stable across resource observations, action retries, and process restarts.
type OperationalActionAuditOriginReader interface {
	GetLatestActionAuditByOperationalRecord(surface, operationalRecordID string) (ActionAuditRecord, bool, error)
}

// OperationalActionAuditOriginBatchReader resolves a bounded attention page
// in one indexed store read. Attention list rendering must not issue one
// action-audit query per item.
type OperationalActionAuditOriginBatchReader interface {
	GetLatestActionAuditsByOperationalRecords(surface string, operationalRecordIDs []string) (map[string]ActionAuditRecord, error)
}

// VerifiedActionAuditOriginReader owns the bounded, newest-first projection of
// actions whose postcondition was actually confirmed. Product surfaces such as
// Patrol receipts must filter origin and verification before applying their
// display limit; scanning a generic settled-action page can silently hide real
// verified work behind unrelated history.
type VerifiedActionAuditOriginReader interface {
	GetVerifiedActionAuditsByOrigins(surfaces []string, limit int) ([]ActionAuditRecord, error)
}

// PendingActionAuditReader owns the indexed operator queue for canonical
// actions awaiting a decision. Mobile and desktop clients must not reconstruct
// this queue from the retired command-approval store.
type PendingActionAuditReader interface {
	GetPendingActionAudits(limit int) ([]ActionAuditRecord, error)
}

// ResourceLink represents a manual merge.
type ResourceLink struct {
	ResourceA string
	ResourceB string
	PrimaryID string
	Reason    string
	CreatedBy string
	CreatedAt time.Time
}

// ResourceExclusion represents a manual split.
type ResourceExclusion struct {
	ResourceA string
	ResourceB string
	Reason    string
	CreatedBy string
	CreatedAt time.Time
}

// SQLiteResourceStore stores overrides in SQLite.
const maxColdReadOnlySQLiteBytes int64 = 128 * 1024 * 1024

// ErrReadOnlyStoreTooLarge is returned when a cold SQLite resource store exceeds
// the bounded in-memory read-only snapshot limit so callers can distinguish
// unavailable telemetry data from an absent store.
var ErrReadOnlyStoreTooLarge = errors.New("read-only resource store exceeds snapshot size limit")

// ErrReadOnlyStoreUnavailable is returned when a present SQLite resource store
// cannot be snapshotted safely without writing (for example due to an active
// external -wal/-journal sidecar or concurrent modification during copy).
// Callers must treat this as an unavailable/incomplete read, never as os.ErrNotExist.
var ErrReadOnlyStoreUnavailable = errors.New("read-only unified resource store snapshot unavailable")

// sqlitePathGate coordinates in-process writable handles (QueryService,
// internal/ai, internal/ai/chat) and strictly zero-write read-only handles per
// symlink-canonicalized database path so:
//   - active in-process writers are safely borrowed for read-only queries with
//     full WAL visibility and zero new files,
//   - cold snapshots read a verified quiescent file into an isolated in-memory
//     SQLite database via sqlite3_deserialize (never asserting immutable=1 on a
//     live on-disk file and never creating -wal/-shm/TMPDIR files),
//   - idle gates are evicted when the last holder/waiter releases,
//   - unrelated tenants/paths never block each other.
type sqlitePathGate struct {
	key           string
	refs          int
	mu            sync.Mutex
	cond          *sync.Cond
	openWriters   int
	activeWriters map[*SQLiteResourceStore]struct{}
	snapshotReads int
}

var (
	sqlitePathGatesMu sync.Mutex
	sqlitePathGates   = make(map[string]*sqlitePathGate)
)

func canonicalSQLiteGatePath(absPath string) string {
	clean := filepath.Clean(absPath)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	cur := clean
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
	}
}

func retainSQLitePathGate(absPath string) *sqlitePathGate {
	key := canonicalSQLiteGatePath(absPath)
	sqlitePathGatesMu.Lock()
	defer sqlitePathGatesMu.Unlock()
	gate := sqlitePathGates[key]
	if gate == nil {
		gate = &sqlitePathGate{
			key:           key,
			activeWriters: make(map[*SQLiteResourceStore]struct{}),
		}
		gate.cond = sync.NewCond(&gate.mu)
		sqlitePathGates[key] = gate
	}
	gate.refs++
	return gate
}

func releaseSQLitePathGate(gate *sqlitePathGate) {
	if gate == nil {
		return
	}
	sqlitePathGatesMu.Lock()
	defer sqlitePathGatesMu.Unlock()
	gate.refs--
	if gate.refs <= 0 {
		if cur := sqlitePathGates[gate.key]; cur == gate {
			delete(sqlitePathGates, gate.key)
		}
	}
}

func hasNonEmptySQLiteSidecar(path string) (bool, error) {
	for _, suffix := range []string{"-wal", "-journal"} {
		info, err := os.Stat(path + suffix)
		if err == nil {
			if !info.IsDir() && info.Size() > 0 {
				return true, nil
			}
			continue
		}
		if !os.IsNotExist(err) {
			return false, err
		}
	}
	return false, nil
}

func openDeserializedReadOnlySQLite(buf []byte) (*sql.DB, error) {
	// A cleanly checkpointed WAL database still carries format bytes (2, 2) at
	// offsets 18-19. Clear them to rollback-journal (1, 1) on our private RAM
	// copy so sqlite3_deserialize opens cleanly in :memory: without WAL sidecars.
	if len(buf) >= 20 && buf[18] == 2 && buf[19] == 2 {
		buf[18] = 1
		buf[19] = 1
	}
	db, err := pdb.OpenSQLite(":memory:?_pragma=query_only(1)")
	if err != nil {
		return nil, fmt.Errorf("open in-memory read-only resources db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("acquire in-memory read-only resources conn: %w", err)
	}
	type sqliteDeserializer interface {
		Deserialize([]byte) error
	}
	desErr := conn.Raw(func(driverConn any) error {
		d, ok := driverConn.(sqliteDeserializer)
		if !ok {
			return fmt.Errorf("sqlite driver does not support Deserialize")
		}
		return d.Deserialize(buf)
	})
	closeConnErr := conn.Close()
	if desErr != nil {
		_ = db.Close()
		return nil, fmt.Errorf("deserialize read-only resources db: %w", desErr)
	}
	if closeConnErr != nil {
		_ = db.Close()
		return nil, fmt.Errorf("release deserialized resources conn: %w", closeConnErr)
	}
	return db, nil
}

type SQLiteResourceStore struct {
	guestHistory                           proxmoxGuestHistory
	db                                     *sql.DB
	dbPath                                 string
	pathGate                               *sqlitePathGate
	borrowedFrom                           *SQLiteResourceStore
	borrowedReaders                        int
	readOnlySnapshot                       bool
	closeOnce                              sync.Once
	resourceChangesHasTimestamp            bool
	resourceChangesHasSource               bool
	resourceChangesObservedAtNeedsFallback bool
	resourceChangesMissingObservedAt       bool
	resourceChangesMissingOccurredAt       bool
	resourceChangesMissingSourceType       bool
	resourceChangesMissingSourceAdapter    bool
	resourceChangesMissingActor            bool
	resourceChangesMissingConfidence       bool
	resourceChangesMissingRelatedResources bool
	resourceChangesMissingMetadataJSON     bool
	resourceChangesMissingAliasTable       bool
	resourceChangesMissingSuccessionTable  bool
	resourceChangesMissingIdentitiesTable  bool
	mu                                     sync.Mutex

	// identityPinCache caches the (tiny) resource_identities table for
	// change-journal era expansion. Invalidated on pin upserts.
	identityPinMu    sync.Mutex
	identityPinCache []ResourceIdentityPin
	identityPinFresh bool

	// successionCache caches the canonical_id_successions table (old ID →
	// successor ID). It memoizes ApplyCanonicalIDSuccessions so steady-state
	// rebuild ticks re-declaring the same retired eras cost no SQL, and it
	// feeds change-journal era expansion for resources without identity pins
	// (Proxmox guests, record-declared successions).
	successionMu    sync.Mutex
	successionCache map[string]string
	successionFresh bool

	retentionStop     chan struct{}
	retentionDone     chan struct{}
	retentionStopOnce sync.Once
}

const (
	maxOrgIDLength     = 64
	defaultOrgID       = "default"
	resourceDBFileName = "unified_resources.db"
)

var resourceStoreOrgIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// NewSQLiteResourceStoreReadOnly opens an existing SQLite resource store in
// strictly read-only mode without creating directories, migrating legacy files,
// initializing schema, or backing up/recreating corrupt databases. If no DB
// file exists yet for orgID, it returns (nil, os.ErrNotExist).
func NewSQLiteResourceStoreReadOnly(dataDir, orgID string) (ReadOnlyResourceStore, error) {
	if dataDir == "" {
		dataDir = utils.GetDataDir()
	}
	resolvedOrgID, err := normalizeOrgID(orgID)
	if err != nil {
		return nil, err
	}
	path := resourceDBPath(dataDir, resolvedOrgID)
	chosenPath := ""
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			return nil, ErrReadOnlyStoreUnavailable
		}
		chosenPath = path
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if chosenPath == "" && resolvedOrgID != defaultOrgID && sanitizeOrgID(resolvedOrgID) == resolvedOrgID {
		legacyPath := filepath.Join(dataDir, "resources", legacyResourceStoreFileName(resolvedOrgID))
		if legacyPath != path {
			if info, err := os.Stat(legacyPath); err == nil {
				if info.IsDir() {
					return nil, ErrReadOnlyStoreUnavailable
				}
				chosenPath = legacyPath
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	}
	if chosenPath == "" {
		return nil, os.ErrNotExist
	}
	absChosen, err := filepath.Abs(chosenPath)
	if err != nil {
		return nil, fmt.Errorf("resolve read-only resources db path %q: %w", chosenPath, err)
	}
	// Resolve both directory and database-file symlinks to the canonical target
	// so sidecar (-wal/-journal) checks and file reads always inspect the real DB.
	chosenPath = canonicalSQLiteGatePath(absChosen)
	gate := retainSQLitePathGate(chosenPath)
	gate.mu.Lock()
	for len(gate.activeWriters) == 0 && gate.openWriters > 0 {
		gate.cond.Wait()
	}
	if len(gate.activeWriters) > 0 {
		var writer *SQLiteResourceStore
		for w := range gate.activeWriters {
			writer = w
			break
		}
		writer.borrowedReaders++
		gate.mu.Unlock()
		return &readOnlyResourceStore{
			inner: &SQLiteResourceStore{
				db:                                     writer.db,
				dbPath:                                 writer.dbPath,
				pathGate:                               gate,
				borrowedFrom:                           writer,
				resourceChangesHasTimestamp:            writer.resourceChangesHasTimestamp,
				resourceChangesHasSource:               writer.resourceChangesHasSource,
				resourceChangesObservedAtNeedsFallback: writer.resourceChangesObservedAtNeedsFallback,
				resourceChangesMissingObservedAt:       writer.resourceChangesMissingObservedAt,
				resourceChangesMissingOccurredAt:       writer.resourceChangesMissingOccurredAt,
				resourceChangesMissingSourceType:       writer.resourceChangesMissingSourceType,
				resourceChangesMissingSourceAdapter:    writer.resourceChangesMissingSourceAdapter,
				resourceChangesMissingActor:            writer.resourceChangesMissingActor,
				resourceChangesMissingConfidence:       writer.resourceChangesMissingConfidence,
				resourceChangesMissingRelatedResources: writer.resourceChangesMissingRelatedResources,
				resourceChangesMissingMetadataJSON:     writer.resourceChangesMissingMetadataJSON,
				resourceChangesMissingAliasTable:       writer.resourceChangesMissingAliasTable,
				resourceChangesMissingSuccessionTable:  writer.resourceChangesMissingSuccessionTable,
				resourceChangesMissingIdentitiesTable:  writer.resourceChangesMissingIdentitiesTable,
			},
		}, nil
	}
	// No in-process writer is open, opening, or closing on this canonical path.
	// Hold snapshotReads only while reading and verifying the quiescent file into
	// an isolated in-memory SQLite copy so writers never overlap the snapshot and
	// we never assert immutable=1 against a live on-disk file.
	gate.snapshotReads++
	gate.mu.Unlock()
	releaseSnapshotSlot := func() {
		gate.mu.Lock()
		gate.snapshotReads--
		gate.cond.Broadcast()
		gate.mu.Unlock()
		releaseSQLitePathGate(gate)
	}

	hasSidecar, sidecarErr := hasNonEmptySQLiteSidecar(chosenPath)
	if sidecarErr != nil {
		releaseSnapshotSlot()
		return nil, sidecarErr
	}
	if hasSidecar {
		releaseSnapshotSlot()
		return nil, ErrReadOnlyStoreUnavailable
	}

	if testHookBeforeReadOnlySQLiteRead != nil {
		testHookBeforeReadOnlySQLiteRead(chosenPath)
	}
	buf, beforeInfo, err := readRegularSQLiteSnapshotFile(chosenPath, maxColdReadOnlySQLiteBytes)
	if err != nil {
		releaseSnapshotSlot()
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrReadOnlyStoreUnavailable
		}
		return nil, err
	}
	if beforeInfo.Size() == 0 {
		releaseSnapshotSlot()
		return nil, ErrReadOnlyStoreUnavailable
	}
	afterInfo, err := os.Stat(chosenPath)
	if err != nil {
		releaseSnapshotSlot()
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrReadOnlyStoreUnavailable
		}
		return nil, err
	}
	hasSidecarAfter, sidecarErr := hasNonEmptySQLiteSidecar(chosenPath)
	if sidecarErr != nil {
		releaseSnapshotSlot()
		return nil, sidecarErr
	}
	if hasSidecarAfter ||
		!os.SameFile(beforeInfo, afterInfo) ||
		beforeInfo.Size() != afterInfo.Size() ||
		!beforeInfo.ModTime().Equal(afterInfo.ModTime()) ||
		int64(len(buf)) != afterInfo.Size() {
		releaseSnapshotSlot()
		return nil, ErrReadOnlyStoreUnavailable
	}
	// File snapshot is now completely in memory; release the per-path gate
	// before running queries so subsequent writers do not wait on read queries.
	releaseSnapshotSlot()

	db, err := openDeserializedReadOnlySQLite(buf)
	if err != nil {
		return nil, err
	}
	snap := &SQLiteResourceStore{db: db, dbPath: chosenPath, readOnlySnapshot: true}
	if err := snap.detectResourceChangesSchemaReadOnly(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &readOnlyResourceStore{inner: snap}, nil
}

// NewSQLiteResourceStore opens or creates the SQLite store.
func NewSQLiteResourceStore(dataDir, orgID string) (*SQLiteResourceStore, error) {
	if dataDir == "" {
		dataDir = utils.GetDataDir()
	}

	resolvedOrgID, err := normalizeOrgID(orgID)
	if err != nil {
		return nil, err
	}

	rawPath := resourceDBPath(dataDir, resolvedOrgID)
	path, err := filepath.Abs(rawPath)
	if err != nil {
		return nil, fmt.Errorf("resolve resources db path %q: %w", rawPath, err)
	}
	path = filepath.Clean(path)
	gate := retainSQLitePathGate(path)
	gate.mu.Lock()
	for gate.snapshotReads > 0 {
		gate.cond.Wait()
	}
	gate.openWriters++
	gate.mu.Unlock()
	publishedWriter := false
	defer func() {
		if !publishedWriter {
			gate.mu.Lock()
			gate.openWriters--
			gate.cond.Broadcast()
			gate.mu.Unlock()
			releaseSQLitePathGate(gate)
		}
	}()
	// Resource-store metadata can include user-authored links/exclusions; keep directory owner-only.
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("failed to create resources directory: %w", err)
	}

	// Backward compatibility: migrate non-default org stores from the legacy
	// shared-path naming scheme into tenant-scoped directories on first access.
	if resolvedOrgID != defaultOrgID {
		if err := migrateLegacyResourceStore(dataDir, resolvedOrgID, path); err != nil {
			return nil, err
		}
	}

	dsn := sqliteFileURI(path, url.Values{
		"_pragma": []string{
			"busy_timeout(30000)",
			"journal_mode(WAL)",
			"synchronous(NORMAL)",
			"foreign_keys(ON)",
			pdb.PageCachePragma,
			"auto_vacuum(INCREMENTAL)",
		},
	})

	db, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open resources db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	store := &SQLiteResourceStore{db: db, dbPath: path}
	if err := store.initSchema(); err != nil {
		wrappedInitErr := fmt.Errorf("initialize resource store schema for %q: %w", path, err)
		if !isCorruptionError(err) {
			if closeErr := db.Close(); closeErr != nil {
				return nil, errors.Join(
					wrappedInitErr,
					fmt.Errorf("close resources db %q after init failure: %w", path, closeErr),
				)
			}
			return nil, wrappedInitErr
		}

		log.Printf("[WARN] unified_resources: database %q appears corrupted (%v); backing up and recreating", path, err)
		if closeErr := db.Close(); closeErr != nil {
			return nil, errors.Join(
				wrappedInitErr,
				fmt.Errorf("close corrupted resources db %q: %w", path, closeErr),
			)
		}

		if backupErr := backupCorruptedDB(path); backupErr != nil {
			return nil, errors.Join(wrappedInitErr, fmt.Errorf("backup corrupted db %q: %w", path, backupErr))
		}

		db, err = pdb.OpenSQLite(dsn)
		if err != nil {
			return nil, fmt.Errorf("reopen resources db after corruption recovery: %w", err)
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)

		store = &SQLiteResourceStore{db: db, dbPath: path}
		if err := store.initSchema(); err != nil {
			if closeErr := db.Close(); closeErr != nil {
				return nil, errors.Join(
					fmt.Errorf("initialize resource store schema for %q after recovery: %w", path, err),
					fmt.Errorf("close resources db %q after post-recovery init failure: %w", path, closeErr),
				)
			}
			return nil, fmt.Errorf("initialize resource store schema for %q after recovery: %w", path, err)
		}
		log.Printf("[INFO] unified_resources: database %q recreated successfully after corruption recovery", path)
	}
	store.pathGate = gate
	store.migrateAutoVacuum()
	store.retentionStop, store.retentionDone = store.startRetentionLoop()
	gate.mu.Lock()
	gate.activeWriters[store] = struct{}{}
	publishedWriter = true
	gate.cond.Broadcast()
	gate.mu.Unlock()
	return store, nil
}

// isCorruptionError reports whether the init error indicates a corrupted
// database that warrants a delete-and-recreate recovery.
func isCorruptionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "malformed") ||
		strings.Contains(msg, "database disk image") ||
		strings.Contains(msg, "file is not a database") ||
		strings.Contains(msg, "database is not a database")
}

// backupCorruptedDB renames the corrupted database and its sidecar files
// (WAL, SHM) to *.corrupted so a fresh database can be created in their place.
func backupCorruptedDB(path string) error {
	suffix := fmt.Sprintf(".corrupted.%d", time.Now().Unix())
	sidecars := []string{path, path + "-wal", path + "-shm"}
	for _, f := range sidecars {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		if err := os.Rename(f, f+suffix); err != nil {
			return fmt.Errorf("rename %q: %w", f, err)
		}
	}
	return nil
}

func normalizeOrgID(orgID string) (string, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return defaultOrgID, nil
	}
	if orgID == defaultOrgID {
		return defaultOrgID, nil
	}
	if !isValidResourceStoreOrgID(orgID) {
		return "", fmt.Errorf("invalid organization ID: %s", orgID)
	}
	return orgID, nil
}

func isValidResourceStoreOrgID(orgID string) bool {
	if orgID == "" || orgID == "." || orgID == ".." {
		return false
	}
	if filepath.Base(orgID) != orgID {
		return false
	}
	return resourceStoreOrgIDPattern.MatchString(orgID)
}

func resourceDBPath(dataDir, orgID string) string {
	if orgID == defaultOrgID {
		return filepath.Join(dataDir, "resources", resourceDBFileName)
	}
	return filepath.Join(dataDir, "orgs", orgID, "resources", resourceDBFileName)
}

func migrateLegacyResourceStore(dataDir, orgID, newPath string) error {
	// The legacy scheme named a store after the sanitized organization ID, so
	// every ID that sanitizes to the same name shared one file, and IDs that
	// sanitize to nothing or to "default" shared the default organization's
	// live store. Only the organization a legacy file is named after owns it.
	if orgID == defaultOrgID || sanitizeOrgID(orgID) != orgID {
		return nil
	}

	legacyPath := filepath.Join(dataDir, "resources", legacyResourceStoreFileName(orgID))
	if legacyPath == newPath {
		return nil
	}

	// The legacy files stay where they are, so only a missing store is copied.
	// Once it has been opened, an old write-ahead log beside it would put the
	// pages it holds back over newer ones.
	if _, err := os.Lstat(newPath); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	// The store itself goes last and appears whole, so a copy that is cut short
	// is done again on the next start. SQLite rebuilds the -shm index.
	for _, suffix := range []string{"-wal", ""} {
		if err := copyLegacyStoreFile(legacyPath+suffix, newPath+suffix); err != nil {
			return fmt.Errorf("migrate legacy resource store %q -> %q: %w", legacyPath+suffix, newPath+suffix, err)
		}
	}
	return nil
}

const legacyStoreCopySuffix = ".copying"

// copyLegacyStoreFile puts a complete copy of src at dst. A missing src leaves
// no dst.
func copyLegacyStoreFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			err = os.Remove(dst)
			if os.IsNotExist(err) {
				return nil
			}
		}
		return err
	}
	defer in.Close()

	partial := dst + legacyStoreCopySuffix
	out, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Sync(), out.Close()); err == nil {
		err = os.Rename(partial, dst)
	}
	if err != nil {
		_ = os.Remove(partial)
	}
	return err
}

func (s *SQLiteResourceStore) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS resource_identities (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		canonical_id TEXT NOT NULL,
		resource_type TEXT NOT NULL,
		machine_id TEXT,
		dmi_uuid TEXT,
		primary_hostname TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_resource_identities_machine_id ON resource_identities(machine_id) WHERE machine_id IS NOT NULL;
	CREATE UNIQUE INDEX IF NOT EXISTS idx_resource_identities_dmi_uuid ON resource_identities(dmi_uuid) WHERE dmi_uuid IS NOT NULL;
	CREATE INDEX IF NOT EXISTS idx_resource_identities_canonical ON resource_identities(canonical_id);
	CREATE INDEX IF NOT EXISTS idx_resource_identities_hostname ON resource_identities(primary_hostname);

	CREATE TABLE IF NOT EXISTS resource_hostnames (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		canonical_id TEXT NOT NULL,
		hostname TEXT NOT NULL,
		source TEXT NOT NULL,
		is_primary BOOLEAN DEFAULT FALSE,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(hostname, source)
	);
	CREATE INDEX IF NOT EXISTS idx_resource_hostnames_canonical ON resource_hostnames(canonical_id);
	CREATE INDEX IF NOT EXISTS idx_resource_hostnames_hostname ON resource_hostnames(hostname);

	CREATE TABLE IF NOT EXISTS resource_ips (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		canonical_id TEXT NOT NULL,
		ip_address TEXT NOT NULL,
		source TEXT NOT NULL,
		last_seen DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(ip_address, source)
	);
	CREATE INDEX IF NOT EXISTS idx_resource_ips_canonical ON resource_ips(canonical_id);
	CREATE INDEX IF NOT EXISTS idx_resource_ips_ip ON resource_ips(ip_address);

	CREATE TABLE IF NOT EXISTS resource_links (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		resource_a TEXT NOT NULL,
		resource_b TEXT NOT NULL,
		primary_id TEXT NOT NULL,
		reason TEXT,
		created_by TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(resource_a, resource_b)
	);
	CREATE INDEX IF NOT EXISTS idx_resource_links_primary ON resource_links(primary_id);

	CREATE TABLE IF NOT EXISTS resource_exclusions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		resource_a TEXT NOT NULL,
		resource_b TEXT NOT NULL,
		reason TEXT,
		created_by TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(resource_a, resource_b)
	);
	CREATE INDEX IF NOT EXISTS idx_resource_exclusions_a ON resource_exclusions(resource_a);
	CREATE INDEX IF NOT EXISTS idx_resource_exclusions_b ON resource_exclusions(resource_b);

	CREATE TABLE IF NOT EXISTS resource_changes (
		id TEXT PRIMARY KEY,
		canonical_id TEXT NOT NULL,
		observed_at DATETIME NOT NULL,
		occurred_at DATETIME,
		kind TEXT NOT NULL,
		from_state TEXT,
		to_state TEXT,
		source_type TEXT NOT NULL,
		source_adapter TEXT,
		actor TEXT,
		confidence TEXT NOT NULL,
		reason TEXT,
		related_resources TEXT,
		metadata_json TEXT
	);

	-- One row per one-shot data migration that must not repeat on every start.
	CREATE TABLE IF NOT EXISTS resource_store_migrations (
		name TEXT PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS canonical_id_successions (
		old_canonical_id TEXT PRIMARY KEY,
		new_canonical_id TEXT NOT NULL,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_canonical_id_successions_new ON canonical_id_successions(new_canonical_id);

	CREATE TABLE IF NOT EXISTS action_audits (
		id TEXT PRIMARY KEY,
		action_id TEXT NOT NULL,
		canonical_id TEXT NOT NULL,
		request_id TEXT NOT NULL,
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		state TEXT NOT NULL,
		decision_revision INTEGER NOT NULL DEFAULT 0,
		request_json TEXT NOT NULL,
		plan_json TEXT NOT NULL,
		approvals_json TEXT,
		result_json TEXT,
		verification_outcome_json TEXT NOT NULL DEFAULT '',
		origin_json TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_action_audits_canonical_created ON action_audits(canonical_id, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_action_audits_action_id ON action_audits(action_id);
	CREATE INDEX IF NOT EXISTS idx_action_audits_request_id ON action_audits(request_id);
	CREATE TABLE IF NOT EXISTS action_lifecycle_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		action_id TEXT NOT NULL,
		timestamp DATETIME NOT NULL,
		state TEXT NOT NULL,
		kind TEXT NOT NULL DEFAULT 'transition',
		decision_revision INTEGER NOT NULL DEFAULT 0,
		decision_json TEXT,
		actor TEXT,
		message TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_action_lifecycle_events_action ON action_lifecycle_events(action_id, timestamp DESC);
	CREATE TABLE IF NOT EXISTS action_dispatch_attempts (
		attempt_id TEXT PRIMARY KEY,
		action_id TEXT NOT NULL UNIQUE,
		state TEXT NOT NULL,
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		lease_owner TEXT,
		lease_expires_at DATETIME,
		dispatch_count INTEGER NOT NULL DEFAULT 0
		, operation_kind TEXT NOT NULL DEFAULT ''
		, operation_version INTEGER NOT NULL DEFAULT 0
		, request_digest TEXT NOT NULL DEFAULT ''
		, agent_id TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_action_dispatch_attempts_state_updated ON action_dispatch_attempts(state, updated_at);
	CREATE TABLE IF NOT EXISTS action_dispatch_outbox (
		attempt_id TEXT PRIMARY KEY,
		action_id TEXT NOT NULL UNIQUE,
		available_at DATETIME NOT NULL,
		FOREIGN KEY(attempt_id) REFERENCES action_dispatch_attempts(attempt_id)
	);
	CREATE TABLE IF NOT EXISTS action_dispatch_receipts (
		attempt_id TEXT PRIMARY KEY,
		action_id TEXT NOT NULL UNIQUE,
		transport_request_id TEXT NOT NULL,
		received_at DATETIME NOT NULL,
		FOREIGN KEY(attempt_id) REFERENCES action_dispatch_attempts(attempt_id)
	);

	CREATE TABLE IF NOT EXISTS export_audits (
		id TEXT PRIMARY KEY,
		timestamp DATETIME NOT NULL,
		actor TEXT NOT NULL,
		envelope_hash TEXT NOT NULL,
		decision TEXT NOT NULL,
		destination TEXT NOT NULL,
		redactions_json TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_export_audits_timestamp ON export_audits(timestamp DESC);

	CREATE TABLE IF NOT EXISTS resource_operator_state (
		canonical_id TEXT PRIMARY KEY,
		monitoring_mode TEXT NOT NULL DEFAULT 'normal',
		lifecycle_state TEXT NOT NULL DEFAULT 'active',
		intentionally_offline INTEGER NOT NULL DEFAULT 0,
		never_auto_remediate INTEGER NOT NULL DEFAULT 0,
		auto_remediation_policy_json TEXT,
		maintenance_start_at DATETIME,
		maintenance_end_at DATETIME,
		maintenance_recurrence_json TEXT,
		maintenance_scope TEXT NOT NULL DEFAULT 'resource',
		maintenance_reason TEXT,
		criticality TEXT,
		note TEXT,
		set_at DATETIME NOT NULL,
		set_by TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_resource_operator_state_maintenance ON resource_operator_state(maintenance_end_at);

	CREATE TABLE IF NOT EXISTS loop_reports (
		id TEXT PRIMARY KEY,
		report_type TEXT NOT NULL,
		scope TEXT NOT NULL,
		trigger TEXT NOT NULL,
		goal TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		started_at DATETIME NOT NULL,
		completed_at DATETIME NOT NULL,
		window_started_at DATETIME,
		window_ended_at DATETIME,
		evidence_json TEXT NOT NULL DEFAULT '{}',
		linked_finding_ids_json TEXT NOT NULL DEFAULT '[]',
		linked_alert_ids_json TEXT NOT NULL DEFAULT '[]',
		linked_action_ids_json TEXT NOT NULL DEFAULT '[]',
		linked_patrol_run_id TEXT NOT NULL DEFAULT '',
		recommendation TEXT NOT NULL DEFAULT '',
		user_outcome TEXT NOT NULL DEFAULT '',
		reviewed_at DATETIME,
		reviewed_by TEXT NOT NULL DEFAULT '',
		review_note TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_loop_reports_scope_type_started
		ON loop_reports(report_type, scope, started_at DESC);
	-- Look-up index for FindLoopReportByWindow. Intentionally non-unique:
	-- rerun records share (type, scope, window_ended_at) with the
	-- original under a distinct id suffix. Tick-vs-tick dedup runs at
	-- the sentinel layer (mutex + FindLoopReportByWindow check).
	CREATE INDEX IF NOT EXISTS idx_loop_reports_window_lookup
		ON loop_reports(report_type, scope, window_ended_at)
		WHERE window_ended_at IS NOT NULL;
	`

	ddl := schema
	if featurerelease.ProxmoxGuestHistory() {
		ddl += proxmoxGuestHistorySchema
	}
	_, err := s.db.Exec(ddl)
	if err != nil {
		return fmt.Errorf("failed to initialize resource store schema: %w", err)
	}
	if err := s.migrateResourceChangesSchema(); err != nil {
		return err
	}
	if err := s.ensureResourceChangesIndexes(); err != nil {
		return err
	}
	if err := s.migrateResourceHistoryAliases(); err != nil {
		return err
	}
	if err := s.migrateResourceIdentitiesSchema(); err != nil {
		return err
	}
	if err := s.migrateActionAuditsSchema(); err != nil {
		return err
	}
	if err := s.migrateActionLifecycleEventsSchema(); err != nil {
		return err
	}
	if err := s.migrateActionDispatchSchema(); err != nil {
		return err
	}
	if err := s.migrateResourceOperatorStateSchema(); err != nil {
		return err
	}
	if err := s.migrateRemediationLockCarry(); err != nil {
		// A repair of earlier lock losses, not part of opening the store: keep
		// the store usable and retry on the next start.
		log.Printf("[WARN] unified_resources: remediation lock carry migration failed; it will retry on the next start: %v", err)
	}
	if err := s.migrateActionAuditRedaction(); err != nil {
		return err
	}
	if err := s.migrateActionAuditCanonicalization(); err != nil {
		return err
	}
	return nil
}

func (s *SQLiteResourceStore) migrateActionDispatchSchema() error {
	columns, err := s.tableColumns("action_dispatch_attempts")
	if err != nil {
		return err
	}
	definitions := map[string]string{"operation_kind": "TEXT NOT NULL DEFAULT ''", "operation_version": "INTEGER NOT NULL DEFAULT 0", "request_digest": "TEXT NOT NULL DEFAULT ''", "agent_id": "TEXT NOT NULL DEFAULT ''"}
	for name, definition := range definitions {
		if _, ok := columns[name]; ok {
			continue
		}
		if _, err := s.db.Exec("ALTER TABLE action_dispatch_attempts ADD COLUMN " + name + " " + definition); err != nil {
			return fmt.Errorf("add action_dispatch_attempts.%s column: %w", name, err)
		}
	}
	return nil
}

func (s *SQLiteResourceStore) migrateResourceOperatorStateSchema() error {
	columns, err := s.tableColumns("resource_operator_state")
	if err != nil {
		return err
	}
	definitions := map[string]string{
		"monitoring_mode":              "TEXT NOT NULL DEFAULT 'normal'",
		"lifecycle_state":              "TEXT NOT NULL DEFAULT 'active'",
		"auto_remediation_policy_json": "TEXT",
		"maintenance_recurrence_json":  "TEXT",
		"maintenance_scope":            "TEXT NOT NULL DEFAULT 'resource'",
	}
	for name, definition := range definitions {
		if _, ok := columns[name]; ok {
			continue
		}
		if _, err := s.db.Exec("ALTER TABLE resource_operator_state ADD COLUMN " + name + " " + definition); err != nil {
			return fmt.Errorf("add resource_operator_state.%s column: %w", name, err)
		}
	}
	// Rows written before monitoring_mode existed used the compatibility
	// boolean as their source of truth. Promote those rows once so all future
	// reads and writes use the canonical enum.
	if _, err := s.db.Exec(`UPDATE resource_operator_state
		SET monitoring_mode = 'expected_offline'
		WHERE intentionally_offline = 1 AND monitoring_mode = 'normal'`); err != nil {
		return fmt.Errorf("migrate resource_operator_state monitoring mode: %w", err)
	}
	return nil
}

// migrateResourceIdentitiesSchema upgrades the resource_identities table from
// its original schema-only shape (no code ever wrote it before identity pins)
// to the pin layout: a cluster_name column and a unique canonical_id index so
// pins upsert one row per canonical resource.
func (s *SQLiteResourceStore) migrateResourceIdentitiesSchema() error {
	columns, err := s.tableColumns("resource_identities")
	if err != nil {
		return err
	}
	if _, ok := columns["cluster_name"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE resource_identities ADD COLUMN cluster_name TEXT"); err != nil {
			return fmt.Errorf("add resource_identities.cluster_name column: %w", err)
		}
	}
	// The table shipped empty for every deployment, but stay defensive: drop
	// duplicate canonical_id rows before enforcing uniqueness.
	if _, err := s.db.Exec(`DELETE FROM resource_identities WHERE id NOT IN (
		SELECT MAX(id) FROM resource_identities GROUP BY canonical_id
	)`); err != nil {
		return fmt.Errorf("dedupe resource_identities canonical rows: %w", err)
	}
	if _, err := s.db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_resource_identities_canonical_unique ON resource_identities(canonical_id)"); err != nil {
		return fmt.Errorf("ensure resource_identities canonical unique index: %w", err)
	}
	return nil
}

// migrateActionAuditsSchema adds decision/verification/origin columns to
// older action_audits tables so the
// VerificationOutcome and broker-owned Origin fields on ActionAuditRecord
// persist across restarts. Records written before the migration read back
// with the default unknown status / nil origin via the normalizer.
func (s *SQLiteResourceStore) migrateActionAuditsSchema() error {
	columns, err := s.tableColumns("action_audits")
	if err != nil {
		return err
	}
	if _, ok := columns["verification_outcome_json"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_audits ADD COLUMN verification_outcome_json TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("add action_audits.verification_outcome_json column: %w", err)
		}
	}
	if _, ok := columns["origin_json"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_audits ADD COLUMN origin_json TEXT"); err != nil {
			return fmt.Errorf("add action_audits.origin_json column: %w", err)
		}
	}
	if _, ok := columns["decision_revision"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_audits ADD COLUMN decision_revision INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add action_audits.decision_revision column: %w", err)
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_action_audits_compose_project
        ON action_audits(json_extract(request_json,'$.params.composeRuntime'),json_extract(request_json,'$.params.composeProject'),updated_at DESC,created_at DESC)
        WHERE json_valid(request_json) AND json_extract(request_json,'$.capabilityName')='update' AND json_extract(request_json,'$.params.sourceHash') IS NOT NULL`); err != nil {
		return fmt.Errorf("create Compose project action index: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_action_audits_origin_investigation_updated_v2
		ON action_audits(json_extract(origin_json, '$.surface'), json_extract(origin_json, '$.investigationId'), updated_at DESC)
		WHERE json_valid(origin_json)
	`); err != nil {
		return fmt.Errorf("create action audit origin investigation index: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_action_audits_origin_operational_record_updated
		ON action_audits(json_extract(origin_json, '$.surface'), json_extract(origin_json, '$.operationalRecordId'), updated_at DESC)
		WHERE json_valid(origin_json)
	`); err != nil {
		return fmt.Errorf("create action audit origin operational record index: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_action_audits_origin_verification_updated
		ON action_audits(json_extract(origin_json, '$.surface'), json_extract(verification_outcome_json, '$.status'), updated_at DESC, created_at DESC)
		WHERE json_valid(origin_json) AND json_valid(verification_outcome_json)
	`); err != nil {
		return fmt.Errorf("create verified action audit origin index: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_action_audits_state_updated
		ON action_audits(state, updated_at ASC, created_at ASC)
	`); err != nil {
		return fmt.Errorf("create action audit state index: %w", err)
	}
	return nil
}

func (s *SQLiteResourceStore) migrateActionLifecycleEventsSchema() error {
	columns, err := s.tableColumns("action_lifecycle_events")
	if err != nil {
		return err
	}
	if _, ok := columns["kind"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_lifecycle_events ADD COLUMN kind TEXT NOT NULL DEFAULT 'transition'"); err != nil {
			return fmt.Errorf("add action_lifecycle_events.kind column: %w", err)
		}
	}
	if _, ok := columns["decision_revision"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_lifecycle_events ADD COLUMN decision_revision INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add action_lifecycle_events.decision_revision column: %w", err)
		}
	}
	if _, ok := columns["decision_json"]; !ok {
		if _, err := s.db.Exec("ALTER TABLE action_lifecycle_events ADD COLUMN decision_json TEXT"); err != nil {
			return fmt.Errorf("add action_lifecycle_events.decision_json column: %w", err)
		}
	}
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS idx_action_lifecycle_events_action_state_unique`); err != nil {
		return fmt.Errorf("replace action lifecycle state index: %w", err)
	}
	if _, err := s.db.Exec(`
		UPDATE action_lifecycle_events SET kind = 'legacy'
		WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY action_id, state ORDER BY id) AS occurrence
				FROM action_lifecycle_events WHERE kind = 'transition'
			) WHERE occurrence > 1
		)
	`); err != nil {
		return fmt.Errorf("preserve duplicate historical lifecycle events as legacy facts: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_action_lifecycle_events_action_state_unique
		ON action_lifecycle_events(action_id, state) WHERE kind = 'transition'
	`); err != nil {
		return fmt.Errorf("create unique action lifecycle state index: %w", err)
	}
	if _, err := s.db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_action_lifecycle_events_action_decision_revision_unique
		ON action_lifecycle_events(action_id, decision_revision) WHERE kind = 'decision'
	`); err != nil {
		return fmt.Errorf("create unique action decision revision index: %w", err)
	}
	return nil
}

// migrateActionAuditCanonicalization rewrites non-terminal action audit rows
// whose persisted JSON predates the current schema shape. Lifecycle
// transitions guard against concurrent writers by comparing the stored
// request/plan/origin JSON byte-for-byte (updateActionAuditSQL); rows written
// by an older release re-marshal differently after read-time normalization,
// so every transition on them — including the expiry sweep — matches zero
// rows and is treated as already-final, stranding the row in the open inbox.
// Rewriting the stored bytes to the current canonical form once at open
// restores the compare-and-swap for pre-upgrade rows.
func (s *SQLiteResourceStore) migrateActionAuditCanonicalization() error {
	// Only the IDs are collected up front. The stored JSON is read one row at
	// a time below, so opening the store never holds the payload of every
	// open action in memory at once.
	rows, err := s.db.Query(`
		SELECT id
		FROM action_audits
		WHERE state IN (?, ?, ?, ?)
	`, ActionStatePlanned, ActionStatePending, ActionStateApproved, ActionStateExecuting)
	if err != nil {
		return fmt.Errorf("query action audit canonicalization rows: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan action audit canonicalization row: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close action audit canonicalization rows: %w", err)
	}
	type canonicalUpdate struct {
		id   string
		args []any
	}
	var updates []canonicalUpdate
	for _, id := range ids {
		record, found, err := getActionAuditFrom(s.db, id)
		if err != nil || !found {
			if err != nil {
				return fmt.Errorf("read action audit for canonicalization %q: %w", id, err)
			}
			continue
		}
		if _, strictErr := NormalizeActionAuditRecord(record); strictErr != nil {
			// The row cannot be expressed in the current shape even with
			// read-time backfills; leave it as stored rather than guessing.
			log.Printf("[WARN] unified_resources: action audit %q cannot be canonicalized and will not transition: %v", id, strictErr)
			continue
		}
		args, argsErr := actionAuditSQLArgs(record)
		if argsErr != nil {
			return fmt.Errorf("marshal action audit for canonicalization %q: %w", id, argsErr)
		}
		var requestJSON, planJSON, originJSON string
		if err := s.db.QueryRow(`
			SELECT request_json, plan_json, COALESCE(origin_json, '')
			FROM action_audits
			WHERE id = ?
		`, id).Scan(&requestJSON, &planJSON, &originJSON); err != nil {
			return fmt.Errorf("read stored action audit for canonicalization %q: %w", id, err)
		}
		if requestJSON == args[8] && planJSON == args[9] && originJSON == firstNonNilString(args[13]) {
			continue
		}
		updates = append(updates, canonicalUpdate{id: id, args: args})
	}
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin action audit canonicalization: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	for _, update := range updates {
		if _, err := tx.Exec(`
			UPDATE action_audits
			SET request_json = ?, plan_json = ?, approvals_json = ?, result_json = ?, verification_outcome_json = ?, origin_json = ?
			WHERE id = ?
		`, update.args[8], update.args[9], update.args[10], update.args[11], update.args[12], update.args[13], update.id); err != nil {
			return fmt.Errorf("canonicalize action audit %q: %w", update.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit action audit canonicalization: %w", err)
	}
	committed = true
	log.Printf("[INFO] unified_resources: canonicalized %d pre-upgrade action audit row(s)", len(updates))
	return nil
}

func (s *SQLiteResourceStore) migrateActionAuditRedaction() error {
	rows, err := s.db.Query(`
		SELECT id, result_json
		FROM action_audits
		WHERE result_json IS NOT NULL AND result_json != '' AND result_json != 'null'
	`)
	if err != nil {
		return fmt.Errorf("query action audit redaction migration rows: %w", err)
	}
	defer rows.Close()

	type redactionUpdate struct {
		id         string
		resultJSON string
	}
	var updates []redactionUpdate
	for rows.Next() {
		var id, resultJSON string
		if err := rows.Scan(&id, &resultJSON); err != nil {
			return fmt.Errorf("scan action audit redaction migration row: %w", err)
		}
		var result ExecutionResult
		if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
			return fmt.Errorf("unmarshal action audit result for redaction migration %q: %w", id, err)
		}
		redactedResult := redactActionExecutionResult(&result)
		redactedJSON, err := json.Marshal(redactedResult)
		if err != nil {
			return fmt.Errorf("marshal action audit result for redaction migration %q: %w", id, err)
		}
		if string(redactedJSON) != resultJSON {
			updates = append(updates, redactionUpdate{id: id, resultJSON: string(redactedJSON)})
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate action audit redaction migration rows: %w", err)
	}
	if len(updates) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin action audit redaction migration: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	for _, update := range updates {
		if _, err := tx.Exec(`
			UPDATE action_audits
			SET result_json = ?
			WHERE id = ?
		`, update.resultJSON, update.id); err != nil {
			return fmt.Errorf("update action audit result redaction %q: %w", update.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit action audit redaction migration: %w", err)
	}
	committed = true
	return nil
}

func (s *SQLiteResourceStore) detectResourceChangesSchemaReadOnly() error {
	columns, err := s.tableColumns("resource_changes")
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return nil
	}
	_, observedAtExisted := columns["observed_at"]
	if _, ok := columns["timestamp"]; ok {
		s.resourceChangesHasTimestamp = true
	}
	if _, ok := columns["source"]; ok {
		s.resourceChangesHasSource = true
	}
	if !observedAtExisted {
		s.resourceChangesObservedAtNeedsFallback = true
		s.resourceChangesMissingObservedAt = true
	} else {
		observedAtNotNull, err := s.tableColumnNotNull("resource_changes", "observed_at")
		if err != nil {
			return err
		}
		s.resourceChangesObservedAtNeedsFallback = !observedAtNotNull
	}
	_, hasOccurredAt := columns["occurred_at"]
	s.resourceChangesMissingOccurredAt = !hasOccurredAt
	_, hasSourceType := columns["source_type"]
	s.resourceChangesMissingSourceType = !hasSourceType
	_, hasSourceAdapter := columns["source_adapter"]
	s.resourceChangesMissingSourceAdapter = !hasSourceAdapter
	_, hasActor := columns["actor"]
	s.resourceChangesMissingActor = !hasActor
	_, hasConfidence := columns["confidence"]
	s.resourceChangesMissingConfidence = !hasConfidence
	_, hasRelated := columns["related_resources"]
	s.resourceChangesMissingRelatedResources = !hasRelated
	_, hasMeta := columns["metadata_json"]
	s.resourceChangesMissingMetadataJSON = !hasMeta
	aliasCols, err := s.tableColumns("resource_history_aliases")
	if err != nil {
		return err
	}
	s.resourceChangesMissingAliasTable = len(aliasCols) == 0
	succCols, err := s.tableColumns("canonical_id_successions")
	if err != nil {
		return err
	}
	s.resourceChangesMissingSuccessionTable = len(succCols) == 0
	idCols, err := s.tableColumns("resource_identities")
	if err != nil {
		return err
	}
	s.resourceChangesMissingIdentitiesTable = len(idCols) == 0
	return nil
}

func (s *SQLiteResourceStore) migrateResourceChangesSchema() error {
	columns, err := s.tableColumns("resource_changes")
	if err != nil {
		return err
	}
	_, observedAtExisted := columns["observed_at"]
	if _, ok := columns["timestamp"]; ok {
		s.resourceChangesHasTimestamp = true
	}
	if _, ok := columns["source"]; ok {
		s.resourceChangesHasSource = true
	}
	if !observedAtExisted {
		s.resourceChangesObservedAtNeedsFallback = true
	} else {
		observedAtNotNull, err := s.tableColumnNotNull("resource_changes", "observed_at")
		if err != nil {
			return err
		}
		s.resourceChangesObservedAtNeedsFallback = !observedAtNotNull
	}

	if err := s.addResourceChangesColumnIfMissing(columns, "observed_at", "DATETIME"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "occurred_at", "DATETIME"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "source_type", "TEXT NOT NULL DEFAULT 'pulse_diff'"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "source_adapter", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "actor", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "related_resources", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if err := s.addResourceChangesColumnIfMissing(columns, "metadata_json", "TEXT NOT NULL DEFAULT '{}'"); err != nil {
		return err
	}

	if err := s.backfillLegacyResourceChangeObservedAt(columns); err != nil {
		return err
	}
	if err := s.normalizeResourceChangeRows(columns); err != nil {
		return err
	}
	return nil
}

func (s *SQLiteResourceStore) ensureResourceChangesIndexes() error {
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_alert_time ON resource_changes(` + resourceChangesAlertIdentifierExpr() + `, observed_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_time ON resource_changes(observed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_canonical_time ON resource_changes(canonical_id, observed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_kind_time ON resource_changes(kind, observed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_source_type_time ON resource_changes(source_type, observed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_resource_changes_source_adapter_time ON resource_changes(source_adapter, observed_at DESC)`,
	}
	for _, stmt := range indexes {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("ensure resource_changes index: %w", err)
		}
	}
	return nil
}

func (s *SQLiteResourceStore) addResourceChangesColumnIfMissing(columns map[string]struct{}, columnName, definition string) error {
	if _, ok := columns[columnName]; ok {
		return nil
	}
	if _, err := s.db.Exec("ALTER TABLE resource_changes ADD COLUMN " + columnName + " " + definition); err != nil {
		return fmt.Errorf("add resource_changes.%s column: %w", columnName, err)
	}
	columns[columnName] = struct{}{}
	return nil
}

func (s *SQLiteResourceStore) tableColumns(tableName string) (map[string]struct{}, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + tableName + `)`)
	if err != nil {
		return nil, fmt.Errorf("inspect %s schema: %w", tableName, err)
	}
	defer rows.Close()

	columns := make(map[string]struct{})
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("scan %s schema: %w", tableName, err)
		}
		columns[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s schema: %w", tableName, err)
	}
	return columns, nil
}

func (s *SQLiteResourceStore) tableColumnNotNull(tableName, columnName string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + tableName + `)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s schema: %w", tableName, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, fmt.Errorf("scan %s schema: %w", tableName, err)
		}
		if name == columnName {
			return notNull != 0, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate %s schema: %w", tableName, err)
	}
	return false, fmt.Errorf("column %s.%s not found", tableName, columnName)
}

func (s *SQLiteResourceStore) normalizeResourceChangeRows(columns map[string]struct{}) error {
	// Legacy change tables can hold millions of historical rows. Keep schema
	// migration startup-only and expose canonical defaults through read-time
	// expressions instead of rewriting history while the API is still booting.
	_ = columns
	return nil
}

func (s *SQLiteResourceStore) backfillLegacyResourceChangeObservedAt(columns map[string]struct{}) error {
	// See normalizeResourceChangeRows: legacy change history is exposed through
	// read-time fallbacks so API startup stays bounded regardless of table size.
	_ = columns
	return nil
}

func (s *SQLiteResourceStore) resourceChangesObservedAtExpr() string {
	if s.resourceChangesMissingObservedAt {
		if s.resourceChangesHasTimestamp {
			return "COALESCE(timestamp, CURRENT_TIMESTAMP)"
		}
		return "CURRENT_TIMESTAMP"
	}
	if s.resourceChangesHasTimestamp {
		return "COALESCE(observed_at, timestamp, CURRENT_TIMESTAMP)"
	}
	if s.resourceChangesObservedAtNeedsFallback {
		return "COALESCE(observed_at, CURRENT_TIMESTAMP)"
	}
	return "observed_at"
}

func (s *SQLiteResourceStore) resourceChangesOccurredAtExpr() string {
	if s.resourceChangesMissingOccurredAt {
		return "NULL"
	}
	return "occurred_at"
}

func (s *SQLiteResourceStore) resourceChangesSourceTypeExpr() string {
	if s.resourceChangesMissingSourceType {
		if !s.resourceChangesHasSource {
			return "'pulse_diff'"
		}
		legacySourceExpr := "lower(TRIM(COALESCE(source, '')))"
		return "CASE WHEN " + legacySourceExpr + " IN ('platform_event', 'pulse_diff', 'heuristic', 'user_action', 'agent_action') THEN " + legacySourceExpr + " ELSE 'pulse_diff' END"
	}
	sourceTypeExpr := "CASE WHEN TRIM(COALESCE(source_type, '')) = '' THEN 'pulse_diff' ELSE lower(TRIM(source_type)) END"
	if !s.resourceChangesHasSource {
		return sourceTypeExpr
	}
	legacySourceExpr := "lower(TRIM(COALESCE(source, '')))"
	legacySourceTypeExpr := "CASE WHEN " + legacySourceExpr + " IN ('platform_event', 'pulse_diff', 'heuristic', 'user_action', 'agent_action') THEN " + legacySourceExpr + " ELSE 'pulse_diff' END"
	return "CASE WHEN TRIM(COALESCE(source_type, '')) = '' OR (lower(TRIM(COALESCE(source_type, ''))) = 'pulse_diff' AND " + legacySourceExpr + " IN ('platform_event', 'pulse_diff', 'heuristic', 'user_action', 'agent_action')) THEN " + legacySourceTypeExpr + " ELSE lower(TRIM(source_type)) END"
}

func (s *SQLiteResourceStore) resourceChangesSourceAdapterExpr() string {
	if s.resourceChangesMissingSourceAdapter {
		if s.resourceChangesHasSource {
			return "COALESCE(NULLIF(TRIM(source), ''), '')"
		}
		return "''"
	}
	if s.resourceChangesHasSource {
		return "CASE WHEN TRIM(COALESCE(source_adapter, '')) = '' THEN COALESCE(NULLIF(TRIM(source), ''), '') ELSE TRIM(source_adapter) END"
	}
	return "COALESCE(NULLIF(TRIM(source_adapter), ''), '')"
}

func (s *SQLiteResourceStore) resourceChangesActorExprForSchema() string {
	if s.resourceChangesMissingActor {
		return "''"
	}
	return resourceChangesActorExpr()
}

func (s *SQLiteResourceStore) resourceChangesConfidenceExprForSchema() string {
	if s.resourceChangesMissingConfidence {
		return "''"
	}
	return "COALESCE(confidence, '')"
}

func (s *SQLiteResourceStore) resourceChangesRelatedResourcesExprForSchema() string {
	if s.resourceChangesMissingRelatedResources {
		return "'[]'"
	}
	return resourceChangesRelatedResourcesExpr()
}

func (s *SQLiteResourceStore) resourceChangesMetadataJSONExprForSchema() string {
	if s.resourceChangesMissingMetadataJSON {
		return "'{}'"
	}
	return resourceChangesMetadataJSONExpr()
}

func resourceChangesActorExpr() string {
	return "COALESCE(NULLIF(TRIM(actor), ''), '')"
}

func resourceChangesRelatedResourcesExpr() string {
	return "COALESCE(NULLIF(TRIM(related_resources), ''), '[]')"
}

// The same guarded expression owns both the alert selector and its index.
// Invalid legacy metadata cannot establish an alert identity.
func resourceChangesAlertIdentifierExpr() string {
	return "json_extract(CASE WHEN json_valid(metadata_json) THEN metadata_json ELSE '{}' END, '$.alert_identifier')"
}

func resourceChangesMetadataJSONExpr() string {
	return "COALESCE(NULLIF(TRIM(metadata_json), ''), '{}')"
}

func (s *SQLiteResourceStore) AddLink(link ResourceLink) error {
	if unverifiedGuestLink(link) {
		return ErrUnverifiedGuest
	}
	if link.ResourceA == "" || link.ResourceB == "" {
		return fmt.Errorf("resource IDs required")
	}
	link.ResourceA = CanonicalResourceID(link.ResourceA)
	link.ResourceB = CanonicalResourceID(link.ResourceB)
	link.PrimaryID = CanonicalResourceID(link.PrimaryID)
	if link.PrimaryID == "" {
		link.PrimaryID = link.ResourceA
	}
	if link.CreatedAt.IsZero() {
		link.CreatedAt = time.Now().UTC()
	}

	a, b := normalizePair(link.ResourceA, link.ResourceB)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin resource link %q<->%q: %w", a, b, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// A link replaces the pair's earlier decision (manual_link_decisions.go):
	// its exclusion, and a link canonical-ID succession stored in the other
	// order, which the upsert below would not replace.
	if _, err := tx.Exec(`DELETE FROM resource_exclusions
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)`, a, b, b, a); err != nil {
		return fmt.Errorf("clear resource exclusion %q<->%q replaced by link: %w", a, b, err)
	}
	if a != b {
		if _, err := tx.Exec(`DELETE FROM resource_links WHERE resource_a = ? AND resource_b = ?`, b, a); err != nil {
			return fmt.Errorf("clear reversed resource link %q<->%q: %w", b, a, err)
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO resource_links (resource_a, resource_b, primary_id, reason, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(resource_a, resource_b) DO UPDATE SET
			primary_id=excluded.primary_id,
			reason=excluded.reason,
			created_by=excluded.created_by,
			created_at=excluded.created_at
	`, a, b, link.PrimaryID, link.Reason, link.CreatedBy, link.CreatedAt); err != nil {
		return fmt.Errorf("upsert resource link %q<->%q: %w", a, b, err)
	}
	// The link declares both IDs one resource, and only the ID the registry
	// keeps is ever planned or dispatched against. Which side that is depends
	// on resource types the store cannot see (a guest outlives an agent
	// running inside it whichever way the link points), so a lock on any
	// member of the linked component is written to every member, in the
	// link's own transaction.
	carried, err := shareRemediationLockAcrossLinksSQL(tx, []string{a, b}, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("share remediation lock across resource link %q<->%q: %w", a, b, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit resource link %q<->%q: %w", a, b, err)
	}
	committed = true
	logCarriedLocks("a manual link", carried)
	return nil
}

func (s *SQLiteResourceStore) AddExclusion(exclusion ResourceExclusion) error {
	if exclusion.ResourceA == "" || exclusion.ResourceB == "" {
		return fmt.Errorf("resource IDs required")
	}
	exclusion.ResourceA = CanonicalResourceID(exclusion.ResourceA)
	exclusion.ResourceB = CanonicalResourceID(exclusion.ResourceB)
	if exclusion.CreatedAt.IsZero() {
		exclusion.CreatedAt = time.Now().UTC()
	}
	a, b := normalizePair(exclusion.ResourceA, exclusion.ResourceB)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin resource exclusion %q<->%q: %w", a, b, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	// Unlinking splits one resource into the members it joined. The lock the
	// merged resource carried stays with each of them: it was the operator's on
	// all of them, and only the surviving ID was ever able to hold it since.
	carried, err := shareRemediationLockAcrossLinksSQL(tx, []string{a, b}, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("share remediation lock across resource link %q<->%q before unlinking: %w", a, b, err)
	}
	// An exclusion replaces the pair's earlier decision, so unlinking a linked
	// pair splits it (manual_link_decisions.go): its links in either order,
	// and an exclusion canonical-ID succession stored in the other order,
	// which the upsert below would not replace.
	if _, err := tx.Exec(`DELETE FROM resource_links
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)`, a, b, b, a); err != nil {
		return fmt.Errorf("clear resource link %q<->%q replaced by exclusion: %w", a, b, err)
	}
	if a != b {
		if _, err := tx.Exec(`DELETE FROM resource_exclusions WHERE resource_a = ? AND resource_b = ?`, b, a); err != nil {
			return fmt.Errorf("clear reversed resource exclusion %q<->%q: %w", b, a, err)
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO resource_exclusions (resource_a, resource_b, reason, created_by, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(resource_a, resource_b) DO UPDATE SET
			reason=excluded.reason,
			created_by=excluded.created_by,
			created_at=excluded.created_at
	`, a, b, exclusion.Reason, exclusion.CreatedBy, exclusion.CreatedAt); err != nil {
		return fmt.Errorf("upsert resource exclusion %q<->%q: %w", a, b, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit resource exclusion %q<->%q: %w", a, b, err)
	}
	committed = true
	logCarriedLocks("an unlink", carried)
	return nil
}

// GetLinks returns the links that are their pair's latest operator decision.
func (s *SQLiteResourceStore) GetLinks() ([]ResourceLink, error) {
	links, err := s.storedLinks()
	if err != nil || len(links) == 0 {
		return links, err
	}
	exclusions, err := s.storedExclusions()
	if err != nil {
		return nil, err
	}
	links, _ = effectiveManualPairDecisions(links, exclusions)
	return links, nil
}

// TakeExclusion deletes the pair's exclusion in either order and returns the
// row it deleted. The read and the delete share one transaction.
func (s *SQLiteResourceStore) TakeExclusion(resourceA, resourceB string) (ResourceExclusion, bool, error) {
	a, b := normalizePair(resourceA, resourceB)
	if a == "" || b == "" {
		return ResourceExclusion{}, false, fmt.Errorf("resource IDs required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return ResourceExclusion{}, false, fmt.Errorf("begin take of resource exclusion %q<->%q: %w", a, b, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var taken ResourceExclusion
	err = tx.QueryRow(`SELECT resource_a, resource_b, reason, created_by, created_at FROM resource_exclusions
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)
		ORDER BY created_at DESC LIMIT 1`, a, b, b, a).
		Scan(&taken.ResourceA, &taken.ResourceB, &taken.Reason, &taken.CreatedBy, &taken.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ResourceExclusion{}, false, nil
	}
	if err != nil {
		return ResourceExclusion{}, false, fmt.Errorf("read resource exclusion %q<->%q: %w", a, b, err)
	}
	if _, err := tx.Exec(`DELETE FROM resource_exclusions
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)`, a, b, b, a); err != nil {
		return ResourceExclusion{}, false, fmt.Errorf("remove resource exclusion %q<->%q: %w", a, b, err)
	}
	if err := tx.Commit(); err != nil {
		return ResourceExclusion{}, false, fmt.Errorf("commit take of resource exclusion %q<->%q: %w", a, b, err)
	}
	committed = true
	taken.ResourceA = CanonicalResourceID(taken.ResourceA)
	taken.ResourceB = CanonicalResourceID(taken.ResourceB)
	return taken, true, nil
}

// RestoreExclusion records the exclusion, with its original time, reason and
// author, unless the pair has an exclusion in either order or a link recorded
// at or after the exclusion's time (an older link row is superseded by it).
// The check and the insert share one transaction.
func (s *SQLiteResourceStore) RestoreExclusion(exclusion ResourceExclusion) (bool, error) {
	if exclusion.ResourceA == "" || exclusion.ResourceB == "" {
		return false, fmt.Errorf("resource IDs required")
	}
	a, b := normalizePair(exclusion.ResourceA, exclusion.ResourceB)
	if exclusion.CreatedAt.IsZero() {
		exclusion.CreatedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin restore of resource exclusion %q<->%q: %w", a, b, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var exclusions int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM resource_exclusions
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)`,
		a, b, b, a).Scan(&exclusions); err != nil {
		return false, fmt.Errorf("read exclusions of resource pair %q<->%q: %w", a, b, err)
	}
	if exclusions > 0 {
		return false, nil
	}
	linkTimes, err := tx.Query(`SELECT created_at FROM resource_links
		WHERE (resource_a = ? AND resource_b = ?) OR (resource_a = ? AND resource_b = ?)`, a, b, b, a)
	if err != nil {
		return false, fmt.Errorf("read links of resource pair %q<->%q: %w", a, b, err)
	}
	newerLink := false
	for linkTimes.Next() {
		var linkedAt time.Time
		if err := linkTimes.Scan(&linkedAt); err != nil {
			_ = linkTimes.Close()
			return false, fmt.Errorf("scan link time of resource pair %q<->%q: %w", a, b, err)
		}
		if !linkedAt.Before(exclusion.CreatedAt) {
			newerLink = true
		}
	}
	if err := linkTimes.Err(); err != nil {
		_ = linkTimes.Close()
		return false, fmt.Errorf("iterate links of resource pair %q<->%q: %w", a, b, err)
	}
	if err := linkTimes.Close(); err != nil {
		return false, fmt.Errorf("close links of resource pair %q<->%q: %w", a, b, err)
	}
	if newerLink {
		return false, nil
	}
	if _, err := tx.Exec(`
		INSERT INTO resource_exclusions (resource_a, resource_b, reason, created_by, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, a, b, exclusion.Reason, exclusion.CreatedBy, exclusion.CreatedAt); err != nil {
		return false, fmt.Errorf("restore resource exclusion %q<->%q: %w", a, b, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit restore of resource exclusion %q<->%q: %w", a, b, err)
	}
	committed = true
	return true, nil
}

// GetExclusions returns the exclusions that are their pair's latest operator
// decision.
func (s *SQLiteResourceStore) GetExclusions() ([]ResourceExclusion, error) {
	exclusions, err := s.storedExclusions()
	if err != nil || len(exclusions) == 0 {
		return exclusions, err
	}
	links, err := s.storedLinks()
	if err != nil {
		return nil, err
	}
	_, exclusions = effectiveManualPairDecisions(links, exclusions)
	return exclusions, nil
}

func (s *SQLiteResourceStore) storedLinks() (links []ResourceLink, err error) {
	rows, err := s.db.Query(`SELECT resource_a, resource_b, primary_id, reason, created_by, created_at FROM resource_links`)
	if err != nil {
		return nil, fmt.Errorf("query resource links: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close resource links rows: %w", closeErr)
			if err != nil {
				err = errors.Join(err, wrappedCloseErr)
				return
			}
			err = wrappedCloseErr
		}
	}()

	for rows.Next() {
		var link ResourceLink
		if scanErr := rows.Scan(&link.ResourceA, &link.ResourceB, &link.PrimaryID, &link.Reason, &link.CreatedBy, &link.CreatedAt); scanErr != nil {
			return nil, fmt.Errorf("scan resource link row: %w", scanErr)
		}
		link.ResourceA = CanonicalResourceID(link.ResourceA)
		link.ResourceB = CanonicalResourceID(link.ResourceB)
		link.PrimaryID = CanonicalResourceID(link.PrimaryID)
		links = append(links, link)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("iterate resource links rows: %w", rowsErr)
	}
	return links, nil
}

func (s *SQLiteResourceStore) storedExclusions() (exclusions []ResourceExclusion, err error) {
	rows, err := s.db.Query(`SELECT resource_a, resource_b, reason, created_by, created_at FROM resource_exclusions`)
	if err != nil {
		return nil, fmt.Errorf("query resource exclusions: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close resource exclusions rows: %w", closeErr)
			if err != nil {
				err = errors.Join(err, wrappedCloseErr)
				return
			}
			err = wrappedCloseErr
		}
	}()

	for rows.Next() {
		var exclusion ResourceExclusion
		if scanErr := rows.Scan(&exclusion.ResourceA, &exclusion.ResourceB, &exclusion.Reason, &exclusion.CreatedBy, &exclusion.CreatedAt); scanErr != nil {
			return nil, fmt.Errorf("scan resource exclusion row: %w", scanErr)
		}
		exclusion.ResourceA = CanonicalResourceID(exclusion.ResourceA)
		exclusion.ResourceB = CanonicalResourceID(exclusion.ResourceB)
		exclusions = append(exclusions, exclusion)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("iterate resource exclusions rows: %w", rowsErr)
	}
	return exclusions, nil
}

const (
	resourceChangesRetention = 30 * 24 * time.Hour
	actionAuditsRetention    = 90 * 24 * time.Hour
	actionLifecycleRetention = 90 * 24 * time.Hour
	exportAuditsRetention    = 90 * 24 * time.Hour
	loopReportsRetention     = 30 * 24 * time.Hour
	retentionInterval        = 1 * time.Hour
	initialRetentionDelay    = 30 * time.Second
	maxUnifiedReclaimPages   = 50000
	// maxResourceChangesRows bounds resource_changes even inside the
	// retention window: time-based pruning alone cannot contain a
	// pathological writer (the demo hit 1.6M rows in three days), and an
	// unbounded table starves the store's single connection until prunes
	// themselves fail with SQLITE_BUSY.
	maxResourceChangesRows = 200000
)

// migrateAutoVacuum ensures the database uses incremental auto-vacuum so that
// deleted-row pages can be returned to the OS via PRAGMA incremental_vacuum.
// For databases created before auto_vacuum(INCREMENTAL) was in the DSN, a
// one-time VACUUM restructures the file. Without this, retention deletes rows
// but the file never shrinks (GitHub issue #1496).
func (s *SQLiteResourceStore) migrateAutoVacuum() {
	var mode int
	if err := s.db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
		log.Printf("unifiedresources: failed to check auto_vacuum mode: %v", err)
		return
	}
	if mode == 2 {
		return
	}

	log.Printf("[INFO] unified_resources: converting database to incremental auto-vacuum (one-time migration)")
	start := time.Now()

	if _, err := s.db.Exec("PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		log.Printf("unifiedresources: failed to set auto_vacuum mode: %v", err)
		return
	}
	if _, err := s.db.Exec("VACUUM"); err != nil {
		log.Printf("unifiedresources: auto-vacuum migration VACUUM failed (will retry next restart): %v", err)
		return
	}

	log.Printf("[INFO] unified_resources: auto-vacuum migration complete in %s", time.Since(start).Round(time.Millisecond))
}

// reclaimFreePages returns freed pages to the OS. auto_vacuum is INCREMENTAL,
// so deleted-row pages sit on the freelist until reclaimed here. Capped at
// maxReclaimPages per cycle so a large backlog drains over several hourly
// cycles instead of holding the write lock for minutes at once.
func (s *SQLiteResourceStore) reclaimFreePages() {
	var freelist int64
	if err := s.db.QueryRow(`PRAGMA freelist_count`).Scan(&freelist); err != nil {
		log.Printf("unifiedresources: failed to read freelist_count: %v", err)
		return
	}
	if freelist == 0 {
		return
	}
	pages := freelist
	if pages > maxUnifiedReclaimPages {
		pages = maxUnifiedReclaimPages
	}
	if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, pages)); err != nil {
		log.Printf("unifiedresources: incremental vacuum failed: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Printf("unifiedresources: WAL checkpoint failed: %v", err)
	}
}

// startRetentionLoop launches a background goroutine that periodically
// prunes old rows from append-only tables and reclaims freed space.
// Without this, resource_changes, action_audits, and related tables grow
// without bound and the database file never shrinks (GitHub issue #1496).
// Returns a stop channel; closing it signals the goroutine to exit.
func (s *SQLiteResourceStore) startRetentionLoop() (chan struct{}, chan struct{}) {
	return s.startRetentionLoopWithDelays(initialRetentionDelay, retentionInterval)
}

func (s *SQLiteResourceStore) startRetentionLoopWithDelays(initialDelay, interval time.Duration) (chan struct{}, chan struct{}) {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		initial := time.NewTimer(initialDelay)
		defer initial.Stop()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-initial.C:
				s.pruneOldRecords()
			case <-ticker.C:
				s.pruneOldRecords()
			}
		}
	}()
	return stop, done
}

// capResourceChanges deletes the oldest resource_changes rows beyond limit,
// keeping the newest rows by observed_at.
func (s *SQLiteResourceStore) capResourceChanges(limit int) (int64, error) {
	res, err := s.db.Exec(
		`DELETE FROM resource_changes WHERE rowid IN (
			SELECT rowid FROM resource_changes
			ORDER BY observed_at DESC
			LIMIT -1 OFFSET ?
		)`,
		limit,
	)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

func (s *SQLiteResourceStore) pruneOldRecords() {
	now := time.Now()
	changesCutoff := now.Add(-resourceChangesRetention)
	auditsCutoff := now.Add(-actionAuditsRetention)
	lifecycleCutoff := now.Add(-actionLifecycleRetention)
	exportCutoff := now.Add(-exportAuditsRetention)
	loopReportsCutoff := now.Add(-loopReportsRetention)

	tsFmt := "2006-01-02T15:04:05Z"
	var totalDeleted int64

	res, err := s.db.Exec(
		`DELETE FROM resource_changes WHERE observed_at < ? OR observed_at IS NULL`,
		changesCutoff.UTC().Format(tsFmt),
	)
	if err != nil {
		log.Printf("unifiedresources: failed to prune resource_changes: %v", err)
	} else if affected, _ := res.RowsAffected(); affected > 0 {
		totalDeleted += affected
	}

	if affected, err := s.capResourceChanges(maxResourceChangesRows); err != nil {
		log.Printf("unifiedresources: failed to cap resource_changes: %v", err)
	} else if affected > 0 {
		totalDeleted += affected
	}
	// History-only aliases need not outlive all records for either identifier.
	// This never removes canonical identity pins or authority-bearing state.
	if _, err := s.db.Exec(`DELETE FROM resource_history_aliases
		WHERE NOT EXISTS (SELECT 1 FROM resource_changes WHERE canonical_id = resource_history_aliases.source_id)
		AND NOT EXISTS (SELECT 1 FROM resource_changes WHERE canonical_id = resource_history_aliases.canonical_id)`); err != nil {
		log.Printf("unifiedresources: failed to prune resource history identities: %v", err)
	}

	res, err = s.db.Exec(
		`DELETE FROM action_audits WHERE created_at < ?`,
		auditsCutoff.UTC().Format(tsFmt),
	)
	if err != nil {
		log.Printf("unifiedresources: failed to prune action_audits: %v", err)
	} else if affected, _ := res.RowsAffected(); affected > 0 {
		totalDeleted += affected
	}

	res, err = s.db.Exec(
		`DELETE FROM action_lifecycle_events WHERE timestamp < ?`,
		lifecycleCutoff.UTC().Format(tsFmt),
	)
	if err != nil {
		log.Printf("unifiedresources: failed to prune action_lifecycle_events: %v", err)
	} else if affected, _ := res.RowsAffected(); affected > 0 {
		totalDeleted += affected
	}

	res, err = s.db.Exec(
		`DELETE FROM export_audits WHERE timestamp < ?`,
		exportCutoff.UTC().Format(tsFmt),
	)
	if err != nil {
		log.Printf("unifiedresources: failed to prune export_audits: %v", err)
	} else if affected, _ := res.RowsAffected(); affected > 0 {
		totalDeleted += affected
	}

	res, err = s.db.Exec(
		`DELETE FROM loop_reports WHERE started_at < ?`,
		loopReportsCutoff.UTC().Format(tsFmt),
	)
	if err != nil {
		log.Printf("unifiedresources: failed to prune loop_reports: %v", err)
	} else if affected, _ := res.RowsAffected(); affected > 0 {
		totalDeleted += affected
	}

	if totalDeleted > 0 {
		log.Printf("unifiedresources: pruned %d old records (changes<%s, audits<%s, lifecycle<%s, exports<%s, loop_reports<%s)",
			totalDeleted,
			changesCutoff.Format("2006-01-02"),
			auditsCutoff.Format("2006-01-02"),
			lifecycleCutoff.Format("2006-01-02"),
			exportCutoff.Format("2006-01-02"),
			loopReportsCutoff.Format("2006-01-02"))
	}

	s.reclaimFreePages()
}

func (s *SQLiteResourceStore) Close() error {
	if s == nil {
		return nil
	}
	var closeErr error
	s.closeOnce.Do(func() {
		if s.borrowedFrom != nil {
			if s.pathGate != nil {
				s.pathGate.mu.Lock()
				s.borrowedFrom.borrowedReaders--
				s.pathGate.cond.Broadcast()
				s.pathGate.mu.Unlock()
				releaseSQLitePathGate(s.pathGate)
			}
			return
		}
		if s.readOnlySnapshot {
			if s.db != nil {
				if err := s.db.Close(); err != nil {
					closeErr = fmt.Errorf("close resources db %q: %w", s.dbPath, err)
				}
			}
			return
		}
		if s.pathGate != nil {
			s.pathGate.mu.Lock()
			delete(s.pathGate.activeWriters, s)
			for s.borrowedReaders > 0 {
				s.pathGate.cond.Wait()
			}
			s.pathGate.mu.Unlock()
		}
		if s.retentionStop != nil {
			s.retentionStopOnce.Do(func() {
				close(s.retentionStop)
			})
		}
		if s.retentionDone != nil {
			<-s.retentionDone
		}
		if s.db != nil {
			if err := s.db.Close(); err != nil {
				closeErr = fmt.Errorf("close resources db %q: %w", s.dbPath, err)
			}
		}
		if s.pathGate != nil {
			s.pathGate.mu.Lock()
			s.pathGate.openWriters--
			s.pathGate.cond.Broadcast()
			s.pathGate.mu.Unlock()
			releaseSQLitePathGate(s.pathGate)
		}
	})
	return closeErr
}

func (s *SQLiteResourceStore) UpsertResourceIdentityPins(pins []ResourceIdentityPin) error {
	return s.writeResourceIdentityPins(pins, false)
}

func (s *SQLiteResourceStore) ReplaceResourceIdentityPins(pins []ResourceIdentityPin) error {
	return s.writeResourceIdentityPins(pins, true)
}

// writeResourceIdentityPins upserts pins. An upsert keeps a stored field the
// pin leaves empty; a replace writes the pin as the whole row.
func (s *SQLiteResourceStore) isReadOnly() bool {
	return s != nil && (s.readOnlySnapshot || s.borrowedFrom != nil)
}

func (s *SQLiteResourceStore) writeResourceIdentityPins(pins []ResourceIdentityPin, replace bool) error {
	if s.isReadOnly() {
		return ErrReadOnlyStore
	}
	if len(pins) == 0 {
		return nil
	}
	write := `INSERT INTO resource_identities (canonical_id, resource_type, machine_id, dmi_uuid, cluster_name, primary_hostname)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(canonical_id) DO UPDATE SET
				resource_type = excluded.resource_type,
				machine_id = COALESCE(excluded.machine_id, resource_identities.machine_id),
				dmi_uuid = COALESCE(excluded.dmi_uuid, resource_identities.dmi_uuid),
				cluster_name = COALESCE(NULLIF(excluded.cluster_name, ''), resource_identities.cluster_name),
				primary_hostname = COALESCE(NULLIF(excluded.primary_hostname, ''), resource_identities.primary_hostname),
				updated_at = CURRENT_TIMESTAMP`
	if replace {
		write = `INSERT INTO resource_identities (canonical_id, resource_type, machine_id, dmi_uuid, cluster_name, primary_hostname)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(canonical_id) DO UPDATE SET
				resource_type = excluded.resource_type,
				machine_id = excluded.machine_id,
				dmi_uuid = excluded.dmi_uuid,
				cluster_name = excluded.cluster_name,
				primary_hostname = excluded.primary_hostname,
				updated_at = CURRENT_TIMESTAMP`
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin identity pin upsert: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	for _, pin := range pins {
		pin = pin.normalized()
		if pin.CanonicalID == "" || !pin.hasStrongKey() {
			continue
		}
		// A strong identity key can only belong to one canonical resource.
		// When a key moves (host reinstalled, cluster slot re-occupied by a
		// different machine), the new pin claims it and stale rows go.
		if _, err := tx.Exec(`DELETE FROM resource_identities WHERE canonical_id != ? AND (
				(machine_id IS NOT NULL AND machine_id = ?)
				OR (dmi_uuid IS NOT NULL AND dmi_uuid = ?)
				OR (cluster_name IS NOT NULL AND cluster_name != '' AND cluster_name = ? AND primary_hostname = ?)
			)`,
			pin.CanonicalID,
			nullIfEmptyArg(pin.MachineID),
			nullIfEmptyArg(pin.DMIUUID),
			pin.ClusterName,
			pin.Hostname,
		); err != nil {
			return fmt.Errorf("clear conflicting identity pins for %q: %w", pin.CanonicalID, err)
		}
		if _, err := tx.Exec(write,
			pin.CanonicalID,
			string(pin.ResourceType),
			nullIfEmptyArg(pin.MachineID),
			nullIfEmptyArg(pin.DMIUUID),
			pin.ClusterName,
			pin.Hostname,
		); err != nil {
			return fmt.Errorf("upsert identity pin for %q: %w", pin.CanonicalID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit identity pin upsert: %w", err)
	}
	committed = true

	s.identityPinMu.Lock()
	s.identityPinFresh = false
	s.identityPinMu.Unlock()
	return nil
}

func nullIfEmptyArg(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return strings.TrimSpace(value)
}

func (s *SQLiteResourceStore) ListResourceIdentityPins() ([]ResourceIdentityPin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queryResourceIdentityPins()
}

func (s *SQLiteResourceStore) queryResourceIdentityPins() ([]ResourceIdentityPin, error) {
	rows, err := s.db.Query(`SELECT canonical_id, resource_type, COALESCE(machine_id, ''), COALESCE(dmi_uuid, ''), COALESCE(cluster_name, ''), COALESCE(primary_hostname, '') FROM resource_identities`)
	if err != nil {
		return nil, fmt.Errorf("query identity pins: %w", err)
	}
	defer rows.Close()

	var pins []ResourceIdentityPin
	for rows.Next() {
		var pin ResourceIdentityPin
		var resourceType string
		if err := rows.Scan(&pin.CanonicalID, &resourceType, &pin.MachineID, &pin.DMIUUID, &pin.ClusterName, &pin.Hostname); err != nil {
			return nil, fmt.Errorf("scan identity pin row: %w", err)
		}
		pin.ResourceType = ResourceType(resourceType)
		pins = append(pins, pin.normalized())
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate identity pin rows: %w", err)
	}
	return pins, nil
}

// resourceChangeIDSet expands a canonical ID to the set of IDs its journal
// rows may have been recorded under. Canonical IDs minted before the host's
// strongest identity key was known hash a weaker key (cluster+hostname during
// a boot window vs machine ID in steady state); the pinned identity makes
// every era's ID recomputable, so reads merge the eras without rewriting
// history. Resources without pins (Proxmox guests, record-declared eras)
// merge through the durable canonical_id_successions record instead. Unknown
// IDs expand to themselves.
func (s *SQLiteResourceStore) resourceChangeIDSet(canonicalID string) ([]string, error) {
	canonicalID = CanonicalResourceID(canonicalID)
	if canonicalID == "" {
		return nil, nil
	}

	s.identityPinMu.Lock()
	if !s.identityPinFresh && !s.resourceChangesMissingIdentitiesTable {
		pins, err := s.queryResourceIdentityPins()
		if err == nil {
			s.identityPinCache = pins
			s.identityPinFresh = true
		}
	}
	pins := s.identityPinCache
	s.identityPinMu.Unlock()

	return s.expandHistoryAliases(expandResourceChangeIDs(canonicalID, pins, s.successionMap()))
}

func expandResourceChangeIDs(canonicalID string, pins []ResourceIdentityPin, successors map[string]string) []string {
	ids := []string{canonicalID}
	for _, pin := range pins {
		eraIDs := pin.EraIDs()
		for _, eraID := range eraIDs {
			if eraID == canonicalID {
				ids = eraIDs
				break
			}
		}
		if len(ids) > 1 {
			break
		}
	}
	return appendSupersededChangeIDs(ids, successors)
}

// appendSupersededChangeIDs walks the succession record backwards from the
// requested IDs so journal rows written under any retired predecessor era
// stay readable, including chained eras (A succeeded into B, B into C).
func appendSupersededChangeIDs(ids []string, successors map[string]string) []string {
	if len(successors) == 0 || len(ids) == 0 {
		return ids
	}
	predecessors := make(map[string][]string, len(successors))
	for oldID, newID := range successors {
		predecessors[newID] = append(predecessors[newID], oldID)
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	queue := append([]string(nil), ids...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, oldID := range predecessors[id] {
			if _, dup := seen[oldID]; dup {
				continue
			}
			seen[oldID] = struct{}{}
			ids = append(ids, oldID)
			queue = append(queue, oldID)
		}
	}
	return ids
}

func (s *SQLiteResourceStore) RecordChange(change ResourceChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return recordChangeSQL(s.db, change, s.resourceChangesHasTimestamp)
}

func recordChangeSQL(execer sqlExecutor, change ResourceChange, includeTimestamp bool) error {
	relJSON, _ := json.Marshal(change.RelatedResources)
	metaJSON, _ := json.Marshal(change.Metadata)

	columns := []string{"id", "canonical_id", "observed_at"}
	values := []any{change.ID, CanonicalResourceID(change.ResourceID), change.ObservedAt.UTC()}
	if includeTimestamp {
		columns = append(columns, "timestamp")
		values = append(values, change.ObservedAt.UTC())
	}
	columns = append(columns,
		"occurred_at",
		"kind",
		"from_state",
		"to_state",
		"source_type",
		"source_adapter",
		"actor",
		"confidence",
		"reason",
		"related_resources",
		"metadata_json",
	)
	values = append(values,
		change.OccurredAt,
		string(change.Kind),
		change.From,
		change.To,
		change.SourceType,
		change.SourceAdapter,
		change.Actor,
		string(change.Confidence),
		change.Reason,
		string(relJSON),
		string(metaJSON),
	)

	placeholders := make([]string, len(columns))
	for i := range placeholders {
		placeholders[i] = "?"
	}

	_, err := execer.Exec(
		`INSERT INTO resource_changes (`+strings.Join(columns, ", ")+`) VALUES (`+strings.Join(placeholders, ", ")+`) ON CONFLICT(id) DO NOTHING`,
		values...,
	)
	if err != nil {
		return fmt.Errorf("insert resource change: %w", err)
	}
	return nil
}

// ResourceHistoryIDs expands read-only history identities. These aliases do
// not authorize actions or change the resource identity recorded on evidence.
func (s *SQLiteResourceStore) ResourceHistoryIDs(resourceID string) ([]string, error) {
	return s.resourceChangeIDSet(resourceID)
}

func (m *MemoryStore) ResourceHistoryIDs(resourceID string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := m.resourceChangeIDSetLocked(CanonicalResourceID(resourceID))
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		result = append(result, id)
	}
	sort.Strings(result)
	return result, nil
}

func (s *SQLiteResourceStore) GetRecentChanges(canonicalID string, since time.Time, limit int) ([]ResourceChange, error) {
	return s.GetRecentChangesFiltered(canonicalID, since, limit, ResourceChangeFilters{})
}

func (s *SQLiteResourceStore) GetRecentChangesFiltered(canonicalID string, since time.Time, limit int, filters ResourceChangeFilters) ([]ResourceChange, error) {
	observedAtExpr := s.resourceChangesObservedAtExpr()
	sourceTypeExpr := s.resourceChangesSourceTypeExpr()
	sourceAdapterExpr := s.resourceChangesSourceAdapterExpr()
	query := `
		SELECT id, canonical_id, ` + observedAtExpr + `, ` + s.resourceChangesOccurredAtExpr() + `, COALESCE(kind, ''), COALESCE(from_state, ''), COALESCE(to_state, ''), ` + sourceTypeExpr + `, ` + sourceAdapterExpr + `, ` + s.resourceChangesActorExprForSchema() + `, ` + s.resourceChangesConfidenceExprForSchema() + `, COALESCE(reason, ''), ` + s.resourceChangesRelatedResourcesExprForSchema() + `, ` + s.resourceChangesMetadataJSONExprForSchema() + `
		FROM resource_changes`

	args := []any{}
	conditions := []string{}
	canonicalID = CanonicalResourceID(canonicalID)
	if canonicalID != "" {
		ids, err := s.resourceChangeIDSet(canonicalID)
		if err != nil {
			return nil, err
		}
		conditions, args = s.appendRecentChangeResourceCondition(conditions, args, ids, filters.IncludeRelated)
	} else {
		conditions = append(conditions, observedAtExpr+" >= ?")
		args = append(args, since.UTC())
	}
	if !since.IsZero() && canonicalID != "" {
		conditions = append(conditions, observedAtExpr+" >= ?")
		args = append(args, since.UTC())
	}
	conditions, args = s.appendRecentChangeFilterConditions(conditions, args, filters, observedAtExpr, sourceTypeExpr, sourceAdapterExpr)
	if len(conditions) > 0 {
		query += "\n\t\tWHERE " + strings.Join(conditions, " AND ")
	}
	query += `
		ORDER BY ` + observedAtExpr + ` DESC, id DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query resource changes: %w", err)
	}
	defer rows.Close()

	var changes []ResourceChange
	for rows.Next() {
		var c ResourceChange
		var conf, kindStr string
		var relText, metaText sql.NullString
		var observedAt any

		if err := rows.Scan(&c.ID, &c.ResourceID, &observedAt, &c.OccurredAt, &kindStr, &c.From, &c.To, &c.SourceType, &c.SourceAdapter, &c.Actor, &conf, &c.Reason, &relText, &metaText); err != nil {
			return nil, fmt.Errorf("scan resource change row: %w", err)
		}
		parsedObservedAt, err := parseResourceChangeTime(observedAt)
		if err != nil {
			return nil, fmt.Errorf("parse resource change observed_at for %q: %w", c.ID, err)
		}
		c.ObservedAt = parsedObservedAt
		c.ResourceID = CanonicalResourceID(c.ResourceID)

		c.Kind = ChangeKind(kindStr)
		c.Confidence = ChangeConfidence(conf)

		if relText.Valid && relText.String != "" {
			_ = json.Unmarshal([]byte(relText.String), &c.RelatedResources)
		}
		if metaText.Valid && metaText.String != "" {
			_ = json.Unmarshal([]byte(metaText.String), &c.Metadata)
		}

		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resource change rows: %w", err)
	}
	return changes, nil
}

func parseResourceChangeTime(value any) (time.Time, error) {
	switch v := value.(type) {
	case time.Time:
		return v, nil
	case string:
		return parseResourceChangeTimeString(v)
	case []byte:
		return parseResourceChangeTimeString(string(v))
	case nil:
		return time.Time{}, nil
	default:
		return time.Time{}, fmt.Errorf("unsupported time value type %T", value)
	}
}

func parseResourceChangeTimeString(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time value %q", value)
}

// lastResourceStateReader is the optional store read behind restart
// continuity. It maps every canonical resource ID the change history holds a
// record for to the to-state of its newest state transition ("" when it has
// none). Stores without it make every resource look new after a restart.
type lastResourceStateReader interface {
	LastResourceStates() (map[string]string, error)
}

// LastResourceStates maps each canonical resource ID with at least one
// recorded change to the to-state of its newest state transition, or "" when
// it has no state transition. Newest is judged on parsed observation times,
// because stored timestamps mix text formats; equal times prefer the greater
// change ID.
func (s *SQLiteResourceStore) LastResourceStates() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	states := make(map[string]string)
	idRows, err := s.db.Query(`SELECT DISTINCT canonical_id FROM resource_changes`)
	if err != nil {
		return nil, fmt.Errorf("read changed resources: %w", err)
	}
	for idRows.Next() {
		var id string
		if err := idRows.Scan(&id); err != nil {
			idRows.Close()
			return nil, fmt.Errorf("scan changed resource: %w", err)
		}
		states[id] = ""
	}
	if err := idRows.Err(); err != nil {
		idRows.Close()
		return nil, fmt.Errorf("read changed resources: %w", err)
	}
	idRows.Close()

	rows, err := s.db.Query(`SELECT canonical_id, COALESCE(to_state, ''), `+s.resourceChangesObservedAtExpr()+`, id FROM resource_changes WHERE kind = ?`, string(ChangeStateTransition))
	if err != nil {
		return nil, fmt.Errorf("read last resource states: %w", err)
	}
	defer rows.Close()
	newest := make(map[string]resourceStateMark, len(states))
	for rows.Next() {
		var canonicalID, state, changeID string
		var observedRaw any
		if err := rows.Scan(&canonicalID, &state, &observedRaw, &changeID); err != nil {
			return nil, fmt.Errorf("scan last resource state: %w", err)
		}
		observedAt, err := parseResourceChangeTime(observedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse resource change time: %w", err)
		}
		mark := resourceStateMark{observedAt: observedAt, changeID: changeID}
		if current, ok := newest[canonicalID]; ok && !mark.newerThan(current) {
			continue
		}
		newest[canonicalID] = mark
		states[canonicalID] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read last resource states: %w", err)
	}
	return states, nil
}

// resourceStateMark orders state transitions for LastResourceStates.
type resourceStateMark struct {
	observedAt time.Time
	changeID   string
}

func (m resourceStateMark) newerThan(other resourceStateMark) bool {
	if !m.observedAt.Equal(other.observedAt) {
		return m.observedAt.After(other.observedAt)
	}
	return m.changeID > other.changeID
}

func (s *SQLiteResourceStore) CountRecentChanges(canonicalID string, since time.Time) (int, error) {
	return s.CountRecentChangesFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (s *SQLiteResourceStore) CountRecentChangesFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (int, error) {
	ids, err := s.resourceChangeIDSet(canonicalID)
	if err != nil {
		return 0, err
	}
	query, args := s.buildRecentChangeCountQuery(
		ids,
		since,
		filters,
		"SELECT COUNT(*) FROM resource_changes",
		s.resourceChangesObservedAtExpr(),
		s.resourceChangesSourceTypeExpr(),
		s.resourceChangesSourceAdapterExpr(),
	)

	s.mu.Lock()
	defer s.mu.Unlock()

	var count int
	if err := s.db.QueryRow(query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("count resource changes: %w", err)
	}
	return count, nil
}

func (s *SQLiteResourceStore) CountRecentChangesByKind(canonicalID string, since time.Time) (map[ChangeKind]int, error) {
	return s.CountRecentChangesByKindFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (s *SQLiteResourceStore) CountRecentChangesByKindFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeKind]int, error) {
	ids, err := s.resourceChangeIDSet(canonicalID)
	if err != nil {
		return nil, err
	}
	query, args := s.buildRecentChangeCountQuery(
		ids,
		since,
		filters,
		"SELECT COALESCE(kind, ''), COUNT(*) FROM resource_changes",
		s.resourceChangesObservedAtExpr(),
		s.resourceChangesSourceTypeExpr(),
		s.resourceChangesSourceAdapterExpr(),
	)
	query += ` GROUP BY kind`

	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query resource change counts by kind: %w", err)
	}
	defer rows.Close()

	counts := make(map[ChangeKind]int)
	for rows.Next() {
		var kind string
		var count int
		if err := rows.Scan(&kind, &count); err != nil {
			return nil, fmt.Errorf("scan resource change kind count row: %w", err)
		}
		if kind == "" {
			continue
		}
		counts[ChangeKind(kind)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resource change kind count rows: %w", err)
	}
	return counts, nil
}

func (s *SQLiteResourceStore) CountRecentChangesBySourceType(canonicalID string, since time.Time) (map[ChangeSourceType]int, error) {
	return s.CountRecentChangesBySourceTypeFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (s *SQLiteResourceStore) CountRecentChangesBySourceTypeFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceType]int, error) {
	ids, err := s.resourceChangeIDSet(canonicalID)
	if err != nil {
		return nil, err
	}
	sourceTypeExpr := s.resourceChangesSourceTypeExpr()
	query, args := s.buildRecentChangeCountQuery(
		ids,
		since,
		filters,
		"SELECT "+sourceTypeExpr+", COUNT(*) FROM resource_changes",
		s.resourceChangesObservedAtExpr(),
		sourceTypeExpr,
		s.resourceChangesSourceAdapterExpr(),
	)
	query += ` GROUP BY ` + sourceTypeExpr

	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query resource change counts by source type: %w", err)
	}
	defer rows.Close()

	counts := make(map[ChangeSourceType]int)
	for rows.Next() {
		var sourceType string
		var count int
		if err := rows.Scan(&sourceType, &count); err != nil {
			return nil, fmt.Errorf("scan resource change source type count row: %w", err)
		}
		if sourceType == "" {
			continue
		}
		counts[ChangeSourceType(sourceType)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resource change source type count rows: %w", err)
	}
	return counts, nil
}

func (s *SQLiteResourceStore) CountRecentChangesBySourceAdapter(canonicalID string, since time.Time) (map[ChangeSourceAdapter]int, error) {
	return s.CountRecentChangesBySourceAdapterFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (s *SQLiteResourceStore) CountRecentChangesBySourceAdapterFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceAdapter]int, error) {
	ids, err := s.resourceChangeIDSet(canonicalID)
	if err != nil {
		return nil, err
	}
	sourceAdapterExpr := s.resourceChangesSourceAdapterExpr()
	query, args := s.buildRecentChangeCountQuery(
		ids,
		since,
		filters,
		"SELECT "+sourceAdapterExpr+", COUNT(*) FROM resource_changes",
		s.resourceChangesObservedAtExpr(),
		s.resourceChangesSourceTypeExpr(),
		sourceAdapterExpr,
	)
	query += ` GROUP BY ` + sourceAdapterExpr

	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query resource change counts by source adapter: %w", err)
	}
	defer rows.Close()

	counts := make(map[ChangeSourceAdapter]int)
	for rows.Next() {
		var sourceAdapter string
		var count int
		if err := rows.Scan(&sourceAdapter, &count); err != nil {
			return nil, fmt.Errorf("scan resource change source adapter count row: %w", err)
		}
		if sourceAdapter == "" {
			continue
		}
		counts[ChangeSourceAdapter(sourceAdapter)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resource change source adapter count rows: %w", err)
	}
	return counts, nil
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func actionAuditSQLArgs(record ActionAuditRecord) ([]any, error) {
	requestJSON, err := json.Marshal(record.Request)
	if err != nil {
		return nil, fmt.Errorf("marshal action request: %w", err)
	}
	planJSON, err := json.Marshal(record.Plan)
	if err != nil {
		return nil, fmt.Errorf("marshal action plan: %w", err)
	}
	approvalsJSON, err := json.Marshal(record.Approvals)
	if err != nil {
		return nil, fmt.Errorf("marshal action approvals: %w", err)
	}
	resultJSON, err := json.Marshal(record.Result)
	if err != nil {
		return nil, fmt.Errorf("marshal action result: %w", err)
	}
	verificationOutcomeJSON, err := json.Marshal(record.VerificationOutcome)
	if err != nil {
		return nil, fmt.Errorf("marshal verification outcome: %w", err)
	}
	var originJSON any
	if origin := NormalizeActionOrigin(record.Origin); origin != nil {
		encoded, err := json.Marshal(origin)
		if err != nil {
			return nil, fmt.Errorf("marshal action origin: %w", err)
		}
		originJSON = string(encoded)
	}

	return []any{record.ID, record.ID, CanonicalResourceID(record.Request.ResourceID), record.Request.RequestID, record.CreatedAt.UTC(), record.UpdatedAt.UTC(), string(record.State), record.DecisionRevision, string(requestJSON), string(planJSON), string(approvalsJSON), string(resultJSON), string(verificationOutcomeJSON), originJSON}, nil
}

func insertActionAuditSQL(exec sqlExecutor, record ActionAuditRecord) (bool, error) {
	args, err := actionAuditSQLArgs(record)
	if err != nil {
		return false, err
	}
	result, err := exec.Exec(`
		INSERT INTO action_audits (id, action_id, canonical_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING
	`, args...)
	if err != nil {
		return false, fmt.Errorf("insert action audit: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read inserted action audit rows: %w", err)
	}
	return rows == 1, nil
}

func updateActionAuditSQL(exec sqlExecutor, record ActionAuditRecord, expectedStates ...ActionState) (bool, error) {
	args, err := actionAuditSQLArgs(record)
	if err != nil {
		return false, err
	}
	setArgs := append([]any(nil), args[1:]...)
	setArgs = append(setArgs, record.ID)
	placeholders := make([]string, len(expectedStates))
	for i, state := range expectedStates {
		placeholders[i] = "?"
		setArgs = append(setArgs, string(state))
	}
	setArgs = append(setArgs, args[8], args[9], firstNonNilString(args[13]))
	result, err := exec.Exec(`
		UPDATE action_audits SET
			action_id=?, canonical_id=?, request_id=?, created_at=?, updated_at=?, state=?, decision_revision=?,
			request_json=?, plan_json=?, approvals_json=?, result_json=?, verification_outcome_json=?, origin_json=?
		WHERE id=? AND state IN (`+strings.Join(placeholders, ",")+`)
		  AND request_json=? AND plan_json=? AND COALESCE(origin_json, '')=?
	`, setArgs...)
	if err != nil {
		return false, fmt.Errorf("update action audit: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read updated action audit rows: %w", err)
	}
	return rows == 1, nil
}

func updateActionDecisionSQL(exec sqlExecutor, record ActionAuditRecord, expectedRevision uint64) (bool, error) {
	if len(record.Approvals) == 0 {
		return false, ErrActionDecisionRevisionConflict
	}
	args, err := actionAuditSQLArgs(record)
	if err != nil {
		return false, err
	}
	var expectedApprovals []ActionApprovalRecord
	if len(record.Approvals) > 1 {
		expectedApprovals = record.Approvals[:len(record.Approvals)-1]
	}
	expectedApprovalsJSON, err := json.Marshal(expectedApprovals)
	if err != nil {
		return false, fmt.Errorf("marshal expected action approvals: %w", err)
	}
	setArgs := append([]any(nil), args[1:]...)
	setArgs = append(setArgs, record.ID, string(ActionStatePending), expectedRevision, string(expectedApprovalsJSON), args[8], args[9], firstNonNilString(args[13]))
	result, err := exec.Exec(`
		UPDATE action_audits SET
			action_id=?, canonical_id=?, request_id=?, created_at=?, updated_at=?, state=?, decision_revision=?,
			request_json=?, plan_json=?, approvals_json=?, result_json=?, verification_outcome_json=?, origin_json=?
		WHERE id=? AND state=? AND decision_revision=? AND approvals_json=?
		  AND request_json=? AND plan_json=? AND COALESCE(origin_json, '')=?
	`, setArgs...)
	if err != nil {
		return false, fmt.Errorf("update action decision: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read updated action decision rows: %w", err)
	}
	return rows == 1, nil
}

func firstNonNilString(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func normalizeActionAuditCreation(record ActionAuditRecord, initialEvents []ActionLifecycleEvent) (ActionAuditRecord, []ActionLifecycleEvent, error) {
	normalized, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return ActionAuditRecord{}, nil, err
	}
	// Redact known secret shapes from operator-authored text and command
	// output before persisting. The audit log is plaintext SQL; raw
	// secrets pasted into a reason field or echoed in command output
	// must not be retained.
	record = RedactAuditRecord(normalized)
	events := make([]ActionLifecycleEvent, len(initialEvents))
	seen := make(map[ActionState]struct{}, len(initialEvents))
	for i, event := range initialEvents {
		event, err = NormalizeActionLifecycleEvent(event)
		if err != nil {
			return ActionAuditRecord{}, nil, err
		}
		if event.ActionID != record.ID {
			return ActionAuditRecord{}, nil, fmt.Errorf("initial lifecycle event id %q does not match action audit id %q", event.ActionID, record.ID)
		}
		if _, duplicate := seen[event.State]; duplicate {
			return ActionAuditRecord{}, nil, fmt.Errorf("duplicate initial lifecycle state %q", event.State)
		}
		seen[event.State] = struct{}{}
		events[i] = event
	}
	return record, events, nil
}

func (s *SQLiteResourceStore) CreateActionAudit(record ActionAuditRecord, initialEvents []ActionLifecycleEvent) (ActionAuditRecord, bool, error) {
	requestIntent := record.Request
	record, events, err := normalizeActionAuditCreation(record, initialEvents)
	if err != nil {
		return ActionAuditRecord{}, false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return ActionAuditRecord{}, false, fmt.Errorf("begin action audit creation transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, err := insertActionAuditSQL(tx, record)
	if err != nil {
		return ActionAuditRecord{}, false, err
	}
	// The insert acquires SQLite's writer lock before request identity is read.
	// Concurrent store instances therefore cannot both accept different plans
	// for one request. A replay rolls back this tentative row and its transaction.
	excludeID := ""
	if created {
		excludeID = record.ID
	}
	if current, found, err := getActionAuditByRequestFrom(tx, requestIntent, record.Origin, excludeID); err != nil || found {
		return current, false, err
	}
	if !created {
		current, found, err := getActionAuditFrom(tx, record.ID)
		if err != nil {
			return ActionAuditRecord{}, false, err
		}
		if !found {
			return ActionAuditRecord{}, false, fmt.Errorf("action audit %q disappeared during creation", record.ID)
		}
		if !ActionAuditIdentityMatches(current, record) {
			return current, false, ErrActionIdentityConflict
		}
		if err := tx.Commit(); err != nil {
			return ActionAuditRecord{}, false, fmt.Errorf("commit action audit replay transaction: %w", err)
		}
		committed = true
		return current, false, nil
	}
	for _, event := range events {
		if err := recordActionLifecycleEventSQL(tx, event); err != nil {
			return ActionAuditRecord{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ActionAuditRecord{}, false, fmt.Errorf("commit action audit creation transaction: %w", err)
	}
	committed = true
	return record, true, nil
}

// RecordActionAudit is retained as an insert-only compatibility boundary.
// Production lifecycle code must use CreateActionAudit or a typed transition;
// replacing an existing record would permit state rewind.
func (s *SQLiteResourceStore) RecordActionAudit(record ActionAuditRecord) error {
	if s.isReadOnly() {
		return ErrReadOnlyStore
	}
	_, created, err := s.CreateActionAudit(record, nil)
	if err != nil {
		return err
	}
	if !created {
		return ErrActionAuditAlreadyExists
	}
	return nil
}

type actionAuditScanner interface {
	Scan(dest ...any) error
}

func scanActionAuditRecord(scanner actionAuditScanner) (ActionAuditRecord, error) {
	var record ActionAuditRecord
	var stateStr string
	var actionID, requestID string
	var requestJSON, planJSON, approvalsJSON, resultJSON, verificationOutcomeJSON, originJSON sql.NullString
	if err := scanner.Scan(&record.ID, &actionID, &requestID, &record.CreatedAt, &record.UpdatedAt, &stateStr, &record.DecisionRevision, &requestJSON, &planJSON, &approvalsJSON, &resultJSON, &verificationOutcomeJSON, &originJSON); err != nil {
		return ActionAuditRecord{}, err
	}

	record.State = ActionState(stateStr)
	if requestJSON.Valid && requestJSON.String != "" {
		if err := json.Unmarshal([]byte(requestJSON.String), &record.Request); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal action request: %w", err)
		}
	}
	if planJSON.Valid && planJSON.String != "" {
		if err := json.Unmarshal([]byte(planJSON.String), &record.Plan); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal action plan: %w", err)
		}
	}
	if approvalsJSON.Valid && approvalsJSON.String != "" {
		if err := json.Unmarshal([]byte(approvalsJSON.String), &record.Approvals); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal action approvals: %w", err)
		}
	}
	if resultJSON.Valid && resultJSON.String != "" && resultJSON.String != "null" {
		var result ExecutionResult
		if err := json.Unmarshal([]byte(resultJSON.String), &result); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal action result: %w", err)
		}
		record.Result = &result
	}
	if verificationOutcomeJSON.Valid && verificationOutcomeJSON.String != "" && verificationOutcomeJSON.String != "null" {
		var outcome VerificationOutcome
		if err := json.Unmarshal([]byte(verificationOutcomeJSON.String), &outcome); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal verification outcome: %w", err)
		}
		record.VerificationOutcome = outcome
	}
	record.VerificationOutcome = NormalizeVerificationOutcome(record.VerificationOutcome)
	if originJSON.Valid && originJSON.String != "" && originJSON.String != "null" {
		var origin ActionOrigin
		if err := json.Unmarshal([]byte(originJSON.String), &origin); err != nil {
			return ActionAuditRecord{}, fmt.Errorf("unmarshal action origin: %w", err)
		}
		record.Origin = NormalizeActionOrigin(&origin)
	}
	record.Request.RequestID = requestID
	record.Request.ResourceID = CanonicalResourceID(record.Request.ResourceID)
	_ = actionID
	return redactActionAuditRecordFromStore(record), nil
}

func redactActionAuditRecordFromStore(record ActionAuditRecord) ActionAuditRecord {
	return RedactAuditRecord(normalizeActionAuditRecordFromStore(record))
}

func normalizeActionAuditRecordFromStore(record ActionAuditRecord) ActionAuditRecord {
	normalized, err := NormalizeActionAuditRecord(record)
	if err == nil {
		return normalized
	}

	if record.Result != nil {
		result := *record.Result
		result.Output = strings.TrimSpace(result.Output)
		result.ErrorMessage = strings.TrimSpace(result.ErrorMessage)
		result.Verification = NormalizeActionVerificationResult(result.Verification)
		record.Result = &result
	}
	record.Verification = NormalizeActionVerificationResult(record.Verification)
	if record.Verification == nil && record.Result != nil {
		record.Verification = cloneActionVerificationResult(record.Result.Verification)
	}
	if record.Verification != nil && record.Result != nil {
		result := *record.Result
		result.Verification = cloneActionVerificationResult(record.Verification)
		record.Result = &result
	}
	record.VerificationOutcome = NormalizeVerificationOutcome(record.VerificationOutcome)
	return record
}

func (s *SQLiteResourceStore) GetActionAudit(actionID string) (ActionAuditRecord, bool, error) {
	return s.getActionAudit(actionID)
}

func (s *SQLiteResourceStore) GetLatestActionAuditByOrigin(surface, investigationID string) (ActionAuditRecord, bool, error) {
	surface = strings.TrimSpace(surface)
	investigationID = strings.TrimSpace(investigationID)
	if surface == "" || investigationID == "" {
		return ActionAuditRecord{}, false, nil
	}
	row := s.db.QueryRow(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE json_valid(origin_json)
		  AND json_extract(origin_json, '$.surface') = ?
		  AND json_extract(origin_json, '$.investigationId') = ?
		ORDER BY updated_at DESC, created_at DESC
		LIMIT 1
	`, surface, investigationID)
	record, err := scanActionAuditRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ActionAuditRecord{}, false, nil
	}
	if err != nil {
		return ActionAuditRecord{}, false, fmt.Errorf("query action audit by origin: %w", err)
	}
	return record, true, nil
}

func (s *SQLiteResourceStore) GetLatestActionAuditByOperationalRecord(surface, operationalRecordID string) (ActionAuditRecord, bool, error) {
	surface = strings.TrimSpace(surface)
	operationalRecordID = strings.TrimSpace(operationalRecordID)
	if surface == "" || operationalRecordID == "" {
		return ActionAuditRecord{}, false, nil
	}
	row := s.db.QueryRow(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE json_valid(origin_json)
		  AND json_extract(origin_json, '$.surface') = ?
		  AND json_extract(origin_json, '$.operationalRecordId') = ?
		ORDER BY updated_at DESC, created_at DESC
		LIMIT 1
	`, surface, operationalRecordID)
	record, err := scanActionAuditRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ActionAuditRecord{}, false, nil
	}
	if err != nil {
		return ActionAuditRecord{}, false, fmt.Errorf("query action audit by operational record: %w", err)
	}
	return record, true, nil
}

func (s *SQLiteResourceStore) GetLatestActionAuditsByOperationalRecords(
	surface string,
	operationalRecordIDs []string,
) (map[string]ActionAuditRecord, error) {
	surface = strings.TrimSpace(surface)
	ids := uniqueStrings(operationalRecordIDs)
	if surface == "" || len(ids) == 0 {
		return map[string]ActionAuditRecord{}, nil
	}
	if len(ids) > 200 {
		return nil, fmt.Errorf("operational action audit batch exceeds 200 records")
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, surface)
	for index, id := range ids {
		placeholders[index] = "?"
		args = append(args, id)
	}
	rows, err := s.db.Query(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE json_valid(origin_json)
		  AND json_extract(origin_json, '$.surface') = ?
		  AND json_extract(origin_json, '$.operationalRecordId') IN (`+strings.Join(placeholders, ",")+`)
		ORDER BY updated_at DESC, created_at DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query action audits by operational records: %w", err)
	}
	defer rows.Close()
	result := make(map[string]ActionAuditRecord, len(ids))
	for rows.Next() {
		record, scanErr := scanActionAuditRecord(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan action audit by operational record: %w", scanErr)
		}
		if record.Origin == nil {
			continue
		}
		recordID := strings.TrimSpace(record.Origin.OperationalRecordID)
		if recordID == "" {
			continue
		}
		if _, found := result[recordID]; !found {
			result[recordID] = record
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate action audits by operational records: %w", err)
	}
	return result, nil
}

func (s *SQLiteResourceStore) GetVerifiedActionAuditsByOrigins(
	surfaces []string,
	limit int,
) ([]ActionAuditRecord, error) {
	surfaces = uniqueStrings(surfaces)
	if len(surfaces) == 0 {
		return []ActionAuditRecord{}, nil
	}
	if limit < 1 || limit > 50 {
		return nil, fmt.Errorf("verified action audit limit must be between 1 and 50")
	}
	placeholders := make([]string, len(surfaces))
	args := make([]any, 0, len(surfaces)+1)
	for index, surface := range surfaces {
		placeholders[index] = "?"
		args = append(args, surface)
	}
	args = append(args, string(VerificationVerified), limit)
	rows, err := s.db.Query(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE state = 'completed'
		  AND json_valid(origin_json)
		  AND json_extract(origin_json, '$.surface') IN (`+strings.Join(placeholders, ",")+`)
		  AND json_valid(verification_outcome_json)
		  AND json_extract(verification_outcome_json, '$.status') = ?
		ORDER BY updated_at DESC, created_at DESC, id ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query verified action audits by origin: %w", err)
	}
	defer rows.Close()
	records := make([]ActionAuditRecord, 0, limit)
	for rows.Next() {
		record, scanErr := scanActionAuditRecord(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan verified action audit by origin: %w", scanErr)
		}
		truth := CanonicalActionResultV2(record)
		if truth.Execution.Status != ActionExecutionSucceeded ||
			truth.Verification.Status != ActionVerificationConfirmed {
			continue
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate verified action audits by origin: %w", err)
	}
	return records, nil
}

func (s *SQLiteResourceStore) GetPendingActionAudits(limit int) ([]ActionAuditRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE state = ?
		ORDER BY updated_at ASC, created_at ASC
		LIMIT ?
	`, ActionStatePending, limit)
	if err != nil {
		return nil, fmt.Errorf("query pending action audits: %w", err)
	}
	defer rows.Close()
	records := make([]ActionAuditRecord, 0)
	for rows.Next() {
		record, err := scanActionAuditRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan pending action audit row: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending action audit rows: %w", err)
	}
	return records, nil
}

func (s *SQLiteResourceStore) GetActionAudits(canonicalID string, since time.Time, limit int) ([]ActionAuditRecord, error) {
	query := `
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits`

	args := []any{}
	canonicalID = CanonicalResourceID(canonicalID)
	if canonicalID != "" {
		query += `
		WHERE canonical_id = ? AND created_at >= ?`
		args = append(args, canonicalID, since.UTC())
	} else {
		query += `
		WHERE created_at >= ?`
		args = append(args, since.UTC())
	}
	query += `
		ORDER BY created_at DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query action audits: %w", err)
	}
	defer rows.Close()

	var records []ActionAuditRecord
	for rows.Next() {
		record, err := scanActionAuditRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan action audit row: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate action audit rows: %w", err)
	}
	return records, nil
}

func recordActionLifecycleEventSQL(exec sqlExecutor, event ActionLifecycleEvent) error {
	var decisionJSON any
	if event.Decision != nil {
		encoded, err := json.Marshal(event.Decision)
		if err != nil {
			return fmt.Errorf("marshal action decision event: %w", err)
		}
		decisionJSON = string(encoded)
	}
	_, err := exec.Exec(`
		INSERT INTO action_lifecycle_events (action_id, timestamp, state, kind, decision_revision, decision_json, actor, message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, event.ActionID, event.Timestamp.UTC(), string(event.State), string(event.Kind), event.DecisionRevision, decisionJSON, event.Actor, event.Message)
	if err != nil {
		return fmt.Errorf("insert action lifecycle event: %w", err)
	}
	return nil
}

func actionTransitionConflict(current ActionAuditRecord, desired ActionAuditRecord, fallback error) error {
	if !ActionAuditIdentityMatches(current, desired) {
		return ErrActionIdentityConflict
	}
	switch current.State {
	case ActionStateRejected, ActionStateCompleted, ActionStateFailed:
		return ErrActionExecutionFinal
	case ActionStateExpired:
		return ErrActionPlanExpired
	case ActionStateExecuting:
		if desired.State == ActionStateExecuting {
			return ErrActionAlreadyExecuting
		}
		return ErrActionNotExecuting
	default:
		return fallback
	}
}

func (s *SQLiteResourceStore) recordActionTransition(record ActionAuditRecord, event ActionLifecycleEvent, resultingTransition *ActionLifecycleEvent, expectedStates []ActionState, fallback error, expectedDecisionRevision *uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin action transition transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var updated bool
	if expectedDecisionRevision != nil {
		updated, err = updateActionDecisionSQL(tx, record, *expectedDecisionRevision)
	} else {
		updated, err = updateActionAuditSQL(tx, record, expectedStates...)
	}
	if err != nil {
		return err
	}
	if !updated {
		current, found, err := getActionAuditFrom(tx, record.ID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("action audit %q not found", record.ID)
		}
		if expectedDecisionRevision != nil && current.State == ActionStatePending && ActionAuditIdentityMatches(current, record) {
			return ErrActionDecisionRevisionConflict
		}
		return actionTransitionConflict(current, record, fallback)
	}
	if err := recordActionLifecycleEventSQL(tx, event); err != nil {
		return err
	}
	if resultingTransition != nil {
		if err := recordActionLifecycleEventSQL(tx, *resultingTransition); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit action transition transaction: %w", err)
	}
	committed = true
	return nil
}

func (s *SQLiteResourceStore) RecordActionDecision(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action decision event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	if normalizedEvent.Kind != ActionLifecycleEventDecision || normalizedEvent.DecisionRevision != normalizedRecord.DecisionRevision {
		return fmt.Errorf("action decision event revision does not match action audit revision")
	}
	current, found, err := s.getActionAudit(normalizedRecord.ID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("action audit %q not found", normalizedRecord.ID)
	}
	command, err := PrepareActionDecisionAppend(current, normalizedRecord, normalizedEvent)
	if err != nil {
		return err
	}
	expectedRevision := command.Record.DecisionRevision - 1
	return s.recordActionTransition(command.Record, command.DecisionEvent, command.TransitionEvent, []ActionState{ActionStatePending}, ErrActionNotPending, &expectedRevision)
}

func (s *SQLiteResourceStore) RecordActionExecutionStart(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateExecuting || normalizedEvent.State != ActionStateExecuting {
		return fmt.Errorf("action execution start must persist executing state")
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution start event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	// Redact secret shapes from operator-authored fields and command
	// output before persisting; see RecordActionAudit for the contract.
	normalizedRecord = RedactAuditRecord(normalizedRecord)

	if normalizedRecord.Plan.ApprovalPolicy == ApprovalDryRun {
		return ErrActionDryRunOnly
	}
	if !normalizedRecord.Plan.ExpiresAt.IsZero() && !normalizedEvent.Timestamp.Before(normalizedRecord.Plan.ExpiresAt) {
		return ErrActionPlanExpired
	}
	expected := []ActionState{ActionStateApproved}
	if normalizedRecord.Plan.Allowed && !normalizedRecord.Plan.RequiresApproval {
		expected = append(expected, ActionStatePlanned)
	}
	return s.recordActionTransition(normalizedRecord, normalizedEvent, nil, expected, ErrActionNotApproved, nil)
}

// RecordActionPolicyExecutionStart is the single automatic-admission CAS. It
// persists the server-owned policy approval and executing transition together,
// so no reusable approved policy state can escape the transaction.
func (s *SQLiteResourceStore) RecordActionPolicyExecutionStart(record ActionAuditRecord, approvalEvent, executionEvent ActionLifecycleEvent) error {
	record, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	approvalEvent, err = NormalizeActionLifecycleEvent(approvalEvent)
	if err != nil {
		return err
	}
	executionEvent, err = NormalizeActionLifecycleEvent(executionEvent)
	if err != nil {
		return err
	}
	if record.State != ActionStateExecuting || approvalEvent.State != ActionStateApproved || executionEvent.State != ActionStateExecuting || approvalEvent.ActionID != record.ID || executionEvent.ActionID != record.ID {
		return errors.New("policy admission must persist matching approved and executing events")
	}
	if len(record.Approvals) == 0 || record.Approvals[len(record.Approvals)-1].Method != MethodPolicy || record.Approvals[len(record.Approvals)-1].PolicyLease == nil {
		return ErrActionPolicyAuthorizationInvalid
	}
	record = RedactAuditRecord(record)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin policy admission transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	updated, err := updateActionAuditSQL(tx, record, ActionStatePlanned, ActionStatePending)
	if err != nil {
		return err
	}
	if !updated {
		current, found, queryErr := getActionAuditFrom(tx, record.ID)
		if queryErr != nil {
			return queryErr
		}
		if !found {
			return fmt.Errorf("action audit %q not found", record.ID)
		}
		return actionTransitionConflict(current, record, ErrActionNotApproved)
	}
	if err := recordActionLifecycleEventSQL(tx, approvalEvent); err != nil {
		return err
	}
	if err := recordActionLifecycleEventSQL(tx, executionEvent); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit policy admission transaction: %w", err)
	}
	committed = true
	return nil
}

func (s *SQLiteResourceStore) RecordActionExecutionResult(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateCompleted && normalizedRecord.State != ActionStateFailed {
		return fmt.Errorf("action execution result must persist terminal execution state")
	}
	if normalizedEvent.State != normalizedRecord.State {
		return fmt.Errorf("action execution result event state %q does not match audit state %q", normalizedEvent.State, normalizedRecord.State)
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution result event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	// Redact secret shapes from operator-authored fields and command
	// output before persisting; see RecordActionAudit for the contract.
	normalizedRecord = RedactAuditRecord(normalizedRecord)

	return s.recordActionTransition(normalizedRecord, normalizedEvent, nil, []ActionState{ActionStateExecuting}, ErrActionNotExecuting, nil)
}

func (s *SQLiteResourceStore) RecordActionExecutionRefusal(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateFailed || normalizedEvent.State != ActionStateFailed || normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution refusal must persist matching failed state")
	}
	normalizedRecord = RedactAuditRecord(normalizedRecord)
	return s.recordActionTransition(normalizedRecord, normalizedEvent, nil, []ActionState{ActionStatePlanned, ActionStatePending, ActionStateApproved}, ErrActionExecutionFinal, nil)
}

func (s *SQLiteResourceStore) getActionAudit(actionID string) (ActionAuditRecord, bool, error) {
	return getActionAuditFrom(s.db, actionID)
}

type actionAuditQueryRower interface {
	QueryRow(query string, args ...any) *sql.Row
}

func getActionAuditFrom(queryer actionAuditQueryRower, actionID string) (ActionAuditRecord, bool, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return ActionAuditRecord{}, false, nil
	}
	row := queryer.QueryRow(`
		SELECT id, action_id, request_id, created_at, updated_at, state, decision_revision, request_json, plan_json, approvals_json, result_json, verification_outcome_json, origin_json
		FROM action_audits
		WHERE id = ?
	`, actionID)
	record, err := scanActionAuditRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ActionAuditRecord{}, false, nil
	}
	if err != nil {
		return ActionAuditRecord{}, false, fmt.Errorf("query action audit: %w", err)
	}
	return record, true, nil
}

func (s *SQLiteResourceStore) RecordActionLifecycleEvent(event ActionLifecycleEvent) error {
	normalized, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	event = normalized

	s.mu.Lock()
	defer s.mu.Unlock()

	return recordActionLifecycleEventSQL(s.db, event)
}

func (s *SQLiteResourceStore) GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]ActionLifecycleEvent, error) {
	query := `
		SELECT action_id, timestamp, state, kind, decision_revision, decision_json, actor, message
		FROM action_lifecycle_events`

	args := []any{}
	actionID = strings.TrimSpace(actionID)
	if actionID != "" {
		query += `
		WHERE action_id = ? AND timestamp >= ?`
		args = append(args, actionID, since.UTC())
	} else {
		query += `
		WHERE timestamp >= ?`
		args = append(args, since.UTC())
	}
	query += `
	ORDER BY timestamp DESC, decision_revision DESC, id DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query action lifecycle events: %w", err)
	}
	defer rows.Close()

	var events []ActionLifecycleEvent
	for rows.Next() {
		var event ActionLifecycleEvent
		var stateStr string
		var kind string
		var decisionJSON sql.NullString
		if err := rows.Scan(&event.ActionID, &event.Timestamp, &stateStr, &kind, &event.DecisionRevision, &decisionJSON, &event.Actor, &event.Message); err != nil {
			return nil, fmt.Errorf("scan action lifecycle row: %w", err)
		}
		event.State = ActionState(stateStr)
		event.Kind = ActionLifecycleEventKind(kind)
		if decisionJSON.Valid && decisionJSON.String != "" && decisionJSON.String != "null" {
			var decision ActionApprovalRecord
			if err := json.Unmarshal([]byte(decisionJSON.String), &decision); err != nil {
				return nil, fmt.Errorf("unmarshal action decision event: %w", err)
			}
			event.Decision = &decision
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate action lifecycle rows: %w", err)
	}
	return events, nil
}

func (s *SQLiteResourceStore) RecordExportAudit(record ExportAuditRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	redactionsJSON, err := json.Marshal(record.Redactions)
	if err != nil {
		return fmt.Errorf("marshal export redactions: %w", err)
	}

	_, err = s.db.Exec(`
		INSERT INTO export_audits (id, timestamp, actor, envelope_hash, decision, destination, redactions_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			timestamp=excluded.timestamp,
			actor=excluded.actor,
			envelope_hash=excluded.envelope_hash,
			decision=excluded.decision,
			destination=excluded.destination,
			redactions_json=excluded.redactions_json
	`, record.ID, record.Timestamp.UTC(), record.Actor, record.EnvelopeHash, string(record.Decision), record.Destination, string(redactionsJSON))
	if err != nil {
		return fmt.Errorf("insert export audit: %w", err)
	}
	return nil
}

func (s *SQLiteResourceStore) GetExportAudits(since time.Time, limit int) ([]ExportAuditRecord, error) {
	query := `
		SELECT id, timestamp, actor, envelope_hash, decision, destination, redactions_json
		FROM export_audits
		WHERE timestamp >= ?
		ORDER BY timestamp DESC`

	args := []any{since.UTC()}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query export audits: %w", err)
	}
	defer rows.Close()

	var records []ExportAuditRecord
	for rows.Next() {
		var record ExportAuditRecord
		var decisionStr string
		var redactionsJSON sql.NullString
		if err := rows.Scan(&record.ID, &record.Timestamp, &record.Actor, &record.EnvelopeHash, &decisionStr, &record.Destination, &redactionsJSON); err != nil {
			return nil, fmt.Errorf("scan export audit row: %w", err)
		}
		record.Decision = ExportDecision(decisionStr)
		if redactionsJSON.Valid && redactionsJSON.String != "" {
			if err := json.Unmarshal([]byte(redactionsJSON.String), &record.Redactions); err != nil {
				return nil, fmt.Errorf("unmarshal export redactions: %w", err)
			}
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate export audit rows: %w", err)
	}
	return records, nil
}

// GetResourceOperatorState reads the operator-set state for the given
// canonical ID. Returns (zero, false, nil) on no entry; (state, true,
// nil) on a hit; (zero, false, error) on a query failure. The found
// signal is meaningful for the API GET path which returns 404 vs
// returning the default no-state record. An ID that holds no row but that a
// canonical-ID succession retired answers with the remediation block its
// successor carries (followRetiredID), which is what a registry
// generation still listing the retired ID needs while a rebuild is in flight.
func (s *SQLiteResourceStore) GetResourceOperatorState(canonicalID string) (ResourceOperatorState, bool, error) {
	state, found, err := getResourceOperatorStateSQL(s.db, canonicalID)
	if err != nil || found {
		return state, found, err
	}
	return s.retiredIDOperatorState(canonicalID)
}

// retiredIDOperatorState answers for an ID that held no row when it was first
// read. The walk down its chain is several statements, and a succession that
// commits between two of them can move the lock off an ID the walk already
// passed onto one it has seen (a chain that loops back), so the ID's own row and
// every hop are read in one transaction, which is one snapshot.
func (s *SQLiteResourceStore) retiredIDOperatorState(canonicalID string) (ResourceOperatorState, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ResourceOperatorState{}, false, fmt.Errorf("begin resource operator state read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if state, found, err := getResourceOperatorStateSQL(tx, canonicalID); err != nil || found {
		return state, found, err
	}
	return retiredIDRemediationLockSQL(tx, canonicalID)
}

type resourceOperatorStateQueryRower interface {
	QueryRow(query string, args ...any) *sql.Row
}

type resourceOperatorStateScanner interface {
	Scan(dest ...any) error
}

func getResourceOperatorStateSQL(queryer resourceOperatorStateQueryRower, canonicalID string) (ResourceOperatorState, bool, error) {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return ResourceOperatorState{}, false, nil
	}
	row := queryer.QueryRow(`
		SELECT canonical_id, monitoring_mode, lifecycle_state,
		       intentionally_offline, never_auto_remediate,
		       auto_remediation_policy_json,
		       maintenance_start_at, maintenance_end_at,
		       maintenance_recurrence_json, maintenance_scope, maintenance_reason,
		       criticality, note, set_at, set_by
		FROM resource_operator_state WHERE canonical_id = ?`, canonicalID)
	state, err := scanResourceOperatorState(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ResourceOperatorState{}, false, nil
		}
		return ResourceOperatorState{}, false, fmt.Errorf("query resource operator state: %w", err)
	}
	return state, true, nil
}

func scanResourceOperatorState(scanner resourceOperatorStateScanner) (ResourceOperatorState, error) {
	var state ResourceOperatorState
	var (
		monitoringMode   string
		lifecycleState   string
		intentional      int
		neverRemediate   int
		autoPolicyJSON   sql.NullString
		recurrenceJSON   sql.NullString
		maintenanceScope string
		startAt, endAt   sql.NullTime
		reason           sql.NullString
		criticality      sql.NullString
		note             sql.NullString
		setBy            sql.NullString
	)
	if err := scanner.Scan(
		&state.CanonicalID,
		&monitoringMode,
		&lifecycleState,
		&intentional,
		&neverRemediate,
		&autoPolicyJSON,
		&startAt,
		&endAt,
		&recurrenceJSON,
		&maintenanceScope,
		&reason,
		&criticality,
		&note,
		&state.SetAt,
		&setBy,
	); err != nil {
		return ResourceOperatorState{}, err
	}
	state.MonitoringMode = ResourceMonitoringMode(monitoringMode)
	state.LifecycleState = ResourceLifecycleState(lifecycleState)
	state.IntentionallyOffline = intentional != 0
	state.NeverAutoRemediate = neverRemediate != 0
	state.MaintenanceScope = MaintenanceScope(maintenanceScope)
	if autoPolicyJSON.Valid && strings.TrimSpace(autoPolicyJSON.String) != "" {
		if err := json.Unmarshal([]byte(autoPolicyJSON.String), &state.AutoRemediationPolicy); err != nil {
			return ResourceOperatorState{}, fmt.Errorf("unmarshal auto remediation policy: %w", err)
		}
	}
	// Normalize even when the column was NULL (row saved with an empty
	// policy) so CapabilityNames is never nil and the wire carries [],
	// not null (issue #1621).
	state.AutoRemediationPolicy = NormalizeAutoRemediationPolicy(state.AutoRemediationPolicy)
	if startAt.Valid {
		t := startAt.Time
		state.MaintenanceStartAt = &t
	}
	if endAt.Valid {
		t := endAt.Time
		state.MaintenanceEndAt = &t
	}
	if recurrenceJSON.Valid && strings.TrimSpace(recurrenceJSON.String) != "" {
		if err := json.Unmarshal([]byte(recurrenceJSON.String), &state.MaintenanceRecurrence); err != nil {
			return ResourceOperatorState{}, fmt.Errorf("unmarshal maintenance recurrence: %w", err)
		}
	}
	if reason.Valid {
		state.MaintenanceReason = reason.String
	}
	if criticality.Valid {
		state.Criticality = ResourceCriticality(criticality.String)
	}
	if note.Valid {
		state.Note = note.String
	}
	if setBy.Valid {
		state.SetBy = setBy.String
	}
	return NormalizeResourceOperatorState(state), nil
}

// SetResourceOperatorState upserts the state row. Validates and
// normalizes before persistence; rejects malformed records (empty
// canonical ID, mismatched maintenance window, unknown criticality)
// with ErrResourceOperatorStateInvalid so the API boundary can return
// 400 with a stable error code.
func (s *SQLiteResourceStore) SetResourceOperatorState(state ResourceOperatorState) error {
	state = NormalizeResourceOperatorState(state)
	if err := ValidateResourceOperatorState(state); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return setResourceOperatorStateSQL(s.db, state)
}

func setResourceOperatorStateSQL(execer sqlExecutor, state ResourceOperatorState) error {
	intentional := 0
	if state.IntentionallyOffline {
		intentional = 1
	}
	neverRemediate := 0
	if state.NeverAutoRemediate {
		neverRemediate = 1
	}
	var (
		startAt, endAt sql.NullTime
		reason         sql.NullString
		criticality    sql.NullString
		note           sql.NullString
		setBy          sql.NullString
		autoPolicyJSON sql.NullString
		recurrenceJSON sql.NullString
	)
	if policy := NormalizeAutoRemediationPolicy(state.AutoRemediationPolicy); policy.Enabled || len(policy.CapabilityNames) > 0 || policy.Window != nil {
		encoded, err := json.Marshal(policy)
		if err != nil {
			return fmt.Errorf("marshal auto remediation policy: %w", err)
		}
		autoPolicyJSON.String = string(encoded)
		autoPolicyJSON.Valid = true
	}
	if recurrence := NormalizeRecurringMaintenanceWindow(state.MaintenanceRecurrence); recurrence != nil {
		encoded, err := json.Marshal(recurrence)
		if err != nil {
			return fmt.Errorf("marshal maintenance recurrence: %w", err)
		}
		recurrenceJSON.String = string(encoded)
		recurrenceJSON.Valid = true
	}
	if state.MaintenanceStartAt != nil {
		startAt.Time = *state.MaintenanceStartAt
		startAt.Valid = true
	}
	if state.MaintenanceEndAt != nil {
		endAt.Time = *state.MaintenanceEndAt
		endAt.Valid = true
	}
	if state.MaintenanceReason != "" {
		reason.String = state.MaintenanceReason
		reason.Valid = true
	}
	if state.Criticality != "" {
		criticality.String = string(state.Criticality)
		criticality.Valid = true
	}
	if state.Note != "" {
		note.String = state.Note
		note.Valid = true
	}
	if state.SetBy != "" {
		setBy.String = state.SetBy
		setBy.Valid = true
	}
	_, err := execer.Exec(`
		INSERT INTO resource_operator_state (
			canonical_id, monitoring_mode, lifecycle_state,
			intentionally_offline, never_auto_remediate,
			auto_remediation_policy_json,
			maintenance_start_at, maintenance_end_at,
			maintenance_recurrence_json, maintenance_scope, maintenance_reason,
			criticality, note, set_at, set_by
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(canonical_id) DO UPDATE SET
			monitoring_mode = excluded.monitoring_mode,
			lifecycle_state = excluded.lifecycle_state,
			intentionally_offline = excluded.intentionally_offline,
			never_auto_remediate = excluded.never_auto_remediate,
			auto_remediation_policy_json = excluded.auto_remediation_policy_json,
			maintenance_start_at = excluded.maintenance_start_at,
			maintenance_end_at = excluded.maintenance_end_at,
			maintenance_recurrence_json = excluded.maintenance_recurrence_json,
			maintenance_scope = excluded.maintenance_scope,
			maintenance_reason = excluded.maintenance_reason,
			criticality = excluded.criticality,
			note = excluded.note,
			set_at = excluded.set_at,
			set_by = excluded.set_by`,
		state.CanonicalID,
		state.MonitoringMode,
		state.LifecycleState,
		intentional,
		neverRemediate,
		autoPolicyJSON,
		startAt,
		endAt,
		recurrenceJSON,
		state.MaintenanceScope,
		reason,
		criticality,
		note,
		state.SetAt,
		setBy,
	)
	if err != nil {
		return fmt.Errorf("upsert resource operator state: %w", err)
	}
	return nil
}

// SetResourceOperatorStateWithMaintenanceLifecycle persists the operator-state
// source row and the derived maintenance-window timeline projection in a single
// SQLite transaction.
func (s *SQLiteResourceStore) SetResourceOperatorStateWithMaintenanceLifecycle(state ResourceOperatorState) (ResourceOperatorState, error) {
	state = NormalizeResourceOperatorState(state)
	if err := ValidateResourceOperatorState(state); err != nil {
		return ResourceOperatorState{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return ResourceOperatorState{}, fmt.Errorf("begin resource operator state transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	previous, previousFound, err := getResourceOperatorStateSQL(tx, state.CanonicalID)
	if err != nil {
		return ResourceOperatorState{}, err
	}
	if err := setResourceOperatorStateSQL(tx, state); err != nil {
		return ResourceOperatorState{}, err
	}
	if change, ok := BuildMaintenanceWindowLifecycleChange(previous, previousFound, state, true, state.SetAt, state.SetBy); ok {
		if err := recordChangeSQL(tx, change, s.resourceChangesHasTimestamp); err != nil {
			return ResourceOperatorState{}, fmt.Errorf("record maintenance window lifecycle change: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return ResourceOperatorState{}, fmt.Errorf("commit resource operator state transaction: %w", err)
	}
	committed = true
	return state, nil
}

// ClearResourceOperatorState removes the row for the given canonical
// ID. Idempotent — returns nil whether or not a row existed.
func (s *SQLiteResourceStore) ClearResourceOperatorState(canonicalID string) error {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return clearResourceOperatorStateSQL(s.db, canonicalID)
}

func clearResourceOperatorStateSQL(execer sqlExecutor, canonicalID string) error {
	_, err := execer.Exec(`DELETE FROM resource_operator_state WHERE canonical_id = ?`, canonicalID)
	if err != nil {
		return fmt.Errorf("delete resource operator state: %w", err)
	}
	return nil
}

// ClearResourceOperatorStateWithMaintenanceLifecycle deletes the operator-state
// source row and the derived maintenance-window timeline projection in a single
// SQLite transaction.
func (s *SQLiteResourceStore) ClearResourceOperatorStateWithMaintenanceLifecycle(canonicalID string, observedAt time.Time, actor string) error {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin resource operator state clear transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	previous, previousFound, err := getResourceOperatorStateSQL(tx, canonicalID)
	if err != nil {
		return err
	}
	if err := clearResourceOperatorStateSQL(tx, canonicalID); err != nil {
		return err
	}
	current := ResourceOperatorState{CanonicalID: canonicalID}
	if change, ok := BuildMaintenanceWindowLifecycleChange(previous, previousFound, current, false, observedAt, actor); ok {
		if err := recordChangeSQL(tx, change, s.resourceChangesHasTimestamp); err != nil {
			return fmt.Errorf("record maintenance window lifecycle change: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit resource operator state clear transaction: %w", err)
	}
	committed = true
	return nil
}

// MemoryStore is an in-memory implementation for tests.
type MemoryStore struct {
	guestHistory           proxmoxGuestHistory
	mu                     sync.RWMutex
	links                  []ResourceLink
	exclusions             []ResourceExclusion
	changes                []ResourceChange
	actionAudits           []ActionAuditRecord
	actionLifecycleEvents  []ActionLifecycleEvent
	actionDispatchAttempts map[string]ActionDispatchAttempt
	actionDispatchReceipts map[string]ActionDispatchReceipt
	exportAudits           []ExportAuditRecord
	resourceOperatorState  map[string]ResourceOperatorState
	loopReports            map[string]LoopReport
	identityPins           map[string]ResourceIdentityPin
	canonicalSuccessions   map[string]string
	historyAliases         map[string]string
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		resourceOperatorState:  make(map[string]ResourceOperatorState),
		loopReports:            make(map[string]LoopReport),
		identityPins:           make(map[string]ResourceIdentityPin),
		actionDispatchAttempts: make(map[string]ActionDispatchAttempt),
		actionDispatchReceipts: make(map[string]ActionDispatchReceipt),
	}
}

func (m *MemoryStore) UpsertResourceIdentityPins(pins []ResourceIdentityPin) error {
	return m.writeResourceIdentityPins(pins, false)
}

func (m *MemoryStore) ReplaceResourceIdentityPins(pins []ResourceIdentityPin) error {
	return m.writeResourceIdentityPins(pins, true)
}

func (m *MemoryStore) writeResourceIdentityPins(pins []ResourceIdentityPin, replace bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, pin := range pins {
		pin = pin.normalized()
		if pin.CanonicalID == "" || !pin.hasStrongKey() {
			continue
		}
		// Mirror the SQLite conflict semantics: a strong identity key belongs
		// to exactly one canonical resource.
		for canonicalID, existing := range m.identityPins {
			if canonicalID == pin.CanonicalID {
				continue
			}
			if (pin.MachineID != "" && existing.MachineID == pin.MachineID) ||
				(pin.DMIUUID != "" && existing.DMIUUID == pin.DMIUUID) ||
				(pin.ClusterName != "" && existing.ClusterName == pin.ClusterName && existing.Hostname == pin.Hostname) {
				delete(m.identityPins, canonicalID)
			}
		}
		if existing, ok := m.identityPins[pin.CanonicalID]; ok && !replace {
			if pin.MachineID == "" {
				pin.MachineID = existing.MachineID
			}
			if pin.DMIUUID == "" {
				pin.DMIUUID = existing.DMIUUID
			}
			if pin.ClusterName == "" {
				pin.ClusterName = existing.ClusterName
			}
			if pin.Hostname == "" {
				pin.Hostname = existing.Hostname
			}
		}
		m.identityPins[pin.CanonicalID] = pin
	}
	return nil
}

func (m *MemoryStore) ListResourceIdentityPins() ([]ResourceIdentityPin, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pins := make([]ResourceIdentityPin, 0, len(m.identityPins))
	for _, pin := range m.identityPins {
		pins = append(pins, pin)
	}
	return pins, nil
}

func (m *MemoryStore) resourceChangeIDSetLocked(canonicalID string) []string {
	canonicalID = CanonicalResourceID(canonicalID)
	if canonicalID == "" {
		return nil
	}
	pins := make([]ResourceIdentityPin, 0, len(m.identityPins))
	for _, pin := range m.identityPins {
		pins = append(pins, pin)
	}
	if resolved := m.historyAliases[canonicalID]; resolved != "" {
		canonicalID = resolved
	}
	ids := expandResourceChangeIDs(canonicalID, pins, m.canonicalSuccessions)
	return appendSupersededChangeIDs(ids, m.historyAliases)
}

func (m *MemoryStore) AddLink(link ResourceLink) error {
	if unverifiedGuestLink(link) {
		return ErrUnverifiedGuest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	link.ResourceA = CanonicalResourceID(link.ResourceA)
	link.ResourceB = CanonicalResourceID(link.ResourceB)
	link.PrimaryID = CanonicalResourceID(link.PrimaryID)
	if link.CreatedAt.IsZero() {
		link.CreatedAt = time.Now().UTC()
	}
	// A link replaces the pair's earlier decision, either way round
	// (manual_link_decisions.go).
	m.exclusions = slices.DeleteFunc(m.exclusions, func(exclusion ResourceExclusion) bool {
		return sameManualPair(exclusion.ResourceA, exclusion.ResourceB, link.ResourceA, link.ResourceB)
	})
	m.links = slices.DeleteFunc(m.links, func(existing ResourceLink) bool {
		return sameManualPair(existing.ResourceA, existing.ResourceB, link.ResourceA, link.ResourceB)
	})
	m.links = append(m.links, link)
	// Every member of the linked component carries the block; see
	// SQLiteResourceStore.AddLink.
	m.shareRemediationLockAcrossLinksLocked([]string{link.ResourceA, link.ResourceB}, time.Now().UTC())
	return nil
}

func (m *MemoryStore) AddExclusion(exclusion ResourceExclusion) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	exclusion.ResourceA = CanonicalResourceID(exclusion.ResourceA)
	exclusion.ResourceB = CanonicalResourceID(exclusion.ResourceB)
	if exclusion.CreatedAt.IsZero() {
		exclusion.CreatedAt = time.Now().UTC()
	}
	// The merged resource's lock stays with each member the unlink splits off;
	// see SQLiteResourceStore.AddExclusion.
	m.shareRemediationLockAcrossLinksLocked([]string{exclusion.ResourceA, exclusion.ResourceB}, time.Now().UTC())
	// An exclusion replaces the pair's earlier decision, so unlinking a
	// linked pair splits it (manual_link_decisions.go).
	m.links = slices.DeleteFunc(m.links, func(link ResourceLink) bool {
		return sameManualPair(link.ResourceA, link.ResourceB, exclusion.ResourceA, exclusion.ResourceB)
	})
	m.exclusions = slices.DeleteFunc(m.exclusions, func(existing ResourceExclusion) bool {
		return sameManualPair(existing.ResourceA, existing.ResourceB, exclusion.ResourceA, exclusion.ResourceB)
	})
	m.exclusions = append(m.exclusions, exclusion)
	return nil
}

func (m *MemoryStore) TakeExclusion(resourceA, resourceB string) (ResourceExclusion, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var taken ResourceExclusion
	found := false
	m.exclusions = slices.DeleteFunc(m.exclusions, func(existing ResourceExclusion) bool {
		if !sameManualPair(existing.ResourceA, existing.ResourceB, resourceA, resourceB) {
			return false
		}
		if !found || existing.CreatedAt.After(taken.CreatedAt) {
			taken, found = existing, true
		}
		return true
	})
	return taken, found, nil
}

func (m *MemoryStore) RestoreExclusion(exclusion ResourceExclusion) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	exclusion.ResourceA = CanonicalResourceID(exclusion.ResourceA)
	exclusion.ResourceB = CanonicalResourceID(exclusion.ResourceB)
	if exclusion.ResourceA == "" || exclusion.ResourceB == "" {
		return false, fmt.Errorf("resource IDs required")
	}
	if exclusion.CreatedAt.IsZero() {
		exclusion.CreatedAt = time.Now().UTC()
	}
	if slices.ContainsFunc(m.links, func(link ResourceLink) bool {
		return sameManualPair(link.ResourceA, link.ResourceB, exclusion.ResourceA, exclusion.ResourceB) &&
			!link.CreatedAt.Before(exclusion.CreatedAt)
	}) || slices.ContainsFunc(m.exclusions, func(existing ResourceExclusion) bool {
		return sameManualPair(existing.ResourceA, existing.ResourceB, exclusion.ResourceA, exclusion.ResourceB)
	}) {
		return false, nil
	}
	m.exclusions = append(m.exclusions, exclusion)
	return true, nil
}

func (m *MemoryStore) GetLinks() ([]ResourceLink, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ResourceLink, len(m.links))
	copy(out, m.links)
	out, _ = effectiveManualPairDecisions(out, m.exclusions)
	return out, nil
}

func (m *MemoryStore) GetExclusions() ([]ResourceExclusion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ResourceExclusion, len(m.exclusions))
	copy(out, m.exclusions)
	_, out = effectiveManualPairDecisions(m.links, out)
	return out, nil
}

func (m *MemoryStore) Close() error {
	return nil
}

func (m *MemoryStore) RecordChange(change ResourceChange) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.recordChangeLocked(change)
}

func (m *MemoryStore) recordChangeLocked(change ResourceChange) error {
	for _, existing := range m.changes {
		if existing.ID == change.ID && change.ID != "" {
			return nil
		}
	}
	m.changes = append(m.changes, change)
	return nil
}

// LastResourceStates maps each canonical resource ID with at least one
// recorded change to the to-state of its newest state transition, or "" when
// it has no state transition. Equal times prefer the greater change ID, as the
// SQLite store does.
func (m *MemoryStore) LastResourceStates() (map[string]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	states := make(map[string]string, len(m.changes))
	newest := make(map[string]resourceStateMark, len(m.changes))
	for _, change := range m.changes {
		id := CanonicalResourceID(change.ResourceID)
		if id == "" {
			continue
		}
		if _, known := states[id]; !known {
			states[id] = ""
		}
		if change.Kind != ChangeStateTransition {
			continue
		}
		mark := resourceStateMark{observedAt: change.ObservedAt, changeID: change.ID}
		if current, ok := newest[id]; ok && !mark.newerThan(current) {
			continue
		}
		newest[id] = mark
		states[id] = change.To
	}
	return states, nil
}

func (m *MemoryStore) GetRecentChanges(canonicalID string, since time.Time, limit int) ([]ResourceChange, error) {
	return m.GetRecentChangesFiltered(canonicalID, since, limit, ResourceChangeFilters{})
}

func (m *MemoryStore) GetRecentChangesFiltered(canonicalID string, since time.Time, limit int, filters ResourceChangeFilters) ([]ResourceChange, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	idSet := m.resourceChangeIDSetLocked(canonicalID)
	var out []ResourceChange
	for i := len(m.changes) - 1; i >= 0; i-- {
		change := m.changes[i]
		if canonicalID != "" && !changeMatchesResource(change, idSet, filters.IncludeRelated) {
			continue
		}
		if !since.IsZero() && change.ObservedAt.Before(since) {
			continue
		}
		if !filters.matches(change) {
			continue
		}
		out = append(out, change)

	}
	// Late-arriving events need not be inserted in observation order.
	// Apply the same stable order as SQLite before selecting the bounded page.
	sort.Slice(out, func(i, j int) bool {
		if out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].ObservedAt.After(out[j].ObservedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) CountRecentChanges(canonicalID string, since time.Time) (int, error) {
	return m.CountRecentChangesFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (m *MemoryStore) CountRecentChangesFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	idSet := m.resourceChangeIDSetLocked(canonicalID)
	count := 0
	for _, change := range m.changes {
		if canonicalID != "" && !changeMatchesResource(change, idSet, filters.IncludeRelated) {
			continue
		}
		if !since.IsZero() && change.ObservedAt.Before(since) {
			continue
		}
		if !filters.matches(change) {
			continue
		}
		count++
	}
	return count, nil
}

func (m *MemoryStore) CountRecentChangesByKind(canonicalID string, since time.Time) (map[ChangeKind]int, error) {
	return m.CountRecentChangesByKindFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (m *MemoryStore) CountRecentChangesByKindFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeKind]int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	idSet := m.resourceChangeIDSetLocked(canonicalID)
	counts := make(map[ChangeKind]int)
	for _, change := range m.changes {
		if canonicalID != "" && !changeMatchesResource(change, idSet, filters.IncludeRelated) {
			continue
		}
		if !since.IsZero() && change.ObservedAt.Before(since) {
			continue
		}
		if !filters.matches(change) {
			continue
		}
		counts[change.Kind]++
	}
	if len(counts) == 0 {
		return nil, nil
	}
	return counts, nil
}

func (m *MemoryStore) CountRecentChangesBySourceType(canonicalID string, since time.Time) (map[ChangeSourceType]int, error) {
	return m.CountRecentChangesBySourceTypeFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (m *MemoryStore) CountRecentChangesBySourceTypeFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceType]int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	idSet := m.resourceChangeIDSetLocked(canonicalID)
	counts := make(map[ChangeSourceType]int)
	for _, change := range m.changes {
		if canonicalID != "" && !changeMatchesResource(change, idSet, filters.IncludeRelated) {
			continue
		}
		if !since.IsZero() && change.ObservedAt.Before(since) {
			continue
		}
		if !filters.matches(change) {
			continue
		}
		counts[change.SourceType]++
	}
	if len(counts) == 0 {
		return nil, nil
	}
	return counts, nil
}

func (m *MemoryStore) CountRecentChangesBySourceAdapter(canonicalID string, since time.Time) (map[ChangeSourceAdapter]int, error) {
	return m.CountRecentChangesBySourceAdapterFiltered(canonicalID, since, ResourceChangeFilters{})
}

func (m *MemoryStore) CountRecentChangesBySourceAdapterFiltered(canonicalID string, since time.Time, filters ResourceChangeFilters) (map[ChangeSourceAdapter]int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	idSet := m.resourceChangeIDSetLocked(canonicalID)
	counts := make(map[ChangeSourceAdapter]int)
	for _, change := range m.changes {
		if canonicalID != "" && !changeMatchesResource(change, idSet, filters.IncludeRelated) {
			continue
		}
		if !since.IsZero() && change.ObservedAt.Before(since) {
			continue
		}
		if !filters.matches(change) {
			continue
		}
		counts[change.SourceAdapter]++
	}
	if len(counts) == 0 {
		return nil, nil
	}
	return counts, nil
}

func (s *SQLiteResourceStore) buildRecentChangeCountQuery(canonicalIDs []string, since time.Time, filters ResourceChangeFilters, selectClause string, observedAtExpr string, sourceTypeExpr string, sourceAdapterExpr string) (string, []any) {
	query := selectClause
	args := []any{}
	conditions := []string{observedAtExpr + " >= ?"}
	args = append(args, since.UTC())
	if len(canonicalIDs) > 0 {
		conditions, args = s.appendRecentChangeResourceCondition(conditions, args, canonicalIDs, filters.IncludeRelated)
	}
	conditions, args = s.appendRecentChangeFilterConditions(conditions, args, filters, observedAtExpr, sourceTypeExpr, sourceAdapterExpr)
	query += ` WHERE ` + strings.Join(conditions, " AND ")
	return query, args
}

// appendRecentChangeFilterConditions keeps bounded reads and all aggregate
// counts on the same predicate. Metadata values are bound parameters, not SQL.
func (s *SQLiteResourceStore) appendRecentChangeFilterConditions(conditions []string, args []any, filters ResourceChangeFilters, observedAtExpr, sourceTypeExpr, sourceAdapterExpr string) ([]string, []any) {
	if filters.ObservedBefore != nil {
		conditions = append(conditions, observedAtExpr+" < ?")
		// Stored times are UTC text, so every bound has to be UTC as well.
		args = append(args, filters.ObservedBefore.UTC())
	}
	if len(filters.AlertIdentifiers) > 0 {
		if s.resourceChangesMissingMetadataJSON {
			conditions = append(conditions, "1 = 0")
		} else {
			placeholders := make([]string, 0, len(filters.AlertIdentifiers))
			for _, identifier := range filters.AlertIdentifiers {
				placeholders = append(placeholders, "?")
				args = append(args, identifier)
			}
			// Invalid legacy JSON cannot establish a matching alert identity. Reject
			// non-string JSON values rather than coercing them into an identifier.
			metadata := "CASE WHEN json_valid(metadata_json) THEN metadata_json ELSE '{}' END"
			conditions = append(conditions, "(json_type("+metadata+", '$.alert_identifier') = 'text' AND "+resourceChangesAlertIdentifierExpr()+" IN ("+strings.Join(placeholders, ", ")+"))")
		}
	}
	if len(filters.Kinds) > 0 {
		placeholders := make([]string, 0, len(filters.Kinds))
		for _, kind := range filters.Kinds {
			placeholders = append(placeholders, "?")
			args = append(args, string(kind))
		}
		conditions = append(conditions, "kind IN ("+strings.Join(placeholders, ", ")+")")
	}
	if len(filters.SourceTypes) > 0 {
		placeholders := make([]string, 0, len(filters.SourceTypes))
		for _, sourceType := range filters.SourceTypes {
			placeholders = append(placeholders, "?")
			args = append(args, string(sourceType))
		}
		conditions = append(conditions, sourceTypeExpr+" IN ("+strings.Join(placeholders, ", ")+")")
	}
	if len(filters.SourceAdapters) > 0 {
		placeholders := make([]string, 0, len(filters.SourceAdapters))
		for _, sourceAdapter := range filters.SourceAdapters {
			placeholders = append(placeholders, "?")
			args = append(args, string(sourceAdapter))
		}
		conditions = append(conditions, sourceAdapterExpr+" IN ("+strings.Join(placeholders, ", ")+")")
	}
	return conditions, args
}

func (s *SQLiteResourceStore) appendRecentChangeResourceCondition(conditions []string, args []any, canonicalIDs []string, includeRelated bool) ([]string, []any) {
	placeholders := make([]string, len(canonicalIDs))
	for i, id := range canonicalIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	inClause := "(" + strings.Join(placeholders, ", ") + ")"
	condition := "canonical_id IN " + inClause
	if includeRelated && !s.resourceChangesMissingRelatedResources {
		for _, id := range canonicalIDs {
			args = append(args, id)
		}
		condition = `(canonical_id IN ` + inClause + ` OR EXISTS (
			SELECT 1
			FROM json_each(CASE WHEN json_valid(resource_changes.related_resources) THEN resource_changes.related_resources ELSE '[]' END)
			WHERE TRIM(json_each.value) IN ` + inClause + `
		))`
	}
	if !s.resourceChangesMissingMetadataJSON {
		if owned, ownedArgs := ownedAlertRowsCondition(canonicalIDs); owned != "" {
			condition = "(" + condition + " OR " + owned + ")"
			args = append(args, ownedArgs...)
		}
	}
	return append(conditions, condition), args
}

// ownedAlertRowsCondition matches the lifecycle rows hardware ownership wrote
// away from a PVE disk alert reference in the read's identity set. It filters
// on the indexed alert identifier first, then on the reference each owned row
// records, so a read by the reference returns exactly the rows journaled
// under it before.
func ownedAlertRowsCondition(canonicalIDs []string) (string, []any) {
	metadata := "CASE WHEN json_valid(metadata_json) THEN metadata_json ELSE '{}' END"
	var terms []string
	var args []any
	for _, id := range canonicalIDs {
		identifiers := ProxmoxPhysicalDiskAlertIdentifiers(id)
		if len(identifiers) == 0 {
			continue
		}
		for _, identifier := range identifiers {
			args = append(args, identifier)
		}
		args = append(args, id)
		terms = append(terms, "(json_type("+metadata+", '$.alert_identifier') = 'text' AND "+resourceChangesAlertIdentifierExpr()+
			" IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(identifiers)), ", ")+") AND json_extract("+metadata+", '$."+
			MetadataAlertResourceID+"') = ?)")
	}
	if len(terms) == 0 {
		return "", nil
	}
	return "(" + strings.Join(terms, " OR ") + ")", args
}

func changeMatchesResource(change ResourceChange, canonicalIDs []string, includeRelated bool) bool {
	matches := func(id string) bool {
		id = CanonicalResourceID(id)
		for _, canonicalID := range canonicalIDs {
			if id == canonicalID {
				return true
			}
		}
		return false
	}
	if matches(change.ResourceID) {
		return true
	}
	if ref := OwnedAlertReference(change); ref != "" && matches(ref) {
		return true
	}
	if !includeRelated {
		return false
	}
	for _, relatedID := range change.RelatedResources {
		if matches(relatedID) {
			return true
		}
	}
	return false
}

func (m *MemoryStore) CreateActionAudit(record ActionAuditRecord, initialEvents []ActionLifecycleEvent) (ActionAuditRecord, bool, error) {
	requestIntent := record.Request
	record, events, err := normalizeActionAuditCreation(record, initialEvents)
	if err != nil {
		return ActionAuditRecord{}, false, err
	}
	// Redact secret shapes from operator-authored fields and command
	// output before persisting in-memory too. The MemoryStore is used in
	// tests and contract examples; redaction must apply uniformly so test
	// fixtures cannot accidentally exercise an unredacted persistence
	// path that production never sees.
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, found, err := m.actionAuditByRequestLocked(requestIntent, record.Origin); err != nil || found {
		return current, false, err
	}
	for i := range m.actionAudits {
		if m.actionAudits[i].ID == record.ID {
			current := cloneActionAuditRecordForRead(m.actionAudits[i])
			if !ActionAuditIdentityMatches(current, record) {
				return current, false, ErrActionIdentityConflict
			}
			return current, false, nil
		}
	}
	for _, event := range events {
		for _, existing := range m.actionLifecycleEvents {
			if existing.ActionID == event.ActionID && existing.State == event.State {
				return ActionAuditRecord{}, false, fmt.Errorf("action lifecycle state %q already recorded for %q", event.State, event.ActionID)
			}
		}
	}
	m.actionAudits = append(m.actionAudits, cloneActionAuditRecordForRead(record))
	m.actionLifecycleEvents = append(m.actionLifecycleEvents, events...)
	return cloneActionAuditRecordForRead(record), true, nil
}

func (m *MemoryStore) RecordActionAudit(record ActionAuditRecord) error {
	_, created, err := m.CreateActionAudit(record, nil)
	if err != nil {
		return err
	}
	if !created {
		return ErrActionAuditAlreadyExists
	}
	return nil
}

func (m *MemoryStore) GetActionAudit(actionID string) (ActionAuditRecord, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return ActionAuditRecord{}, false, nil
	}
	for i := len(m.actionAudits) - 1; i >= 0; i-- {
		if m.actionAudits[i].ID == actionID {
			return cloneActionAuditRecordForRead(m.actionAudits[i]), true, nil
		}
	}
	return ActionAuditRecord{}, false, nil
}

// latestActionAuditMatching scans all audits and returns a clone of the most
// recent record accepted by match (latest UpdatedAt, ties broken by CreatedAt).
func (m *MemoryStore) latestActionAuditMatching(match func(ActionAuditRecord) bool) (ActionAuditRecord, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var latest ActionAuditRecord
	found := false
	for _, record := range m.actionAudits {
		if !match(record) {
			continue
		}
		if !found ||
			record.UpdatedAt.After(latest.UpdatedAt) ||
			(record.UpdatedAt.Equal(latest.UpdatedAt) && record.CreatedAt.After(latest.CreatedAt)) {
			latest = record
			found = true
		}
	}
	if !found {
		return ActionAuditRecord{}, false, nil
	}
	return cloneActionAuditRecordForRead(latest), true, nil
}

func (m *MemoryStore) GetLatestActionAuditByOrigin(surface, investigationID string) (ActionAuditRecord, bool, error) {
	surface = strings.TrimSpace(surface)
	investigationID = strings.TrimSpace(investigationID)
	if surface == "" || investigationID == "" {
		return ActionAuditRecord{}, false, nil
	}
	return m.latestActionAuditMatching(func(record ActionAuditRecord) bool {
		return record.Origin != nil &&
			strings.TrimSpace(record.Origin.Surface) == surface &&
			strings.TrimSpace(record.Origin.InvestigationID) == investigationID
	})
}

func (m *MemoryStore) GetLatestActionAuditByOperationalRecord(surface, operationalRecordID string) (ActionAuditRecord, bool, error) {
	surface = strings.TrimSpace(surface)
	operationalRecordID = strings.TrimSpace(operationalRecordID)
	if surface == "" || operationalRecordID == "" {
		return ActionAuditRecord{}, false, nil
	}
	return m.latestActionAuditMatching(func(record ActionAuditRecord) bool {
		return record.Origin != nil &&
			strings.TrimSpace(record.Origin.Surface) == surface &&
			strings.TrimSpace(record.Origin.OperationalRecordID) == operationalRecordID
	})
}

func (m *MemoryStore) GetLatestActionAuditsByOperationalRecords(
	surface string,
	operationalRecordIDs []string,
) (map[string]ActionAuditRecord, error) {
	surface = strings.TrimSpace(surface)
	ids := uniqueStrings(operationalRecordIDs)
	if surface == "" || len(ids) == 0 {
		return map[string]ActionAuditRecord{}, nil
	}
	if len(ids) > 200 {
		return nil, fmt.Errorf("operational action audit batch exceeds 200 records")
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]ActionAuditRecord, len(ids))
	for _, record := range m.actionAudits {
		if record.Origin == nil ||
			strings.TrimSpace(record.Origin.Surface) != surface {
			continue
		}
		recordID := strings.TrimSpace(record.Origin.OperationalRecordID)
		if _, found := wanted[recordID]; !found {
			continue
		}
		latest, found := result[recordID]
		if !found ||
			record.UpdatedAt.After(latest.UpdatedAt) ||
			(record.UpdatedAt.Equal(latest.UpdatedAt) &&
				record.CreatedAt.After(latest.CreatedAt)) {
			result[recordID] = cloneActionAuditRecordForRead(record)
		}
	}
	return result, nil
}

func (m *MemoryStore) GetVerifiedActionAuditsByOrigins(
	surfaces []string,
	limit int,
) ([]ActionAuditRecord, error) {
	surfaces = uniqueStrings(surfaces)
	if len(surfaces) == 0 {
		return []ActionAuditRecord{}, nil
	}
	if limit < 1 || limit > 50 {
		return nil, fmt.Errorf("verified action audit limit must be between 1 and 50")
	}
	wanted := make(map[string]struct{}, len(surfaces))
	for _, surface := range surfaces {
		wanted[surface] = struct{}{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	records := make([]ActionAuditRecord, 0, limit)
	for _, record := range m.actionAudits {
		if record.State != ActionStateCompleted || record.Origin == nil {
			continue
		}
		if _, found := wanted[strings.TrimSpace(record.Origin.Surface)]; !found {
			continue
		}
		truth := CanonicalActionResultV2(record)
		if truth.Execution.Status != ActionExecutionSucceeded ||
			truth.Verification.Status != ActionVerificationConfirmed {
			continue
		}
		records = append(records, cloneActionAuditRecordForRead(record))
	}
	sort.SliceStable(records, func(i, j int) bool {
		if !records[i].UpdatedAt.Equal(records[j].UpdatedAt) {
			return records[i].UpdatedAt.After(records[j].UpdatedAt)
		}
		if !records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].CreatedAt.After(records[j].CreatedAt)
		}
		return records[i].ID < records[j].ID
	})
	if len(records) > limit {
		records = records[:limit]
	}
	return records, nil
}

func (m *MemoryStore) GetPendingActionAudits(limit int) ([]ActionAuditRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := make([]ActionAuditRecord, 0)
	for _, record := range m.actionAudits {
		if record.State == ActionStatePending {
			out = append(out, cloneActionAuditRecordForRead(record))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].UpdatedAt.Before(out[j].UpdatedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func cloneActionAuditRecordForRead(record ActionAuditRecord) ActionAuditRecord {
	return redactActionAuditRecordFromStore(record)
}

func (m *MemoryStore) RecordActionDecision(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action decision event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	if normalizedEvent.Kind != ActionLifecycleEventDecision || normalizedEvent.DecisionRevision != normalizedRecord.DecisionRevision {
		return fmt.Errorf("action decision event revision does not match action audit revision")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.actionAudits {
		if m.actionAudits[i].ID == normalizedRecord.ID {
			command, err := PrepareActionDecisionAppend(m.actionAudits[i], normalizedRecord, normalizedEvent)
			if err != nil {
				return err
			}
			if command.TransitionEvent != nil {
				for _, existing := range m.actionLifecycleEvents {
					if existing.ActionID == command.TransitionEvent.ActionID && existing.Kind == ActionLifecycleEventTransition && existing.State == command.TransitionEvent.State {
						return fmt.Errorf("action lifecycle state %q already recorded for %q", command.TransitionEvent.State, command.TransitionEvent.ActionID)
					}
				}
			}
			m.actionAudits[i] = command.Record
			m.actionLifecycleEvents = append(m.actionLifecycleEvents, command.DecisionEvent)
			if command.TransitionEvent != nil {
				m.actionLifecycleEvents = append(m.actionLifecycleEvents, *command.TransitionEvent)
			}
			return nil
		}
	}
	return fmt.Errorf("action audit %q not found", normalizedRecord.ID)
}

func (m *MemoryStore) RecordActionExecutionStart(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateExecuting || normalizedEvent.State != ActionStateExecuting {
		return fmt.Errorf("action execution start must persist executing state")
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution start event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	// Redact secret shapes from operator-authored fields and command
	// output before persisting; see RecordActionAudit for the contract.
	normalizedRecord = RedactAuditRecord(normalizedRecord)

	m.mu.Lock()
	defer m.mu.Unlock()
	replaced := false
	for i := range m.actionAudits {
		if m.actionAudits[i].ID == normalizedRecord.ID {
			if !ActionAuditIdentityMatches(m.actionAudits[i], normalizedRecord) {
				return ErrActionIdentityConflict
			}
			if err := ValidateActionExecutionStart(m.actionAudits[i], normalizedEvent.Timestamp); err != nil {
				return err
			}
			m.actionAudits[i] = normalizedRecord
			replaced = true
			break
		}
	}
	if !replaced {
		return fmt.Errorf("action audit %q not found", normalizedRecord.ID)
	}
	m.actionLifecycleEvents = append(m.actionLifecycleEvents, normalizedEvent)
	return nil
}

func (m *MemoryStore) RecordActionPolicyExecutionStart(record ActionAuditRecord, approvalEvent, executionEvent ActionLifecycleEvent) error {
	record, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	approvalEvent, err = NormalizeActionLifecycleEvent(approvalEvent)
	if err != nil {
		return err
	}
	executionEvent, err = NormalizeActionLifecycleEvent(executionEvent)
	if err != nil {
		return err
	}
	if record.State != ActionStateExecuting || approvalEvent.State != ActionStateApproved || executionEvent.State != ActionStateExecuting || approvalEvent.ActionID != record.ID || executionEvent.ActionID != record.ID {
		return errors.New("policy admission must persist matching approved and executing events")
	}
	if len(record.Approvals) == 0 || record.Approvals[len(record.Approvals)-1].Method != MethodPolicy || record.Approvals[len(record.Approvals)-1].PolicyLease == nil {
		return ErrActionPolicyAuthorizationInvalid
	}
	record = RedactAuditRecord(record)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.actionAudits {
		if m.actionAudits[i].ID != record.ID {
			continue
		}
		current := m.actionAudits[i]
		if !ActionAuditIdentityMatches(current, record) {
			return ErrActionIdentityConflict
		}
		if current.State != ActionStatePlanned && current.State != ActionStatePending {
			return actionTransitionConflict(current, record, ErrActionNotApproved)
		}
		m.actionAudits[i] = record
		m.actionLifecycleEvents = append(m.actionLifecycleEvents, approvalEvent, executionEvent)
		return nil
	}
	return fmt.Errorf("action audit %q not found", record.ID)
}

func (m *MemoryStore) RecordActionExecutionResult(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateCompleted && normalizedRecord.State != ActionStateFailed {
		return fmt.Errorf("action execution result must persist terminal execution state")
	}
	if normalizedEvent.State != normalizedRecord.State {
		return fmt.Errorf("action execution result event state %q does not match audit state %q", normalizedEvent.State, normalizedRecord.State)
	}
	if normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution result event id %q does not match action audit id %q", normalizedEvent.ActionID, normalizedRecord.ID)
	}
	// Redact secret shapes from operator-authored fields and command
	// output before persisting; see RecordActionAudit for the contract.
	normalizedRecord = RedactAuditRecord(normalizedRecord)

	m.mu.Lock()
	defer m.mu.Unlock()
	replaced := false
	for i := range m.actionAudits {
		if m.actionAudits[i].ID == normalizedRecord.ID {
			if m.actionAudits[i].State != ActionStateExecuting {
				return actionTransitionConflict(m.actionAudits[i], normalizedRecord, ErrActionNotExecuting)
			}
			if !ActionAuditIdentityMatches(m.actionAudits[i], normalizedRecord) {
				return ErrActionIdentityConflict
			}
			m.actionAudits[i] = normalizedRecord
			replaced = true
			break
		}
	}
	if !replaced {
		return fmt.Errorf("action audit %q not found", normalizedRecord.ID)
	}
	m.actionLifecycleEvents = append(m.actionLifecycleEvents, normalizedEvent)
	return nil
}

func (m *MemoryStore) RecordActionExecutionRefusal(record ActionAuditRecord, event ActionLifecycleEvent) error {
	normalizedRecord, err := NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	normalizedEvent, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	if normalizedRecord.State != ActionStateFailed || normalizedEvent.State != ActionStateFailed || normalizedEvent.ActionID != normalizedRecord.ID {
		return fmt.Errorf("action execution refusal must persist matching failed state")
	}
	normalizedRecord = RedactAuditRecord(normalizedRecord)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.actionAudits {
		if m.actionAudits[i].ID != normalizedRecord.ID {
			continue
		}
		current := m.actionAudits[i]
		if !ActionAuditIdentityMatches(current, normalizedRecord) {
			return ErrActionIdentityConflict
		}
		switch current.State {
		case ActionStatePlanned, ActionStatePending, ActionStateApproved:
			m.actionAudits[i] = normalizedRecord
			m.actionLifecycleEvents = append(m.actionLifecycleEvents, normalizedEvent)
			return nil
		default:
			return actionTransitionConflict(current, normalizedRecord, ErrActionExecutionFinal)
		}
	}
	return fmt.Errorf("action audit %q not found", normalizedRecord.ID)
}

func (m *MemoryStore) GetActionAudits(canonicalID string, since time.Time, limit int) ([]ActionAuditRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	canonicalID = CanonicalResourceID(canonicalID)
	var out []ActionAuditRecord
	for i := len(m.actionAudits) - 1; i >= 0; i-- {
		record := m.actionAudits[i]
		if canonicalID != "" && CanonicalResourceID(record.Request.ResourceID) != canonicalID {
			continue
		}
		if !since.IsZero() && record.CreatedAt.Before(since) {
			continue
		}
		out = append(out, cloneActionAuditRecordForRead(record))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryStore) RecordActionLifecycleEvent(event ActionLifecycleEvent) error {
	normalized, err := NormalizeActionLifecycleEvent(event)
	if err != nil {
		return err
	}
	event = normalized

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.actionLifecycleEvents {
		if existing.ActionID != event.ActionID {
			continue
		}
		if event.Kind == ActionLifecycleEventTransition && existing.Kind == ActionLifecycleEventTransition && existing.State == event.State {
			return fmt.Errorf("action lifecycle state %q already recorded for %q", event.State, event.ActionID)
		}
		if event.Kind == ActionLifecycleEventDecision && existing.Kind == ActionLifecycleEventDecision && existing.DecisionRevision == event.DecisionRevision {
			return fmt.Errorf("action decision revision %d already recorded for %q", event.DecisionRevision, event.ActionID)
		}
	}
	m.actionLifecycleEvents = append(m.actionLifecycleEvents, event)
	return nil
}

func (m *MemoryStore) GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]ActionLifecycleEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ActionLifecycleEvent
	for i := len(m.actionLifecycleEvents) - 1; i >= 0; i-- {
		event := m.actionLifecycleEvents[i]
		if actionID != "" && event.ActionID != actionID {
			continue
		}
		if !since.IsZero() && event.Timestamp.Before(since) {
			continue
		}
		out = append(out, event)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryStore) RecordExportAudit(record ExportAuditRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exportAudits = append(m.exportAudits, record)
	return nil
}

func (m *MemoryStore) GetExportAudits(since time.Time, limit int) ([]ExportAuditRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ExportAuditRecord
	for i := len(m.exportAudits) - 1; i >= 0; i-- {
		record := m.exportAudits[i]
		if !since.IsZero() && record.Timestamp.Before(since) {
			continue
		}
		out = append(out, record)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// GetResourceOperatorState returns the operator-set state for the given
// canonical resource ID. The found bool distinguishes "no entry" (the
// default no-state posture) from "explicit empty entry the operator
// cleared" — both have the same effective behavior but the latter may
// be surfaced differently on the audit timeline. An ID that holds no row but
// that a canonical-ID succession retired answers as the SQLite store does, with
// the remediation block its successor carries.
func (m *MemoryStore) GetResourceOperatorState(canonicalID string) (ResourceOperatorState, bool, error) {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return ResourceOperatorState{}, false, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	state, ok := m.resourceOperatorState[canonicalID]
	if !ok {
		lock, carried := m.retiredIDRemediationLockLocked(canonicalID)
		return lock, carried, nil
	}
	return state, true, nil
}

// retiredIDRemediationLockLocked is the read described at followRetiredID over
// the in-memory succession record; callers hold m.mu.
func (m *MemoryStore) retiredIDRemediationLockLocked(retiredID string) (ResourceOperatorState, bool) {
	lock, carried, _ := followRetiredID(retiredID,
		func(id string) (string, bool, error) {
			successor, retired := m.canonicalSuccessions[id]
			return successor, retired, nil
		},
		func(id string) (ResourceOperatorState, bool, error) {
			state, found := m.resourceOperatorState[id]
			return state, found, nil
		},
	)
	return lock, carried
}

// SetResourceOperatorState upserts the supplied state, validating it
// before persistence. Callers should pass a fully-populated record;
// per-field merge is not supported, so reading the existing state and
// modifying it is the operator's responsibility.
func (m *MemoryStore) SetResourceOperatorState(state ResourceOperatorState) error {
	state = NormalizeResourceOperatorState(state)
	if err := ValidateResourceOperatorState(state); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.resourceOperatorState == nil {
		m.resourceOperatorState = make(map[string]ResourceOperatorState)
	}
	m.resourceOperatorState[state.CanonicalID] = state
	return nil
}

// SetResourceOperatorStateWithMaintenanceLifecycle updates the in-memory
// source row and derived timeline projection under one lock.
func (m *MemoryStore) SetResourceOperatorStateWithMaintenanceLifecycle(state ResourceOperatorState) (ResourceOperatorState, error) {
	state = NormalizeResourceOperatorState(state)
	if err := ValidateResourceOperatorState(state); err != nil {
		return ResourceOperatorState{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.resourceOperatorState == nil {
		m.resourceOperatorState = make(map[string]ResourceOperatorState)
	}
	previous, previousFound := m.resourceOperatorState[state.CanonicalID]
	m.resourceOperatorState[state.CanonicalID] = state
	if change, ok := BuildMaintenanceWindowLifecycleChange(previous, previousFound, state, true, state.SetAt, state.SetBy); ok {
		if err := m.recordChangeLocked(change); err != nil {
			return ResourceOperatorState{}, fmt.Errorf("record maintenance window lifecycle change: %w", err)
		}
	}
	return state, nil
}

// ClearResourceOperatorState removes any operator-set state for the
// given canonical ID. Returns nil whether or not an entry was present —
// the operation is idempotent so the API surface can issue
// fire-and-forget DELETE without round-tripping the existence check.
func (m *MemoryStore) ClearResourceOperatorState(canonicalID string) error {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.resourceOperatorState, canonicalID)
	return nil
}

// ClearResourceOperatorStateWithMaintenanceLifecycle clears the in-memory
// source row and derived timeline projection under one lock.
func (m *MemoryStore) ClearResourceOperatorStateWithMaintenanceLifecycle(canonicalID string, observedAt time.Time, actor string) error {
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	previous, previousFound := m.resourceOperatorState[canonicalID]
	delete(m.resourceOperatorState, canonicalID)
	current := ResourceOperatorState{CanonicalID: canonicalID}
	if change, ok := BuildMaintenanceWindowLifecycleChange(previous, previousFound, current, false, observedAt, actor); ok {
		if err := m.recordChangeLocked(change); err != nil {
			return fmt.Errorf("record maintenance window lifecycle change: %w", err)
		}
	}
	return nil
}

func normalizePair(a, b string) (string, string) {
	a = CanonicalResourceID(a)
	b = CanonicalResourceID(b)
	if a > b {
		return b, a
	}
	return a, b
}

func sanitizeOrgID(orgID string) string {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(orgID))
	lastWasUnderscore := false
	for _, r := range orgID {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' ||
			r == '_' {
			if b.Len() >= maxOrgIDLength {
				break
			}
			b.WriteRune(r)
			lastWasUnderscore = false
			continue
		}

		if !lastWasUnderscore {
			if b.Len() >= maxOrgIDLength {
				break
			}
			b.WriteByte('_')
			lastWasUnderscore = true
		}
	}

	sanitized := strings.Trim(b.String(), "_-")
	if len(sanitized) > maxOrgIDLength {
		sanitized = sanitized[:maxOrgIDLength]
	}
	return sanitized
}

func legacyResourceStoreFileName(orgID string) string {
	orgPart := sanitizeOrgID(orgID)
	if orgPart != "" && orgPart != defaultOrgID {
		return fmt.Sprintf("unified_resources_%s.db", orgPart)
	}
	return resourceDBFileName
}

func sqliteFileURI(path string, params url.Values) string {
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	return (&url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: params.Encode(),
	}).String()
}
