package cost

import (
	"math"
	"testing"
	"testing/synctest"
	"time"
)

func TestSummaryGroupsByProviderModelAndDailyTotals(t *testing.T) {
	store := NewStore(90)
	now := time.Now()

	day1 := now.Add(-24 * time.Hour)
	day2 := now.Add(-48 * time.Hour)

	store.Record(UsageEvent{
		Timestamp:    day1,
		Provider:     "openai",
		RequestModel: "openai:gpt-4o",
		InputTokens:  100,
		OutputTokens: 50,
		UseCase:      "chat",
	})
	store.Record(UsageEvent{
		Timestamp:    day1,
		Provider:     "openai",
		RequestModel: "openai:gpt-4o",
		InputTokens:  10,
		OutputTokens: 5,
		UseCase:      "chat",
	})
	store.Record(UsageEvent{
		Timestamp:    day2,
		Provider:     "openai",
		RequestModel: "openai:gpt-4o-mini",
		InputTokens:  20,
		OutputTokens: 10,
		UseCase:      "patrol",
	})
	store.Record(UsageEvent{
		Timestamp:    now,
		Provider:     "anthropic",
		RequestModel: "anthropic:claude-opus-4-5-20251101",
		InputTokens:  200,
		OutputTokens: 100,
		UseCase:      "chat",
	})

	summary := store.GetSummary(3)

	if len(summary.ProviderModels) != 3 {
		t.Fatalf("expected 3 provider models, got %d", len(summary.ProviderModels))
	}

	type key struct{ provider, model string }
	got := make(map[key]ProviderModelSummary)
	for _, pm := range summary.ProviderModels {
		got[key{pm.Provider, pm.Model}] = pm
	}

	openaiGpt4o := got[key{"openai", "gpt-4o"}]
	if openaiGpt4o.InputTokens != 110 || openaiGpt4o.OutputTokens != 55 {
		t.Fatalf("openai gpt-4o tokens wrong: %+v", openaiGpt4o)
	}
	if !openaiGpt4o.PricingKnown || openaiGpt4o.EstimatedUSD <= 0 {
		t.Fatalf("expected openai gpt-4o pricing to be known with positive USD, got %+v", openaiGpt4o)
	}

	openaiMini := got[key{"openai", "gpt-4o-mini"}]
	if openaiMini.InputTokens != 20 || openaiMini.OutputTokens != 10 {
		t.Fatalf("openai gpt-4o-mini tokens wrong: %+v", openaiMini)
	}

	anthropicOpus := got[key{"anthropic", "claude-opus-4-5-20251101"}]
	if anthropicOpus.InputTokens != 200 || anthropicOpus.OutputTokens != 100 {
		t.Fatalf("anthropic opus tokens wrong: %+v", anthropicOpus)
	}
	if !anthropicOpus.PricingKnown || anthropicOpus.EstimatedUSD <= 0 {
		t.Fatalf("expected anthropic opus pricing to be known with positive USD, got %+v", anthropicOpus)
	}

	// Daily totals across all providers.
	dailyGot := make(map[string]DailySummary)
	for _, d := range summary.DailyTotals {
		dailyGot[d.Date] = d
	}

	d1Key := day1.Format("2006-01-02")
	if dailyGot[d1Key].InputTokens != 110 || dailyGot[d1Key].OutputTokens != 55 {
		t.Fatalf("daily totals for %s wrong: %+v", d1Key, dailyGot[d1Key])
	}

	d2Key := day2.Format("2006-01-02")
	if dailyGot[d2Key].InputTokens != 20 || dailyGot[d2Key].OutputTokens != 10 {
		t.Fatalf("daily totals for %s wrong: %+v", d2Key, dailyGot[d2Key])
	}

	todayKey := now.Format("2006-01-02")
	if dailyGot[todayKey].InputTokens != 200 || dailyGot[todayKey].OutputTokens != 100 {
		t.Fatalf("daily totals for %s wrong: %+v", todayKey, dailyGot[todayKey])
	}

	// Use-case rollups.
	useCases := make(map[string]UseCaseSummary)
	for _, uc := range summary.UseCases {
		useCases[uc.UseCase] = uc
	}
	if useCases["chat"].TotalTokens != (110 + 55 + 200 + 100) {
		t.Fatalf("chat use-case totals wrong: %+v", useCases["chat"])
	}
	if useCases["patrol"].TotalTokens != (20 + 10) {
		t.Fatalf("patrol use-case totals wrong: %+v", useCases["patrol"])
	}

	// Target rollups should be empty for these events (no targets set).
	if len(summary.Targets) != 0 {
		t.Fatalf("expected no target rollups, got %+v", summary.Targets)
	}
}

