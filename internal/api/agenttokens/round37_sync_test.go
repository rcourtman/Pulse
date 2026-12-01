package agenttokens

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

type r37BaseFS struct{}

func (r37BaseFS) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (r37BaseFS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (r37BaseFS) CreateTemp(dir, pattern string) (config.TemporaryFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (r37BaseFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }
func (r37BaseFS) Remove(name string) error                     { return os.Remove(name) }
func (r37BaseFS) Rename(oldpath, newpath string) error         { return os.Rename(oldpath, newpath) }
func (r37BaseFS) Stat(name string) (os.FileInfo, error)        { return os.Stat(name) }
func (r37BaseFS) Lstat(name string) (os.FileInfo, error)       { return os.Lstat(name) }

type r37SyncDirFailFS struct {
	config.FileSystem
	failSyncDir atomic.Bool
}

func (f *r37SyncDirFailFS) SyncDir(dir string) error {
	if f.failSyncDir.Load() {
		return errors.New("injected action-runner syncDir failure")
	}
	return nil
}

type r37RecordingPromotion struct {
	committed    bool
	rolledBack   bool
	failedClosed bool
}

func (p *r37RecordingPromotion) Commit() bool { p.committed = true; return true }
func (p *r37RecordingPromotion) Rollback()    { p.rolledBack = true }
func (p *r37RecordingPromotion) FailClosed()  { p.failedClosed = true }

func TestRound37_ActionRunnerActivateDurablePublishSyncErrorKeepsMemoryAlignedAndFailsClosed(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	syncFS := &r37SyncDirFailFS{FileSystem: r37BaseFS{}}
	p.SetFileSystem(syncFS)

	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	issued, err := IssueActionRunnerAndPersistDetailed(cfg, p, ActionRunnerIssueOptions{
		TokenName:   "runner-r37",
		OrgID:       "default",
		OwnerUserID: "admin",
		AgentID:     "agent-r37-1",
		Hostname:    "host-r37-1",
	})
	if err != nil {
		t.Fatalf("IssueActionRunnerAndPersistDetailed: %v", err)
	}

	syncFS.failSyncDir.Store(true)
	promo := &r37RecordingPromotion{}
	_, _, indeterminate, actErr := ActivateActionRunnerAndPersistWithPromotion(
		cfg, p, issued.Record.ID, "agent-r37-1", "host-r37-1",
		func() (ActionRunnerPromotionTransaction, bool) {
			return promo, true
		},
	)
	if !errors.Is(actErr, ErrActionRunnerActivationIndeterminate) || !indeterminate {
		t.Fatalf("expected indeterminate error on post-rename dir sync failure, got indet=%v err=%v", indeterminate, actErr)
	}
	if !promo.failedClosed || promo.rolledBack {
		t.Fatalf("expected FailClosed (not Rollback) after durable publish sync failure: %+v", promo)
	}
	// In-memory record must stay activated (pending flag cleared, matching published disk file).
	foundActive := false
	for _, tok := range cfg.APITokens {
		if tok.ID == issued.Record.ID && tok.Metadata[ActionRunnerActivationPendingMetadataKey] == "" {
			foundActive = true
		}
	}
	if !foundActive {
		t.Fatalf("expected activated action-runner token to remain active in memory after durable publish sync error: %+v", cfg.APITokens)
	}
}

func TestRound39_ActionRunnerPromotionRejectsShadowedHash(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}

	issued, err := IssueActionRunnerAndPersistDetailed(cfg, p, ActionRunnerIssueOptions{
		TokenName:   "runner-r39",
		OrgID:       "default",
		OwnerUserID: "admin",
		AgentID:     "agent-r39-1",
		Hostname:    "host-r39-1",
	})
	if err != nil {
		t.Fatalf("IssueActionRunnerAndPersistDetailed: %v", err)
	}

	// Prepend a shadowing record with identical hash and different ID.
	shadow := issued.Record.Clone()
	shadow.ID = "shadow-runner-id"
	cfg.APITokens = append([]config.APITokenRecord{shadow}, cfg.APITokens...)

	promo := &r37RecordingPromotion{}
	if _, _, _, err := ActivateActionRunnerAndPersistWithPromotionForHash(
		cfg, p, issued.Record.ID, issued.Record.Hash, "agent-r39-1", "host-r39-1",
		func() (ActionRunnerPromotionTransaction, bool) { return promo, true },
	); err == nil {
		t.Fatal("expected ActivateActionRunnerAndPersistWithPromotionForHash to reject shadowed hash")
	}
	if _, _, _, err := ActivateActionRunnerAndPersist(cfg, p, issued.Record.ID, "agent-r39-1", "host-r39-1"); err == nil {
		t.Fatal("expected ActivateActionRunnerAndPersist without expectedHash to reject shadowed hash")
	}
}

// Round 41 Medium #3 regression: CancelPendingActionRunnerAndPersistForHash
// must apply first-matching-hash and reject a shadowed pending record.
func TestRound41_CancelPendingActionRunnerRejectsShadowedHash(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawTok := "r41-shadow-cancel-runner-0123456789abcdef"
	pending, err := config.NewAPITokenRecord(rawTok, "runner-pending-old", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	pending.OrgID = "org-a"
	pending.OrgIDs = []string{"org-a"}
	pending.CreatedAt = time.Now().UTC().Add(-2 * time.Hour)
	pending.Metadata = map[string]string{
		RuntimeRoleMetadataKey:                   CredentialKindActionRunner,
		ActionCapabilityMetadataKey:              ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey:          ActionBindingVersion,
		ActionRunnerActivationPendingMetadataKey: "true",
		"bound_agent_id":                         "agent-1",
		"bound_hostname":                         "node-1",
	}
	shadow := pending.Clone()
	shadow.ID = "runner-shadow-newer"
	shadow.Scopes = []string{config.ScopeMonitoringRead}
	shadow.Metadata = nil
	shadow.CreatedAt = time.Now().UTC()

	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*pending, shadow},
	}
	cfg.SortAPITokens()
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	if removed, err := CancelPendingActionRunnerAndPersistForHash(cfg, p, pending.ID, pending.Hash, "org-a", "agent-1", "node-1"); err == nil || removed != nil {
		t.Fatalf("expected shadowed pending cancel rejected, got removed=%+v err=%v", removed, err)
	}
}

