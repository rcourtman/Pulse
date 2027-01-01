package cost

import (
	"math"
	"testing"
	"time"
)

func TestLookupPriceUsesCurrentAnthropicOpusPricing(t *testing.T) {
	tests := []struct {
		model  string
		input  float64
		output float64
		asOf   string
	}{
		{model: "claude-opus-5", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-5-20260801", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-4-8", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-4-7", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-4-6", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-4-5-20251101", input: 5.00, output: 25.00, asOf: "2026-08-28"},
		{model: "claude-opus-4-1-20250805", input: 15.00, output: 75.00, asOf: pricingAsOf},
		{model: "claude-opus-4-20250514", input: 15.00, output: 75.00, asOf: pricingAsOf},
		{model: "claude-opus-20240229", input: 15.00, output: 75.00, asOf: pricingAsOf},
	}

	for _, test := range tests {
		t.Run(test.model, func(t *testing.T) {
			price, ok := lookupPrice("anthropic", test.model, 50_000)
			if !ok {
				t.Fatal("expected Anthropic Opus pricing to resolve")
			}
			if price.InputUSDPerMTok != test.input || price.OutputUSDPerMTok != test.output {
				t.Fatalf("unexpected Anthropic Opus price: %+v", price)
			}
			if price.AsOf != test.asOf {
				t.Fatalf("Anthropic Opus pricing date = %q, want %q", price.AsOf, test.asOf)
			}
		})
	}
}

func TestLookupPriceUsesCurrentAnthropicHaiku45Pricing(t *testing.T) {
	price, ok := lookupPrice("anthropic", "claude-haiku-4-5-20251001", 50_000)
	if !ok {
		t.Fatal("expected Anthropic Haiku 4.5 pricing to resolve")
	}
	if price.InputUSDPerMTok != 1.00 || price.OutputUSDPerMTok != 5.00 {
		t.Fatalf("unexpected Anthropic Haiku 4.5 price: %+v", price)
	}
	if price.AsOf != "2026-08-28" {
		t.Fatalf("Anthropic Haiku 4.5 pricing date = %q, want 2026-08-28", price.AsOf)
	}
}

func TestLookupPriceUsesCurrentAnthropicGeneration5Pricing(t *testing.T) {
	tests := []struct {
		model  string
		input  float64
		output float64
	}{
		{model: "claude-fable-5", input: 10.00, output: 50.00},
		{model: "claude-fable-5-20260609", input: 10.00, output: 50.00},
		{model: "claude-mythos-5", input: 10.00, output: 50.00},
		{model: "claude-mythos-5-20260609", input: 10.00, output: 50.00},
		{model: "claude-sonnet-5", input: 2.00, output: 10.00},
		{model: "claude-sonnet-5-20260630", input: 2.00, output: 10.00},
	}

	for _, test := range tests {
		t.Run(test.model, func(t *testing.T) {
			price, ok := lookupPrice("anthropic", test.model, 50_000)
			if !ok {
				t.Fatal("expected current Anthropic generation 5 pricing to resolve")
			}
			if price.InputUSDPerMTok != test.input || price.OutputUSDPerMTok != test.output {
				t.Fatalf("unexpected Anthropic generation 5 price: %+v", price)
			}
			if price.AsOf != "2026-08-29" {
				t.Fatalf("Anthropic generation 5 pricing date = %q, want 2026-08-29", price.AsOf)
			}
		})
	}
}

func TestEstimateUsageUSDPricesAnthropicCacheBucketsAtCacheRates(t *testing.T) {
	usage := TokenUsage{InputTokens: 100_000, OutputTokens: 10_000, CacheCreationInputTokens: 200_000, CacheReadInputTokens: 1_000_000}
	usd, ok, price := EstimateUsageUSD("anthropic", "claude-sonnet-5", usage)
	if !ok {
		t.Fatal("expected known pricing for claude-sonnet-5")
	}
	// Sonnet 5 input is 2.00/M, so a 5-minute cache write is 2.50/M and a
	// cache read 0.20/M.
	if price.CacheWriteUSDPerMTok != 2.5 || price.CacheReadUSDPerMTok != 0.2 {
		t.Fatalf("unexpected cache rates: %+v", price)
	}
	want := 0.1*2.00 + 0.01*10.00 + 0.2*2.50 + 1.0*0.20
	if math.Abs(usd-want) > 1e-9 {
		t.Fatalf("usd = %f, want %f", usd, want)
	}
	// Charging the whole prompt at the input rate overstates a cached run.
	flat, _, _ := EstimateUSD("anthropic", "claude-sonnet-5", usage.PromptTokens(), usage.OutputTokens)
	if flat <= usd {
		t.Fatalf("flat input-rate estimate %f should exceed cache-aware %f", flat, usd)
	}
}

func TestEstimateUsageUSDFallsBackToInputRateWithoutCachePrices(t *testing.T) {
	usage := TokenUsage{InputTokens: 100_000, CacheReadInputTokens: 100_000}
	usd, ok, price := EstimateUsageUSD("openrouter", "deepseek/deepseek-v4-flash", usage)
	if !ok {
		t.Fatal("expected known pricing for deepseek/deepseek-v4-flash")
	}
	if price.CacheWriteUSDPerMTok != 0 || price.CacheReadUSDPerMTok != 0 {
		t.Fatalf("the route must carry no cache prices: %+v", price)
	}
	// Both buckets at 0.09/M: conservative, never below the provider's bill.
	if want := 0.2 * 0.09; math.Abs(usd-want) > 1e-9 {
		t.Fatalf("usd = %f, want %f", usd, want)
	}
	// Without cache buckets the two estimators agree exactly.
	a, _, _ := EstimateUSD("openai", "gpt-4o-mini", 100_000, 2_000)
	b, _, _ := EstimateUsageUSD("openai", "gpt-4o-mini", TokenUsage{InputTokens: 100_000, OutputTokens: 2_000})
	if a != b {
		t.Fatalf("EstimateUSD %f != EstimateUsageUSD %f", a, b)
	}
}

func TestLookupPriceUsesCurrentAnthropicGeneration55PricingAndCacheRates(t *testing.T) {
	tests := []struct {
		model      string
		promptToks int64
		input      float64
		output     float64
		cacheWrite float64
		cacheRead  float64
		asOf       string
	}{
		{model: "claude-opus-5-6", promptToks: 50_000, input: 4.00, output: 20.00, cacheWrite: 5.00, cacheRead: 0.20, asOf: "2027-01-01"},
		{model: "claude-sonnet-5-6", promptToks: 50_000, input: 2.00, output: 10.00, cacheWrite: 2.50, cacheRead: 0.10, asOf: "2027-01-01"},
		{model: "claude-fable-5-2", promptToks: 50_000, input: 8.00, output: 40.00, cacheWrite: 10.00, cacheRead: 0.20, asOf: "2027-01-01"},
		{model: "claude-mythos-5-2", promptToks: 50_000, input: 8.00, output: 40.00, cacheWrite: 10.00, cacheRead: 0.20, asOf: "2027-01-01"},
		{model: "claude-fable-5-1", promptToks: 50_000, input: 10.00, output: 50.00, cacheWrite: 12.50, cacheRead: 0.25, asOf: "2027-01-01"},
		{model: "claude-mythos-5-1", promptToks: 50_000, input: 10.00, output: 50.00, cacheWrite: 12.50, cacheRead: 0.25, asOf: "2027-01-01"},
		{model: "claude-opus-5-5", promptToks: 50_000, input: 4.00, output: 20.00, cacheWrite: 5.00, cacheRead: 0.20, asOf: "2026-12-02"},
		{model: "claude-opus-5-5-20261101", promptToks: 250_000, input: 4.00, output: 20.00, cacheWrite: 5.00, cacheRead: 0.20, asOf: "2026-12-02"},
		{model: "claude-sonnet-5-5", promptToks: 50_000, input: 2.00, output: 10.00, cacheWrite: 2.50, cacheRead: 0.10, asOf: "2026-12-02"},
		{model: "claude-sonnet-5-5-20261101", promptToks: 50_000, input: 2.00, output: 10.00, cacheWrite: 2.50, cacheRead: 0.10, asOf: "2026-12-02"},
		{model: "claude-haiku-5-5", promptToks: 100_000, input: 0.10, output: 0.50, cacheWrite: 0.125, cacheRead: 0.01, asOf: "2026-12-02"},
		{model: "claude-haiku-5-5-20261101", promptToks: 100_001, input: 0.50, output: 2.50, cacheWrite: 0.625, cacheRead: 0.05, asOf: "2026-12-02"},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			price, ok := lookupPrice("anthropic", tt.model, tt.promptToks)
			if !ok {
				t.Fatalf("expected pricing to resolve for %s", tt.model)
			}
			if price.InputUSDPerMTok != tt.input || price.OutputUSDPerMTok != tt.output {
				t.Fatalf("base price = (%v, %v), want (%v, %v)", price.InputUSDPerMTok, price.OutputUSDPerMTok, tt.input, tt.output)
			}
			if price.CacheWriteUSDPerMTok != tt.cacheWrite || price.CacheReadUSDPerMTok != tt.cacheRead {
				t.Fatalf("cache price = (%v, %v), want (%v, %v)", price.CacheWriteUSDPerMTok, price.CacheReadUSDPerMTok, tt.cacheWrite, tt.cacheRead)
			}
			if price.AsOf != tt.asOf {
				t.Fatalf("AsOf = %q, want %q", price.AsOf, tt.asOf)
			}
		})
	}
}