func TestRetentionTrimsOldEvents(t *testing.T) {
	store := NewStore(1)
	old := time.Now().Add(-48 * time.Hour)

	store.Record(UsageEvent{
		Timestamp:    old,
		Provider:     "openai",
		RequestModel: "openai:gpt-4o",
		InputTokens:  10,
		OutputTokens: 10,
	})

	summary := store.GetSummary(7)
	if len(summary.ProviderModels) != 0 {
		t.Fatalf("expected old event to be trimmed, got %+v", summary.ProviderModels)
	}
}

func TestSummaryTruncationReflectsRetentionWindow(t *testing.T) {
	store := NewStore(30)
	now := time.Now()

	store.Record(UsageEvent{
		Timestamp:    now.Add(-10 * 24 * time.Hour),
		Provider:     "openai",
		RequestModel: "openai:gpt-4o",
		InputTokens:  10,
		OutputTokens: 10,
		UseCase:      "chat",
	})

	summary := store.GetSummary(365)
	if !summary.Truncated {
		t.Fatalf("expected summary to be truncated when requesting beyond retention")
	}
	if summary.RetentionDays != 30 || summary.EffectiveDays != 30 {
		t.Fatalf("unexpected retention/effective days: %+v", summary)
	}
}

func TestClearEmptiesUsageHistory(t *testing.T) {
	store := NewStore(30)
	store.Record(UsageEvent{
		Timestamp:    time.Now(),
		Provider:     "openai",
		RequestModel: "openai:gpt-4o",
		InputTokens:  10,
		OutputTokens: 10,
		UseCase:      "chat",
	})
	if len(store.GetSummary(30).ProviderModels) == 0 {
		t.Fatalf("expected usage to be recorded before clear")
	}
	if err := store.Clear(); err != nil {
		t.Fatalf("clear failed: %v", err)
	}
	if got := store.GetSummary(30); len(got.ProviderModels) != 0 || got.Totals.TotalTokens != 0 {
		t.Fatalf("expected empty summary after clear, got %+v", got)
	}
}

func TestEstimateUSDKnownAndUnknownModels(t *testing.T) {
	usd, ok, _ := EstimateUSD("openai", "gpt-4o", 1_000_000, 2_000_000)
	if !ok {
		t.Fatalf("expected pricing to be known for gpt-4o")
	}
	expected := 22.5 // 1M input * $2.50 + 2M output * $10
	if math.Abs(usd-expected) > 0.0001 {
		t.Fatalf("expected usd %.4f, got %.4f", expected, usd)
	}

	usd, ok, _ = EstimateUSD("deepseek", "deepseek-reasoner", 1_000_000, 1_000_000)
	if !ok {
		t.Fatalf("expected deepseek pricing to be known for deepseek-reasoner")
	}
	expected = 1.50 // 1M input * $0.30 + 1M output * $1.20
	if math.Abs(usd-expected) > 0.0001 {
		t.Fatalf("expected usd %.4f, got %.4f", expected, usd)
	}

	usd, ok, _ = EstimateUSD("deepseek", "deepseek-v4-pro", 1_000_000, 1_000_000)
	if !ok {
		t.Fatalf("expected deepseek pricing to be known for deepseek-v4-pro")
	}
	expected = 5.28 // 1M input * $1.32 + 1M output * $3.96
	if math.Abs(usd-expected) > 0.0001 {
		t.Fatalf("expected usd %.4f, got %.4f", expected, usd)
	}
}

