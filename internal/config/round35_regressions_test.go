package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"time"
)

type round35SyncCountingTempFile struct {
	TemporaryFile
	syncCount *atomic.Int32
}

func (f *round35SyncCountingTempFile) Sync() error {
	f.syncCount.Add(1)
	if syncer, ok := f.TemporaryFile.(interface{ Sync() error }); ok {
		return syncer.Sync()
	}
	return nil
}

type round35SyncCountingFS struct {
	defaultFileSystem
	createTempCount atomic.Int32
	syncCount       atomic.Int32
}

func (fs *round35SyncCountingFS) CreateTemp(dir, pattern string) (TemporaryFile, error) {
	fs.createTempCount.Add(1)
	tf, err := fs.defaultFileSystem.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &round35SyncCountingTempFile{TemporaryFile: tf, syncCount: &fs.syncCount}, nil
}

func TestRound35_HostMetadataColdStartReadErrorAndJSONNullFailClosed(t *testing.T) {
	t.Parallel()
	t.Run("CorruptOnColdStartFailsClosedUntilRepaired", func(t *testing.T) {
		dir := t.TempDir()
		metaPath := filepath.Join(dir, "host_metadata.json")
		if err := os.WriteFile(metaPath, []byte("{corrupt"), 0o600); err != nil {
			t.Fatalf("seed corrupt host_metadata.json: %v", err)
		}

		store := NewHostMetadataStore(dir, nil)
		if _, err := store.GetChecked("host-1"); err == nil {
			t.Fatalf("expected GetChecked to fail closed after cold-start read error")
		}
		if !store.IsInstallTokenSuperseded("host-1", "tok-1", "hash-1") {
			t.Fatalf("expected IsInstallTokenSuperseded to fail closed (true) after cold-start read error")
		}

		// Repair the file and verify recovery clears loadErr.
		if err := os.WriteFile(metaPath, []byte("{}"), 0o600); err != nil {
			t.Fatalf("repair host_metadata.json: %v", err)
		}
		meta, err := store.GetChecked("host-1")
		if err != nil || meta != nil {
			t.Fatalf("expected clean read after repair: meta=%v err=%v", meta, err)
		}
		if store.IsInstallTokenSuperseded("host-1", "tok-1", "hash-1") {
			t.Fatalf("expected IsInstallTokenSuperseded=false after repair")
		}
	})

	t.Run("JSONNullRejectedWithoutNilMapPanic", func(t *testing.T) {
		dir := t.TempDir()
		metaPath := filepath.Join(dir, "host_metadata.json")
		if err := os.WriteFile(metaPath, []byte("null"), 0o600); err != nil {
			t.Fatalf("seed null host_metadata.json: %v", err)
		}

		store := NewHostMetadataStore(dir, nil)
		if _, err := store.GetChecked("host-1"); err == nil {
			t.Fatalf("expected GetChecked to reject JSON null")
		}
		if !store.IsInstallTokenSuperseded("host-1", "tok-1", "hash-1") {
			t.Fatalf("expected IsInstallTokenSuperseded=true on JSON null")
		}
		if err := store.Set("host-1", &HostMetadata{ID: "host-1", Description: "test"}); err == nil {
			t.Fatalf("expected Set to return error instead of panicking on JSON null")
		}
	})
}

func TestRound35_HostMetadataCommandOverrideUsesDurableAtomicWriter(t *testing.T) {
	dir := t.TempDir()
	countingFS := &round35SyncCountingFS{}
	store := NewHostMetadataStore(dir, countingFS)

	enabled := true
	if superseded, err := store.BeginInstallTokenCommandsEnablePendingAuth("host-durable", enabled, "tok-1", "hash-1"); err != nil || superseded {
		t.Fatalf("begin pending enable: superseded=%v err=%v", superseded, err)
	}
	beforeTemp := countingFS.createTempCount.Load()
	beforeSync := countingFS.syncCount.Load()

	disabled := false
	if err := store.SetCommandsEnabledPendingAuthForToken("host-durable", &disabled, false, "", ""); err != nil {
		t.Fatalf("override commands enabled: %v", err)
	}
	if countingFS.createTempCount.Load() <= beforeTemp {
		t.Fatalf("expected durable atomic CreateTemp on command override")
	}
	if countingFS.syncCount.Load() <= beforeSync {
		t.Fatalf("expected durable file Sync on command override")
	}
	if !store.IsInstallTokenSuperseded("host-durable", "tok-1", "hash-1") {
		t.Fatalf("expected overridden install token to be recorded as superseded")
	}
}

func TestRound35_RootTokenRepairNotReFencedByStaleMarkerRead(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	marker := rootTokensRollbackFailedMarkerPath(dir)
	if err := writeConfigFileAtomicDurable(defaultFileSystem{}, marker, []byte("rollback_failed\n"), 0o600); err != nil {
		t.Fatalf("seed durable rollback-failed marker: %v", err)
	}

	enteredStat := make(chan struct{})
	releaseStat := make(chan struct{})
	var hooked atomic.Bool
	prevHook := testHookAfterRootTokensMarkerStat
	testHookAfterRootTokensMarkerStat = func(observedDir string) {
		if observedDir == dir && hooked.CompareAndSwap(false, true) {
			close(enteredStat)
			<-releaseStat
		}
	}
	t.Cleanup(func() {
		testHookAfterRootTokensMarkerStat = prevHook
	})

	type statusRes struct {
		pending        bool
		rollbackFailed bool
	}
	done := make(chan statusRes, 1)
	go func() {
		_, pending, rollbackFailed, _ := p.rootTokensImportStatus()
		done <- statusRes{pending: pending, rollbackFailed: rollbackFailed}
	}()

	select {
	case <-enteredStat:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for paused status reader")
	}

	tok, err := NewAPITokenRecord("repaired-root-token.12345678", "Repaired", []string{ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	if err := p.SaveAPITokensReplaceInventory([]APITokenRecord{*tok}); err != nil {
		t.Fatalf("repair SaveAPITokensReplaceInventory: %v", err)
	}

	close(releaseStat)
	select {
	case res := <-done:
		if res.pending || res.rollbackFailed {
			t.Fatalf("paused reader re-latched stale rollback marker after repair: pending=%v rollbackFailed=%v", res.pending, res.rollbackFailed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for status reader completion")
	}

	if p.HasRootTokensImportRollbackFailed() {
		t.Fatalf("expected HasRootTokensImportRollbackFailed()=false after repair")
	}
}

func TestRound36_HostMetadataPostRenameDirSyncFailureKeepsHandlesConsistent(t *testing.T) {
	dir := t.TempDir()
	store1 := NewHostMetadataStore(dir, nil)
	store2 := NewHostMetadataStore(dir, nil)

	enabled := true
	if superseded, err := store1.BeginInstallTokenCommandsEnablePendingAuth("host-sync", enabled, "tok-sync", "hash-sync"); err != nil || superseded {
		t.Fatalf("begin pending enable: superseded=%v err=%v", superseded, err)
	}
	if _, err := store2.GetChecked("host-sync"); err != nil {
		t.Fatalf("store2 initial refresh: %v", err)
	}

	prevHook := testHookSyncDir
	testHookSyncDir = func(targetDir string) error {
		if filepath.Clean(targetDir) == filepath.Clean(dir) {
			return errors.New("injected post-rename dir sync failure")
		}
		return nil
	}
	t.Cleanup(func() { testHookSyncDir = prevHook })

	disabled := false
	err := store1.SetCommandsEnabledPendingAuthForToken("host-sync", &disabled, false, "", "")
	var syncErr *DurablePublishSyncError
	if !errors.As(err, &syncErr) {
		t.Fatalf("expected DurablePublishSyncError on post-rename dir sync failure, got %v", err)
	}

	// All handles (writer, pre-existing sibling, and fresh handle) must agree
	// on the published policy instead of enforcing two split versions.
	testHookSyncDir = nil
	store3 := NewHostMetadataStore(dir, nil)
	for name, st := range map[string]*HostMetadataStore{"store1": store1, "store2": store2, "store3": store3} {
		meta, getErr := st.GetChecked("host-sync")
		if getErr != nil || meta == nil || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
			t.Fatalf("%s diverged after post-rename sync failure: meta=%+v err=%v", name, meta, getErr)
		}
		if !st.IsInstallTokenSuperseded("host-sync", "tok-sync", "hash-sync") {
			t.Fatalf("%s missed superseded token pin after post-rename sync failure", name)
		}
	}
}

func TestRound36_HostMetadataNullEntryFailsClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	metaPath := filepath.Join(dir, "host_metadata.json")
	if err := os.WriteFile(metaPath, []byte(`{"host-1":null}`), 0o600); err != nil {
		t.Fatalf("seed null host entry: %v", err)
	}

	store := NewHostMetadataStore(dir, nil)
	if _, err := store.GetChecked("host-1"); err == nil {
		t.Fatalf("expected GetChecked to fail closed on null per-host entry")
	}
	if !store.IsInstallTokenSuperseded("host-1", "tok-1", "hash-1") {
		t.Fatalf("expected IsInstallTokenSuperseded to fail closed (true) on null per-host entry")
	}

	// Also verify refresh path rejects null per-host entry.
	if err := os.WriteFile(metaPath, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write valid empty host metadata: %v", err)
	}
	s1 := NewHostMetadataStore(dir, nil)
	s2 := NewHostMetadataStore(dir, nil)
	if err := s1.Set("host-1", &HostMetadata{ID: "host-1", Description: "ok"}); err != nil {
		t.Fatalf("s1 set: %v", err)
	}
	if err := os.WriteFile(metaPath, []byte(`{"host-1":null}`), 0o600); err != nil {
		t.Fatalf("corrupt host_metadata.json with null entry before refresh: %v", err)
	}
	if _, err := s2.GetChecked("host-1"); err == nil {
		t.Fatalf("expected s2 refresh GetChecked to reject null per-host entry")
	}
	if !s2.IsInstallTokenSuperseded("host-1", "tok-1", "hash-1") {
		t.Fatalf("expected s2 refresh IsInstallTokenSuperseded to fail closed (true) on null per-host entry")
	}
}

func TestRound36_APITokensMalformedRejectedAndLegacyEmptyAccepted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	tokensFile := filepath.Join(dir, "api_tokens.json")
	if err := os.WriteFile(tokensFile, []byte(`{"bad":true}`), 0o600); err != nil {
		t.Fatalf("seed object api_tokens.json: %v", err)
	}
	if _, err := p.LoadAPITokens(); err == nil {
		t.Fatalf("expected LoadAPITokens to reject JSON object inventory")
	}
	raw, err := os.ReadFile(tokensFile)
	if err != nil || string(raw) != `{"bad":true}` {
		t.Fatalf("malformed api_tokens.json must be preserved untouched for repair: raw=%q err=%v", string(raw), err)
	}

	for _, payload := range []string{"[]", "null"} {
		if err := os.WriteFile(tokensFile, []byte(payload), 0o600); err != nil {
			t.Fatalf("seed %s api_tokens.json: %v", payload, err)
		}
		tokens, err := p.LoadAPITokens()
		if err != nil || tokens == nil || len(tokens) != 0 {
			t.Fatalf("expected %s to load as non-nil empty slice: tokens=%#v err=%v", payload, tokens, err)
		}
	}
}

// Medium #6 regression: HostMetadataStore.Delete and ReplaceAll must roll back
// in-memory mutations on any pre-publication failure so GetChecked continues to
// match the durable on-disk state.
func TestRound37_HostMetadataDeleteAndReplaceAllRollbackOnPrePublishFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := NewHostMetadataStore(dir, nil)
	if err := store.Set("host-1", &HostMetadata{ID: "host-1", CustomURL: "https://host-1.local"}); err != nil {
		t.Fatalf("seed host-1: %v", err)
	}

	// Make directory read-only so CreateTemp fails before rename/publish.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod ro: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := store.Delete("host-1"); err == nil {
		t.Fatal("expected Delete to fail on read-only dir")
	}
	meta, err := store.GetChecked("host-1")
	if err != nil || meta == nil || meta.CustomURL != "https://host-1.local" {
		t.Fatalf("Delete failed pre-publish but did not roll back memory: meta=%+v err=%v", meta, err)
	}

	if err := store.ReplaceAll(map[string]*HostMetadata{
		"host-2": {ID: "host-2", CustomURL: "https://host-2.local"},
	}); err == nil {
		t.Fatal("expected ReplaceAll to fail on read-only dir")
	}
	meta, err = store.GetChecked("host-1")
	if err != nil || meta == nil || meta.CustomURL != "https://host-1.local" {
		t.Fatalf("ReplaceAll failed pre-publish but did not roll back host-1: meta=%+v err=%v", meta, err)
	}
	meta2, err := store.GetChecked("host-2")
	if err != nil || meta2 != nil {
		t.Fatalf("ReplaceAll failed pre-publish but retained unpublished host-2: meta=%+v err=%v", meta2, err)
	}
}

