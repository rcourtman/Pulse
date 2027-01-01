package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A Test has to show what a real alert will do, including who it notifies.
func TestSendTestWebhookIncludesMention(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		service  string
		template string
		mention  string
		field    string
		want     string
	}{
		{name: "discord", service: "discord", mention: "@everyone", field: "content", want: "@everyone"},
		{name: "slack", service: "slack", mention: "@channel", field: "text", want: "<!channel> "},
		{name: "teams", service: "teams", mention: "@General", field: "text", want: "@General"},
		{name: "mattermost", service: "mattermost", mention: "@channel", field: "text", want: "@channel\n\n"},
		{
			name: "custom template", service: "generic", mention: "@ops", field: "to", want: "@ops",
			template: `{"to": "{{.Mention | jsonString}}", "text": "{{.Message | jsonString}}"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody []byte
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotBody, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			manager := NewNotificationManager("")
			defer manager.Stop()
			manager.webhookClient = server.Client()
			if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
				t.Fatalf("allowlist: %v", err)
			}

			if err := manager.SendTestWebhook(WebhookConfig{
				Name:     tc.name,
				URL:      server.URL + "/hook",
				Enabled:  true,
				Service:  tc.service,
				Template: tc.template,
				Mention:  tc.mention,
			}); err != nil {
				t.Fatalf("SendTestWebhook: %v", err)
			}

			var payload map[string]any
			if err := json.Unmarshal(gotBody, &payload); err != nil {
				t.Fatalf("unmarshal payload: %v (body=%s)", err, gotBody)
			}
			if got, _ := payload[tc.field].(string); !strings.HasPrefix(got, tc.want) {
				t.Fatalf("%s = %q, want it to start with %q", tc.field, got, tc.want)
			}
		})
	}
}
