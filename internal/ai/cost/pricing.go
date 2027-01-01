package cost

import (
	"strings"
	"time"
)

// TokenPrice represents a price per million tokens for a model.
// Prices are estimates intended for cross-provider budgeting, not billing reconciliation.
type TokenPrice struct {
	InputUSDPerMTok  float64
	OutputUSDPerMTok float64
	// CacheWriteUSDPerMTok and CacheReadUSDPerMTok price the prompt-cache
	// buckets kept beside ordinary input tokens. Zero means this table has no
	// separate cache price for the model, and the bucket is charged at the
	// ordinary input rate, the conservative choice.
	CacheWriteUSDPerMTok float64
	CacheReadUSDPerMTok  float64
	AsOf                 string
}

// TokenUsage is one call's token counts by billing bucket. InputTokens is the
// provider's ordinary, uncached input count; the cache buckets are disjoint
// from it, so PromptTokens is their sum.
type TokenUsage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64
}

// PromptTokens is every token sent to the model, cached or not.
func (u TokenUsage) PromptTokens() int64 {
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
}

// Anthropic prices prompt-cache writes and reads as multiples of the model's
// input rate: a 5-minute cache write costs 1.25x and a cache read 0.1x
// (https://platform.claude.com/docs/en/about-claude/pricing, read 2026-10-03).
// Pulse only requests the 5-minute cache, so the 1-hour write rate is never
// charged.
const (
	anthropicCacheWriteMultiplier = 1.25
	anthropicCacheReadMultiplier  = 0.10
)

// EstimateUSD returns an estimated USD cost for the given provider/model and token counts.
// If the model pricing is unknown, ok is false and usd is 0.
func EstimateUSD(provider, model string, inputTokens, outputTokens int64) (usd float64, ok bool, price TokenPrice) {
	return EstimateUsageUSD(provider, model, TokenUsage{InputTokens: inputTokens, OutputTokens: outputTokens})
}

// EstimateUSDAt returns an estimated USD cost using the tariff in effect at the given time.
// A zero timestamp uses the current wall-clock time.
func EstimateUSDAt(provider, model string, inputTokens, outputTokens int64, at time.Time) (usd float64, ok bool, price TokenPrice) {
	return EstimateUsageUSDAt(provider, model, TokenUsage{InputTokens: inputTokens, OutputTokens: outputTokens}, at)
}

// EstimateUsageUSD prices every bucket of a call's usage: ordinary input and
// output at the model's rates, and prompt-cache writes and reads at the
// provider's cache rates when the table knows them, otherwise at the input
// rate. Tier selection uses the whole prompt, cached or not, because that is
// the context size providers tier on.
func EstimateUsageUSD(provider, model string, usage TokenUsage) (usd float64, ok bool, price TokenPrice) {
	return EstimateUsageUSDAt(provider, model, usage, time.Now())
}

// EstimateUsageUSDAt prices a call's token buckets using the tariff in effect
// at the given timestamp (or time.Now() when at is zero) so historical events
// retain the rates that applied when they ran and scheduled tariff transitions
// take effect on their exact UTC date without applying future rates early.
func EstimateUsageUSDAt(provider, model string, usage TokenUsage, at time.Time) (usd float64, ok bool, price TokenPrice) {
	price, ok = lookupPriceAt(provider, model, usage.PromptTokens(), at)
	if !ok {
		return 0, false, TokenPrice{}
	}
	cacheWrite := price.CacheWriteUSDPerMTok
	if cacheWrite <= 0 {
		cacheWrite = price.InputUSDPerMTok
	}
	cacheRead := price.CacheReadUSDPerMTok
	if cacheRead <= 0 {
		cacheRead = price.InputUSDPerMTok
	}
	usd = (float64(usage.InputTokens)/1_000_000.0)*price.InputUSDPerMTok +
		(float64(usage.OutputTokens)/1_000_000.0)*price.OutputUSDPerMTok +
		(float64(usage.CacheCreationInputTokens)/1_000_000.0)*cacheWrite +
		(float64(usage.CacheReadInputTokens)/1_000_000.0)*cacheRead
	return usd, true, price
}

type priceSchedule struct {
	EffectiveFrom time.Time
	Tiers         []priceTier
	AsOf          string
}

type modelPrice struct {
	Pattern   string
	Tiers     []priceTier
	AsOf      string
	Scheduled []priceSchedule
}