// High #3 regression: a retired tenant Config passed to
// SyncPendingRootImportTokensAlreadyLocked must NOT clear the active tenant
// directory's pending import fence.
func TestRound38_RetiredTenantConfigCannotClearActiveTenantImportFence(t *testing.T) {
	baseDir := t.TempDir()
	orgID := "tenant-r38-retired"
	mtp := NewMultiTenantPersistence(baseDir)
	tenantP, err := mtp.GetPersistence(orgID)
	if err != nil {
		t.Fatalf("GetPersistence tenant: %v", err)
	}

	rawOld := "r38-old-tenant-tok-0123456789abcdef0123"
	oldRec, err := NewAPITokenRecord(rawOld, "old", []string{ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord old: %v", err)
	}
	if err := tenantP.SaveAPITokens([]APITokenRecord{*oldRec}); err != nil {
		t.Fatalf("SaveAPITokens old: %v", err)
	}

	exportDir := t.TempDir()
	exportP := NewConfigPersistence(exportDir)
	if err := exportP.SaveAPITokens([]APITokenRecord{}); err != nil {
		t.Fatalf("SaveAPITokens export: %v", err)
	}
	bundle, err := exportP.ExportConfig("r38-pass")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	if err := tenantP.ImportConfig(bundle, "r38-pass"); err != nil {
		t.Fatalf("tenant ImportConfig: %v", err)
	}

	retiredCfg := &Config{DataPath: tenantP.ConfigDir(), ConfigPath: tenantP.ConfigDir(), APITokens: []APITokenRecord{*oldRec}}
	activeCfg := &Config{DataPath: tenantP.ConfigDir(), ConfigPath: tenantP.ConfigDir(), APITokens: []APITokenRecord{*oldRec}}

	var syncErr error
	_ = tenantP.WithAPITokenWriteLock(func() error {
		syncErr = tenantP.SyncPendingRootImportTokensAlreadyLocked(retiredCfg)
		return nil
	})
	if !errors.Is(syncErr, ErrTenantTokensImportPending) {
		t.Fatalf("expected ErrTenantTokensImportPending, got %v", syncErr)
	}
	if !HasPendingRootTokensImportForConfig(activeCfg) {
		t.Fatal("retired tenant config cleared active tenant directory import fence")
	}
}

// Medium #2 regression: a keyless persistence handle must refuse to overwrite
// existing encrypted external-agent or workflow-prompt activity history.
func TestRound38_KeylessHandleRefusesToOverwriteEncryptedActivityHistory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	encP := NewConfigPersistence(dir)
	if !encP.HasCrypto() {
		t.Fatal("expected initialized persistence to have crypto")
	}
	now := time.Now().UTC()
	if err := encP.RecordExternalAgentActivity(ExternalAgentActivityRecord{
		Timestamp: now,
		Surface:   ExternalAgentActivitySurfacePulseMCP,
		Activity:  ExternalAgentActivityFleetContext,
	}); err != nil {
		t.Fatalf("RecordExternalAgentActivity encrypted: %v", err)
	}
	if err := encP.RecordWorkflowPromptActivity(WorkflowPromptActivityRecord{
		Timestamp:  now,
		Surface:    WorkflowPromptActivitySurfacePulseMCP,
		PromptName: "investigate",
	}); err != nil {
		t.Fatalf("RecordWorkflowPromptActivity encrypted: %v", err)
	}

	agentBefore, err := os.ReadFile(encP.externalAgentActivityFile)
	if err != nil {
		t.Fatalf("read encrypted agent history: %v", err)
	}
	promptBefore, err := os.ReadFile(encP.workflowPromptActivityFile)
	if err != nil {
		t.Fatalf("read encrypted prompt history: %v", err)
	}

	// Build a keyless handle pointing at the same encrypted files.
	keyless := &ConfigPersistence{
		configDir:                  dir,
		externalAgentActivityFile:  encP.externalAgentActivityFile,
		workflowPromptActivityFile: encP.workflowPromptActivityFile,
		fs:                         defaultFileSystem{},
	}
	if err := keyless.RecordExternalAgentActivity(ExternalAgentActivityRecord{
		Timestamp: now,
		Surface:   ExternalAgentActivitySurfacePulseMCP,
		Activity:  ExternalAgentActivityFleetContext,
	}); err == nil {
		t.Fatal("expected keyless handle to refuse overwriting encrypted external agent activity")
	}
	if err := keyless.RecordWorkflowPromptActivity(WorkflowPromptActivityRecord{
		Timestamp:  now,
		Surface:    WorkflowPromptActivitySurfacePulseMCP,
		PromptName: "investigate",
	}); err == nil {
		t.Fatal("expected keyless handle to refuse overwriting encrypted workflow prompt activity")
	}

	agentAfter, _ := os.ReadFile(encP.externalAgentActivityFile)
	promptAfter, _ := os.ReadFile(encP.workflowPromptActivityFile)
	if string(agentAfter) != string(agentBefore) {
		t.Fatal("keyless handle modified encrypted external agent activity file")
	}
	if string(promptAfter) != string(promptBefore) {
		t.Fatal("keyless handle modified encrypted workflow prompt activity file")
	}
}

// Medium #6 regression: ValidateStrictSystemSettingsJSONObject detects ASCII
// and Unicode case-fold conflicts in O(n) and loadSystemSettingsFromFS rejects
// oversized (> 1 MiB) system.json files.
func TestRound38_StrictSystemSettingsLinearCaseFoldAndSizeBound(t *testing.T) {
	t.Parallel()
	if _, err := ValidateStrictSystemSettingsJSONObject([]byte(`{"telemetryEnabled":true,"TELEMETRYENABLED":false}`)); err == nil {
		t.Fatal("expected ASCII case-fold conflict error")
	}
	if _, err := ValidateStrictSystemSettingsJSONObject([]byte(`{"status":"ok","ſtatus":"bad"}`)); err == nil {
		t.Fatal("expected Unicode SimpleFold conflict error for long-s")
	}

	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	oversized := make([]byte, maxSystemSettingsFileSizeBytes+128)
	for i := range oversized {
		oversized[i] = ' '
	}
	oversized[0] = '{'
	oversized[len(oversized)-1] = '}'
	if err := os.WriteFile(filepath.Join(dir, "system.json"), oversized, 0o600); err != nil {
		t.Fatalf("write oversized system.json: %v", err)
	}
	if _, err := p.LoadSystemSettingsForConsent(); err == nil {
		t.Fatal("expected oversized system.json to fail closed")
	}
}

