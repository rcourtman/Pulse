package monitoring

import (
	"testing"
	"time"
)

// An agent on the same machine as Pulse sees the same clock correction. One
// that sends no report sequence was then taken for a late sender, and its
// readings stayed frozen until the clock caught up.
func TestHostReportsAreAcceptedAfterTheServerClockIsSetBack(t *testing.T) {
	now := time.Now()
	ahead := now.Add(24 * time.Hour)
	order, accepted := advanceHostReportOrder(hostReportOrder{}, "", ahead, ahead, 30)
	if !accepted {
		t.Fatal("first report rejected")
	}
	for i := range 3 {
		at := now.Add(time.Duration(i) * 30 * time.Second)
		if order, accepted = advanceHostReportOrder(order, "", at, at, 30); !accepted {
			t.Fatalf("report %d after the correction was rejected", i+1)
		}
		if !order.LastReceivedAt.Equal(at) {
			t.Fatalf("last receipt = %v, want %v", order.LastReceivedAt, at)
		}
	}
	// A late report of a reconnect burst is still told apart.
	burst := now.Add(61 * time.Second)
	if _, accepted = advanceHostReportOrder(order, "", now, burst, 30); accepted {
		t.Error("a late report replaced a newer one")
	}
}
