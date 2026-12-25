package securityutil

import (
	"errors"
	"net/url"
	"strings"
)

// InvalidWebhookURLDiagnostic stands in for a webhook URL that cannot be parsed.
const InvalidWebhookURLDiagnostic = "[invalid webhook URL]"

// RedactWebhookURLSecrets masks credentials commonly embedded in webhook URLs
// while preserving the URL shape needed for operator diagnostics.
func RedactWebhookURLSecrets(urlString string) string {
	// Userinfo can contain a password or a credential used as the username.
	// Do not use URL.Redacted: it preserves usernames. Fail closed on invalid
	// URLs rather than returning unparsed credentials to diagnostic callers.
	parsed, err := url.Parse(urlString)
	if err != nil {
		return InvalidWebhookURLDiagnostic
	}
	if parsed.User != nil {
		parsed.User = url.User("REDACTED")
		urlString = parsed.String()
	}

	// Slack incoming webhook paths are credentials, including legacy paths.
	// Match the parsed host, not a substring, and discard RawPath so escaped
	// credentials cannot survive URL.String(). Do not change the destination.
	switch strings.ToLower(parsed.Hostname()) {
	case "hooks.slack.com", "hooks.slack-gov.com":
		if strings.HasPrefix(parsed.Path, "/services/") {
			parsed.Path = "/services/REDACTED"
		} else {
			parsed.Path = "/REDACTED"
		}
		parsed.RawPath = ""
		urlString = parsed.String()
	case "discord.com", "discordapp.com":
		// Discord webhook IDs and tokens follow /webhooks/ in both
		// unversioned and versioned API paths. Mask the entire suffix,
		// including escaped credentials and compatibility endpoint paths.
		if idx := strings.Index(parsed.Path, "/webhooks/"); idx != -1 {
			parsed.Path = parsed.Path[:idx] + "/webhooks/REDACTED"
			parsed.RawPath = ""
			urlString = parsed.String()
		}
	}

	// Telegram also supports local API servers, so retain host-independent
	// masking, but inspect only the decoded path. Searching the whole URL
	// misses escaped prefixes and can mistake hostnames or query URLs for
	// bot credentials. Clear RawPath to prevent escaped secrets resurfacing.
	if idx := strings.Index(parsed.Path, "/bot"); idx != -1 {
		end := len(parsed.Path)
		if suffix := strings.Index(parsed.Path[idx+4:], "/"); suffix != -1 {
			end = idx + 4 + suffix
		}
		parsed.Path = parsed.Path[:idx+4] + "REDACTED" + parsed.Path[end:]
		parsed.RawPath = ""
		urlString = parsed.String()
	}

	// Decode names exactly once, as net/url does, but retain the original
	// spelling, order and unrelated values in diagnostic URLs. Inspect every
	// occurrence rather than Query().Get(), which would miss repeated keys.
	// Mask recognised credential names regardless of case for diagnostics only;
	// the destination retains the original, potentially case-sensitive query.
	parts := strings.Split(parsed.RawQuery, "&")
	changed := false
	for i, part := range parts {
		name, _, hasValue := strings.Cut(part, "=")
		decoded, err := url.QueryUnescape(name)
		if err != nil {
			return InvalidWebhookURLDiagnostic
		}
		switch strings.ToLower(decoded) {
		case "token", "apikey", "api_key", "key", "secret", "password":
			if hasValue {
				parts[i] = name + "=REDACTED"
				changed = true
			}
		}
	}
	if changed {
		parsed.RawQuery = strings.Join(parts, "&")
		return parsed.String()
	}
	return urlString
}

// RedactWebhookURLForLogs masks more than RedactWebhookURLSecrets, for logs and
// delivery errors that people who cannot edit webhooks may read. Any path or
// query can be the credential: Home Assistant, ntfy and Mattermost use the path.
// Only the scheme, the host, a known provider's own path and query names stay.
func RedactWebhookURLForLogs(urlString string) string {
	masked, err := url.Parse(RedactWebhookURLSecrets(urlString))
	if err != nil || masked.Host == "" {
		return InvalidWebhookURLDiagnostic
	}
	masked.Fragment, masked.RawFragment = "", ""
	switch host := strings.ToLower(masked.Hostname()); {
	case strings.Trim(masked.Path, "/") == "":
	case strings.HasPrefix(host, "hooks.slack") && (masked.Path == "/services/REDACTED" || masked.Path == "/REDACTED"):
	case (host == "discord.com" || host == "discordapp.com") && strings.HasSuffix(masked.Path, "/webhooks/REDACTED"):
	case masked.Path == "/botREDACTED" || masked.Path == "/botREDACTED/sendMessage":
	default:
		// Somebody else's path can hold text that only looks like a provider's.
		masked.Path, masked.RawPath = "/REDACTED", ""
	}
	if masked.RawQuery != "" {
		parts := strings.Split(masked.RawQuery, "&")
		for i, part := range parts {
			name, value, _ := strings.Cut(part, "=")
			// A bare credential can end in base64 padding.
			if strings.Trim(value, "=") != "" {
				parts[i] = name + "=REDACTED"
			} else {
				parts[i] = "REDACTED"
			}
		}
		masked.RawQuery = strings.Join(parts, "&")
	}
	return masked.String()
}

// WebhookURLParseReason says why an address cannot be parsed without repeating
// it. url.Error holds the whole address, and a port error quotes part of it.
func WebhookURLParseReason(err error) error {
	var parseErr *url.Error
	if errors.As(err, &parseErr) {
		err = parseErr.Err
	}
	if err != nil && strings.Contains(err.Error(), "invalid port") {
		return errors.New("invalid port")
	}
	return err
}

// WithoutRedirectAddress drops the malformed redirect address that net/http
// quotes in its error. It is the receiver's text, not a useful diagnostic.
func WithoutRedirectAddress(err error) error {
	if err != nil && strings.HasPrefix(err.Error(), "failed to parse Location header") {
		return errors.New("the receiver sent an invalid redirect address")
	}
	return err
}
