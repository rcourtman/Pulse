package dockeragent

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// newTestRegistry serves handler over TLS and returns a checker that trusts it,
// plus the registry's host and port for image references.
func newTestRegistry(t *testing.T, handler http.HandlerFunc) (*RegistryChecker, string) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	checker := NewRegistryChecker(zerolog.Nop())
	checker.httpClient = server.Client()
	return checker, strings.TrimPrefix(server.URL, "https://")
}

// An ETag that is not a digest says nothing about the image, so a registry or
// proxy that sends one without Docker-Content-Digest must not cause an update.
func TestCheckImageUpdateIgnoresETagThatIsNotADigest(t *testing.T) {
	t.Parallel()
	const manifest = `{"schemaVersion":2,"config":{"digest":"sha256:config"}}`
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))

	for _, etag := range []string{`"5f3c1a2b-1d4"`, `W/"9b2cf535f27731c974343645a3985328"`, `W/"` + digest + `"`, `"` + digest + `"`} {
		checker, host := newTestRegistry(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Etag", etag)
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(manifest))
			}
		})
		for local, wantUpdate := range map[string]bool{digest: false, "sha256:older": true} {
			checker.ForceCheck()
			got := checker.CheckImageUpdate(t.Context(), host+"/app:1", local, "amd64", "linux", "")
			if got.Error != "" || got.UpdateAvailable != wantUpdate || got.LatestDigest != digest {
				t.Errorf("etag %s, local %s: got %+v, want update %v to %s", etag, local, got, wantUpdate, digest)
			}
		}
	}
}