// High #3 regression: if clearDurableRootConsentImportFence unlinks the marker
// file and then fails on the trailing parent-directory fsync, the in-memory
// durable fence must stay active and deny BOTH topology tally initialization
// and local activity writes.
func TestRound39_FailedConsentFenceCleanupAfterUnlinkBlocksLocalTallyAndActivityWrites(t *testing.T) {
	targetDir := t.TempDir()
	targetP := NewConfigPersistence(targetDir)
	disabled := false
	if err := targetP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("save initial opt-out: %v", err)
	}

	exportDir := t.TempDir()
	exportP := NewConfigPersistence(exportDir)
	enabled := true
	if err := exportP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save export opt-in: %v", err)
	}
	bundle, err := exportP.ExportConfig("r39-fence-pass")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}

	// Inject syncDir failure ONLY when the marker file has already been unlinked
	// (simulating removeFileDurable failing on syncDir after os.Remove succeeded).
	markerPath := rootConsentImportFenceMarkerPath(targetDir)
	var markerSeen, failedClear atomic.Bool
	prevHook := testHookSyncDir
	testHookSyncDir = func(dir string) error {
		if dir == targetDir {
			if _, statErr := os.Stat(markerPath); statErr == nil {
				markerSeen.Store(true)
			} else if os.IsNotExist(statErr) && markerSeen.Load() && failedClear.CompareAndSwap(false, true) {
				return errors.New("injected post-unlink syncDir failure")
			}
		}
		return nil
	}
	t.Cleanup(func() {
		testHookSyncDir = prevHook
		if st := getRootConsentDirState(targetDir); st != nil {
			st.durableImportFenceActive.Store(false)
		}
	})

	if err := targetP.ImportConfig(bundle, "r39-fence-pass"); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if !failedClear.Load() {
		t.Fatal("expected post-unlink syncDir failure hook to fire during ImportConfig")
	}
	if !targetP.HasDurableRootConsentImportFence() {
		t.Fatal("expected HasDurableRootConsentImportFence=true after post-unlink dir sync failure")
	}
	if _, err := os.Stat(targetP.infrastructureMapTopologyTallyPath()); !os.IsNotExist(err) {
		t.Fatalf("expected no topology tally file when consent fence cleanup failed, stat err=%v", err)
	}

	gen := TelemetryConsentGeneration()
	now := time.Now().UTC()
	if recorded, err := targetP.RecordExternalAgentActivityWithRootConsent(targetP, ExternalAgentActivityRecord{
		Timestamp: now,
		Surface:   ExternalAgentActivitySurfacePulseMCP,
		Activity:  ExternalAgentActivityFleetContext,
	}, gen); err != nil || recorded {
		t.Fatalf("expected external agent activity blocked while fence active, got recorded=%v err=%v", recorded, err)
	}
	if recorded, err := targetP.RecordWorkflowPromptActivityWithRootConsent(targetP, WorkflowPromptActivityRecord{
		Timestamp:  now,
		Surface:    WorkflowPromptActivitySurfacePulseMCP,
		PromptName: "investigate",
	}, gen); err != nil || recorded {
		t.Fatalf("expected workflow prompt activity blocked while fence active, got recorded=%v err=%v", recorded, err)
	}
	if _, err := os.Stat(targetP.externalAgentActivityFile); !os.IsNotExist(err) {
		t.Fatalf("expected no external agent activity file while fence active, stat err=%v", err)
	}
	if _, err := os.Stat(targetP.workflowPromptActivityFile); !os.IsNotExist(err) {
		t.Fatalf("expected no workflow prompt activity file while fence active, stat err=%v", err)
	}

	// Round 40 High #1: The marker file was unlinked on disk, so the fence now
	// lives only in memory. A second root import that fails and rolls back must
	// preserve the earlier fence rather than clearing it on rollback cleanup.
	if _, err := os.Stat(rootConsentImportFenceMarkerPath(targetDir)); !os.IsNotExist(err) {
		t.Fatalf("expected marker file unlinked on disk before second import, stat err=%v", err)
	}
	// Force second import to fail during token-fence persistence (pre-commit error path at export.go:357).
	prevSyncDir2 := testHookSyncDir
	testHookSyncDir = func(dir string) error {
		// Allow consent marker write, fail token fence marker sync.
		if _, err := os.Stat(rootTokensRollbackFailedMarkerPath(targetDir)); err == nil {
			return errors.New("injected second import token-fence sync failure")
		}
		return nil
	}
	// Create a second export that includes API tokens so beginRootTokensImportPublication runs.
	secondSrcDir := t.TempDir()
	secondSrcP := NewConfigPersistence(secondSrcDir)
	if err := secondSrcP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save second src settings: %v", err)
	}
	secondTok, err := NewAPITokenRecord("r40-second-import-tok-0123456789abcdef", "tok", []string{ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	if err := secondSrcP.SaveAPITokens([]APITokenRecord{*secondTok}); err != nil {
		t.Fatalf("save second src tokens: %v", err)
	}
	exported2, err := secondSrcP.ExportConfig("passphrase-r39")
	if err != nil {
		t.Fatalf("export second config: %v", err)
	}
	err2 := targetP.ImportConfig(exported2, "passphrase-r39")
	testHookSyncDir = prevSyncDir2
	if err2 == nil {
		t.Fatal("expected second import to fail when token-fence sync fails")
	}
	if !targetP.HasDurableRootConsentImportFence() {
		t.Fatal("second failed import cleared earlier in-memory consent fence")
	}
	genAfter := TelemetryConsentGeneration()
	if ConfirmTelemetryDiskConsentAtGen(targetDir, genAfter) {
		t.Fatal("expected outbound telemetry admission denied after second failed import")
	}
	if recorded, err := targetP.RecordExternalAgentActivityWithRootConsent(targetP, ExternalAgentActivityRecord{
		Timestamp: now,
		Surface:   ExternalAgentActivitySurfacePulseMCP,
		Activity:  ExternalAgentActivityFleetContext,
	}, genAfter); err != nil || recorded {
		t.Fatalf("expected external agent activity still blocked after second failed import, got recorded=%v err=%v", recorded, err)
	}
}

// Medium #4 regression: an oversized (> 1 MiB) system settings save must be
// rejected before publication and preserve the last readable system.json.
func TestRound39_OversizedSystemSettingsSaveRejectedAndPreservesPreviousFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{
		TelemetryEnabled: &enabled,
		PublicURL:        "https://pulse.example",
	}); err != nil {
		t.Fatalf("seed valid system settings: %v", err)
	}
	beforeRaw, err := os.ReadFile(filepath.Join(dir, "system.json"))
	if err != nil {
		t.Fatalf("read initial system.json: %v", err)
	}

	oversized := SystemSettings{
		TelemetryEnabled: &enabled,
		PublicURL:        string(make([]byte, maxSystemSettingsFileSizeBytes+1024)),
	}
	if err := p.SaveSystemSettings(oversized); err == nil {
		t.Fatal("expected oversized SaveSystemSettings to fail")
	}
	afterRaw, err := os.ReadFile(filepath.Join(dir, "system.json"))
	if err != nil {
		t.Fatalf("read system.json after failed oversized save: %v", err)
	}
	if string(afterRaw) != string(beforeRaw) {
		t.Fatal("failed oversized SaveSystemSettings modified previous system.json")
	}
	// The root import fence is process-global, so a parallel import test can
	// hold it while this read runs. That fail-closed result is transient and
	// says nothing about this directory's file; wait it out, bounded.
	var loaded *SystemSettings
	deadline := time.Now().Add(10 * time.Second)
	for {
		loaded, err = p.LoadSystemSettingsForConsent()
		if !errors.Is(err, ErrRootImportActive) || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || loaded == nil || loaded.PublicURL != "https://pulse.example" {
		t.Fatalf("previous system.json no longer readable: loaded=%+v err=%v", loaded, err)
	}
}

// Round 40 High #4 regression: PULSE_DATA_DIR="." must not disable
// per-directory consent barriers, disk consent confirmation, or import fence
// marker paths.
func TestRound40_DotDataDirEnforcesConsentBarriersAndImportFenceMarkers(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	absWork, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("filepath.Abs(.): %v", err)
	}
	if got := rootConsentImportFenceMarkerPath("."); got != filepath.Join(absWork, rootConsentImportFenceMarker) {
		t.Fatalf("rootConsentImportFenceMarkerPath(.) = %q, want %q", got, filepath.Join(absWork, rootConsentImportFenceMarker))
	}
	if got := rootTokensRollbackFailedMarkerPath("."); got != filepath.Join(absWork, rootTokensImportRollbackFailedMarker) {
		t.Fatalf("rootTokensRollbackFailedMarkerPath(.) = %q, want %q", got, filepath.Join(absWork, rootTokensImportRollbackFailedMarker))
	}

	// Disk-write and send barriers on . must coordinate with drains on . and absWork.
	releaseWrite := AcquireTelemetryDiskWriteBarrier(".")
	drainWriteDone := make(chan struct{})
	go func() {
		DrainTelemetryDiskWriteBarrier(absWork)
		close(drainWriteDone)
	}()
	select {
	case <-drainWriteDone:
		releaseWrite()
		t.Fatal("DrainTelemetryDiskWriteBarrier did not wait for active barrier on .")
	case <-time.After(60 * time.Millisecond):
	}
	releaseWrite()
	select {
	case <-drainWriteDone:
	case <-time.After(2 * time.Second):
		t.Fatal("DrainTelemetryDiskWriteBarrier did not unblock after releasing . barrier")
	}

	releaseSend := AcquireTelemetrySendBarrier(".")
	drainSendDone := make(chan struct{})
	go func() {
		DrainTelemetrySendBarrier(absWork)
		close(drainSendDone)
	}()
	select {
	case <-drainSendDone:
		releaseSend()
		t.Fatal("DrainTelemetrySendBarrier did not wait for active barrier on .")
	case <-time.After(60 * time.Millisecond):
	}
	releaseSend()
	select {
	case <-drainSendDone:
	case <-time.After(2 * time.Second):
		t.Fatal("DrainTelemetrySendBarrier did not unblock after releasing . barrier")
	}

	// Disk consent confirmation on . must enforce persisted opt-out.
	p := NewConfigPersistence(".")
	disabled := false
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("save opt-out system.json in .: %v", err)
	}
	if ConfirmTelemetryDiskConsentAtGen(".", TelemetryConsentGeneration()) {
		t.Fatal("expected ConfirmTelemetryDiskConsentAtGen(.) to honor opted-out system.json")
	}
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save opt-in system.json in .: %v", err)
	}
	if !ConfirmTelemetryDiskConsentAtGen(".", TelemetryConsentGeneration()) {
		t.Fatal("expected ConfirmTelemetryDiskConsentAtGen(.) to return true when opted in")
	}
}

// Round 41 High #2 regression: a durable consent import fence recovered from
// disk after restart must latch in memory before unlink so a post-unlink dir
// sync failure cannot leave both fence predicates false.
func TestRound41_RestartRecoveredConsentFenceLatchesAcrossFailedCleanup(t *testing.T) {
	dir := t.TempDir()
	// Simulate an interrupted import marker left on disk before restart (no
	// ConfigPersistence or in-memory rootConsentDirState exists yet).
	marker := rootConsentImportFenceMarkerPath(dir)
	if err := os.WriteFile(marker, []byte("import_in_progress\n"), 0o600); err != nil {
		t.Fatalf("seed on-disk fence marker: %v", err)
	}
	if st := getRootConsentDirState(dir); st != nil {
		st.durableImportFenceActive.Store(false)
	}

	p := NewConfigPersistence(dir)
	// Explicit enable save: system.json publishes, marker unlinks, then dir sync fails.
	prevSyncDir := testHookSyncDir
	var syncCalls atomic.Int32
	testHookSyncDir = func(d string) error {
		// Allow system.json publish dir sync (#1), fail post-unlink marker dir sync (#2).
		if syncCalls.Add(1) >= 2 {
			return errors.New("injected post-unlink fence dir sync failure")
		}
		return nil
	}
	t.Cleanup(func() { testHookSyncDir = prevSyncDir })

	enabled := true
	err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled})
	testHookSyncDir = prevSyncDir
	if err == nil {
		t.Fatal("expected SaveSystemSettings to return fence cleanup sync error")
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("expected marker unlinked before dir sync failure, stat err=%v", statErr)
	}
	if !p.HasDurableRootConsentImportFence() || !IsDurableRootConsentImportFenceActive(dir) {
		t.Fatal("recovered fence disappeared after post-unlink dir sync failure")
	}
	if ConfirmTelemetryDiskConsentAtGen(dir, TelemetryConsentGeneration()) {
		t.Fatal("expected ConfirmTelemetryDiskConsentAtGen=false while recovered fence cleanup failed")
	}
}

// Round 41 High #3 regression: relative (".") and absolute handles targeting
// the same data directory must share the exact same mu, systemSettingsMu, and
// topologyMu directory locks.
func TestRound41_RelativeAndAbsoluteHandlesShareMutexes(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	pRel := NewConfigPersistence(".")
	pAbs := NewConfigPersistence(dir)

	if pRel.mu.directory != pAbs.mu.directory || pRel.mu.directory == "" {
		t.Fatalf("mu directory keys differ: rel=%q abs=%q", pRel.mu.directory, pAbs.mu.directory)
	}
	if pRel.systemSettingsMu.directory != pAbs.systemSettingsMu.directory {
		t.Fatalf("systemSettingsMu keys differ: rel=%q abs=%q", pRel.systemSettingsMu.directory, pAbs.systemSettingsMu.directory)
	}
	if pRel.topologyMu.directory != pAbs.topologyMu.directory {
		t.Fatalf("topologyMu keys differ: rel=%q abs=%q", pRel.topologyMu.directory, pAbs.topologyMu.directory)
	}

	// Verify mutual exclusion across handles on topologyMu.
	pRel.topologyMu.Lock()
	acquired := make(chan struct{})
	go func() {
		pAbs.topologyMu.Lock()
		close(acquired)
		pAbs.topologyMu.Unlock()
	}()
	select {
	case <-acquired:
		pRel.topologyMu.Unlock()
		t.Fatal("pAbs.topologyMu did not serialize with pRel.topologyMu")
	case <-time.After(60 * time.Millisecond):
	}
	pRel.topologyMu.Unlock()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("pAbs.topologyMu did not acquire after pRel.topologyMu unlock")
	}
}

