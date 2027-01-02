package monitoring

import (
	"context"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A gateway that stops answering keeps its last figures and their time, so
// they can be shown as old. Without them its mail queue read as 0.
func TestPMGOutageKeepsLastReading(t *testing.T) {
	t.Parallel()
	m := pmgScopeMonitor(allPMGScope())
	f := &pmgScopeFixture{calls: map[string]int{}}
	m.pollPMGInstance(context.Background(), "gateway", f)
	good := m.state.GetSnapshot().PMGInstances[0]
	if good.Status != "online" || len(good.Nodes) == 0 || good.MailStats == nil || good.Quarantine == nil {
		t.Fatalf("first poll = %+v", good)
	}

	f.fail = "version"
	for range 2 {
		m.pollPMGInstance(context.Background(), "gateway", f)
	}
	lost := m.state.GetSnapshot().PMGInstances[0]
	if lost.Status != "offline" || lost.ConnectionHealth != "unhealthy" {
		t.Errorf("status = %s/%s, want offline/unhealthy", lost.Status, lost.ConnectionHealth)
	}
	lost.Status, lost.ConnectionHealth = good.Status, good.ConnectionHealth
	if !reflect.DeepEqual(lost, good) {
		t.Errorf("outage changed the last reading:\n got %+v\nwant %+v", lost, good)
	}
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(m.state.GetSnapshot())
	if views := adapter.PMGInstances(); len(views) != 1 || views[0].Status() != unifiedresources.StatusOffline {
		t.Errorf("gateway resource = %+v, want one that is offline", views)
	}

	f.fail = ""
	m.pollPMGInstance(context.Background(), "gateway", f)
	if back := m.state.GetSnapshot().PMGInstances[0]; back.Status != "online" || !back.LastSeen.After(good.LastSeen) {
		t.Errorf("recovered gateway = %s, read at %s", back.Status, back.LastSeen)
	}
}
