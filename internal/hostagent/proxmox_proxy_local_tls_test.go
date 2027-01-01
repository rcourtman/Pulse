package hostagent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func testCertificateDER(t *testing.T) []byte {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// A custom or ACME certificate is served from pveproxy-ssl.pem while the
// cluster's own pve-ssl.pem stays in place.
func TestLocalProxmoxFingerprintFollowsTheServedCertificate(t *testing.T) {
	dir := t.TempDir()
	custom, cluster := filepath.Join(dir, "pveproxy-ssl.pem"), filepath.Join(dir, "pve-ssl.pem")
	write := func(path string) string {
		der := testCertificateDER(t)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(der)
		return hex.EncodeToString(sum[:])
	}
	clusterFP := write(cluster)
	if got := firstCertificateFingerprint(custom, cluster); got != clusterFP {
		t.Fatalf("without a custom certificate = %q, want the cluster certificate %q", got, clusterFP)
	}
	customFP := write(custom)
	if got := firstCertificateFingerprint(custom, cluster); got != customFP {
		t.Fatalf("with a custom certificate = %q, want %q", got, customFP)
	}
	if paths := localProxmoxCertificatePaths(agentexec.ProxmoxProxyTargetPVE); len(paths) != 2 ||
		paths[0] != "/etc/pve/local/pveproxy-ssl.pem" || paths[1] != "/etc/pve/local/pve-ssl.pem" {
		t.Fatalf("PVE certificate paths = %v", paths)
	}
}

func TestLocalProxmoxProxyClosesItsConnections(t *testing.T) {
	var mu sync.Mutex
	open := map[net.Conn]bool{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		if state == http.StateClosed {
			delete(open, conn)
		} else {
			open[conn] = true
		}
	}
	server.StartTLS()
	defer server.Close()

	stateDir := t.TempDir()
	if err := SaveLocalProxmoxProxyCredential(stateDir, "pve", "pulse-monitor@pve!test", "secret"); err != nil {
		t.Fatal(err)
	}
	client := &CommandClient{
		logger: zerolog.Nop(), stateDir: stateDir,
		proxmoxProxyBaseURLOverrides: map[string]string{"pve": server.URL},
	}
	for range 5 {
		result := client.executeLocalProxmoxProxy(context.Background(), agentexec.ProxmoxAPIProxyPayload{
			RequestID: "req", Target: "pve", Path: "/api2/json/nodes", TimeoutSeconds: 5,
		})
		if result.Error != "" {
			t.Fatalf("proxy request: %s", result.Error)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		left := len(open)
		mu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still open after their requests finished", left)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
