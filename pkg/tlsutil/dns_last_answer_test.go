package tlsutil

import (
	"context"
	"net"
	"slices"
	"testing"

	"github.com/rs/dnscache"
)

type scriptedResolver struct {
	dnscache.DNSResolver
	addrs []string
	err   error
}

func (r *scriptedResolver) LookupHost(context.Context, string) ([]string, error) {
	return r.addrs, r.err
}

// The cache repeats a failed refresh until the next one, minutes later.
func TestDNSCacheKeepsLastAddressWhileDNSIsDown(t *testing.T) {
	t.Parallel()
	dns := &scriptedResolver{addrs: []string{"192.0.2.10"}}
	cache := &dnscache.Resolver{Resolver: newLastAnswerResolver(dns)}
	lookup := func() ([]string, error) { return cache.LookupHost(context.Background(), "pve.example") }
	if addrs, err := lookup(); err != nil || !slices.Equal(addrs, []string{"192.0.2.10"}) {
		t.Fatalf("first lookup = %v, %v", addrs, err)
	}

	dns.addrs, dns.err = nil, &net.DNSError{Err: "server misbehaving", Name: "pve.example", IsTemporary: true}
	for range 2 {
		cache.Refresh(true)
		if addrs, err := lookup(); err != nil || !slices.Equal(addrs, []string{"192.0.2.10"}) {
			t.Fatalf("DNS down: lookup = %v, %v, want the last address", addrs, err)
		}
	}
	if _, err := cache.LookupHost(context.Background(), "new.example"); err == nil {
		t.Fatal("DNS down: a host never resolved before has an address")
	}

	dns.addrs, dns.err = []string{"192.0.2.20"}, nil
	cache.Refresh(true)
	if addrs, err := lookup(); err != nil || !slices.Equal(addrs, []string{"192.0.2.20"}) {
		t.Fatalf("DNS back: lookup = %v, %v, want the new address", addrs, err)
	}

	dns.addrs, dns.err = nil, &net.DNSError{Err: "no such host", Name: "pve.example", IsNotFound: true}
	cache.Refresh(true)
	if addrs, err := lookup(); err == nil {
		t.Fatalf("name removed: lookup = %v, want an error", addrs)
	}
}