// Round 42 Medium #3 & High #7 regression: concurrent HasDurableRootConsentImportFence
// readers racing a successful fence clear must never re-latch the cleared fence,
// and durableFenceMarkerActiveOnDisk must recognize durableFenceClearedMarkerContent.
func TestRound42_ConsentFenceClearRacesReaderWithoutRelatching(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	marker := rootConsentImportFenceMarkerPath(dir)
	if err := os.WriteFile(marker, []byte(durableFenceClearedMarkerContent), 0o600); err != nil {
		t.Fatalf("write cleared marker: %v", err)
	}
	if hasDurableRootConsentImportFence(dir) {
		t.Fatal("expected cleared marker content to be treated as inactive")
	}
	_ = os.Remove(marker)

	p := NewConfigPersistence(dir)
	for iter := 0; iter < 10; iter++ {
		if err := os.WriteFile(marker, []byte("import_in_progress\n"), 0o600); err != nil {
			t.Fatalf("seed active marker: %v", err)
		}
		if st := getRootConsentDirState(dir); st != nil {
			st.durableImportFenceActive.Store(false)
		}
		var wg sync.WaitGroup
		stop := make(chan struct{})
		for r := 0; r < 4; r++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
						_ = p.HasDurableRootConsentImportFence()
					}
				}
			}()
		}
		enabled := true
		if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("iter %d SaveSystemSettings: %v", iter, err)
		}
		close(stop)
		wg.Wait()
		if p.HasDurableRootConsentImportFence() || IsDurableRootConsentImportFenceActive(dir) {
			t.Fatalf("iter %d: concurrent reader re-latched successfully cleared consent fence", iter)
		}
	}
}

// Round 42 Medium #5 regression: reporting activity writer bounds its Periods
// map so it never publishes a file exceeding maxReportingActivityFileSizeBytes,
// and RecordReportingActivity recovers cleanly if an oversized legacy file exists.
func TestRound42_ReportingActivityBoundsPeriodsAndRecoversOversizedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	now := time.Now().UTC()

	store := &reportingActivityStore{
		Version:       1,
		ObservedSince: now.Format(time.DateOnly),
		Daily:         map[string]ReportingActivityCounts{},
		Periods:       map[string]map[string]string{},
	}
	for s := 0; s < maxReportingActivitySchedules+20; s++ {
		schedKey := fmt.Sprintf("sched_%04d", s)
		store.Periods[schedKey] = map[string]string{}
		for k := 0; k < 2; k++ {
			store.Periods[schedKey][fmt.Sprintf("p_%d", k)] = now.Format(time.DateOnly)
		}
	}
	pruneReportingActivity(store, now)
	if len(store.Periods) > maxReportingActivitySchedules {
		t.Fatalf("expected Periods schedules capped at %d, got %d", maxReportingActivitySchedules, len(store.Periods))
	}

	// Seed a synthetic oversized regular file (> 4 MiB) and verify RecordReportingActivity recovers.
	big := make([]byte, maxReportingActivityFileSizeBytes+1024)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(dir, reportingActivityFile), big, 0o600); err != nil {
		t.Fatalf("seed oversized reporting_activity.json: %v", err)
	}
	if err := p.RecordReportingActivity(ReportingActivityEvent{
		At:        now,
		Kind:      ReportScheduleKindResources,
		Event:     "generated",
		DataState: "complete",
	}); err != nil {
		t.Fatalf("RecordReportingActivity failed to recover oversized file: %v", err)
	}
	snap, err := p.ReportingActivitySnapshot(now)
	if err != nil {
		t.Fatalf("ReportingActivitySnapshot after recovery failed: %v", err)
	}
	// Oversized reset discarded prior dedup history, so snapshot must stay unavailable
	// until the 90-day window ages out.
	if snap.Available {
		t.Fatalf("expected snapshot unavailable after oversized reset within 90d window, got %+v", snap)
	}
	afterWindow, err := p.ReportingActivitySnapshot(now.AddDate(0, 0, 91))
	if err != nil {
		t.Fatalf("ReportingActivitySnapshot after window aged out failed: %v", err)
	}
	if !afterWindow.Available {
		t.Fatalf("expected snapshot available after 90d dedup eviction window aged out, got %+v", afterWindow)
	}
}

// Round 43 Medium #3 regression: evicting in-window reporting periods must mark
// reporting activity unavailable until the lost dedup evidence ages out, so
// replaying an evicted period cannot publish inflated success counts.
func TestRound43_ReportingActivityEvictionMarksUnavailableOnReplay(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	now := time.Now().UTC()

	schedKey := fmt.Sprintf("%064x", 1)
	for i := 0; i < maxReportingActivityPeriodsPerSchedule+2; i++ {
		periodKey := fmt.Sprintf("%064x", i+100)
		if err := p.RecordReportingActivity(ReportingActivityEvent{
			At:          now,
			Kind:        ReportScheduleKindResources,
			Event:       "successful_period",
			ScheduleKey: schedKey,
			PeriodKey:   periodKey,
		}); err != nil {
			t.Fatalf("record period %d: %v", i, err)
		}
	}
	// Replay the earliest (evicted) period.
	if err := p.RecordReportingActivity(ReportingActivityEvent{
		At:          now,
		Kind:        ReportScheduleKindResources,
		Event:       "successful_period",
		ScheduleKey: schedKey,
		PeriodKey:   fmt.Sprintf("%064x", 100),
	}); err != nil {
		t.Fatalf("replay evicted period: %v", err)
	}
	snap, err := p.ReportingActivitySnapshot(now)
	if err != nil {
		t.Fatalf("ReportingActivitySnapshot: %v", err)
	}
	if snap.Available {
		t.Fatalf("expected snapshot unavailable after period eviction, got %+v", snap)
	}
	if snap.Counts.Successful[0] != 0 {
		t.Fatalf("expected zeroed counts when unavailable after eviction, got %+v", snap)
	}
	recovered, err := p.ReportingActivitySnapshot(now.AddDate(0, 0, 91))
	if err != nil {
		t.Fatalf("ReportingActivitySnapshot after 91d: %v", err)
	}
	if !recovered.Available {
		t.Fatalf("expected availability to recover after 90d eviction window, got %+v", recovered)
	}
}

// Round 43 High #4 regression: importTransaction commit and rollback must use
// replaceImportFileDurable and removeImportFileDurable so Windows write-through
// publication/restoration covers full import transactions.
func TestRound43_ImportTransactionUsesDurableReplaceForCommitAndRollback(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "system.json")
	created := filepath.Join(dir, "new_file.json")
	if err := os.WriteFile(existing, []byte("original"), 0o600); err != nil {
		t.Fatalf("seed existing: %v", err)
	}

	origReplace := replaceImportFileDurable
	origRemove := removeImportFileDurable
	t.Cleanup(func() {
		replaceImportFileDurable = origReplace
		removeImportFileDurable = origRemove
	})

	var replaceCalls, removeCalls int
	replaceImportFileDurable = func(src, dst string) error {
		replaceCalls++
		return origReplace(src, dst)
	}
	removeImportFileDurable = func(path string) error {
		removeCalls++
		return origRemove(path)
	}

	tx, err := newImportTransaction(dir)
	if err != nil {
		t.Fatalf("newImportTransaction: %v", err)
	}
	defer tx.Cleanup()
	if err := tx.StageFile(existing, []byte("updated"), 0o600); err != nil {
		t.Fatalf("StageFile(existing): %v", err)
	}
	if err := tx.StageFile(created, []byte("created"), 0o600); err != nil {
		t.Fatalf("StageFile(created): %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if replaceCalls < 3 {
		t.Fatalf("expected durable replace for backup + both commits, got %d", replaceCalls)
	}

	// Verify rollback also invokes durable replace + durable remove.
	replaceCalls = 0
	removeCalls = 0
	tx2, err := newImportTransaction(dir)
	if err != nil {
		t.Fatalf("newImportTransaction 2: %v", err)
	}
	defer tx2.Cleanup()
	created2 := filepath.Join(dir, "rollback_new.json")
	if err := tx2.StageFile(existing, []byte("bad"), 0o600); err != nil {
		t.Fatalf("StageFile 2 existing: %v", err)
	}
	if err := tx2.StageFile(created2, []byte("bad2"), 0o600); err != nil {
		t.Fatalf("StageFile 2 created: %v", err)
	}
	// Simulate already-applied state then rollback directly.
	backupPath := existing + ".import-backup-r43"
	if err := os.WriteFile(backupPath, []byte("updated"), 0o600); err != nil {
		t.Fatalf("seed backup: %v", err)
	}
	if err := os.WriteFile(created2, []byte("bad2"), 0o600); err != nil {
		t.Fatalf("seed created2: %v", err)
	}
	tx2.backups[existing] = backupPath
	tx2.createdNew[created2] = true
	if !tx2.Rollback() {
		t.Fatal("expected Rollback to succeed")
	}
	if replaceCalls != 1 || removeCalls != 1 {
		t.Fatalf("expected rollback durable replace=1 remove=1, got replace=%d remove=%d", replaceCalls, removeCalls)
	}
}

