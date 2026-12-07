package configapi

import (
	"context"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func TestRound35_ProxmoxBootstrapRevalidatesScopeOrgAndConditionalRollback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawToken := "pve-r35-bootstrap-token.12345678"
	rec, err := config.NewAPITokenRecord(rawToken, "PVE Install", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	rec.OrgIDs = []string{"org-a"}
	rec.Metadata = map[string]string{
		"owner_user_id":              "admin",
		"install_type":               "pve",
		"issued_via":                 agentInstallIssuedViaConfig,
		agentInstallTokenIssuedAtKey: time.Now().UTC().Format(time.RFC3339),
	}
	if err := p.SaveAPITokens([]config.APITokenRecord{*rec}); err != nil {
		t.Fatalf("save initial token: %v", err)
	}

	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*rec},
	}
	h := newTestConfigHandlers(t, cfg)
	req := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.10:8006",
		ServerName: "pve1",
		Source:     "agent",
	}
	ctx := context.WithValue(context.Background(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          rec.ID,
		tokenHash:        rec.Hash,
		ownerUser:        "admin",
		requestOrgID:     "org-a",
		inventoryCfg:     cfg,
		installBootstrap: true,
	})

	// Narrow scope on disk (drop ScopeAgentReport) keeping same ID/hash/owner.
	narrowed := rec.Clone()
	narrowed.Scopes = []string{config.ScopeMonitoringRead}
	if err := p.SaveAPITokens([]config.APITokenRecord{narrowed}); err != nil {
		t.Fatalf("save narrowed scope token: %v", err)
	}
	if allowed, prepErr := h.prepareProxmoxInstallBootstrap(ctx, req); allowed || prepErr == nil {
		t.Fatalf("prepare must reject token whose ScopeAgentReport was removed on disk: allowed=%v err=%v", allowed, prepErr)
	}
	if _, compErr := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName); compErr == nil {
		t.Fatalf("complete must reject token whose ScopeAgentReport was removed on disk")
	}

	// Restore scope, but move org binding on disk to org-b.
	movedOrg := rec.Clone()
	movedOrg.OrgIDs = []string{"org-b"}
	if err := p.SaveAPITokens([]config.APITokenRecord{movedOrg}); err != nil {
		t.Fatalf("save moved-org token: %v", err)
	}
	if allowed, prepErr := h.prepareProxmoxInstallBootstrap(ctx, req); allowed || prepErr == nil {
		t.Fatalf("prepare must reject token reassigned to org-b on disk: allowed=%v err=%v", allowed, prepErr)
	}
	if _, compErr := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName); compErr == nil {
		t.Fatalf("complete must reject token reassigned to org-b on disk")
	}

	// Restore valid token, complete consumption, then simulate a newer disk
	// update modifying consumption metadata before rollback runs.
	if err := p.SaveAPITokens([]config.APITokenRecord{*rec}); err != nil {
		t.Fatalf("restore valid token: %v", err)
	}
	consumption, err := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName)
	if err != nil || consumption == nil {
		t.Fatalf("expected valid completion: consumption=%v err=%v", consumption, err)
	}

	diskTokens, err := p.LoadAPITokens()
	if err != nil || len(diskTokens) != 1 {
		t.Fatalf("load completed token: len=%d err=%v", len(diskTokens), err)
	}
	newer := diskTokens[0].Clone()
	newer.Metadata[proxmoxInstallRegistrationHostKey] = "https://10.0.0.99:8006"
	if err := p.SaveAPITokens([]config.APITokenRecord{newer}); err != nil {
		t.Fatalf("save newer metadata: %v", err)
	}

	// Rollback must NOT clobber the newer metadata.
	h.rollbackProxmoxInstallBootstrap(ctx, consumption)
	afterRollback, err := p.LoadAPITokens()
	if err != nil || len(afterRollback) != 1 {
		t.Fatalf("load after rollback: len=%d err=%v", len(afterRollback), err)
	}
	if got := afterRollback[0].Metadata[proxmoxInstallRegistrationHostKey]; got != "https://10.0.0.99:8006" {
		t.Fatalf("rollback clobbered newer metadata: got %q want %q", got, "https://10.0.0.99:8006")
	}
}

