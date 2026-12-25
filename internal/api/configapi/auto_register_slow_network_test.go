package configapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// How long an agent waits for an answer from Pulse.
const agentRequestLimit = 15 * time.Second

func deadPVEHosts(count int) []config.PVEInstance {
	var nodes []config.PVEInstance
	for i := range count {
		nodes = append(nodes, config.PVEInstance{Name: fmt.Sprintf("dead%d", i), Host: fmt.Sprintf("https://dead%d:8006", i), TokenName: "u@pve!t", TokenValue: "x"})
	}
	return nodes
}

func installGrantRecord(t *testing.T, rawToken string) config.APITokenRecord {
	return newTokenRecord(t, rawToken, []string{config.ScopeAgentReport}, map[string]string{
		"install_type": "pve",
		"issued_via":   agentInstallIssuedViaConfig,
	})
}

// runInFakeTime runs body on synctest's clock. A queued monitor reload waits
// on a channel made outside it, so there is none.
func runInFakeTime(t *testing.T, h *ConfigHandlers, body func(*testing.T)) {
	h.reloadFunc = nil
	synctest.Test(t, body)
}

func deadLookup(ctx context.Context, _ string) ([]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func registrationCheckBody(host string) string {
	return fmt.Sprintf(`{"type":"pve","host":"https://%s:8006","serverName":%q,"source":"agent","checkRegistration":true}`, host, host)
}

func registrationBody(host, extraCandidate string) string {
	return fmt.Sprintf(`{"type":"pve","host":"https://%s:8006","candidateHosts":["https://%s:8006"],"serverName":%q,"source":"agent","tokenId":"pulse-monitor@pve!pulse-%s","tokenValue":"secret-%s"}`, host, extraCandidate, host, host, host)
}

func postAutoRegister(ctx context.Context, h *ConfigHandlers, rawToken, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/auto-register", strings.NewReader(body))
	req.Header.Set("X-API-Token", rawToken)
	rec := httptest.NewRecorder()
	h.HandleAutoRegister(rec, req)
	return rec
}

// #6620: new agents whose names Pulse cannot resolve each waited for the
// one before, so all but the first gave up.
func TestAutoRegisterSlowCandidatesDoNotHoldUpOtherAgents(t *testing.T) {
	for _, apart := range []time.Duration{0, 300 * time.Millisecond, time.Second, 3 * time.Second} {
		t.Run(apart.String(), func(t *testing.T) { testAutoRegisterSlowCandidates(t, 20, apart) })
	}
}

func testAutoRegisterSlowCandidates(t *testing.T, agents int, apart time.Duration) {
	checkToken := "fixture-registration-check.12345678"
	cfg := &config.Config{
		PVEInstances: deadPVEHosts(6),
		APITokens:    []config.APITokenRecord{newTokenRecord(t, checkToken, []string{config.ScopeAgentReport}, nil)},
	}
	for i := range agents {
		cfg.APITokens = append(cfg.APITokens, installGrantRecord(t, fmt.Sprintf("install-%d-token.12345678", i)))
	}
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	h.registrationLookup = deadLookup
	h.fetchTLSFingerprintFn = func(string) (string, error) {
		time.Sleep(4 * time.Second)
		return "", errors.New("no such host")
	}
	runInFakeTime(t, h, func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range agents {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * apart)
				ctx, cancel := context.WithTimeout(t.Context(), agentRequestLimit)
				defer cancel()
				rec := postAutoRegister(ctx, h, fmt.Sprintf("install-%d-token.12345678", i), registrationBody(fmt.Sprintf("new%d", i), fmt.Sprintf("new%d.lan", i)))
				if ctx.Err() != nil || rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success"`) {
					t.Errorf("registration %d: gave up=%v status=%d body=%q", i, ctx.Err() != nil, rec.Code, rec.Body)
				}
			})
			wg.Go(func() {
				time.Sleep(time.Duration(i)*apart + 5*time.Second)
				ctx, cancel := context.WithTimeout(t.Context(), agentRequestLimit)
				defer cancel()
				rec := postAutoRegister(ctx, h, checkToken, registrationCheckBody("dead1"))
				if ctx.Err() != nil || !strings.Contains(rec.Body.String(), `"registered":true`) {
					t.Errorf("check %d: gave up=%v status=%d body=%q", i, ctx.Err() != nil, rec.Code, rec.Body)
				}
			})
		}
		wg.Wait()
	})
	seen := map[string]int{}
	for _, node := range cfg.PVEInstances {
		seen[node.Host]++
	}
	for i := range agents {
		if host := fmt.Sprintf("https://new%d:8006", i); seen[host] != 1 {
			t.Errorf("%s saved %d times, want once", host, seen[host])
		}
	}
	if len(cfg.PVEInstances) != agents+6 {
		t.Errorf("%d connections, want %d", len(cfg.PVEInstances), agents+6)
	}
}

