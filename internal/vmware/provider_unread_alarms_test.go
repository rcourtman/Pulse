package vmware

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A poll that could not read the alarms of an object used to report none. The
// incident closed, and opened again as a new one with the next good poll.
func TestProviderKeepsAlarmsThatCouldNotBeRead(t *testing.T) {
	var failing atomic.Value // the path suffix that fails
	failing.Store("")
	status := atomic.Int32{}
	_, client := newSessionTrackingVCenter(t, func(w http.ResponseWriter, r *http.Request) bool {
		suffix := failing.Load().(string)
		if suffix == "" || !strings.HasSuffix(r.URL.Path, suffix) {
			return false
		}
		w.WriteHeader(int(status.Load()))
		return true
	})
	provider := NewAPIProvider(ProviderMetadata{ConnectionID: "vc"}, client)
	refresh := func() *InventorySnapshot {
		t.Helper()
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		return provider.Snapshot()
	}
	first := refresh()
	if len(first.Hosts[0].TriggeredAlarms) == 0 || len(first.VMs[0].TriggeredAlarms) == 0 {
		t.Fatal("the fixture has no alarms to keep")
	}

	for _, code := range []int32{403, 500, 503} {
		for _, suffix := range []string{"/triggeredAlarmState", "/overallStatus"} {
			status.Store(code)
			failing.Store(suffix)
			got := refresh()
			if len(got.Hosts[0].TriggeredAlarms) == 0 || len(got.VMs[0].TriggeredAlarms) == 0 || got.VMs[0].OverallStatus != first.VMs[0].OverallStatus {
				t.Errorf("%s answered %d: host alarms %v, VM %q %v", suffix, code, got.Hosts[0].TriggeredAlarms, got.VMs[0].OverallStatus, got.VMs[0].TriggeredAlarms)
			}
			if len(got.EnrichmentIssues) == 0 {
				t.Error("the failed read was not reported")
			}
		}
	}

	// Still unread ten minutes after the last good reading: unknown.
	provider.mu.Lock()
	provider.lastSnapshot.VMs[0].signalsReadAt = time.Now().Add(-unreadAlarmRetention)
	provider.mu.Unlock()
	if got := refresh(); len(got.VMs[0].TriggeredAlarms) != 0 || len(got.Hosts[0].TriggeredAlarms) == 0 {
		t.Errorf("after the limit: VM alarms %v, host alarms %v", got.VMs[0].TriggeredAlarms, got.Hosts[0].TriggeredAlarms)
	}
}

// What was read wins: an alarm that vCenter says is gone is not kept.
func TestKeepUnreadAlarmsPrefersWhatWasRead(t *testing.T) {
	alarm := []InventoryAlarm{{Alarm: "alarm-1", OverallStatus: "red"}}
	for name, tc := range map[string]struct {
		current InventoryVM
		want    int
	}{
		"read and cleared":     {InventoryVM{VM: "vm-1", OverallStatus: "green", signalsReadAt: time.Now()}, 0},
		"only the status read": {InventoryVM{VM: "vm-1", OverallStatus: "red"}, 1},
		"another VM":           {InventoryVM{VM: "vm-2"}, 0},
	} {
		previous := &InventorySnapshot{VMs: []InventoryVM{{VM: "vm-1", OverallStatus: "red", TriggeredAlarms: alarm, signalsReadAt: time.Now()}}}
		current := &InventorySnapshot{VMs: []InventoryVM{tc.current}}
		keepUnreadAlarms(current, previous)
		if got := current.VMs[0].TriggeredAlarms; len(got) != tc.want {
			t.Errorf("%s: alarms = %v, want %d", name, got, tc.want)
		}
	}
}