type priceTier struct {
	// MaxInputTokens is inclusive. Zero means no upper bound.
	MaxInputTokens       int64
	InputUSDPerMTok      float64
	OutputUSDPerMTok     float64
	CacheWriteUSDPerMTok float64
	CacheReadUSDPerMTok  float64
}

const pricingAsOf = "2026-08-29"

// PricingAsOf indicates the effective date of the pricing table used for estimation.
func PricingAsOf() string {
	return pricingAsOf
}

// NOTE: Keep this table small and conservative.
// The goal is quick estimation and relative comparisons, not exact billing.
var providerPrices = map[string][]modelPrice{
	"openai": {
		// Cached-input rates read 2026-12-25 from the model pages under
		// https://developers.openai.com/api/docs/models.
		withCacheRead(flatPrice("gpt-4o-mini*", 0.15, 0.60), 0.075),
		// Rates read from the gpt-4o model page as it stood on 2026-12-20.
		withCacheRead(flatPriceAsOf("gpt-4o*", 2.50, 10.00, "2026-12-20"), 1.25),
	},
	"anthropic": {
		// Anthropic first-party standard API prices.
		// Keep version-specific rows before broader family fallbacks because
		// lookupPrice returns the first matching prefix.
		// 5.6, Fable and Mythos 5.1 and 5.2 rates read from platform.claude.com on
		// 2027-01-01. Their cache reads cost less than the usual 0.1x input.
		// The 5-2 rows avoid a bare "5-2*", which would also match dated
		// generation 5 names such as claude-fable-5-20260609.
		anthropicFlatPriceAsOf("claude-opus-5-6*", 4.00, 20.00, 5.00, 0.20, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-sonnet-5-6*", 2.00, 10.00, 2.50, 0.10, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-fable-5-2", 8.00, 40.00, 10.00, 0.20, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-fable-5-2-*", 8.00, 40.00, 10.00, 0.20, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-mythos-5-2", 8.00, 40.00, 10.00, 0.20, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-mythos-5-2-*", 8.00, 40.00, 10.00, 0.20, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-fable-5-1*", 10.00, 50.00, 12.50, 0.25, "2027-01-01"),
		anthropicFlatPriceAsOf("claude-mythos-5-1*", 10.00, 50.00, 12.50, 0.25, "2027-01-01"),
		// 5.5 model and cache-read rates verified from platform.claude.com on 2026-12-02.
		anthropicFlatPriceAsOf("claude-opus-5-5*", 4.00, 20.00, 5.00, 0.20, "2026-12-02"),
		anthropicFlatPriceAsOf("claude-sonnet-5-5*", 2.00, 10.00, 2.50, 0.10, "2026-12-02"),
		anthropicTieredPriceAsOf("claude-haiku-5-5*", "2026-12-02",
			priceTier{MaxInputTokens: 100_000, InputUSDPerMTok: 0.10, OutputUSDPerMTok: 0.50, CacheWriteUSDPerMTok: 0.125, CacheReadUSDPerMTok: 0.01},
			priceTier{InputUSDPerMTok: 0.50, OutputUSDPerMTok: 2.50, CacheWriteUSDPerMTok: 0.625, CacheReadUSDPerMTok: 0.05},
		),
		flatPriceAsOf("claude-fable-5*", 10.00, 50.00, "2026-08-29"),
		flatPriceAsOf("claude-mythos-5*", 10.00, 50.00, "2026-08-29"),
		flatPriceAsOf("claude-opus-5*", 5.00, 25.00, "2026-08-28"),
		flatPriceAsOf("claude-opus-4-8*", 5.00, 25.00, "2026-08-28"),
		flatPriceAsOf("claude-opus-4-7*", 5.00, 25.00, "2026-08-28"),
		flatPriceAsOf("claude-opus-4-6*", 5.00, 25.00, "2026-08-28"),
		flatPriceAsOf("claude-opus-4-5*", 5.00, 25.00, "2026-08-28"),
		flatPrice("claude-opus*", 15.00, 75.00),
		flatPriceAsOf("claude-sonnet-5*", 2.00, 10.00, "2026-08-29"),
		flatPrice("claude-sonnet*", 3.00, 15.00),
		flatPriceAsOf("claude-haiku-4-5*", 1.00, 5.00, "2026-08-28"),
		flatPrice("claude-haiku*", 0.25, 1.25),
	},
	"deepseek": {
		// Input rates are cache-miss rates. Since 2026-08-16 DeepSeek charges
		// half price outside peak hours (01:00-04:00 and 06:00-10:00 UTC,
		// Monday to Friday). This table always uses the peak rates, so it can
		// overstate off-peak calls but never understates peak ones. Read from
		// https://api-docs.deepseek.com/quick_start/pricing/ as it stood on
		// 2026-12-31; the start times come from DeepSeek's release notes.
		withSchedule(withCacheRead(flatPrice("deepseek-v4-pro*", 0.435, 0.87), 0.044), deepseekProPeakSchedule),
		// deepseek-flash, and the retired deepseek-v4-flash names routed to it.
		// V4 Flash's own peak rates between 2026-08-16 and 2026-09-10 are no
		// longer published, so usage from those weeks keeps the earlier rate.
		withSchedule(withCacheRead(flatPrice("deepseek-v4-flash*", 0.14, 0.28), 0.006), deepseekFlashPeakSchedule),
		withSchedule(flatPrice("deepseek-*", 0.14, 0.28), deepseekFlashPeakSchedule),
	},
	"openrouter": {
		// OpenRouter model-catalog list prices, checked from the public Models API
		// (https://openrouter.ai/api/v1/models) on the per-route review date.
		// Keep these route-specific: OpenRouter aliases, variants, and provider
		// routing can have different prices and must remain unknown until reviewed.
		// Cache-read rates were read from the same routes' model pages on
		// 2026-12-25. deepseek-v4-flash has none here: its hosts charge between
		// $0.014 and $0.07, so cached tokens keep the input rate.
		withCacheRead(flatPriceAsOf("anthropic/claude-opus-4.8", 5.00, 25.00, "2026-07-14"), 0.50),
		withCacheRead(flatPriceAsOf("anthropic/claude-sonnet-5", 2.00, 10.00, "2026-07-14"), 0.20),
		flatPriceAsOf("deepseek/deepseek-v4-flash", 0.09, 0.18, "2026-07-14"),
		// OpenRouter passes on Google's price: the 50% introductory discount was
		// still listed on 2026-12-31 and gone when its model page was read on
		// 2027-01-01. Batch/alias routes are deliberately not covered by this
		// exact model ID.
		geminiFlashIntroToStandard("google/gemini-3.8-flash", "2026-09-06"),
		// Exact funded route reviewed from the Models API on 2026-09-07.
		// Its override starts at min_prompt_tokens=272000. The route page
		// gives no cache-read rate for that upper tier, so cached tokens there
		// keep the input rate.
		{Pattern: "openai/gpt-6-astra", AsOf: "2026-09-07", Tiers: []priceTier{
			{MaxInputTokens: 271999, InputUSDPerMTok: 10, OutputUSDPerMTok: 50, CacheReadUSDPerMTok: 1},
			{InputUSDPerMTok: 20, OutputUSDPerMTok: 75},
		}},
		flatPriceAsOf("nvidia/nemotron-3.5-lightning:free", 0, 0, "2026-08-14"),
		flatPriceAsOf("nvidia/nemotron-3-super-120b-a12b:free", 0, 0, "2026-08-14"),
		flatPriceAsOf("nvidia/nemotron-3-ultra-550b-a55b:free", 0, 0, "2026-08-15"),
	},
	"gemini": {
		// Gemini 4 standard paid-tier pricing, verified 2026-12-28 and 2026-12-30
		// from https://ai.google.dev/gemini-api/docs/pricing, deprecations, and
		// caching (flat 1M context, 95% implicit cache-read discount; implicit
		// cache writes become 1.25x base input starting 2027-01-12 UTC, while
		// generateContent usageMetadata reports reads only and no write count).
		gemini4Price("gemini-4-hydrogen*", 1.50, 7.50, 0.075, "2026-12-28"),
		gemini4Price("gemini-helium*", 1.50, 7.50, 0.075, "2026-12-28"),
		gemini4Price("gemini-4-neon*", 3.00, 15.00, 0.15, "2026-12-28"),
		gemini4Price("gemini-4-carbon*", 4.00, 20.00, 0.20, "2026-12-28"),
		// Deprecated 2026-12-15; auto-routes to gemini-4-carbon at Carbon rates.
		gemini4Price("gemini-4-argon*", 4.00, 20.00, 0.20, "2026-12-30"),
		// Standard introductory rates ($0.75/$3.75, cache read $0.075) through
		// 2026-12-31 UTC, transitioning to standard rates ($1.50/$7.50, cache
		// read $0.15) on 2027-01-01 UTC (verified 2027-01-01 from
		// https://ai.google.dev/gemini-api/docs/pricing and deprecations).
		// gemini-3.7-flash deprecated 2026-10-08; auto-routes to gemini-3.8-flash.
		geminiFlashIntroToStandard("gemini-3.8-flash*", "2026-09-06"),
		geminiFlashIntroToStandard("gemini-3.7-flash*", "2026-12-30"),
		geminiFlashIntroToStandard("gemini-3.6-flash*", "2026-12-30"),
		// Keep gemini-3.5-flash-lite* before gemini-3.5-flash* so Flash-Lite is
		// not mispriced at Flash rates. Verified 2026-12-30 from
		// https://ai.google.dev/gemini-api/docs/pricing ($0.30/$2.50, cache read $0.03).
		withCacheRead(flatPriceAsOf("gemini-3.5-flash-lite*", 0.30, 2.50, "2026-12-30"), 0.03),
		// Deprecated 2026-10-08; auto-routes to gemini-3.6-flash (intro through
		// 2026-12-31 UTC, then $1.50/$7.50/$0.15 starting 2027-01-01 UTC).
		withSchedule(
			withCacheRead(flatPrice("gemini-3.5-flash*", 1.50, 9.00), 0.15),
			geminiFlashIntroSchedule(utcDate(2026, time.October, 8), "2026-12-30"),
			geminiFlashJan2027Schedule,
		),
		// Gemini Developer API standard paid-tier pricing, checked from
		// https://ai.google.dev/gemini-api/docs/pricing on 2026-06-04.
		// Cache-read rates (text) read 2026-12-25: 3.5 Flash, 2.5 Pro and 2.5
		// Flash from https://cloud.google.com/gemini-enterprise-agent-platform/generative-ai/pricing,
		// whose input and output rates equal these; the rest from the Gemini
		// API page. Rows without one had no published rate.
		withCacheRead(tieredPrice("gemini-3.1-pro-preview*", priceTier{MaxInputTokens: 200_000, InputUSDPerMTok: 2.00, OutputUSDPerMTok: 12.00}, priceTier{InputUSDPerMTok: 4.00, OutputUSDPerMTok: 18.00}), 0.20, 0.40),
		tieredPrice("gemini-3.1-pro*", priceTier{MaxInputTokens: 200_000, InputUSDPerMTok: 2.00, OutputUSDPerMTok: 12.00}, priceTier{InputUSDPerMTok: 4.00, OutputUSDPerMTok: 18.00}),
		flatPrice("gemini-3.1-flash-live-preview*", 0.75, 4.50),
		flatPrice("gemini-3.1-flash-image*", 0.50, 3.00),
		withCacheRead(flatPrice("gemini-3.1-flash-lite*", 0.25, 1.50), 0.025),
		flatPrice("gemini-3-pro-image*", 2.00, 12.00),
		tieredPrice("gemini-3-pro-preview*", priceTier{MaxInputTokens: 200_000, InputUSDPerMTok: 2.00, OutputUSDPerMTok: 12.00}, priceTier{InputUSDPerMTok: 4.00, OutputUSDPerMTok: 18.00}),
		tieredPrice("gemini-3-pro*", priceTier{MaxInputTokens: 200_000, InputUSDPerMTok: 2.00, OutputUSDPerMTok: 12.00}, priceTier{InputUSDPerMTok: 4.00, OutputUSDPerMTok: 18.00}),
		withCacheRead(flatPrice("gemini-3-flash-preview*", 0.50, 3.00), 0.05),
		flatPrice("gemini-3-flash*", 0.50, 3.00),
		// Deprecated 2026-12-01; auto-routes to gemini-3.8-flash (flat intro rate
		// through 2026-12-31 UTC, then $1.50/$7.50/$0.15 starting 2027-01-01 UTC).
		withSchedule(
			withCacheRead(tieredPrice("gemini-2.5-pro*", priceTier{MaxInputTokens: 200_000, InputUSDPerMTok: 1.25, OutputUSDPerMTok: 10.00}, priceTier{InputUSDPerMTok: 2.50, OutputUSDPerMTok: 15.00}), 0.125, 0.25),
			geminiFlashIntroSchedule(utcDate(2026, time.December, 1), "2026-12-30"),
			geminiFlashJan2027Schedule,
		),
		flatPrice("gemini-2.5-flash-lite-preview*", 0.10, 0.40),
		withCacheRead(flatPrice("gemini-2.5-flash-lite*", 0.10, 0.40), 0.01),
		// Deprecated 2026-12-01; auto-routes to gemini-3.5-flash-lite at identical $0.30/$2.50/$0.03 rates.
		withCacheRead(flatPrice("gemini-2.5-flash*", 0.30, 2.50), 0.03),
		flatPrice("gemini-2.0-flash-lite*", 0.075, 0.30),
		flatPrice("gemini-2.0-flash*", 0.10, 0.40),
		flatPrice("gemini-1.5-pro*", 1.25, 5.00),
		flatPrice("gemini-1.5-flash*", 0.075, 0.30),
	},
	"ollama": {
		flatPrice("*", 0, 0),
	},
}

func utcDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func withSchedule(price modelPrice, entries ...priceSchedule) modelPrice {
	price.Scheduled = append(price.Scheduled, entries...)
	return price
}

func gemini4Price(pattern string, inputUSDPerMTok, outputUSDPerMTok, cacheReadUSDPerMTok float64, asOf string) modelPrice {
	return withSchedule(
		withCacheRead(flatPriceAsOf(pattern, inputUSDPerMTok, outputUSDPerMTok, asOf), cacheReadUSDPerMTok),
		priceSchedule{
			EffectiveFrom: utcDate(2027, time.January, 12),
			AsOf:          "2027-01-12",
			Tiers: []priceTier{{
				InputUSDPerMTok:      inputUSDPerMTok,
				OutputUSDPerMTok:     outputUSDPerMTok,
				CacheWriteUSDPerMTok: inputUSDPerMTok * 1.25,
				CacheReadUSDPerMTok:  cacheReadUSDPerMTok,
			}},
		},
	)
}

func geminiFlashIntroSchedule(effectiveFrom time.Time, asOf string) priceSchedule {
	return priceSchedule{
		EffectiveFrom: effectiveFrom,
		AsOf:          asOf,
		Tiers: []priceTier{{
			InputUSDPerMTok:     0.75,
			OutputUSDPerMTok:    3.75,
			CacheReadUSDPerMTok: 0.075,
		}},
	}
}

