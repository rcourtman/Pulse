package audit

import (
	"fmt"
	"testing"
	"time"
)

// Changing the addresses while events are being recorded must not disturb
// either: recording runs in the background and a crash there stops Pulse.
func TestAuditWebhooksCanChangeWhileEventsAreRecorded(t *testing.T) {
	previous := webhookBackoff
	webhookBackoff = []time.Duration{0}
	t.Cleanup(func() { webhookBackoff = previous })
	logger := openGapAudit(t, SQLiteLoggerConfig{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = logger.Close() }) // before the backoff is restored

	const events = 30
	recorded := make(chan error, 1)
	go func() {
		for i := range events {
			if err := logger.Record(gapEvent(fmt.Sprintf("event-%d", i), time.Now())); err != nil {
				recorded <- err
				return
			}
		}
		recorded <- nil
	}()
	for range 10 {
		// Delivery refuses a loopback address before opening a connection.
		if err := logger.UpdateWebhookURLs([]string{"http://127.0.0.1/hook"}); err != nil {
			t.Fatal(err)
		}
		if err := logger.UpdateWebhookURLs(nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-recorded; err != nil {
		t.Fatal(err)
	}
	if count, err := logger.Count(QueryFilter{}); err != nil || count != events {
		t.Fatalf("recorded %d events, %v; want %d", count, err, events)
	}
}