// Round 43 Medium #5 & Medium #6 regressions:
//  1. LockAuthEnvFiles resolves parent directory symlinks so alias/.env and
//     real/.env share one mutex.
//  2. normalizeDirStateKeyPure never calls filepath.Abs/os.Getwd, while
//     Config.BindCanonicalDirKeys resolves relative paths at binding time.
func TestRound43_LockAuthEnvFilesSymlinkAndZeroSyscallRelativeDirKey(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	aliasDir := filepath.Join(root, "alias")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	if err := os.Symlink(realDir, aliasDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	unlockAlias := LockAuthEnvFiles(filepath.Join(aliasDir, ".env"))
	acquiredReal := make(chan struct{})
	go func() {
		unlockReal := LockAuthEnvFiles(filepath.Join(realDir, ".env"))
		close(acquiredReal)
		unlockReal()
	}()
	select {
	case <-acquiredReal:
		unlockAlias()
		t.Fatal("LockAuthEnvFiles failed to serialize alias/.env against real/.env")
	case <-time.After(100 * time.Millisecond):
	}
	unlockAlias()
	select {
	case <-acquiredReal:
	case <-time.After(2 * time.Second):
		t.Fatal("real/.env lock did not unblock after releasing alias/.env")
	}

	// Medium #6: pure normalizer must not call Abs/Getwd on relative paths.
	if got := normalizeDirStateKeyPure("."); got != "." {
		t.Fatalf("normalizeDirStateKeyPure(.) = %q, want . (zero Getwd)", got)
	}
	t.Chdir(aliasDir)
	cfg := &Config{ConfigPath: ".", DataPath: "."}
	cfg.BindCanonicalDirKeys()
	realP := NewConfigPersistence(realDir)
	gen, _, _, _ := realP.beginRootTokensImportPublication()
	t.Cleanup(func() { realP.ClearRootTokensImportPending(gen) })
	if !HasPendingRootTokensImportForConfig(cfg) {
		t.Fatal("expected BindCanonicalDirKeys to match realDir import fence for relative ConfigPath")
	}
}

// Round 44 High #5 regression: publishing a root token import fence through a
// relative-path handle must be visible to BOTH that handle's LockKey() and any
// absolute-path handle targeting the same directory.
func TestRound44_RelativePathImportFenceVisibleViaAbsoluteAndBoundHandle(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	pRel := NewConfigPersistence(".")
	pAbs := NewConfigPersistence(dir)
	gen, _, _, _ := pRel.beginRootTokensImportPublication()
	t.Cleanup(func() { pRel.ClearRootTokensImportPending(gen) })

	if !pRel.HasPendingRootTokensImport() {
		t.Fatal("relative handle could not see its own published import fence")
	}
	if !pAbs.HasPendingRootTokensImport() {
		t.Fatal("absolute handle could not see import fence published by relative handle")
	}
	if pRel.LockKey() != pAbs.LockKey() {
		t.Fatalf("expected identical LockKey, got %q vs %q", pRel.LockKey(), pAbs.LockKey())
	}
}

// Round 44 High #6 regression: HostMetadataStore instances constructed with
// relative and absolute spellings for the same directory must share one dir
// lock and version counter so an operator disable cannot be overwritten by
// another handle.
func TestRound44_HostMetadataStoreSharesStateAcrossRelativeAndAbsoluteAliases(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	storeRel := NewHostMetadataStore(".", nil)
	storeAbs := NewHostMetadataStore(dir, nil)
	if storeRel.dirState == nil || storeRel.dirState != storeAbs.dirState {
		t.Fatal("expected relative and absolute HostMetadataStore handles to share one hostMetadataDirState")
	}
	enabled := true
	if err := storeRel.SetCommandsEnabled("host-r44", &enabled); err != nil {
		t.Fatalf("SetCommandsEnabled(true): %v", err)
	}
	disabled := false
	if err := storeAbs.SetCommandsEnabled("host-r44", &disabled); err != nil {
		t.Fatalf("SetCommandsEnabled(false) via abs handle: %v", err)
	}
	meta := storeRel.Get("host-r44")
	if meta == nil || meta.CommandsEnabled == nil || *meta.CommandsEnabled {
		t.Fatalf("relative store did not observe operator disable persisted via abs store: %+v", meta)
	}
}

// Round 45 Medium #3 & Low #2 regression: API tokens, webhooks, AI findings,
// and Patrol investigation ledger enforce their pre-publication encoded size
// limits on real save/load paths and preserve the previous on-disk file on error.
func TestRound45_ConfigWritersEnforceEncodedSizeLimitsAndPreservePreviousFile(t *testing.T) {
	if maxAPITokensFileSizeBytes != 32*1024*1024 || maxConfigSliceFileSizeBytes != 32*1024*1024 || maxPatrolInvestigationLedgerBytes != 32<<20 {
		t.Fatalf("unexpected default limits: tokens=%d slice=%d ledger=%d", maxAPITokensFileSizeBytes, maxConfigSliceFileSizeBytes, maxPatrolInvestigationLedgerBytes)
	}
	origTokensLim := maxAPITokensFileSizeBytes
	origSliceLim := maxConfigSliceFileSizeBytes
	origLedgerLim := maxPatrolInvestigationLedgerBytes
	t.Cleanup(func() {
		maxAPITokensFileSizeBytes = origTokensLim
		maxConfigSliceFileSizeBytes = origSliceLim
		maxPatrolInvestigationLedgerBytes = origLedgerLim
	})

	dir := t.TempDir()
	p := NewConfigPersistence(dir)

	// 1. API tokens: save valid, then reject oversized and preserve previous.
	rec1, err := NewAPITokenRecord("r45-lim-tok-1-0123456789abcdef0123", "tok-1", []string{ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("rec1: %v", err)
	}
	if err := p.SaveAPITokens([]APITokenRecord{*rec1}); err != nil {
		t.Fatalf("SaveAPITokens valid: %v", err)
	}
	maxAPITokensFileSizeBytes = 256
	rec2, _ := NewAPITokenRecord("r45-lim-tok-2-0123456789abcdef0123", strings.Repeat("oversized-token-", 32), []string{ScopeMonitoringRead})
	if err := p.SaveAPITokens([]APITokenRecord{*rec1, *rec2}); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from SaveAPITokens, got %v", err)
	}
	maxAPITokensFileSizeBytes = origTokensLim
	loadedTokens, err := p.LoadAPITokens()
	if err != nil || len(loadedTokens) != 1 || loadedTokens[0].ID != rec1.ID {
		t.Fatalf("previous API tokens not preserved after oversized save: tokens=%+v err=%v", loadedTokens, err)
	}

	// 2. Webhooks: save valid, then reject oversized (post-encryption) and preserve previous.
	if err := p.SaveWebhooks([]notifications.WebhookConfig{{ID: "wh-1", Name: "hook-1", URL: "https://example.invalid/hook"}}); err != nil {
		t.Fatalf("SaveWebhooks valid: %v", err)
	}
	maxConfigSliceFileSizeBytes = 300
	bigWH := notifications.WebhookConfig{ID: "wh-2", Name: strings.Repeat("w", 512), URL: "https://example.invalid/big"}
	if err := p.SaveWebhooks([]notifications.WebhookConfig{bigWH}); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from SaveWebhooks, got %v", err)
	}
	maxConfigSliceFileSizeBytes = origSliceLim
	loadedWH, err := p.LoadWebhooks()
	if err != nil || len(loadedWH) != 1 || loadedWH[0].ID != "wh-1" {
		t.Fatalf("previous webhooks not preserved after oversized save: %+v err=%v", loadedWH, err)
	}

	// 3. AI findings + suppression rules: save valid, then reject oversized and preserve suppression rules.
	validFindings := map[string]*AIFindingRecord{"f1": {ID: "f1", Title: "kept"}}
	validRules := map[string]*AISuppressionRuleRecord{"r1": {ID: "r1", Description: "keep-rule"}}
	if err := p.SaveAIFindingsWithSuppression(validFindings, validRules); err != nil {
		t.Fatalf("SaveAIFindingsWithSuppression valid: %v", err)
	}
	maxConfigSliceFileSizeBytes = 350
	bigFindings := map[string]*AIFindingRecord{"f2": {ID: "f2", Title: strings.Repeat("x", 600)}}
	if err := p.SaveAIFindingsWithSuppression(bigFindings, validRules); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from SaveAIFindingsWithSuppression, got %v", err)
	}
	maxConfigSliceFileSizeBytes = origSliceLim
	loadedFindings, err := p.LoadAIFindings()
	if err != nil || loadedFindings == nil || loadedFindings.Findings["f1"] == nil || loadedFindings.SuppressionRules["r1"] == nil {
		t.Fatalf("previous AI findings & suppression rules not preserved: %+v err=%v", loadedFindings, err)
	}

	// 4. Patrol investigation ledger: save valid run, then reject oversized run and preserve previous ledger.
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := p.EnsurePatrolInvestigationTelemetry(now.Add(-time.Hour)); err != nil {
		t.Fatalf("EnsurePatrolInvestigationTelemetry: %v", err)
	}
	t1 := now.Add(-10 * time.Minute)
	if err := p.RecordPatrolInvestigationMeasurement("default", &aicontracts.InvestigationSession{
		ID:          "inv-1",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &t1,
	}, now); err != nil {
		t.Fatalf("RecordPatrolInvestigationMeasurement valid: %v", err)
	}
	maxPatrolInvestigationLedgerBytes = 220
	t2 := now.Add(-5 * time.Minute)
	if err := p.RecordPatrolInvestigationMeasurement("default", &aicontracts.InvestigationSession{
		ID:          "inv-2",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &t2,
	}, now); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from RecordPatrolInvestigationMeasurement, got %v", err)
	}
	maxPatrolInvestigationLedgerBytes = origLedgerLim
	// Clear pending state on the failed attempt by verifying on-disk ledger still loads with only inv-1.
	p.ClearPendingPatrolInvestigationMeasurements()
	summary := p.PatrolInvestigationTelemetryReadOnly(now)
	if !summary.Available || summary.Runs != 1 {
		t.Fatalf("previous patrol ledger not preserved after oversized write: %+v", summary)
	}
}

// Round 45 High #6 regression: enabled -> disabled -> enabled sequence with an
// existing patrol investigation ledger must advance the durable replay floor so
// replaying store.GetAll() after restart never ingests runs completed during opt-out.
func TestRound45_PatrolInvestigationReplayFloorExcludesOptedOutRunsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	disabled := false
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(true): %v", err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour)
	gen := TelemetryConsentGeneration()
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t0, gen); err != nil || !ok {
		t.Fatalf("EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}
	tConsented1 := t0.Add(5 * time.Minute)
	s1 := &aicontracts.InvestigationSession{
		ID:          "inv-consented-before-optout",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &tConsented1,
	}
	if ok, err := p.RecordPatrolInvestigationMeasurementWithRootConsent(p, "default", s1, tConsented1.Add(time.Second), gen); err != nil || !ok {
		t.Fatalf("record s1: ok=%v err=%v", ok, err)
	}

	// Opt out -> complete s2 during opt-out -> re-enable telemetry.
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings(false): %v", err)
	}
	tOptOut := time.Now().UTC().Add(-10 * time.Second)
	s2OptedOut := &aicontracts.InvestigationSession{
		ID:          "inv-completed-during-optout",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeCannotFix,
		CompletedAt: &tOptOut,
	}
	if ok, err := p.RecordPatrolInvestigationMeasurementWithRootConsent(p, "default", s2OptedOut, time.Now().UTC(), TelemetryConsentGeneration()); err != nil || ok {
		t.Fatalf("opted-out record must be ignored: ok=%v err=%v", ok, err)
	}

	// Re-enable telemetry (advances durable ReplayFloor to now).
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(re-enable): %v", err)
	}

	// Simulate process restart with a fresh ConfigPersistence handle and replay store.GetAll().
	pRestart := NewConfigPersistence(dir)
	genAfter := TelemetryConsentGeneration()
	tPostReenable := time.Now().UTC().Add(5 * time.Millisecond)
	s3Post := &aicontracts.InvestigationSession{
		ID:          "inv-consented-after-reenable",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &tPostReenable,
	}
	if ok, err := pRestart.RecordPatrolInvestigationMeasurementsWithRootConsent(
		pRestart,
		"default",
		[]*aicontracts.InvestigationSession{s1, s2OptedOut, s3Post},
		tPostReenable.Add(time.Second),
		genAfter,
	); err != nil || !ok {
		t.Fatalf("replay after re-enable: ok=%v err=%v", ok, err)
	}

	// Verify s2OptedOut was NOT imported into ledger.Runs, while s1 and s3Post are present.
	ledger, lErr := pRestart.loadPatrolInvestigationLedgerLocked()
	if lErr != nil {
		t.Fatalf("load ledger: %v", lErr)
	}
	runKey := func(orgID, sessionID string) string {
		sum := sha256.Sum256([]byte(orgID + "\x00" + sessionID))
		return hex.EncodeToString(sum[:])
	}
	if _, ok := ledger.Runs[runKey("default", "inv-consented-before-optout")]; !ok {
		t.Fatal("expected pre-optout consented run s1 preserved")
	}
	if _, ok := ledger.Runs[runKey("default", "inv-completed-during-optout")]; ok {
		t.Fatal("expected opted-out run s2 excluded from ledger")
	}
	if _, ok := ledger.Runs[runKey("default", "inv-consented-after-reenable")]; !ok {
		t.Fatal("expected post-reenable consented run s3Post recorded")
	}
	// Medium #4 honest coverage: while the skipped pre-floor run is still within
	// the 30-day window, summary reports Available=false rather than claiming
	// complete 30-day coverage across the uncounted gap.
	summary := pRestart.PatrolInvestigationTelemetryReadOnly(tPostReenable.Add(2 * time.Second))
	if summary.Available {
		t.Fatalf("expected Available=false while uncounted gap run falls inside 30-day window, got %+v", summary)
	}
}

