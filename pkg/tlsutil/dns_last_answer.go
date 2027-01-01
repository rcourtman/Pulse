package tlsutil

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/rs/dnscache"
)

// lastAnswerMaxIdle is how long an address is remembered after the cache last
// asked for it. Hosts in use are asked for again at every cache refresh.
const lastAnswerMaxIdle = 24 * time.Hour

// lastAnswerResolver repeats a host's last address while DNS cannot answer. The
// cache keeps a failed refresh until the next one, so a second without DNS would
// otherwise cut off every server configured by name for minutes. An answer that
// the name does not exist is believed.
type lastAnswerResolver struct {
	dnscache.DNSResolver

	mu   sync.Mutex
	last map[string]lastAnswer
}

type lastAnswer struct {
	addrs []string
	asked time.Time
}

func newLastAnswerResolver(resolver dnscache.DNSResolver) *lastAnswerResolver {
	return &lastAnswerResolver{DNSResolver: resolver, last: make(map[string]lastAnswer)}
}

func (r *lastAnswerResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	addrs, err := r.DNSResolver.LookupHost(ctx, host)

	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for known, answer := range r.last {
		if now.Sub(answer.asked) > lastAnswerMaxIdle {
			delete(r.last, known)
		}
	}
	if err == nil && len(addrs) > 0 {
		r.last[host] = lastAnswer{addrs: addrs, asked: now}
		return addrs, nil
	}
	var dnsErr *net.DNSError
	if err == nil || errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		delete(r.last, host)
		return addrs, err
	}
	if answer, ok := r.last[host]; ok {
		r.last[host] = lastAnswer{addrs: answer.addrs, asked: now}
		return answer.addrs, nil
	}
	return addrs, err
}

// systemResolver looks names up as the cache does by default.
type systemResolver struct{}

func (systemResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = ip.String()
	}
	return addrs, nil
}

func (systemResolver) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	return net.DefaultResolver.LookupAddr(ctx, addr)
}
