package securityutil

import "testing"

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
		"path-secret":                                                     InvalidWebhookURLDiagnostic,
	} {
		if got := RedactWebhookURLForLogs(input); got != want {
			t.Errorf("RedactWebhookURLForLogs(%q) = %q, want %q", input, got, want)
		}
	}
}