// Round 42 High #3 regression: action runner rotation with two active
// predecessor credentials sharing the same ID and different hashes must pin
// and revoke BOTH exact (id, hash) pairs on activation.
func TestRound42_ActionRunnerRotationRevokesBothSameIDPredecessors(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	pred1, err := config.NewAPITokenRecord("r42-pred-one-0123456789abcdef0123", "pred-1", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("pred1: %v", err)
	}
	pred2, err := config.NewAPITokenRecord("r42-pred-two-0123456789abcdef0123", "pred-2", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("pred2: %v", err)
	}
	pred2.ID = pred1.ID
	for _, r := range []*config.APITokenRecord{pred1, pred2} {
		r.OrgID = "org-a"
		r.OrgIDs = []string{"org-a"}
		r.Metadata = map[string]string{
			RuntimeRoleMetadataKey:          CredentialKindActionRunner,
			ActionCapabilityMetadataKey:     ActionCapabilityTypedV1,
			ActionBindingVersionMetadataKey: ActionBindingVersion,
			"bound_agent_id":                "agent-r42",
			"bound_hostname":                "node-r42",
		}
	}
	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*pred1, *pred2},
	}
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("seed predecessors: %v", err)
	}

	_, issuedRec, err := IssueActionRunnerAndPersist(cfg, p, ActionRunnerIssueOptions{
		OrgID:       "org-a",
		AgentID:     "agent-r42",
		Hostname:    "node-r42",
		OwnerUserID: "admin",
	})
	if err != nil {
		t.Fatalf("IssueActionRunnerAndPersist: %v", err)
	}

	_, revoked, _, err := ActivateActionRunnerAndPersist(
		cfg, p, issuedRec.ID, "agent-r42", "node-r42",
	)
	if err != nil {
		t.Fatalf("ActivateActionRunnerAndPersist: %v", err)
	}
	if len(revoked) != 2 {
		t.Fatalf("expected both same-ID predecessors revoked, got %d", len(revoked))
	}
	if len(cfg.APITokens) != 1 || cfg.APITokens[0].ID != issuedRec.ID {
		t.Fatalf("expected only activated replacement left in inventory, got %+v", cfg.APITokens)
	}
}

