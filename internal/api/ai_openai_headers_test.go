package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAISettingsOpenAIHeadersLifecycle(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
	const first, second = "first-secret", "second-secret"
	one := map[string]string{"x-token": first}
	both := map[string]string{"x-token": first, "cf-aig-gateway-id": second}

	for _, step := range []struct {
		name, payload string
		status        int
		stored        map[string]string
	}{
		{"needs a base URL", `{"openai_headers":[{"name":"x-token","value":"first-secret"}]}`, 400, nil},
		{"set", `{"openai_base_url":"https://one.example/v1","openai_headers":[{"name":"x-token","value":"first-secret"}]}`, 200, one},
		{"another setting keeps them", `{"request_timeout_seconds":120}`, 200, one},
		{"same server keeps them", `{"openai_base_url":"https://one.example/v2"}`, 200, one},
		{"keep one and add one", `{"openai_headers":[{"name":"X-Token"},{"name":"cf-aig-gateway-id","value":"second-secret"}]}`, 200,
			map[string]string{"X-Token": first, "cf-aig-gateway-id": second}},
		{"back to lower case", `{"openai_headers":[{"name":"x-token"},{"name":"cf-aig-gateway-id"}]}`, 200, both},
		{"no saved value to keep", `{"openai_headers":[{"name":"x-other"}]}`, 400, both},
		{"reserved", `{"openai_headers":[{"name":"Authorization","value":"first-secret"}]}`, 400, both},
		{"line break", `{"openai_headers":[{"name":"x-token","value":"first-secret\r\nx: y"}]}`, 400, both},
		{"duplicate", `{"openai_headers":[{"name":"x-token"},{"name":"x-token","value":"first-secret"}]}`, 400, both},
		{"other server", `{"openai_base_url":"https://two.example/v1"}`, 400, both},
		{"other scheme", `{"openai_base_url":"http://one.example/v1"}`, 400, both},
		{"other port", `{"openai_base_url":"https://one.example:8443/v1"}`, 400, both},
		{"other server, one value kept", `{"openai_base_url":"https://two.example/v1","openai_headers":[{"name":"x-token","value":"first-secret"},{"name":"cf-aig-gateway-id"}]}`, 400, both},
		{"other server, values entered", `{"openai_base_url":"https://two.example/v1","openai_headers":[{"name":"x-token","value":"first-secret"}]}`, 200, one},
		{"other server, removed", `{"openai_base_url":"https://three.example/v1","openai_headers":[]}`, 200, nil},
		{"set again", `{"openai_headers":[{"name":"x-token","value":"first-secret"}]}`, 200, one},
		{"clearing the URL drops them", `{"openai_base_url":""}`, 200, nil},
	} {
		t.Run(step.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewBufferString(step.payload)))
			require.Equal(t, step.status, rec.Code, rec.Body.String())
			read := httptest.NewRecorder()
			handler.HandleGetAISettings(read, newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil))
			for _, body := range []string{rec.Body.String(), read.Body.String()} {
				require.NotContains(t, body, first)
				require.NotContains(t, body, second)
			}
			stored, err := persistence.LoadAIConfig()
			require.NoError(t, err)
			require.Len(t, stored.OpenAIHeaders, len(step.stored))
			for name, value := range step.stored {
				require.Equal(t, value, stored.OpenAIHeaders[name])
				require.Contains(t, read.Body.String(), `{"name":"`+name+`","value_set":true}`)
			}
		})
	}
}

func TestOpenAIHeaderChangeRechecksPatrol(t *testing.T) {
	before := &config.AIConfig{Enabled: true, PatrolModel: "openai:router", OpenAIBaseURL: "https://gateway.example/v1"}
	after := *before
	require.False(t, aiSettingsUpdateRequiresPatrolPreflight(before, &after))
	after.OpenAIHeaders = map[string]string{"cf-aig-gateway-id": "pulse"}
	require.True(t, aiSettingsUpdateRequiresPatrolPreflight(before, &after))
}
