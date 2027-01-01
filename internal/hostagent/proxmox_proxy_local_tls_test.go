package hostagent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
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
