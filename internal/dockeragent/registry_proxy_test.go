package dockeragent

import (
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/rs/zerolog"
)

func TestRegistryCheckerUsesEnvironmentProxy(t *testing.T) {
	// net/http caches the proxy environment. Start a fresh process so other
	// transport tests cannot influence this check or inherit its settings.
	const childEnv = "PULSE_TEST_REGISTRY_PROXY"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRegistryCheckerUsesEnvironmentProxy$")
		cmd.Env = append(os.Environ(),
			childEnv+"=1",
			"HTTP_PROXY=http://http-proxy.example:8080",
			"HTTPS_PROXY=http://https-proxy.example:8080",
			"NO_PROXY=internal-registry.example",
		)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("proxy subprocess failed: %v\n%s", err, output)
		}
		return
	}

	transport := NewRegistryChecker(zerolog.Nop()).httpClient.Transport.(*http.Transport)
	if transport.Proxy == nil {
		t.Fatal("registry transport has no proxy function")
	}
	tests := []struct{ target, want string }{
		{"http://registry.example/v2/", "http://http-proxy.example:8080"},
		{"https://registry.example/v2/", "http://https-proxy.example:8080"},
		{"https://internal-registry.example/v2/", ""},
	}
	for _, tt := range tests {
		req, err := http.NewRequest(http.MethodGet, tt.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		proxy, err := transport.Proxy(req)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if proxy != nil {
			got = proxy.String()
		}
		if got != tt.want {
			t.Errorf("proxy for %s = %q, want %q", tt.target, got, tt.want)
		}
	}
}
