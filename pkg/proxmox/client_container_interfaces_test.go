package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_GetContainerInterfaces_NonOKStatus(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/nodes/node1/lxc/101/interfaces" {
			w.WriteHeader(http.StatusNoContent)
			w.Write([]byte("no content"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{
		Host:       server.URL,
		TokenName:  "user@pve!token",
		TokenValue: "secret",
		VerifySSL:  false,
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	_, err = client.GetContainerInterfaces(context.Background(), "node1", 101)
	if err == nil {
		t.Fatal("expected error for non-200 status")
	}
	if !strings.Contains(err.Error(), "failed to get container interfaces") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_GetContainerInterfaces_Success(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api2/json/nodes/node1/lxc/101/interfaces" {
			fmt.Fprint(w, `{"data":[{"name":"eth0","ip-addresses":[{"ip-address":"10.0.0.2","ip-address-type":"ipv4"}]}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{
		Host:       server.URL,
		TokenName:  "user@pve!token",
		TokenValue: "secret",
		VerifySSL:  false,
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	ifaces, err := client.GetContainerInterfaces(context.Background(), "node1", 101)
	if err != nil {
		t.Fatalf("GetContainerInterfaces failed: %v", err)
	}
	if len(ifaces) != 1 || ifaces[0].Name != "eth0" {
		t.Fatalf("unexpected interfaces: %+v", ifaces)
	}
	if len(ifaces[0].IPAddresses) != 1 || ifaces[0].IPAddresses[0].Address != "10.0.0.2" {
		t.Fatalf("unexpected ip addresses: %+v", ifaces[0].IPAddresses)
	}
}

// Proxmox reports the prefix length as a number (pve-container
// PVE::LXC::get_interfaces). The reply must still yield the addresses.
func TestClient_GetContainerInterfaces_NumericPrefix(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"name":"eth0","hwaddr":"bc:24:11:00:00:01","hardware-address":"bc:24:11:00:00:01","inet":"192.0.2.10/24","inet6":"2001:db8::10/64","ip-addresses":[{"ip-address-type":"inet","ip-address":"192.0.2.10","prefix":24},{"ip-address-type":"inet6","ip-address":"2001:db8::10","prefix":64}]}]}`)
	}))
	defer server.Close()

	client := &Client{baseURL: server.URL, httpClient: server.Client()}
	ifaces, err := client.GetContainerInterfaces(context.Background(), "node1", 101)
	if err != nil {
		t.Fatalf("GetContainerInterfaces failed: %v", err)
	}
	if len(ifaces) != 1 || len(ifaces[0].IPAddresses) != 2 ||
		ifaces[0].IPAddresses[0].Address != "192.0.2.10" || ifaces[0].IPAddresses[1].Address != "2001:db8::10" {
		t.Fatalf("unexpected interfaces: %+v", ifaces)
	}
}

// pve-container 5.0.6 to 5.2.5 returned only name, hwaddr, inet and inet6; the
// ip-addresses list came with 5.2.6. The last interface has no address at all.
func TestClient_GetContainerInterfaces_WithoutAddressList(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"name":"eth0","hwaddr":"bc:24:11:00:00:01","inet":"192.0.2.10/24","inet6":"2001:db8::10/64"},{"name":"eth1","hwaddr":"bc:24:11:00:00:02","inet6":"2001:db8:1::10/64"},{"name":"docker0","hwaddr":"bc:24:11:00:00:03"}]}`)
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "user@pve!token", TokenValue: "secret"})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ifaces, err := client.GetContainerInterfaces(context.Background(), "node1", 101)
	if err != nil || len(ifaces) != 3 {
		t.Fatalf("interfaces = %+v, err = %v", ifaces, err)
	}
	want := []string{
		"[{192.0.2.10/24 inet} {2001:db8::10/64 inet6}]",
		"[{2001:db8:1::10/64 inet6}]",
		"[]",
	}
	for i, iface := range ifaces {
		if got := fmt.Sprint(iface.IPAddresses); got != want[i] {
			t.Errorf("%s addresses = %s, want %s", iface.Name, got, want[i])
		}
	}
}