func TestRound36_ProxmoxBootstrapEnforcesInventoryOwnershipOnSharedInstanceToken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawToken := "pve-r36-shared-org-token.12345678"
	rec, err := config.NewAPITokenRecord(rawToken, "Tenant PVE Install", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	rec.OrgIDs = []string{"org-a"}
	rec.Metadata = map[string]string{
		"owner_user_id":              "admin",
		"install_type":               "pve",
		"issued_via":                 agentInstallIssuedViaConfig,
		agentInstallTokenIssuedAtKey: time.Now().UTC().Format(time.RFC3339),
	}
	if err := p.SaveAPITokens([]config.APITokenRecord{*rec}); err != nil {
		t.Fatalf("save initial token: %v", err)
	}

	rootCfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*rec},
	}
	tenantDir := t.TempDir()
	tenantCfg := &config.Config{DataPath: tenantDir, ConfigPath: tenantDir}
	tenantMon, err := monitoring.New(tenantCfg)
	if err != nil {
		t.Fatalf("new tenant monitor: %v", err)
	}
	tenantMon.SetOrgID("org-a")
	tenantMon.SetInstanceAPITokenInventory(rootCfg, p)

	h := newTestConfigHandlers(t, rootCfg)
	h.SetMonitor(tenantMon)

	req := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.10:8006",
		ServerName: "pve-org-a",
		Source:     "agent",
	}
	ctx := context.WithValue(context.Background(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          rec.ID,
		tokenHash:        rec.Hash,
		ownerUser:        "admin",
		requestOrgID:     "org-a",
		inventoryCfg:     rootCfg,
		installBootstrap: true,
	})

	// Complete once while exclusively owned by org-a so we also get a consumption record for rollback.
	consumption, err := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName)
	if err != nil || consumption == nil {
		t.Fatalf("expected initial exclusive-org completion to succeed: consumption=%v err=%v", consumption, err)
	}

	// Now widen token on disk to share with org-b (inventory.Owns must now reject).
	diskTokens, err := p.LoadAPITokens()
	if err != nil || len(diskTokens) != 1 {
		t.Fatalf("load completed token: len=%d err=%v", len(diskTokens), err)
	}
	shared := diskTokens[0].Clone()
	shared.OrgIDs = []string{"org-a", "org-b"}
	if err := p.SaveAPITokens([]config.APITokenRecord{shared}); err != nil {
		t.Fatalf("save shared-org token: %v", err)
	}

	// Rollback must be refused because tenant org-a no longer exclusively owns the shared token.
	h.rollbackProxmoxInstallBootstrap(ctx, consumption)
	afterRollback, err := p.LoadAPITokens()
	if err != nil || len(afterRollback) != 1 {
		t.Fatalf("load after refused rollback: len=%d err=%v", len(afterRollback), err)
	}
	if afterRollback[0].Metadata[proxmoxInstallRegistrationCompletedKey] != "true" {
		t.Fatalf("rollback mutated shared-org token that inventory no longer owns")
	}

	// Also reset completion metadata on the shared-org token and verify prepare & complete reject it.
	unspentShared := rec.Clone()
	unspentShared.OrgIDs = []string{"org-a", "org-b"}
	if err := p.SaveAPITokens([]config.APITokenRecord{unspentShared}); err != nil {
		t.Fatalf("save unspent shared-org token: %v", err)
	}
	if allowed, prepErr := h.prepareProxmoxInstallBootstrap(ctx, req); allowed || prepErr == nil {
		t.Fatalf("prepare must reject shared-org instance token: allowed=%v err=%v", allowed, prepErr)
	}
	if _, compErr := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName); compErr == nil {
		t.Fatalf("complete must reject shared-org instance token")
	}
}

