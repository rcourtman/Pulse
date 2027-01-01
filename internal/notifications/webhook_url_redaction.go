package notifications

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	pkgsecurityutil "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

const invalidWebhookURLDiagnostic = pkgsecurityutil.InvalidWebhookURLDiagnostic

// RedactWebhookURLSecrets masks credentials commonly embedded in webhook URLs
// while preserving the URL shape needed for operator diagnostics.
func RedactWebhookURLSecrets(urlString string) string {
	return pkgsecurityutil.RedactWebhookURLSecrets(urlString)
}

// RedactWebhookURLForLogs masks every part of a webhook URL that could be a
// credential. Logs and delivery errors use it, since more people read them.
func RedactWebhookURLForLogs(urlString string) string {
	return pkgsecurityutil.RedactWebhookURLForLogs(urlString)
}

// RedactWebhookDiagnosticSecrets masks webhook URLs embedded in diagnostic
// text while retaining the non-secret context around them. A malformed URL
// still fails closed rather than returning potentially sensitive text.
func RedactWebhookDiagnosticSecrets(message string) string {
	return redactDiagnosticURLs(message, RedactWebhookURLSecrets)
}

// RedactWebhookDiagnosticForReader does the same for someone who may not see
// webhook addresses. Entries saved by older versions can still contain one.
func RedactWebhookDiagnosticForReader(message string) string {
	return redactDiagnosticURLs(message, RedactWebhookURLForLogs)
}

// diagnosticURLScheme finds a URL in the message itself. Offsets from a
// lowercased copy do not fit it: lowercasing text that is not plain ASCII, such
// as a mail server's reply in a local encoding, can change its length.
var diagnosticURLScheme = regexp.MustCompile(`(?i)https?://`)

func redactDiagnosticURLs(message string, redactURL func(string) string) string {
	cursor := 0
	foundURL := false
	var redacted strings.Builder

	for cursor < len(message) {
		next := diagnosticURLScheme.FindStringIndex(message[cursor:])
		if next == nil {
			break
		}

		start := cursor + next[0]
		end := len(message)
		if whitespace := strings.IndexAny(message[start:], " \t\r\n"); whitespace != -1 {
			end = start + whitespace
		}
		// Go quotes the URL in its errors. Keep that punctuation readable.
		end = start + len(strings.TrimRight(message[start:end], `":,;)`))

		redactedURL := redactURL(message[start:end])
		if redactedURL == invalidWebhookURLDiagnostic {
			return invalidWebhookURLDiagnostic
		}
		redacted.WriteString(message[cursor:start])
		redacted.WriteString(redactedURL)
		cursor = end
		foundURL = true
	}

	if !foundURL {
		return redactSchemelessDiagnosticSecrets(message)
	}
	redacted.WriteString(message[cursor:])
	return redacted.String()
}

// redactSchemelessDiagnosticSecrets handles text with no http(s) URL. Only
// words that could hold a path or query credential are parsed, and a
// malformed one still fails closed. Parsing the whole message as one URL
// replaced ordinary error prose such as "execute apprise CLI: executable file
// not found in PATH" with the invalid-URL marker, because a colon before the
// first slash is not a valid relative URL.
func redactSchemelessDiagnosticSecrets(message string) string {
	var redacted strings.Builder
	rest := message
	for {
		end := strings.IndexAny(rest, " \t\r\n")
		if end == -1 {
			end = len(rest)
		}
		word := rest[:end]
		if strings.ContainsAny(word, "/?") {
			word = RedactWebhookURLSecrets(word)
			if word == invalidWebhookURLDiagnostic {
				return invalidWebhookURLDiagnostic
			}
		}
		redacted.WriteString(word)
		if end == len(rest) {
			return redacted.String()
		}
		redacted.WriteByte(rest[end])
		rest = rest[end+1:]
	}
}

func redactWebhookTransportError(err error) error {
	if err == nil {
		return nil
	}

	var urlError *url.Error
	if !errors.As(err, &urlError) {
		return err
	}

	redacted := *urlError
	redacted.URL = RedactWebhookURLForLogs(urlError.URL)
	redacted.Err = pkgsecurityutil.WithoutRedirectAddress(urlError.Err)
	if errors.Is(err, errNotificationRedirectOrigin) || errors.Is(err, errNotificationRedirectMethod) {
		// A receiver controls Location and can echo private payloads or keys
		// into arbitrary paths/query names. None of that URL is diagnostic data.
		redacted.URL = "[redirect destination withheld]"
	}
	return &redacted
}
