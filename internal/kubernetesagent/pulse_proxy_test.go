package kubernetesagent

import (
	"net/http"
	"os"
	"os/exec"
	"testing"
)

func TestReportsOverPlainHTTPSkipTheProxy(t *testing.T) {
	// net/http reads the proxy environment once per process.
	const childEnv = "PULSE_TEST_KUBERNETES_PROXY"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestReportsOverPlainHTTPSkipTheProxy$")
		cmd.Env = append(os.Environ(), childEnv+"=1", "NO_PROXY=", "no_proxy=",
			"HTTP_PROXY=http://proxy.example:8080", "HTTPS_PROXY=http://proxy.example:8080")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, output)
		}
		return
	}
	client, err := newKubernetesHTTPClient(TargetConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for target, proxied := range map[string]bool{"http://192.168.1.5:7655/": false, "https://pulse.example/": true} {
		req, err := http.NewRequest(http.MethodPost, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		proxy, err := client.Transport.(*http.Transport).Proxy(req)
		if err != nil || (proxy != nil) != proxied {
			t.Errorf("proxy for %s = %v, %v, want one: %v", target, proxy, err, proxied)
		}
	}
}
