package configapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// startWhileNodeEditHeld runs request while the test owns the write turn for
// the configuration and returns once the request waits for it. finish lets the
// request go and returns its response.
func startWhileNodeEditHeld(t *testing.T, h *ConfigHandlers, request func(http.ResponseWriter)) (finish func() *httptest.ResponseRecorder) {
	t.Helper()
	directory := h.defaultPersistence.DataDir()
	release, err := h.acquireNodeEdit(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		request(rec)
	}()
	deadline := time.After(10 * time.Second)
	for {
		h.nodeEditMu.Lock()
		waiting := h.nodeEdits[directory].refs == 2
		h.nodeEditMu.Unlock()
		if waiting {
			break
		}
		select {
		case <-done:
			release()
			t.Fatalf("request finished without waiting for the edit in progress: %d %s", rec.Code, rec.Body)
		case <-deadline:
			release()
			t.Fatal("request did not reach the edit in progress")
		case <-time.After(time.Millisecond):
		}
	}
	return func() *httptest.ResponseRecorder {
		release()
		<-done
		return rec
	}
}

func savedNodes(t *testing.T, h *ConfigHandlers) *config.NodesConfig {
	t.Helper()
	saved, err := h.defaultPersistence.LoadNodesConfig()
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// An edit saves the whole list it holds in memory, so an import has to wait for
// it, and edits have to wait for the import to be live.
func TestImportWaitsForAConnectionEdit(t *testing.T) {
	h, reloads := replayTestHandler(t)
	body := replayTestBody(t, replayTestRequest(t, "restored"))
	finish := startWhileNodeEditHeld(t, h, func(w http.ResponseWriter) {
		h.HandleImportConfig(w, httptest.NewRequest(http.MethodPost, "/api/config/import", bytes.NewReader(body)))
	})
	edited := []config.PVEInstance{{Name: "edited", Host: "https://edited.invalid:8006"}}
	if err := h.defaultPersistence.SaveNodesConfig(edited, nil, nil); err != nil {
		t.Fatal(err)
	}
	if rec := finish(); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	if got := savedNodes(t, h).PVEInstances; len(got) != 1 || got[0].Name != "restored" || reloads.Load() != 1 {
		t.Fatalf("saved connections = %+v after %d reloads, want the imported one", got, reloads.Load())
	}
}