// Re-registering an existing connection signs in to it first. A dead address
// there must not hold up the others either.
func TestAutoRegisterSlowCredentialCheckDoesNotHoldUpOtherAgents(t *testing.T) {
	const agents = 4
	for _, nodeType := range []string{"pve", "pbs"} {
		t.Run(nodeType, func(t *testing.T) {
			cfg := &config.Config{}
			for i := range agents {
				host := fmt.Sprintf("https://192.0.2.%d:8006", i+1)
				cfg.APITokens = append(cfg.APITokens, newTokenRecord(t, fmt.Sprintf("owner-%d-token.12345678", i), []string{config.ScopeAgentReport}, map[string]string{
					proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationHostKey, nodeType): host,
				}))
				if nodeType == "pve" {
					cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Name: fmt.Sprint("node", i), Host: host, TokenName: "old", TokenValue: "old"})
				} else {
					cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{Name: fmt.Sprint("node", i), Host: host, TokenName: "old", TokenValue: "old"})
				}
			}
			h := newTestConfigHandlers(t, cfg)
			stubHandlerAutoRegisterNetworkDeps(h)
			h.verifyAutoRegisterCredentialFn = func(context.Context, string, proxmox.ClientConfig) error {
				time.Sleep(9 * time.Second)
				return nil
			}
			runInFakeTime(t, h, func(t *testing.T) {
				var wg sync.WaitGroup
				for i := range agents {
					wg.Go(func() {
						ctx, cancel := context.WithTimeout(t.Context(), agentRequestLimit)
						defer cancel()
						body := strings.ReplaceAll(registrationBody(fmt.Sprintf("192.0.2.%d", i+1), fmt.Sprintf("192.0.2.%d", i+1)), `"type":"pve"`, fmt.Sprintf(`"type":%q`, nodeType))
						body = strings.ReplaceAll(body, "@pve!", "@"+nodeType+"!")
						rec := postAutoRegister(ctx, h, fmt.Sprintf("owner-%d-token.12345678", i), body)
						if ctx.Err() != nil || rec.Code != http.StatusOK {
							t.Errorf("rotation %d: gave up=%v status=%d body=%q", i, ctx.Err() != nil, rec.Code, rec.Body)
						}
					})
				}
				wg.Wait()
			})
			// No agent's new secret is lost to another's save.
			for i := range agents {
				want := fmt.Sprintf("secret-192.0.2.%d", i+1)
				got := ""
				if nodeType == "pve" {
					got = cfg.PVEInstances[i].TokenValue
				} else {
					got = cfg.PBSInstances[i].TokenValue
				}
				if got != want {
					t.Errorf("connection %d has secret %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestAutoRegisterChecksAnswerInTimeWithManyDeadNames(t *testing.T) {
	const hosts = 70
	token := "fixture-registration-check.12345678"
	cfg := &config.Config{PVEInstances: deadPVEHosts(hosts), APITokens: []config.APITokenRecord{newTokenRecord(t, token, []string{config.ScopeAgentReport}, nil)}}
	// The one name that resolves is last, behind all the dead ones.
	cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Name: "alias", Host: "https://alias:8006", TokenName: "u@pve!t", TokenValue: "x"})
	h := newTestConfigHandlers(t, cfg)
	var running, most, lookups atomic.Int64
	h.registrationLookup = func(ctx context.Context, name string) ([]string, error) {
		lookups.Add(1)
		now := running.Add(1)
		defer running.Add(-1)
		for m := most.Load(); now > m && !most.CompareAndSwap(m, now); m = most.Load() {
		}
		if name == "alias" {
			return []string{"192.0.2.5"}, nil
		}
		return deadLookup(ctx, name)
	}
	runInFakeTime(t, h, func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range 40 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * 100 * time.Millisecond)
				ctx, cancel := context.WithTimeout(t.Context(), agentRequestLimit)
				defer cancel()
				host := fmt.Sprintf("dead%d", i)
				if i%2 == 0 {
					host = "192.0.2.5"
				}
				rec := postAutoRegister(ctx, h, token, registrationCheckBody(host))
				if ctx.Err() != nil || !strings.Contains(rec.Body.String(), `"registered":true`) {
					t.Errorf("check for %s: gave up=%v status=%d body=%q", host, ctx.Err() != nil, rec.Code, rec.Body)
				}
			})
		}
		wg.Wait()
	})
	if most.Load() > hosts+1 {
		t.Errorf("%d lookups at once for %d names", most.Load(), hosts+1)
	}
	if running.Load() != 0 {
		t.Errorf("%d lookups left running", running.Load())
	}
	t.Logf("%d lookups, at most %d at once", lookups.Load(), most.Load())
}

