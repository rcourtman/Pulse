package discovery

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/discovery/envdetect"
)

// A manual scan is cancelled when its page is closed. Workers finish the
// address they are on, and a machine running both Proxmox VE and Backup Server
// gives two results for that one address, which nobody reads any more.
func TestCancelledScanDoesNotLeaveWorkersBehind(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scanReturned := make(chan struct{})

	// The first connection cancels the scan and is answered only after the
	// scan has returned, so both results arrive without a reader.
	onHandshake := func() {
		cancel()
		<-scanReturned
	}
	originalPorts := proxmoxProbePorts
	proxmoxProbePorts = [...]int{
		startNamedTLSServer(t, "Proxmox Virtual Environment", onHandshake),
		startNamedTLSServer(t, "Proxmox Backup Server", onHandshake),
	}
	t.Cleanup(func() { proxmoxProbePorts = originalPorts })

	scanner := NewScannerWithProfile(&envdetect.EnvironmentProfile{
		Policy: envdetect.ScanPolicy{MaxConcurrent: 1, DialTimeout: 5 * time.Second, HTTPTimeout: 5 * time.Second},
	})
	processed := 0
	err := scanner.runPhaseWithProgress(ctx, "test", 1, 1, []string{"127.0.0.1"}, nil, nil, &processed, 1, &DiscoveryResult{})
	close(scanReturned)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan error = %v, want context canceled", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		stacks := make([]byte, 1<<20)
		stacks = stacks[:runtime.Stack(stacks, true)]
		if !strings.Contains(string(stacks), "scanWorkerWithProgress") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a scan worker is still running after the cancelled scan returned")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startNamedTLSServer(t *testing.T, organization string, onHandshake func()) int {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{Organization: []string{organization}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}

	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		onHandshake()
		return &tls.Config{Certificates: []tls.Certificate{*certificate}}, nil
	}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().(*net.TCPAddr).Port
}
