package cost

import "strings"

// ResolveProviderAndModel normalizes an AI usage event into a provider and model pair for reporting/pricing.
// It intentionally applies compatibility heuristics so OpenAI-compatible APIs (like DeepSeek) still price correctly.
func ResolveProviderAndModel(eventProvider, requestModel, responseModel string) (provider, model string) {
	provider = strings.ToLower(strings.TrimSpace(eventProvider))

	model = normalizeModelForProvider(provider, requestModel, responseModel)
	if provider == "" && requestModel != "" {
		parts := strings.SplitN(strings.TrimSpace(requestModel), ":", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" {
			provider = strings.ToLower(strings.TrimSpace(parts[0]))
		}
	}

	provider, model = inferProviderAndModel(provider, model)
	return provider, model
}

func normalizeModelForProvider(provider, requestModel, responseModel string) string {
	// Native Gemini Developer API responses carry modelVersion, which names
	// the serving model Google bills when a deprecated alias auto-routes.
	// Gateway providers like OpenRouter still bill by the requested route.
	if provider == "gemini" {
		if resp := stripProviderModelPrefix(provider, responseModel); resp != "" {
			return resp
		}
	}
	if req := stripProviderModelPrefix(provider, requestModel); req != "" {
		return req
	}
	return stripProviderModelPrefix(provider, responseModel)
}

func stripProviderModelPrefix(provider, model string) string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return ""
	}
	if provider != "" {
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) == 2 && strings.ToLower(strings.TrimSpace(parts[0])) == provider {
			trimmed = strings.TrimSpace(parts[1])
		}
	}
	if provider == "gemini" && len(trimmed) >= len("models/") && strings.EqualFold(trimmed[:len("models/")], "models/") {
		trimmed = strings.TrimSpace(trimmed[len("models/"):])
	}
	return trimmed
}

func inferProviderAndModel(provider, model string) (string, string) {
	switch provider {
	case "openai":
		trimmed := strings.ToLower(strings.TrimSpace(model))
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) == "deepseek" {
			return "deepseek", strings.TrimSpace(parts[1])
		}
		if strings.HasPrefix(trimmed, "deepseek") {
			return "deepseek", strings.TrimSpace(model)
		}
	}
	return provider, strings.TrimSpace(model)
}
