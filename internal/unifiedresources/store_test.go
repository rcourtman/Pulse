package unifiedresources

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	"github.com/stretchr/testify/require"
)

func TestSQLiteResourceStoreDoesNotPersistRawOperationReceiptProtocolOrReplayAuthority(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	host := models.Host{
		ID: "agent-receipt", Hostname: "host-receipt", Platform: "linux", Status: "online", LastSeen: now,
		CommandsEnabled: true, OperationReceiptVersion: operationreceipt.ProtocolVersion,
		Disks:          []models.Disk{{Mountpoint: "/", Usage: 95}},
		PackageUpdates: &models.HostPackageUpdateStatus{Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 1, CheckedAt: now, ObservedAt: now},
		StorageCleanup: &models.HostStorageCleanupStatus{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: 512 << 20, CheckedAt: now, ObservedAt: now},
	}
	resource := HostIngestRecord(host).Resource
	encoded, err := json.Marshal(resource)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "operationReceiptVersion") || strings.Contains(string(encoded), "operation_receipt_version") {
		t.Fatalf("public resource exposed raw receipt protocol: %s", encoded)
	}
	capabilities := map[string]bool{}
	for _, capability := range resource.Capabilities {
		capabilities[capability.Name] = true
	}
	if !capabilities["install_os_updates"] || !capabilities["clean_package_cache"] || len(capabilities) != 2 {
		t.Fatalf("derived capabilities = %#v", capabilities)
	}

	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.db.Query(`SELECT name, sql FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, schema string
		if err := rows.Scan(&name, &schema); err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(schema)
		if strings.Contains(lower, "operation_receipt_version") || name == "operation_receipts" {
			t.Fatalf("resource store acquired raw protocol or agent replay authority: table=%q schema=%q", name, schema)
		}
		if name == "resource_metadata" {
			t.Fatalf("resource store declares the dead resource_metadata table; guest metadata lives in the JSON-file store (internal/config/guest_metadata.go): schema=%q", schema)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func atomicLifecycleTestRecord(id string, state ActionState) ActionAuditRecord {
	now := time.Date(2026, 7, 11, 12, 0, 0, 0, time.UTC)
	actor := ActionActor{SubjectID: "agent:test", Kind: ActionActorService, CredentialID: "service:test", OrgID: "default"}
	return ActionAuditRecord{
		ID: id, CreatedAt: now, UpdatedAt: now, State: state,
		Request: ActionRequest{RequestID: "req-" + id, ResourceID: "vm:42", CapabilityName: "restart", Reason: "atomic lifecycle proof", RequestedBy: "agent:test", Actor: actor},
		Plan:    ActionPlan{ActionID: id, RequestID: "req-" + id, Allowed: true, RequiresApproval: state == ActionStatePending, ApprovalPolicy: ApprovalAdmin, ApprovalRequirement: ApprovalRequirementForFloor(ApprovalAdmin), PlannedAt: now, ExpiresAt: now.Add(time.Hour), ResourceVersion: "resource:sha256:test", PolicyVersion: "policy:sha256:test", PlanHash: "sha256:" + id},
		Origin:  &ActionOrigin{Surface: "patrol", FindingID: "finding-1", InvestigationID: "inv-1", ProposalID: "proposal-1"},
	}
}

func atomicLifecycleInitialEvents(record ActionAuditRecord) []ActionLifecycleEvent {
	events := []ActionLifecycleEvent{{ActionID: record.ID, Timestamp: record.CreatedAt, State: ActionStatePlanned, Actor: record.Request.RequestedBy, Message: "Action plan created."}}
	if record.State == ActionStatePending {
		events = append(events, ActionLifecycleEvent{ActionID: record.ID, Timestamp: record.CreatedAt, State: ActionStatePending, Actor: record.Request.RequestedBy, Message: "Action is waiting for approval before execution."})
	}
	return events
}

func TestMemoryStoreCreateActionAuditConcurrentReturnsCurrent(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	record := atomicLifecycleTestRecord("act_memory_create", ActionStatePending)
	start := make(chan struct{})
	type result struct {
		current ActionAuditRecord
		created bool
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			current, created, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record))
			results <- result{current: current, created: created, err: err}
		}()
	}
	close(start)
	createdCount := 0
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatalf("CreateActionAudit: %v", got.err)
		}
		if got.created {
			createdCount++
		}
		if got.current.State != ActionStatePending {
			t.Fatalf("current state = %q", got.current.State)
		}
	}
	if createdCount != 1 {
		t.Fatalf("created count = %d, want 1", createdCount)
	}
	events, err := store.GetActionLifecycleEvents(record.ID, time.Time{}, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("events=%#v err=%v", events, err)
	}
}

func TestMemoryStoreActionAuditReadsDeepCopyPolicyProvenance(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	record := policyProvenanceTestRecord(t, "act_memory_policy_copy")
	created, ok, err := store.CreateActionAudit(record, policyProvenanceInitialEvents(record))
	if err != nil || !ok {
		t.Fatalf("CreateActionAudit: created=%v err=%v", ok, err)
	}
	created.Plan.PolicyDecision.Authorities[0].ReasonCodes[0] = PolicyReasonCapabilityApprovalMFA
	got, found, err := store.GetActionAudit(record.ID)
	if err != nil || !found || !reflect.DeepEqual(got.Plan.PolicyDecision, record.Plan.PolicyDecision) {
		t.Fatalf("GetActionAudit shared mutable provenance: found=%v err=%v provenance=%#v", found, err, got.Plan.PolicyDecision)
	}
	got.Plan.PolicyDecision.Authorities[0].ReasonCodes[0] = PolicyReasonCapabilityApprovalMFA
	pending, err := store.GetPendingActionAudits(10)
	if err != nil || len(pending) != 1 || !reflect.DeepEqual(pending[0].Plan.PolicyDecision, record.Plan.PolicyDecision) {
		t.Fatalf("GetPendingActionAudits shared mutable provenance: audits=%#v err=%v", pending, err)
	}
}

func TestMemoryStoreActionTransitionsAreMonotonic(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	record := atomicLifecycleTestRecord("act_memory_terminal", ActionStatePending)
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	approved, event, err := ApplyActionDecision(record, testBoundActionApproval(record, "operator", MethodSession, OutcomeApproved, "", record.CreatedAt.Add(time.Minute)), record.CreatedAt.Add(time.Minute))
	if err != nil || store.RecordActionDecision(approved, event) != nil {
		t.Fatalf("approve: %v", err)
	}
	started, startEvent, err := BeginActionExecution(approved, "operator", record.CreatedAt.Add(2*time.Minute))
	if err != nil || store.RecordActionExecutionStart(started, startEvent) != nil {
		t.Fatalf("start: %v", err)
	}
	completed, doneEvent, err := CompleteActionExecution(started, &ExecutionResult{Success: true}, "operator", record.CreatedAt.Add(3*time.Minute))
	if err != nil || store.RecordActionExecutionResult(completed, doneEvent) != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := store.RecordActionDecision(approved, event); !errors.Is(err, ErrActionDecisionRevisionConflict) {
		t.Fatalf("terminal rewind error=%v", err)
	}
}

func TestMemoryStorePolicyExecutionStartRequiresAuthorizationLease(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	record := atomicLifecycleTestRecord("act_memory_policy_lease", ActionStatePlanned)
	record.Plan.RequiresApproval = false
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	record.State = ActionStateExecuting
	record.Approvals = []ActionApprovalRecord{{Actor: "pulse_patrol_policy", Method: MethodPolicy, Outcome: OutcomeApproved}}
	approval := ActionLifecycleEvent{ActionID: record.ID, Timestamp: record.CreatedAt.Add(time.Minute), State: ActionStateApproved, Actor: "pulse_patrol_policy", Message: "Policy authorization approved action."}
	executing := ActionLifecycleEvent{ActionID: record.ID, Timestamp: record.CreatedAt.Add(time.Minute), State: ActionStateExecuting, Actor: "pulse_patrol_policy", Message: "Action execution started."}
	if err := store.RecordActionPolicyExecutionStart(record, approval, executing); !errors.Is(err, ErrActionPolicyAuthorizationInvalid) {
		t.Fatalf("error = %v, want ErrActionPolicyAuthorizationInvalid", err)
	}
	current, found, err := store.GetActionAudit(record.ID)
	if err != nil || !found {
		t.Fatalf("GetActionAudit found=%v err=%v", found, err)
	}
	if current.State != ActionStatePlanned || len(current.Approvals) != 0 {
		t.Fatalf("failed admission mutated audit: state=%q approvals=%d", current.State, len(current.Approvals))
	}
}

func TestMemoryStoreConcurrentExecutionStartHasOneCASWinner(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	record := atomicLifecycleTestRecord("act_memory_execute", ActionStatePlanned)
	record.Plan.RequiresApproval = false
	record.Plan.ApprovalPolicy = ApprovalNone
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	started, event, err := BeginActionExecution(record, "operator", record.CreatedAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for range 2 {
		go func() { <-start; errs <- store.RecordActionExecutionStart(started, event) }()
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-errs; err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("execution CAS winners = %d, want 1", successes)
	}
}

func TestSQLiteStoreCreateActionAuditConcurrentAcrossTwoInstances(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	record := atomicLifecycleTestRecord("act_sqlite_create", ActionStatePending)
	start := make(chan struct{})
	created := make(chan bool, 2)
	errs := make(chan error, 2)
	for _, store := range []*SQLiteResourceStore{first, second} {
		go func(s *SQLiteResourceStore) {
			<-start
			_, ok, err := s.CreateActionAudit(record, atomicLifecycleInitialEvents(record))
			created <- ok
			errs <- err
		}(store)
	}
	close(start)
	createdCount := 0
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if <-created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("created count=%d, want 1", createdCount)
	}
	events, err := first.GetActionLifecycleEvents(record.ID, time.Time{}, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("events=%#v err=%v", events, err)
	}
}

func TestSQLiteStoreActionTransitionCASAcrossTwoInstances(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	record := atomicLifecycleTestRecord("act_sqlite_decide", ActionStatePending)
	if _, _, err := first.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	approved, approvedEvent, _ := ApplyActionDecision(record, testBoundActionApproval(record, "one", MethodSession, OutcomeApproved, "", record.CreatedAt.Add(time.Minute)), record.CreatedAt.Add(time.Minute))
	rejected, rejectedEvent, _ := ApplyActionDecision(record, testBoundActionApproval(record, "two", MethodSession, OutcomeRejected, "", record.CreatedAt.Add(time.Minute)), record.CreatedAt.Add(time.Minute))
	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() { <-start; errs <- first.RecordActionDecision(approved, approvedEvent) }()
	go func() { <-start; errs <- second.RecordActionDecision(rejected, rejectedEvent) }()
	close(start)
	successes := 0
	for range 2 {
		if err := <-errs; err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("decision CAS winners=%d, want 1", successes)
	}
}

func TestSQLiteStoreConcurrentExecutionStartAcrossTwoInstancesHasOneWinner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	record := atomicLifecycleTestRecord("act_sqlite_execute", ActionStatePlanned)
	record.Plan.RequiresApproval = false
	record.Plan.ApprovalPolicy = ApprovalNone
	if _, _, err := first.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	started, event, _ := BeginActionExecution(record, "operator", record.CreatedAt.Add(time.Minute))
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, store := range []*SQLiteResourceStore{first, second} {
		go func(s *SQLiteResourceStore) { <-start; errs <- s.RecordActionExecutionStart(started, event) }(store)
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-errs; err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("execution CAS winners=%d, want 1", successes)
	}
}

func TestSQLiteStoreCreateActionAuditRollsBackWhenInitialEventInsertFails(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	if _, err := store.db.Exec(`CREATE TRIGGER fail_initial_event BEFORE INSERT ON action_lifecycle_events BEGIN SELECT RAISE(ABORT, 'forced event failure'); END`); err != nil {
		t.Fatal(err)
	}
	record := atomicLifecycleTestRecord("act_create_rollback", ActionStatePending)
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err == nil {
		t.Fatal("expected creation failure")
	}
	if _, found, err := store.GetActionAudit(record.ID); err != nil || found {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestSQLiteStoreActionDecisionRollsBackWhenDecisionEventInsertFails(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	record := atomicLifecycleTestRecord("act_transition_rollback", ActionStatePending)
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER fail_decision_event BEFORE INSERT ON action_lifecycle_events WHEN NEW.kind = 'decision' BEGIN SELECT RAISE(ABORT, 'forced decision event failure'); END`); err != nil {
		t.Fatal(err)
	}
	approved, event, _ := ApplyActionDecision(record, testBoundActionApproval(record, "operator", MethodSession, OutcomeApproved, "", record.CreatedAt.Add(time.Minute)), record.CreatedAt.Add(time.Minute))
	if err := store.RecordActionDecision(approved, event); err == nil {
		t.Fatal("expected transition failure")
	}
	current, found, err := store.GetActionAudit(record.ID)
	if err != nil || !found || current.State != ActionStatePending || current.DecisionRevision != 0 || len(current.Approvals) != 0 {
		t.Fatalf("current=%#v found=%v err=%v", current, found, err)
	}
	events, _ := store.GetActionLifecycleEvents(record.ID, time.Time{}, 20)
	if len(events) != 2 {
		t.Fatalf("decision-event failure leaked events: %#v", events)
	}
}

func TestSQLiteStoreActionDecisionRollsBackWhenResultingTransitionInsertFails(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	record := atomicLifecycleTestRecord("act_transition_rollback", ActionStatePending)
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER fail_resulting_transition BEFORE INSERT ON action_lifecycle_events WHEN NEW.kind = 'transition' AND NEW.state = 'approved' BEGIN SELECT RAISE(ABORT, 'forced transition event failure'); END`); err != nil {
		t.Fatal(err)
	}
	approved, event, _ := ApplyActionDecision(record, testBoundActionApproval(record, "operator", MethodSession, OutcomeApproved, "", record.CreatedAt.Add(time.Minute)), record.CreatedAt.Add(time.Minute))
	if err := store.RecordActionDecision(approved, event); err == nil {
		t.Fatal("expected resulting transition failure")
	}
	current, found, err := store.GetActionAudit(record.ID)
	if err != nil || !found || current.State != ActionStatePending || current.DecisionRevision != 0 || len(current.Approvals) != 0 {
		t.Fatalf("current=%#v found=%v err=%v", current, found, err)
	}
	events, _ := store.GetActionLifecycleEvents(record.ID, time.Time{}, 20)
	if len(events) != 2 {
		t.Fatalf("transition-event failure leaked events: %#v", events)
	}
}

func TestSQLiteStoreLifecycleRestartPreservesMonotonicState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	record := atomicLifecycleTestRecord("act_restart_terminal", ActionStatePlanned)
	record.Plan.RequiresApproval = false
	record.Plan.ApprovalPolicy = ApprovalNone
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	started, startEvent, _ := BeginActionExecution(record, "operator", record.CreatedAt.Add(time.Minute))
	if err := store.RecordActionExecutionStart(started, startEvent); err != nil {
		t.Fatal(err)
	}
	completed, doneEvent, _ := CompleteActionExecution(started, &ExecutionResult{Success: true}, "operator", record.CreatedAt.Add(2*time.Minute))
	if err := store.RecordActionExecutionResult(completed, doneEvent); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	current, created, err := reopened.CreateActionAudit(record, atomicLifecycleInitialEvents(record))
	if err != nil || created || current.State != ActionStateCompleted {
		t.Fatalf("current=%#v created=%v err=%v", current, created, err)
	}
}

func TestSQLiteStoreRestartDoesNotReadmitExecutingAction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	record := atomicLifecycleTestRecord("act_restart_executing", ActionStatePlanned)
	record.Plan.RequiresApproval = false
	record.Plan.ApprovalPolicy = ApprovalNone
	if _, _, err := store.CreateActionAudit(record, atomicLifecycleInitialEvents(record)); err != nil {
		t.Fatal(err)
	}
	started, event, _ := BeginActionExecution(record, "operator", record.CreatedAt.Add(time.Minute))
	if err := store.RecordActionExecutionStart(started, event); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecordActionExecutionStart(started, event); !errors.Is(err, ErrActionAlreadyExecuting) {
		t.Fatalf("error=%v", err)
	}
}

func TestSQLiteActionLifecycleMigrationRetainsHistoricalDuplicatesAndRestoresTransitionUniqueness(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "resources", "unified_resources.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE action_lifecycle_events (id INTEGER PRIMARY KEY AUTOINCREMENT, action_id TEXT NOT NULL, timestamp DATETIME NOT NULL, state TEXT NOT NULL, actor TEXT, message TEXT)`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.Exec(`INSERT INTO action_lifecycle_events (action_id, timestamp, state, actor, message) VALUES (?, ?, ?, '', '')`, "act_event_dedupe", time.Now().UTC(), string(ActionStatePlanned)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := NewSQLiteResourceStore(dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	events, err := store.GetActionLifecycleEvents("act_event_dedupe", time.Time{}, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("events=%#v err=%v", events, err)
	}
	kinds := map[ActionLifecycleEventKind]int{}
	for _, event := range events {
		kinds[event.Kind]++
	}
	if kinds[ActionLifecycleEventTransition] != 1 || kinds[ActionLifecycleEventLegacy] != 1 {
		t.Fatalf("migrated historical event kinds=%v, want one transition and one retained legacy fact", kinds)
	}
	duplicateTransition := ActionLifecycleEvent{ActionID: "act_event_dedupe", Timestamp: time.Now().UTC(), State: ActionStatePlanned}
	if err := store.RecordActionLifecycleEvent(duplicateTransition); err == nil {
		t.Fatal("duplicate planned transition should remain rejected after migration")
	}
}

func TestSanitizeOrgID_AllowsSafeChars(t *testing.T) {
	t.Parallel()
	in := "Acme_Org-123"
	if got := sanitizeOrgID(in); got != in {
		t.Fatalf("sanitizeOrgID(%q) = %q, want %q", in, got, in)
	}
}

func TestSanitizeOrgID_StripsUnsafeCharsAndBoundsLength(t *testing.T) {
	t.Parallel()
	in := "../../../../tenant?mode=memory&_pragma=trusted_schema(OFF)#frag"
	got := sanitizeOrgID(in)

	if got == "" {
		t.Fatal("expected non-empty sanitized org ID")
	}
	if len(got) > maxOrgIDLength {
		t.Fatalf("sanitizeOrgID length = %d, want <= %d", len(got), maxOrgIDLength)
	}
	if strings.ContainsAny(got, "/\\?&=#. \t\r\n") {
		t.Fatalf("sanitizeOrgID produced unsafe characters: %q", got)
	}
}

func TestSanitizeOrgID_AllUnsafeInputReturnsEmpty(t *testing.T) {
	t.Parallel()
	if got := sanitizeOrgID("../??//..  "); got != "" {
		t.Fatalf("sanitizeOrgID returned %q, want empty string", got)
	}
}

func TestNewSQLiteResourceStore_DefaultOrgUsesSharedResourcesPath(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	store, err := NewSQLiteResourceStore(dataDir, "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	wantPath := filepath.Join(dataDir, "resources", "unified_resources.db")
	if store.dbPath != wantPath {
		t.Fatalf("db path = %q, want %q", store.dbPath, wantPath)
	}
}

func TestNewSQLiteResourceStore_NonDefaultOrgUsesTenantScopedPath(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	store, err := NewSQLiteResourceStore(dataDir, "org-a")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	wantPath := filepath.Join(dataDir, "orgs", "org-a", "resources", "unified_resources.db")
	if store.dbPath != wantPath {
		t.Fatalf("db path = %q, want %q", store.dbPath, wantPath)
	}
}

func TestNewSQLiteResourceStore_OrgDotAndUnderscoreDoNotCollide(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	dotStore, err := NewSQLiteResourceStore(dataDir, "org.a")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore(org.a) returned error: %v", err)
	}
	defer dotStore.Close()

	underscoreStore, err := NewSQLiteResourceStore(dataDir, "org_a")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore(org_a) returned error: %v", err)
	}
	defer underscoreStore.Close()

	if dotStore.dbPath == underscoreStore.dbPath {
		t.Fatalf("db path collision: org.a and org_a both mapped to %q", dotStore.dbPath)
	}
}

func TestNewSQLiteResourceStore_RejectsInvalidOrgID(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	if _, err := NewSQLiteResourceStore(dataDir, "../bad-org"); err == nil {
		t.Fatal("expected invalid org ID error, got nil")
	}
}

func TestNewSQLiteResourceStore_RecoversFromCorruptedDB(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()

	store, err := NewSQLiteResourceStore(dataDir, "default")
	if err != nil {
		t.Fatalf("initial store: %v", err)
	}
	store.Close()

	dbPath := filepath.Join(dataDir, "resources", "unified_resources.db")
	if err := os.WriteFile(dbPath, []byte("this is not a valid sqlite database"), 0o600); err != nil {
		t.Fatalf("corrupt database: %v", err)
	}

	recovered, err := NewSQLiteResourceStore(dataDir, "default")
	if err != nil {
		t.Fatalf("expected recovery from corrupted db, got error: %v", err)
	}
	defer recovered.Close()

	matches, err := filepath.Glob(dbPath + ".corrupted.*")
	if err != nil || len(matches) == 0 {
		t.Fatal("expected corrupted database to be backed up")
	}
}

func TestNewSQLiteResourceStore_MigratesLegacyStore(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	orgID := "org_a"
	legacyPath := filepath.Join(dataDir, "resources", legacyResourceStoreFileName(orgID))
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(legacyPath), err)
	}
	seedLegacyLinksTable(t, legacyPath)

	store, err := NewSQLiteResourceStore(dataDir, orgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	links, err := store.GetLinks()
	if err != nil {
		t.Fatalf("GetLinks returned error: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("GetLinks length = %d, want 1", len(links))
	}
	if links[0].ResourceA != "legacy-a" || links[0].ResourceB != "legacy-b" {
		t.Fatalf("unexpected migrated link: %+v", links[0])
	}

	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("legacy db should remain for compatibility, stat(%q) failed: %v", legacyPath, err)
	}
	if store.dbPath == legacyPath {
		t.Fatalf("expected migrated store path to differ from legacy path: %q", store.dbPath)
	}
}