// Round 45 Medium #4 regression: a cold-tenant read-only persistence handle
// without .encryption.key must never write plaintext audit_read_activity.json.
func TestRound45_KeylessTenantReadOnlyHandleRefusesPlaintextAuditReadWrite(t *testing.T) {
	rootDir := t.TempDir()
	rootP := NewConfigPersistence(rootDir)
	enabled := true
	if err := rootP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	tenantDir := filepath.Join(rootDir, "orgs", "org-cold-nokey")
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("MkdirAll tenant: %v", err)
	}
	mtp := NewMultiTenantPersistence(rootDir)
	tenantRO, err := mtp.GetPersistenceReadOnly("org-cold-nokey")
	if err != nil || tenantRO == nil {
		t.Fatalf("GetPersistenceReadOnly: p=%v err=%v", tenantRO, err)
	}
	if tenantRO.HasCrypto() {
		t.Fatal("expected cold tenant without .encryption.key to be keyless")
	}
	gen := TelemetryConsentGeneration()
	recorded, err := tenantRO.RecordAuditReadActivityWithRootConsent(rootP, AuditReadActivityRecord{
		Timestamp: time.Now().UTC(),
		Activity:  AuditReadActivityList,
	}, gen)
	if err == nil || recorded {
		t.Fatalf("expected keyless tenant audit-read write to fail closed, got recorded=%v err=%v", recorded, err)
	}
	if _, statErr := os.Stat(filepath.Join(tenantDir, "audit_read_activity.json")); !os.IsNotExist(statErr) {
		t.Fatalf("expected zero plaintext audit_read_activity.json written for keyless tenant, statErr=%v", statErr)
	}
}

type round46FailLedgerWriteFS struct {
	defaultFileSystem
	failLedger atomic.Bool
}

func (f *round46FailLedgerWriteFS) CreateTemp(dir, pattern string) (TemporaryFile, error) {
	if f.failLedger.Load() && strings.Contains(pattern, patrolInvestigationTelemetryFile) {
		return nil, errors.New("injected patrol ledger cutoff write failure")
	}
	return f.defaultFileSystem.CreateTemp(dir, pattern)
}

func clearPatrolLedgerInMemoryStateForFreshProcessTest(p *ConfigPersistence) {
	patrolInvestigationLedgerStates.Delete(p.patrolInvestigationLedgerPath())
}

// Round 46 High #5: When advancing the durable patrol replay cutoff fails during
// opt-in, SaveSystemSettings aborts (leaving system.json disabled) and
// ImportConfigWithOptions leaves the durable root consent fence active so a
// fresh process cannot replay investigations completed during opt-out.
func TestRound46_PatrolOptInAbortsOrRemainsFencedWhenReplayCutoffWriteFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	fs := &round46FailLedgerWriteFS{}
	p := NewConfigPersistence(dir)
	p.fs = fs

	t0 := time.Now().UTC().Add(-2 * time.Hour)
	enabled := true
	disabled := false
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings enable: %v", err)
	}
	gen := TelemetryConsentGeneration()
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t0, gen); err != nil || !ok {
		t.Fatalf("EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}

	// Opt out and record a completed investigation during opt-out.
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings disable: %v", err)
	}
	optOutAt := time.Now().UTC().Add(-10 * time.Minute)
	optOutSession := &aicontracts.InvestigationSession{
		ID:          "inv-r46-opted-out",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &optOutAt,
	}

	// Part A: Inject cutoff write failure on SaveSystemSettings opt-in.
	fs.failLedger.Store(true)
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err == nil {
		t.Fatal("expected SaveSystemSettings opt-in to fail when patrol replay cutoff write fails")
	}
	loaded, err := p.LoadSystemSettings()
	if err != nil {
		t.Fatalf("LoadSystemSettings: %v", err)
	}
	if loaded.TelemetryEnabled == nil || *loaded.TelemetryEnabled {
		t.Fatalf("expected system.json to remain disabled after failed opt-in cutoff write, got %+v", loaded.TelemetryEnabled)
	}

	// Part B: Export an enabled bundle from a separate temp dir, then import it
	// into dir while the cutoff write fails. Import must keep the durable root
	// consent import fence active across a simulated fresh process!
	srcDir := t.TempDir()
	srcP := NewConfigPersistence(srcDir)
	if err := srcP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("src SaveSystemSettings: %v", err)
	}
	bundle, err := srcP.ExportConfig("passphrase-r46-high5")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	if err := p.ImportConfigWithOptions(bundle, "passphrase-r46-high5", ImportOptions{}); err != nil {
		t.Fatalf("ImportConfigWithOptions: %v", err)
	}
	if !p.HasDurableRootConsentImportFence() {
		t.Fatal("expected durable root consent import fence to remain active when patrol replay cutoff write failed")
	}

	// Simulate a brand-new process: clear in-memory ledger state and create a fresh handle.
	fs.failLedger.Store(false)
	clearPatrolLedgerInMemoryStateForFreshProcessTest(p)
	pFresh := NewConfigPersistence(dir)
	freshGen := TelemetryConsentGeneration()
	if ok, err := pFresh.EnsurePatrolInvestigationTelemetryWithRootConsent(pFresh, time.Now().UTC(), freshGen); err != nil || ok {
		t.Fatalf("expected fresh process under durable consent fence to refuse patrol init, got ok=%v err=%v", ok, err)
	}
	if ok, err := pFresh.RecordPatrolInvestigationMeasurementsWithRootConsent(pFresh, "default", []*aicontracts.InvestigationSession{optOutSession}, time.Now().UTC(), freshGen); err != nil || ok {
		t.Fatalf("expected fresh process under durable consent fence to refuse replay of opted-out run, got ok=%v err=%v", ok, err)
	}
}

// Round 46 High #6 (Part A): Across a multi-process PULSE_TELEMETRY=false run
// followed by a fresh consented restart, EnsurePatrolInvestigationTelemetryWithRootConsent
// advances ReplayFloor durably so runs from the env-disabled interval are excluded.
func TestRound46_MultiProcessEnvOptOutExcludesRunsOnConsentedRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p1 := NewConfigPersistence(dir)
	enabled := true
	if err := p1.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour)
	gen1 := TelemetryConsentGeneration()
	if ok, err := p1.EnsurePatrolInvestigationTelemetryWithRootConsent(p1, t0, gen1); err != nil || !ok {
		t.Fatalf("process 1 init: ok=%v err=%v", ok, err)
	}
	tS1 := t0.Add(10 * time.Minute)
	s1 := &aicontracts.InvestigationSession{
		ID:          "inv-r46-consented-1",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &tS1,
	}
	if ok, err := p1.RecordPatrolInvestigationMeasurementWithRootConsent(p1, "default", s1, tS1.Add(time.Second), gen1); err != nil || !ok {
		t.Fatalf("process 1 record s1: ok=%v err=%v", ok, err)
	}

	// Process 2 runs with PULSE_TELEMETRY=false: zero telemetry files are written,
	// while investigation s2 completes in the investigation store.
	clearPatrolLedgerInMemoryStateForFreshProcessTest(p1)
	tS2 := t0.Add(time.Hour)
	s2EnvDisabled := &aicontracts.InvestigationSession{
		ID:          "inv-r46-env-disabled-2",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeNeedsAttention,
		CompletedAt: &tS2,
	}

	// Process 3 restarts without the env override at t3 > tS2.
	clearPatrolLedgerInMemoryStateForFreshProcessTest(p1)
	p3 := NewConfigPersistence(dir)
	t3 := tS2.Add(15 * time.Minute)
	gen3 := TelemetryConsentGeneration()
	if ok, err := p3.EnsurePatrolInvestigationTelemetryWithRootConsent(p3, t3, gen3); err != nil || !ok {
		t.Fatalf("process 3 init: ok=%v err=%v", ok, err)
	}
	tS3 := t3.Add(5 * time.Minute)
	s3Consented := &aicontracts.InvestigationSession{
		ID:          "inv-r46-consented-3",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &tS3,
	}
	if ok, err := p3.RecordPatrolInvestigationMeasurementsWithRootConsent(
		p3, "default",
		[]*aicontracts.InvestigationSession{s1, s2EnvDisabled, s3Consented},
		tS3.Add(time.Second),
		gen3,
	); err != nil || !ok {
		t.Fatalf("process 3 replay: ok=%v err=%v", ok, err)
	}

	ledger, err := p3.loadPatrolInvestigationLedgerLocked()
	if err != nil {
		t.Fatalf("load ledger: %v", err)
	}
	runKey := func(orgID, sessionID string) string {
		sum := sha256.Sum256([]byte(orgID + "\x00" + sessionID))
		return hex.EncodeToString(sum[:])
	}
	if _, ok := ledger.Runs[runKey("default", "inv-r46-consented-1")]; !ok {
		t.Fatal("expected pre-existing consented run s1 preserved")
	}
	if _, ok := ledger.Runs[runKey("default", "inv-r46-env-disabled-2")]; ok {
		t.Fatal("expected run s2 completed during PULSE_TELEMETRY=false to be excluded on consented restart")
	}
	if _, ok := ledger.Runs[runKey("default", "inv-r46-consented-3")]; !ok {
		t.Fatal("expected new consented run s3 recorded after restart")
	}
}

