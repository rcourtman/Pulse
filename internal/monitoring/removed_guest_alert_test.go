package monitoring

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func activeAlertsByResource(m *Monitor) map[string]alerts.Alert {
	active := make(map[string]alerts.Alert)
	for _, alert := range m.alertManager.GetActiveAlerts() {
		active[alert.ResourceID] = alert
	}
	return active
}

func assertAlertResources(t *testing.T, when string, m *Monitor, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(activeAlertsByResource(m)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s: alerts = %v, want %v", when, got, want)
	}
}

// Four stopped guests with a powered-off alert each: 101 (VM) and 102, 103
// (containers) on node a, 104 (VM) on node b.
func newStoppedGuestAlerts(t *testing.T) (*Monitor, *guestRetentionClient, func([]proxmox.Node, map[string]string)) {
	t.Helper()
	m, c, poll := newGuestRetentionPoll(t)
	c.rows = []proxmox.ClusterResource{
		{Node: "a", Type: "qemu", VMID: 101, Status: "stopped"},
		{Node: "a", Type: "lxc", VMID: 102, Status: "stopped"},
		{Node: "a", Type: "lxc", VMID: 103, Status: "stopped"},
		{Node: "b", Type: "qemu", VMID: 104, Status: "stopped"},
	}
	nodes, effective := guestAlertNodes("online")
	poll(nodes, effective)
	poll(nodes, effective)
	assertAlertResources(t, "stopped guests", m, "lab:a:101", "lab:a:102", "lab:a:103", "lab:b:104")
	return m, c, poll
}

func guestAlertNodes(statusB string) ([]proxmox.Node, map[string]string) {
	return []proxmox.Node{{Node: "a", Status: "online"}, {Node: "b", Status: statusB}},
		map[string]string{"a": "online", "b": statusB}
}

// Stopping a guest and then deleting it is the ordinary way to retire one. Its
// powered-off alert must end with it, as a recovery.
func TestDeletedGuestResolvesItsAlert(t *testing.T) {
	m, c, poll := newStoppedGuestAlerts(t)
	resolved := make(chan string, 8)
	m.alertManager.SetResolvedAlertCallback(func(r *alerts.ResolvedAlert) { resolved <- r.Alert.ResourceID })

	// 101 and 102 are deleted, and node b goes offline and takes its guest along.
	c.rows = []proxmox.ClusterResource{{Node: "a", Type: "lxc", VMID: 103, Status: "stopped"}}
	poll(guestAlertNodes("offline"))
	assertAlertResources(t, "after deleting 101 and 102", m, "lab:a:103", "lab:b:104")
	got := map[string]bool{}
	for range 2 {
		select {
		case id := <-resolved:
			got[id] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("recoveries = %v, want both deleted guests", got)
		}
	}
	if !got["lab:a:101"] || !got["lab:a:102"] {
		t.Fatalf("recoveries = %v, want 101 and 102", got)
	}
}

func TestMovedGuestKeepsItsAlert(t *testing.T) {
	m, c, poll := newStoppedGuestAlerts(t)
	before := activeAlertsByResource(m)["lab:a:101"]
	c.rows[0].Node = "b"
	poll(guestAlertNodes("online"))
	assertAlertResources(t, "after moving 101 to node b", m, "lab:b:101", "lab:a:102", "lab:a:103", "lab:b:104")
	if after := activeAlertsByResource(m)["lab:b:101"]; !after.StartTime.Equal(before.StartTime) {
		t.Fatal("the moved guest's alert was closed and raised again")
	}
}

// Without VM.Audit, Proxmox answers successfully with no guests at all.
func TestEmptyGuestInventoryClosesNoAlerts(t *testing.T) {
	m, c, poll := newStoppedGuestAlerts(t)
	c.rows = nil
	poll(guestAlertNodes("online"))
	poll(guestAlertNodes("online"))
	assertAlertResources(t, "after an empty inventory", m, "lab:a:101", "lab:a:102", "lab:a:103", "lab:b:104")
}

// When cluster/resources fails, guests are listed node by node. A node whose
// own listing fails while it is online says nothing about its guests.
func TestFailedNodeListingClosesNoGuestAlerts(t *testing.T) {
	m, c, poll := newStoppedGuestAlerts(t)
	c.fallback, c.allowEmptyContainers = true, true
	c.failedNodes["a"] = true
	c.vmsByNode["b"] = []proxmox.VM{{VMID: 104, Status: "stopped"}}
	poll(guestAlertNodes("online"))
	poll(guestAlertNodes("online"))
	assertAlertResources(t, "after a failed node listing", m, "lab:a:101", "lab:a:102", "lab:a:103", "lab:b:104")
}