func TestNewSQLiteResourceStore_DoesNotMigrateDefaultOrgStore(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	defaultStore, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore(default) returned error: %v", err)
	}
	defer defaultStore.Close()
	if err := defaultStore.AddLink(ResourceLink{ResourceA: "default-a", ResourceB: "default-b", PrimaryID: "default-a", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("AddLink returned error: %v", err)
	}

	// Every ID here is a valid organization ID that the legacy naming scheme
	// mapped onto the default organization's unified_resources.db.
	for _, orgID := range []string{"default.", "default..", ".default", "-default-", "_.default._", "_", "-", "..."} {
		t.Run(orgID, func(t *testing.T) {
			store, err := NewSQLiteResourceStore(dataDir, orgID)
			if err != nil {
				t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
			}
			defer store.Close()

			if store.dbPath == defaultStore.dbPath {
				t.Fatalf("org %q shares the default organization's store %q", orgID, store.dbPath)
			}
			links, err := store.GetLinks()
			if err != nil {
				t.Fatalf("GetLinks returned error: %v", err)
			}
			if len(links) != 0 {
				t.Fatalf("org %q received the default organization's links: %+v", orgID, links)
			}
		})
	}
}

func TestNewSQLiteResourceStore_DoesNotMigrateAnotherOrgsLegacyStore(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	legacyPath := filepath.Join(dataDir, "resources", legacyResourceStoreFileName("org_a"))
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(legacyPath), err)
	}
	seedLegacyLinksTable(t, legacyPath)

	for _, tc := range []struct {
		orgID     string
		wantLinks int
	}{
		{orgID: "org.a", wantLinks: 0},
		{orgID: "org_a.", wantLinks: 0},
		{orgID: ".org_a", wantLinks: 0},
		{orgID: "-org_a-", wantLinks: 0},
		{orgID: "_org_a", wantLinks: 0},
		{orgID: "org_a", wantLinks: 1},
	} {
		t.Run(tc.orgID, func(t *testing.T) {
			store, err := NewSQLiteResourceStore(dataDir, tc.orgID)
			if err != nil {
				t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
			}
			defer store.Close()

			links, err := store.GetLinks()
			if err != nil {
				t.Fatalf("GetLinks returned error: %v", err)
			}
			if len(links) != tc.wantLinks {
				t.Fatalf("org %q has %d migrated links, want %d: %+v", tc.orgID, len(links), tc.wantLinks, links)
			}
		})
	}
}

func manualDecisionStores(t *testing.T) map[string]ResourceStore {
	t.Helper()
	sqlite, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	return map[string]ResourceStore{"sqlite": sqlite, "memory": NewMemoryStore()}
}

// manualDecisionRows returns the rows a store holds before read resolution,
// so the tests see what a write replaced rather than what a read hides.
func manualDecisionRows(t *testing.T, store ResourceStore) ([]ResourceLink, []ResourceExclusion) {
	t.Helper()
	switch s := store.(type) {
	case *SQLiteResourceStore:
		links, err := s.storedLinks()
		if err != nil {
			t.Fatalf("storedLinks: %v", err)
		}
		exclusions, err := s.storedExclusions()
		if err != nil {
			t.Fatalf("storedExclusions: %v", err)
		}
		return links, exclusions
	case *MemoryStore:
		s.mu.RLock()
		defer s.mu.RUnlock()
		return append([]ResourceLink(nil), s.links...), append([]ResourceExclusion(nil), s.exclusions...)
	}
	t.Fatalf("unexpected store %T", store)
	return nil, nil
}

// seedReversedManualRows stores a link and an exclusion for a pair in the
// order canonical-ID succession can leave, which writes never produce.
func seedReversedManualRows(t *testing.T, store ResourceStore, a, b string, at time.Time) {
	t.Helper()
	switch s := store.(type) {
	case *SQLiteResourceStore:
		if _, err := s.db.Exec(`INSERT INTO resource_links (resource_a, resource_b, primary_id, reason, created_by, created_at) VALUES (?, ?, ?, '', '', ?)`, a, b, a, at); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO resource_exclusions (resource_a, resource_b, reason, created_by, created_at) VALUES (?, ?, '', '', ?)`, a, b, at); err != nil {
			t.Fatal(err)
		}
	case *MemoryStore:
		s.mu.Lock()
		s.links = append(s.links, ResourceLink{ResourceA: a, ResourceB: b, PrimaryID: a, CreatedAt: at})
		s.exclusions = append(s.exclusions, ResourceExclusion{ResourceA: a, ResourceB: b, CreatedAt: at})
		s.mu.Unlock()
	default:
		t.Fatalf("unexpected store %T", store)
	}
}

// Unlink records an exclusion; it must also delete the link, or every
// registry keeps folding the pair. Link must delete an earlier exclusion the
// same way. The IDs arrive in either order, as the API takes either side as
// the path, and a row succession stored in the other order is replaced too.
func TestManualPairDecisionReplacesThePreviousOne(t *testing.T) {
	t.Parallel()
	for name, store := range manualDecisionStores(t) {
		t.Run(name, func(t *testing.T) {
			at := time.Date(2026, 10, 7, 21, 0, 0, 0, time.UTC)
			if err := store.AddLink(ResourceLink{ResourceA: "vm-web", ResourceB: "agent-web", PrimaryID: "vm-web", CreatedAt: at}); err != nil {
				t.Fatal(err)
			}
			if err := store.AddLink(ResourceLink{ResourceA: "vm-db", ResourceB: "agent-db", PrimaryID: "vm-db", CreatedAt: at}); err != nil {
				t.Fatal(err)
			}
			if links, exclusions := manualDecisionRows(t, store); len(links) != 2 || len(exclusions) != 0 {
				t.Fatalf("after links: links=%+v exclusions=%+v", links, exclusions)
			}

			seedReversedManualRows(t, store, "vm-web", "agent-web", at.Add(-time.Hour))
			if err := store.AddExclusion(ResourceExclusion{ResourceA: "agent-web", ResourceB: "vm-web", CreatedAt: at.Add(time.Minute)}); err != nil {
				t.Fatal(err)
			}
			links, exclusions := manualDecisionRows(t, store)
			if len(links) != 1 || !sameManualPair(links[0].ResourceA, links[0].ResourceB, "vm-db", "agent-db") {
				t.Fatalf("unlink kept the wrong link rows: %+v", links)
			}
			if len(exclusions) != 1 || !exclusions[0].CreatedAt.Equal(at.Add(time.Minute)) {
				t.Fatalf("unlink left exclusion rows %+v, want only its own", exclusions)
			}

			seedReversedManualRows(t, store, "vm-web", "agent-web", at.Add(-time.Hour))
			if err := store.AddLink(ResourceLink{ResourceA: "agent-web", ResourceB: "vm-web", PrimaryID: "vm-web", CreatedAt: at.Add(2 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			links, exclusions = manualDecisionRows(t, store)
			if len(links) != 2 || len(exclusions) != 0 {
				t.Fatalf("relink: links=%+v exclusions=%+v, want 2 links and no exclusions", links, exclusions)
			}

			// Linking a linked pair again replaces its link, primary included.
			if err := store.AddLink(ResourceLink{ResourceA: "agent-db", ResourceB: "vm-db", PrimaryID: "agent-db", CreatedAt: at.Add(3 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			links, _ = manualDecisionRows(t, store)
			primaries := map[string]string{}
			for _, link := range links {
				primaries[exclusionKey(link.ResourceA, link.ResourceB)] = link.PrimaryID
			}
			if len(links) != 2 || primaries[exclusionKey("vm-db", "agent-db")] != "agent-db" {
				t.Fatalf("relinking kept stale rows: %+v", links)
			}

			// A decision written without a time is stamped, as SQLite does,
			// so it can be ordered against later ones.
			if err := store.AddExclusion(ResourceExclusion{ResourceA: "vm-db", ResourceB: "agent-db"}); err != nil {
				t.Fatal(err)
			}
			if _, exclusions = manualDecisionRows(t, store); len(exclusions) != 1 || exclusions[0].CreatedAt.IsZero() {
				t.Fatalf("unstamped exclusion: %+v", exclusions)
			}
		})
	}
}

// Stores written before unlink dropped the link still hold both rows for a
// pair, and canonical-ID succession can rewrite two pairs onto one in either
// order. Reads decide such a pair by its later write; a tie keeps it apart.
func TestManualPairDecisionReadsResolveStoredConflictsByRecency(t *testing.T) {
	t.Parallel()
	sqlite, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	at := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	rows := []struct {
		table      string
		a, b       string
		createdAt  time.Time
		withPrimID bool
	}{
		// Unlinked after linking: the pair stays apart.
		{"resource_links", "agent-a", "vm-a", at, true},
		{"resource_exclusions", "agent-a", "vm-a", at.Add(time.Minute), false},
		// Linked again after an unlink: the pair is linked.
		{"resource_exclusions", "agent-b", "vm-b", at, false},
		{"resource_links", "agent-b", "vm-b", at.Add(time.Minute), true},
		// Same instant: apart.
		{"resource_links", "agent-c", "vm-c", at, true},
		{"resource_exclusions", "agent-c", "vm-c", at, false},
		// Succession stored the link in reverse order.
		{"resource_links", "vm-d", "agent-d", at, true},
		{"resource_exclusions", "agent-d", "vm-d", at.Add(time.Minute), false},
		// Undecided elsewhere: untouched.
		{"resource_links", "agent-e", "vm-e", at, true},
		{"resource_exclusions", "agent-f", "vm-f", at, false},
		// Succession left an older link in the other order: the newer
		// link, and its primary, decide.
		{"resource_links", "vm-g", "agent-g", at.Add(time.Minute), true},
		{"resource_links", "agent-g", "vm-g", at, true},
	}
	for _, row := range rows {
		var err error
		if row.withPrimID {
			_, err = sqlite.db.Exec(`INSERT INTO resource_links (resource_a, resource_b, primary_id, reason, created_by, created_at) VALUES (?, ?, ?, '', '', ?)`, row.a, row.b, row.b, row.createdAt)
		} else {
			_, err = sqlite.db.Exec(`INSERT INTO resource_exclusions (resource_a, resource_b, reason, created_by, created_at) VALUES (?, ?, '', '', ?)`, row.a, row.b, row.createdAt)
		}
		if err != nil {
			t.Fatalf("seed %s %s<->%s: %v", row.table, row.a, row.b, err)
		}
	}

	links, err := sqlite.GetLinks()
	if err != nil {
		t.Fatal(err)
	}
	exclusions, err := sqlite.GetExclusions()
	if err != nil {
		t.Fatal(err)
	}
	linked := map[string]bool{}
	for _, link := range links {
		linked[exclusionKey(link.ResourceA, link.ResourceB)] = true
	}
	excluded := map[string]bool{}
	for _, exclusion := range exclusions {
		excluded[exclusionKey(exclusion.ResourceA, exclusion.ResourceB)] = true
	}
	for _, want := range []struct {
		pair             string
		linked, excluded bool
	}{
		{"a", false, true},
		{"b", true, false},
		{"c", false, true},
		{"d", false, true},
		{"e", true, false},
		{"f", false, true},
		{"g", true, false},
	} {
		key := exclusionKey("agent-"+want.pair, "vm-"+want.pair)
		if linked[key] != want.linked || excluded[key] != want.excluded {
			t.Errorf("pair %s: linked=%v excluded=%v, want %v/%v", want.pair, linked[key], excluded[key], want.linked, want.excluded)
		}
	}
	if len(links) != 3 || len(exclusions) != 4 {
		t.Fatalf("links=%+v exclusions=%+v", links, exclusions)
	}
	for _, link := range links {
		if sameManualPair(link.ResourceA, link.ResourceB, "agent-g", "vm-g") && link.PrimaryID != "agent-g" {
			t.Fatalf("older reversed link won: %+v", link)
		}
	}
}

// tornDecisionStore answers GetLinks from before an unlink and GetExclusions
// from after it, as two reads around a concurrent unlink do.
type tornDecisionStore struct {
	*MemoryStore
	staleLinks []ResourceLink
}

func (s tornDecisionStore) GetLinks() ([]ResourceLink, error) { return s.staleLinks, nil }

// A registry must not load both decisions for a pair when an unlink lands
// between its two reads: applyManualLinks does not consult exclusions, so the
// generation would stay merged.
func TestRegistryResolvesDecisionsAcrossItsTwoReads(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 10, 7, 21, 0, 0, 0, time.UTC)
	store := tornDecisionStore{
		MemoryStore: NewMemoryStore(),
		staleLinks:  []ResourceLink{{ResourceA: "vm-web", ResourceB: "agent-web", PrimaryID: "vm-web", CreatedAt: at}},
	}
	if err := store.AddExclusion(ResourceExclusion{ResourceA: "vm-web", ResourceB: "agent-web", CreatedAt: at.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry(store)
	registry.IngestResources([]Resource{
		{ID: "vm-web", Type: ResourceTypeVM, Name: "web", Status: StatusOnline, LastSeen: at, Sources: []DataSource{SourceProxmox}},
		{ID: "agent-web", Type: ResourceTypeAgent, Name: "web-agent", Status: StatusOnline, LastSeen: at, Sources: []DataSource{SourceAgent}, Agent: &AgentData{AgentID: "agent-web"}},
	})
	if got := len(registry.List()); got != 2 {
		t.Fatalf("registry folded an unlinked pair: %d resources", got)
	}
}

func TestNewSQLiteResourceStore_MigratesLegacyResourceChangesTable(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	legacyPath := filepath.Join(dataDir, "resources", resourceDBFileName)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(legacyPath), err)
	}

	db, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatalf("sql.Open(%q) failed: %v", legacyPath, err)
	}
	if _, err := db.Exec(`
		CREATE TABLE resource_changes (
			id TEXT PRIMARY KEY,
			canonical_id TEXT NOT NULL,
			timestamp DATETIME NOT NULL,
			kind TEXT NOT NULL,
			from_state TEXT,
			to_state TEXT,
			source TEXT,
			confidence TEXT NOT NULL,
			reason TEXT
		)
	`); err != nil {
		_ = db.Close()
		t.Fatalf("create legacy resource_changes table failed: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO resource_changes (
			id, canonical_id, timestamp, kind, from_state, to_state, source, confidence, reason
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, "chg-legacy", "vm:legacy", time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC), string(ChangeStateTransition), "offline", "online", "proxmox", string(ConfidenceHigh), "legacy row"); err != nil {
		_ = db.Close()
		t.Fatalf("insert legacy resource change failed: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db failed: %v", err)
	}

	store, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	var rawObservedAt sql.NullString
	if err := store.db.QueryRow(`SELECT observed_at FROM resource_changes WHERE id = ?`, "chg-legacy").Scan(&rawObservedAt); err != nil {
		t.Fatalf("query raw migrated observed_at: %v", err)
	}
	if rawObservedAt.Valid && strings.TrimSpace(rawObservedAt.String) != "" {
		t.Fatalf("legacy observed_at was physically backfilled during startup: %q", rawObservedAt.String)
	}

	results, err := store.GetRecentChanges("vm:legacy", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetRecentChanges on migrated legacy table returned error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("GetRecentChanges on migrated legacy table returned %d rows, want 1", len(results))
	}
	if results[0].ID != "chg-legacy" {
		t.Fatalf("unexpected legacy row after migration: %+v", results[0])
	}
	if results[0].SourceType != SourcePulseDiff {
		t.Fatalf("legacy source type = %q, want %q", results[0].SourceType, SourcePulseDiff)
	}
	if results[0].SourceAdapter != ChangeSourceAdapter("proxmox") {
		t.Fatalf("legacy source adapter = %q, want proxmox", results[0].SourceAdapter)
	}
	if !results[0].ObservedAt.Equal(time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("legacy observed_at = %v, want 2026-03-18T12:00:00Z", results[0].ObservedAt)
	}
	if results[0].OccurredAt != nil {
		t.Fatalf("legacy occurred_at = %v, want nil", results[0].OccurredAt)
	}

	count, err := store.CountRecentChanges("vm:legacy", time.Date(2026, 3, 18, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("CountRecentChanges on migrated legacy table returned error: %v", err)
	}
	if count != 1 {
		t.Fatalf("CountRecentChanges on migrated legacy table returned %d, want 1", count)
	}

	if err := store.RecordChange(ResourceChange{
		ID:            "chg-new",
		ResourceID:    "vm:legacy",
		ObservedAt:    time.Date(2026, 3, 18, 13, 0, 0, 0, time.UTC),
		Kind:          ChangeRestart,
		SourceType:    SourcePlatformEvent,
		SourceAdapter: AdapterProxmox,
		Confidence:    ConfidenceHigh,
		Reason:        "post-migration write",
	}); err != nil {
		t.Fatalf("RecordChange after migration failed: %v", err)
	}
	results, err = store.GetRecentChanges("vm:legacy", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetRecentChanges after migration write returned error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("GetRecentChanges after migration write returned %d rows, want 2", len(results))
	}

	columns, err := resourceChangeColumns(store.db)
	if err != nil {
		t.Fatalf("resourceChangeColumns: %v", err)
	}
	for _, want := range []string{"observed_at", "occurred_at", "source_type", "source_adapter", "actor", "related_resources", "metadata_json"} {
		if _, ok := columns[want]; !ok {
			t.Fatalf("expected migrated resource_changes column %q, got %#v", want, columns)
		}
	}

	indexes, err := resourceChangesIndexes(store.db)
	if err != nil {
		t.Fatalf("resourceChangesIndexes: %v", err)
	}
	for _, want := range []string{
		"idx_resource_changes_canonical_time",
		"idx_resource_changes_kind_time",
		"idx_resource_changes_source_type_time",
		"idx_resource_changes_source_adapter_time",
	} {
		if _, ok := indexes[want]; !ok {
			t.Fatalf("expected migrated resource_changes index %q, got %#v", want, indexes)
		}
	}
}

func TestNormalizeResourceChangeRowsSkipsAlreadyCanonicalRows(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()

	store, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	if err := store.RecordChange(ResourceChange{
		ID:            "chg-canonical",
		ResourceID:    "vm:canonical",
		ObservedAt:    time.Date(2026, 5, 21, 10, 0, 0, 0, time.UTC),
		Kind:          ChangeRestart,
		SourceType:    SourcePlatformEvent,
		SourceAdapter: AdapterProxmox,
		Confidence:    ConfidenceHigh,
		Reason:        "canonical row",
	}); err != nil {
		t.Fatalf("RecordChange failed: %v", err)
	}

	columns, err := resourceChangeColumns(store.db)
	if err != nil {
		t.Fatalf("resourceChangeColumns: %v", err)
	}
	var before int
	if err := store.db.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatalf("SELECT total_changes() before normalize: %v", err)
	}
	if err := store.normalizeResourceChangeRows(columns); err != nil {
		t.Fatalf("normalizeResourceChangeRows returned error: %v", err)
	}
	var after int
	if err := store.db.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil {
		t.Fatalf("SELECT total_changes() after normalize: %v", err)
	}
	if after != before {
		t.Fatalf("normalizeResourceChangeRows changed %d row(s), want 0", after-before)
	}
}

func TestNewSQLiteResourceStore_InitializesCanonicalResourceChangesSchema(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()

	store, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	columns, err := resourceChangeColumns(store.db)
	if err != nil {
		t.Fatalf("resourceChangeColumns: %v", err)
	}
	if _, ok := columns["timestamp"]; ok {
		t.Fatalf("fresh resource_changes schema unexpectedly contains legacy timestamp column: %#v", columns)
	}
	for _, want := range []string{"observed_at", "occurred_at", "source_type", "source_adapter", "actor", "related_resources", "metadata_json"} {
		if _, ok := columns[want]; !ok {
			t.Fatalf("expected canonical resource_changes column %q, got %#v", want, columns)
		}
	}

	change := ResourceChange{
		ID:            "chg-fresh",
		ResourceID:    "vm:fresh",
		ObservedAt:    time.Date(2026, 3, 18, 14, 0, 0, 0, time.UTC),
		Kind:          ChangeRestart,
		SourceType:    SourcePlatformEvent,
		SourceAdapter: AdapterProxmox,
		Confidence:    ConfidenceHigh,
		Reason:        "fresh schema write",
	}
	if err := store.RecordChange(change); err != nil {
		t.Fatalf("RecordChange on fresh schema failed: %v", err)
	}
	results, err := store.GetRecentChanges("vm:fresh", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetRecentChanges on fresh schema returned error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("GetRecentChanges on fresh schema returned %d rows, want 1", len(results))
	}
	if results[0].ID != change.ID {
		t.Fatalf("unexpected fresh row after write: %+v", results[0])
	}
	if !results[0].ObservedAt.Equal(change.ObservedAt) {
		t.Fatalf("fresh observed_at = %v, want %v", results[0].ObservedAt, change.ObservedAt)
	}
}

func TestNewSQLiteResourceStore_InitializesCanonicalAuditSchemas(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()

	store, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	auditTables := []struct {
		name    string
		columns []string
		indexes []string
	}{
		{
			name: "action_audits",
			columns: []string{
				"id", "action_id", "canonical_id", "request_id", "created_at", "updated_at",
				"state", "request_json", "plan_json", "approvals_json", "result_json",
			},
			indexes: []string{
				"idx_action_audits_canonical_created",
				"idx_action_audits_action_id",
				"idx_action_audits_origin_investigation_updated_v2",
				"idx_action_audits_state_updated",
			},
		},
		{
			name:    "action_lifecycle_events",
			columns: []string{"id", "action_id", "timestamp", "state", "actor", "message"},
			indexes: []string{"idx_action_lifecycle_events_action"},
		},
		{
			name: "action_dispatch_attempts",
			columns: []string{
				"attempt_id", "action_id", "state", "created_at", "updated_at",
				"lease_owner", "lease_expires_at", "dispatch_count",
			},
			indexes: []string{"idx_action_dispatch_attempts_state_updated"},
		},
		{
			name:    "action_dispatch_outbox",
			columns: []string{"attempt_id", "action_id", "available_at"},
		},
		{
			name:    "action_dispatch_receipts",
			columns: []string{"attempt_id", "action_id", "transport_request_id", "received_at"},
		},
		{
			name:    "export_audits",
			columns: []string{"id", "timestamp", "actor", "envelope_hash", "decision", "destination", "redactions_json"},
			indexes: []string{"idx_export_audits_timestamp"},
		},
	}

	for _, tt := range auditTables {
		columns, err := tableColumns(store.db, tt.name)
		if err != nil {
			t.Fatalf("tableColumns(%q): %v", tt.name, err)
		}
		for _, want := range tt.columns {
			if _, ok := columns[want]; !ok {
				t.Fatalf("expected %s column %q, got %#v", tt.name, want, columns)
			}
		}

		indexes, err := tableIndexes(store.db, tt.name)
		if err != nil {
			t.Fatalf("tableIndexes(%q): %v", tt.name, err)
		}
		for _, want := range tt.indexes {
			if _, ok := indexes[want]; !ok {
				t.Fatalf("expected %s index %q, got %#v", tt.name, want, indexes)
			}
		}
	}
}

func resourceChangeColumns(db *sql.DB) (map[string]struct{}, error) {
	return tableColumns(db, "resource_changes")
}

func tableColumns(db *sql.DB, tableName string) (map[string]struct{}, error) {
	rows, err := db.Query(`PRAGMA table_info(` + tableName + `)`)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		columns[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return columns, nil
}

func resourceChangesIndexes(db *sql.DB) (map[string]struct{}, error) {
	return tableIndexes(db, "resource_changes")
}

func tableIndexes(db *sql.DB, tableName string) (map[string]struct{}, error) {
	rows, err := db.Query(`PRAGMA index_list(` + tableName + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	indexes := make(map[string]struct{})
	for rows.Next() {
		var (
			seq    int
			name   string
			uniq   int
			origin string
			part   int
		)
		if err := rows.Scan(&seq, &name, &uniq, &origin, &part); err != nil {
			return nil, err
		}
		indexes[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return indexes, nil
}

func newTestStore(t *testing.T) *SQLiteResourceStore {
	t.Helper()
	dir := t.TempDir()
	store, err := NewSQLiteResourceStore(dir, "testorg")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func insertRawActionAuditForTest(t *testing.T, store *SQLiteResourceStore, record ActionAuditRecord) {
	t.Helper()
	requestJSON, err := json.Marshal(record.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	planJSON, err := json.Marshal(record.Plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	approvalsJSON, err := json.Marshal(record.Approvals)
	if err != nil {
		t.Fatalf("marshal approvals: %v", err)
	}
	resultJSON, err := json.Marshal(record.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	verificationOutcomeJSON, err := json.Marshal(record.VerificationOutcome)
	if err != nil {
		t.Fatalf("marshal verification outcome: %v", err)
	}
	_, err = store.db.Exec(`
		INSERT INTO action_audits (id, action_id, canonical_id, request_id, created_at, updated_at, state, request_json, plan_json, approvals_json, result_json, verification_outcome_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, record.ID, record.ID, CanonicalResourceID(record.Request.ResourceID), record.Request.RequestID, record.CreatedAt, record.UpdatedAt, string(record.State), string(requestJSON), string(planJSON), string(approvalsJSON), string(resultJSON), string(verificationOutcomeJSON))
	if err != nil {
		t.Fatalf("insert raw action audit: %v", err)
	}
}

func rawActionAuditResultJSONForTest(t *testing.T, store *SQLiteResourceStore, id string) string {
	t.Helper()
	var resultJSON string
	if err := store.db.QueryRow(`SELECT result_json FROM action_audits WHERE id = ?`, id).Scan(&resultJSON); err != nil {
		t.Fatalf("query raw action audit result_json: %v", err)
	}
	return resultJSON
}

func assertActionAuditVerificationDetailsRedactedForTest(t *testing.T, record ActionAuditRecord, rawDetails ...string) {
	t.Helper()
	verification := CanonicalActionVerification(record)
	if verification == nil {
		t.Fatalf("expected canonical verification to remain present: %+v", record)
	}
	if verification.Command != auditVerificationCommandRedacted {
		t.Fatalf("verification command was not redacted: %+v", verification)
	}
	if verification.Output != auditVerificationOutputRedacted {
		t.Fatalf("verification output was not redacted: %+v", verification)
	}
	if verification.Note != auditVerificationNoteRedacted {
		t.Fatalf("verification note was not redacted: %+v", verification)
	}
	if record.Result == nil || record.Result.Verification == nil {
		t.Fatalf("expected result verification to remain aligned: %+v", record.Result)
	}
	if record.Result.Verification.Command != verification.Command || record.Result.Verification.Output != verification.Output || record.Result.Verification.Note != verification.Note {
		t.Fatalf("result verification was not aligned with canonical verification: result=%+v canonical=%+v", record.Result.Verification, verification)
	}

	wire, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal action audit record for leak check: %v", err)
	}
	for _, rawDetail := range rawDetails {
		if strings.Contains(string(wire), rawDetail) {
			t.Fatalf("raw verification detail %q leaked through action audit read: %s", rawDetail, string(wire))
		}
	}
}

func TestRecordChange_RoundTrip(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	occurredAt := now.Add(-30 * time.Second)

	change := ResourceChange{
		ID:               "chg-1",
		ResourceID:       "vm:100",
		ObservedAt:       now,
		OccurredAt:       &occurredAt,
		Kind:             ChangeStateTransition,
		From:             "offline",
		To:               "online",
		SourceType:       SourcePlatformEvent,
		SourceAdapter:    AdapterProxmox,
		Confidence:       ConfidenceHigh,
		Actor:            "agent:ops-helper",
		RelatedResources: []string{"node:1", "storage:2"},
		Reason:           "vm started",
		Metadata: map[string]any{
			"source": "snapshot",
			"retry":  1,
		},
	}

	if err := store.RecordChange(change); err != nil {
		t.Fatalf("RecordChange: %v", err)
	}

	results, err := store.GetRecentChanges("vm:100", now.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 change, got %d", len(results))
	}
	got := results[0]
	if got.ID != change.ID {
		t.Errorf("ID: got %q, want %q", got.ID, change.ID)
	}
	if got.Kind != change.Kind {
		t.Errorf("Kind: got %q, want %q", got.Kind, change.Kind)
	}
	if got.From != change.From || got.To != change.To {
		t.Errorf("From/To: got %q/%q, want %q/%q", got.From, got.To, change.From, change.To)
	}
	if got.Confidence != change.Confidence {
		t.Errorf("Confidence: got %q, want %q", got.Confidence, change.Confidence)
	}
	if got.SourceType != change.SourceType {
		t.Errorf("SourceType: got %q, want %q", got.SourceType, change.SourceType)
	}
	if got.SourceAdapter != change.SourceAdapter {
		t.Errorf("SourceAdapter: got %q, want %q", got.SourceAdapter, change.SourceAdapter)
	}
	if got.Actor != change.Actor {
		t.Errorf("Actor: got %q, want %q", got.Actor, change.Actor)
	}
	if got.Reason != change.Reason {
		t.Errorf("Reason: got %q, want %q", got.Reason, change.Reason)
	}
	if len(got.RelatedResources) != len(change.RelatedResources) {
		t.Fatalf("RelatedResources length: got %d, want %d", len(got.RelatedResources), len(change.RelatedResources))
	}
	for i := range change.RelatedResources {
		if got.RelatedResources[i] != change.RelatedResources[i] {
			t.Fatalf("RelatedResources[%d]: got %q, want %q", i, got.RelatedResources[i], change.RelatedResources[i])
		}
	}
	if got.OccurredAt == nil || !got.OccurredAt.Equal(occurredAt) {
		t.Fatalf("OccurredAt: got %v, want %v", got.OccurredAt, occurredAt)
	}
	if got.Metadata["source"] != change.Metadata["source"] {
		t.Fatalf("Metadata source: got %v, want %v", got.Metadata["source"], change.Metadata["source"])
	}
	if fmt.Sprint(got.Metadata["retry"]) != "1" {
		t.Fatalf("Metadata retry: got %v, want 1", got.Metadata["retry"])
	}
}

func TestResourceChangeFiltersIncludeRelatedResources(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 4, 25, 21, 10, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:               "chg-related-node",
			ResourceID:       "vm:100",
			ObservedAt:       now,
			Kind:             ChangeRestart,
			SourceType:       SourcePlatformEvent,
			SourceAdapter:    AdapterProxmox,
			Confidence:       ConfidenceHigh,
			RelatedResources: []string{" node:1 "},
			Reason:           "vm restarted on node",
		},
		{
			ID:            "chg-direct-node",
			ResourceID:    "node:1",
			ObservedAt:    now.Add(-time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceMedium,
			Reason:        "node status refreshed",
		},
		{
			ID:               "chg-related-storage",
			ResourceID:       "storage:1",
			ObservedAt:       now.Add(-2 * time.Minute),
			Kind:             ChangeAnomaly,
			SourceType:       SourcePulseDiff,
			SourceAdapter:    AdapterTrueNAS,
			Confidence:       ConfidenceMedium,
			RelatedResources: []string{" node:1 "},
			Reason:           "storage issue affects node",
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	directOnly, err := store.GetRecentChangesFiltered("node:1", now.Add(-time.Hour), 10, ResourceChangeFilters{})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered direct: %v", err)
	}
	if len(directOnly) != 1 || directOnly[0].ID != "chg-direct-node" {
		t.Fatalf("direct timeline = %#v, want only chg-direct-node", directOnly)
	}

	timeline, err := store.GetRecentChangesFiltered("node:1", now.Add(-time.Hour), 10, ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered include related: %v", err)
	}
	if got := changeIDs(timeline); !sameStringSet(got, []string{"chg-related-node", "chg-direct-node", "chg-related-storage"}) {
		t.Fatalf("relationship-aware timeline IDs = %#v, want direct plus related changes", got)
	}
	if timeline[0].ID != "chg-related-node" || timeline[1].ID != "chg-direct-node" || timeline[2].ID != "chg-related-storage" {
		t.Fatalf("timeline order = %#v, want observed_at desc across direct and related changes", changeIDs(timeline))
	}

	filtered, err := store.GetRecentChangesFiltered("node:1", now.Add(-time.Hour), 10, ResourceChangeFilters{
		IncludeRelated: true,
		Kinds:          []ChangeKind{ChangeAnomaly},
	})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered related kind: %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != "chg-related-storage" {
		t.Fatalf("filtered related timeline = %#v, want chg-related-storage", filtered)
	}

	count, err := store.CountRecentChangesFiltered("node:1", now.Add(-time.Hour), ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("CountRecentChangesFiltered include related: %v", err)
	}
	if count != 3 {
		t.Fatalf("relationship-aware count = %d, want 3", count)
	}

	kindCounts, err := store.CountRecentChangesByKindFiltered("node:1", now.Add(-time.Hour), ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("CountRecentChangesByKindFiltered include related: %v", err)
	}
	if got := kindCounts[ChangeRestart]; got != 1 {
		t.Fatalf("restart count = %d, want 1", got)
	}
	if got := kindCounts[ChangeStateTransition]; got != 1 {
		t.Fatalf("state transition count = %d, want 1", got)
	}
	if got := kindCounts[ChangeAnomaly]; got != 1 {
		t.Fatalf("anomaly count = %d, want 1", got)
	}

	sourceCounts, err := store.CountRecentChangesBySourceAdapterFiltered("node:1", now.Add(-time.Hour), ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("CountRecentChangesBySourceAdapterFiltered include related: %v", err)
	}
	if got := sourceCounts[AdapterProxmox]; got != 2 {
		t.Fatalf("proxmox count = %d, want 2", got)
	}
	if got := sourceCounts[AdapterTrueNAS]; got != 1 {
		t.Fatalf("truenas count = %d, want 1", got)
	}
}

func TestMemoryStoreResourceChangeFiltersIncludeRelatedResources(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	now := time.Date(2026, 4, 25, 21, 15, 0, 0, time.UTC)
	for _, change := range []ResourceChange{
		{
			ID:               "mem-related",
			ResourceID:       "vm:100",
			ObservedAt:       now,
			Kind:             ChangeRestart,
			SourceType:       SourcePlatformEvent,
			SourceAdapter:    AdapterProxmox,
			Confidence:       ConfidenceHigh,
			RelatedResources: []string{"node:1"},
		},
		{
			ID:            "mem-direct",
			ResourceID:    "node:1",
			ObservedAt:    now.Add(-time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceMedium,
		},
	} {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	directOnly, err := store.GetRecentChangesFiltered("node:1", now.Add(-time.Hour), 10, ResourceChangeFilters{})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered direct: %v", err)
	}
	if len(directOnly) != 1 || directOnly[0].ID != "mem-direct" {
		t.Fatalf("direct memory timeline = %#v, want only mem-direct", directOnly)
	}

	timeline, err := store.GetRecentChangesFiltered("node:1", now.Add(-time.Hour), 10, ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered include related: %v", err)
	}
	if len(timeline) != 2 || timeline[0].ID != "mem-related" || timeline[1].ID != "mem-direct" {
		t.Fatalf("relationship-aware memory timeline = %#v, want newest observation first, as in the durable store", timeline)
	}

	count, err := store.CountRecentChangesFiltered("node:1", now.Add(-time.Hour), ResourceChangeFilters{IncludeRelated: true})
	if err != nil {
		t.Fatalf("CountRecentChangesFiltered include related: %v", err)
	}
	if count != 2 {
		t.Fatalf("relationship-aware memory count = %d, want 2", count)
	}
}

func changeIDs(changes []ResourceChange) []string {
	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		ids = append(ids, change.ID)
	}
	return ids
}

func TestRecordChange_IgnoresDuplicateIDs(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 30, 18, 20, 0, 0, time.UTC)

	initial := ResourceChange{
		ID:            "chg-dup-1",
		ResourceID:    "vm:dup",
		ObservedAt:    now,
		Kind:          ChangeActivity,
		SourceType:    SourcePlatformEvent,
		SourceAdapter: AdapterVMware,
		Confidence:    ConfidenceHigh,
		Reason:        "Create snapshot (success)",
	}
	if err := store.RecordChange(initial); err != nil {
		t.Fatalf("RecordChange initial: %v", err)
	}

	duplicate := initial
	duplicate.Reason = "should be ignored"
	duplicate.Metadata = map[string]any{"ignored": true}
	if err := store.RecordChange(duplicate); err != nil {
		t.Fatalf("RecordChange duplicate: %v", err)
	}

	results, err := store.GetRecentChanges("vm:dup", now.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 change after duplicate insert, got %d", len(results))
	}
	if results[0].Reason != initial.Reason {
		t.Fatalf("Reason = %q, want original %q", results[0].Reason, initial.Reason)
	}
	if len(results[0].Metadata) != 0 {
		t.Fatalf("Metadata = %#v, want original empty metadata", results[0].Metadata)
	}
}

