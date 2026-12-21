package api

import (
	"context"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestOrgReadStateResolversFailClosedWhenMultiTenantMonitorIsNil(t *testing.T) {
	registry := unifiedresources.NewRegistry(nil)
	provider := unifiedresources.NewUnifiedAIAdapter(registry)
	defaultAISvc := ai.NewService(nil, nil)
	defaultCfg := &config.Config{}
	defaultPersistence := &stubAIPersistence{}

	settingsHandler := &AISettingsHandler{
		defaultAIService:        defaultAISvc,
		aiServices:              make(map[string]*ai.Service),
		readState:               registry,
		unifiedResourceProvider: provider,
		mtMonitor:               nil,
		mtPersistence:           nil,
	}
	aiHandler := &AIHandler{
		defaultConfig:      defaultCfg,
		defaultPersistence: defaultPersistence,
		readState:          registry,
		mtMonitor:          nil,
		mtPersistence:      nil,
	}

	// Default organization still resolves single-tenant fallbacks.
	for _, defaultOrg := range []string{"", "default", "  default  "} {
		ctx := context.Background()
		if defaultOrg != "" {
			ctx = context.WithValue(ctx, OrgIDContextKey, defaultOrg)
		}
		if got := settingsHandler.readStateForOrg(defaultOrg); got != registry {
			t.Fatalf("AISettingsHandler.readStateForOrg(%q) = %v, want fallback registry", defaultOrg, got)
		}
		if got := settingsHandler.unifiedResourceProviderForOrg(defaultOrg); got != provider {
			t.Fatalf("AISettingsHandler.unifiedResourceProviderForOrg(%q) = %v, want fallback provider", defaultOrg, got)
		}
		if got := settingsHandler.ExistingAIService(ctx); got != defaultAISvc {
			t.Fatalf("AISettingsHandler.ExistingAIService(%q) = %p, want default service %p", defaultOrg, got, defaultAISvc)
		}
		if got := settingsHandler.GetAIService(ctx); got != defaultAISvc {
			t.Fatalf("AISettingsHandler.GetAIService(%q) = %p, want default service %p", defaultOrg, got, defaultAISvc)
		}
		if got := aiHandler.readStateForOrg(defaultOrg); got != registry {
			t.Fatalf("AIHandler.readStateForOrg(%q) = %v, want fallback registry", defaultOrg, got)
		}
		if got := aiHandler.getConfig(ctx); got != defaultCfg {
			t.Fatalf("AIHandler.getConfig(%q) = %p, want default config %p", defaultOrg, got, defaultCfg)
		}
		if got := aiHandler.getPersistence(ctx); got != defaultPersistence {
			t.Fatalf("AIHandler.getPersistence(%q) = %v, want default persistence", defaultOrg, got)
		}
	}

	// Non-default organizations must fail closed even when both multi-tenant managers are nil.
	for _, tenantOrg := range []string{"org-a", "tenant-1"} {
		ctx := context.WithValue(context.Background(), OrgIDContextKey, tenantOrg)
		if got := settingsHandler.readStateForOrg(tenantOrg); got != nil {
			t.Fatalf("AISettingsHandler.readStateForOrg(%q) = %v, want nil", tenantOrg, got)
		}
		if got := settingsHandler.unifiedResourceProviderForOrg(tenantOrg); got != nil {
			t.Fatalf("AISettingsHandler.unifiedResourceProviderForOrg(%q) = %v, want nil", tenantOrg, got)
		}
		if got := settingsHandler.ExistingAIService(ctx); got != nil {
			t.Fatalf("AISettingsHandler.ExistingAIService(%q) = %p, want nil", tenantOrg, got)
		}
		if got := settingsHandler.GetAIService(ctx); got == defaultAISvc {
			t.Fatalf("AISettingsHandler.GetAIService(%q) returned default service when managers are nil", tenantOrg)
		}
		if got := aiHandler.readStateForOrg(tenantOrg); got != nil {
			t.Fatalf("AIHandler.readStateForOrg(%q) = %v, want nil", tenantOrg, got)
		}
		if got := aiHandler.getConfig(ctx); got != nil {
			t.Fatalf("AIHandler.getConfig(%q) = %v, want nil", tenantOrg, got)
		}
		if got := aiHandler.getPersistence(ctx); got != nil {
			t.Fatalf("AIHandler.getPersistence(%q) = %v, want nil", tenantOrg, got)
		}
	}
}

func TestSingleTenantOrgBoundAIServiceMatchesOnlyItsOwnOrg(t *testing.T) {
	boundSvc := ai.NewService(nil, nil)
	boundSvc.SetOrgID("org-a")
	handler := &AISettingsHandler{
		defaultAIService: boundSvc,
		aiServices:       make(map[string]*ai.Service),
	}

	orgACtx := context.WithValue(context.Background(), OrgIDContextKey, "org-a")
	orgBCtx := context.WithValue(context.Background(), OrgIDContextKey, "org-b")

	if got := handler.ExistingAIService(orgACtx); got != boundSvc {
		t.Fatalf("ExistingAIService(org-a) = %p, want org-bound service %p", got, boundSvc)
	}
	if got := handler.GetAIService(orgACtx); got != boundSvc {
		t.Fatalf("GetAIService(org-a) = %p, want org-bound service %p", got, boundSvc)
	}
	if got := handler.ExistingAIService(orgBCtx); got != nil {
		t.Fatalf("ExistingAIService(org-b) = %p, want nil", got)
	}
	if got := handler.GetAIService(orgBCtx); got == boundSvc {
		t.Fatalf("GetAIService(org-b) leaked org-a bound service")
	}
}
