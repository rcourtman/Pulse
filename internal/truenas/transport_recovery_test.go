package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

var notAuthenticated = &trueNASRPCError{
	Code: -32001, Message: "Method call error",
	Data: json.RawMessage(`{"error":207,"errname":"ENOTAUTHENTICATED","reason":"Not authenticated"}`),
}

// TrueNAS can end a login without closing the socket. Keepalives then held the
// dead session open and every poll failed until Pulse or TrueNAS restarted.
func TestJSONRPCSessionSignsInAgainWhenItsLoginEnds(t *testing.T) {
	t.Parallel()
	var ended, revoked atomic.Bool
	var logins atomic.Int32
	fixture := newProtocolFixture(t, func(session int, request trueNASRPCRequest) protocolFixtureReply {
		switch {
		case request.Method == "auth.login_ex":
			logins.Add(1)
			if revoked.Load() {
				return protocolFixtureReply{result: map[string]any{"response_type": "AUTH_ERR"}}
			}
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case ended.Load() && session == 1 || revoked.Load():
			return protocolFixtureReply{err: notAuthenticated}
		}
		return protocolFixtureReply{result: map[string]any{"hostname": "nas", "version": "TrueNAS-SCALE-25.10.7"}}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user", Timeout: 5 * time.Second})

	if _, err := client.GetSystemInfo(context.Background()); err != nil {
		t.Fatal(err)
	}
	ended.Store(true)
	info, err := client.GetSystemInfo(context.Background())
	if err != nil || info.Hostname != "nas" || logins.Load() != 2 {
		t.Fatalf("ended session was not replaced: info=%+v logins=%d err=%v", info, logins.Load(), err)
	}
	if status := client.TransportStatus(); !status.Connected || status.LastError != "" {
		t.Fatalf("recovered session reported as %+v", status)
	}

	// A revoked key says so, after one login per read and not more.
	revoked.Store(true)
	var refused *RPCAuthError
	if _, err := client.GetSystemInfo(context.Background()); !errors.As(err, &refused) || logins.Load() != 3 {
		t.Fatalf("revoked key reported as %v after %d logins", err, logins.Load())
	}
	revoked.Store(false)
	if _, err := client.GetSystemInfo(context.Background()); err != nil {
		t.Fatalf("restored key not picked up: %v", err)
	}
}

func TestJSONRPCActionIsNotReplayedWhenItsLoginEnded(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		if request.Method == "auth.login_ex" {
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		}
		attempts.Add(1)
		return protocolFixtureReply{err: notAuthenticated}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user", Timeout: 5 * time.Second})
	err := client.callRPCAction(context.Background(), "app.stop", []any{"app"}, nil)
	if !isSessionUnauthenticated(err) || attempts.Load() != 1 {
		t.Fatalf("action attempts=%d err=%v", attempts.Load(), err)
	}
}