func TestMemoryStore_RecordChangeIgnoresDuplicateIDs(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	now := time.Date(2026, 3, 30, 18, 25, 0, 0, time.UTC)

	change := ResourceChange{
		ID:            "chg-mem-dup-1",
		ResourceID:    "vm:memdup",
		ObservedAt:    now,
		Kind:          ChangeActivity,
		SourceType:    SourcePlatformEvent,
		SourceAdapter: AdapterVMware,
		Confidence:    ConfidenceHigh,
		Reason:        "Host entered maintenance evaluation",
	}
	if err := store.RecordChange(change); err != nil {
		t.Fatalf("RecordChange initial: %v", err)
	}
	change.Reason = "should be ignored"
	if err := store.RecordChange(change); err != nil {
		t.Fatalf("RecordChange duplicate: %v", err)
	}

	results, err := store.GetRecentChanges("vm:memdup", now.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 change after duplicate insert, got %d", len(results))
	}
	if results[0].Reason != "Host entered maintenance evaluation" {
		t.Fatalf("Reason = %q, want original reason", results[0].Reason)
	}
}

func TestRecordChange_PreservesTimelineMetadata(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	occurredAt := now.Add(-5 * time.Minute)

	change := ResourceChange{
		ID:               "chg-rich-1",
		ResourceID:       "vm:200",
		ObservedAt:       now,
		OccurredAt:       &occurredAt,
		Kind:             ChangeRelationship,
		SourceType:       SourcePulseDiff,
		SourceAdapter:    AdapterDocker,
		Confidence:       ConfidenceMedium,
		Actor:            "pulse:differ",
		RelatedResources: []string{"node:20", "service:api"},
		Reason:           "relationship updated",
		Metadata: map[string]any{
			"edgeType": "runs_on",
			"active":   true,
		},
	}

	if err := store.RecordChange(change); err != nil {
		t.Fatalf("RecordChange: %v", err)
	}

	results, err := store.GetRecentChanges("vm:200", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 change, got %d", len(results))
	}

	got := results[0]
	if got.Kind != change.Kind || got.SourceType != change.SourceType || got.SourceAdapter != change.SourceAdapter {
		t.Fatalf("unexpected change headers: %+v", got)
	}
	if got.OccurredAt == nil || !got.OccurredAt.Equal(occurredAt) {
		t.Fatalf("OccurredAt: got %v, want %v", got.OccurredAt, occurredAt)
	}
	if len(got.RelatedResources) != 2 || got.RelatedResources[0] != "node:20" || got.RelatedResources[1] != "service:api" {
		t.Fatalf("RelatedResources round-trip failed: %+v", got.RelatedResources)
	}
	if got.Metadata["edgeType"] != "runs_on" {
		t.Fatalf("Metadata edgeType: got %v, want %v", got.Metadata["edgeType"], "runs_on")
	}
	if got.Metadata["active"] != true {
		t.Fatalf("Metadata active: got %v, want true", got.Metadata["active"])
	}
}

func TestCountRecentChanges_RespectsFilters(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:            "chg-count-1",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-30 * time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePlatformEvent,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceHigh,
		},
		{
			ID:            "chg-count-2",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-20 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceMedium,
		},
		{
			ID:            "chg-count-3",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-10 * time.Minute),
			Kind:          ChangeRelationship,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceLow,
		},
		{
			ID:            "chg-count-4",
			ResourceID:    "vm:2",
			ObservedAt:    base.Add(-5 * time.Minute),
			Kind:          ChangeCapability,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceLow,
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	count, err := store.CountRecentChanges("vm:1", base.Add(-25*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChanges vm:1: %v", err)
	}
	if count != 2 {
		t.Fatalf("CountRecentChanges vm:1 = %d, want 2", count)
	}

	allCount, err := store.CountRecentChanges("", base.Add(-15*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChanges all: %v", err)
	}
	if allCount != 2 {
		t.Fatalf("CountRecentChanges all = %d, want 2", allCount)
	}

	filteredCount, err := store.CountRecentChangesFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		Kinds: []ChangeKind{ChangeAnomaly, ChangeRelationship},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesFiltered kinds: %v", err)
	}
	if filteredCount != 2 {
		t.Fatalf("CountRecentChangesFiltered kinds = %d, want 2", filteredCount)
	}

	sourceFilteredCount, err := store.CountRecentChangesFiltered("", base.Add(-25*time.Minute), ResourceChangeFilters{
		SourceTypes: []ChangeSourceType{SourcePulseDiff},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesFiltered source types: %v", err)
	}
	if sourceFilteredCount != 3 {
		t.Fatalf("CountRecentChangesFiltered source types = %d, want 3", sourceFilteredCount)
	}

	adapterFilteredCount, err := store.CountRecentChangesFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		SourceAdapters: []ChangeSourceAdapter{AdapterProxmox},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesFiltered source adapters: %v", err)
	}
	if adapterFilteredCount != 2 {
		t.Fatalf("CountRecentChangesFiltered source adapters = %d, want 2", adapterFilteredCount)
	}
}

func TestCountRecentChangesByKind_RespectsFilters(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:            "chg-kind-1",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-30 * time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePlatformEvent,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceHigh,
		},
		{
			ID:            "chg-kind-2",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-20 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceMedium,
		},
		{
			ID:            "chg-kind-3",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-10 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceLow,
		},
		{
			ID:            "chg-kind-4",
			ResourceID:    "vm:2",
			ObservedAt:    base.Add(-5 * time.Minute),
			Kind:          ChangeCapability,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceLow,
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	counts, err := store.CountRecentChangesByKind("vm:1", base.Add(-35*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChangesByKind vm:1: %v", err)
	}
	wantCounts := map[ChangeKind]int{
		ChangeStateTransition: 1,
		ChangeAnomaly:         2,
	}
	if !reflect.DeepEqual(counts, wantCounts) {
		t.Fatalf("CountRecentChangesByKind vm:1 = %#v, want %#v", counts, wantCounts)
	}

	filteredCounts, err := store.CountRecentChangesByKindFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		SourceTypes: []ChangeSourceType{SourcePulseDiff},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesByKindFiltered source types: %v", err)
	}
	if !reflect.DeepEqual(filteredCounts, map[ChangeKind]int{ChangeAnomaly: 2}) {
		t.Fatalf("CountRecentChangesByKindFiltered source types = %#v, want %#v", filteredCounts, map[ChangeKind]int{ChangeAnomaly: 2})
	}

	adapterCounts, err := store.CountRecentChangesByKindFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		SourceAdapters: []ChangeSourceAdapter{AdapterProxmox},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesByKindFiltered source adapters: %v", err)
	}
	if !reflect.DeepEqual(adapterCounts, map[ChangeKind]int{ChangeStateTransition: 1, ChangeAnomaly: 1}) {
		t.Fatalf("CountRecentChangesByKindFiltered source adapters = %#v, want %#v", adapterCounts, map[ChangeKind]int{ChangeStateTransition: 1, ChangeAnomaly: 1})
	}
}

