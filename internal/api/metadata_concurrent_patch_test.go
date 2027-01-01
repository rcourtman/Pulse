package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestConcurrentMetadataPatchesKeepEachOthersFields(t *testing.T) {
	persistence := config.NewMultiTenantPersistence(t.TempDir())
	guests := NewGuestMetadataHandler(persistence)
	docker := NewDockerMetadataHandler(persistence)
	hosts := NewHostMetadataHandler(persistence)

	for _, test := range []struct {
		name, path string
		update     http.HandlerFunc
		get        http.HandlerFunc
	}{
		{"guest", "/api/guests/metadata/", guests.HandleUpdateMetadata, guests.HandleGetMetadata},
		{"container", "/api/docker/metadata/", docker.HandleUpdateMetadata, docker.HandleGetMetadata},
		{"container host", dockerRuntimeMetadataPathPrefix, docker.HandleUpdateRuntimeMetadata, docker.HandleGetRuntimeMetadata},
		{"agent", "/api/agents/metadata/", hosts.HandleUpdateMetadata, hosts.HandleGetMetadata},
	} {
		t.Run(test.name, func(t *testing.T) {
			for i := range 25 {
				path := fmt.Sprintf("%sitem-%d", test.path, i)
				runTogether(
					func() { serveJSON(t, test.update, http.MethodPut, path, `{"customUrl":"https://app.local"}`) },
					func() { serveJSON(t, test.update, http.MethodPut, path, `{"notes":["behind the proxy"]}`) },
				)
				rec := httptest.NewRecorder()
				test.get(rec, newLoopbackRequest(http.MethodGet, path, nil))
				var saved struct {
					CustomURL string   `json:"customUrl"`
					Notes     []string `json:"notes"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
				require.Equal(t, "https://app.local", saved.CustomURL, rec.Body.String())
				require.Equal(t, []string{"behind the proxy"}, saved.Notes, rec.Body.String())
			}
		})
	}
}