// Round 40 High #2 regression: Proxmox bootstrap hostname binding and grant
// consumption must apply first-matching-hash semantics on the sorted inventory
// and reject a shadowed grant.
func TestRound40_ProxmoxBootstrapRejectsShadowedGrant(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawTok := "r40-shadow-pve-bootstrap-0123456789abcdef"
	older, err := config.NewAPITokenRecord(rawTok, "pve-bootstrap-old", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	older.CreatedAt = time.Now().UTC().Add(-2 * time.Hour)
	older.Metadata = map[string]string{
		"owner_user_id":                   "admin",
		proxmoxInstallRegistrationTypeKey: "pve",
	}
	shadow := older.Clone()
	shadow.ID = "pve-bootstrap-shadow-newer"
	shadow.Name = "pve-bootstrap-shadow"
	shadow.Scopes = []string{config.ScopeMonitoringRead}
	shadow.CreatedAt = time.Now().UTC()

	// Persist unsorted (older first on disk, shadow second) so SortAPITokens is
	// exercised before first-hash selection.
	if err := p.SaveAPITokens([]config.APITokenRecord{*older, shadow}); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	rootCfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*older, shadow},
	}
	rootMon, err := monitoring.New(rootCfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	rootMon.SetOrgID("default")
	rootMon.SetInstanceAPITokenInventory(rootCfg, p)

	h := newTestConfigHandlers(t, rootCfg)
	h.SetMonitor(rootMon)

	req := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.22:8006",
		ServerName: "pve-shadow-host",
		Source:     "agent",
	}
	ctx := context.WithValue(context.Background(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          older.ID,
		tokenHash:        older.Hash,
		ownerUser:        "admin",
		requestOrgID:     "default",
		inventoryCfg:     rootCfg,
		installBootstrap: true,
	})

	if allowed, prepErr := h.prepareProxmoxInstallBootstrap(ctx, req); allowed || prepErr == nil {
		t.Fatalf("prepare must reject shadowed bootstrap grant: allowed=%v err=%v", allowed, prepErr)
	}
	if _, compErr := h.completeProxmoxInstallBootstrap(ctx, req, req.Host, req.ServerName); compErr == nil {
		t.Fatal("complete must reject shadowed bootstrap grant")
	}
	diskAfter, err := p.LoadAPITokens()
	if err != nil {
		t.Fatalf("LoadAPITokens: %v", err)
	}
	for _, rec := range diskAfter {
		if rec.ID == older.ID && rec.Metadata["bound_hostname"] != "" {
			t.Fatalf("shadowed prepare mutated bound_hostname on older grant: %+v", rec.Metadata)
		}
	}
}

// Round 41 High #5 regression: proxmoxInstallBootstrapAvailable,
// agentAutoRegisterAuthority, and agentAutoRegisterAuthorityStands must all
// apply hash-first selection and reject a shadowed credential.
func TestRound41_ProxmoxAutoRegAuthorityRejectsShadowedToken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawTok := "r41-shadow-autoreg-auth-0123456789abcdef"
	older, err := config.NewAPITokenRecord(rawTok, "pve-old", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	older.CreatedAt = time.Now().UTC().Add(-2 * time.Hour)
	older.Metadata = map[string]string{
		"owner_user_id":                   "admin",
		proxmoxInstallRegistrationTypeKey: "pve",
		proxmoxInstallRegistrationHostKey: "https://10.0.0.55:8006",
	}
	shadow := older.Clone()
	shadow.ID = "pve-shadow-newer"
	shadow.Scopes = []string{config.ScopeMonitoringRead}
	shadow.CreatedAt = time.Now().UTC()

	rootCfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*older, shadow},
	}
	rootMon, err := monitoring.New(rootCfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { rootMon.Stop() })
	rootMon.SetOrgID("default")
	rootMon.SetInstanceAPITokenInventory(rootCfg, p)

	h := newTestConfigHandlers(t, rootCfg)
	h.SetMonitor(rootMon)

	req := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.55:8006",
		ServerName: "pve-shadow-auth",
		Source:     "agent",
	}
	ctx := context.WithValue(context.Background(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          older.ID,
		tokenHash:        older.Hash,
		ownerUser:        "admin",
		requestOrgID:     "default",
		inventoryCfg:     rootCfg,
		installBootstrap: true,
	})

	if h.proxmoxInstallBootstrapAvailable(ctx, req) {
		t.Fatal("proxmoxInstallBootstrapAvailable accepted shadowed token")
	}
	authz := h.agentAutoRegisterAuthority(ctx, req)
	if authz.installGrant || len(authz.ownedHosts) != 0 {
		t.Fatalf("agentAutoRegisterAuthority granted authority to shadowed token: %+v", authz)
	}
	if h.agentAutoRegisterAuthorityStands(ctx, req, agentAutoRegisterAuthority{nodeType: "pve", installGrant: true}) {
		t.Fatal("agentAutoRegisterAuthorityStands accepted shadowed token")
	}
}

