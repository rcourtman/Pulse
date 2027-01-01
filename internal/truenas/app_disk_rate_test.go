package truenas

import (
	"context"
	"strings"
	"testing"
	"time"
)

// app.stats counts block I/O bytes since the app started, so one reading, or a
// counter that went back to the start, is not a measured 0 B/s.
func TestAppDiskIOIsUnknownUntilTwoReadingsCanBeCompared(t *testing.T) {
	reads := []int64{4000, 9000, 100, 700}
	next := 0
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_ex":
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case "core.subscribe":
			collection := request.Params.([]any)[0].(string)
			if !strings.HasPrefix(collection, "app.stats:") {
				t.Errorf("unexpected subscription %s", collection)
			}
			read := reads[next]
			next++
			return protocolFixtureReply{result: "fixture-app-stats", notifications: []protocolFixtureNotification{{
				method: "collection_update", params: map[string]any{"msg": "added", "collection": collection, "fields": []any{map[string]any{
					"app_name": "plex", "cpu_usage": 3, "memory": 1048576,
					"networks": []any{map[string]any{"interface_name": "eth0", "rx_bytes": 10, "tx_bytes": 20}},
					"blkio":    map[string]any{"read": read, "write": 0},
				}}},
			}}}
		default:
			return protocolFixtureReply{result: nil}
		}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "readonly-fixture-key", Username: "readonly-fixture", Timeout: 5 * time.Second})
	fetcher := &stubFetcher{}
	provider := NewProvider(FixtureSnapshot{})
	provider.fetcher = fetcher
	for poll, known := range []bool{false, true, false, true} {
		apps := client.parseAppsWithStats(context.Background(), []map[string]any{{"id": "plex", "name": "plex", "state": "RUNNING"}})
		if len(apps) != 1 || apps[0].Stats == nil {
			t.Fatalf("poll %d: no app stats: %+v", poll, apps)
		}
		fetcher.snapshot = &FixtureSnapshot{CollectedAt: time.Now(), Apps: apps}
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		metrics := metricsFromTrueNASApp(provider.Snapshot().Apps[0], 0)
		if metrics.NetIn == nil || metrics.NetIn.Value != 10 {
			t.Fatalf("poll %d: network = %+v, want 10 bytes/s", poll, metrics.NetIn)
		}
		if (metrics.DiskRead != nil) != known || (metrics.DiskWrite != nil) != (poll > 0) {
			t.Fatalf("poll %d: disk read %+v, write %+v; want read known = %v", poll, metrics.DiskRead, metrics.DiskWrite, known)
		}
		if known && metrics.DiskRead.Value <= 0 {
			t.Fatalf("poll %d: disk read = %v", poll, metrics.DiskRead.Value)
		}
	}
}