// Round 43 High #2 regression: action runner issuance, pending removal,
// activation, and cancellation must all use GetBoundOrgs() (OrgIDs precedence)
// consistently with authentication.
func TestRound43_ActionRunnerOrgIDsBindingConsistencyAcrossIssueActivateAndCancel(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	// 1) Active predecessor bound ONLY through OrgIDs (empty scalar OrgID).
	listOnlyPred, err := config.NewAPITokenRecord("r43-list-only-pred-0123456789abcde", "list-only-pred", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("listOnlyPred: %v", err)
	}
	listOnlyPred.OrgID = ""
	listOnlyPred.OrgIDs = []string{"org-a"}
	listOnlyPred.Metadata = map[string]string{
		RuntimeRoleMetadataKey:          CredentialKindActionRunner,
		ActionCapabilityMetadataKey:     ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey: ActionBindingVersion,
		"bound_agent_id":                "agent-r43",
		"bound_hostname":                "node-r43",
	}

	// 2) Pending record whose scalar OrgID names org-a, but authoritative OrgIDs names org-b.
	otherOrgPending, err := config.NewAPITokenRecord("r43-other-org-pend-0123456789abcde", "other-org-pending", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("otherOrgPending: %v", err)
	}
	otherOrgPending.OrgID = "org-a"
	otherOrgPending.OrgIDs = []string{"org-b"}
	otherOrgPending.Metadata = map[string]string{
		RuntimeRoleMetadataKey:                   CredentialKindActionRunner,
		ActionCapabilityMetadataKey:              ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey:          ActionBindingVersion,
		ActionRunnerActivationPendingMetadataKey: "true",
		"bound_agent_id":                         "agent-r43",
		"bound_hostname":                         "node-r43",
	}

	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*listOnlyPred, *otherOrgPending},
	}
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("seed tokens: %v", err)
	}

	_, issuedRec, err := IssueActionRunnerAndPersist(cfg, p, ActionRunnerIssueOptions{
		OrgID:       "org-a",
		AgentID:     "agent-r43",
		Hostname:    "node-r43",
		OwnerUserID: "admin",
	})
	if err != nil {
		t.Fatalf("IssueActionRunnerAndPersist: %v", err)
	}

	// Confirm org-b's pending record (with stale scalar OrgID="org-a") was NOT removed.
	foundOtherOrg := false
	for _, tok := range cfg.APITokens {
		if tok.ID == otherOrgPending.ID {
			foundOtherOrg = true
		}
	}
	if !foundOtherOrg {
		t.Fatal("issuance for org-a deleted pending record authoritatively bound to org-b via OrgIDs")
	}

	// Activating replacement must revoke the list-only active predecessor.
	_, revoked, _, err := ActivateActionRunnerAndPersist(cfg, p, issuedRec.ID, "agent-r43", "node-r43")
	if err != nil {
		t.Fatalf("ActivateActionRunnerAndPersist: %v", err)
	}
	if len(revoked) != 1 || revoked[0].ID != listOnlyPred.ID {
		t.Fatalf("expected OrgIDs-only predecessor %q revoked, got %+v", listOnlyPred.ID, revoked)
	}

	// 3) Pending record bound ONLY via OrgIDs (empty scalar OrgID) must cancel cleanly.
	listOnlyPending, err := config.NewAPITokenRecord("r43-list-only-pend-0123456789abcde", "list-only-pending", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("listOnlyPending: %v", err)
	}
	listOnlyPending.OrgID = ""
	listOnlyPending.OrgIDs = []string{"org-a"}
	listOnlyPending.Metadata = map[string]string{
		RuntimeRoleMetadataKey:                   CredentialKindActionRunner,
		ActionCapabilityMetadataKey:              ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey:          ActionBindingVersion,
		ActionRunnerActivationPendingMetadataKey: "true",
		"bound_agent_id":                         "agent-r43",
		"bound_hostname":                         "node-r43",
	}
	cfg.APITokens = append(cfg.APITokens, *listOnlyPending)
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("save listOnlyPending: %v", err)
	}
	removed, err := CancelPendingActionRunnerAndPersistForHash(cfg, p, listOnlyPending.ID, listOnlyPending.Hash, "org-a", "agent-r43", "node-r43")
	if err != nil {
		t.Fatalf("CancelPendingActionRunnerAndPersistForHash rejected OrgIDs-only binding: %v", err)
	}
	if removed == nil || removed.ID != listOnlyPending.ID {
		t.Fatalf("expected listOnlyPending cancelled, got %+v", removed)
	}
}