// Round 41 High #6 & Medium #5 regression:
//  1. A failed SaveNodesConfig during HandleCanonicalAutoRegister must leave live
//     PVEInstances/PBSInstances untouched so unpersisted nodes/credentials never
//     remain in memory and a retry persists cleanly.
//  2. Concurrent HandleCanonicalAutoRegister and concurrent telemetry-style reads
//     under config.Mu.RLock must have zero data races under -race.
func TestRound41_FailedProxmoxAutoRegLeavesLiveConfigUntouchedAndRaceFree(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	h := newTestConfigHandlers(t, cfg)

	// Make nodes.enc a directory so SaveNodesConfig fails deterministically.
	nodesPath := dir + "/nodes.enc"
	if err := os.MkdirAll(nodesPath, 0o700); err != nil {
		t.Fatalf("seed blocking nodes.enc dir: %v", err)
	}

	makeReq := func(host, name string) *AutoRegisterRequest {
		return &AutoRegisterRequest{
			Type:       "pve",
			Host:       host,
			ServerName: name,
			TokenID:    "pulse-monitor@pve!pulse-agent",
			TokenValue: "00000000-0000-0000-0000-000000000001",
			Source:     "script",
		}
	}

	recFail := httptest.NewRecorder()
	httpReqFail := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
	h.HandleCanonicalAutoRegister(recFail, httpReqFail, makeReq("https://10.0.0.61:8006", "pve-fail"), "127.0.0.1")
	if recFail.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when SaveNodesConfig fails, got %d (%s)", recFail.Code, recFail.Body.String())
	}
	config.Mu.RLock()
	liveCount := len(cfg.PVEInstances)
	config.Mu.RUnlock()
	if liveCount != 0 {
		t.Fatalf("failed HandleCanonicalAutoRegister left %d unpersisted PVEInstances live in memory", liveCount)
	}

	// Remove blocker so retry succeeds while a concurrent telemetry-style reader
	// continuously reads len(PVEInstances)+len(PBSInstances)+len(PMGInstances)
	// under config.Mu.RLock().
	if err := os.Remove(nodesPath); err != nil {
		t.Fatalf("remove nodes.enc blocker: %v", err)
	}
	stopReader := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReader:
				return
			default:
				config.Mu.RLock()
				_ = len(cfg.PVEInstances) + len(cfg.PBSInstances) + len(cfg.PMGInstances)
				config.Mu.RUnlock()
			}
		}
	}()

	recOK := httptest.NewRecorder()
	httpReqOK := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
	h.HandleCanonicalAutoRegister(recOK, httpReqOK, makeReq("https://10.0.0.61:8006", "pve-fail"), "127.0.0.1")
	close(stopReader)
	readerWG.Wait()

	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on retry after storage recovery, got %d (%s)", recOK.Code, recOK.Body.String())
	}
	config.Mu.RLock()
	finalCount := len(cfg.PVEInstances)
	config.Mu.RUnlock()
	if finalCount != 1 {
		t.Fatalf("expected 1 published PVEInstance after successful retry, got %d", finalCount)
	}
}

