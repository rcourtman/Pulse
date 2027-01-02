package remoteconfig

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// Go reads the proxy environment once per process, so this checks in a child.
func TestPlaintextConfigRequestsSkipTheAmbientProxy(t *testing.T) {
	const childEnv = "PULSE_TEST_REMOTE_CONFIG_PROXY_CHILD"
	if os.Getenv(childEnv) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPlaintextConfigRequestsSkipTheAmbientProxy$")
		for _, entry := range os.Environ() {
			if name, _, _ := strings.Cut(entry, "="); !strings.HasSuffix(strings.ToUpper(name), "_PROXY") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		cmd.Env = append(cmd.Env, childEnv+"=1", "HTTP_PROXY=http://proxy.invalid:3128", "HTTPS_PROXY=http://proxy.invalid:3128")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v\n%s", err, out)
		}
		return
	}
	client := New(Config{PulseURL: "http://192.168.1.5:7655", APIToken: "token", AgentID: "agent", Logger: zerolog.Nop()})
	transport := client.httpClient.Transport.(*http.Transport)
	for target, wantProxy := range map[string]bool{"http://192.168.1.5:7655": false, "https://pulse.example.com": true} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		proxy, err := transport.Proxy(req)
		if err != nil || (proxy != nil) != wantProxy {
			t.Errorf("%s: proxy = %v, err = %v, want proxy %v", target, proxy, err, wantProxy)
		}
	}
}
