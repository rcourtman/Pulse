package dockeragent

import (
	"net/http"
	"testing"
	"time"
)

// Docker Hub counts manifest GETs, not HEADs, so a spent allowance shows up on
// the index GET. It must read and back off like any other rate limit.
func TestCheckImageUpdateReportsRateLimitOnIndexGet(t *testing.T) {
	t.Parallel()
	checker, host := newTestRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", "sha256:new")
	})
	got := checker.CheckImageUpdate(t.Context(), host+"/app:1", "sha256:old", "amd64", "linux", "")
	if got.Error != "rate limited" || got.UpdateAvailable {
		t.Fatalf("got %+v, want rate limited", got)
	}
	entry := checker.getCached(host + "/app:1|amd64/linux/")
	if entry == nil || time.Until(entry.expiresAt) <= errorCacheTTL {
		t.Fatalf("rate limit retried on the short error interval: %+v", entry)
	}
}

func TestCheckImageUpdateReportsRateLimitOnToken(t *testing.T) {
	t.Parallel()
	checker, _ := newTestRegistry(t, nil)
	checker.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return newStringResponse(http.StatusTooManyRequests, nil, ""), nil
	})}
	got := checker.CheckImageUpdate(t.Context(), "nginx:1", "sha256:old", "amd64", "linux", "")
	if got.Error != "auth: rate limited" {
		t.Fatalf("got %+v, want rate limited", got)
	}
	entry := checker.getCached("registry-1.docker.io/library/nginx:1|amd64/linux/")
	if entry == nil || time.Until(entry.expiresAt) <= errorCacheTTL {
		t.Fatalf("rate limit retried on the short error interval: %+v", entry)
	}
}

// A GET on Docker Hub spends one of the host's pulls. An image that already
// matches the tag needs only the free HEAD.
func TestCheckImageUpdateCurrentImageSpendsNoPull(t *testing.T) {
	t.Parallel()
	gets := 0
	checker, host := newTestRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", "sha256:index")
		if r.Method == http.MethodGet {
			gets++
			_, _ = w.Write([]byte(`{"manifests":[{"digest":"sha256:platform","platform":{"architecture":"amd64","os":"linux"}}]}`))
		}
	})
	got := checker.CheckImageUpdate(t.Context(), host+"/app:1", "sha256:index", "amd64", "linux", "")
	if got.Error != "" || got.UpdateAvailable || got.LatestDigest != "sha256:index" || gets != 0 {
		t.Fatalf("got %+v after %d GETs, want current after none", got, gets)
	}
	// An older image on the same tag still gets the full comparison.
	got = checker.CheckImageUpdate(t.Context(), host+"/app:1", "sha256:old", "amd64", "linux", "")
	if got.Error != "" || !got.UpdateAvailable || gets != 1 {
		t.Fatalf("got %+v after %d GETs, want an update after one", got, gets)
	}
}