func TestEstimateUsageUSDUsesModelSpecificOpus55AndHaiku55CacheRates(t *testing.T) {
	usage := TokenUsage{
		InputTokens:              100_000,
		OutputTokens:             10_000,
		CacheCreationInputTokens: 200_000,
		CacheReadInputTokens:     1_000_000,
	}
	usd, ok, price := EstimateUsageUSD("anthropic", "claude-opus-5-5", usage)
	if !ok {
		t.Fatal("expected known pricing for claude-opus-5-5")
	}
	if price.CacheReadUSDPerMTok != 0.20 {
		t.Fatalf("opus 5.5 cache read = %v, want 0.20", price.CacheReadUSDPerMTok)
	}
	want := 0.1*4.00 + 0.01*20.00 + 0.2*5.00 + 1.0*0.20
	if math.Abs(usd-want) > 1e-9 {
		t.Fatalf("opus 5.5 usd = %f, want %f", usd, want)
	}

	// Haiku 5.5 long-context tier switches when cached+uncached prompt tokens > 100k.
	haikuLong := TokenUsage{
		InputTokens:          20_000,
		OutputTokens:         10_000,
		CacheReadInputTokens: 90_000, // total prompt = 110_000 -> >100k tier
	}
	haikuUSD, ok, haikuPrice := EstimateUsageUSD("anthropic", "claude-haiku-5-5", haikuLong)
	if !ok {
		t.Fatal("expected known pricing for claude-haiku-5-5")
	}
	if haikuPrice.InputUSDPerMTok != 0.50 || haikuPrice.CacheReadUSDPerMTok != 0.05 {
		t.Fatalf("unexpected haiku 5.5 long-context price: %+v", haikuPrice)
	}
	wantHaiku := 0.02*0.50 + 0.01*2.50 + 0.09*0.05
	if math.Abs(haikuUSD-wantHaiku) > 1e-9 {
		t.Fatalf("haiku 5.5 usd = %f, want %f", haikuUSD, wantHaiku)
	}
}