func TestDeepSeekPriceChangesApplyFromTheirStartTimes(t *testing.T) {
	for _, tc := range []struct {
		model         string
		start         time.Time
		before, after float64
	}{
		{"deepseek-v4-pro", time.Date(2026, time.August, 16, 16, 0, 0, 0, time.UTC), 1.305, 5.28},
		{"deepseek-v4-flash", time.Date(2026, time.September, 10, 4, 0, 0, 0, time.UTC), 0.42, 1.50},
		{"deepseek-flash", time.Date(2026, time.September, 10, 4, 0, 0, 0, time.UTC), 0.42, 1.50},
	} {
		before, _, _ := EstimateUSDAt("deepseek", tc.model, 1_000_000, 1_000_000, tc.start.Add(-time.Second))
		after, _, _ := EstimateUSDAt("deepseek", tc.model, 1_000_000, 1_000_000, tc.start)
		if math.Abs(before-tc.before) > 1e-9 || math.Abs(after-tc.after) > 1e-9 {
			t.Errorf("%s = %f then %f, want %f then %f", tc.model, before, after, tc.before, tc.after)
		}
	}
}

func TestSummaryTargetsRollup(t *testing.T) {
	store := NewStore(30)
	now := time.Now()

	store.Record(UsageEvent{
		Timestamp:    now,
		Provider:     "deepseek",
		RequestModel: "deepseek:deepseek-chat",
		InputTokens:  1000,
		OutputTokens: 100,
		UseCase:      "chat",
		TargetType:   "vm",
		TargetID:     "101",
	})
	store.Record(UsageEvent{
		Timestamp:    now,
		Provider:     "deepseek",
		RequestModel: "deepseek:deepseek-chat",
		InputTokens:  2000,
		OutputTokens: 200,
		UseCase:      "chat",
		TargetType:   "vm",
		TargetID:     "101",
	})

	summary := store.GetSummary(7)
	if len(summary.Targets) != 1 {
		t.Fatalf("expected 1 target summary, got %d", len(summary.Targets))
	}
	got := summary.Targets[0]
	if got.TargetType != "vm" || got.TargetID != "101" || got.Calls != 2 {
		t.Fatalf("unexpected target summary: %+v", got)
	}
	if got.TotalTokens != 3300 {
		t.Fatalf("unexpected target token totals: %+v", got)
	}
	if !got.PricingKnown || got.EstimatedUSD <= 0 {
		t.Fatalf("expected pricing known with positive USD: %+v", got)
	}
}

// mockPersistence implements Persistence for testing
type mockPersistence struct {
	events []UsageEvent
	saved  []UsageEvent
}

func (m *mockPersistence) LoadUsageHistory() ([]UsageEvent, error) {
	return m.events, nil
}

func (m *mockPersistence) SaveUsageHistory(events []UsageEvent) error {
	m.saved = events
	return nil
}

func TestSetPersistence_NilPersistence(t *testing.T) {
	store := NewStore(30)

	// Setting nil persistence should be a no-op
	err := store.SetPersistence(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSetPersistence_LoadsExistingHistory(t *testing.T) {
	store := NewStore(30)
	now := time.Now()

	// Create mock persistence with pre-existing events
	mock := &mockPersistence{
		events: []UsageEvent{
			{
				Timestamp:    now.Add(-1 * time.Hour),
				Provider:     "openai",
				RequestModel: "openai:gpt-4o",
				InputTokens:  500,
				OutputTokens: 250,
				UseCase:      "chat",
			},
		},
	}

	// Set persistence - should load existing events
	err := store.SetPersistence(mock)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify events were loaded
	summary := store.GetSummary(7)
	if len(summary.ProviderModels) != 1 {
		t.Fatalf("expected 1 provider model from loaded events, got %d", len(summary.ProviderModels))
	}
	if summary.ProviderModels[0].InputTokens != 500 {
		t.Fatalf("expected 500 input tokens from loaded events, got %d", summary.ProviderModels[0].InputTokens)
	}
}

func TestSetPersistence_NormalizesNilLoadedHistory(t *testing.T) {
	store := NewStore(30)
	mock := &mockPersistence{events: nil}

	if err := store.SetPersistence(mock); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if store.events == nil {
		t.Fatal("expected loaded event history to be normalized")
	}
}

func TestSetPersistence_TrimsOldEventsOnLoad(t *testing.T) {
	store := NewStore(1) // 1 day retention
	now := time.Now()

	// Create mock with old events (beyond retention)
	mock := &mockPersistence{
		events: []UsageEvent{
			{
				Timestamp:    now.Add(-72 * time.Hour), // 3 days old
				Provider:     "openai",
				RequestModel: "openai:gpt-4o",
				InputTokens:  1000,
				OutputTokens: 500,
			},
		},
	}

	err := store.SetPersistence(mock)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Old events should be trimmed
	summary := store.GetSummary(7)
	if len(summary.ProviderModels) != 0 {
		t.Fatalf("expected old events to be trimmed, got %d provider models", len(summary.ProviderModels))
	}
}

func TestGetPersistenceStatus_NoPersistence(t *testing.T) {
	store := NewStore(30)

	lastErr, lastSaveTime, hasPersistence := store.GetPersistenceStatus()

	if lastErr != nil {
		t.Error("expected no error when no persistence")
	}
	if !lastSaveTime.IsZero() {
		t.Error("expected zero time when no persistence")
	}
	if hasPersistence {
		t.Error("expected hasPersistence to be false")
	}
}

func TestGetPersistenceStatus_WithPersistence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewStore(30)
		store.saveDebounce = 5 * time.Millisecond

		mock := &mockPersistence{}
		err := store.SetPersistence(mock)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		_, _, hasPersistence := store.GetPersistenceStatus()
		if !hasPersistence {
			t.Error("expected hasPersistence to be true")
		}

		// Trigger a save
		store.Record(UsageEvent{
			Timestamp:    time.Now(),
			Provider:     "test",
			RequestModel: "test:model",
			InputTokens:  100,
			OutputTokens: 50,
		})

		// Wait for debounced save
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		lastErr, lastSaveTime, _ := store.GetPersistenceStatus()
		if lastErr != nil {
			t.Errorf("expected no error after successful save, got %v", lastErr)
		}
		if lastSaveTime.IsZero() {
			t.Error("expected lastSaveTime to be set after successful save")
		}
	})
}