// Round 42 High #5 regression: HandleCanonicalAutoRegister must join the shared
// acquireNodeEdit gate after credential probing and merge into the latest
// inventory so concurrent operator edits (TLS pin, VerifySSL, unrelated nodes)
// committed during credential verification are preserved.
func TestRound42_ProxmoxAutoRegPreservesConcurrentOperatorTLSEdit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawTok := "r42-autoreg-merge-tok-0123456789abcdef"
	rec, err := config.NewAPITokenRecord(rawTok, "pve-merge", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	rec.Metadata = map[string]string{
		"owner_user_id":                        "admin",
		proxmoxInstallRegistrationTypeKey:      "pve",
		proxmoxInstallRegistrationHostKey:      "https://10.0.0.70:8006",
		proxmoxInstallRegistrationCompletedKey: "true",
	}
	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*rec},
		PVEInstances: []config.PVEInstance{{
			Name:       "pve-merge",
			Host:       "https://10.0.0.70:8006",
			TokenName:  "pulse-monitor@pve!old",
			TokenValue: "old-secret",
			VerifySSL:  false,
		}},
	}
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	if err := p.SaveNodesConfig(cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances); err != nil {
		t.Fatalf("SaveNodesConfig: %v", err)
	}
	mon, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { mon.Stop() })
	mon.SetOrgID("default")
	mon.SetInstanceAPITokenInventory(cfg, p)
	h := newTestConfigHandlers(t, cfg)
	h.SetMonitor(mon)

	// Part A: concurrent unrelated operator edit (adding PBS) during verification
	// must be preserved while the verified PVE credential update succeeds.
	origVerify := verifyAutoRegisterCredential
	verifyAutoRegisterCredential = func(_ context.Context, _ string, _ proxmox.ClientConfig) error {
		release, editErr := h.acquireNodeEdit(context.Background(), p.DataDir())
		if editErr != nil {
			return editErr
		}
		defer release()
		config.Mu.Lock()
		cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{
			Name: "pbs-concurrent-op",
			Host: "https://10.0.0.71:8007",
		})
		config.Mu.Unlock()
		return nil
	}
	t.Cleanup(func() { verifyAutoRegisterCredential = origVerify })

	autoReq := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.70:8006",
		ServerName: "pve-merge",
		TokenID:    "pulse-monitor@pve!pulse-rotated",
		TokenValue: "new-secret",
		Source:     "agent",
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
	httpReq = httpReq.WithContext(context.WithValue(httpReq.Context(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          rec.ID,
		tokenHash:        rec.Hash,
		ownerUser:        "admin",
		requestOrgID:     "default",
		inventoryCfg:     cfg,
		installBootstrap: false,
	}))
	recResp := httptest.NewRecorder()
	h.HandleCanonicalAutoRegister(recResp, httpReq, autoReq, "127.0.0.1")
	if recResp.Code != http.StatusOK {
		t.Fatalf("expected 200 preserving unrelated PBS edit, got %d (%s)", recResp.Code, recResp.Body.String())
	}

	config.Mu.RLock()
	if len(cfg.PVEInstances) != 1 || cfg.PVEInstances[0].TokenValue != "new-secret" {
		config.Mu.RUnlock()
		t.Fatalf("expected rotated token applied, got %+v", cfg.PVEInstances)
	}
	if len(cfg.PBSInstances) != 1 || cfg.PBSInstances[0].Name != "pbs-concurrent-op" {
		config.Mu.RUnlock()
		t.Fatalf("auto-registration dropped concurrent operator PBS addition: %+v", cfg.PBSInstances)
	}
	config.Mu.RUnlock()

	// Part B (Round 43 High #3): if an operator changes the target's TLS pin or
	// CA policy while verification is in flight, auto-registration must fail
	// closed with 409 Conflict instead of committing an unverified secret.
	verifyAutoRegisterCredential = func(_ context.Context, _ string, _ proxmox.ClientConfig) error {
		release, editErr := h.acquireNodeEdit(context.Background(), p.DataDir())
		if editErr != nil {
			return editErr
		}
		defer release()
		config.Mu.Lock()
		cfg.PVEInstances[0].VerifySSL = true
		cfg.PVEInstances[0].VerifySSLExplicit = true
		cfg.PVEInstances[0].Fingerprint = "AA:BB:CC:DD"
		config.Mu.Unlock()
		return nil
	}
	autoReq2 := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.70:8006",
		ServerName: "pve-merge",
		TokenID:    "pulse-monitor@pve!pulse-rotated2",
		TokenValue: "unverified-secret",
		Source:     "agent",
	}
	recResp2 := httptest.NewRecorder()
	h.HandleCanonicalAutoRegister(recResp2, httpReq, autoReq2, "127.0.0.1")
	if recResp2.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when TLS policy changed during verification, got %d (%s)", recResp2.Code, recResp2.Body.String())
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	if cfg.PVEInstances[0].TokenValue != "new-secret" {
		t.Fatalf("auto-registration committed unverified secret after TLS policy change: %+v", cfg.PVEInstances[0])
	}
	if !cfg.PVEInstances[0].VerifySSL || !cfg.PVEInstances[0].VerifySSLExplicit || cfg.PVEInstances[0].Fingerprint != "AA:BB:CC:DD" {
		t.Fatalf("expected operator TLS edit preserved after 409 conflict, got %+v", cfg.PVEInstances[0])
	}
}