func TestStorePersistsCanonicalIncidentTimelineKinds(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:         "incident-kind-1",
			ResourceID: "vm:incident",
			ObservedAt: base.Add(-3 * time.Minute),
			Kind:       ChangeAlertFired,
			SourceType: SourceHeuristic,
			Confidence: ConfidenceHigh,
		},
		{
			ID:         "incident-kind-2",
			ResourceID: "vm:incident",
			ObservedAt: base.Add(-2 * time.Minute),
			Kind:       ChangeCommandExecuted,
			SourceType: SourceAgentAction,
			Confidence: ConfidenceHigh,
		},
		{
			ID:         "incident-kind-3",
			ResourceID: "vm:incident",
			ObservedAt: base.Add(-time.Minute),
			Kind:       ChangeRunbookExecuted,
			SourceType: SourceAgentAction,
			Confidence: ConfidenceHigh,
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	results, err := store.GetRecentChangesFiltered("vm:incident", base.Add(-10*time.Minute), 10, ResourceChangeFilters{
		Kinds: []ChangeKind{ChangeAlertFired, ChangeCommandExecuted, ChangeRunbookExecuted},
	})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 incident timeline changes, got %d", len(results))
	}

	counts, err := store.CountRecentChangesByKind("vm:incident", base.Add(-10*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChangesByKind: %v", err)
	}
	for _, kind := range []ChangeKind{ChangeAlertFired, ChangeCommandExecuted, ChangeRunbookExecuted} {
		if counts[kind] != 1 {
			t.Fatalf("CountRecentChangesByKind[%q] = %d, want 1", kind, counts[kind])
		}
	}

	if got := results[0].Kind; got != ChangeRunbookExecuted {
		t.Fatalf("latest kind = %q, want %q", got, ChangeRunbookExecuted)
	}
}

func TestCountRecentChangesBySourceType_RespectsFilters(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:            "chg-source-1",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-30 * time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePlatformEvent,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceHigh,
		},
		{
			ID:            "chg-source-2",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-20 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceMedium,
		},
		{
			ID:            "chg-source-3",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-10 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceLow,
		},
		{
			ID:            "chg-source-4",
			ResourceID:    "vm:2",
			ObservedAt:    base.Add(-5 * time.Minute),
			Kind:          ChangeCapability,
			SourceType:    SourceAgentAction,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceLow,
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	counts, err := store.CountRecentChangesBySourceType("vm:1", base.Add(-35*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChangesBySourceType vm:1: %v", err)
	}
	wantCounts := map[ChangeSourceType]int{
		SourcePlatformEvent: 1,
		SourcePulseDiff:     2,
	}
	if !reflect.DeepEqual(counts, wantCounts) {
		t.Fatalf("CountRecentChangesBySourceType vm:1 = %#v, want %#v", counts, wantCounts)
	}

	filteredCounts, err := store.CountRecentChangesBySourceTypeFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		SourceAdapters: []ChangeSourceAdapter{AdapterProxmox},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesBySourceTypeFiltered source adapters: %v", err)
	}
	if !reflect.DeepEqual(filteredCounts, map[ChangeSourceType]int{SourcePlatformEvent: 1, SourcePulseDiff: 1}) {
		t.Fatalf("CountRecentChangesBySourceTypeFiltered source adapters = %#v, want %#v", filteredCounts, map[ChangeSourceType]int{SourcePlatformEvent: 1, SourcePulseDiff: 1})
	}

	adapterCounts, err := store.CountRecentChangesBySourceAdapter("vm:1", base.Add(-35*time.Minute))
	if err != nil {
		t.Fatalf("CountRecentChangesBySourceAdapter vm:1: %v", err)
	}
	wantAdapterCounts := map[ChangeSourceAdapter]int{
		AdapterDocker:  1,
		AdapterProxmox: 2,
	}
	if !reflect.DeepEqual(adapterCounts, wantAdapterCounts) {
		t.Fatalf("CountRecentChangesBySourceAdapter vm:1 = %#v, want %#v", adapterCounts, wantAdapterCounts)
	}

	filteredAdapterCounts, err := store.CountRecentChangesBySourceAdapterFiltered("vm:1", base.Add(-35*time.Minute), ResourceChangeFilters{
		SourceTypes: []ChangeSourceType{SourcePulseDiff},
	})
	if err != nil {
		t.Fatalf("CountRecentChangesBySourceAdapterFiltered source types: %v", err)
	}
	if !reflect.DeepEqual(filteredAdapterCounts, map[ChangeSourceAdapter]int{AdapterDocker: 1, AdapterProxmox: 1}) {
		t.Fatalf("CountRecentChangesBySourceAdapterFiltered source types = %#v, want %#v", filteredAdapterCounts, map[ChangeSourceAdapter]int{AdapterDocker: 1, AdapterProxmox: 1})
	}
}

func TestGetRecentChanges_RespectsFilters(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{
			ID:            "chg-1",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-30 * time.Minute),
			Kind:          ChangeStateTransition,
			SourceType:    SourcePlatformEvent,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceHigh,
		},
		{
			ID:            "chg-2",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-20 * time.Minute),
			Kind:          ChangeAnomaly,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceMedium,
		},
		{
			ID:            "chg-3",
			ResourceID:    "vm:1",
			ObservedAt:    base.Add(-10 * time.Minute),
			Kind:          ChangeRelationship,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceLow,
		},
	}
	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	results, err := store.GetRecentChangesFiltered("vm:1", base.Add(-35*time.Minute), 10, ResourceChangeFilters{
		Kinds: []ChangeKind{ChangeRelationship},
	})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered kinds: %v", err)
	}
	if len(results) != 1 || results[0].ID != "chg-3" {
		t.Fatalf("GetRecentChangesFiltered kinds = %#v, want chg-3", results)
	}

	sourceResults, err := store.GetRecentChangesFiltered("vm:1", base.Add(-25*time.Minute), 10, ResourceChangeFilters{
		SourceTypes: []ChangeSourceType{SourcePulseDiff},
	})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered source types: %v", err)
	}
	if len(sourceResults) != 2 || sourceResults[0].ID != "chg-3" || sourceResults[1].ID != "chg-2" {
		t.Fatalf("GetRecentChangesFiltered source types = %#v, want chg-3 then chg-2", sourceResults)
	}

	adapterResults, err := store.GetRecentChangesFiltered("vm:1", base.Add(-35*time.Minute), 10, ResourceChangeFilters{
		SourceAdapters: []ChangeSourceAdapter{AdapterProxmox},
	})
	if err != nil {
		t.Fatalf("GetRecentChangesFiltered source adapters: %v", err)
	}
	if len(adapterResults) != 2 || adapterResults[0].ID != "chg-3" || adapterResults[1].ID != "chg-1" {
		t.Fatalf("GetRecentChangesFiltered source adapters = %#v, want chg-3 then chg-1", adapterResults)
	}
}

func TestActionAuditRecord_RoundTrip(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 13, 0, 0, 0, time.UTC)
	expires := now.Add(15 * time.Minute)
	approvedAt := now.Add(2 * time.Minute)
	result := &ExecutionResult{
		Success: true,
		Output:  "completed token=result-output-secret",
		Verification: &ActionVerificationResult{
			Ran:     true,
			Command: "systemctl is-active 'nginx' token=verify-command-secret",
			Output:  "active token=verify-output-secret",
			Success: true,
			RanAt:   now.Add(4 * time.Minute),
			Note:    "verified via password=verify-note-secret",
		},
	}

	record := ActionAuditRecord{
		ID:        "action-1",
		CreatedAt: now,
		UpdatedAt: now.Add(5 * time.Minute),
		State:     ActionStateCompleted,
		Request: ActionRequest{
			RequestID:      "req-1",
			ResourceID:     "vm:300",
			CapabilityName: "restart",
			Params: map[string]any{
				"force": true,
			},
			Reason:      "restart for maintenance",
			RequestedBy: "agent:oncall-helper",
		},
		Plan: ActionPlan{
			ActionID:             "action-1",
			RequestID:            "req-1",
			Allowed:              true,
			RequiresApproval:     true,
			ApprovalPolicy:       ApprovalAdmin,
			PredictedBlastRadius: []string{"node:1", "storage:1"},
			RollbackAvailable:    true,
			Message:              "allowed",
			PlannedAt:            now,
			ExpiresAt:            expires,
			ResourceVersion:      "rv-1",
			PolicyVersion:        "pv-1",
			PlanHash:             "plan-hash-1",
		},
		Approvals: []ActionApprovalRecord{
			{
				Actor:     "admin@example.com",
				Method:    MethodUI,
				Timestamp: approvedAt,
				Outcome:   OutcomeApproved,
				Reason:    "approved for maintenance window",
			},
		},
		Result: result,
	}

	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	results, err := store.GetActionAudits("vm:300", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 action audit, got %d", len(results))
	}

	got := results[0]
	if got.ID != record.ID || got.State != record.State {
		t.Fatalf("unexpected audit headers: %+v", got)
	}
	if got.Request.RequestID != record.Request.RequestID || got.Request.RequestedBy != record.Request.RequestedBy {
		t.Fatalf("request round-trip failed: %+v", got.Request)
	}
	if got.Plan.ResourceVersion != record.Plan.ResourceVersion || got.Plan.PolicyVersion != record.Plan.PolicyVersion || got.Plan.PlanHash != record.Plan.PlanHash {
		t.Fatalf("plan round-trip failed: %+v", got.Plan)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Actor != record.Approvals[0].Actor || got.Approvals[0].Outcome != record.Approvals[0].Outcome {
		t.Fatalf("approvals round-trip failed: %+v", got.Approvals)
	}
	if got.Result == nil || !got.Result.Success {
		t.Fatalf("result round-trip failed: %+v", got.Result)
	}
	if strings.Contains(got.Result.Output, "result-output-secret") || !strings.Contains(got.Result.Output, "completed") {
		t.Fatalf("result output redaction failed: %+v", got.Result)
	}
	verification := CanonicalActionVerification(got)
	if verification == nil || !verification.Ran {
		t.Fatalf("canonical verification round-trip failed: %+v", verification)
	}
	if verification.Command != auditVerificationCommandRedacted {
		t.Fatalf("canonical verification command redaction failed: %+v", verification)
	}
	if verification.Output != auditVerificationOutputRedacted {
		t.Fatalf("canonical verification output redaction failed: %+v", verification)
	}
	if verification.Note != auditVerificationNoteRedacted {
		t.Fatalf("canonical verification note redaction failed: %+v", verification)
	}
	if got.Verification == nil || got.Verification.Command != verification.Command {
		t.Fatalf("top-level verification was not restored from sqlite row: top-level=%+v canonical=%+v", got.Verification, verification)
	}
	if got.Result.Verification == nil || got.Result.Verification.Command != verification.Command {
		t.Fatalf("result verification did not stay aligned with canonical verification: result=%+v canonical=%+v", got.Result.Verification, verification)
	}
	if got.Result.Verification.Note != verification.Note {
		t.Fatalf("result verification note did not stay aligned with canonical verification: result=%+v canonical=%+v", got.Result.Verification, verification)
	}
}

func TestActionAuditRecord_RoundTripLegacyResultVerificationRedactsSQLiteReads(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 14, 0, 0, 0, time.UTC)
	rawCommand := "systemctl is-active nginx --token legacy-command-secret"
	rawOutput := "active legacy-output-secret"
	rawNote := "legacy note password=legacy-note-secret"

	insertRawActionAuditForTest(t, store, ActionAuditRecord{
		ID:        "action-legacy-verification",
		CreatedAt: now,
		UpdatedAt: now.Add(time.Minute),
		State:     ActionStateCompleted,
		Request: ActionRequest{
			RequestID:      "req-legacy-verification",
			ResourceID:     "vm:legacy-verification",
			CapabilityName: "restart",
			RequestedBy:    "agent:test",
			Actor:          ActionActor{SubjectID: "agent:test", Kind: ActionActorService, CredentialID: "service:test", OrgID: "default"},
		},
		Plan: ActionPlan{
			ActionID:  "action-legacy-verification",
			RequestID: "req-legacy-verification",
			Allowed:   true,
		},
		Result: &ExecutionResult{
			Success: true,
			Verification: &ActionVerificationResult{
				Ran:     true,
				Success: true,
				Command: rawCommand,
				Output:  rawOutput,
				RanAt:   now.Add(30 * time.Second),
				Note:    rawNote,
			},
		},
	})

	got, ok, err := store.GetActionAudit("action-legacy-verification")
	if err != nil {
		t.Fatalf("GetActionAudit: %v", err)
	}
	if !ok {
		t.Fatal("expected raw legacy action audit row")
	}
	if got.Verification == nil || !got.Verification.Ran || !got.Verification.Success || !got.Verification.RanAt.Equal(now.Add(30*time.Second)) {
		t.Fatalf("legacy verification semantics were not preserved: %+v", got.Verification)
	}
	assertActionAuditVerificationDetailsRedactedForTest(t, got, rawCommand, rawOutput, rawNote)

	results, err := store.GetActionAudits("vm:legacy-verification", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 raw legacy action audit row, got %d", len(results))
	}
	assertActionAuditVerificationDetailsRedactedForTest(t, results[0], rawCommand, rawOutput, rawNote)
}

func TestActionAuditRecord_LegacyResultVerificationMigrationRedactsSQLiteAtRest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 3, 18, 15, 0, 0, 0, time.UTC)
	rawCommand := "systemctl is-active nginx --token legacy-command-at-rest"
	rawOutput := "active legacy-output-at-rest"
	rawNote := "legacy note password=legacy-note-at-rest"

	store, err := NewSQLiteResourceStore(dir, "testorg")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	insertRawActionAuditForTest(t, store, ActionAuditRecord{
		ID:        "action-legacy-at-rest",
		CreatedAt: now,
		UpdatedAt: now.Add(time.Minute),
		State:     ActionStateCompleted,
		Request: ActionRequest{
			RequestID:      "req-legacy-at-rest",
			ResourceID:     "vm:legacy-at-rest",
			CapabilityName: "restart",
			RequestedBy:    "agent:test",
		},
		Plan: ActionPlan{
			ActionID:  "action-legacy-at-rest",
			RequestID: "req-legacy-at-rest",
			Allowed:   true,
		},
		Result: &ExecutionResult{
			Success: true,
			Verification: &ActionVerificationResult{
				Ran:     true,
				Success: true,
				Command: rawCommand,
				Output:  rawOutput,
				RanAt:   now.Add(30 * time.Second),
				Note:    rawNote,
			},
		},
	})
	before := rawActionAuditResultJSONForTest(t, store, "action-legacy-at-rest")
	for _, rawDetail := range []string{rawCommand, rawOutput, rawNote} {
		if !strings.Contains(before, rawDetail) {
			t.Fatalf("raw setup did not persist %q before migration: %s", rawDetail, before)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store before migration reopen: %v", err)
	}

	store, err = NewSQLiteResourceStore(dir, "testorg")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore after raw legacy insert: %v", err)
	}
	defer store.Close()

	after := rawActionAuditResultJSONForTest(t, store, "action-legacy-at-rest")
	for _, rawDetail := range []string{rawCommand, rawOutput, rawNote} {
		if strings.Contains(after, rawDetail) {
			t.Fatalf("raw verification detail %q survived SQLite migration: %s", rawDetail, after)
		}
	}
	for _, marker := range []string{auditVerificationCommandRedacted, auditVerificationOutputRedacted, auditVerificationNoteRedacted} {
		if !strings.Contains(after, marker) {
			t.Fatalf("expected migration marker %q in result_json, got %s", marker, after)
		}
	}
}

func TestActionAuditRecord_RoundTripMalformedUnrunVerificationScrubsSQLiteRead(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 14, 30, 0, 0, time.UTC)

	insertRawActionAuditForTest(t, store, ActionAuditRecord{
		ID:        "action-malformed-unrun-verification",
		CreatedAt: now,
		UpdatedAt: now.Add(time.Minute),
		State:     ActionStateCompleted,
		Request: ActionRequest{
			RequestID:      "req-malformed-unrun-verification",
			ResourceID:     "vm:malformed-unrun-verification",
			CapabilityName: "restart",
		},
		Plan: ActionPlan{
			ActionID:  "action-malformed-unrun-verification",
			RequestID: "req-malformed-unrun-verification",
			Allowed:   true,
		},
		Result: &ExecutionResult{
			Success: true,
			Verification: &ActionVerificationResult{
				Ran:     false,
				Success: true,
				Command: "should not leak",
				Output:  "sensitive output",
				Note:    "sensitive note",
				RanAt:   now.Add(30 * time.Second),
			},
		},
	})

	results, err := store.GetActionAudits("vm:malformed-unrun-verification", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 raw malformed action audit row, got %d", len(results))
	}
	got := results[0]
	if got.Verification == nil || got.Verification.Ran {
		t.Fatalf("expected sanitized ran=false verification, got %+v", got.Verification)
	}
	if got.Verification.Command != "" || got.Verification.Output != "" || got.Verification.Note != "" || !got.Verification.RanAt.IsZero() || got.Verification.Success {
		t.Fatalf("top-level ran=false verification leaked details: %+v", got.Verification)
	}
	if got.Result == nil || got.Result.Verification == nil {
		t.Fatalf("expected result verification to remain present and aligned: %+v", got.Result)
	}
	if got.Result.Verification.Command != "" || got.Result.Verification.Output != "" || got.Result.Verification.Note != "" || !got.Result.Verification.RanAt.IsZero() || got.Result.Verification.Success {
		t.Fatalf("result ran=false verification leaked details: %+v", got.Result.Verification)
	}
}

func TestMemoryStore_RecordActionAudit_IsInsertOnly(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	now := time.Date(2026, 3, 18, 13, 30, 0, 0, time.UTC)

	first := ActionAuditRecord{
		ID:        "action-2",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStatePlanned,
		Request: ActionRequest{
			RequestID:      "req-2",
			ResourceID:     "vm:301",
			CapabilityName: "restart",
			RequestedBy:    "agent:test",
		},
	}
	second := first
	second.UpdatedAt = now.Add(2 * time.Minute)
	second.State = ActionStateCompleted
	second.Result = &ExecutionResult{Success: true, Output: "done"}

	if err := store.RecordActionAudit(first); err != nil {
		t.Fatalf("RecordActionAudit(first): %v", err)
	}
	if err := store.RecordActionAudit(second); !errors.Is(err, ErrActionAuditAlreadyExists) {
		t.Fatalf("RecordActionAudit(second) error = %v, want ErrActionAuditAlreadyExists", err)
	}

	results, err := store.GetActionAudits("vm:301", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 action audit after upsert, got %d", len(results))
	}
	if results[0].State != ActionStatePlanned {
		t.Fatalf("insert-only audit state = %q, want planned", results[0].State)
	}
	if results[0].Result != nil {
		t.Fatalf("duplicate insert rewrote result: %+v", results[0].Result)
	}
}

func TestActionAudit_GetActionAuditByID(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 5, 4, 13, 0, 0, 0, time.UTC)
	record := ActionAuditRecord{
		ID:        "act_lookup",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStatePending,
		Request: ActionRequest{
			RequestID:      "req-lookup",
			ResourceID:     "vm:302",
			CapabilityName: "restart",
			Reason:         "lookup proof",
			RequestedBy:    "agent:test",
		},
		Plan: ActionPlan{
			ActionID:            "act_lookup",
			RequestID:           "req-lookup",
			ExpiresAt:           now.Add(5 * time.Minute),
			ResourceVersion:     "resource:sha256:test",
			PolicyVersion:       "policy:sha256:test",
			PlanHash:            "sha256:test",
			ApprovalPolicy:      ApprovalAdmin,
			ApprovalRequirement: ApprovalRequirementForFloor(ApprovalAdmin),
		},
	}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	got, ok, err := store.GetActionAudit("act_lookup")
	if err != nil {
		t.Fatalf("GetActionAudit: %v", err)
	}
	if !ok || got.ID != "act_lookup" || got.Request.ResourceID != "vm:302" {
		t.Fatalf("GetActionAudit = %#v, %v", got, ok)
	}
	_, ok, err = store.GetActionAudit("missing")
	if err != nil {
		t.Fatalf("GetActionAudit missing: %v", err)
	}
	if ok {
		t.Fatal("missing action unexpectedly found")
	}
}

func TestRecordActionDecision_UpdatesAuditAndAppendsLifecycle(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 5, 4, 13, 30, 0, 0, time.UTC)
	record := ActionAuditRecord{
		ID:        "act_decision",
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
		State:     ActionStatePending,
		Request: ActionRequest{
			RequestID:      "req-decision",
			ResourceID:     "vm:303",
			CapabilityName: "restart",
			Reason:         "decision proof",
			RequestedBy:    "agent:test",
			Actor:          ActionActor{SubjectID: "agent:test", Kind: ActionActorService, CredentialID: "service:test", OrgID: "default"},
		},
		Plan: ActionPlan{
			ActionID:            "act_decision",
			RequestID:           "req-decision",
			ExpiresAt:           now.Add(5 * time.Minute),
			ResourceVersion:     "resource:sha256:test",
			PolicyVersion:       "policy:sha256:test",
			PlanHash:            "sha256:test",
			ApprovalPolicy:      ApprovalAdmin,
			ApprovalRequirement: ApprovalRequirementForFloor(ApprovalAdmin),
		},
	}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}
	approvalFor := func(subject string, outcome ApprovalOutcome, reason string, at time.Time) ActionApprovalRecord {
		actor := ActionActor{SubjectID: subject, Kind: ActionActorUser, CredentialID: "session:" + subject, OrgID: "default"}
		evidence := ApprovalEvidence{Version: 1, Method: MethodSession, Actor: actor, OrgID: "default", ActionID: record.ID, PlanHash: record.Plan.PlanHash, Outcome: outcome, IssuedAt: at}
		return ActionApprovalRecord{Actor: subject, ActorBinding: actor, Method: MethodSession, Timestamp: at, Outcome: outcome, Reason: reason, Evidence: &evidence}
	}
	updated, event, err := ApplyActionDecision(record, approvalFor("operator@example.com", OutcomeApproved, "approved for proof", now), now)
	if err != nil {
		t.Fatalf("ApplyActionDecision: %v", err)
	}
	if err := store.RecordActionDecision(updated, event); err != nil {
		t.Fatalf("RecordActionDecision: %v", err)
	}

	got, ok, err := store.GetActionAudit("act_decision")
	if err != nil {
		t.Fatalf("GetActionAudit: %v", err)
	}
	if !ok || got.State != ActionStateApproved || len(got.Approvals) != 1 {
		t.Fatalf("decision audit = %#v, %v", got, ok)
	}
	events, err := store.GetActionLifecycleEvents("act_decision", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionLifecycleEvents: %v", err)
	}
	if len(events) != 2 || events[0].State != ActionStateApproved || events[0].Actor != "operator@example.com" ||
		events[0].Kind != ActionLifecycleEventDecision || events[1].Kind != ActionLifecycleEventTransition {
		t.Fatalf("decision events = %#v", events)
	}

	staleUpdate, staleEvent, err := ApplyActionDecision(record, approvalFor("second-operator@example.com", OutcomeRejected, "late rejection", now.Add(time.Second)), now.Add(time.Second))
	if err != nil {
		t.Fatalf("ApplyActionDecision stale: %v", err)
	}
	if err := store.RecordActionDecision(staleUpdate, staleEvent); !errors.Is(err, ErrActionDecisionRevisionConflict) {
		t.Fatalf("stale RecordActionDecision error = %v, want %v", err, ErrActionDecisionRevisionConflict)
	}
}

