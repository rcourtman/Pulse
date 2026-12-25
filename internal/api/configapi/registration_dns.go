package configapi

import (
	"context"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Failing lookups each use their full two seconds, and an agent waits 15
// seconds in total. A name that was never looked up would count as a different
// machine, so the list is finished faster instead of being cut short.
const registrationLookupWorkers = 32

// Checks and completions both mutate install grants. Waiters must be able
// to leave without waiting for an unrelated completion's network probes.
type registrationGate struct {
	once sync.Once
	held chan struct{}
}

func (g *registrationGate) acquire(ctx context.Context) bool {
	g.once.Do(func() { g.held = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return false
	case g.held <- struct{}{}:
		if ctx.Err() != nil {
			g.Unlock()
			return false
		}
		return true
	}
}

func (g *registrationGate) Unlock() { <-g.held }

// Each request uses one answer (including misses) per hostname. Never
// share an inferred address across registrations or resolve under the gate.
type registrationDNS map[string]string

func registrationHostname(host string) string {
	u, err := url.Parse(strings.TrimSpace(host))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (d registrationDNS) address(host string) string {
	name := registrationHostname(host)
	if ip := net.ParseIP(name); ip != nil {
		return ip.String()
	}
	return d[name]
}

func registrationNames(kind string, pve []config.PVEInstance, pbs []config.PBSInstance) []string {
	var hosts []string
	if kind == "pbs" {
		for _, n := range pbs {
			hosts = append(hosts, n.Host)
		}
	} else {
		for _, n := range pve {
			hosts = append(hosts, n.Host)
			for _, ep := range n.ClusterEndpoints {
				for _, v := range []string{ep.Host, ep.GuestURL, ep.IPOverride, ep.IP} {
					hosts = append(hosts, v)
					if normalized, err := normalizeNodeHost(v, "pve"); err == nil {
						hosts = append(hosts, normalized)
					}
				}
			}
		}
	}
	return hosts
}

func (d registrationDNS) covers(hosts []string) bool {
	for _, host := range hosts {
		name := registrationHostname(host)
		if _, ok := d[name]; !ok && name != "" && net.ParseIP(name) == nil {
			return false
		}
	}
	return true
}

func (h *ConfigHandlers) registrationHosts(ctx context.Context, req *AutoRegisterRequest) []string {
	cfg := h.getConfig(ctx)
	if cfg == nil {
		return nil
	}
	config.Mu.RLock()
	pve := clonePVEInstancesForStaging(cfg.PVEInstances)
	pbs := append([]config.PBSInstance(nil), cfg.PBSInstances...)
	config.Mu.RUnlock()
	return registrationNames(req.Type, pve, pbs)
}

func (h *ConfigHandlers) lockRegistration(ctx context.Context, req *AutoRegisterRequest, candidates []string) registrationDNS {
	d := make(registrationDNS)
	lookup := h.registrationLookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupHost
	}
	for ctx.Err() == nil {
		hosts := h.registrationHosts(ctx, req)
		if len(hosts) > 0 {
			targets := append(hosts, candidates...)
			d.resolve(ctx, targets, lookup)
		}
		if !h.autoRegisterMutex.acquire(ctx) {
			return nil
		}
		// A concurrent registration may have introduced new hostnames.
		latest := h.registrationHosts(ctx, req)
		if (len(latest) == 0 || (d.covers(latest) && d.covers(candidates))) && ctx.Err() == nil {
			return d
		}
		h.autoRegisterMutex.Unlock()
	}
	return nil
}

func (d registrationDNS) resolve(ctx context.Context, hosts []string, lookup func(context.Context, string) ([]string, error)) {
	var names []string
	for _, host := range hosts {
		name := registrationHostname(host)
		if _, ok := d[name]; !ok && name != "" && net.ParseIP(name) == nil {
			names = append(names, name)
			d[name] = ""
		}
	}
	// Bound parallelism even when callers supply a long alternate list.
	var wg sync.WaitGroup
	answers := make([]string, len(names))
	workers := min(registrationLookupWorkers, len(names))
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(names) && ctx.Err() == nil; j += workers {
				child, cancel := context.WithTimeout(ctx, 2*time.Second)
				ips, err := lookup(child, names[j])
				cancel()
				if err == nil && len(ips) > 0 {
					answers[j] = ips[0]
				}
			}
		})
	}
	wg.Wait()
	for i, name := range names {
		d[name] = answers[i]
	}
}

// Non-registration callers (notably teardown) retain ordinary live resolution.
func (d registrationDNS) matches(a, b string) bool {
	if d == nil {
		return hostsShareResolvedIdentity(a, b)
	}
	return sameResolvedIP(d.address(a), d.address(b))
}