// Round 43 Medium #4 regression: concurrent PBS registration for the same host
// must return 409 Conflict under the edit lock instead of appending duplicates.
func TestRound43_ConcurrentPBSRegistrationReturnsConflictInsteadOfDuplicate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
	}
	if err := p.SaveNodesConfig(cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances); err != nil {
		t.Fatalf("SaveNodesConfig: %v", err)
	}
	mon, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { mon.Stop() })
	h := newTestConfigHandlers(t, cfg)
	h.SetMonitor(mon)

	// Hold the node edit lock while handleCanonicalAutoRegister starts its new-PBS
	// path, add the same PBS host under the lock, then release the lock.
	release, err := h.acquireNodeEdit(context.Background(), p.DataDir())
	if err != nil {
		t.Fatalf("acquireNodeEdit: %v", err)
	}
	// Use a fast loopback TLS endpoint so fingerprint probe completes immediately
	// and the goroutine deterministically blocks on acquireNodeEdit AFTER taking
	// its initial empty snapshot.
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	autoReq := &AutoRegisterRequest{
		Type:       "pbs",
		Host:       ts.URL,
		ServerName: "pbs-dup",
		TokenID:    "pulse-monitor@pbs!pulse-new",
		TokenValue: "secret-1",
		Source:     "agent",
	}
	recResp := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		httpReq := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
		h.HandleCanonicalAutoRegister(recResp, httpReq, autoReq, "127.0.0.1")
	}()
	time.Sleep(300 * time.Millisecond)
	config.Mu.Lock()
	cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{
		Name: "pbs-dup",
		Host: ts.URL,
	})
	config.Mu.Unlock()
	release()
	<-done

	if recResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on concurrent PBS creation, got %d (%s)", recResp.Code, recResp.Body.String())
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	if len(cfg.PBSInstances) != 1 {
		t.Fatalf("expected 1 PBS instance (no duplicate), got %d: %+v", len(cfg.PBSInstances), cfg.PBSInstances)
	}
}