// Round 46 Medium #3: SaveRelayConfig enforces maxConfigStateFileSizeBytes
// (matching loadJSON) and preserves the previous readable relay config on error.
func TestRound46_SaveRelayConfigRejectsOversizedPayloadAndPreservesPreviousFile(t *testing.T) {
	origLimit := maxConfigStateFileSizeBytes
	maxConfigStateFileSizeBytes = 256
	t.Cleanup(func() { maxConfigStateFileSizeBytes = origLimit })

	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := NewConfigPersistence(dir)

	valid := relay.Config{
		Enabled:   true,
		ServerURL: "https://relay.example.invalid",
	}
	if err := p.SaveRelayConfig(valid); err != nil {
		t.Fatalf("SaveRelayConfig valid: %v", err)
	}

	oversized := relay.Config{
		Enabled:   true,
		ServerURL: "https://relay.example.invalid/" + strings.Repeat("x", 512),
	}
	err := p.SaveRelayConfig(oversized)
	if !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from oversized SaveRelayConfig, got %v", err)
	}

	loaded, loadErr := p.LoadRelayConfig()
	if loadErr != nil {
		t.Fatalf("LoadRelayConfig after rejected oversized save: %v", loadErr)
	}
	if !loaded.Enabled || loaded.ServerURL != valid.ServerURL {
		t.Fatalf("expected previous valid relay config preserved, got %+v", loaded)
	}
}

type round46DisappearingReadFS struct {
	defaultFileSystem
	target string
}

func (f *round46DisappearingReadFS) ReadFile(name string) ([]byte, error) {
	if filepath.Base(name) == f.target {
		return nil, os.ErrNotExist
	}
	return f.defaultFileSystem.ReadFile(name)
}

// Round 46 Medium #5: A reporting_activity.json file that disappears before read
// must return Available=false (not a healthy zero snapshot).
func TestRound46_ReportingActivityDisappearingFileReturnsUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := NewConfigPersistence(dir)
	// Create a real file so Stat would succeed if TOCTOU existed, then fail open with ENOENT.
	if err := os.WriteFile(filepath.Join(dir, reportingActivityFile), []byte(`{"version":1}`), 0600); err != nil {
		t.Fatalf("seed reporting_activity.json: %v", err)
	}
	p.fs = &round46DisappearingReadFS{target: reportingActivityFile}

	snap, err := p.ReportingActivitySnapshotReadOnly(time.Now().UTC())
	if err != nil {
		t.Fatalf("ReportingActivitySnapshotReadOnly: %v", err)
	}
	if snap.Available {
		t.Fatalf("expected Available=false when reporting_activity.json disappears on read, got %+v", snap)
	}
}

// Round 47 High #5: While PULSE_TELEMETRY=false is active in the environment,
// neither SaveSystemSettings(enabled) nor ImportConfigWithOptions(enabled) may
// write or rewrite patrol_investigation_telemetry.json.
func TestRound47_EnvForcedOffNeverWritesPatrolLedgerOnSettingsSaveOrImport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := NewConfigPersistence(dir)
	enabled := true
	disabled := false
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(enable): %v", err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour)
	gen := TelemetryConsentGeneration()
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t0, gen); err != nil || !ok {
		t.Fatalf("EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings(disable): %v", err)
	}

	ledgerPath := p.patrolInvestigationLedgerPath()
	beforeBytes, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("ReadFile ledger before: %v", err)
	}

	// Prepare an enabled export bundle before activating PULSE_TELEMETRY=false.
	srcDir := t.TempDir()
	srcP := NewConfigPersistence(srcDir)
	if err := srcP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("src SaveSystemSettings: %v", err)
	}
	bundle, err := srcP.ExportConfig("passphrase-r47-h5")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}

	// Activate PULSE_TELEMETRY=false and run BOTH SaveSystemSettings(enabled) and ImportConfigWithOptions(enabled).
	t.Setenv("PULSE_TELEMETRY", "false")
	p.SetTopologyEnvOverride(false, true)
	t.Cleanup(func() { p.SetTopologyEnvOverride(false, false) })

	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(enabled under env forced-off): %v", err)
	}
	afterSaveBytes, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("ReadFile ledger after save: %v", err)
	}
	if string(afterSaveBytes) != string(beforeBytes) {
		t.Fatalf("SaveSystemSettings rewrote patrol ledger while PULSE_TELEMETRY=false")
	}

	// Set disabled again, then import enabled bundle while PULSE_TELEMETRY=false.
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings(disabled): %v", err)
	}
	if err := p.ImportConfigWithOptions(bundle, "passphrase-r47-h5", ImportOptions{}); err != nil {
		t.Fatalf("ImportConfigWithOptions(enabled under env forced-off): %v", err)
	}
	afterImportBytes, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("ReadFile ledger after import: %v", err)
	}
	if string(afterImportBytes) != string(beforeBytes) {
		t.Fatalf("ImportConfigWithOptions rewrote patrol ledger while PULSE_TELEMETRY=false")
	}
}

// Round 47 High #6: An already-counted run whose operational outcome changes
// during opt-out must NOT have that opted-out outcome imported by startup replay.
func TestRound47_PatrolReplayDoesNotImportOutcomeChangeRecordedDuringOptOut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := NewConfigPersistence(dir)
	enabled := true
	disabled := false
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(enable): %v", err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour)
	gen1 := TelemetryConsentGeneration()
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t0, gen1); err != nil || !ok {
		t.Fatalf("EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}
	tRun := t0.Add(15 * time.Minute)
	sInitial := &aicontracts.InvestigationSession{
		ID:          "inv-r47-h6-reconciled",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeNeedsAttention,
		CompletedAt: &tRun,
	}
	if ok, err := p.RecordPatrolInvestigationMeasurementWithRootConsent(p, "default", sInitial, tRun.Add(time.Second), gen1); err != nil || !ok {
		t.Fatalf("record initial consented outcome: ok=%v err=%v", ok, err)
	}

	// Opt out, reconcile operational outcome to OutcomeResolved during opt-out, then re-enable.
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings(disable): %v", err)
	}
	sMutatedDuringOptOut := &aicontracts.InvestigationSession{
		ID:          "inv-r47-h6-reconciled",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &tRun,
	}
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings(re-enable): %v", err)
	}

	// Simulate fresh process startup replay with the mutated operational session.
	clearPatrolLedgerInMemoryStateForFreshProcessTest(p)
	pRestart := NewConfigPersistence(dir)
	tRestart := time.Now().UTC()
	gen2 := TelemetryConsentGeneration()
	if ok, err := pRestart.EnsurePatrolInvestigationTelemetryWithRootConsent(pRestart, tRestart, gen2); err != nil || !ok {
		t.Fatalf("restart init: ok=%v err=%v", ok, err)
	}
	if ok, err := pRestart.RecordPatrolInvestigationMeasurementsWithRootConsent(
		pRestart, "default",
		[]*aicontracts.InvestigationSession{sMutatedDuringOptOut},
		tRestart.Add(time.Second),
		gen2,
	); err != nil || !ok {
		t.Fatalf("restart replay: ok=%v err=%v", ok, err)
	}

	ledger, err := pRestart.loadPatrolInvestigationLedgerLocked()
	if err != nil {
		t.Fatalf("load ledger: %v", err)
	}
	sum := sha256.Sum256([]byte("default\x00inv-r47-h6-reconciled"))
	got, ok := ledger.Runs[hex.EncodeToString(sum[:])]
	if !ok {
		t.Fatal("expected pre-existing run preserved in ledger")
	}
	if got.Outcome != "needs_attention" {
		t.Fatalf("startup replay imported opted-out outcome change: got %q, want needs_attention", got.Outcome)
	}
}

// Round 47 Medium #4: A continuously consented restart that loses an unsaved
// pre-crash run must report Available=false until that run ages past 30 days.
func TestRound47_ContinuouslyConsentedRestartWithLostRunMarksCoverageUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p1 := NewConfigPersistence(dir)
	enabled := true
	if err := p1.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour)
	gen1 := TelemetryConsentGeneration()
	if ok, err := p1.EnsurePatrolInvestigationTelemetryWithRootConsent(p1, t0, gen1); err != nil || !ok {
		t.Fatalf("p1 init: ok=%v err=%v", ok, err)
	}

	// Run sLost closed at t1 during consented operation, but process crashed before saving it.
	t1 := t0.Add(30 * time.Minute)
	sLost := &aicontracts.InvestigationSession{
		ID:          "inv-r47-m4-lost-on-crash",
		Status:      aicontracts.InvestigationStatusCompleted,
		Outcome:     aicontracts.OutcomeResolved,
		CompletedAt: &t1,
	}

	// Process 2 restarts consented at t2 > t1 and runs startup init + replay.
	clearPatrolLedgerInMemoryStateForFreshProcessTest(p1)
	p2 := NewConfigPersistence(dir)
	t2 := t1.Add(15 * time.Minute)
	gen2 := TelemetryConsentGeneration()
	if ok, err := p2.EnsurePatrolInvestigationTelemetryWithRootConsent(p2, t2, gen2); err != nil || !ok {
		t.Fatalf("p2 init: ok=%v err=%v", ok, err)
	}
	if ok, err := p2.RecordPatrolInvestigationMeasurementsWithRootConsent(
		p2, "default",
		[]*aicontracts.InvestigationSession{sLost},
		t2.Add(time.Second),
		gen2,
	); err != nil || !ok {
		t.Fatalf("p2 replay: ok=%v err=%v", ok, err)
	}

	// Within the 30-day window of sLost, summary MUST report Available=false (not falsely complete).
	summaryDuringGap := p2.PatrolInvestigationTelemetryReadOnly(t2.Add(time.Minute))
	if summaryDuringGap.Available {
		t.Fatalf("expected Available=false after losing pre-crash run across restart, got %+v", summaryDuringGap)
	}
	// Once sLost ages past 30 days, coverage recovers cleanly to Available=true.
	summaryAfterWindow := p2.PatrolInvestigationTelemetryReadOnly(t1.Add(30*24*time.Hour + time.Minute))
	if !summaryAfterWindow.Available {
		t.Fatalf("expected Available=true once lost run ages out of 30-day window, got %+v", summaryAfterWindow)
	}
}

