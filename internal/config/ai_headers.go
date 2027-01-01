package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxAIProviderHeaders     = 16
	maxAIProviderHeaderBytes = 8192
)

// NormalizeAIProviderHeaders trims and validates the extra request headers an
// operator sets for a custom OpenAI-compatible endpoint. Errors name the header
// but never its value, which can be a secret.
func NormalizeAIProviderHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) > maxAIProviderHeaders {
		return nil, fmt.Errorf("supports at most %d headers", maxAIProviderHeaders)
	}
	normalized := make(map[string]string, len(headers))
	seen := make(map[string]struct{}, len(headers))
	total := 0
	for name, value := range headers {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !validAvailabilityHTTPHeaderName(name) {
			return nil, fmt.Errorf("has an invalid header name %q", name)
		}
		identity := strings.ToLower(name)
		if reservedAIProviderHeader(identity) {
			return nil, fmt.Errorf("can't set %s, which Pulse or the connection controls", name)
		}
		if _, duplicate := seen[identity]; duplicate {
			return nil, fmt.Errorf("lists %s more than once", name)
		}
		seen[identity] = struct{}{}
		if value == "" {
			return nil, fmt.Errorf("needs a value for %s", name)
		}
		for i := 0; i < len(value); i++ {
			if c := value[i]; (c < ' ' && c != '\t') || c == 0x7f {
				return nil, fmt.Errorf("has a line break or control character in the value of %s", name)
			}
		}
		total += len(name) + len(value)
		normalized[name] = value
	}
	if total > maxAIProviderHeaderBytes {
		return nil, fmt.Errorf("must total %d bytes or less", maxAIProviderHeaderBytes)
	}
	return normalized, nil
}

// reservedAIProviderHeader reports headers that would replace the API key or
// the request format, or that belong to a single connection. name is lowercase.
func reservedAIProviderHeader(name string) bool {
	switch name {
	case "authorization", "host", "accept", "accept-encoding", "expect",
		"connection", "keep-alive", "te", "trailer", "transfer-encoding", "upgrade", "http2-settings":
		return true
	}
	return strings.HasPrefix(name, "content-") || strings.HasPrefix(name, "proxy-")
}

// OpenAIRequestHeaders returns the saved extra headers. They belong to the
// custom base URL, so without one there are none to send.
func (c *AIConfig) OpenAIRequestHeaders() map[string]string {
	if c == nil || strings.TrimSpace(c.OpenAIBaseURL) == "" {
		return nil
	}
	return c.OpenAIHeaders
}

// OpenAIHeaderMaterial is a stable form of the extra headers for keyed digests
// that notice a credential change. It is empty without headers and holds their
// values, so it must never be stored or logged as it is.
func (c *AIConfig) OpenAIHeaderMaterial() string {
	headers := c.OpenAIRequestHeaders()
	if len(headers) == 0 {
		return ""
	}
	material, _ := json.Marshal(headers)
	return string(material)
}
