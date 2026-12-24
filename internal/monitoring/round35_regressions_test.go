package monitoring

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type round36PauseOnSaveFS struct {
	suffix       string
	onCreateTemp func()
	failRename   bool
	syncCalls    atomic.Int32
}

type round36SyncCountingFile struct {
	*os.File
	syncCalls *atomic.Int32
}

func (f *round36SyncCountingFile) Sync() error {
	f.syncCalls.Add(1)
	return f.File.Sync()
}

func (f *round36PauseOnSaveFS) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (f *round36PauseOnSaveFS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (f *round36PauseOnSaveFS) CreateTemp(dir, pattern string) (config.TemporaryFile, error) {
	if f.onCreateTemp != nil && strings.Contains(pattern, f.suffix) {
		f.onCreateTemp()
	}
	tf, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return &round36SyncCountingFile{File: tf, syncCalls: &f.syncCalls}, nil
}
func (f *round36PauseOnSaveFS) Rename(oldpath, newpath string) error {
	if f.failRename && strings.HasSuffix(newpath, f.suffix) {
		return errors.New("injected second-inventory rename failure")
	}
	return os.Rename(oldpath, newpath)
}
func (f *round36PauseOnSaveFS) Remove(name string) error              { return os.Remove(name) }
func (f *round36PauseOnSaveFS) Stat(name string) (os.FileInfo, error) { return os.Stat(name) }
func (f *round36PauseOnSaveFS) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

func TestRound35_MultiInventoryRevocationHoldsLocksAndChecksRevision(t *testing.T) {
	t.Parallel()
	baseDir := t.TempDir()
	mt := config.NewMultiTenantPersistence(baseDir)
	tenantP, err := mt.GetPersistence("org-a")
	if err != nil {
		t.Fatalf("get tenant persistence: %v", err)
	}
	rootP, err := mt.GetPersistence("default")
	if err != nil {
		t.Fatalf("get root persistence: %v", err)
	}

	tok, err := config.NewAPITokenRecord("tenant-dup-token.12345678", "Dup", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	tok.OrgIDs = []string{"org-a"}

	if err := tenantP.SaveAPITokens([]config.APITokenRecord{*tok}); err != nil {
		t.Fatalf("save tenant tokens: %v", err)
	}
	if err := rootP.SaveAPITokens([]config.APITokenRecord{*tok}); err != nil {
		t.Fatalf("save root tokens: %v", err)
	}

	// Prepare an empty-tokens tenant export archive to race against revocation.
	exportDir := t.TempDir()
	exportP := config.NewConfigPersistence(exportDir)
	if err := exportP.SaveAPITokens([]config.APITokenRecord{}); err != nil {
		t.Fatalf("save empty export tokens: %v", err)
	}
	exported, err := exportP.ExportConfig("round36-tenant-pass")
	if err != nil {
		t.Fatalf("export tenant config: %v", err)
	}

	// Deterministic overlap: pause revokeAPIToken inside the second inventory's
	// save (after the first inventory has already committed its revocation) and
	// launch a competing tenant ImportConfig. Because revokeAPIToken holds both
	// inventory locks across the entire transaction, ImportConfig MUST block
	// until rollback completes and then commit its empty inventory cleanly
	// without rollback ever re-adding the imported-away token.
	enteredSecondInv := make(chan struct{})
	releaseSecondInv := make(chan struct{})
	var hooked atomic.Bool
	rootFaultFS := &round36PauseOnSaveFS{
		suffix:     "api_tokens.json",
		failRename: true,
		onCreateTemp: func() {
			if hooked.CompareAndSwap(false, true) {
				close(enteredSecondInv)
				<-releaseSecondInv
			}
		},
	}
	rootP.SetFileSystem(rootFaultFS)

	tenantCfg := &config.Config{DataPath: tenantP.ConfigDir(), ConfigPath: tenantP.ConfigDir(), APITokens: []config.APITokenRecord{*tok}}
	rootCfg := &config.Config{DataPath: baseDir, ConfigPath: baseDir, APITokens: []config.APITokenRecord{*tok}}
	m := &Monitor{
		orgID:       "org-a",
		config:      tenantCfg,
		persistence: tenantP,
	}
	m.SetInstanceAPITokenInventory(rootCfg, rootP)

	revokeDone := make(chan error, 1)
	go func() {
		_, rErr := m.revokeAPIToken(tok.ID)
		revokeDone <- rErr
	}()

	select {
	case <-enteredSecondInv:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for revokeAPIToken to reach second inventory save")
	}

	importDone := make(chan error, 1)
	go func() {
		importDone <- tenantP.ImportConfig(exported, "round36-tenant-pass")
	}()

	// ImportConfig must remain blocked while revokeAPIToken holds both locks.
	select {
	case err := <-importDone:
		t.Fatalf("tenant ImportConfig interleaved inside multi-inventory revocation (err=%v)", err)
	case <-time.After(120 * time.Millisecond):
	}

	close(releaseSecondInv)
	if rErr := <-revokeDone; rErr == nil {
		t.Fatalf("expected revokeAPIToken to fail when second inventory rename failed")
	}
	if iErr := <-importDone; iErr != nil {
		t.Fatalf("tenant ImportConfig failed after revocation completed: %v", iErr)
	}
	// Durable atomic writer must have synced the temp file before rename.
	if rootFaultFS.syncCalls.Load() == 0 {
		t.Fatalf("expected durable Sync() during API token revocation write")
	}
	// Final tenant inventory on disk must reflect the empty imported archive
	// (rollback ran BEFORE ImportConfig could enter and never resurrected tok).
	afterTokens, err := tenantP.LoadAPITokens()
	if err != nil {
		t.Fatalf("load tenant tokens after overlapping import: %v", err)
	}
	if len(afterTokens) != 0 {
		t.Fatalf("expected empty imported tenant inventory after serialized rollback+import, got %v", afterTokens)
	}
}

func TestRound35_TenantRuntimeConfigCopyRaceWithAPITokenMutation(t *testing.T) {
	t.Parallel()
	baseDir := t.TempDir()
	mt := config.NewMultiTenantPersistence(baseDir)
	tenantP, err := mt.GetPersistence("org-race")
	if err != nil {
		t.Fatalf("get tenant persistence: %v", err)
	}
	if err := tenantP.SaveAPITokens([]config.APITokenRecord{}); err != nil {
		t.Fatalf("seed tenant tokens: %v", err)
	}

	tok, err := config.NewAPITokenRecord("race-base-token.12345678", "Base", []string{config.ScopeAgentExec})
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	tok.Metadata = map[string]string{"bound_hostname": "node-1"}
	baseCfg := &config.Config{
		DataPath:   baseDir,
		ConfigPath: baseDir,
		APITokens:  []config.APITokenRecord{*tok},
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			config.Mu.Lock()
			if len(baseCfg.APITokens) > 0 {
				if baseCfg.APITokens[0].Metadata == nil {
					baseCfg.APITokens[0].Metadata = make(map[string]string)
				}
				baseCfg.APITokens[0].Metadata["bound_agent_id"] = "agent-x"
			}
			config.Mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if _, _, _, err := loadTenantRuntimeConfigWithTokenMeta(baseCfg, tenantP); err != nil {
				t.Errorf("loadTenantRuntimeConfigWithTokenMeta failed: %v", err)
				return
			}
		}
	}()
	wg.Wait()
}

// High #2 regression: a revocation that commits between tenant constructor load
// and MultiTenantMonitor.GetMonitor publication must be refreshed before
// exposing the monitor so the revoked credential cannot authenticate.
func TestRound37_TenantPublicationRefreshesRevocationCommittedAfterConstructorLoad(t *testing.T) {
	t.Parallel()
	baseDir := t.TempDir()
	orgID := "org-r37-pub-revoke"
	mtp := config.NewMultiTenantPersistence(baseDir)
	tenantP, err := mtp.GetPersistence(orgID)
	if err != nil {
		t.Fatalf("tenant persistence: %v", err)
	}
	rawTok := "r37-pub-revoke-token-0123456789abcdef01"
	tokRec, err := config.NewAPITokenRecord(rawTok, "tenant-tok", []string{config.ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	tokRec.OrgID = orgID
	if err := tenantP.SaveAPITokens([]config.APITokenRecord{*tokRec}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	baseCfg := &config.Config{DataPath: baseDir, ConfigPath: baseDir}
	mtm := NewMultiTenantMonitor(baseCfg, mtp, nil)
	t.Cleanup(func() { mtm.Stop() })

	// SetInitializer runs AFTER newTenantMonitor loads tokens from disk and
	// BEFORE GetMonitor publishes monitor into mtm.monitors[orgID].
	var revokedInInitializer atomic.Bool
	mtm.initializer = func(m *Monitor) {
		if revokedInInitializer.CompareAndSwap(false, true) {
			if err := tenantP.WithAPITokenWriteLock(func() error {
				return tenantP.SaveAPITokensAlreadyLocked([]config.APITokenRecord{})
			}); err != nil {
				t.Errorf("revoke tenant token during initializer: %v", err)
			}
		}
	}

	mon, err := mtm.GetMonitor(orgID)
	if err != nil {
		t.Fatalf("GetMonitor: %v", err)
	}
	if !revokedInInitializer.Load() {
		t.Fatal("expected initializer hook to run during GetMonitor")
	}
	config.Mu.Lock()
	_, ok := mon.GetConfig().ValidateAPIToken(rawTok)
	config.Mu.Unlock()
	if ok {
		t.Fatal("published tenant monitor authenticated a token that was revoked after constructor load")
	}
}

// Medium #3 regression: Reload must publish updated PULSE_TELEMETRY environment
// override flags so final disk consent checks match the reloaded config.
func TestRound37_ReloadPublishesTelemetryEnvOverrideFlags(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	p := config.NewConfigPersistence(dir)
	disabled := false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("SaveSystemSettings opt-out: %v", err)
	}
	cfg := &config.Config{
		DataPath:         dir,
		ConfigPath:       dir,
		TelemetryEnabled: false,
	}
	mtp := config.NewMultiTenantPersistence(dir)
	rm, err := NewReloadableMonitor(cfg, mtp, nil)
	if err != nil {
		t.Fatalf("NewReloadableMonitor: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		rm.Stop()
	})
	rm.Start(ctx)

	// Force telemetry ON via environment over persisted opt-out, then Reload.
	t.Setenv("PULSE_TELEMETRY", "true")
	if err := rm.Reload(); err != nil {
		t.Fatalf("Reload with PULSE_TELEMETRY=true: %v", err)
	}
	gen := config.TelemetryConsentGeneration()
	if !config.ConfirmTelemetryDiskConsentAtGen(dir, gen) {
		t.Fatal("expected ConfirmTelemetryDiskConsentAtGen=true after Reload with PULSE_TELEMETRY=true")
	}
	if config.IsTelemetryEnvForcedDisabled(dir) {
		t.Fatal("expected IsTelemetryEnvForcedDisabled=false when PULSE_TELEMETRY=true")
	}

	// Flip to PULSE_TELEMETRY=false and Reload.
	t.Setenv("PULSE_TELEMETRY", "false")
	if err := rm.Reload(); err != nil {
		t.Fatalf("Reload with PULSE_TELEMETRY=false: %v", err)
	}
	gen2 := config.TelemetryConsentGeneration()
	if config.ConfirmTelemetryDiskConsentAtGen(dir, gen2) {
		t.Fatal("expected ConfirmTelemetryDiskConsentAtGen=false after Reload with PULSE_TELEMETRY=false")
	}
	if !config.IsTelemetryEnvForcedDisabled(dir) {
		t.Fatal("expected IsTelemetryEnvForcedDisabled=true after Reload with PULSE_TELEMETRY=false")
	}
}

// High #6 regression: if a tenant token-revision retry drops mtm.mu while an
// instance settings update (e.g. removing private webhook CIDRs) commits,
// GetMonitor must re-reconcile instance settings before publishing the monitor.
func TestRound38_TenantTokenRevisionRetryAlsoReconcilesConcurrentInstanceSettings(t *testing.T) {
	t.Parallel()
	baseDir := t.TempDir()
	orgID := "org-r38-both-gens"
	mtp := config.NewMultiTenantPersistence(baseDir)
	rootP, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatalf("root persistence: %v", err)
	}
	if err := rootP.SaveSystemSettings(config.SystemSettings{
		WebhookAllowedPrivateCIDRs: "10.0.0.0/8",
	}); err != nil {
		t.Fatalf("save initial system settings: %v", err)
	}
	tenantP, err := mtp.GetPersistence(orgID)
	if err != nil {
		t.Fatalf("tenant persistence: %v", err)
	}
	rawTok := "r38-both-gens-token-0123456789abcdef012"
	tokRec, err := config.NewAPITokenRecord(rawTok, "tenant-tok", []string{config.ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	tokRec.OrgID = orgID
	if err := tenantP.SaveAPITokens([]config.APITokenRecord{*tokRec}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	baseCfg := &config.Config{
		DataPath:   baseDir,
		ConfigPath: baseDir,
		PublicURL:  "https://old.example",
	}
	mtm := NewMultiTenantMonitor(baseCfg, mtp, nil)
	t.Cleanup(func() { mtm.Stop() })

	// Inside initializer: revoke the tenant token (triggering a token-revision
	// retry) AND concurrently update instance settings (clearing private CIDRs +
	// updating PublicURL) so the unified publication loop must converge BOTH.
	var hooked atomic.Bool
	mtm.initializer = func(m *Monitor) {
		if hooked.CompareAndSwap(false, true) {
			if err := tenantP.WithAPITokenWriteLock(func() error {
				return tenantP.SaveAPITokensAlreadyLocked([]config.APITokenRecord{})
			}); err != nil {
				t.Errorf("revoke tenant token: %v", err)
			}
			if err := rootP.SaveSystemSettings(config.SystemSettings{
				WebhookAllowedPrivateCIDRs: "",
			}); err != nil {
				t.Errorf("clear private CIDRs: %v", err)
			}
			mtm.UpdateInstanceSettings(func() {
				baseCfg.PublicURL = "https://updated.example"
			})
		}
	}

	mon, err := mtm.GetMonitor(orgID)
	if err != nil {
		t.Fatalf("GetMonitor: %v", err)
	}
	config.Mu.Lock()
	_, ok := mon.GetConfig().ValidateAPIToken(rawTok)
	config.Mu.Unlock()
	if ok {
		t.Fatal("published tenant monitor still authenticated revoked token")
	}
	if nm := mon.GetNotificationManager(); nm != nil {
		if err := nm.ValidateWebhookURL("http://10.1.2.3/hook"); err == nil {
			t.Fatal("published tenant monitor retained superseded private webhook CIDR 10.0.0.0/8")
		}
	}
}

// Round 42 High #2 & Medium #6 regression:
//  1. RevokeAPIToken rejects ambiguous duplicate IDs across orgs in the shared
//     instance inventory instead of deleting another org's credential.
//  2. Multi-inventory revocation with two distinct *ConfigPersistence handles
//     aliasing the same directory deduplicates via LockKey() without deadlock.
func TestRound42_RevokeAPITokenRejectsAmbiguousCrossOrgIDAndDeduplicatesAliasedLocks(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	sharedID := "dup-cross-org-id"
	otherOrgTok, err := config.NewAPITokenRecord("r42-other-org-tok-0123456789abcdef", "other-org", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord(other): %v", err)
	}
	otherOrgTok.ID = sharedID
	otherOrgTok.OrgID = "org-b"
	otherOrgTok.OrgIDs = []string{"org-b"}
	otherOrgTok.CreatedAt = time.Now().UTC()

	myOrgTok, err := config.NewAPITokenRecord("r42-my-org-tok-0123456789abcdef01", "my-org", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord(mine): %v", err)
	}
	myOrgTok.ID = sharedID
	myOrgTok.OrgID = "org-a"
	myOrgTok.OrgIDs = []string{"org-a"}
	myOrgTok.CreatedAt = time.Now().UTC().Add(-time.Hour)

	pAbs := config.NewConfigPersistence(dir)
	pRel := config.NewConfigPersistence(".")
	instCfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*otherOrgTok, *myOrgTok},
	}
	instCfg.SortAPITokens()
	if err := pAbs.SaveAPITokens(instCfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	orgCfg := &config.Config{DataPath: dir, ConfigPath: dir}
	m, err := New(orgCfg)
	if err != nil {
		t.Fatalf("New monitor: %v", err)
	}
	t.Cleanup(func() { m.Stop() })
	m.SetOrgID("org-a")
	m.persistence = pRel
	m.SetInstanceAPITokenInventory(instCfg, pAbs)

	invs := m.APITokenInventories()
	if len(invs) != 2 || invs[0].Persistence != pRel || invs[1].Persistence != pAbs || invs[0].Persistence == invs[1].Persistence {
		t.Fatalf("expected 2 distinct aliased inventory handles (pRel, pAbs), got %+v", invs)
	}
	if invs[0].Persistence.LockKey() == "" || invs[0].Persistence.LockKey() != invs[1].Persistence.LockKey() {
		t.Fatalf("expected identical non-empty LockKey for aliased handles, got %q vs %q", invs[0].Persistence.LockKey(), invs[1].Persistence.LockKey())
	}

	// Both LockKey deduplication (pRel == pAbs) AND ambiguous cross-org ID rejection run here!
	done := make(chan error, 1)
	go func() {
		_, revErr := m.revokeAPIToken(sharedID)
		done <- revErr
	}()
	select {
	case revErr := <-done:
		if revErr == nil {
			t.Fatal("expected RevokeAPIToken to reject ambiguous cross-org duplicate ID")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RevokeAPIToken deadlocked double-locking aliased relative/absolute persistence handles")
	}

	// Confirm org-b's token was NOT deleted.
	config.Mu.RLock()
	foundOther := false
	for _, tok := range instCfg.APITokens {
		if tok.OrgID == "org-b" && tok.Hash == otherOrgTok.Hash {
			foundOther = true
		}
	}
	config.Mu.RUnlock()
	if !foundOther {
		t.Fatal("org-a revocation deleted org-b's credential")
	}
}

// Round 44 Medium #1 regression: tenant runtime config loaded via
// loadTenantRuntimeConfigWithTokenMeta must bind its OWN canonical directory
// key rather than inheriting root's key from base.DeepCopy(), so a pending
// root import does not falsely suppress tenant-only authentication.
func TestRound44_TenantConfigBindsOwnCanonicalDirKeyNotRootImportFence(t *testing.T) {
	t.Parallel()
	rootDir := t.TempDir()
	tenantDir := t.TempDir()

	rootP := config.NewConfigPersistence(rootDir)
	tenantP := config.NewConfigPersistence(tenantDir)
	baseCfg := &config.Config{DataPath: rootDir, ConfigPath: rootDir}
	baseCfg.BindCanonicalDirKeys()

	tenantCfg, _, _, err := loadTenantRuntimeConfigWithTokenMeta(baseCfg, tenantP)
	if err != nil {
		t.Fatalf("loadTenantRuntimeConfigWithTokenMeta: %v", err)
	}

	// Mark a real pending root import in rootDir (NOT tenantDir).
	tok, err := config.NewAPITokenRecord("r44-root-import-tok-0123456789abcd", "root-tok", []string{config.ScopeMonitoringRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	if err := rootP.SaveAPITokens([]config.APITokenRecord{*tok}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	exported, err := rootP.ExportConfig("r44-tenant-fence-pass")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	if err := rootP.ImportConfig(exported, "r44-tenant-fence-pass"); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	gen, pending := rootP.RootTokensImportPending()
	if !pending {
		t.Fatal("expected rootP import pending")
	}
	t.Cleanup(func() { rootP.ClearRootTokensImportPending(gen) })

	if !config.HasPendingRootTokensImportForConfig(baseCfg) {
		t.Fatal("expected root config to see pending root import")
	}
	if config.HasPendingRootTokensImportForConfig(tenantCfg) {
		t.Fatal("tenant config inherited root canonical dir key and saw root import fence")
	}
}

// Round 45 High #1 regression: removing an agent (including UninstallHostAgent
// requiring durable revocation at monitor_agents.go:790) must fail closed when
// another record with a different ID shares the same credential hash, so a
// bearer can never remain valid after Pulse reports revocation succeeded.
func TestRound45_UninstallHostAgentRefusesRevocationOnDuplicateHash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	recA, err := config.NewAPITokenRecord("r45-dup-hash-tok-0123456789abcdef01", "host-agent-a", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("recA: %v", err)
	}
	recB := recA.Clone()
	recB.ID = "tok-different-id-same-hash"
	recB.Name = "host-agent-b"

	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*recA, recB},
	}
	cfg.BindCanonicalDirKeys()
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	mon, err := New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { mon.Stop() })
	mon.persistence = p
	mon.state.UpsertHost(models.Host{
		ID:       "host-r45-dup",
		Hostname: "host-r45-dup.local",
		TokenID:  recA.ID,
	})

	if _, err := mon.UninstallHostAgent("host-r45-dup", recA.ID); err == nil {
		t.Fatal("expected UninstallHostAgent to fail closed when another record shares the credential hash")
	}

	// Neither record may have been removed from memory or disk.
	config.Mu.RLock()
	liveCount := len(cfg.APITokens)
	config.Mu.RUnlock()
	if liveCount != 2 {
		t.Fatalf("expected both token records preserved after ambiguous revocation refusal, got %d", liveCount)
	}
	diskTokens, err := p.LoadAPITokens()
	if err != nil {
		t.Fatalf("LoadAPITokens: %v", err)
	}
	if len(diskTokens) != 2 {
		t.Fatalf("expected both token records preserved on disk, got %d", len(diskTokens))
	}
}

// Round 46 High #6 (Part B): Live Reload transitioning to PULSE_TELEMETRY=false
// must drain any admitted root/tenant activity writer paused between its final
// consent check and tally publication before Reload returns.
func TestRound46_LiveReloadOptOutDrainsAdmittedActivityWriter(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}
	t.Setenv("PULSE_DATA_DIR", dir)
	t.Setenv("PULSE_TELEMETRY", "true")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	cfg.DataPath = dir
	cfg.ConfigPath = dir

	rm, err := NewReloadableMonitor(cfg, nil, nil)
	if err != nil {
		t.Fatalf("NewReloadableMonitor: %v", err)
	}
	rm.Start(context.Background())
	t.Cleanup(func() { rm.Stop() })

	// Simulate an activity writer paused inside AcquireRootActivityConsentBarrier
	// between its final consent check and tally file publication.
	releaseWriter := config.AcquireRootActivityConsentBarrier(dir)

	t.Setenv("PULSE_TELEMETRY", "false")
	reloadDone := make(chan error, 1)
	go func() {
		reloadDone <- rm.Reload()
	}()

	select {
	case err := <-reloadDone:
		releaseWriter()
		t.Fatalf("expected Reload opt-out to wait for admitted activity writer barrier before returning, returned early with err=%v", err)
	case <-time.After(150 * time.Millisecond):
		// Good: Reload is waiting to drain the in-flight writer.
	}

	releaseWriter()
	select {
	case err := <-reloadDone:
		if err != nil {
			t.Fatalf("Reload after writer release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reload did not complete after admitted activity writer released barrier")
	}
}

func TestRound48_M1_SelfUninstallTombstoneFailurePreservesTokenAndHashScopedTombstoneAllowsReplacement(t *testing.T) {
	// Strict self-uninstall verifies the process-wide token generation before
	// writing the tombstone and checks it again before revocation. Token writes
	// in parallel tests can invalidate it even with separate data directories.
	// Part A: Continuity write failure during self-uninstall must NOT strand host with token deleted.
	dirA := t.TempDir()
	pA := config.NewConfigPersistence(dirA)
	tokA := config.APITokenRecord{
		ID:     "tok-r48-m1-a",
		Name:   "agent-a",
		Hash:   "hash-r48-m1-a-00000000000000000000000000000000000000000000000000",
		Scopes: []string{config.ScopeAgentReport},
	}
	cfgA := &config.Config{DataPath: dirA, ConfigPath: dirA, APITokens: []config.APITokenRecord{tokA}}
	if err := pA.SaveAPITokens(cfgA.APITokens); err != nil {
		t.Fatalf("SaveAPITokens A: %v", err)
	}
	monA, err := New(cfgA)
	if err != nil {
		t.Fatalf("New monA: %v", err)
	}
	t.Cleanup(func() { monA.Stop() })
	monA.state.UpsertHost(models.Host{
		ID:        "host-r48-m1-a",
		Hostname:  "host-r48-m1-a",
		TokenID:   tokA.ID,
		TokenHash: tokA.Hash,
	})
	// Obstruct publication after New has loaded the empty journal. An
	// unexpected pre-existing path is a setup failure, not something to erase.
	contPath := filepath.Join(dirA, "host_continuity.json")
	if err := os.Mkdir(contPath, 0700); err != nil {
		t.Fatalf("mkdir blocking continuity path: %v", err)
	}

	_, err = monA.UninstallHostAgentForCredential("host-r48-m1-a", tokA.ID, UninstallCredentialCheck{
		ExpectedHash:             tokA.Hash,
		RequiredScope:            config.ScopeAgentReport,
		AuthInventories:          monA.APITokenInventories(),
		RequireStrictInventories: true,
	})
	if err == nil || !strings.HasPrefix(err.Error(), "persist host agent removal tombstone: ") {
		t.Fatalf("Part A: expected a durable tombstone write error, got %v", err)
	}
	if live := monA.APITokenSnapshot(); len(live) != 1 || live[0].ID != tokA.ID || live[0].Hash != tokA.Hash {
		t.Fatal("Part A: failed tombstone write must preserve the live credential")
	}
	disk, err := pA.LoadAPITokens()
	if err != nil {
		t.Fatalf("Part A: reload persisted credential: %v", err)
	}
	if len(disk) != 1 || disk[0].ID != tokA.ID || disk[0].Hash != tokA.Hash {
		t.Fatal("Part A: failed tombstone write must preserve the persisted credential")
	}

	// Part B: Successful durable self-uninstall records RemovedTokenHash, blocking the
	// old hash across restart while allowing a replacement credential with a new hash!
	dirB := t.TempDir()
	pB := config.NewConfigPersistence(dirB)
	tokOld := config.APITokenRecord{
		ID:     "tok-r48-m1-b",
		Name:   "agent-b",
		Hash:   "hash-r48-m1-old-000000000000000000000000000000000000000000000000",
		Scopes: []string{config.ScopeAgentReport},
	}
	cfgB := &config.Config{DataPath: dirB, ConfigPath: dirB, APITokens: []config.APITokenRecord{tokOld}}
	if err := pB.SaveAPITokens(cfgB.APITokens); err != nil {
		t.Fatalf("SaveAPITokens B: %v", err)
	}
	monB, err := New(cfgB)
	if err != nil {
		t.Fatalf("New monB: %v", err)
	}
	stopB := sync.OnceValue(monB.stop)
	t.Cleanup(func() { _ = stopB() })
	monB.state.UpsertHost(models.Host{
		ID:        "host-r48-m1-b",
		Hostname:  "host-r48-m1-b",
		TokenID:   tokOld.ID,
		TokenHash: tokOld.Hash,
	})
	if _, err := monB.UninstallHostAgentForCredential("host-r48-m1-b", tokOld.ID, UninstallCredentialCheck{
		ExpectedHash:             tokOld.Hash,
		RequiredScope:            config.ScopeAgentReport,
		AuthInventories:          monB.APITokenInventories(),
		RequireStrictInventories: true,
	}); err != nil {
		t.Fatalf("Part B uninstall: %v", err)
	}
	revoked, err := pB.LoadAPITokens()
	if err != nil {
		t.Fatalf("Part B: reload persisted credentials: %v", err)
	}
	if len(revoked) != 0 {
		t.Fatal("Part B: successful tombstone write and uninstall must revoke the persisted credential")
	}

	// Stop the writer before reopening the same installation, as on restart.
	if err := stopB(); err != nil {
		t.Fatalf("Part B: stop original monitor: %v", err)
	}
	// Reload fresh monitor from persisted durable tombstone.
	tokReplacement := config.APITokenRecord{
		ID:     tokOld.ID,
		Name:   "agent-b-replacement",
		Hash:   "hash-r48-m1-new-000000000000000000000000000000000000000000000000",
		Scopes: []string{config.ScopeAgentReport},
	}
	cfgB2 := &config.Config{DataPath: dirB, ConfigPath: dirB, APITokens: []config.APITokenRecord{tokReplacement}}
	monB2, err := New(cfgB2)
	if err != nil {
		t.Fatalf("New monB2: %v", err)
	}
	t.Cleanup(func() { monB2.Stop() })

	if _, blockedOld := monB2.lookupRemovedHostAgentForHash("host-r48-m1-b", "host-r48-m1-b", "", tokOld.ID, tokOld.Hash); !blockedOld {
		t.Fatal("Part B: expected old removed credential hash to remain blocked after restart")
	}
	if _, blockedNew := monB2.lookupRemovedHostAgentForHash("host-r48-m1-b", "host-r48-m1-b", "", tokReplacement.ID, tokReplacement.Hash); blockedNew {
		t.Fatal("Part B: expected replacement credential with different hash NOT blocked by hash-scoped tombstone")
	}
}
