package cost

import (
	"math"
	"testing"
	"time"
)

func TestGemini38FlashReviewedRoutePricing(t *testing.T) {
	dec2026 := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	jan2027 := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

	for _, route := range []struct {
		provider, model  string
		janInput, janOut float64
		janCacheRead     float64
		janAsOf          string
	}{
		{"gemini", "gemini-3.8-flash", 1.50, 7.50, 0.15, "2027-01-01"},
		// OpenRouter stays at its reviewed Models API catalog tariff until OpenRouter updates it.
		{"openrouter", "google/gemini-3.8-flash", 0.75, 3.75, 0.075, "2026-09-06"},
	} {
		t.Run(route.provider, func(t *testing.T) {
			provider, model := ResolveProviderAndModel(route.provider, route.provider+":"+route.model, "gemini-3.8-flash")
			if provider != route.provider || model != route.model {
				t.Fatalf("usage lost the requested billing route: %s:%s", provider, model)
			}
			// Before 2027-01-01 UTC, introductory rates apply without applying future rates early.
			usd, known, price := EstimateUSDAt(provider, model, 16068, 778, dec2026)
			if !known || math.Abs(usd-0.0149685) > 1e-10 {
				t.Fatalf("Dec 2026 live usage estimate = %f, known=%t", usd, known)
			}
			if price.InputUSDPerMTok != 0.75 || price.OutputUSDPerMTok != 3.75 || price.CacheReadUSDPerMTok != 0.075 || price.AsOf != "2026-09-06" {
				t.Fatalf("reviewed intro rates/date missing: %+v", price)
			}
			// On 2027-01-01 UTC, native Gemini transitions to standard pricing while OpenRouter remains separate.
			usdJan, knownJan, priceJan := EstimateUSDAt(provider, model, 1_000_000, 1_000_000, jan2027)
			wantJan := route.janInput + route.janOut
			if !knownJan || math.Abs(usdJan-wantJan) > 1e-10 {
				t.Fatalf("Jan 2027 estimate = %f (known=%t), want %f", usdJan, knownJan, wantJan)
			}
			if priceJan.InputUSDPerMTok != route.janInput || priceJan.OutputUSDPerMTok != route.janOut || priceJan.CacheReadUSDPerMTok != route.janCacheRead || priceJan.AsOf != route.janAsOf {
				t.Fatalf("unexpected Jan 2027 price: %+v", priceJan)
			}
			usd, known, _ = EstimateUSDAt(provider, model, 0, 0, dec2026)
			if !known || usd != 0 {
				t.Fatalf("zero observed usage = %f, known=%t", usd, known)
			}
		})
	}
}

func TestGemini38OpenRouterPricingDoesNotGuessVariantRates(t *testing.T) {
	for _, model := range []string{
		"google/gemini-3.8-flash:batch",
		"google/gemini-3.8-flash:free",
		"google/gemini-3.8-flash-preview",
		"google/gemini-3.8-flash-cyber",
		"google/gemini-3.9-flash",
	} {
		if usd, known, _ := EstimateUSD("openrouter", model, 16068, 778); known || usd != 0 {
			t.Errorf("unreviewed route %q received an estimate: %f, known=%t", model, usd, known)
		}
	}
}

