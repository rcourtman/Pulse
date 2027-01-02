package chat

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func concurrencyTestService(t *testing.T) *Service {
	t.Helper()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
	provider := &stubServiceProvider{}
	return &Service{
		cfg:              &config.AIConfig{ChatModel: "openai:test", PatrolModel: "openai:test", OpenAIAPIKey: "k"},
		sessions:         store,
		executor:         executor,
		agenticLoop:      NewAgenticLoop(provider, executor, "system"),
		provider:         provider,
		actionAuditStore: unifiedresources.NewMemoryStore(),
		started:          true,
	}
}

func runTogether(fns ...func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn()
		}()
	}
	close(start)
	wg.Wait()
}

// Settings can be saved, or the Assistant turned off, while a turn or a tool
// listing is being prepared.
func TestService_SettingsChangeWhileTurnsRun(t *testing.T) {
	t.Parallel()
	svc := concurrencyTestService(t)
	svc.patrolProviderFactory = func(string) (providers.StreamingProvider, error) {
		return &stubServiceProvider{}, nil
	}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		svc.mu.Lock()
		svc.started = true
		svc.provider = &stubServiceProvider{}
		svc.actionAuditStore = unifiedresources.NewMemoryStore()
		svc.mu.Unlock()
		runTogether(
			func() {
				_ = svc.ExecuteStream(ctx, ExecuteRequest{SessionID: "s", Prompt: "hello"}, func(StreamEvent) {})
			},
			func() {
				_, _ = svc.ExecutePatrolStream(ctx, PatrolRequest{Prompt: "check", SystemPrompt: "p"}, func(StreamEvent) {})
			},
			func() { svc.ListAvailableTools(ctx, "") },
			func() { svc.ListInvestigationTools() },
			func() { _, _ = svc.createProviderForModel("openai:other") },
			func() {
				svc.UpdateControlSettings(&config.AIConfig{ChatModel: "openai:test", PatrolModel: "openai:test", OpenAIAPIKey: "k"})
			},
			func() { svc.SetBudgetChecker(func() error { return nil }) },
			func() { _ = svc.Stop(ctx) },
		)
	}
}

// Saving a model or provider restarts the service while Patrol may be running.
func TestService_RestartWhilePatrolRuns(t *testing.T) {
	t.Parallel()
	svc := concurrencyTestService(t)
	svc.patrolProviderFactory = func(string) (providers.StreamingProvider, error) {
		return &stubServiceProvider{}, nil
	}
	ctx := context.Background()
	done := make(chan struct{})
	runTogether(
		func() {
			defer close(done)
			for range 10 {
				if _, err := svc.ExecutePatrolStream(ctx, PatrolRequest{Prompt: "check", SystemPrompt: "p"}, func(StreamEvent) {}); err != nil {
					t.Error(err)
				}
			}
		},
		func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				if err := svc.Restart(ctx, nil); err != nil {
					t.Error(err)
					return
				}
			}
		},
	)
}

// Two browser tabs can send to the same session at once.
func TestService_TwoTurnsInOneSession(t *testing.T) {
	t.Parallel()
	svc := concurrencyTestService(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		turn := func() {
			if err := svc.ExecuteStream(ctx, ExecuteRequest{SessionID: "s", Prompt: "hello"}, func(StreamEvent) {}); err != nil {
				t.Error(err)
			}
		}
		resolved := svc.sessions.GetResolvedContext("s")
		runTogether(turn, turn, func() {
			// What a tool call of the other turn does.
			for n := 0; n < 50; n++ {
				id := fmt.Sprintf("vm-%d-%d", i, n)
				resolved.AddResource(id, &ResolvedResource{ResourceID: id, Name: id})
			}
		})
	}
}

// Resolving the control level asks the AI service for the licence. The AI
// service holds its own lock while it waits for this service's lock, so this
// lock must be free while the level is resolved.
func TestService_ControlLevelIsResolvedWithoutTheServiceLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	quiet := func(StreamEvent) {}
	newCfg := func() *config.AIConfig {
		return &config.AIConfig{ChatModel: "openai:test", PatrolModel: "openai:test", OpenAIAPIKey: "k"}
	}
	for name, use := range map[string]func(*Service){
		"chat turn": func(s *Service) { _ = s.ExecuteStream(ctx, ExecuteRequest{SessionID: "s", Prompt: "hello"}, quiet) },
		"patrol turn": func(s *Service) {
			_, _ = s.ExecutePatrolStream(ctx, PatrolRequest{Prompt: "check", SystemPrompt: "p"}, quiet)
		},
		"investigation": func(s *Service) {
			identity := tools.ProposalIdentity{ProposalID: "p", FindingID: "f", InvestigationID: "i"}
			_, _ = s.ExecuteInvestigationStream(ctx, InvestigationRunRequest{Prompt: "check", Identity: identity}, quiet)
		},
		"tool list":          func(s *Service) { s.ListAvailableTools(ctx, "") },
		"investigation list": func(s *Service) { s.ListInvestigationTools() },
		"settings":           func(s *Service) { s.UpdateControlSettings(newCfg()) },
		"restart":            func(s *Service) { _ = s.Restart(ctx, newCfg()) },
		"plain restart":      func(s *Service) { _ = s.Restart(ctx, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			svc := concurrencyTestService(t)
			patrolFactory := func(string) (providers.StreamingProvider, error) { return &stubServiceProvider{}, nil }
			svc.patrolProviderFactory = patrolFactory
			resolved := false
			svc.controlLevelResolver = func(*config.AIConfig) string {
				resolved = true
				if !svc.mu.TryLock() {
					t.Error("the service lock is held while the licence is asked for")
					return config.ControlLevelReadOnly
				}
				svc.mu.Unlock()
				return config.ControlLevelControlled
			}
			use(svc)
			if !resolved {
				t.Fatal("the control level was not resolved")
			}
		})
	}
}