var deepseekProPeakSchedule = priceSchedule{
	EffectiveFrom: time.Date(2026, time.August, 16, 16, 0, 0, 0, time.UTC),
	AsOf:          "2026-12-31",
	Tiers: []priceTier{{
		InputUSDPerMTok:     1.32,
		OutputUSDPerMTok:    3.96,
		CacheReadUSDPerMTok: 0.044,
	}},
}

var deepseekFlashPeakSchedule = priceSchedule{
	EffectiveFrom: time.Date(2026, time.September, 10, 4, 0, 0, 0, time.UTC),
	AsOf:          "2026-12-31",
	Tiers: []priceTier{{
		InputUSDPerMTok:     0.30,
		OutputUSDPerMTok:    1.20,
		CacheReadUSDPerMTok: 0.006,
	}},
}

var geminiFlashJan2027Schedule = priceSchedule{
	EffectiveFrom: utcDate(2027, time.January, 1),
	AsOf:          "2027-01-01",
	Tiers: []priceTier{{
		InputUSDPerMTok:     1.50,
		OutputUSDPerMTok:    7.50,
		CacheReadUSDPerMTok: 0.15,
	}},
}

func geminiFlashIntroToStandard(pattern, asOf string) modelPrice {
	return withSchedule(
		withCacheRead(flatPriceAsOf(pattern, 0.75, 3.75, asOf), 0.075),
		geminiFlashJan2027Schedule,
	)
}

