package alerts

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Short-lived machines get a new ID each time, so a record kept for a closed
// alert is never used again and has to expire with the other tracking state.
func TestTrackingCleanupForgetsClosedAlertsOfGoneResources(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	clock := time.Now()
	m.now = func() time.Time { return clock }
	records := func(name string) int {
		return reflect.ValueOf(m.core).Elem().FieldByName(name).Len()
	}
	const hosts = 5
	closeAlerts := func(prefix string) {
		for i := range hosts {
			host := models.DockerHost{ID: fmt.Sprintf("%s%d", prefix, i), DisplayName: "runner"}
			for range 3 { // The third missed report raises the alert.
				m.HandleDockerHostOffline(host)
			}
			if err := m.AcknowledgeAlert(canonicalConnectivityStateID(DockerHostResourceID(host.ID)), "admin"); err != nil {
				t.Fatal(err)
			}
			m.HandleDockerHostRemoved(host)
		}
	}

	closeAlerts("old")
	if records("resolved") != hosts || records("acks") != hosts {
		t.Fatalf("closed alerts left %d resolved and %d ack records, want %d each", records("resolved"), records("acks"), hosts)
	}
	// An alert still in the history can be reopened by the same occurrence.
	clock = clock.Add((MaxHistoryDays - 1) * 24 * time.Hour)
	m.cleanupStaleMaps()
	if got := records("resolved"); got != hosts {
		t.Fatalf("cleanup kept %d resolved records while history has the alerts, want %d", got, hosts)
	}
	clock = clock.Add(2 * 24 * time.Hour)
	closeAlerts("new")
	m.cleanupStaleMaps()
	if records("resolved") != hosts || records("acks") != hosts {
		t.Fatalf("%d resolved and %d ack records remain, want only the %d recent ones", records("resolved"), records("acks"), hosts)
	}
}
