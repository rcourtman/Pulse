package secretredact

import (
	"strings"
	"testing"
)

// The rules are the ones the server applied to text bound for a model before
// they moved here. The server's own tests still run them through its wrapper;
// these hold the package's contract for the agent, which masks log lines on
// the host with nothing else in front of it.
func TestTextMasksCredentialsAndLeavesTheRest(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		secrets  []string
		keeps    []string
	}{
		{"key and value", `level=error msg="login failed" DB_PASSWORD=hunter2 retry=3`, []string{"hunter2"}, []string{"level=error"}},
		{"credentials in a URL", "dial postgres://vault:s3cr3t@10.0.0.5:5432/vault: connection refused", []string{"s3cr3t"}, []string{"10.0.0.5:5432", "connection refused"}},
		{"bearer header", "GET /api Authorization: Bearer abcDEF123456.token-value", []string{"abcDEF123456"}, []string{"GET /api"}},
		{"query string", "fetch https://example.test/hook?token=tok-abc123&x=1 failed", []string{"tok-abc123"}, []string{"example.test/hook"}},
		{"provider key", "using key sk-live0123456789abcdef for upstream", []string{"sk-live0123456789abcdef"}, []string{"for upstream"}},
		{"private key block", "loading key\n-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----\nstarted", []string{"MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"}, []string{"loading key", "started"}},
		{"short key names", "DB_PASS=hunter2", []string{"hunter2"}, []string{"DB_PASS"}},
		{"short key name as a separate word", `"Env": ["SMTP_PASS=hunter2"]`, []string{"hunter2"}, []string{"SMTP_PASS"}},
		{"XML", `<Config><Port>8989</Port><ApiKey>0123abcd</ApiKey><Password enc="0">hunter2</Password></Config>`, []string{"0123abcd", "hunter2"}, []string{"<Port>8989</Port>", "</ApiKey>"}},
		{"indented key block", "tls:\n    -----BEGIN PRIVATE KEY-----\n    MIIEvQIBADANBg\n    -----END PRIVATE KEY-----\nport: 1", []string{"MIIEvQIBADANBg"}, []string{"tls:", "port: 1"}},
		{"kubeconfig key", "    client-key-data: LS0tLS1CRUdJTg==", []string{"LS0tLS1CRUdJTg"}, []string{"client-key-data"}},
		{"Slack webhook", "post https://hooks.slack.com/services/T000/B000/XXXX failed", []string{"XXXX"}, []string{"hooks.slack.com", "failed"}},
		{"Discord webhook", "post https://discord.com/api/webhooks/123/abcDEF failed", []string{"abcDEF"}, []string{"discord.com", "failed"}},
		{"JSON inside JSON", `{"msg":"{\"password\":\"hun\\\"ter2\",\"port\":1}"}`, []string{"hun", "ter2"}, []string{`\"port\":1`}},
		{"escaped quote in JSON", `{"password":"hun\"ter2","port":1}`, []string{"hun", "ter2"}, []string{`"port":1`}},
		{"plain short name in JSON", `{"user":"a","pass":"hunter2"}`, []string{"hunter2"}, []string{`"user":"a"`}},
		{"webhook with escaped slashes", `{"url":"https:\/\/hooks.slack.com\/services\/T000\/B000\/XXXX","n":1}`, []string{"T000", "XXXX"}, []string{`"n":1`}},
		{"Teams webhook", "post https://contoso.webhook.office.com/webhookb2/0a1b@2c3d/IncomingWebhook/4e5f failed", []string{"0a1b", "4e5f"}, []string{"contoso", "failed"}},
		{"Teams workflow", "post https://prod-1.logic.azure.com/workflows/1/run?api-version=1&sig=AbC_123 failed", []string{"AbC_123"}, []string{"logic.azure.com", "failed"}},
		{"Telegram bot", "get https://api.telegram.org/bot123456789:AAabcdefghijklmnopqrstuvwxyz0123456/getMe failed", []string{"AAabcdef"}, []string{"api.telegram.org/bot", "/getMe failed"}},
		{"XML cut off after the value", "<Port>1</Port><password>hunter2", []string{"hunter2"}, []string{"<Port>1</Port>"}},
		{"short name in JSON inside JSON", `{"msg":"{\"pwd\":\"hunter2\",\"port\":1}"}`, []string{"hunter2"}, []string{`\"port\":1`}},
		{"Teams workflow in JSON", `{"url":"https://prod-1.logic.azure.com/run?api-version=1\u0026sig=AbC_123"}`, []string{"AbC_123"}, []string{"logic.azure.com"}},
		{"Teams workflow in HTML", "https://prod-1.logic.azure.com/run?api-version=1&amp;sig=AbC_123 failed", []string{"AbC_123"}, []string{"failed"}},
		{"URL password without a user", "dial redis://:hunter2@10.0.0.5:6379 failed", []string{"hunter2"}, []string{"10.0.0.5:6379 failed"}},
		{"placeholders in help text", "use <password> here to log in", nil, []string{"here to log in"}},
		{"ordinary words", "bypass: yes compass: north PWD=/srv/app <Compass>north</Compass> \"pass\": 12", nil, []string{"bypass: yes", "PWD=/srv/app", "north</Compass>", `"pass": 12`}},
		{"an address without a password", `["tcp://:8080","me@example.com"]`, nil, []string{"tcp://:8080", "me@example.com"}},
		{"nothing secret", `[vaultwarden::db][ERROR] invalid DATABASE_URL "10.0.0.5:5432/vault": relative URL without a base`, nil, []string{"invalid DATABASE_URL", "relative URL without a base"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, count := Text(tc.in)
			for _, secret := range tc.secrets {
				if strings.Contains(out, secret) {
					t.Fatalf("%q survived: %q", secret, out)
				}
			}
			for _, keep := range tc.keeps {
				if !strings.Contains(out, keep) {
					t.Fatalf("%q was lost: %q", keep, out)
				}
			}
			if (count > 0) != (len(tc.secrets) > 0) {
				t.Fatalf("redaction count = %d for %d secrets: %q", count, len(tc.secrets), out)
			}
			// A key and value use Placeholder; a provider key and a PEM block
			// say what they were.
			if len(tc.secrets) > 0 && !strings.Contains(out, "[REDACTED") {
				t.Fatalf("no placeholder in %q", out)
			}
		})
	}
	if out, count := Text(""); out != "" || count != 0 {
		t.Fatalf("empty input gave %q, %d", out, count)
	}
}
