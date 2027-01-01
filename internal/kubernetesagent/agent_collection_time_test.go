package kubernetesagent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// With client-go's own limit of 5 requests a second, this takes over 10
// seconds, and 40 namespaces take longer than a report may.
func TestCollectReportWithManyNamespacesIsNotThrottled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writePodFixtureResponse(t, w, `{"items":[]}`)
	}))
	t.Cleanup(server.Close)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(kubeconfig, []byte(`{"apiVersion":"v1","kind":"Config","current-context":"c",
		"clusters":[{"name":"c","cluster":{"server":"`+server.URL+`"}}],
		"contexts":[{"name":"c","context":{"cluster":"c","user":"u"}}],"users":[{"name":"u","user":{}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var namespaces []string
	for i := range 10 {
		namespaces = append(namespaces, fmt.Sprintf("team-%d", i))
	}
	logger := zerolog.Nop()
	agent, err := New(Config{APIToken: "token", KubeconfigPath: kubeconfig, IncludeNamespaces: namespaces, Logger: &logger})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := agent.collectReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("collection took %v", took)
	}
}