func TestEstimateUsageUSDChargesPublishedCacheReadRates(t *testing.T) {
	beforeDec2026 := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	dec2026 := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	jan2027 := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		provider, model string
		input, cached   int64
		at              time.Time
		want            float64
	}{
		{"openai", "gpt-4o", 8_000, 32_000, dec2026, 0.02 + 0.04},
		{"openai", "gpt-4o-mini", 0, 1_000_000, dec2026, 0.075},
		{"deepseek", "deepseek-v4-flash", 0, 1_000_000, dec2026, 0.006},
		{"deepseek", "deepseek-v4-pro", 0, 1_000_000, dec2026, 0.044},
		{"openrouter", "anthropic/claude-opus-4.8", 0, 1_000_000, dec2026, 0.50},
		{"openrouter", "anthropic/claude-sonnet-5", 0, 1_000_000, dec2026, 0.20},
		{"openrouter", "google/gemini-3.8-flash", 0, 1_000_000, dec2026, 0.075},
		{"openrouter", "google/gemini-3.8-flash", 0, 1_000_000, jan2027, 0.15},
		{"openrouter", "openai/gpt-6-astra", 0, 200_000, dec2026, 0.20},
		{"openrouter", "openai/gpt-6-astra", 0, 300_000, dec2026, 6.00}, // no published rate
		{"gemini", "gemini-3.8-flash", 2_000, 8_000, dec2026, 0.0015 + 0.0006},
		{"gemini", "gemini-3.8-flash", 2_000, 8_000, jan2027, 0.003 + 0.0012},
		{"gemini", "gemini-3.1-pro-preview", 0, 200_000, dec2026, 0.04},
		// The whole prompt picks the tier, cached or not.
		{"gemini", "gemini-3.1-pro-preview", 100_000, 200_000, dec2026, 0.40 + 0.08},
		{"gemini", "gemini-2.5-pro", 0, 300_000, beforeDec2026, 0.075},
		{"gemini", "gemini-2.5-pro", 0, 300_000, dec2026, 0.0225},
		{"gemini", "gemini-2.5-pro", 0, 300_000, jan2027, 0.045},
		{"gemini", "gemini-2.0-flash", 0, 1_000_000, dec2026, 0.10}, // no published rate
	} {
		usd, ok, _ := EstimateUsageUSDAt(tc.provider, tc.model, TokenUsage{InputTokens: tc.input, CacheReadInputTokens: tc.cached}, tc.at)
		if !ok || math.Abs(usd-tc.want) > 1e-9 {
			t.Errorf("%s/%s @%s %d+%d cached = %f (known=%v), want %f", tc.provider, tc.model, tc.at.Format("2006-01-02"), tc.input, tc.cached, usd, ok, tc.want)
		}
	}
}

// A published cache read never costs more than ordinary input.
func TestCacheReadRatesStayBelowInputRates(t *testing.T) {
	checkTiers := func(provider, pattern string, tiers []priceTier) {
		for _, tier := range tiers {
			if tier.CacheReadUSDPerMTok > 0 && tier.CacheReadUSDPerMTok >= tier.InputUSDPerMTok {
				t.Errorf("%s %s: cache read %f >= input %f", provider, pattern, tier.CacheReadUSDPerMTok, tier.InputUSDPerMTok)
			}
		}
	}
	for provider, prices := range providerPrices {
		for _, price := range prices {
			checkTiers(provider, price.Pattern, price.Tiers)
			for _, sched := range price.Scheduled {
				checkTiers(provider, price.Pattern, sched.Tiers)
			}
		}
	}
}