func TestRecordActionExecutionStartAndResult_UpdatesAuditAndAppendsLifecycle(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 5, 4, 14, 30, 0, 0, time.UTC)
	record := ActionAuditRecord{
		ID:        "act_execution",
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-30 * time.Second),
		State:     ActionStateApproved,
		Request: ActionRequest{
			RequestID:      "req-execution",
			ResourceID:     "vm:304",
			CapabilityName: "restart",
			Reason:         "execution proof",
			RequestedBy:    "agent:test",
		},
		Plan: ActionPlan{
			ActionID:         "act_execution",
			RequestID:        "req-execution",
			Allowed:          true,
			RequiresApproval: true,
			ApprovalPolicy:   ApprovalAdmin,
			PlannedAt:        now.Add(-time.Minute),
			ExpiresAt:        now.Add(5 * time.Minute),
			ResourceVersion:  "resource:sha256:test",
			PolicyVersion:    "policy:sha256:test",
			PlanHash:         "sha256:test",
		},
		Approvals: []ActionApprovalRecord{
			{
				Actor:     "operator@example.com",
				Method:    MethodAPI,
				Timestamp: now.Add(-30 * time.Second),
				Outcome:   OutcomeApproved,
				Reason:    "approved for proof",
			},
		},
	}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	started, startEvent, err := BeginActionExecution(record, "operator@example.com", now)
	if err != nil {
		t.Fatalf("BeginActionExecution: %v", err)
	}
	if err := store.RecordActionExecutionStart(started, startEvent); err != nil {
		t.Fatalf("RecordActionExecutionStart: %v", err)
	}
	got, ok, err := store.GetActionAudit("act_execution")
	if err != nil {
		t.Fatalf("GetActionAudit after start: %v", err)
	}
	if !ok || got.State != ActionStateExecuting || got.Result != nil {
		t.Fatalf("started audit = %#v, %v", got, ok)
	}
	if err := store.RecordActionExecutionStart(started, startEvent); !errors.Is(err, ErrActionAlreadyExecuting) {
		t.Fatalf("stale RecordActionExecutionStart error = %v, want %v", err, ErrActionAlreadyExecuting)
	}

	completed, doneEvent, err := CompleteActionExecution(started, &ExecutionResult{Success: true, Output: "done"}, "operator@example.com", now.Add(time.Second))
	if err != nil {
		t.Fatalf("CompleteActionExecution: %v", err)
	}
	if err := store.RecordActionExecutionResult(completed, doneEvent); err != nil {
		t.Fatalf("RecordActionExecutionResult: %v", err)
	}
	got, ok, err = store.GetActionAudit("act_execution")
	if err != nil {
		t.Fatalf("GetActionAudit after result: %v", err)
	}
	if !ok || got.State != ActionStateCompleted || got.Result == nil || got.Result.Output != "done" {
		t.Fatalf("completed audit = %#v, %v", got, ok)
	}
	if err := store.RecordActionExecutionResult(completed, doneEvent); !errors.Is(err, ErrActionExecutionFinal) {
		t.Fatalf("stale RecordActionExecutionResult error = %v, want %v", err, ErrActionExecutionFinal)
	}

	events, err := store.GetActionLifecycleEvents("act_execution", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionLifecycleEvents: %v", err)
	}
	seen := map[ActionState]bool{}
	for _, event := range events {
		seen[event.State] = true
	}
	if len(events) != 2 || !seen[ActionStateExecuting] || !seen[ActionStateCompleted] {
		t.Fatalf("execution events = %#v", events)
	}
}

func TestRecordActionExecutionStartRejectsDryRunOnlyPlan(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 5, 4, 15, 0, 0, 0, time.UTC)
	record := ActionAuditRecord{
		ID:        "act_dry_run_only",
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
		State:     ActionStatePlanned,
		Request: ActionRequest{
			RequestID:      "req-dry-run",
			ResourceID:     "vm:404",
			CapabilityName: "restart",
			Reason:         "dry-run validation",
			RequestedBy:    "agent:test",
		},
		Plan: ActionPlan{
			ActionID:        "act_dry_run_only",
			RequestID:       "req-dry-run",
			Allowed:         true,
			ApprovalPolicy:  ApprovalDryRun,
			PlannedAt:       now.Add(-time.Minute),
			ExpiresAt:       now.Add(5 * time.Minute),
			ResourceVersion: "resource:sha256:test",
			PolicyVersion:   "policy:sha256:test",
			PlanHash:        "sha256:test",
		},
	}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	forcedExecuting := record
	forcedExecuting.State = ActionStateExecuting
	forcedExecuting.UpdatedAt = now
	err := store.RecordActionExecutionStart(forcedExecuting, ActionLifecycleEvent{
		ActionID:  record.ID,
		Timestamp: now,
		State:     ActionStateExecuting,
		Actor:     "agent:test",
		Message:   "should not execute",
	})
	if !errors.Is(err, ErrActionDryRunOnly) {
		t.Fatalf("RecordActionExecutionStart error = %v, want %v", err, ErrActionDryRunOnly)
	}

	got, ok, err := store.GetActionAudit(record.ID)
	if err != nil {
		t.Fatalf("GetActionAudit: %v", err)
	}
	if !ok || got.State != ActionStatePlanned || got.Result != nil {
		t.Fatalf("dry-run-only audit changed = %#v, ok=%v", got, ok)
	}
	events, err := store.GetActionLifecycleEvents(record.ID, time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionLifecycleEvents: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("dry-run-only execution should not append events: %#v", events)
	}
}

func TestRecordActionAudit_NormalizesGovernedPlan(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 4, 25, 22, 40, 0, 0, time.UTC)
	record := ActionAuditRecord{
		ID:        "action-governed-1",
		CreatedAt: now,
		UpdatedAt: now,
		State:     ActionStateExecuting,
		Request: ActionRequest{
			ResourceID:     " vm:500 ",
			CapabilityName: "pulse_control",
			Reason:         "restart vm",
			RequestedBy:    "pulse_assistant",
		},
	}

	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}
	results, err := store.GetActionAudits("vm:500", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 normalized action audit, got %d", len(results))
	}
	got := results[0]
	if got.Request.RequestID != "action-governed-1" || got.Plan.ActionID != "action-governed-1" || got.Plan.RequestID != "action-governed-1" {
		t.Fatalf("normalized action identity = %#v", got)
	}
	if got.Request.ResourceID != "vm:500" {
		t.Fatalf("normalized resource id = %q, want vm:500", got.Request.ResourceID)
	}
	if got.Plan.ApprovalPolicy != ApprovalNone {
		t.Fatalf("approval policy = %q, want %q", got.Plan.ApprovalPolicy, ApprovalNone)
	}
	if got.Plan.Preflight == nil || got.Plan.Preflight.Target != "vm:500" || got.Plan.Preflight.DryRunAvailable {
		t.Fatalf("normalized preflight = %#v", got.Plan.Preflight)
	}
}

func TestSQLiteStore_GetActionAudits_AllWhenResourceIDBlank(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 13, 45, 0, 0, time.UTC)

	records := []ActionAuditRecord{
		{
			ID:        "action-3",
			CreatedAt: now.Add(-2 * time.Minute),
			UpdatedAt: now.Add(-2 * time.Minute),
			State:     ActionStatePlanned,
			Request: ActionRequest{
				RequestID:      "req-3",
				ResourceID:     "vm:400",
				CapabilityName: "restart",
				RequestedBy:    "agent:test",
			},
		},
		{
			ID:        "action-4",
			CreatedAt: now.Add(-time.Minute),
			UpdatedAt: now.Add(-time.Minute),
			State:     ActionStateCompleted,
			Request: ActionRequest{
				RequestID:      "req-4",
				ResourceID:     "vm:401",
				CapabilityName: "restart",
				RequestedBy:    "agent:test",
			},
		},
	}

	for _, record := range records {
		if err := store.RecordActionAudit(record); err != nil {
			t.Fatalf("RecordActionAudit(%s): %v", record.ID, err)
		}
	}

	results, err := store.GetActionAudits("", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 action audits without resource filter, got %d", len(results))
	}
	if results[0].ID != "action-4" || results[1].ID != "action-3" {
		t.Fatalf("unexpected action audit order: %+v", results)
	}
}

func TestSQLiteStore_GetRecentChanges_AllWhenResourceIDBlank(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 13, 50, 0, 0, time.UTC)

	changes := []ResourceChange{
		{
			ID:            "change-1",
			ResourceID:    "vm:500",
			ObservedAt:    now.Add(-2 * time.Minute),
			Kind:          ChangeRestart,
			SourceType:    SourcePlatformEvent,
			SourceAdapter: AdapterDocker,
			Confidence:    ConfidenceHigh,
			Reason:        "restart detected",
		},
		{
			ID:            "change-2",
			ResourceID:    "vm:501",
			ObservedAt:    now.Add(-time.Minute),
			Kind:          ChangeConfigUpdate,
			SourceType:    SourcePulseDiff,
			SourceAdapter: AdapterProxmox,
			Confidence:    ConfidenceMedium,
			Reason:        "configuration drift",
		},
	}

	for _, change := range changes {
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	results, err := store.GetRecentChanges("", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 recent changes without resource filter, got %d", len(results))
	}
	if results[0].ID != "change-2" || results[1].ID != "change-1" {
		t.Fatalf("unexpected recent change order: %+v", results)
	}
	if results[0].ResourceID != "vm:501" || results[1].ResourceID != "vm:500" {
		t.Fatalf("expected canonical resource IDs to round-trip, got %+v", results)
	}
}

func TestActionLifecycleEvent_RoundTrip(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 14, 0, 0, 0, time.UTC)

	events := []ActionLifecycleEvent{
		{
			ActionID:  "action-2",
			Timestamp: now,
			State:     ActionStatePlanned,
			Actor:     "system",
			Message:   "planned",
		},
		{
			ActionID:  "action-2",
			Timestamp: now.Add(1 * time.Minute),
			State:     ActionStateApproved,
			Actor:     "admin@example.com",
			Message:   "approved",
		},
	}

	for _, event := range events {
		if err := store.RecordActionLifecycleEvent(event); err != nil {
			t.Fatalf("RecordActionLifecycleEvent: %v", err)
		}
	}

	results, err := store.GetActionLifecycleEvents("action-2", now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetActionLifecycleEvents: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 lifecycle events, got %d", len(results))
	}
	if results[0].State != ActionStateApproved || results[1].State != ActionStatePlanned {
		t.Fatalf("unexpected lifecycle ordering: %+v", results)
	}
}

func TestExportAuditRecord_RoundTrip(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Date(2026, 3, 18, 15, 0, 0, 0, time.UTC)

	record := ExportAuditRecord{
		ID:           "export-1",
		Timestamp:    now,
		Actor:        "agent:context-router",
		EnvelopeHash: "sha256:deadbeef",
		Decision:     ExportRedacted,
		Destination:  "local-llama",
		Redactions:   []string{"metadata.hostname", "identity.ipAddresses"},
	}

	if err := store.RecordExportAudit(record); err != nil {
		t.Fatalf("RecordExportAudit: %v", err)
	}

	results, err := store.GetExportAudits(now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetExportAudits: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 export audit, got %d", len(results))
	}

	got := results[0]
	if got.ID != record.ID || got.Decision != record.Decision || got.Destination != record.Destination {
		t.Fatalf("unexpected export audit round-trip: %+v", got)
	}
	if len(got.Redactions) != len(record.Redactions) || got.Redactions[0] != record.Redactions[0] || got.Redactions[1] != record.Redactions[1] {
		t.Fatalf("redactions round-trip failed: %+v", got.Redactions)
	}
}

func TestGetRecentChanges_RespectsTimeFilter(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Now().UTC().Truncate(time.Second)

	old := ResourceChange{ID: "chg-old", ResourceID: "vm:1", ObservedAt: base.Add(-2 * time.Hour), Kind: ChangeStateTransition, SourceType: "proxmox", Confidence: ConfidenceHigh}
	recent := ResourceChange{ID: "chg-new", ResourceID: "vm:1", ObservedAt: base, Kind: ChangeStateTransition, SourceType: "proxmox", Confidence: ConfidenceHigh}

	for _, c := range []ResourceChange{old, recent} {
		if err := store.RecordChange(c); err != nil {
			t.Fatalf("RecordChange: %v", err)
		}
	}

	results, err := store.GetRecentChanges("vm:1", base.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result (recent only), got %d", len(results))
	}
	if results[0].ID != "chg-new" {
		t.Errorf("expected chg-new, got %q", results[0].ID)
	}
}

func TestGetRecentChanges_RespectsLimit(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	base := time.Now().UTC().Truncate(time.Second)

	for i := 0; i < 5; i++ {
		c := ResourceChange{
			ID:         strings.Repeat("x", 3) + string(rune('0'+i)),
			ResourceID: "vm:2",
			ObservedAt: base.Add(time.Duration(i) * time.Second),
			Kind:       ChangeStateTransition,
			SourceType: "proxmox",
			Confidence: ConfidenceHigh,
		}
		if err := store.RecordChange(c); err != nil {
			t.Fatalf("RecordChange: %v", err)
		}
	}

	results, err := store.GetRecentChanges("vm:2", base.Add(-time.Minute), 3)
	if err != nil {
		t.Fatalf("GetRecentChanges: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results (limit), got %d", len(results))
	}
}

func seedLegacyLinksTable(t *testing.T, legacyPath string) {
	t.Helper()

	db, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatalf("sql.Open(%q) failed: %v", legacyPath, err)
	}
	defer db.Close()

	if _, err := db.Exec(`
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
	`); err != nil {
		t.Fatalf("failed to create legacy schema: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO resource_links (resource_a, resource_b, primary_id, reason, created_by, created_at)
		VALUES ('legacy-a', 'legacy-b', 'legacy-a', 'legacy migration', 'tester', CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatalf("failed to seed legacy link row: %v", err)
	}
}

func TestSQLiteResourceStore_ResourceOperatorState_RoundTrips(t *testing.T) {
	t.Parallel()
	// Smoke test the SQLite implementation of ResourceOperatorState
	// upsert + get + clear. The Memory store has a deeper test suite in
	// resource_operator_state_test.go; this run pins that the SQLite
	// schema migration succeeds and the column round-trips work end-to-end.
	dataDir := t.TempDir()
	store, err := NewSQLiteResourceStore(dataDir, defaultOrgID)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	if _, found, err := store.GetResourceOperatorState("vm:101"); err != nil {
		t.Fatalf("initial get: %v", err)
	} else if found {
		t.Fatal("fresh store must not return an entry")
	}

	start := time.Date(2026, 5, 9, 12, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 9, 14, 0, 0, 0, time.UTC)
	want := ResourceOperatorState{
		CanonicalID:          "vm:101",
		IntentionallyOffline: true,
		NeverAutoRemediate:   true,
		MaintenanceStartAt:   &start,
		MaintenanceEndAt:     &end,
		MaintenanceReason:    "Q3 storage upgrade",
		Criticality:          CriticalityHigh,
		Note:                 "do not auto-fix",
		SetAt:                time.Date(2026, 5, 9, 11, 59, 0, 0, time.UTC),
		SetBy:                "operator:richard",
	}
	if err := store.SetResourceOperatorState(want); err != nil {
		t.Fatalf("set: %v", err)
	}

	got, found, err := store.GetResourceOperatorState("vm:101")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !found {
		t.Fatal("expected entry after set")
	}
	if !got.IntentionallyOffline || !got.NeverAutoRemediate {
		t.Errorf("boolean flags must round-trip: %+v", got)
	}
	if got.Criticality != CriticalityHigh {
		t.Errorf("criticality: got %q want %q", got.Criticality, CriticalityHigh)
	}
	if got.MaintenanceReason != "Q3 storage upgrade" || got.Note != "do not auto-fix" {
		t.Errorf("string columns must round-trip: %+v", got)
	}
	if got.MaintenanceStartAt == nil || !got.MaintenanceStartAt.Equal(start) {
		t.Errorf("maintenance_start_at: got %v want %v", got.MaintenanceStartAt, start)
	}
	if got.MaintenanceEndAt == nil || !got.MaintenanceEndAt.Equal(end) {
		t.Errorf("maintenance_end_at: got %v want %v", got.MaintenanceEndAt, end)
	}

	// Recurring maintenance uses additive JSON/scope columns and replaces the
	// one-shot form atomically on the same canonical row.
	want.MaintenanceStartAt, want.MaintenanceEndAt = nil, nil
	want.MaintenanceRecurrence = &RecurringMaintenanceWindow{
		Timezone: "Europe/London", Weekdays: []string{"sunday", "monday"}, StartMinute: 120, EndMinute: 240,
	}
	want.MaintenanceScope = MaintenanceScopeResourceAndDescendants
	if err := store.SetResourceOperatorState(want); err != nil {
		t.Fatalf("set recurring maintenance: %v", err)
	}
	got, _, _ = store.GetResourceOperatorState("vm:101")
	if got.MaintenanceStartAt != nil || got.MaintenanceEndAt != nil || got.MaintenanceRecurrence == nil {
		t.Fatalf("recurring maintenance did not replace one-shot fields: %+v", got)
	}
	if got.MaintenanceScope != MaintenanceScopeResourceAndDescendants || got.MaintenanceRecurrence.Timezone != "Europe/London" || strings.Join(got.MaintenanceRecurrence.Weekdays, ",") != "monday,sunday" {
		t.Fatalf("recurring maintenance did not round-trip canonically: %+v", got)
	}

	// Upsert: Set again with different values should overwrite, not error.
	want.IntentionallyOffline = false
	want.Criticality = CriticalityLow
	if err := store.SetResourceOperatorState(want); err != nil {
		t.Fatalf("re-set: %v", err)
	}
	got, _, _ = store.GetResourceOperatorState("vm:101")
	if got.IntentionallyOffline {
		t.Error("upsert must overwrite IntentionallyOffline")
	}
	if got.Criticality != CriticalityLow {
		t.Errorf("upsert must overwrite criticality; got %q", got.Criticality)
	}

	// Clear: idempotent removal.
	if err := store.ClearResourceOperatorState("vm:101"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, found, _ := store.GetResourceOperatorState("vm:101"); found {
		t.Error("entry must be gone after clear")
	}
	if err := store.ClearResourceOperatorState("vm:101"); err != nil {
		t.Errorf("clear must be idempotent; got %v", err)
	}
}

// An upsert keeps a stored field the pin leaves empty; a replace writes the
// pin as the whole row. Both give a strong key to the pin that carries it.
func TestResourceIdentityPinReplaceClearsFieldsUpsertKeeps(t *testing.T) {
	t.Parallel()
	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer sqliteStore.Close()

	wide := ResourceIdentityPin{CanonicalID: "agent-a", ResourceType: ResourceTypeAgent, MachineID: "machine-a", DMIUUID: "dmi-a", ClusterName: "pool-a", Hostname: "host-a"}
	narrow := ResourceIdentityPin{CanonicalID: "agent-a", ResourceType: ResourceTypeAgent, MachineID: "machine-a", Hostname: "host-a.lan"}
	rival := ResourceIdentityPin{CanonicalID: "agent-b", ResourceType: ResourceTypeAgent, MachineID: "machine-b", ClusterName: "pool-a", Hostname: "host-a"}
	for name, store := range map[string]ResourceStore{"memory": NewMemoryStore(), "sqlite": sqliteStore} {
		t.Run(name, func(t *testing.T) {
			pinFor := func(id string) (ResourceIdentityPin, bool) {
				t.Helper()
				pins, err := store.ListResourceIdentityPins()
				if err != nil {
					t.Fatalf("list pins: %v", err)
				}
				for _, pin := range pins {
					if pin.CanonicalID == id {
						return pin, true
					}
				}
				return ResourceIdentityPin{}, false
			}
			if err := store.UpsertResourceIdentityPins([]ResourceIdentityPin{wide}); err != nil {
				t.Fatalf("upsert wide pin: %v", err)
			}
			if err := store.UpsertResourceIdentityPins([]ResourceIdentityPin{narrow}); err != nil {
				t.Fatalf("upsert narrow pin: %v", err)
			}
			kept := wide
			kept.Hostname = narrow.Hostname
			if got, _ := pinFor("agent-a"); got != kept {
				t.Fatalf("after upsert: pin = %+v, want stored fields kept %+v", got, kept)
			}
			if err := store.ReplaceResourceIdentityPins([]ResourceIdentityPin{narrow}); err != nil {
				t.Fatalf("replace narrow pin: %v", err)
			}
			if got, _ := pinFor("agent-a"); got != narrow {
				t.Fatalf("after replace: pin = %+v, want exactly %+v", got, narrow)
			}
			if err := store.ReplaceResourceIdentityPins([]ResourceIdentityPin{wide}); err != nil {
				t.Fatalf("replace wide pin: %v", err)
			}
			if err := store.ReplaceResourceIdentityPins([]ResourceIdentityPin{rival}); err != nil {
				t.Fatalf("replace rival pin: %v", err)
			}
			if _, ok := pinFor("agent-a"); ok {
				t.Fatalf("a replace claiming pool-a/host-a must delete the row holding that key")
			}
			if got, _ := pinFor("agent-b"); got != rival {
				t.Fatalf("rival pin = %+v, want %+v", got, rival)
			}
		})
	}
}

func TestResourceChangeReadsMergeCanonicalIDEras(t *testing.T) {
	t.Parallel()
	const machineID = "7d465a78-test-machine-id"
	steadyID := buildHashID(ResourceTypeAgent, "machine:"+machineID)
	bootEraID := buildHashID(ResourceTypeAgent, "cluster:homelab:delly")

	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer sqliteStore.Close()

	stores := map[string]ResourceStore{
		"memory": NewMemoryStore(),
		"sqlite": sqliteStore,
	}

	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			if err := store.UpsertResourceIdentityPins([]ResourceIdentityPin{{
				CanonicalID:  steadyID,
				ResourceType: ResourceTypeAgent,
				MachineID:    machineID,
				ClusterName:  "homelab",
				Hostname:     "delly",
			}}); err != nil {
				t.Fatalf("upsert pin: %v", err)
			}

			base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
			record := func(id, resourceID string, at time.Time) {
				t.Helper()
				if err := store.RecordChange(ResourceChange{
					ID:         id,
					ResourceID: resourceID,
					ObservedAt: at,
					Kind:       ChangeStateTransition,
					SourceType: SourcePulseDiff,
					Confidence: ConfidenceHigh,
				}); err != nil {
					t.Fatalf("record change %s: %v", id, err)
				}
			}
			record("change-boot-era", bootEraID, base)
			record("change-steady-era", steadyID, base.Add(time.Hour))
			record("change-unrelated", "agent-unrelated", base.Add(2*time.Hour))

			changes, err := store.GetRecentChanges(steadyID, time.Time{}, 0)
			if err != nil {
				t.Fatalf("get changes by steady ID: %v", err)
			}
			if len(changes) != 2 {
				t.Fatalf("expected both journal eras under the steady ID, got %d changes", len(changes))
			}

			// Reads keyed by the old era ID resolve through the pin too, so
			// callers holding a stale canonical ID see the full timeline.
			changes, err = store.GetRecentChanges(bootEraID, time.Time{}, 0)
			if err != nil {
				t.Fatalf("get changes by boot-era ID: %v", err)
			}
			if len(changes) != 2 {
				t.Fatalf("expected both journal eras under the boot-era ID, got %d changes", len(changes))
			}

			count, err := store.CountRecentChanges(steadyID, time.Time{})
			if err != nil {
				t.Fatalf("count changes: %v", err)
			}
			if count != 2 {
				t.Fatalf("expected era-merged count 2, got %d", count)
			}

			unrelated, err := store.GetRecentChanges("agent-unrelated", time.Time{}, 0)
			if err != nil {
				t.Fatalf("get unrelated changes: %v", err)
			}
			if len(unrelated) != 1 {
				t.Fatalf("expected unrelated resource to keep its own timeline, got %d changes", len(unrelated))
			}
		})
	}
}