// Out of time is not "not registered": that answer makes an agent replace its
// token and add a second connection for the same machine.
func TestAutoRegisterDNSLimitNeverReportsAMissingConnection(t *testing.T) {
	token := "fixture-registration-check.12345678"
	installToken := "install-limit-token.12345678"
	cfg := &config.Config{
		PVEInstances: deadPVEHosts(400),
		APITokens:    []config.APITokenRecord{newTokenRecord(t, token, []string{config.ScopeAgentReport}, nil), installGrantRecord(t, installToken)},
	}
	cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Name: "alias", Host: "https://alias:8006", TokenName: "u@pve!t", TokenValue: "x"})
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	h.registrationLookup = func(ctx context.Context, name string) ([]string, error) {
		if name == "alias" {
			return []string{"192.0.2.5"}, nil
		}
		return deadLookup(ctx, name)
	}
	runInFakeTime(t, h, func(t *testing.T) {
		for rawToken, body := range map[string]string{token: registrationCheckBody("192.0.2.5"), installToken: registrationBody("192.0.2.5", "192.0.2.5")} {
			start := time.Now()
			rec := postAutoRegister(t.Context(), h, rawToken, body)
			if rec.Code != http.StatusServiceUnavailable || time.Since(start) > 12*time.Second {
				t.Errorf("status %d after %v, want 503 before the agent gives up; body=%q", rec.Code, time.Since(start), rec.Body)
			}
		}
	})
	if len(cfg.PVEInstances) != 401 {
		t.Errorf("%d connections, want none added", len(cfg.PVEInstances))
	}
}

func TestAutoRegisterForgetsAFailedLookupAtOnce(t *testing.T) {
	token := "fixture-registration-check.12345678"
	cfg := &config.Config{
		PVEInstances: []config.PVEInstance{{Name: "alias", Host: "https://alias:8006"}},
		APITokens:    []config.APITokenRecord{newTokenRecord(t, token, []string{config.ScopeAgentReport}, nil)},
	}
	h := newTestConfigHandlers(t, cfg)
	answer := ""
	h.registrationLookup = func(context.Context, string) ([]string, error) {
		if answer == "" {
			return nil, errors.New("no such host")
		}
		return []string{answer}, nil
	}
	for _, step := range []struct {
		answer string
		want   string
	}{{"", `"registered":false`}, {"192.0.2.5", `"registered":true`}, {"192.0.2.6", `"registered":false`}} {
		answer = step.answer
		if rec := postAutoRegister(t.Context(), h, token, registrationCheckBody("192.0.2.5")); !strings.Contains(rec.Body.String(), step.want) {
			t.Fatalf("alias resolves to %q: %s, want %s", step.answer, rec.Body, step.want)
		}
	}
	if len(h.registrationLookups.answers) != 0 {
		t.Fatalf("answers kept with no request open: %v", h.registrationLookups.answers)
	}
}