func flatPrice(pattern string, inputUSDPerMTok, outputUSDPerMTok float64) modelPrice {
	return modelPrice{
		Pattern: pattern,
		Tiers: []priceTier{{
			InputUSDPerMTok:  inputUSDPerMTok,
			OutputUSDPerMTok: outputUSDPerMTok,
		}},
	}
}

func flatPriceAsOf(pattern string, inputUSDPerMTok, outputUSDPerMTok float64, asOf string) modelPrice {
	price := flatPrice(pattern, inputUSDPerMTok, outputUSDPerMTok)
	price.AsOf = asOf
	return price
}

// withCacheRead sets the published cache-read rate of each price tier, in order.
func withCacheRead(price modelPrice, cacheReadUSDPerMTok ...float64) modelPrice {
	for i, rate := range cacheReadUSDPerMTok {
		price.Tiers[i].CacheReadUSDPerMTok = rate
	}
	return price
}

func tieredPrice(pattern string, tiers ...priceTier) modelPrice {
	return modelPrice{
		Pattern: pattern,
		Tiers:   tiers,
	}
}

func anthropicFlatPriceAsOf(pattern string, inputUSDPerMTok, outputUSDPerMTok, cacheWriteUSDPerMTok, cacheReadUSDPerMTok float64, asOf string) modelPrice {
	return modelPrice{
		Pattern: pattern,
		AsOf:    asOf,
		Tiers: []priceTier{{
			InputUSDPerMTok:      inputUSDPerMTok,
			OutputUSDPerMTok:     outputUSDPerMTok,
			CacheWriteUSDPerMTok: cacheWriteUSDPerMTok,
			CacheReadUSDPerMTok:  cacheReadUSDPerMTok,
		}},
	}
}

