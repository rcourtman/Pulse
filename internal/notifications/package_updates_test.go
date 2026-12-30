package notifications

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
)

func TestPackageUpdateQueuedWithdrawal(t *testing.T) {
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := q.Stop(); err != nil {
			t.Errorf("stop notification queue: %v", err)
		}
	}()

	// The first member lost consent while waiting for delivery. The ordinary
	// alert sharing its destination and grouping window must still be sent.
	now := time.Now().UTC()
	pkg := &alerts.Alert{ID: "library-updates", Type: "package-updates", StartTime: now}
	other := &alerts.Alert{ID: "cpu", Type: "cpu", StartTime: now}
	q.occurrenceLifecycle = func(string, time.Time) alerts.NotificationOccurrenceLifecycle {
		return alerts.NotificationOccurrenceLifecycle{CurrentInactive: true, State: alerts.NotificationOccurrenceNoRecord}
	}
	row := &QueuedNotification{ID: "group", Type: "webhook", Config: []byte("{}"), Status: QueueStatusPending, MaxAttempts: 3, Alerts: []*alerts.Alert{pkg, other}}
	if err := q.Enqueue(row); err != nil {
		t.Fatal(err)
	}
	// Leave the worker idle until the withdrawal has rewritten the group.
	q.processNotification(row)
	pending, err := q.GetPending(2)
	if err != nil || len(pending) != 1 {
		t.Fatalf("remaining group missing: %v, %v", pending, err)
	}
	if members := pending[0].Alerts; len(members) != 1 || members[0].ID != other.ID {
		t.Fatalf("unexpected group after withdrawal: %+v", members)
	}
	delivered := make(chan []*alerts.Alert, 1)
	q.SetProcessor(func(job *QueuedNotification) error {
		delivered <- job.Alerts
		return nil
	})
	select {
	case sent := <-delivered:
		if len(sent) != 1 || sent[0].ID != other.ID {
			t.Fatalf("expected only unrelated member, got %+v", sent)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the remaining alert")
	}
	active := func(string, time.Time) alerts.NotificationOccurrenceLifecycle {
		return alerts.NotificationOccurrenceLifecycle{State: alerts.NotificationOccurrenceActive}
	}
	if pkg.AllowsPackageNotification(false, nil) || pkg.AllowsPackageNotification(false, active) != featurerelease.SoftwareUpdates() || pkg.AllowsPackageNotification(true, nil) != featurerelease.SoftwareUpdates() {
		t.Fatal("delivery escaped package notification policy")
	}
}

func TestPackageRecoveryNotificationText(t *testing.T) {
	a := &alerts.Alert{Type: "package-updates", ResourceName: "library", Message: "library has 42 package updates pending, below the minimum of 43"}
	if message, named := resolvedAlertMessage(a); named || message != a.Message || resolvedAlertListEntry(a) != a.Message {
		t.Fatal("a threshold recovery must not claim the machine is healthy")
	}
	if _, body, _ := buildResolvedNotificationContent([]*alerts.Alert{a}, time.Now(), ""); strings.Contains(body, "Alert was:") {
		t.Fatalf("the message already describes the recovery: %s", body)
	}
}