// errorPersistence is a mock that returns an error on save
type errorPersistence struct{}

func (e *errorPersistence) LoadUsageHistory() ([]UsageEvent, error) {
	return nil, nil
}

func (e *errorPersistence) SaveUsageHistory(events []UsageEvent) error {
	return errSaveTestError
}

var errSaveTestError = &testError{"forced save error"}

type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

func TestSetOnSaveError_CallbackCalled(t *testing.T) {
	store := NewStore(30)
	store.saveDebounce = 5 * time.Millisecond

	errReceived := make(chan error, 1)
	store.SetOnSaveError(func(err error) {
		errReceived <- err
	})

	err := store.SetPersistence(&errorPersistence{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Trigger a save
	store.Record(UsageEvent{
		Timestamp:    time.Now(),
		Provider:     "test",
		RequestModel: "test:model",
		InputTokens:  100,
		OutputTokens: 50,
	})

	// Wait for callback
	select {
	case err := <-errReceived:
		if err == nil {
			t.Error("expected error in callback")
		}
		if err.Error() != "forced save error" {
			t.Errorf("expected 'forced save error', got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for error callback")
	}

	// Check persistence status reflects error
	lastErr, _, _ := store.GetPersistenceStatus()
	if lastErr == nil {
		t.Error("expected lastSaveError to be set after failed save")
	}
}

func TestSessionCostUSD(t *testing.T) {
	store := NewStore(30)

	// Two priced turns plus a priced title call for session A.
	store.Record(UsageEvent{
		Provider:     "anthropic",
		RequestModel: "claude-sonnet-4",
		UseCase:      "chat",
		InputTokens:  1_000_000,
		OutputTokens: 0,
		SessionID:    "session-a",
	})
	store.Record(UsageEvent{
		Provider:     "anthropic",
		RequestModel: "claude-sonnet-4",
		UseCase:      "chat",
		InputTokens:  0,
		OutputTokens: 1_000_000,
		SessionID:    "session-a",
	})
	// An unrelated session must not leak into the sum.
	store.Record(UsageEvent{
		Provider:     "anthropic",
		RequestModel: "claude-sonnet-4",
		UseCase:      "chat",
		InputTokens:  1_000_000,
		OutputTokens: 1_000_000,
		SessionID:    "session-b",
	})

	usd, known := store.SessionCostUSD("session-a")
	if !known {
		t.Fatal("expected session-a pricing to be known")
	}
	// claude-sonnet*: $3/MTok input + $15/MTok output.
	if usd < 17.99 || usd > 18.01 {
		t.Errorf("expected session-a cost ~18.00, got %v", usd)
	}

	// Any unpriced model in the session hides the whole figure.
	store.Record(UsageEvent{
		Provider:     "openrouter",
		RequestModel: "totally-unknown-model",
		UseCase:      "chat",
		InputTokens:  10,
		OutputTokens: 10,
		SessionID:    "session-a",
	})
	if _, known := store.SessionCostUSD("session-a"); known {
		t.Error("expected mixed known/unknown session pricing to report known=false")
	}

	// No events and blank ids are unknown, not zero-cost.
	if _, known := store.SessionCostUSD("session-missing"); known {
		t.Error("expected unmatched session to report known=false")
	}
	if _, known := store.SessionCostUSD("  "); known {
		t.Error("expected blank session id to report known=false")
	}

	// Free local models are known at zero; the caller decides not to render.
	store.Record(UsageEvent{
		Provider:     "ollama",
		RequestModel: "qwen3:8b",
		UseCase:      "chat",
		InputTokens:  5_000,
		OutputTokens: 2_000,
		SessionID:    "session-free",
	})
	usd, known = store.SessionCostUSD("session-free")
	if !known || usd != 0 {
		t.Errorf("expected free session to be known at 0, got usd=%v known=%v", usd, known)
	}
}

func TestSummaryCountsAndPricesPromptCacheBuckets(t *testing.T) {
	store := NewStore(90)
	now := time.Now()
	store.Record(UsageEvent{
		Timestamp:                now,
		Provider:                 "anthropic",
		RequestModel:             "anthropic:claude-sonnet-5",
		UseCase:                  "patrol",
		TargetType:               "node",
		TargetID:                 "pve1",
		InputTokens:              100_000,
		OutputTokens:             10_000,
		CacheCreationInputTokens: 200_000,
		CacheReadInputTokens:     1_000_000,
	})

	// 0.1M*2.00 + 0.01M*10.00 + 0.2M*2.50 + 1.0M*0.20
	wantUSD := 0.2 + 0.1 + 0.5 + 0.2
	check := func(name string, in, out, creation, read, total int64, usd float64, known bool) {
		t.Helper()
		if in != 100_000 || out != 10_000 || creation != 200_000 || read != 1_000_000 {
			t.Fatalf("%s buckets = in %d out %d creation %d read %d", name, in, out, creation, read)
		}
		if total != 1_310_000 {
			t.Fatalf("%s total tokens = %d, want every bucket counted", name, total)
		}
		if !known || math.Abs(usd-wantUSD) > 1e-9 {
			t.Fatalf("%s estimated usd = %f (known=%v), want %f", name, usd, known, wantUSD)
		}
	}

	summary := store.GetSummary(7)
	tot := summary.Totals
	check("totals", tot.InputTokens, tot.OutputTokens, tot.CacheCreationInputTokens, tot.CacheReadInputTokens, tot.TotalTokens, tot.EstimatedUSD, tot.PricingKnown)
	if len(summary.ProviderModels) != 1 || len(summary.UseCases) != 1 || len(summary.Targets) != 1 || len(summary.DailyTotals) != 1 {
		t.Fatalf("unexpected summary shape: %+v", summary)
	}
	pm := summary.ProviderModels[0]
	check("provider model", pm.InputTokens, pm.OutputTokens, pm.CacheCreationInputTokens, pm.CacheReadInputTokens, pm.TotalTokens, pm.EstimatedUSD, pm.PricingKnown)
	uc := summary.UseCases[0]
	check("use case", uc.InputTokens, uc.OutputTokens, uc.CacheCreationInputTokens, uc.CacheReadInputTokens, uc.TotalTokens, uc.EstimatedUSD, uc.PricingKnown)
	tg := summary.Targets[0]
	check("target", tg.InputTokens, tg.OutputTokens, tg.CacheCreationInputTokens, tg.CacheReadInputTokens, tg.TotalTokens, tg.EstimatedUSD, tg.PricingKnown)
	ds := summary.DailyTotals[0]
	check("daily", ds.InputTokens, ds.OutputTokens, ds.CacheCreationInputTokens, ds.CacheReadInputTokens, ds.TotalTokens, ds.EstimatedUSD, true)

	events := store.ListEvents(7)
	if len(events) != 1 || events[0].CacheCreationInputTokens != 200_000 || events[0].CacheReadInputTokens != 1_000_000 {
		t.Fatalf("listed event lost cache buckets: %+v", events)
	}
}