func TestGemini4ModelPricingAndCacheWriteSchedule(t *testing.T) {
	dec2026 := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	jan11 := time.Date(2027, time.January, 11, 23, 59, 59, 0, time.UTC)
	jan12 := time.Date(2027, time.January, 12, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		model     string
		inputRate float64
		outRate   float64
		cacheRead float64
		baseAsOf  string
	}{
		{model: "gemini-4-hydrogen", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075, baseAsOf: "2026-12-28"},
		{model: "gemini-4-hydrogen-preview", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075, baseAsOf: "2026-12-28"},
		{model: "gemini-helium", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075, baseAsOf: "2026-12-28"},
		{model: "gemini-4-neon", inputRate: 3.00, outRate: 15.00, cacheRead: 0.15, baseAsOf: "2026-12-28"},
		{model: "gemini-4-carbon", inputRate: 4.00, outRate: 20.00, cacheRead: 0.20, baseAsOf: "2026-12-28"},
		{model: "gemini-4-argon", inputRate: 4.00, outRate: 20.00, cacheRead: 0.20, baseAsOf: "2026-12-30"},
	}

	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			usage := TokenUsage{
				InputTokens:          1_000_000,
				OutputTokens:         500_000,
				CacheReadInputTokens: 2_000_000,
			}
			for _, ts := range []time.Time{dec2026, jan11} {
				usd, known, price := EstimateUsageUSDAt("gemini", tc.model, usage, ts)
				if !known {
					t.Fatalf("expected known pricing for %q at %s", tc.model, ts)
				}
				wantUSD := tc.inputRate + 0.5*tc.outRate + 2.0*tc.cacheRead
				if math.Abs(usd-wantUSD) > 1e-10 {
					t.Fatalf("EstimateUsageUSDAt(%q, %s) = %f, want %f (price=%+v)", tc.model, ts, usd, wantUSD, price)
				}
				if price.InputUSDPerMTok != tc.inputRate || price.OutputUSDPerMTok != tc.outRate || price.CacheReadUSDPerMTok != tc.cacheRead || price.CacheWriteUSDPerMTok != 0 {
					t.Fatalf("unexpected pre-Jan-12 rates for %q: %+v", tc.model, price)
				}
				if price.AsOf != tc.baseAsOf {
					t.Fatalf("AsOf = %q, want %q", price.AsOf, tc.baseAsOf)
				}
			}

			// On 2027-01-12 UTC, explicit CacheCreationInputTokens incur the 1.25x surcharge,
			// while uncached InputTokens stay at 1.0x when Gemini reports no write count.
			withWrites := TokenUsage{
				InputTokens:              1_000_000,
				OutputTokens:             500_000,
				CacheCreationInputTokens: 1_000_000,
				CacheReadInputTokens:     2_000_000,
			}
			usdWrite, knownWrite, priceWrite := EstimateUsageUSDAt("gemini", tc.model, withWrites, jan12)
			wantWriteRate := tc.inputRate * 1.25
			wantWriteUSD := tc.inputRate + 0.5*tc.outRate + wantWriteRate + 2.0*tc.cacheRead
			if !knownWrite || math.Abs(usdWrite-wantWriteUSD) > 1e-10 {
				t.Fatalf("Jan 12 write estimate for %q = %f (known=%t), want %f", tc.model, usdWrite, knownWrite, wantWriteUSD)
			}
			if priceWrite.CacheWriteUSDPerMTok != wantWriteRate || priceWrite.AsOf != "2027-01-12" {
				t.Fatalf("unexpected Jan 12 price for %q: %+v", tc.model, priceWrite)
			}

			// Missing write count (0 CacheCreationInputTokens) must not fabricate a 1.25x surcharge on ordinary input.
			usdNoWrite, _, _ := EstimateUsageUSDAt("gemini", tc.model, usage, jan12)
			wantNoWrite := tc.inputRate + 0.5*tc.outRate + 2.0*tc.cacheRead
			if math.Abs(usdNoWrite-wantNoWrite) > 1e-10 {
				t.Fatalf("Jan 12 estimate without write count for %q = %f, want %f", tc.model, usdNoWrite, wantNoWrite)
			}
		})
	}
}

func TestGeminiFlashAliasesAndJan2027Transition(t *testing.T) {
	dec31 := time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC)
	jan1 := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

	// Models doubling from $0.75/$3.75/$0.075 to $1.50/$7.50/$0.15 on 2027-01-01 UTC.
	for _, model := range []string{
		"gemini-3.8-flash",
		"gemini-3.8-flash-001",
		"gemini-3.7-flash",
		"gemini-3.6-flash",
		"gemini-3.5-flash",
		"gemini-2.5-pro",
	} {
		t.Run(model, func(t *testing.T) {
			before, ok := lookupPriceAt("gemini", model, 300_000, dec31)
			if !ok || before.InputUSDPerMTok != 0.75 || before.OutputUSDPerMTok != 3.75 || before.CacheReadUSDPerMTok != 0.075 {
				t.Fatalf("%s at Dec 31 = ok:%v %+v, want $0.75/$3.75/$0.075", model, ok, before)
			}
			after, ok := lookupPriceAt("gemini", model, 300_000, jan1)
			if !ok || after.InputUSDPerMTok != 1.50 || after.OutputUSDPerMTok != 7.50 || after.CacheReadUSDPerMTok != 0.15 || after.AsOf != "2027-01-01" {
				t.Fatalf("%s at Jan 1 = ok:%v %+v, want $1.50/$7.50/$0.15", model, ok, after)
			}
		})
	}

	// gemini-3.5-flash-lite must NOT be caught by gemini-3.5-flash* and does not double on Jan 1.
	for _, model := range []string{"gemini-3.5-flash-lite", "gemini-3.5-flash-lite-preview", "gemini-2.5-flash"} {
		for _, ts := range []time.Time{dec31, jan1} {
			p, ok := lookupPriceAt("gemini", model, 300_000, ts)
			if !ok || p.InputUSDPerMTok != 0.30 || p.OutputUSDPerMTok != 2.50 || p.CacheReadUSDPerMTok != 0.03 {
				t.Fatalf("%s at %s = ok:%v %+v, want $0.30/$2.50/$0.03", model, ts.Format("2006-01-02"), ok, p)
			}
		}
	}
}