// Round 44 High #1 & Low #1 regression:
//  1. Activating a replacement fails closed with ErrActionRunnerAmbiguousCredential
//     when a surviving record shares a revoked predecessor's hash.
//  2. Cancelling a pending runner credential with a duplicate hash returns
//     ErrActionRunnerAmbiguousCredential without mutating inventory.
func TestRound44_RunnerActivationAndPendingCancelRejectAmbiguousDuplicateHashes(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)

	pred, err := config.NewAPITokenRecord("r44-pred-shared-hash-0123456789abc", "pred", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("pred: %v", err)
	}
	pred.OrgID = "org-a"
	pred.OrgIDs = []string{"org-a"}
	pred.Metadata = map[string]string{
		RuntimeRoleMetadataKey:          CredentialKindActionRunner,
		ActionCapabilityMetadataKey:     ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey: ActionBindingVersion,
		"bound_agent_id":                "agent-r44",
		"bound_hostname":                "node-r44",
	}

	// Unrelated surviving record carrying the exact same Hash as pred.
	survivor := pred.Clone()
	survivor.ID = "unrelated-same-hash-survivor"
	survivor.Scopes = []string{config.ScopeMonitoringRead}
	survivor.Metadata = nil

	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*pred, survivor},
	}
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("seed tokens: %v", err)
	}

	_, issuedRec, err := IssueActionRunnerAndPersist(cfg, p, ActionRunnerIssueOptions{
		OrgID:       "org-a",
		AgentID:     "agent-r44",
		Hostname:    "node-r44",
		OwnerUserID: "admin",
	})
	if err != nil {
		t.Fatalf("IssueActionRunnerAndPersist: %v", err)
	}

	_, _, _, actErr := ActivateActionRunnerAndPersist(cfg, p, issuedRec.ID, "agent-r44", "node-r44")
	if !errors.Is(actErr, ErrActionRunnerAmbiguousCredential) {
		t.Fatalf("expected ErrActionRunnerAmbiguousCredential on surviving predecessor hash, got %v", actErr)
	}

	// Duplicate hash on pending credential itself -> CancelPending returns ErrActionRunnerAmbiguousCredential.
	dupPending := issuedRec.Clone()
	dupPending.ID = "dup-pending-same-hash"
	dupPending.Scopes = []string{config.ScopeMonitoringRead}
	dupPending.Metadata = nil
	cfg.APITokens = append(cfg.APITokens, dupPending)
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("save dupPending: %v", err)
	}
	beforeCount := len(cfg.APITokens)
	_, cancelErr := CancelPendingActionRunnerAndPersistForHash(cfg, p, issuedRec.ID, issuedRec.Hash, "org-a", "agent-r44", "node-r44")
	if !errors.Is(cancelErr, ErrActionRunnerAmbiguousCredential) {
		t.Fatalf("expected ErrActionRunnerAmbiguousCredential on duplicate pending hash, got %v", cancelErr)
	}
	if len(cfg.APITokens) != beforeCount {
		t.Fatalf("ambiguous pending cancel mutated inventory: before=%d after=%d", beforeCount, len(cfg.APITokens))
	}
}

// Round 46 High #4: Reissuing an action runner credential must fail closed if
// dropping a pending predecessor would expose a surviving record with the same hash.
func TestRound46_IssueActionRunnerRefusesShadowedPendingHashSurvivor(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := config.NewConfigPersistence(dir)
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}

	first, err := IssueActionRunnerAndPersistDetailed(cfg, p, ActionRunnerIssueOptions{
		TokenName: "runner-first",
		OrgID:     "org-a",
		AgentID:   "agent-r46-shadow",
		Hostname:  "node-r46-shadow",
	})
	if err != nil {
		t.Fatalf("first issue: %v", err)
	}
	// Inject an unrelated surviving record sharing the pending runner's hash.
	shadowed := config.APITokenRecord{
		ID:     "tok-survivor-shadowed",
		Name:   "survivor-other-role",
		Hash:   first.Record.Hash,
		Scopes: []string{config.ScopeWildcard},
		OrgIDs: []string{"org-other"},
	}
	cfg.APITokens = append(cfg.APITokens, shadowed)
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	beforeCount := len(cfg.APITokens)

	_, err = IssueActionRunnerAndPersistDetailed(cfg, p, ActionRunnerIssueOptions{
		TokenName: "runner-second",
		OrgID:     "org-a",
		AgentID:   "agent-r46-shadow",
		Hostname:  "node-r46-shadow",
	})
	if !errors.Is(err, ErrActionRunnerAmbiguousCredential) {
		t.Fatalf("expected ErrActionRunnerAmbiguousCredential when survivor shares dropped pending hash, got %v", err)
	}
	if len(cfg.APITokens) != beforeCount {
		t.Fatalf("expected inventory preserved on refusal, before=%d after=%d", beforeCount, len(cfg.APITokens))
	}
}
