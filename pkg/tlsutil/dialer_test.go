package tlsutil

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A caller's dial function decides which addresses may be reached, so nothing
// may connect around it: neither the client, the certificate capture nor a
// web proxy that would contact the destination on Pulse's behalf.
func TestDialerDecidesEveryConnection(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	var dialed []string
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		dialed = append(dialed, address)
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	const host = "https://pve.example.test:8006"
	want, err := FetchFingerprint(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := FetchFingerprintWithDialer(context.Background(), host, dial)
	if err != nil || fingerprint != want {
		t.Fatalf("fingerprint = %q, %v; want %q", fingerprint, err, want)
	}

	client := CreateHTTPClientWithDialer(false, fingerprint, time.Second, dial)
	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil {
		t.Fatal("a client with its own dial function still uses the environment's web proxy")
	}
	response, err := client.Get(host)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if len(dialed) != 2 || dialed[0] != "pve.example.test:8006" || dialed[1] != dialed[0] {
		t.Fatalf("dialed = %q, want the named address twice", dialed)
	}

	refused := errors.New("refused by policy")
	refuse := func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	if _, err := FetchFingerprintWithDialer(context.Background(), server.URL, refuse); !errors.Is(err, refused) {
		t.Fatalf("capture error = %v, want the policy refusal", err)
	}
	if _, err := FetchVerifiedFingerprintWithDialer(context.Background(), server.URL, refuse); !errors.Is(err, refused) {
		t.Fatalf("verified capture error = %v, want the policy refusal", err)
	}
	if _, err := CreateHTTPClientWithDialer(false, "", time.Second, refuse).Get(server.URL); !errors.Is(err, refused) {
		t.Fatalf("request error = %v, want the policy refusal", err)
	}
}

func TestClientWithoutDialerKeepsWebProxy(t *testing.T) {
	transport := CreateHTTPClientWithTimeout(true, "", time.Second).Transport.(*http.Transport)
	if transport.Proxy == nil {
		t.Fatal("an ordinary client no longer honors the environment's web proxy")
	}
}
