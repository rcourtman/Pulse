package api

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// finishes fails the test when fn does not return, which is how a deadlock shows.
func finishes(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s never finished", what)
	}
}

// announcingChatAdapter reports that the AI service, which holds its own lock
// here, is about to take the chat service's lock.
type announcingChatAdapter struct {
	*chatServiceAdapter
	reached chan struct{}
}

func (a announcingChatAdapter) SetPatrolProviderFactory(factory func(string) (providers.StreamingProvider, error)) {
	close(a.reached)
	a.chatServiceAdapter.SetPatrolProviderFactory(factory)
}

// Every chat request connects the chat service to the AI service again, also
// while another turn is checking what the licence allows.
func TestChatTurnAndServiceWiringDoNotWaitForEachOther(t *testing.T) {
	aiService := ai.NewService(nil, nil)
	reached, wired := make(chan struct{}), make(chan struct{})
	var chatService *chat.Service
	resolving := false
	chatService = chat.NewService(chat.Config{
		AIConfig: config.NewDefaultAIConfig(),
		ControlLevelResolver: func(*config.AIConfig) string {
			if resolving {
				go func() {
					defer close(wired)
					aiService.SetChatService(announcingChatAdapter{&chatServiceAdapter{svc: chatService}, reached})
				}()
				<-reached
				aiService.HasLicenseFeature(ai.FeatureAIAutoFix)
			}
			return config.ControlLevelControlled
		},
	})
	resolving = true

	finishes(t, "checking the licence during a turn", func() {
		chatService.ListAvailableTools(context.Background(), "")
		<-wired
	})
}

// The first request of an organization creates its AI service and its chat
// service, and each one needs the other while it is created.
func TestFirstRequestOfAnOrganizationCreatesBothAIServices(t *testing.T) {
	prevStore, prevOrchestrator := getCreateInvestigationStore(), getCreateInvestigationOrchestrator()
	aiInvestigationEnabledMu.RLock()
	prevEnabled := aiInvestigationEnabledFunc
	aiInvestigationEnabledMu.RUnlock()
	t.Cleanup(func() {
		SetCreateInvestigationStore(prevStore)
		SetCreateInvestigationOrchestrator(prevOrchestrator)
		SetAIInvestigationEnabled(prevEnabled)
	})
	SetAIInvestigationEnabled(func() bool { return true })
	SetCreateInvestigationStore(func(string) aicontracts.InvestigationStore { return newTestInvestigationStore() })
	SetCreateInvestigationOrchestrator(func(aicontracts.OrchestratorDeps) aicontracts.InvestigationOrchestrator {
		return &stubInvestigationOrchestrator{}
	})

	for name, first := range map[string]func(context.Context, *AISettingsHandler, *AIHandler){
		"settings first": func(ctx context.Context, settings *AISettingsHandler, _ *AIHandler) { settings.GetAIService(ctx) },
		"chat first":     func(ctx context.Context, _ *AISettingsHandler, chats *AIHandler) { chats.GetService(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			mtp := config.NewMultiTenantPersistence(t.TempDir())
			persistence, err := mtp.GetPersistence("acme")
			if err != nil {
				t.Fatal(err)
			}
			saveEnabledTestAIConfig(t, persistence)
			mtm := monitoring.NewMultiTenantMonitor(&config.Config{}, mtp, nil)
			monitor := &monitoring.Monitor{}
			monitor.SetResourceStore(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)))
			setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{"default": {}, "acme": monitor})

			settings, chats := NewAISettingsHandler(mtp, mtm, nil), NewAIHandler(mtp, mtm, nil)
			settings.SetChatHandler(chats)
			chats.SetControlLevelResolver(settings.EffectiveControlLevel)
			chats.SetServiceInitializer(func(ctx context.Context, svc AIService) {
				if chatSvc, ok := svc.(*chat.Service); ok {
					settings.GetAIService(ctx).SetChatService(&chatServiceAdapter{svc: chatSvc})
				}
			})

			ctx := context.WithValue(context.Background(), OrgIDContextKey, "acme")
			finishes(t, "the first request", func() { first(ctx, settings, chats) })

			aiService, chatService := settings.GetAIService(ctx), chats.GetService(ctx)
			t.Cleanup(func() {
				settings.StopServices()
				if err := chatService.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			if aiService.GetPatrolService().GetInvestigationOrchestrator() == nil {
				t.Fatal("Patrol cannot investigate: its orchestrator was not set up")
			}
			if adapter, ok := aiService.GetChatService().(*chatServiceAdapter); !ok || AIService(adapter.svc) != chatService {
				t.Fatal("Patrol uses a chat service other than the organization's")
			}
		})
	}
}
