package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Session-loss regressions for #2382. The error shapes and the limit of 20
// sign-ins a minute follow the public TrueNAS middleware source; the server
// here is synthetic.
func trueNASCallError(errname, reason string) *trueNASRPCError {
	data, _ := json.Marshal(map[string]any{"errname": errname, "reason": reason})
	return &trueNASRPCError{Code: -32001, Message: "Method call error", Data: data}
}

func TestJSONRPCSignedOutSessionSignsInAgain(t *testing.T) {
	t.Parallel()
	for _, keyRevoked := range []bool{false, true} {
		var signedOut, revoked atomic.Bool
		var starts atomic.Int32
		fixture := newProtocolFixture(t, func(session int, request trueNASRPCRequest) protocolFixtureReply {
			if request.Method == "auth.login_ex" {
				if revoked.Load() {
					return protocolFixtureReply{result: map[string]any{"response_type": "AUTH_ERR"}}
				}
				return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
			}
			if session == 1 && signedOut.Load() {
				return protocolFixtureReply{err: trueNASCallError("ENOTAUTHENTICATED", "[ENOTAUTHENTICATED] Not authenticated")}
			}
			if request.Method == "app.start" {
				starts.Add(1)
			}
			return protocolFixtureReply{result: []any{}}
		}, nil)
		client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user"})
		if _, err := client.GetPools(context.Background()); err != nil {
			t.Fatal(err)
		}
		signedOut.Store(true)
		revoked.Store(keyRevoked)
		if keyRevoked {
			for range 10 {
				_, err := client.GetPools(context.Background())
				var authErr *RPCAuthError
				if !errors.As(err, &authErr) {
					t.Fatalf("revoked key = %v, want an authentication refusal", err)
				}
			}
			if got := fixture.sessions.Load(); got != 2 {
				t.Fatalf("a refused key was offered in %d sessions, want 2", got)
			}
			revoked.Store(false)
			client.signIns.heldUntil = time.Time{} // the hold has passed
		} else {
			err := client.StartApp(context.Background(), "fixture-app")
			if err == nil || !strings.Contains(err.Error(), "did not run") || starts.Load() != 0 {
				t.Fatalf("action on an ended session = %v, starts=%d", err, starts.Load())
			}
		}
		if _, err := client.GetPools(context.Background()); err != nil || !client.TransportStatus().Connected {
			t.Fatalf("ended session was not replaced: %v", err)
		}
	}
}

func TestJSONRPCSignedOutReadRetriesOnce(t *testing.T) {
	t.Parallel()
	for _, stream := range []bool{false, true} {
		fixture := newProtocolFixture(t, func(session int, request trueNASRPCRequest) protocolFixtureReply {
			if request.Method == "auth.login_ex" {
				return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
			}
			if session == 1 {
				return protocolFixtureReply{err: trueNASCallError("ENOTAUTHENTICATED", "[ENOTAUTHENTICATED] Not authenticated")}
			}
			reply := protocolFixtureReply{result: []any{}}
			if request.Method == "core.subscribe" {
				reply.result = "sub"
				reply.notifications = []protocolFixtureNotification{{method: "collection_update", params: map[string]any{
					"collection": request.Params.([]any)[0], "fields": map[string]any{"cpu": map[string]any{"usage": 5}},
				}}}
			}
			return reply
		}, nil)
		client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user"})
		var err error
		if stream {
			_, err = client.GetSystemTelemetry(context.Background())
		} else {
			_, err = client.GetPools(context.Background())
		}
		if err != nil || fixture.sessions.Load() != 2 {
			t.Fatalf("stream=%t: %v after %d sessions", stream, err, fixture.sessions.Load())
		}
	}
}

func TestJSONRPCSignInLimitIsNotACredentialError(t *testing.T) {
	t.Parallel()
	var limited atomic.Bool
	limited.Store(true)
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		if request.Method == "auth.login_ex" && limited.Load() {
			return protocolFixtureReply{err: trueNASCallError("EBUSY", "[EBUSY] Rate Limit Exceeded")}
		}
		if request.Method == "auth.login_ex" {
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		}
		return protocolFixtureReply{result: []any{}}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user"})
	for range 5 {
		_, err := client.GetPools(context.Background())
		var heldErr *RPCSignInHeldError
		var authErr *RPCAuthError
		if !errors.As(err, &heldErr) || errors.As(err, &authErr) {
			t.Fatalf("limited sign-in = %v", err)
		}
		if got := systemTelemetryFailure(err).ErrorCategory; got != "rate_limited" {
			t.Fatalf("telemetry category = %q", got)
		}
	}
	if got := fixture.sessions.Load(); got != 1 {
		t.Fatalf("limited client signed in %d times, want 1", got)
	}
	limited.Store(false)
	client.signIns.heldUntil = time.Time{} // the hold has passed
	if _, err := client.GetPools(context.Background()); err != nil {
		t.Fatalf("client did not recover once the limit passed: %v", err)
	}
}

func TestJSONRPCDroppingSessionStaysUnderSignInLimit(t *testing.T) {
	t.Parallel()
	var dropping atomic.Bool
	dropping.Store(true)
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		if request.Method == "auth.login_ex" {
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		}
		return protocolFixtureReply{result: []any{}, close: dropping.Load()}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user"})
	var err error
	for range 15 {
		_, err = client.GetPools(context.Background())
	}
	var heldErr *RPCSignInHeldError
	if !errors.As(err, &heldErr) || fixture.sessions.Load() != rpcSignInLimit {
		t.Fatalf("dropping session = %v after %d sign-ins", err, fixture.sessions.Load())
	}
	dropping.Store(false)
	for i := range client.signIns.recent {
		client.signIns.recent[i] = client.signIns.recent[i].Add(-rpcSignInWindow)
	}
	if _, err := client.GetPools(context.Background()); err != nil {
		t.Fatalf("client did not recover once the window passed: %v", err)
	}
}
