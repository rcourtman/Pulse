package configapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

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

const (
	registrationDNSWorkers = 32
	// An agent gives up on its request after 15 seconds.
	registrationDNSLimit = 10 * time.Second
)

// registrationLookups shares lookups between requests that overlap, so agents
// starting together do not each wait for the same dead names. A request uses
// an answer, or a failure, only when that lookup finished after the request
// began: nothing is older than what it would have looked up itself, and DNS
// that recovers is seen by the next request.
type registrationLookups struct {
	mu       sync.Mutex
	latest   uint64              // the newest request
	requests map[uint64][]string // open requests, with the addresses they may save
	running  map[string]*registrationLookupCall
	answers  map[string]registrationAnswer
}

type registrationLookupCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiting int
	address string
}

type registrationAnswer struct {
	address string
	latest  uint64 // the newest request when the lookup finished
}

// begin admits a request. Its number is passed to address, then to end.
// saving lists the addresses it may add to the configuration.
func (l *registrationLookups) begin(saving []string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.requests == nil {
		l.requests = make(map[uint64][]string)
		l.running = make(map[string]*registrationLookupCall)
		l.answers = make(map[string]registrationAnswer)
	}
	l.latest++
	// An agent offers a few addresses. A longer list must not slow the others.
	l.requests[l.latest] = saving[:min(8, len(saving))]
	return l.latest
}

// savingSoon returns the addresses that open requests may save. Looking them
// up early spares the others another round of lookups after each save.
func (l *registrationLookups) savingSoon() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var hosts []string
	for _, saving := range l.requests {
		hosts = append(hosts, saving...)
	}
	return hosts
}

// end drops the answers that no remaining request may use.
func (l *registrationLookups) end(request uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.requests, request)
	oldest := l.latest + 1
	for other := range l.requests {
		oldest = min(oldest, other)
	}
	for name, answer := range l.answers {
		if answer.latest < oldest {
			delete(l.answers, name)
		}
	}
}

// address returns the first address of name, or "" when the lookup failed. It
// reports false when ctx ended first, which says nothing about the name.
func (l *registrationLookups) address(ctx context.Context, request uint64, name string, lookup func(context.Context, string) ([]string, error)) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	l.mu.Lock()
	if answer, ok := l.answers[name]; ok && answer.latest >= request {
		l.mu.Unlock()
		return answer.address, true
	}
	call := l.running[name]
	if call == nil {
		// One request leaving must not fail the lookup for the others.
		ctx := context.WithoutCancel(ctx)
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		call = &registrationLookupCall{done: make(chan struct{}), cancel: cancel}
		l.running[name] = call
		go func() {
			ips, err := lookup(child, name)
			cancel()
			l.mu.Lock()
			defer l.mu.Unlock()
			if err == nil && len(ips) > 0 {
				call.address = ips[0]
			}
			// An abandoned lookup was cut short, so its result means nothing.
			if l.running[name] == call {
				delete(l.running, name)
				l.answers[name] = registrationAnswer{address: call.address, latest: l.latest}
			}
			close(call.done)
		}()
	}
	call.waiting++
	l.mu.Unlock()

	select {
	case <-call.done:
		return call.address, true
	case <-ctx.Done():
		l.mu.Lock()
		if call.waiting--; call.waiting == 0 && l.running[name] == call {
			call.cancel()
			delete(l.running, name)
		}
		l.mu.Unlock()
		return "", false
	}
}

// Each request uses one answer (including misses) per hostname. Never reuse
// an answer from an earlier registration or resolve under the gate.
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

var errRegistrationDNSLimit = errors.New("configured Proxmox addresses did not resolve in time")

// lockRegistration resolves the names a registration compares, then takes the
// gate. alongside, when set, runs during that wait and has finished before the
// gate is taken. Running out of time is an error, not a miss: an untried name
// could be the connection this registration belongs to.
func (h *ConfigHandlers) lockRegistration(ctx context.Context, req *AutoRegisterRequest, candidates []string, alongside func(context.Context)) (registrationDNS, error) {
	alongsideCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	if alongside != nil {
		wg.Go(func() { alongside(alongsideCtx) })
	}
	defer wg.Wait()
	defer stop()
	d := make(registrationDNS)
	lookup := h.registrationLookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupHost
	}
	var saving []string
	if !req.CheckRegistration {
		saving = candidates
	}
	request := h.registrationLookups.begin(saving)
	defer h.registrationLookups.end(request)
	left := registrationDNSLimit
	for ctx.Err() == nil {
		hosts := h.registrationHosts(ctx, req)
		if len(hosts) > 0 {
			targets := slices.Concat(hosts, candidates)
			start := time.Now()
			dnsCtx, cancel := context.WithTimeout(ctx, left)
			d.resolve(dnsCtx, append(targets, h.registrationLookups.savingSoon()...), func(ctx context.Context, name string) (string, bool) {
				return h.registrationLookups.address(ctx, request, name, lookup)
			})
			cancel()
			left -= time.Since(start)
			if ctx.Err() == nil && !d.covers(targets) {
				return nil, errRegistrationDNSLimit
			}
		}
		wg.Wait()
		if !h.autoRegisterMutex.acquire(ctx) {
			break
		}
		// A concurrent registration may have introduced new hostnames.
		latest := h.registrationHosts(ctx, req)
		if (len(latest) == 0 || (d.covers(latest) && d.covers(candidates))) && ctx.Err() == nil {
			return d, nil
		}
		h.autoRegisterMutex.Unlock()
	}
	return nil, ctx.Err()
}

func refuseUnresolvedRegistration(w http.ResponseWriter, req *AutoRegisterRequest, err error) {
	if !errors.Is(err, errRegistrationDNSLimit) {
		return // The caller has gone.
	}
	log.Warn().
		Str("type", req.Type).
		Str("serverName", req.ServerName).
		Msg("Auto-register could not finish: the addresses of configured Proxmox connections did not resolve in time")
	http.Error(w, "Pulse could not resolve its configured Proxmox addresses in time; try again", http.StatusServiceUnavailable)
}

// resolve records an answer for each name whose lookup finished before ctx
// ended, and leaves the others out.
func (d registrationDNS) resolve(ctx context.Context, hosts []string, lookup func(context.Context, string) (string, bool)) {
	var names []string
	seen := make(map[string]struct{})
	for _, host := range hosts {
		name := registrationHostname(host)
		_, known := d[name]
		_, queued := seen[name]
		if !known && !queued && name != "" && net.ParseIP(name) == nil {
			names = append(names, name)
			seen[name] = struct{}{}
		}
	}
	// Bound parallelism even when callers supply a long alternate list.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var next atomic.Int64
	for range min(registrationDNSWorkers, len(names)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(names); i = int(next.Add(1)) - 1 {
				address, ok := lookup(ctx, names[i])
				if !ok {
					return
				}
				mu.Lock()
				d[names[i]] = address
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}

// Non-registration callers (notably teardown) retain ordinary live resolution.
func (d registrationDNS) matches(a, b string) bool {
	if d == nil {
		return hostsShareResolvedIdentity(a, b)
	}
	return sameResolvedIP(d.address(a), d.address(b))
}