func TestPruneOldRecords_DeletesExpiredChangesAndAudits(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)

	old := time.Now().Add(-120 * 24 * time.Hour)
	recent := time.Now().Add(-1 * time.Hour)

	changes := []ResourceChange{
		{
			ID:         "change-old",
			ObservedAt: old,
			ResourceID: "vm:100",
			Kind:       ChangeStateTransition,
			SourceType: SourcePulseDiff,
			Confidence: ConfidenceHigh,
		},
		{
			ID:         "change-recent",
			ObservedAt: recent,
			ResourceID: "vm:100",
			Kind:       ChangeStateTransition,
			SourceType: SourcePulseDiff,
			Confidence: ConfidenceHigh,
		},
	}
	for _, ch := range changes {
		if err := store.RecordChange(ch); err != nil {
			t.Fatalf("RecordChange(%s): %v", ch.ID, err)
		}
	}

	audits := []ActionAuditRecord{
		{
			ID:        "audit-old",
			CreatedAt: old,
			UpdatedAt: old,
			State:     ActionStateCompleted,
			Request: ActionRequest{
				RequestID:      "req-old",
				ResourceID:     "vm:100",
				CapabilityName: "restart",
				RequestedBy:    "agent:test",
			},
		},
		{
			ID:        "audit-recent",
			CreatedAt: recent,
			UpdatedAt: recent,
			State:     ActionStateCompleted,
			Request: ActionRequest{
				RequestID:      "req-recent",
				ResourceID:     "vm:100",
				CapabilityName: "restart",
				RequestedBy:    "agent:test",
			},
		},
	}
	for _, a := range audits {
		if err := store.RecordActionAudit(a); err != nil {
			t.Fatalf("RecordActionAudit(%s): %v", a.ID, err)
		}
	}

	store.pruneOldRecords()

	remaining, err := store.GetRecentChanges("vm:100", time.Time{}, 0)
	if err != nil {
		t.Fatalf("GetRecentChanges after prune: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != "change-recent" {
		t.Fatalf("expected only change-recent to survive, got %d: %+v", len(remaining), remaining)
	}

	auditResults, err := store.GetActionAudits("", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionAudits after prune: %v", err)
	}
	if len(auditResults) != 1 || auditResults[0].ID != "audit-recent" {
		t.Fatalf("expected only audit-recent to survive, got %d: %+v", len(auditResults), auditResults)
	}
}

func TestCapResourceChanges_KeepsNewestRows(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)

	base := time.Now().Add(-10 * time.Hour)
	for i := 0; i < 10; i++ {
		change := ResourceChange{
			ID:         fmt.Sprintf("change-%d", i),
			ObservedAt: base.Add(time.Duration(i) * time.Hour),
			ResourceID: "vm:100",
			Kind:       ChangeStateTransition,
			SourceType: SourcePulseDiff,
			Confidence: ConfidenceHigh,
		}
		if err := store.RecordChange(change); err != nil {
			t.Fatalf("RecordChange(%s): %v", change.ID, err)
		}
	}

	deleted, err := store.capResourceChanges(3)
	if err != nil {
		t.Fatalf("capResourceChanges: %v", err)
	}
	if deleted != 7 {
		t.Fatalf("deleted = %d, want 7", deleted)
	}

	remaining, err := store.GetRecentChanges("vm:100", time.Time{}, 0)
	if err != nil {
		t.Fatalf("GetRecentChanges after cap: %v", err)
	}
	if len(remaining) != 3 {
		t.Fatalf("expected 3 surviving rows, got %d", len(remaining))
	}
	for _, change := range remaining {
		switch change.ID {
		case "change-7", "change-8", "change-9":
		default:
			t.Fatalf("unexpected survivor %s; want the newest three", change.ID)
		}
	}
}

func TestSQLiteStoreActionAuditOriginRoundTrip(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore returned error: %v", err)
	}
	defer store.Close()

	record := ActionAuditRecord{
		ID:    "act_origin_roundtrip",
		State: ActionStatePending,
		Request: ActionRequest{
			RequestID:      "prop-1",
			ResourceID:     "vm:42",
			CapabilityName: "restart",
			RequestedBy:    "pulse_patrol",
		},
		Plan: ActionPlan{
			ActionID:         "act_origin_roundtrip",
			RequestID:        "prop-1",
			Allowed:          true,
			RequiresApproval: true,
		},
		Origin: &ActionOrigin{
			Surface:         " patrol ",
			FindingID:       "finding-1",
			InvestigationID: "inv-1",
			ProposalID:      "prop-1",
		},
	}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit: %v", err)
	}

	got, ok, err := store.GetActionAudit("act_origin_roundtrip")
	if err != nil || !ok {
		t.Fatalf("GetActionAudit: ok=%v err=%v", ok, err)
	}
	if got.Origin == nil {
		t.Fatal("origin was not persisted")
	}
	if got.Origin.Surface != "patrol" || got.Origin.FindingID != "finding-1" || got.Origin.InvestigationID != "inv-1" || got.Origin.ProposalID != "prop-1" {
		t.Fatalf("origin round-trip = %#v", got.Origin)
	}

	// An all-empty origin must normalize to nil, never persist as an
	// empty object.
	record.ID = "act_origin_empty"
	record.Plan.ActionID = record.ID
	record.Origin = &ActionOrigin{Surface: "  "}
	if err := store.RecordActionAudit(record); err != nil {
		t.Fatalf("RecordActionAudit(empty origin): %v", err)
	}
	got, ok, err = store.GetActionAudit("act_origin_empty")
	if err != nil || !ok {
		t.Fatalf("GetActionAudit(empty origin): ok=%v err=%v", ok, err)
	}
	if got.Origin != nil {
		t.Fatalf("empty origin should read back nil, got %#v", got.Origin)
	}
}

func TestActionAuditOriginReaderReturnsLatestTransition(t *testing.T) {
	t.Parallel()
	constructors := []struct {
		name string
		new  func(t *testing.T) ResourceStore
	}{
		{
			name: "sqlite",
			new: func(t *testing.T) ResourceStore {
				store, err := NewSQLiteResourceStore(t.TempDir(), "default")
				if err != nil {
					t.Fatalf("NewSQLiteResourceStore: %v", err)
				}
				t.Cleanup(func() { _ = store.Close() })
				return store
			},
		},
		{name: "memory", new: func(_ *testing.T) ResourceStore { return NewMemoryStore() }},
	}
	for _, tc := range constructors {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.new(t)
			reader, ok := store.(ActionAuditOriginReader)
			if !ok {
				t.Fatalf("%T does not implement ActionAuditOriginReader", store)
			}
			operationalReader, ok := store.(OperationalActionAuditOriginReader)
			if !ok {
				t.Fatalf("%T does not implement OperationalActionAuditOriginReader", store)
			}
			operationalBatchReader, ok := store.(OperationalActionAuditOriginBatchReader)
			if !ok {
				t.Fatalf("%T does not implement OperationalActionAuditOriginBatchReader", store)
			}
			verifiedReader, ok := store.(VerifiedActionAuditOriginReader)
			if !ok {
				t.Fatalf("%T does not implement VerifiedActionAuditOriginReader", store)
			}
			now := time.Now().UTC()
			for _, record := range []ActionAuditRecord{
				{
					ID: "act-old", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute), State: ActionStatePending,
					Request: ActionRequest{RequestID: "prop-old", ResourceID: "vm:42", CapabilityName: "restart", RequestedBy: "pulse_patrol"},
					Plan:    ActionPlan{ActionID: "act-old", RequestID: "prop-old", Allowed: true},
					Origin: &ActionOrigin{
						Surface: "patrol", FindingID: "finding-1", InvestigationID: "inv-1",
						ProposalID: "prop-old", OperationalRecordID: "operational-1",
						EvidenceIDs: []string{" evidence-b ", "evidence-a", "evidence-a"},
					},
				},
				{
					ID: "act-new", CreatedAt: now, UpdatedAt: now, State: ActionStateCompleted,
					Request: ActionRequest{RequestID: "prop-new", ResourceID: "vm:42", CapabilityName: "restart", RequestedBy: "pulse_patrol"},
					Plan:    ActionPlan{ActionID: "act-new", RequestID: "prop-new", Allowed: true},
					Origin: &ActionOrigin{
						Surface: "patrol", FindingID: "finding-1", InvestigationID: "inv-1",
						ProposalID: "prop-new", OperationalRecordID: "operational-1",
						EvidenceIDs: []string{"evidence-c"},
					},
					Result: &ExecutionResult{
						Success: true,
						Verification: &ActionVerificationResult{
							Ran: true, Success: true, RanAt: now,
						},
					},
					VerificationOutcome: VerificationOutcome{Status: VerificationVerified},
				},
				{
					ID: "act-unrelated", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second), State: ActionStateCompleted,
					Request: ActionRequest{RequestID: "prop-unrelated", ResourceID: "vm:99", CapabilityName: "restart", RequestedBy: "operator"},
					Plan:    ActionPlan{ActionID: "act-unrelated", RequestID: "prop-unrelated", Allowed: true},
					Origin:  &ActionOrigin{Surface: "assistant"},
					Result: &ExecutionResult{
						Success: true,
						Verification: &ActionVerificationResult{
							Ran: true, Success: true, RanAt: now.Add(time.Second),
						},
					},
					VerificationOutcome: VerificationOutcome{Status: VerificationVerified},
				},
			} {
				if err := store.RecordActionAudit(record); err != nil {
					t.Fatalf("RecordActionAudit(%s): %v", record.ID, err)
				}
			}
			got, found, err := reader.GetLatestActionAuditByOrigin("patrol", "inv-1")
			if err != nil || !found {
				t.Fatalf("GetLatestActionAuditByOrigin: found=%v err=%v", found, err)
			}
			if got.ID != "act-new" || got.State != ActionStateCompleted {
				t.Fatalf("latest audit = %#v, want act-new completed", got)
			}
			got, found, err = operationalReader.GetLatestActionAuditByOperationalRecord(
				"patrol",
				"operational-1",
			)
			if err != nil || !found || got.ID != "act-new" {
				t.Fatalf("GetLatestActionAuditByOperationalRecord: got=%#v found=%v err=%v", got, found, err)
			}
			batch, err := operationalBatchReader.GetLatestActionAuditsByOperationalRecords(
				"patrol",
				[]string{"operational-1", "missing"},
			)
			if err != nil || len(batch) != 1 || batch["operational-1"].ID != "act-new" {
				t.Fatalf("GetLatestActionAuditsByOperationalRecords: batch=%#v err=%v", batch, err)
			}
			verified, err := verifiedReader.GetVerifiedActionAuditsByOrigins(
				[]string{"operational_trust_attention", "patrol"},
				6,
			)
			if err != nil || len(verified) != 1 || verified[0].ID != "act-new" {
				t.Fatalf("GetVerifiedActionAuditsByOrigins: records=%#v err=%v", verified, err)
			}
		})
	}
}

func TestPendingActionAuditReaderReturnsOldestPendingFirst(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	now := time.Now().UTC()
	for _, record := range []ActionAuditRecord{
		{ID: "act-new", CreatedAt: now, UpdatedAt: now, State: ActionStatePending, Request: ActionRequest{RequestID: "new", ResourceID: "vm:2", CapabilityName: "restart", RequestedBy: "pulse_patrol"}, Plan: ActionPlan{ActionID: "act-new", RequestID: "new", Allowed: true}},
		{ID: "act-old", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute), State: ActionStatePending, Request: ActionRequest{RequestID: "old", ResourceID: "vm:1", CapabilityName: "restart", RequestedBy: "pulse_patrol"}, Plan: ActionPlan{ActionID: "act-old", RequestID: "old", Allowed: true}},
		{ID: "act-done", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), State: ActionStateCompleted, Request: ActionRequest{RequestID: "done", ResourceID: "vm:3", CapabilityName: "restart", RequestedBy: "pulse_patrol"}, Plan: ActionPlan{ActionID: "act-done", RequestID: "done", Allowed: true}},
	} {
		if err := store.RecordActionAudit(record); err != nil {
			t.Fatalf("RecordActionAudit(%s): %v", record.ID, err)
		}
	}
	got, err := store.GetPendingActionAudits(100)
	if err != nil {
		t.Fatalf("GetPendingActionAudits: %v", err)
	}
	if len(got) != 2 || got[0].ID != "act-old" || got[1].ID != "act-new" {
		t.Fatalf("pending actions = %#v, want oldest pending first", got)
	}
}

func TestSQLiteResourceStoreCloseJoinsRetentionLoopAndIsIdempotent(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	select {
	case <-store.retentionDone:
	default:
		t.Fatal("Close returned before the retention loop exited")
	}

	if err := store.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

// Change-journal rows written under a retired guest era stay readable under
// the new canonical ID: the durable succession record merges eras at read
// time without rewriting history (#1669).
func TestSuccessionMergesGuestChangeJournalEras(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	store, err := NewSQLiteResourceStore(t.TempDir(), "")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	legacyID := SourceSpecificID(ResourceTypeVM, SourceProxmox, "delly:pve1:100")
	newID := ProxmoxGuestCanonicalID(ResourceTypeVM, "delly", 100)
	if err := store.RecordChange(ResourceChange{
		ID:         "chg-legacy-1",
		ResourceID: legacyID,
		ObservedAt: now.Add(-time.Hour),
		Kind:       "status_transition",
		SourceType: "system",
		Confidence: "confirmed",
	}); err != nil {
		t.Fatalf("record legacy change: %v", err)
	}

	rr := NewRegistry(store)
	rr.IngestSnapshot(proxmoxGuestMigrationSnapshot(now, "pve2"))

	changes, err := store.GetRecentChanges(newID, now.Add(-2*time.Hour), 10)
	if err != nil {
		t.Fatalf("read changes: %v", err)
	}
	found := false
	for _, change := range changes {
		if change.ID == "chg-legacy-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("legacy-era journal row missing from new-ID read: %+v", changes)
	}
}

// A PVE disk temperature alert row is owned by the hardware identity it
// records, like the health and wearout rows, and a read by the path reference
// still finds it through ProxmoxPhysicalDiskAlertIdentifiers.
func TestProxmoxDiskTemperatureAlertRowsFollowRecordedHardwareIdentity(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	now := time.Now().UTC().Truncate(time.Second)
	ref := ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", "/dev/sda")
	snapshot := proxmoxHistoryIdentitySnapshot(now)
	snapshot.PhysicalDisks = []models.PhysicalDisk{pveDiskHistoryTestDisk("pve1", "/dev/sda", "ZA1A2B3C", "", now)}
	adapter := NewMonitorAdapter(NewRegistry(store))
	adapter.PopulateFromSnapshot(snapshot)
	diskID, ok := adapter.currentRegistry().ResolveReferenceID(ref)
	require.True(t, ok)

	change := BuildAlertTimelineChange(ref, ChangeAlertFired, now, "", AlertTimelineChange{
		AlertIdentifier: ref + "::metric-threshold:diskTemperature", AlertStartedAt: now, AlertType: "diskTemperature",
		AlertMetadata: map[string]any{"disk_path": "/dev/sda", MetadataDiskSerial: "ZA1A2B3C", MetadataDiskWWN: ""},
	})
	change.ID = "temperature"
	require.NoError(t, adapter.RecordChange(*change))

	require.ElementsMatch(t, []string{"temperature"}, pveDiskHistoryIDs(pveDiskHistoryRows(t, store, diskID)))
	byRef := pveDiskHistoryRows(t, store, ref)
	require.ElementsMatch(t, []string{"temperature"}, pveDiskHistoryIDs(byRef))
	require.Equal(t, ref, OwnedAlertReference(byRef["temperature"]))
}

// TakeExclusion deletes the pair's exclusion whichever way round it was
// recorded, returns the row it deleted, and touches nothing else.
func TestTakeExclusionDeletesThePairEitherWayRound(t *testing.T) {
	t.Parallel()
	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqliteStore.Close()) })
	for name, store := range map[string]ResourceStore{"sqlite": sqliteStore, "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			require.NoError(t, store.AddExclusion(ResourceExclusion{ResourceA: "agent-b", ResourceB: "agent-a", CreatedAt: now}))
			require.NoError(t, store.AddExclusion(ResourceExclusion{ResourceA: "agent-a", ResourceB: "agent-c", CreatedAt: now}))
			taken, found, err := store.TakeExclusion("agent-a", "agent-b")
			require.NoError(t, err)
			require.True(t, found)
			require.True(t, taken.CreatedAt.Equal(now), "took %v", taken.CreatedAt)
			require.ElementsMatch(t, []string{"agent-a", "agent-b"}, []string{taken.ResourceA, taken.ResourceB})
			_, found, err = store.TakeExclusion("agent-a", "agent-b")
			require.NoError(t, err)
			require.False(t, found, "a second take found a row")
			exclusions, err := store.GetExclusions()
			require.NoError(t, err)
			require.Len(t, exclusions, 1)
			require.Equal(t, [2]string{"agent-a", "agent-c"}, [2]string{exclusions[0].ResourceA, exclusions[0].ResourceB})
		})
	}
}

// monitorSplitFixture is a Proxmox node and the pulse-agent on the same
// machine as monitoring sees them: a models.State holding the operator's
// split decisions from a store-backed adapter, fed an agent report naming
// the node and a node poll each cycle.
type monitorSplitFixture struct {
	t       *testing.T
	store   ResourceStore
	adapter *MonitorAdapter
	state   *models.State
	node    models.Node
	host    models.Host
}

func newMonitorSplitFixture(t *testing.T, cluster, agentHostname, machineID string) *monitorSplitFixture {
	return newMonitorSplitFixtureWithStore(t, cluster, agentHostname, machineID, nil)
}

func newMonitorSplitFixtureWithStore(t *testing.T, cluster, agentHostname, machineID string, wrap func(ResourceStore) ResourceStore) *monitorSplitFixture {
	t.Helper()
	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqliteStore.Close() })
	var store ResourceStore = sqliteStore
	if wrap != nil {
		store = wrap(store)
	}
	now := time.Now().UTC()
	f := &monitorSplitFixture{
		t:       t,
		store:   store,
		adapter: NewMonitorAdapter(NewRegistry(store)),
		state:   models.NewState(),
		node:    models.Node{ID: "lab-pve1", Name: "pve1", Instance: "lab", ClusterName: cluster, Host: "https://10.0.0.5:8006", Status: "online", LastSeen: now},
		host: models.Host{
			ID:                "host-pve1",
			Hostname:          agentHostname,
			MachineID:         machineID,
			Status:            "online",
			LastSeen:          now,
			NetworkInterfaces: []models.HostNetworkInterface{{Name: "vmbr0", MAC: "aa:bb:cc:dd:ee:01", Addresses: []string{"10.0.0.5/24"}}},
		},
	}
	f.state.SetNodeAgentSplitDecider(f.adapter)
	return f
}

// cycle runs one agent report and one node poll through the state, then
// rebuilds the adapter from the state's snapshot, as a monitor poll does.
func (f *monitorSplitFixture) cycle() models.StateSnapshot {
	report := f.host
	report.NodeLinkSource = "automatic"
	report.LinkedNodeID = f.node.ID
	f.state.UpsertHost(report)
	f.state.UpdateNodesForInstance(f.node.Instance, []models.Node{f.node})
	snapshot := f.state.GetSnapshot()
	f.adapter.PopulateFromSnapshot(snapshot)
	return snapshot
}