func TestAutoRegisterSharedLookupOutlivesTheRequestThatBeganIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lookups registrationLookups
		var calls atomic.Int32
		var ended error
		one, two := lookups.begin(nil), lookups.begin(nil)
		lookup := func(ctx context.Context, _ string) ([]string, error) {
			calls.Add(1)
			select {
			case <-ctx.Done():
				ended = ctx.Err()
				return nil, ended
			case <-time.After(time.Second):
				return []string{"192.0.2.5"}, nil
			}
		}
		first, leave := context.WithCancel(t.Context())
		go lookups.address(first, one, "node", lookup)
		synctest.Wait()
		done := make(chan string, 1)
		go func() {
			address, _ := lookups.address(t.Context(), two, "node", lookup)
			done <- address
		}()
		synctest.Wait()
		leave()
		if got := <-done; got != "192.0.2.5" || calls.Load() != 1 {
			t.Fatalf("address %q after %d lookups, want the shared answer", got, calls.Load())
		}
		// Both began before that answer, so it serves them again.
		if got, ok := lookups.address(t.Context(), one, "node", lookup); got != "192.0.2.5" || !ok || calls.Load() != 1 {
			t.Fatalf("address %q after %d lookups, want the same answer", got, calls.Load())
		}
		// A later request looks again. With nobody waiting, the lookup stops.
		last, leave := context.WithCancel(t.Context())
		go lookups.address(last, lookups.begin(nil), "node", lookup)
		synctest.Wait()
		leave()
		synctest.Wait()
		if !errors.Is(ended, context.Canceled) || calls.Load() != 2 || len(lookups.running) != 0 {
			t.Fatalf("abandoned lookup: ended %v, running %d", ended, len(lookups.running))
		}
	})
}

// Two agents reach the same machine under different names. Whichever saves
// second must see the first, although both chose a host before either saved.
func TestAutoRegisterConcurrentAliasesSaveOneConnection(t *testing.T) {
	cfg := &config.Config{APITokens: []config.APITokenRecord{installGrantRecord(t, "install-a-token.12345678"), installGrantRecord(t, "install-b-token.12345678"), installGrantRecord(t, "install-c-token.12345678")}}
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	h.registrationLookup = func(_ context.Context, name string) ([]string, error) {
		if name == "other" {
			return []string{"192.0.2.9"}, nil
		}
		return []string{"192.0.2.5"}, nil
	}
	h.fetchTLSFingerprintFn = func(host string) (string, error) {
		time.Sleep(time.Second)
		if strings.Contains(host, "other") {
			return "BB:BB", nil
		}
		return "AA:AA", nil
	}
	runInFakeTime(t, h, func(t *testing.T) {
		var wg sync.WaitGroup
		for token, host := range map[string]string{"install-a-token.12345678": "name-a", "install-b-token.12345678": "name-b", "install-c-token.12345678": "other"} {
			wg.Go(func() {
				if rec := postAutoRegister(t.Context(), h, token, registrationBody(host, host)); rec.Code != http.StatusOK && rec.Code != http.StatusForbidden && rec.Code != http.StatusConflict {
					t.Errorf("%s: status %d body %s", host, rec.Code, rec.Body)
				}
			})
		}
		wg.Wait()
	})
	same, other := 0, 0
	for _, node := range cfg.PVEInstances {
		if node.Host == "https://other:8006" && node.TokenValue == "secret-other" {
			other++
		} else {
			same++
		}
	}
	if other != 1 || len(cfg.PVEInstances) != same+1 {
		t.Fatalf("a different machine was merged or lost: %+v", cfg.PVEInstances)
	}
	t.Logf("connections for the shared machine: %d", same)
	serial := autoRegisterAliasesInTurn(t)
	if same != serial {
		t.Fatalf("shared machine saved %d times at once, %d in turn", same, serial)
	}
}

