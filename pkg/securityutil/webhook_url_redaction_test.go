package securityutil

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestRedactWebhookURLForLogs(t *testing.T) {
	for input, want := range map[string]string{
		"https://home.example/api/webhook/path-secret":                    "https://home.example/REDACTED",
		"https://ntfy.example/topic-secret?priority=high&flag-secret#end": "https://ntfy.example/REDACTED?priority=REDACTED&REDACTED",
		"https://user:pw@chat.example:8443/hooks/path%2Dsecret":           "https://REDACTED@chat.example:8443/REDACTED",
		"https://chat.example/":                                           "https://chat.example/",
		"https://chat.example":                                            "https://chat.example",
		"https://hooks.slack.com/services/T/B/path-secret?channel=ops":    "https://hooks.slack.com/services/REDACTED?channel=REDACTED",
		"https://api.telegram.org/bot1:secret/sendMessage?chat_id=5":      "https://api.telegram.org/botREDACTED/sendMessage?chat_id=REDACTED",
		"https://chat.example/%zz":                                        InvalidWebhookURLDiagnostic,
		"https://chat.example/hook/path-secret/bots":                      "https://chat.example/REDACTED",
		"https://chat.example/bots/path-secret":                           "https://chat.example/REDACTED",
		"https://chat.example/?c2VjcmV0==&token=":                         "https://chat.example/?REDACTED&token=REDACTED",
		"path-secret": InvalidWebhookURLDiagnostic,
	} {
		if got := RedactWebhookURLForLogs(input); got != want {
			t.Errorf("RedactWebhookURLForLogs(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestWebhookURLErrorsDoNotRepeatTheAddress(t *testing.T) {
	for _, raw := range []string{"https://chat.example/path-secret/95% used", "https://chat.example:port-secret/"} {
		_, err := url.Parse(raw)
		if reason := WebhookURLParseReason(err); reason == nil || strings.Contains(reason.Error(), "secret") {
			t.Errorf("%q: %v", raw, reason)
		}
	}
	location := errors.New(`failed to parse Location header "https://x.example/%zz-secret": invalid URL escape`)
	if got := WithoutRedirectAddress(location); strings.Contains(got.Error(), "secret") {
		t.Error(got)
	}
	other := errors.New("connection refused")
	if WithoutRedirectAddress(other) != other || WithoutRedirectAddress(nil) != nil {
		t.Error("other errors must pass through")
	}
}
