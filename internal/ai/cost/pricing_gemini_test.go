package cost

import (
	"math"
	"testing"
)

func TestGemini38FlashReviewedRoutePricing(t *testing.T) {
	for _, route := range []struct{ provider, model string }{
		{"gemini", "gemini-3.8-flash"},
		{"openrouter", "google/gemini-3.8-flash"},
	} {
		t.Run(route.provider, func(t *testing.T) {
			provider, model := ResolveProviderAndModel(route.provider, route.provider+":"+route.model, "gemini-3.8-flash")
			if provider != route.provider || model != route.model {
				t.Fatalf("usage lost the requested billing route: %s:%s", provider, model)
			}
			// Token counts from the live unhealthy-container qualification.
			usd, known, price := EstimateUSD(provider, model, 16068, 778)
			if !known || math.Abs(usd-0.0149685) > 1e-10 {
				t.Fatalf("live usage estimate = %f, known=%t", usd, known)
			}
			if price.InputUSDPerMTok != 0.75 || price.OutputUSDPerMTok != 3.75 || price.AsOf != "2026-09-06" {
				t.Fatalf("reviewed standard rates/date missing: %+v", price)
			}
			usd, known, _ = EstimateUSD(provider, model, 0, 0)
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

func TestGemini4ModelPricingAndCacheReadRates(t *testing.T) {
	tests := []struct {
		model     string
		inputRate float64
		outRate   float64
		cacheRead float64
	}{
		{model: "gemini-4-hydrogen", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075},
		{model: "gemini-4-hydrogen-preview", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075},
		{model: "gemini-helium", inputRate: 1.50, outRate: 7.50, cacheRead: 0.075},
		{model: "gemini-4-neon", inputRate: 3.00, outRate: 15.00, cacheRead: 0.15},
		{model: "gemini-4-carbon", inputRate: 4.00, outRate: 20.00, cacheRead: 0.20},
	}

	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			usage := TokenUsage{
				InputTokens:          1_000_000,
				OutputTokens:         500_000,
				CacheReadInputTokens: 2_000_000,
			}
			usd, known, price := EstimateUsageUSD("gemini", tc.model, usage)
			if !known {
				t.Fatalf("expected known pricing for %q", tc.model)
			}
			wantUSD := tc.inputRate + 0.5*tc.outRate + 2.0*tc.cacheRead
			if math.Abs(usd-wantUSD) > 1e-10 {
				t.Fatalf("EstimateUsageUSD(%q) = %f, want %f (price=%+v)", tc.model, usd, wantUSD, price)
			}
			if price.InputUSDPerMTok != tc.inputRate || price.OutputUSDPerMTok != tc.outRate || price.CacheReadUSDPerMTok != tc.cacheRead {
				t.Fatalf("unexpected rates for %q: %+v", tc.model, price)
			}
			if price.AsOf != "2026-12-28" {
				t.Fatalf("AsOf = %q, want 2026-12-28", price.AsOf)
			}
		})
	}
}

func TestUnknownGeminiModelDoesNotFallbackToFlashPricing(t *testing.T) {
	for _, model := range []string{
		"gemini-4-unknown",
		"gemini-5-pro",
		"gemini-future-ultra",
	} {
		if usd, known, _ := EstimateUSD("gemini", model, 1_000_000, 100_000); known || usd != 0 {
			t.Errorf("unlisted Gemini model %q fell back to an estimate: usd=%f known=%t", model, usd, known)
		}
	}
}