func TestResolveProviderAndModelPrefersNativeGeminiResponseModel(t *testing.T) {
	tests := []struct {
		name         string
		provider     string
		reqModel     string
		respModel    string
		wantProvider string
		wantModel    string
	}{
		{
			name:         "native gemini auto-routed argon to carbon",
			provider:     "gemini",
			reqModel:     "gemini:gemini-4-argon",
			respModel:    "gemini-4-carbon",
			wantProvider: "gemini",
			wantModel:    "gemini-4-carbon",
		},
		{
			name:         "native gemini strips models/ prefix on response model",
			provider:     "gemini",
			reqModel:     "gemini:gemini-2.5-pro",
			respModel:    "models/gemini-3.8-flash",
			wantProvider: "gemini",
			wantModel:    "gemini-3.8-flash",
		},
		{
			name:         "native gemini falls back to request model when response empty",
			provider:     "gemini",
			reqModel:     "gemini:gemini-4-argon",
			respModel:    "",
			wantProvider: "gemini",
			wantModel:    "gemini-4-argon",
		},
		{
			name:         "openrouter preserves requested route over response model",
			provider:     "openrouter",
			reqModel:     "openrouter:google/gemini-3.8-flash",
			respModel:    "gemini-3.8-flash",
			wantProvider: "openrouter",
			wantModel:    "google/gemini-3.8-flash",
		},
		{
			name:         "openrouter free variant preserved over response model",
			provider:     "openrouter",
			reqModel:     "openrouter:google/gemini-3.8-flash:free",
			respModel:    "gemini-3.8-flash",
			wantProvider: "openrouter",
			wantModel:    "google/gemini-3.8-flash:free",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotProvider, gotModel := ResolveProviderAndModel(tc.provider, tc.reqModel, tc.respModel)
			if gotProvider != tc.wantProvider || gotModel != tc.wantModel {
				t.Fatalf("ResolveProviderAndModel(%q, %q, %q) = (%q, %q), want (%q, %q)",
					tc.provider, tc.reqModel, tc.respModel, gotProvider, gotModel, tc.wantProvider, tc.wantModel)
			}
		})
	}
}

func TestStorePricesEventsAtEventTimestampAcrossJan2027Boundary(t *testing.T) {
	store := NewStore(30)
	store.SetNowFunc(func() time.Time {
		return time.Date(2027, time.January, 5, 12, 0, 0, 0, time.UTC)
	})
	dec31 := time.Date(2026, time.December, 31, 23, 0, 0, 0, time.UTC)
	jan1 := time.Date(2027, time.January, 1, 1, 0, 0, 0, time.UTC)

	// Record identical 1M input token events on either side of the Jan 1 UTC cutoff.
	store.Record(UsageEvent{
		Timestamp:    dec31,
		Provider:     "gemini",
		RequestModel: "gemini:gemini-3.8-flash",
		UseCase:      "patrol",
		InputTokens:  1_000_000,
		SessionID:    "straddle-session",
	})
	store.Record(UsageEvent{
		Timestamp:    jan1,
		Provider:     "gemini",
		RequestModel: "gemini:gemini-3.8-flash",
		UseCase:      "patrol",
		InputTokens:  1_000_000,
		SessionID:    "straddle-session",
	})

	// Dec 31 event = $0.75; Jan 1 event = $1.50; combined = $2.25 (no retroactive repricing).
	usd, known := store.SessionCostUSD("straddle-session")
	if !known || math.Abs(usd-2.25) > 1e-9 {
		t.Fatalf("straddling SessionCostUSD = %f (known=%t), want 2.25", usd, known)
	}

	summary := store.GetSummary(30)
	if !summary.Totals.PricingKnown || math.Abs(summary.Totals.EstimatedUSD-2.25) > 1e-9 {
		t.Fatalf("straddling GetSummary(30) = %f (known=%t), want 2.25", summary.Totals.EstimatedUSD, summary.Totals.PricingKnown)
	}
	if len(summary.DailyTotals) != 2 {
		t.Fatalf("expected 2 daily totals, got %+v", summary.DailyTotals)
	}
	if summary.DailyTotals[0].Date != "2026-12-31" || math.Abs(summary.DailyTotals[0].EstimatedUSD-0.75) > 1e-9 {
		t.Fatalf("2026-12-31 daily total = %+v, want $0.75", summary.DailyTotals[0])
	}
	if summary.DailyTotals[1].Date != "2027-01-01" || math.Abs(summary.DailyTotals[1].EstimatedUSD-1.50) > 1e-9 {
		t.Fatalf("2027-01-01 daily total = %+v, want $1.50", summary.DailyTotals[1])
	}
}

func TestUnknownGeminiModelDoesNotFallbackToFlashPricingAndDistinguishesFree(t *testing.T) {
	for _, model := range []string{
		"gemini-4-unknown",
		"gemini-5-pro",
		"gemini-future-ultra",
	} {
		if usd, known, _ := EstimateUSD("gemini", model, 1_000_000, 100_000); known || usd != 0 {
			t.Errorf("unlisted Gemini model %q fell back to an estimate: usd=%f known=%t", model, usd, known)
		}
	}
	// Free local and reviewed OpenRouter :free routes are known at $0, unlike unknown models.
	if usd, known, _ := EstimateUSD("ollama", "qwen3:8b", 1_000_000, 100_000); !known || usd != 0 {
		t.Errorf("ollama free model should be known at $0, got usd=%f known=%t", usd, known)
	}
	if usd, known, _ := EstimateUSD("openrouter", "nvidia/nemotron-3.5-lightning:free", 1_000_000, 100_000); !known || usd != 0 {
		t.Errorf("reviewed OpenRouter :free route should be known at $0, got usd=%f known=%t", usd, known)
	}
}
