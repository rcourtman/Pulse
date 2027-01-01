package truenas

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A null reply used to read as an empty list, so the pools, datasets, disks or
// alerts disappeared from Pulse until the next good poll.
func TestFetchSnapshotRejectsReplyWithoutAList(t *testing.T) {
	t.Parallel()
	unread := func(snapshot *FixtureSnapshot) string { return fmt.Sprint(snapshot.Unread) }

	t.Run("rest", func(t *testing.T) {
		for path, optional := range map[string]string{
			"/api/v2.0/system/info": "", "/api/v2.0/pool": "", "/api/v2.0/pool/dataset": "", "/api/v2.0/disk": "", "/api/v2.0/alert/list": "",
			"/api/v2.0/service": "services",
		} {
			routes := alertArgsTransport(defaultAPIResponses())
			routes[path] = apiResponse{body: `null`}
			client := newLegacyRESTReportingClient(t, routes)
			client.mode = TransportLegacyREST
			snapshot, err := client.FetchSnapshot(context.Background())
			if optional == "" && err == nil {
				t.Errorf("%s: null accepted", path)
			}
			if optional != "" && (err != nil || !strings.Contains(unread(snapshot), optional)) {
				t.Errorf("%s: err=%v, want %s named as unread", path, err, optional)
			}
		}
	})
	t.Run("json-rpc", func(t *testing.T) {
		for method, optional := range map[string]string{
			"": "", "system.info": "", "pool.query": "", "pool.dataset.query": "", "disk.query": "", "alert.list": "",
			"service.query": "services",
		} {
			fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
				switch request.Method {
				case "auth.login_ex":
					return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
				case method:
					return protocolFixtureReply{result: nil}
				case "core.subscribe":
					return protocolFixtureReply{err: &trueNASRPCError{Code: -32601, Message: "Method not found"}}
				case "system.info":
					return protocolFixtureReply{result: map[string]any{"hostname": "nas", "version": "TrueNAS-SCALE-25.10.7"}}
				}
				return protocolFixtureReply{result: []any{}}
			}, nil)
			client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "fixture-key", Username: "fixture-user", Timeout: 5 * time.Second})
			snapshot, err := client.FetchSnapshot(context.Background())
			if method == "" {
				// A system that really has none of these is fine.
				if err != nil || len(snapshot.Unread) != 0 {
					t.Errorf("empty lists rejected: %v", err)
				}
				continue
			}
			if optional == "" && err == nil {
				t.Errorf("%s: null accepted", method)
			}
			if optional != "" && (err != nil || !strings.Contains(unread(snapshot), optional)) {
				t.Errorf("%s: err=%v, want %s named as unread", method, err, optional)
			}
		}
	})
}
