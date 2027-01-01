package monitoring

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
)

type trueNASFetcherFunc func(context.Context) (*truenas.FixtureSnapshot, error)

func (f trueNASFetcherFunc) Fetch(ctx context.Context) (*truenas.FixtureSnapshot, error) {
	return f(ctx)
}

// Every poll signs in again, so a changed password or revoked key used to cost
// a failed login per poll for as long as it lasted. That can keep an account
// locked that would otherwise unlock by itself.
func TestPlatformPollersBackOffAfterRefusedLogins(t *testing.T) {
	for _, feature := range []struct {
		enabled func() bool
		set     func(bool)
	}{{truenas.IsFeatureEnabled, truenas.SetFeatureEnabled}, {vmware.IsFeatureEnabled, vmware.SetFeatureEnabled}} {
		previous := feature.enabled()
		feature.set(true)
		t.Cleanup(func() { feature.set(previous) })
	}

	run := func(t *testing.T, refusal error, want []time.Duration, start func(ctx context.Context, login func() error) (retryNow, stop func())) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			answer := refusal
			began := time.Now()
			var logins []time.Duration
			retryNow, stop := start(t.Context(), func() error {
				mu.Lock()
				defer mu.Unlock()
				logins = append(logins, time.Since(began))
				return answer
			})
			defer stop()
			// take returns the logins so far and sets what the next ones get.
			take := func(next error) []time.Duration {
				mu.Lock()
				defer mu.Unlock()
				taken := logins
				answer, logins = next, nil
				return taken
			}
			time.Sleep(20*time.Minute + 30*time.Second)
			// The user then fixes the account.
			taken := take(nil)
			if !slices.Equal(taken, want) {
				t.Fatalf("logins at %v, want %v", taken, want)
			}

			before := time.Since(began)
			retryNow()
			synctest.Wait()
			// A new refusal starts from the first step again.
			if taken := take(refusal); !slices.Equal(taken, []time.Duration{before}) {
				t.Fatalf("logins after the retry at %v, want one at %v", taken, before)
			}
			time.Sleep(2*time.Minute + time.Second)
			if taken := take(nil); len(taken) < 2 {
				t.Fatalf("logins after the recovery at %v, want the usual pace", taken)
			}
		})
	}

	minutes := func(values ...float64) []time.Duration {
		out := make([]time.Duration, len(values))
		for i, value := range values {
			out[i] = time.Duration(value * float64(time.Minute))
		}
		return out
	}

	startTrueNAS := func(ctx context.Context, login func() error) (func(), func()) {
		poller := NewTrueNASPoller(nil, 0, nil)
		poller.providersByOrg["default"] = map[string]*truenas.Provider{"nas": truenas.NewLiveProviderForConnection(trueNASFetcherFunc(func(context.Context) (*truenas.FixtureSnapshot, error) {
			if err := login(); err != nil {
				return nil, err
			}
			return &truenas.FixtureSnapshot{CollectedAt: time.Now(), System: truenas.SystemInfo{Hostname: "nas"}}, nil
		}), "nas")}
		poller.configsByOrg["default"] = map[string]config.TrueNASInstance{"nas": {ID: "nas", Enabled: true, PollIntervalSecs: 30}}
		poller.Start(ctx)
		return func() { poller.RetryNow("default", "nas") }, poller.Stop
	}
	nasTimes := minutes(0, .5, 1, 2, 4, 8, 13, 18)
	t.Run("truenas refused key", func(t *testing.T) {
		run(t, &truenas.RPCAuthError{Mechanism: "api-key-plain", ResponseType: "AUTH_ERR"}, nasTimes, startTrueNAS)
	})
	t.Run("truenas rate limit", func(t *testing.T) {
		run(t, &truenas.RPCError{Method: "auth.login_ex", Errname: "EBUSY", Message: "Rate Limit Exceeded"}, nasTimes, startTrueNAS)
	})
	t.Run("vmware", func(t *testing.T) {
		run(t, &vmware.ConnectionError{Category: "auth", Message: "refused"}, minutes(0, 1, 2, 3, 5, 9, 14, 19), func(ctx context.Context, login func() error) (func(), func()) {
			poller := NewVMwarePoller(nil, 0)
			poller.providersByOrg["default"] = map[string]vmwarePollerProvider{"vc": vmware.NewLiveProvider(vmwareFetcherFunc(func(context.Context) (*vmware.InventorySnapshot, error) {
				if err := login(); err != nil {
					return nil, err
				}
				return &vmware.InventorySnapshot{ConnectionID: "vc", CollectedAt: time.Now()}, nil
			}))}
			poller.Start(ctx)
			return func() { poller.RetryNow("default", "vc") }, poller.Stop
		})
	})
}

// Only refused credentials hold a connection back. One that is down, or that
// denies a single read to an account it let in, is polled as usual.
func TestTrueNASRefusedLoginExcludesOtherFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"unauthorized":       {&truenas.APIError{StatusCode: 401}, true},
		"ended session":      {&truenas.RPCError{Method: "system.info", Errname: "ENOTAUTHENTICATED"}, true},
		"denied read":        {&truenas.RPCError{Method: "pool.query", Errname: "EACCES"}, false},
		"login not answered": {&truenas.RPCTransportError{Method: "auth.login_ex", Phase: "read", Err: context.DeadlineExceeded}, false},
		"server error":       {&truenas.APIError{StatusCode: 503}, false},
		"other":              {errors.New("connection refused"), false},
	} {
		if got := trueNASRefusedLogin(tc.err); got != tc.want {
			t.Errorf("%s: refused = %t, want %t", name, got, tc.want)
		}
	}
}

// What the resources say has to fit: a login that was turned away for another
// reason must not send the user to check the API key.
func TestTrueNASSourceErrorNamesTheRealReason(t *testing.T) {
	for want, err := range map[string]error{
		"TrueNAS refused the sign-in or API key":                          &truenas.RPCAuthError{},
		"TrueNAS turns away sign-ins for now because there were too many": &truenas.RPCError{Method: "auth.login_ex", Errname: "EBUSY", Message: "Rate Limit Exceeded"},
		"Pulse does not trust the certificate of TrueNAS":                 fmt.Errorf("dial: %w", &tlsutil.FingerprintMismatchError{Expected: "a", Actual: "b"}),
		"the last check of TrueNAS failed":                                &truenas.APIError{StatusCode: 500},
	} {
		poller := NewTrueNASPoller(nil, 0, nil)
		poller.recordConnectionFailureLocked("default", "nas", config.TrueNASInstance{ID: "nas"}, err, time.Now())
		if got := poller.statusByOrg["default"]["nas"].lastError.sourceError(); got != want {
			t.Errorf("%v: reason = %q, want %q", err, got, want)
		}
	}
}