// links returns the node's linked agent and the agent's linked node in the
// state.
func (f *monitorSplitFixture) links() (nodeLinksAgent, agentLinksNode string) {
	f.t.Helper()
	snapshot := f.state.GetSnapshot()
	require.Len(f.t, snapshot.Nodes, 1)
	require.Len(f.t, snapshot.Hosts, 1)
	return snapshot.Nodes[0].LinkedAgentID, snapshot.Hosts[0].LinkedNodeID
}

// A state that starts with links an operator split holds them back before
// any report: links it already holds when the decisions are installed, and
// a manual link restored from host continuity, which the reconcile writes
// for the node once its poll arrives.
func TestMonitorStateHoldsBackSplitLinksItStartsWith(t *testing.T) {
	t.Parallel()
	f := newMonitorSplitFixture(t, "lab", "pve1", "0123456789abcdef")
	f.cycle()
	joined := hostRowsByFacet(t, f.adapter.GetAll()).joined
	require.NotEmpty(t, joined)
	nodeCandidate := SourceSpecificID(ResourceTypeAgent, SourceProxmox, f.node.ID)
	require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: joined, ResourceB: nodeCandidate, CreatedAt: time.Now().UTC()}))
	f.adapter.PopulateFromSnapshot(f.state.GetSnapshot())

	linked := f.state.GetSnapshot()
	installed := models.NewState()
	manual := f.host
	manual.NodeLinkSource, manual.LinkedNodeID = "manual", f.node.ID
	installed.UpsertHost(manual)
	installed.UpdateNodesForInstance(f.node.Instance, linked.Nodes)
	require.Equal(t, f.host.ID, installed.GetSnapshot().Nodes[0].LinkedAgentID, "fixture state without decisions links the pair")
	installed.SetNodeAgentSplitDecider(f.adapter)
	snapshot := installed.GetSnapshot()
	require.Empty(t, snapshot.Nodes[0].LinkedAgentID, "installing the decisions held no node link back")
	require.Empty(t, snapshot.Hosts[0].LinkedNodeID, "installing the decisions held no agent link back")

	restarted := models.NewState()
	restarted.SetNodeAgentSplitDecider(f.adapter)
	restarted.UpsertHost(manual)
	restarted.UpdateNodesForInstance(f.node.Instance, []models.Node{f.node})
	snapshot = restarted.GetSnapshot()
	require.Empty(t, snapshot.Nodes[0].LinkedAgentID, "the reconcile linked the node to its split manual agent")
	require.Empty(t, snapshot.Hosts[0].LinkedNodeID, "the reconcile kept the split manual agent's link")
	require.Equal(t, "manual", snapshot.Hosts[0].NodeLinkSource, "the state rewrote the manual intent before a report")
	require.True(t, restarted.LinkNodeToHostAgent(f.node.ID, f.host.ID))
	require.Empty(t, restarted.GetSnapshot().Nodes[0].LinkedAgentID, "LinkNodeToHostAgent linked a split pair")
}

// RestoreExclusion records an exclusion only for a pair nothing has decided
// since, whichever way round the earlier decision was recorded.
func TestRestoreExclusionKeepsANewerDecision(t *testing.T) {
	t.Parallel()
	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqliteStore.Close()) })
	for name, store := range map[string]ResourceStore{"sqlite": sqliteStore, "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) {
			at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			original := ResourceExclusion{ResourceA: "agent-a", ResourceB: "agent-b", Reason: "operator", CreatedBy: "richard", CreatedAt: at}

			restored, err := store.RestoreExclusion(original)
			require.NoError(t, err)
			require.True(t, restored, "an undecided pair takes the exclusion back")
			exclusions, err := store.GetExclusions()
			require.NoError(t, err)
			require.Len(t, exclusions, 1)
			require.Equal(t, "operator", exclusions[0].Reason)
			require.Equal(t, "richard", exclusions[0].CreatedBy)
			require.True(t, exclusions[0].CreatedAt.Equal(at), "restore kept the original time, got %v", exclusions[0].CreatedAt)

			// A newer exclusion, recorded the other way round, stays.
			_, found, err := store.TakeExclusion("agent-a", "agent-b")
			require.NoError(t, err)
			require.True(t, found)
			require.NoError(t, store.AddExclusion(ResourceExclusion{ResourceA: "agent-b", ResourceB: "agent-a", Reason: "newer", CreatedAt: time.Now().UTC()}))
			restored, err = store.RestoreExclusion(original)
			require.NoError(t, err)
			require.False(t, restored, "an exclusion recorded since was replaced")
			exclusions, err = store.GetExclusions()
			require.NoError(t, err)
			require.Len(t, exclusions, 1)
			require.Equal(t, "newer", exclusions[0].Reason)

			// A newer link replaces the exclusion for the pair, and a restore
			// must not take that link away.
			require.NoError(t, store.AddLink(ResourceLink{ResourceA: "agent-a", ResourceB: "agent-b", PrimaryID: "agent-a", CreatedAt: time.Now().UTC()}))
			restored, err = store.RestoreExclusion(original)
			require.NoError(t, err)
			require.False(t, restored, "a link recorded since was replaced")
			links, err := store.GetLinks()
			require.NoError(t, err)
			require.Len(t, links, 1)
			exclusions, err = store.GetExclusions()
			require.NoError(t, err)
			require.Empty(t, exclusions)
		})
	}
}

// An older link row left beside an exclusion (older data, canonical-ID
// succession) is superseded by it, so taking the exclusion and restoring it
// after a failed operation brings the split back, while a link newer than the
// exclusion still blocks the restore.
func TestRestoreExclusionIgnoresALinkOlderThanIt(t *testing.T) {
	t.Parallel()
	sqliteStore, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqliteStore.Close()) })
	memoryStore := NewMemoryStore()
	seedLink := map[string]func(link ResourceLink){
		"sqlite": func(link ResourceLink) {
			_, err := sqliteStore.db.Exec(`INSERT INTO resource_links (resource_a, resource_b, primary_id, reason, created_by, created_at)
				VALUES (?, ?, ?, 'raw', 'test', ?)`, link.ResourceA, link.ResourceB, link.PrimaryID, link.CreatedAt)
			require.NoError(t, err)
		},
		"memory": func(link ResourceLink) { memoryStore.links = append(memoryStore.links, link) },
	}
	for name, store := range map[string]ResourceStore{"sqlite": sqliteStore, "memory": memoryStore} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			exclusion := ResourceExclusion{ResourceA: "agent-a", ResourceB: "agent-b", Reason: "split", CreatedAt: now}

			// The stale link is older than the exclusion that superseded it.
			seedLink[name](ResourceLink{ResourceA: "agent-a", ResourceB: "agent-b", PrimaryID: "agent-a", CreatedAt: now.Add(-time.Hour)})
			restored, err := store.RestoreExclusion(exclusion)
			require.NoError(t, err)
			require.True(t, restored, "an older link row blocked restoring the split")
			exclusions, err := store.GetExclusions()
			require.NoError(t, err)
			require.Len(t, exclusions, 1)
			links, err := store.GetLinks()
			require.NoError(t, err)
			require.Empty(t, links, "the restored split did not supersede the older link")

			// A link newer than the exclusion blocks the restore.
			_, found, err := store.TakeExclusion("agent-a", "agent-b")
			require.NoError(t, err)
			require.True(t, found)
			seedLink[name](ResourceLink{ResourceA: "agent-b", ResourceB: "agent-a", PrimaryID: "agent-b", CreatedAt: now.Add(time.Hour)})
			restored, err = store.RestoreExclusion(exclusion)
			require.NoError(t, err)
			require.False(t, restored, "a newer link was ignored")
		})
	}
}

// A SQLite row stored in the reversed order, as older data can be, counts as
// the pair's decision: a restore declines it and a take finds it.
func TestSQLiteExclusionRowsInEitherOrderAreOneDecision(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	insert := func(table, a, b string) {
		t.Helper()
		columns := "resource_a, resource_b, reason, created_by, created_at"
		values := "?, ?, 'raw', 'test', ?"
		args := []any{a, b, time.Now().UTC()}
		if table == "resource_links" {
			columns, values = "resource_a, resource_b, primary_id, reason, created_by, created_at", "?, ?, ?, 'raw', 'test', ?"
			args = []any{a, b, a, time.Now().UTC()}
		}
		_, err := store.db.Exec(`INSERT INTO `+table+` (`+columns+`) VALUES (`+values+`)`, args...)
		require.NoError(t, err)
	}
	original := ResourceExclusion{ResourceA: "agent-a", ResourceB: "agent-b", CreatedAt: time.Now().UTC()}

	// The rows are stored a > b, against the normalised order.
	insert("resource_exclusions", "agent-b", "agent-a")
	restored, err := store.RestoreExclusion(original)
	require.NoError(t, err)
	require.False(t, restored, "a reversed exclusion row was not seen")
	taken, found, err := store.TakeExclusion("agent-a", "agent-b")
	require.NoError(t, err)
	require.True(t, found, "a reversed exclusion row was not taken")
	require.Equal(t, "raw", taken.Reason)
	left, err := store.GetExclusions()
	require.NoError(t, err)
	require.Empty(t, left, "taking a reversed exclusion row left it behind")

	insert("resource_links", "agent-b", "agent-a")
	restored, err = store.RestoreExclusion(original)
	require.NoError(t, err)
	require.False(t, restored, "a reversed link row was not seen")
}

// failingRemoveStore fails the nth TakeExclusion call.
type failingRemoveStore struct {
	ResourceStore
	failOn int
	calls  int
	// before runs once, ahead of the next take.
	before func()
}

func (s *failingRemoveStore) TakeExclusion(resourceA, resourceB string) (ResourceExclusion, bool, error) {
	if hook := s.before; hook != nil {
		s.before = nil
		hook()
	}
	s.calls++
	if s.calls == s.failOn {
		return ResourceExclusion{}, false, errors.New("remove failed")
	}
	return s.ResourceStore.TakeExclusion(resourceA, resourceB)
}

// Lifting a node's split from its agent restores what it removed when it
// cannot finish, and what a caller restores later never replaces a decision
// the operator recorded in between.
func TestLiftedNodeAgentSplitRestoresOnlyWhatIsStillUndecided(t *testing.T) {
	t.Parallel()
	var failing *failingRemoveStore
	f := newMonitorSplitFixtureWithStore(t, "lab", "pve1", "0123456789abcdef", func(store ResourceStore) ResourceStore {
		failing = &failingRemoveStore{ResourceStore: store}
		return failing
	})
	f.cycle()
	f.cycle()
	merged := hostRowsByFacet(t, f.adapter.GetAll()).joined
	require.NotEmpty(t, merged)
	var nodeCandidate, agentCandidate string
	for _, target := range f.adapter.currentRegistry().SourceTargets(merged) {
		switch target.Source {
		case SourceProxmox:
			nodeCandidate = target.CandidateID
		case SourceAgent:
			agentCandidate = target.CandidateID
		}
	}
	require.NotEmpty(t, nodeCandidate)
	require.NotEmpty(t, agentCandidate)
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	first := ResourceExclusion{ResourceA: merged, ResourceB: nodeCandidate, Reason: "first", CreatedAt: at}
	second := ResourceExclusion{ResourceA: agentCandidate, ResourceB: nodeCandidate, Reason: "second", CreatedAt: at.Add(time.Second)}
	require.NoError(t, f.store.AddExclusion(first))
	require.NoError(t, f.store.AddExclusion(second))
	f.cycle()
	snapshot := f.state.GetSnapshot()
	node, host := snapshot.Nodes[0], snapshot.Hosts[0]

	reasons := func() []string {
		exclusions, err := f.store.GetExclusions()
		require.NoError(t, err)
		out := make([]string, 0, len(exclusions))
		for _, exclusion := range exclusions {
			out = append(out, exclusion.Reason+"@"+exclusion.CreatedAt.UTC().Format(time.RFC3339))
		}
		sort.Strings(out)
		return out
	}
	before := reasons()
	require.Len(t, before, 2)

	// The second removal fails: the first is put back, with its time.
	failing.calls, failing.failOn = 0, 2
	removed, err := f.adapter.LiftProxmoxNodeAgentSplit(node, host)
	require.Error(t, err)
	require.Empty(t, removed)
	require.Equal(t, before, reasons(), "a failed lift changed the split")

	// A lift that finishes returns what it removed.
	failing.failOn = 0
	removed, err = f.adapter.LiftProxmoxNodeAgentSplit(node, host)
	require.NoError(t, err)
	require.Len(t, removed, 2)
	require.Empty(t, reasons())

	// The operator decides one pair again before the restore: a link for the
	// first, a new exclusion for the second.
	require.NoError(t, f.store.AddLink(ResourceLink{ResourceA: merged, ResourceB: nodeCandidate, PrimaryID: merged, CreatedAt: time.Now().UTC()}))
	require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: agentCandidate, ResourceB: nodeCandidate, Reason: "newer", CreatedAt: time.Now().UTC()}))
	require.NoError(t, f.adapter.RestoreProxmoxNodeAgentSplit(removed))
	links, err := f.store.GetLinks()
	require.NoError(t, err)
	require.Len(t, links, 1, "the restore took a newer link away")
	exclusions, err := f.store.GetExclusions()
	require.NoError(t, err)
	require.Len(t, exclusions, 1)
	require.Equal(t, "newer", exclusions[0].Reason, "the restore replaced a newer exclusion")
}

// A lift returns the row it actually removed: an operator who replaces the
// pair's exclusion between the lift's listing and its removal has that newer
// row taken and, if the caller restores, put back, never the older one read
// from the listing.
func TestLiftedNodeAgentSplitReturnsTheRowItRemoved(t *testing.T) {
	t.Parallel()
	var racing *failingRemoveStore
	f := newMonitorSplitFixtureWithStore(t, "lab", "pve1", "0123456789abcdef", func(store ResourceStore) ResourceStore {
		racing = &failingRemoveStore{ResourceStore: store}
		return racing
	})
	f.cycle()
	f.cycle()
	merged := hostRowsByFacet(t, f.adapter.GetAll()).joined
	require.NotEmpty(t, merged)
	nodeCandidate := SourceSpecificID(ResourceTypeAgent, SourceProxmox, f.node.ID)
	require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: merged, ResourceB: nodeCandidate, Reason: "first", CreatedAt: time.Now().UTC().Add(-time.Minute)}))
	f.cycle()
	snapshot := f.state.GetSnapshot()

	racing.before = func() {
		require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: nodeCandidate, ResourceB: merged, Reason: "newer", CreatedAt: time.Now().UTC()}))
	}
	removed, err := f.adapter.LiftProxmoxNodeAgentSplit(snapshot.Nodes[0], snapshot.Hosts[0])
	require.NoError(t, err)
	require.Len(t, removed, 1)
	require.Equal(t, "newer", removed[0].Reason, "the lift returned the row it listed, not the one it removed")
	remaining, err := f.store.GetExclusions()
	require.NoError(t, err)
	require.Empty(t, remaining)

	require.NoError(t, f.adapter.RestoreProxmoxNodeAgentSplit(removed))
	remaining, err = f.store.GetExclusions()
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, "newer", remaining[0].Reason)
}

// An agent that stops reporting its machine key after an unlink naming the
// ID the pair merged under (its machine-derived ID) keeps that ID through
// its pin, and stays split from the node in monitoring as in the registry.
func TestMonitorStateKeepsASplitWhenTheAgentStopsReportingItsMachineID(t *testing.T) {
	t.Parallel()
	f := newMonitorSplitFixture(t, "", "pve1", "0123456789abcdef")
	f.cycle()
	f.cycle()
	merged := hostRowsByFacet(t, f.adapter.GetAll()).joined
	require.NotEmpty(t, merged)
	nodeCandidate := SourceSpecificID(ResourceTypeAgent, SourceProxmox, f.node.ID)
	require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: merged, ResourceB: nodeCandidate, CreatedAt: time.Now().UTC()}))
	for i := 0; i < 3; i++ {
		f.cycle()
	}
	nodeLink, agentLink := f.links()
	require.Empty(t, nodeLink+agentLink, "split did not reach the state")

	f.host.MachineID = ""
	for cycle := 1; cycle <= 3; cycle++ {
		f.cycle()
		rows := hostRowsByFacet(t, f.adapter.GetAll())
		require.Empty(t, rows.joined, "cycle %d: registry joined the pair", cycle)
		require.Equal(t, merged, rows.agent, "cycle %d: the agent left the ID its pin holds", cycle)
		nodeLink, agentLink := f.links()
		require.Empty(t, nodeLink+agentLink, "cycle %d: state relinked the split pair", cycle)
	}
}

// unreadableDecisionStore fails reads of the operator's manual decisions
// while its flags are set, as a store that cannot be read for a moment does.
// Writes pass through, so a test can record a decision during the outage.
type unreadableDecisionStore struct {
	ResourceStore
	failLinks      atomic.Bool
	failExclusions atomic.Bool
}

func (s *unreadableDecisionStore) failAll(fail bool) {
	s.failLinks.Store(fail)
	s.failExclusions.Store(fail)
}

func (s *unreadableDecisionStore) GetLinks() ([]ResourceLink, error) {
	if s.failLinks.Load() {
		return nil, errors.New("links unreadable")
	}
	return s.ResourceStore.GetLinks()
}

func (s *unreadableDecisionStore) GetExclusions() ([]ResourceExclusion, error) {
	if s.failExclusions.Load() {
		return nil, errors.New("exclusions unreadable")
	}
	return s.ResourceStore.GetExclusions()
}

// splitMonitorFixture returns a node and agent the operator split with a
// report-merge style exclusion, the decision stored and applied by a
// generation that read it, and the store that can then stop answering.
func splitMonitorFixture(t *testing.T) (*monitorSplitFixture, *unreadableDecisionStore, nodeAgentRows, string) {
	t.Helper()
	var flaky *unreadableDecisionStore
	f := newMonitorSplitFixtureWithStore(t, "lab", "pve1", "0123456789abcdef", func(store ResourceStore) ResourceStore {
		flaky = &unreadableDecisionStore{ResourceStore: store}
		return flaky
	})
	f.cycle()
	f.cycle()
	merged := hostRowsByFacet(t, f.adapter.GetAll()).joined
	require.NotEmpty(t, merged, "fixture did not join the node and its agent")
	nodeCandidate := SourceSpecificID(ResourceTypeAgent, SourceProxmox, f.node.ID)
	require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: merged, ResourceB: nodeCandidate, CreatedAt: time.Now().UTC()}))
	for i := 0; i < 3; i++ {
		f.cycle()
	}
	apart := hostRowsByFacet(t, f.adapter.GetAll())
	require.Empty(t, apart.joined, "the split did not reach the registry")
	require.NotEmpty(t, apart.node)
	require.NotEmpty(t, apart.agent)
	nodeLink, agentLink := f.links()
	require.Empty(t, nodeLink+agentLink, "the split did not reach the state")
	return f, flaky, apart, nodeCandidate
}

func (f *monitorSplitFixture) splitReadByDecider() bool {
	f.t.Helper()
	snapshot := f.state.GetSnapshot()
	require.Len(f.t, snapshot.Nodes, 1)
	for _, host := range snapshot.Hosts {
		if host.ID == f.host.ID {
			return f.adapter.ProxmoxNodeAgentSplit(snapshot.Nodes[0], host)
		}
	}
	f.t.Fatalf("the state lost the fixture's agent %s", f.host.ID)
	return false
}

// A rebuild whose store reads fail loads no decisions, and without the carry
// it would publish a registry that lists a split node and agent as one
// machine and answers the monitor's split decider "undecided", so the
// monitor relinks the pair until the next readable rebuild.
func TestRebuildThatCannotReadDecisionsKeepsANodeAgentSplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		fail func(*unreadableDecisionStore)
		// during changes what the store can still read while the other half
		// cannot: the carry is the previous generation's decisions whole.
		during func(t *testing.T, f *monitorSplitFixture, flaky *unreadableDecisionStore)
	}{
		{name: "both reads", fail: func(s *unreadableDecisionStore) { s.failAll(true) }},
		{name: "exclusions only", fail: func(s *unreadableDecisionStore) { s.failExclusions.Store(true) }},
		{
			name: "links only, the exclusion lifted meanwhile",
			fail: func(s *unreadableDecisionStore) { s.failLinks.Store(true) },
			during: func(t *testing.T, f *monitorSplitFixture, flaky *unreadableDecisionStore) {
				exclusions, err := flaky.ResourceStore.GetExclusions()
				require.NoError(t, err)
				require.NotEmpty(t, exclusions)
				for _, exclusion := range exclusions {
					_, found, err := f.store.TakeExclusion(exclusion.ResourceA, exclusion.ResourceB)
					require.NoError(t, err)
					require.True(t, found)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, flaky, apart, _ := splitMonitorFixture(t)
			require.True(t, f.splitReadByDecider(), "a readable generation did not report the split")

			if tc.during != nil {
				tc.during(t, f, flaky)
			}
			tc.fail(flaky)
			for cycle := 1; cycle <= 3; cycle++ {
				f.cycle()
				require.True(t, f.adapter.currentRegistry().overridesUnreadable, "cycle %d: the rebuild read the store", cycle)
				rows := hostRowsByFacet(t, f.adapter.GetAll())
				require.Equal(t, apart, rows, "cycle %d: the rebuild that could not read the decisions rejoined the pair", cycle)
				require.True(t, f.splitReadByDecider(), "cycle %d: the decider lost the split", cycle)
				nodeLink, agentLink := f.links()
				require.Empty(t, nodeLink+agentLink, "cycle %d: the state relinked the split pair", cycle)
			}
		})
	}
}

// The negative control: a generation published with no decisions, which is
// what a rebuild without the carry published for an unreadable store, loses
// the split in both places. The decider answers "undecided", so the state
// relinks the pair on the next report, and the rebuild joins the rows.
func TestGenerationWithoutDecisionsRejoinsASplitNodeAgent(t *testing.T) {
	t.Parallel()
	f, flaky, _, _ := splitMonitorFixture(t)
	flaky.failAll(true)

	bare := NewRegistry(flaky)
	require.True(t, bare.overridesUnreadable)
	require.Empty(t, bare.exclusions, "an unreadable store loaded decisions")
	f.adapter.mu.Lock()
	f.adapter.registry = bare
	f.adapter.mu.Unlock()
	require.False(t, f.splitReadByDecider(), "a generation holding no decisions still reported the split")

	f.cycle()
	rows := hostRowsByFacet(t, f.adapter.GetAll())
	require.NotEmpty(t, rows.joined, "without decisions the rebuild kept the pair apart: %+v", rows)
	nodeLink, agentLink := f.links()
	require.NotEmpty(t, nodeLink+agentLink, "without decisions the state kept the pair unlinked")
}