// Round 47 Medium #6: Report schedules, alert config, and AI config writers
// enforce their loader's encoded size cap before replacing previous valid files.
func TestRound47_ReportSchedulesAlertAndAIConfigEnforceEncodedSizeLimitsAndPreservePreviousFile(t *testing.T) {
	origState := maxConfigStateFileSizeBytes
	origSlice := maxConfigSliceFileSizeBytes
	maxConfigStateFileSizeBytes = 1024
	maxConfigSliceFileSizeBytes = 1024
	t.Cleanup(func() {
		maxConfigStateFileSizeBytes = origState
		maxConfigSliceFileSizeBytes = origSlice
	})

	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := NewConfigPersistence(dir)

	// 1. Report schedules (16 MiB state limit)
	validRS := ReportScheduleStore{
		Schedules: []ReportSchedule{
			{ID: "sched-1", Name: "Daily"},
		},
	}
	if err := p.SaveReportScheduleStore(validRS); err != nil {
		t.Fatalf("SaveReportScheduleStore valid: %v", err)
	}
	oversizedRS := ReportScheduleStore{
		Schedules: []ReportSchedule{
			{ID: "sched-big", Name: strings.Repeat("A", 2048)},
		},
	}
	if err := p.SaveReportScheduleStore(oversizedRS); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from oversized SaveReportScheduleStore, got %v", err)
	}
	loadedRS, err := p.LoadReportScheduleStore()
	if err != nil || len(loadedRS.Schedules) != 1 || loadedRS.Schedules[0].ID != "sched-1" {
		t.Fatalf("expected previous valid report schedule preserved, got %+v err=%v", loadedRS, err)
	}

	// 2. Alert config (32 MiB slice limit)
	validAlerts := alerts.DefaultAlertConfig()
	validAlerts.ActivationState = "active"
	// Keep validAlerts small enough for our lowered test cap by measuring first.
	maxConfigSliceFileSizeBytes = 16 * 1024
	if err := p.SaveAlertConfig(validAlerts); err != nil {
		t.Fatalf("SaveAlertConfig valid: %v", err)
	}
	oversizedAlerts := alerts.DefaultAlertConfig()
	oversizedAlerts.Overrides = map[string]alerts.ThresholdConfig{}
	for i := 0; i < 400; i++ {
		oversizedAlerts.Overrides[fmt.Sprintf("node-%d-%s", i, strings.Repeat("x", 64))] = alerts.ThresholdConfig{
			Disabled: true,
		}
	}
	if err := p.SaveAlertConfig(oversizedAlerts); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from oversized SaveAlertConfig, got %v", err)
	}
	loadedAlerts, err := p.LoadAlertConfig()
	if err != nil || loadedAlerts.ActivationState != "active" {
		t.Fatalf("expected previous valid alert config preserved, got %+v err=%v", loadedAlerts, err)
	}

	// 3. AI config (32 MiB slice limit)
	validAI := AIConfig{Enabled: true, Model: "claude-sonnet"}
	if err := p.SaveAIConfig(validAI); err != nil {
		t.Fatalf("SaveAIConfig valid: %v", err)
	}
	oversizedAI := AIConfig{Enabled: true, Model: strings.Repeat("m", 20*1024)}
	if err := p.SaveAIConfig(oversizedAI); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge from oversized SaveAIConfig, got %v", err)
	}
	loadedAI, err := p.LoadAIConfig()
	if err != nil || loadedAI.Model != "claude-sonnet" {
		t.Fatalf("expected previous valid AI config preserved, got %+v err=%v", loadedAI, err)
	}
}

func TestRound48_H4_LiveEnvFalseWithoutRegistrationBlocksSaveAndImportTelemetryWrites(t *testing.T) {
	t.Setenv("PULSE_TELEMETRY", "false")
	enabled := true

	// 1. SaveSystemSettings without ever calling SetTopologyEnvOverride
	dir1 := t.TempDir()
	p1 := NewConfigPersistence(dir1)
	if err := p1.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	if _, err := os.Stat(p1.infrastructureMapTopologyTallyPath()); !os.IsNotExist(err) {
		t.Fatalf("expected ZERO topology tally file when PULSE_TELEMETRY=false, got err=%v", err)
	}
	if _, err := os.Stat(p1.patrolInvestigationLedgerPath()); !os.IsNotExist(err) {
		t.Fatalf("expected ZERO patrol ledger file when PULSE_TELEMETRY=false, got err=%v", err)
	}

	// 2. ImportConfigWithOptions without ever calling SetTopologyEnvOverride
	srcDir := t.TempDir()
	srcP := NewConfigPersistence(srcDir)
	if err := srcP.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("src SaveSystemSettings: %v", err)
	}
	exported, err := srcP.ExportConfig("r48-h4-passphrase")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	dstDir := t.TempDir()
	dstP := NewConfigPersistence(dstDir)
	if err := dstP.ImportConfigWithOptions(exported, "r48-h4-passphrase", ImportOptions{}); err != nil {
		t.Fatalf("ImportConfigWithOptions: %v", err)
	}
	if _, err := os.Stat(dstP.infrastructureMapTopologyTallyPath()); !os.IsNotExist(err) {
		t.Fatalf("expected ZERO topology tally file after import when PULSE_TELEMETRY=false, got err=%v", err)
	}
	if _, err := os.Stat(dstP.patrolInvestigationLedgerPath()); !os.IsNotExist(err) {
		t.Fatalf("expected ZERO patrol ledger file after import when PULSE_TELEMETRY=false, got err=%v", err)
	}
}

func TestRound48_H5_FailedReplayRetriedByLiveCallbackPreservesReplayProvenance(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	consentGen := TelemetryConsentGeneration()

	t0 := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Second)
	tOld := t0.Add(30 * time.Minute)
	tGap := t0.Add(2 * time.Hour)
	tFloor := t0.Add(3 * time.Hour)
	tLive := t0.Add(4 * time.Hour)

	oldKeyBytes := sha256.Sum256([]byte("default\x00run-r48-old"))
	oldKey := hex.EncodeToString(oldKeyBytes[:])
	state := p.patrolInvestigationLedgerState()
	state.Lock()
	seedErr := p.savePatrolInvestigationLedgerWithSyncLocked(&patrolInvestigationLedger{
		Version:       1,
		ObservedSince: t0,
		ReplayFloor:   tFloor,
		Runs: map[string]PatrolInvestigationMeasurement{
			oldKey: {CompletedAt: tOld, Outcome: "resolved"},
		},
	}, true)
	state.Unlock()
	if seedErr != nil {
		t.Fatalf("seed ledger: %v", seedErr)
	}

	// Inject failure on ledger publish so startup replay leaves BOTH entries pending.
	baseFS := p.fs
	failWrites := true
	p.fs = &round48FailRenameFS{FileSystem: baseFS, shouldFail: func() bool { return failWrites }}

	replaySessions := []*aicontracts.InvestigationSession{
		{ID: "run-r48-old", Status: "completed", Outcome: "failed", CompletedAt: &tOld},
		{ID: "run-r48-gap", Status: "completed", Outcome: "resolved", CompletedAt: &tGap},
	}
	if _, err := p.RecordPatrolInvestigationMeasurementsWithRootConsent(p, "default", replaySessions, tLive, consentGen); err == nil {
		t.Fatal("expected injected error during startup replay")
	}

	// Restore persistence and run an unrelated LIVE callback (isReplay=false).
	failWrites = false
	liveSession := &aicontracts.InvestigationSession{
		ID: "run-r48-live", Status: "completed", Outcome: "resolved", CompletedAt: &tLive,
	}
	if recorded, err := p.RecordPatrolInvestigationMeasurementWithRootConsent(p, "default", liveSession, tLive.Add(time.Minute), consentGen); !recorded || err != nil {
		t.Fatalf("live reconcile after failed replay: recorded=%v err=%v", recorded, err)
	}

	// Verify pre-floor replay outcome mutation was NOT imported, unrecorded pre-floor
	// replay gap marked CoverageUncertainUntil (Available=false), and live run WAS recorded.
	state.Lock()
	ledger, loadErr := p.loadPatrolInvestigationLedgerLocked()
	state.Unlock()
	if loadErr != nil {
		t.Fatalf("load ledger: %v", loadErr)
	}
	if ledger.Runs[oldKey].Outcome != "resolved" {
		t.Fatalf("expected pre-floor replay outcome mutation rejected, got %q", ledger.Runs[oldKey].Outcome)
	}
	gapKeyBytes := sha256.Sum256([]byte("default\x00run-r48-gap"))
	if _, imported := ledger.Runs[hex.EncodeToString(gapKeyBytes[:])]; imported {
		t.Fatal("expected unrecorded pre-floor replay run NOT imported")
	}
	if !ledger.CoverageUncertainUntil.After(tLive) {
		t.Fatalf("expected CoverageUncertainUntil set after pre-floor replay gap, got %v", ledger.CoverageUncertainUntil)
	}
	summary := p.PatrolInvestigationTelemetryReadOnly(tLive.Add(2 * time.Minute))
	if summary.Available {
		t.Fatalf("expected Available=false due to CoverageUncertainUntil from failed replay gap, got %+v", summary)
	}
}

type round48FailRenameFS struct {
	FileSystem
	shouldFail func() bool
}

func (f *round48FailRenameFS) Rename(oldpath, newpath string) error {
	if f.shouldFail != nil && f.shouldFail() && strings.HasSuffix(newpath, patrolInvestigationTelemetryFile) {
		return errors.New("injected patrol ledger rename failure")
	}
	return f.FileSystem.Rename(oldpath, newpath)
}

func TestRound48_M7_FailedStartupReplayFloorUpdateMarksSummaryUnavailable(t *testing.T) {
	dir := t.TempDir()
	p := NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	consentGen := TelemetryConsentGeneration()
	t0 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t0, consentGen); !ok || err != nil {
		t.Fatalf("initial EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}

	// Simulate process restart by resetting the in-process startupFloorEnsured flag.
	stateM7 := p.patrolInvestigationLedgerState()
	stateM7.Lock()
	stateM7.startupFloorEnsured = false
	stateM7.Unlock()
	failWrites := true
	p.fs = &round48FailRenameFS{FileSystem: p.fs, shouldFail: func() bool { return failWrites }}
	t1 := t0.Add(time.Hour)
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t1, consentGen); ok || err == nil {
		t.Fatalf("expected EnsurePatrolInvestigationTelemetryWithRootConsent to fail, got ok=%v err=%v", ok, err)
	}
	if summary := p.PatrolInvestigationTelemetryReadOnly(t1.Add(time.Minute)); summary.Available {
		t.Fatalf("expected Available=false after failed startup replay-floor update, got %+v", summary)
	}

	// Recovery on next successful init clears initFailed.
	failWrites = false
	if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, t1.Add(2*time.Minute), consentGen); !ok || err != nil {
		t.Fatalf("recovery EnsurePatrolInvestigationTelemetryWithRootConsent: ok=%v err=%v", ok, err)
	}
	if summary := p.PatrolInvestigationTelemetryReadOnly(t1.Add(3 * time.Minute)); !summary.Available {
		t.Fatalf("expected Available=true after recovery init, got %+v", summary)
	}
}

func TestRound48_M8_SaveAndDeleteOrganizationAdvanceOrgMembershipGeneration(t *testing.T) {
	dir := t.TempDir()
	mtp := NewMultiTenantPersistence(dir)
	gen0 := OrgMembershipGeneration()
	if err := mtp.SaveOrganization(&models.Organization{ID: "org-r48-m8", DisplayName: "Org M8"}); err != nil {
		t.Fatalf("SaveOrganization: %v", err)
	}
	gen1 := OrgMembershipGeneration()
	if gen1 <= gen0 {
		t.Fatalf("expected SaveOrganization to advance OrgMembershipGeneration: before=%d after=%d", gen0, gen1)
	}
	if err := mtp.DeleteOrganization("org-r48-m8"); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}
	gen2 := OrgMembershipGeneration()
	if gen2 <= gen1 {
		t.Fatalf("expected DeleteOrganization to advance OrgMembershipGeneration: before=%d after=%d", gen1, gen2)
	}
}