func anthropicTieredPriceAsOf(pattern, asOf string, tiers ...priceTier) modelPrice {
	return modelPrice{
		Pattern: pattern,
		AsOf:    asOf,
		Tiers:   tiers,
	}
}

func lookupPrice(provider, model string, inputTokens int64) (TokenPrice, bool) {
	return lookupPriceAt(provider, model, inputTokens, time.Now())
}

func lookupPriceAt(provider, model string, inputTokens int64, at time.Time) (TokenPrice, bool) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.ToLower(strings.TrimSpace(model))
	if provider == "" || model == "" {
		return TokenPrice{}, false
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()

	prices, ok := providerPrices[provider]
	if !ok {
		return TokenPrice{}, false
	}

	for _, p := range prices {
		if matchPattern(model, strings.ToLower(p.Pattern)) {
			tiers, asOf := selectPriceSchedule(p, at)
			tier, ok := selectPriceTier(tiers, inputTokens)
			if !ok {
				return TokenPrice{}, false
			}
			if asOf == "" {
				asOf = pricingAsOf
			}
			price := TokenPrice{
				InputUSDPerMTok:      tier.InputUSDPerMTok,
				OutputUSDPerMTok:     tier.OutputUSDPerMTok,
				CacheWriteUSDPerMTok: tier.CacheWriteUSDPerMTok,
				CacheReadUSDPerMTok:  tier.CacheReadUSDPerMTok,
				AsOf:                 asOf,
			}
			if provider == "anthropic" {
				if price.CacheWriteUSDPerMTok <= 0 {
					price.CacheWriteUSDPerMTok = tier.InputUSDPerMTok * anthropicCacheWriteMultiplier
				}
				if price.CacheReadUSDPerMTok <= 0 {
					price.CacheReadUSDPerMTok = tier.InputUSDPerMTok * anthropicCacheReadMultiplier
				}
			}
			return price, true
		}
	}
	return TokenPrice{}, false
}

func selectPriceSchedule(p modelPrice, at time.Time) ([]priceTier, string) {
	tiers := p.Tiers
	asOf := p.AsOf
	for _, sched := range p.Scheduled {
		if sched.EffectiveFrom.IsZero() || !at.Before(sched.EffectiveFrom) {
			tiers = sched.Tiers
			if sched.AsOf != "" {
				asOf = sched.AsOf
			}
		}
	}
	return tiers, asOf
}

func selectPriceTier(tiers []priceTier, inputTokens int64) (priceTier, bool) {
	if len(tiers) == 0 {
		return priceTier{}, false
	}
	if inputTokens < 0 {
		inputTokens = 0
	}
	for _, tier := range tiers {
		if tier.MaxInputTokens == 0 || inputTokens <= tier.MaxInputTokens {
			return tier, true
		}
	}
	return tiers[len(tiers)-1], true
}

func matchPattern(model, pattern string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(model, strings.TrimSuffix(pattern, "*"))
	}
	return model == pattern
}