// Carried decisions are good only until the store answers again: the next
// readable rebuild loads its current decisions, one the operator recorded or
// lifted during the outage included.
func TestCarriedDecisionsYieldToTheNextReadableRebuild(t *testing.T) {
	t.Parallel()
	f, flaky, apart, nodeCandidate := splitMonitorFixture(t)
	merged := hostRowsByFacet(t, f.adapter.GetAll())
	_ = merged

	flaky.failAll(true)
	exclusions, err := f.store.(*unreadableDecisionStore).ResourceStore.GetExclusions()
	require.NoError(t, err)
	require.NotEmpty(t, exclusions)
	for _, exclusion := range exclusions {
		_, found, err := flaky.ResourceStore.TakeExclusion(exclusion.ResourceA, exclusion.ResourceB)
		require.NoError(t, err)
		require.True(t, found)
	}
	f.cycle()
	require.Equal(t, apart, hostRowsByFacet(t, f.adapter.GetAll()), "the outage generation dropped the carried split")
	require.True(t, f.splitReadByDecider(), "the outage generation's decider dropped the carried split")

	flaky.failAll(false)
	var rows nodeAgentRows
	for cycle := 1; cycle <= 4; cycle++ {
		f.cycle()
		rows = hostRowsByFacet(t, f.adapter.GetAll())
		require.False(t, f.adapter.currentRegistry().overridesUnreadable, "cycle %d: the store answers again", cycle)
	}
	require.NotEmpty(t, rows.joined, "a readable rebuild kept the carried split after the operator lifted it (node candidate %s): %+v", nodeCandidate, rows)
	require.False(t, f.splitReadByDecider(), "the decider kept a split the store no longer holds")
}

// A manual link is carried the same way, so an outage does not unfold the
// pair it joins, whichever read failed.
func TestRebuildThatCannotReadDecisionsKeepsAManualLink(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		fail func(*unreadableDecisionStore)
		// unlink changes what the store can still read while the other half
		// cannot: the carry is the previous generation's decisions whole.
		unlink bool
	}{
		{name: "both reads", fail: func(s *unreadableDecisionStore) { s.failAll(true) }},
		{name: "links only", fail: func(s *unreadableDecisionStore) { s.failLinks.Store(true) }},
		{name: "exclusions only, the pair unlinked meanwhile", fail: func(s *unreadableDecisionStore) { s.failExclusions.Store(true) }, unlink: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			snapshot := models.StateSnapshot{
				Hosts: []models.Host{
					{ID: "host-app", Hostname: "app-guest", MachineID: "machine-app", Status: "online", LastSeen: now},
					{ID: "host-nas", Hostname: "nas-a-mgmt", MachineID: "machine-nas", Status: "online", LastSeen: now},
				},
				LastUpdate: now,
			}
			flaky := &unreadableDecisionStore{ResourceStore: NewMemoryStore()}
			adapter := NewMonitorAdapter(NewRegistry(flaky))
			adapter.PopulateFromSnapshot(snapshot)
			listed := adapter.GetAll()
			require.Len(t, listed, 2, "fixture hosts did not stay separate: %v", resourceIDs(listed))

			require.NoError(t, flaky.AddLink(ResourceLink{ResourceA: listed[0].ID, ResourceB: listed[1].ID, PrimaryID: listed[0].ID}))
			adapter.PopulateFromSnapshot(snapshot)
			require.Len(t, adapter.GetAll(), 1, "a readable rebuild did not fold the linked pair")
			require.Len(t, adapter.ManualLinks(), 1)

			if tc.unlink {
				require.NoError(t, flaky.AddExclusion(ResourceExclusion{ResourceA: listed[0].ID, ResourceB: listed[1].ID, CreatedAt: time.Now().UTC()}))
			}
			tc.fail(flaky)
			adapter.PopulateFromSnapshot(snapshot)
			require.True(t, adapter.currentRegistry().overridesUnreadable)
			require.Len(t, adapter.GetAll(), 1, "the rebuild that could not read the decisions unfolded the pair")
			require.Len(t, adapter.ManualLinks(), 1, "the rebuild that could not read the decisions dropped the link")

			// The generation published with nothing to carry folds nothing.
			flaky.failAll(true)
			bare := NewRegistry(flaky)
			bare.IngestSnapshot(snapshot)
			require.Len(t, bare.List(), 2, "negative control: a generation holding no link still folded the pair")
		})
	}
}

// A carry owns its copy: the registry that took the decisions neither shares
// a map or slice it could be written through with the generation it replaced.
func TestCarriedDecisionsAreCopiedNotAliased(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	at := time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)
	require.NoError(t, store.AddExclusion(ResourceExclusion{ResourceA: "agent-a", ResourceB: "agent-b", CreatedAt: at}))
	require.NoError(t, store.AddLink(ResourceLink{ResourceA: "agent-c", ResourceB: "agent-d", PrimaryID: "agent-c", CreatedAt: at}))
	previous := NewRegistry(store)
	require.False(t, previous.overridesUnreadable)
	require.Len(t, previous.exclusions, 1)
	require.Len(t, previous.links, 1)

	flaky := &unreadableDecisionStore{ResourceStore: store}
	flaky.failAll(true)
	next := NewRegistry(flaky)
	require.Empty(t, next.links)
	next.carryOverridesFrom(previous)
	require.Equal(t, previous.exclusions, next.exclusions)
	require.Equal(t, previous.links, next.links)
	require.Equal(t, previous.linksByID, next.linksByID)

	next.exclusions["extra"] = at
	next.links[0].PrimaryID = "agent-d"
	require.Len(t, previous.exclusions, 1, "the carry shared the exclusions map")
	require.Equal(t, "agent-c", previous.links[0].PrimaryID, "the carry shared the links slice")

	// A registry that read the store keeps what it read, and one with no
	// previous generation stays empty.
	readable := NewRegistry(store)
	readable.carryOverridesFrom(NewRegistry(nil))
	require.Len(t, readable.exclusions, 1)
	first := NewRegistry(flaky)
	first.carryOverridesFrom(nil)
	require.Empty(t, first.exclusions)
	require.NotNil(t, first.exclusions)
}

// An operator split of a node and its agent reaches monitoring's own link:
// once the adapter's registry generation carries the split, the state names
// neither side on the other, and every view of the registry still keeps the
// pair apart although no record links them any more (the node's joined-era
// identity pin included). A relink of the rows joins them in both again,
// and the same request after it splits them again.
func TestMonitorStateHoldsBackAnOperatorSplitNodeAgentLink(t *testing.T) {
	t.Parallel()
	for _, link := range []struct {
		name          string
		cluster       string
		agentHostname string
		machineID     string
	}{
		{"unclustered", "", "pve1", "0123456789abcdef"},
		{"clustered", "lab", "pve1", "0123456789abcdef"},
		{"clustered-agent-fqdn", "lab", "pve1.example", "0123456789abcdef"},
		{"clustered-machine-keyless-agent", "lab", "pve1", ""},
	} {
		for _, request := range []struct {
			name       string
			exclusions func(ids splitRequestIDs) [][2]string
			split      func(ids splitRequestIDs) bool
		}{
			{"report-merge", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.merged, ids.nodeCandidate}, {ids.merged, ids.agentCandidate}}
			}, splitAlways},
			{"unlink-naming-node", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.merged, ids.nodeCandidate}}
			}, splitAlways},
			{"unlink-naming-node-row", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.nodeOwn, ids.agentOwn}}
			}, func(ids splitRequestIDs) bool { return ids.nodeOwn != ids.agentOwn }},
			{"unlink-naming-both-candidates", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.agentCandidate, ids.nodeCandidate}}
			}, splitAlways},
			{"exclusion-naming-only-the-agent", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.merged, ids.agentCandidate}}
			}, func(ids splitRequestIDs) bool { return ids.merged == ids.nodeOwn }},
			{"unrelated-exclusion", func(ids splitRequestIDs) [][2]string {
				return [][2]string{{ids.merged, "agent-00000000deadbeef"}}
			}, func(splitRequestIDs) bool { return false }},
		} {
			t.Run(link.name+"/"+request.name, func(t *testing.T) {
				f := newMonitorSplitFixture(t, link.cluster, link.agentHostname, link.machineID)
				now := time.Now().UTC()
				alone := NewRegistry(nil)
				alone.IngestSnapshot(models.StateSnapshot{LastUpdate: now, Nodes: []models.Node{f.node}})
				nodeAlone := hostRowsByFacet(t, alone.List()).node
				alone = NewRegistry(nil)
				alone.IngestSnapshot(models.StateSnapshot{LastUpdate: now, Hosts: []models.Host{f.host}})
				agentAlone := hostRowsByFacet(t, alone.List()).agent

				f.cycle()
				merged := hostRowsByFacet(t, f.adapter.GetAll())
				nodeLink, agentLink := f.links()
				if merged.joined == "" || nodeLink != f.host.ID || agentLink != f.node.ID {
					t.Fatalf("fixture did not link the node and the agent: rows %+v, node->%q agent->%q", merged, nodeLink, agentLink)
				}
				reportMerge := func() splitRequestIDs {
					t.Helper()
					ids := splitRequestIDs{merged: merged.joined, nodeOwn: nodeAlone, agentOwn: agentAlone}
					for _, target := range f.adapter.currentRegistry().SourceTargets(merged.joined) {
						switch target.Source {
						case SourceProxmox:
							ids.nodeCandidate = target.CandidateID
						case SourceAgent:
							ids.agentCandidate = target.CandidateID
						}
					}
					if ids.nodeCandidate == "" || ids.agentCandidate == "" {
						t.Fatalf("merged %s lists candidates %+v", merged.joined, ids)
					}
					return ids
				}
				record := func(ids splitRequestIDs) {
					t.Helper()
					for _, pair := range request.exclusions(ids) {
						require.NoError(t, f.store.AddExclusion(ResourceExclusion{ResourceA: pair[0], ResourceB: pair[1], CreatedAt: time.Now().UTC()}))
					}
				}
				ids := reportMerge()
				record(ids)
				split := request.split(ids)
				want := nodeAgentRows{joined: merged.joined}
				if split {
					want = nodeAgentRows{node: nodeAlone, agent: agentAlone}
				}

				// The first cycle after a request still reads the decisions
				// of the generation before it (the rebuild ending that cycle
				// loads the request), so the state's links are checked from
				// the second cycle on. Every view is checked every cycle.
				assertCycles := func(step string, cycles int, want nodeAgentRows, linked bool) {
					t.Helper()
					for cycle := 1; cycle <= cycles; cycle++ {
						snapshot := f.cycle()
						listed := f.adapter.GetAll()
						broadcast, ok := f.adapter.CoalesceForPresentation(listed, nil)
						require.True(t, ok)
						rest := NewRegistry(f.store)
						rest.IngestResources(listed)
						restFromSnapshot := NewRegistry(f.store)
						restFromSnapshot.IngestSnapshot(snapshot)
						for view, resources := range map[string][]Resource{
							"monitor":                    listed,
							"broadcast":                  broadcast,
							"rest":                       rest.List(),
							"rest presentation":          rest.ListForPresentation(),
							"rest from snapshot":         restFromSnapshot.List(),
							"rest presentation snapshot": restFromSnapshot.ListForPresentation(),
						} {
							if got := hostRowsByFacet(t, resources); got != want {
								t.Fatalf("%s cycle %d %s: got %+v, want %+v", step, cycle, view, got, want)
							}
						}
						if cycle == 1 {
							continue
						}
						nodeLink, agentLink := f.links()
						if gotLinked := nodeLink != "" || agentLink != ""; gotLinked != linked || (linked && (nodeLink != f.host.ID || agentLink != f.node.ID)) {
							t.Fatalf("%s cycle %d: state links node->%q agent->%q, want linked=%v", step, cycle, nodeLink, agentLink, linked)
						}
						// A report naming the node, before any poll, keeps a
						// split pair apart on its own.
						if !linked {
							report := f.host
							report.NodeLinkSource = "automatic"
							report.LinkedNodeID = f.node.ID
							f.state.UpsertHost(report)
							if nodeLink, agentLink := f.links(); nodeLink != "" || agentLink != "" {
								t.Fatalf("%s cycle %d: a report linked node->%q agent->%q", step, cycle, nodeLink, agentLink)
							}
						}
						for _, resource := range listed {
							if resource.Proxmox != nil && resource.Agent == nil && resource.Proxmox.LinkedAgentID != "" {
								t.Fatalf("%s cycle %d: split node row names agent %q", step, cycle, resource.Proxmox.LinkedAgentID)
							}
						}
					}
				}
				assertCycles("after the request", 3, want, !split)
				if !split {
					return
				}
				// A registry meeting the agent first, which holds its
				// machine-derived ID, with the node naming no agent and the
				// joined-era pins still in the store.
				held := f.state.GetSnapshot()
				withoutHost := held
				withoutHost.Hosts = nil
				for name, snapshot := range map[string]models.StateSnapshot{"with host": held, "without host": withoutHost} {
					agentFirst := NewRegistry(f.store)
					agentFirst.IngestRecords(SourceAgent, []IngestRecord{HostIngestRecord(f.host)})
					agentFirst.IngestSnapshot(snapshot)
					for view, resources := range map[string][]Resource{"list": agentFirst.List(), "presentation": agentFirst.ListForPresentation()} {
						if got := hostRowsByFacet(t, resources); got != want {
							t.Fatalf("agent ingested first, snapshot %s, %s: got %+v, want %+v", name, view, got, want)
						}
					}
				}

				require.NoError(t, f.store.AddLink(ResourceLink{ResourceA: want.agent, ResourceB: want.node, PrimaryID: want.agent, CreatedAt: time.Now().UTC()}))
				assertCycles("after relink", 3, nodeAgentRows{joined: merged.joined}, true)
				reordered := NewRegistry(f.store)
				reordered.IngestRecords(SourceAgent, []IngestRecord{HostIngestRecord(f.host)})
				reordered.IngestSnapshot(f.state.GetSnapshot())
				reordered.PersistIdentityPins()
				assertCycles("after an agent-first rebuild persisted its pins", 2, nodeAgentRows{joined: merged.joined}, true)

				record(reportMerge())
				assertCycles("after splitting again", 3, want, false)
			})
		}
	}
}

// The resource store must take the shared page cache bound instead of a
// private 64 MB cache held outside the Go heap (#1803).
func TestSQLiteResourceStoreUsesSharedPageCacheBound(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assertSharedPageCacheBound(t, "unified resources", store.db)
}

func assertSharedPageCacheBound(t *testing.T, name string, conn interface {
	QueryRow(query string, args ...any) *sql.Row
}) {
	t.Helper()
	var size int
	if err := conn.QueryRow(`PRAGMA cache_size`).Scan(&size); err != nil {
		t.Fatalf("%s: read cache_size: %v", name, err)
	}
	if size != -pdb.MaxPageCacheKiB {
		t.Fatalf("%s: cache_size = %d, want %d from pdb.PageCachePragma", name, size, -pdb.MaxPageCacheKiB)
	}
}

func TestLastResourceStatesReadsNewestTransitionAcrossStores(t *testing.T) {
	t.Parallel()
	sqlite, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	at := time.Date(2026, 10, 29, 3, 0, 0, 0, time.UTC)
	changes := []ResourceChange{
		{ResourceID: "vm-a", ObservedAt: at, Kind: ChangeStateTransition, From: "absent", To: "online"},
		{ResourceID: "vm-a", ObservedAt: at.Add(2 * time.Minute), Kind: ChangeStateTransition, From: "online", To: "offline"},
		{ResourceID: "vm-a", ObservedAt: at.Add(3 * time.Minute), Kind: ChangeAlertFired},
		{ResourceID: "vm-b", ObservedAt: at, Kind: ChangeAlertFired},
		{ResourceID: "vm-c", ObservedAt: at, Kind: ChangeStateTransition, From: "online", To: "absent"},
		// Equal times: the greater change ID wins in both stores.
		{ID: "z", ResourceID: "vm-d", ObservedAt: at, Kind: ChangeStateTransition, From: "absent", To: "online"},
		{ID: "a", ResourceID: "vm-d", ObservedAt: at, Kind: ChangeStateTransition, From: "online", To: "absent"},
	}
	for name, store := range map[string]ResourceStore{"sqlite": sqlite, "memory": NewMemoryStore()} {
		for i, change := range changes {
			if change.ID == "" {
				change.ID = fmt.Sprintf("%s-%d", name, i)
			} else {
				change.ID = name + "-" + change.ID
			}
			if err := store.RecordChange(change); err != nil {
				t.Fatalf("%s RecordChange: %v", name, err)
			}
		}
		states, err := store.(lastResourceStateReader).LastResourceStates()
		if err != nil {
			t.Fatalf("%s LastResourceStates: %v", name, err)
		}
		want := map[string]string{"vm-a": "offline", "vm-b": "", "vm-c": "absent", "vm-d": "online"}
		if !reflect.DeepEqual(states, want) {
			t.Fatalf("%s last resource states = %v, want %v", name, states, want)
		}
	}

	// Stored timestamps mix text formats; newest is the later instant, not
	// the greater string.
	if _, err := sqlite.db.Exec(`INSERT INTO resource_changes (id, canonical_id, observed_at, kind, from_state, to_state, source_type, confidence) VALUES (?, ?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?, ?)`,
		"legacy-old", "vm-e", "2026-10-29T03:00:00Z", string(ChangeStateTransition), "online", "offline", string(SourcePulseDiff), string(ConfidenceHigh),
		"current-new", "vm-e", "2026-10-29 04:00:00 +0000 UTC", string(ChangeStateTransition), "offline", "online", string(SourcePulseDiff), string(ConfidenceHigh)); err != nil {
		t.Fatalf("insert mixed-format rows: %v", err)
	}
	states, err := sqlite.LastResourceStates()
	if err != nil {
		t.Fatalf("LastResourceStates: %v", err)
	}
	if states["vm-e"] != "online" {
		t.Fatalf("vm-e last state = %q, want online from the later instant", states["vm-e"])
	}
}

func TestSoftwareUpdatesGuestHistoryStorage(t *testing.T) {
	db, err := NewSQLiteResourceStore(t.TempDir(), "stage")
	require.NoError(t, err)
	defer db.Close()
	var count int
	require.NoError(t, db.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='proxmox_guest_identity'").Scan(&count))
	want := featurerelease.ProxmoxGuestHistory()
	require.Equal(t, want, count == 1)
	require.Equal(t, want, NewRegistry(db).guestHistory != nil)
	require.Equal(t, want, NewRegistry(NewMemoryStore()).guestHistory != nil)
}

// Stored times are compared as text, so a bound given in the server's local
// zone must select the same instants as one given in UTC.
func TestSQLiteStoreTimeBoundsIgnoreCallerTimeZone(t *testing.T) {
	t.Parallel()
	store, err := NewSQLiteResourceStore(t.TempDir(), "default")
	if err != nil {
		t.Fatalf("NewSQLiteResourceStore: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	for id, age := range map[string]time.Duration{"recent": time.Hour, "old": 10 * time.Hour} {
		if err := store.RecordChange(ResourceChange{ID: id, ObservedAt: now.Add(-age), ResourceID: "vm:100", Kind: ChangeStateTransition, SourceType: SourcePulseDiff, Confidence: ConfidenceHigh}); err != nil {
			t.Fatalf("RecordChange(%s): %v", id, err)
		}
		if err := store.RecordActionAudit(ActionAuditRecord{ID: id, CreatedAt: now.Add(-age), UpdatedAt: now.Add(-age), State: ActionStateCompleted, Request: ActionRequest{RequestID: id, ResourceID: "vm:100", CapabilityName: "restart", Reason: "test", RequestedBy: "agent:test"}, Plan: ActionPlan{ActionID: id}}); err != nil {
			t.Fatalf("RecordActionAudit(%s): %v", id, err)
		}
		if err := store.RecordExportAudit(ExportAuditRecord{ID: id, Timestamp: now.Add(-age), Actor: "tester", Decision: ExportAllowed, Destination: "local"}); err != nil {
			t.Fatalf("RecordExportAudit(%s): %v", id, err)
		}
	}

	for _, zone := range []*time.Location{time.UTC, time.FixedZone("east", 10*3600), time.FixedZone("west", -8*3600)} {
		since := now.Add(-6 * time.Hour).In(zone)
		for _, resourceID := range []string{"vm:100", ""} {
			changes, err := store.GetRecentChanges(resourceID, since, 0)
			if err != nil {
				t.Fatalf("GetRecentChanges: %v", err)
			}
			if len(changes) != 1 || changes[0].ID != "recent" {
				t.Errorf("%s: changes for %q = %+v, want only the recent one", zone, resourceID, changes)
			}
		}
		if count, err := store.CountRecentChanges("vm:100", since); err != nil || count != 1 {
			t.Errorf("%s: change count = %d (%v), want 1", zone, count, err)
		}
		before := now.Add(-6 * time.Hour).In(zone)
		older, err := store.GetRecentChangesFiltered("vm:100", time.Time{}, 0, ResourceChangeFilters{ObservedBefore: &before})
		if err != nil || len(older) != 1 || older[0].ID != "old" {
			t.Errorf("%s: changes before the bound = %+v (%v), want only the old one", zone, older, err)
		}
		if audits, err := store.GetActionAudits("", since, 0); err != nil || len(audits) != 1 {
			t.Errorf("%s: action audits = %d (%v), want 1", zone, len(audits), err)
		}
		if exports, err := store.GetExportAudits(since, 0); err != nil || len(exports) != 1 {
			t.Errorf("%s: export audits = %d (%v), want 1", zone, len(exports), err)
		}
	}
}
