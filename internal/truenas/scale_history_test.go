package truenas

import (
	"context"
	"testing"
	"time"
)

func scaleHistoryClient(t *testing.T, graphs ...map[string]any) *Client {
	t.Helper()
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_ex":
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case "reporting.get_data":
			return protocolFixtureReply{result: graphs}
		default:
			return protocolFixtureReply{result: []any{}}
		}
	}, nil)
	return protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "readonly-fixture-key", Username: "readonly-fixture", Timeout: 5 * time.Second})
}

// Netdata answers with null2zero, so a stretch without samples is 0 available.
func TestMemoryHistoryGapIsNotFullMemory(t *testing.T) {
	const gib = int64(1) << 30
	at := time.Now().Add(-time.Hour).Unix()
	client := scaleHistoryClient(t, map[string]any{
		"name": "memory", "identifier": "memory", "legend": []string{"time", "available"},
		"data":  []any{[]any{at, 24 * gib}, []any{at + 2, 0}, []any{at + 4, 24 * gib}},
		"start": at, "end": at + 4, "aggregations": map[string]any{},
	})
	history, err := client.GetSystemMetricHistory(context.Background(), 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	points := systemMemoryPercentHistory(history, 32*gib)
	if len(points) != 2 {
		t.Fatalf("got %d memory points, want the 2 measured ones: %+v", len(points), points)
	}
	for _, point := range points {
		if point.Value != 25 {
			t.Fatalf("memory = %v%%, want 25%%", point.Value)
		}
	}
}