// Round 44 High #3 regression: cluster-member auto-registration must compare
// against the PRE-PROBE cluster TLS policy so an operator TLS edit during
// credential verification returns 409 Conflict instead of committing an
// unverified shared secret.
func TestRound44_ClusterMemberAutoRegRejectsTLSPolicyChangeDuringProbe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rawTok := "r44-member-tls-tok-0123456789abcdef"
	rec, err := config.NewAPITokenRecord(rawTok, "pve-member", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	rec.Metadata = map[string]string{
		"owner_user_id":                        "admin",
		proxmoxInstallRegistrationTypeKey:      "pve",
		proxmoxInstallRegistrationHostKey:      "https://10.0.0.92:8006",
		proxmoxInstallRegistrationCompletedKey: "true",
	}
	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*rec},
		PVEInstances: []config.PVEInstance{{
			Name:       "pve-cluster-1",
			Host:       "https://10.0.0.91:8006",
			TokenName:  "pulse-monitor@pve!pulse-cluster",
			TokenValue: "old-cluster-secret",
			VerifySSL:  false,
			IsCluster:  true,
			ClusterEndpoints: []config.ClusterEndpoint{
				{NodeName: "pve-node-1", Host: "https://10.0.0.91:8006", IP: "10.0.0.91"},
				{NodeName: "pve-node-2", Host: "https://10.0.0.92:8006", IP: "10.0.0.92"},
			},
		}},
	}
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	if err := p.SaveNodesConfig(cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances); err != nil {
		t.Fatalf("SaveNodesConfig: %v", err)
	}
	mon, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { mon.Stop() })
	mon.SetOrgID("default")
	mon.SetInstanceAPITokenInventory(cfg, p)
	h := newTestConfigHandlers(t, cfg)
	h.SetMonitor(mon)

	origVerify := verifyAutoRegisterCredential
	verifyAutoRegisterCredential = func(_ context.Context, _ string, _ proxmox.ClientConfig) error {
		config.Mu.Lock()
		cfg.PVEInstances[0].VerifySSL = true
		cfg.PVEInstances[0].VerifySSLExplicit = true
		cfg.PVEInstances[0].Fingerprint = "11:22:33:44"
		config.Mu.Unlock()
		return nil
	}
	t.Cleanup(func() { verifyAutoRegisterCredential = origVerify })

	autoReq := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.92:8006",
		ServerName: "pve-node-2",
		TokenID:    "pulse-monitor@pve!pulse-cluster",
		TokenValue: "old-cluster-secret",
		Source:     "agent",
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
	httpReq = httpReq.WithContext(context.WithValue(httpReq.Context(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:          rec.ID,
		tokenHash:        rec.Hash,
		ownerUser:        "admin",
		requestOrgID:     "default",
		inventoryCfg:     cfg,
		installBootstrap: false,
	}))
	recResp := httptest.NewRecorder()
	h.HandleCanonicalAutoRegister(recResp, httpReq, autoReq, "127.0.0.1")
	if recResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when cluster TLS policy changed during member probe, got %d (%s)", recResp.Code, recResp.Body.String())
	}
}

// Round 44 High #9 regression: node connection test outcome recorder must write
// zero files when telemetry is disabled.
func TestRound44_NodeConnectionTestOutcomeZeroWriteAfterOptOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	disabled := false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("save opt-out: %v", err)
	}
	cfg := &config.Config{DataPath: dir, ConfigPath: dir, TelemetryEnabled: false}
	h := newTestConfigHandlers(t, cfg)
	h.recordNodeTestOutcome(context.Background(), true)
	if _, err := os.Stat(filepath.Join(dir, "node_test_tally.json")); !os.IsNotExist(err) {
		t.Fatalf("expected node_test_tally.json absent after opt-out, err=%v", err)
	}
}