func autoRegisterAliasesInTurn(t *testing.T) int {
	cfg := &config.Config{APITokens: []config.APITokenRecord{installGrantRecord(t, "install-a-token.12345678"), installGrantRecord(t, "install-b-token.12345678")}}
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	h.registrationLookup = func(context.Context, string) ([]string, error) { return []string{"192.0.2.5"}, nil }
	h.fetchTLSFingerprintFn = func(string) (string, error) { return "AA:AA", nil }
	postAutoRegister(t.Context(), h, "install-a-token.12345678", registrationBody("name-a", "name-a"))
	postAutoRegister(t.Context(), h, "install-b-token.12345678", registrationBody("name-b", "name-b"))
	return len(cfg.PVEInstances)
}

// The install grant is spent by another request while Pulse contacts the
// candidates. The host is chosen again under what the token may do now.
func TestAutoRegisterChoosesHostAgainWhenGrantIsSpentMeanwhile(t *testing.T) {
	rawToken := "install-spent-token.12345678"
	record := installGrantRecord(t, rawToken)
	recorded := "https://192.0.2.7:8006"
	cfg := &config.Config{
		APITokens:    []config.APITokenRecord{record},
		PVEInstances: []config.PVEInstance{{Name: "mine", Host: recorded, TokenName: "old", TokenValue: "old"}},
	}
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	var contacted []string
	h.fetchTLSFingerprintFn = func(host string) (string, error) {
		contacted = append(contacted, host)
		if len(contacted) == 1 {
			// The agent's own check finds its existing connection.
			check := strings.Replace(registrationCheckBody("192.0.2.7"), `"serverName":"192.0.2.7"`, `"serverName":"192.0.2.6"`, 1)
			if rec := postAutoRegister(t.Context(), h, rawToken, check); !strings.Contains(rec.Body.String(), `"registered":true`) {
				t.Errorf("check: %d %s", rec.Code, rec.Body)
			}
		}
		return "AA:AA", nil
	}
	rec := postAutoRegister(t.Context(), h, rawToken, registrationBody("192.0.2.6", "192.0.2.7"))
	if got := strings.Join(contacted, " "); got != "https://192.0.2.6:8006 "+recorded {
		t.Fatalf("contacted %q (status %d %s)", got, rec.Code, rec.Body)
	}
	if rec.Code != http.StatusOK || len(cfg.PVEInstances) != 1 || cfg.PVEInstances[0].Host != recorded || cfg.PVEInstances[0].TokenValue != "secret-192.0.2.6" {
		t.Fatalf("status %d %s, connections %+v", rec.Code, rec.Body, cfg.PVEInstances)
	}
}

// A candidate that accepts the connection and then says nothing holds the
// request for as long as the agent waits, and not longer.
func TestAutoRegisterStopsContactingCandidatesWhenTheAgentLeaves(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	reached := make(chan struct{})
	go func() {
		if conn, err := silent.Accept(); err == nil {
			defer conn.Close()
			close(reached)
			<-t.Context().Done()
		}
	}()
	rawToken := "install-silent-token.12345678"
	cfg := &config.Config{APITokens: []config.APITokenRecord{installGrantRecord(t, rawToken)}}
	h := newTestConfigHandlers(t, cfg)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		postAutoRegister(ctx, h, rawToken, fmt.Sprintf(`{"type":"pve","host":"https://%s","serverName":"silent","source":"agent","tokenId":"pulse-monitor@pve!pulse-silent","tokenValue":"x"}`, silent.Addr()))
	}()
	select {
	case <-reached:
	case <-time.After(4 * time.Second):
		t.Fatal("candidate never contacted")
	}
	leave()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("still waiting for a candidate after the agent left")
	}
	if len(cfg.PVEInstances) != 0 {
		t.Fatalf("saved %+v for an agent that left", cfg.PVEInstances)
	}
	if !h.autoRegisterMutex.acquire(t.Context()) {
		t.Fatal("gate not released")
	}
	h.autoRegisterMutex.Unlock()
}