// Round 45 High #4 regression: PVE auto-register credential probes must resolve
// endpoint-specific TLS pins / TLSFingerprintOverrides for the exact dial URL
// (matching polling), and reject commit with 409 when an operator changes only
// the endpoint TLS override while verification is in flight.
func TestRound45_PVEAutoRegisterUsesEndpointPinAndDetectsOverrideEdit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	rec, err := config.NewAPITokenRecord("r45-pve-pin-tok-0123456789abcdef01", "pve-agent", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	rec.Metadata = map[string]string{
		"owner_user_id":                        "admin",
		proxmoxInstallRegistrationTypeKey:      "pve",
		proxmoxInstallRegistrationHostKey:      "https://10.0.0.75:8006",
		proxmoxInstallRegistrationCompletedKey: "true",
	}

	const primaryPin = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"
	const updatedPin = "11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00"
	cfg := &config.Config{
		DataPath:   dir,
		ConfigPath: dir,
		APITokens:  []config.APITokenRecord{*rec},
		PVEInstances: []config.PVEInstance{
			{
				Name:        "pve-cluster",
				Host:        "https://10.0.0.75:8006",
				TokenName:   "pulse-monitor@pve!pulse",
				TokenValue:  "old-secret",
				IsCluster:   true,
				VerifySSL:   true,
				Fingerprint: "", // Empty connection-level pin; trust is scoped to endpoint override.
				ClusterEndpoints: []config.ClusterEndpoint{
					{NodeName: "pve-cluster-node", Host: "https://10.0.0.75:8006", IP: "10.0.0.75", Fingerprint: primaryPin},
				},
				TLSFingerprintOverrides: map[string]string{
					"https://10.0.0.75:8006": primaryPin,
				},
			},
		},
	}
	cfg.BindCanonicalDirKeys()
	if err := p.SaveAPITokens(cfg.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	if err := p.SaveNodesConfig(cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances); err != nil {
		t.Fatalf("SaveNodesConfig: %v", err)
	}
	mon, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("monitoring.New: %v", err)
	}
	t.Cleanup(func() { mon.Stop() })
	mon.SetOrgID("default")
	mon.SetInstanceAPITokenInventory(cfg, p)
	h := newTestConfigHandlers(t, cfg)
	h.SetMonitor(mon)

	var seenProbeFingerprint string
	origVerify := verifyAutoRegisterCredential
	verifyAutoRegisterCredential = func(_ context.Context, _ string, clientConfig proxmox.ClientConfig) error {
		seenProbeFingerprint = clientConfig.Fingerprint
		// Simulate operator changing ONLY the endpoint TLS override during the probe.
		release, editErr := h.acquireNodeEdit(context.Background(), p.DataDir())
		if editErr != nil {
			return editErr
		}
		defer release()
		config.Mu.Lock()
		cfg.PVEInstances[0].TLSFingerprintOverrides["https://10.0.0.75:8006"] = updatedPin
		config.Mu.Unlock()
		return nil
	}
	t.Cleanup(func() { verifyAutoRegisterCredential = origVerify })

	autoReq := &AutoRegisterRequest{
		Type:       "pve",
		Host:       "https://10.0.0.75:8006",
		ServerName: "pve-cluster-node",
		TokenID:    "pulse-monitor@pve!pulse-rotated",
		TokenValue: "new-secret",
		Source:     "agent",
	}
	httpReq := httptest.NewRequest(http.MethodPost, "/api/auto-register", nil)
	httpReq = httpReq.WithContext(context.WithValue(httpReq.Context(), agentAutoRegContextKey{}, agentAutoRegAuth{
		tokenID:      rec.ID,
		tokenHash:    rec.Hash,
		ownerUser:    "admin",
		requestOrgID: "default",
		inventoryCfg: cfg,
	}))
	recResp := httptest.NewRecorder()
	h.HandleCanonicalAutoRegister(recResp, httpReq, autoReq, "127.0.0.1")

	if seenProbeFingerprint != primaryPin {
		t.Fatalf("expected probe to enforce endpoint-specific pin %q, got %q", primaryPin, seenProbeFingerprint)
	}
	if recResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when endpoint TLS override changed mid-probe, got %d (%s)", recResp.Code, recResp.Body.String())
	}
	config.Mu.RLock()
	tokVal := cfg.PVEInstances[0].TokenValue
	config.Mu.RUnlock()
	if tokVal != "old-secret" {
		t.Fatalf("expected old token preserved after 409 conflict, got %q", tokVal)
	}
}

// Round 45 High #5 regression: disambiguateNodeNameInSlices operates directly
// on already-staged slices without touching config.Mu or re-entering getConfig.
func TestRound45_DisambiguateNodeNameInSlicesAvoidsConfigMuReentry(t *testing.T) {
	t.Parallel()
	stagedPVE := []config.PVEInstance{{Name: "pve1", Host: "https://10.0.0.1:8006"}}
	stagedPBS := []config.PBSInstance{{Name: "pbs1", Host: "https://10.0.0.2:8007"}}

	if got := disambiguateNodeNameInSlices(stagedPVE, stagedPBS, "pve1", "https://10.0.0.9:8006", "pve"); got != "pve1 (10.0.0.9)" {
		t.Fatalf("unexpected disambiguated PVE name: %q", got)
	}
	if got := disambiguateNodeNameInSlices(stagedPVE, stagedPBS, "pbs1", "https://10.0.0.8:8007", "pbs"); got != "pbs1 (10.0.0.8)" {
		t.Fatalf("unexpected disambiguated PBS name: %q", got)
	}
	if got := disambiguateNodeNameInSlices(stagedPVE, stagedPBS, "pve2", "https://10.0.0.10:8006", "pve"); got != "pve2" {
		t.Fatalf("unexpected unique PVE name: %q", got)
	}
}
