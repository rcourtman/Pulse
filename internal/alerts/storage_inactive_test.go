package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Proxmox reports storage it cannot reach as enabled and not active.
func TestInactiveStorageAlertsOnlyWhenItWasActive(t *testing.T) {
	t.Parallel()
	seen := time.Now()
	row := func(status string) models.Storage {
		seen = seen.Add(10 * time.Second)
		return models.Storage{
			ID: "lab-pve1-nas", Name: "nas", Node: "pve1", Instance: "lab", Type: "nfs",
			Status: status, Enabled: status != "disabled", Active: status == "available", LastSeen: seen,
		}
	}
	open := func(m *Manager) bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.hasActiveAlertNoLock(canonicalConnectivityStateID("lab-pve1-nas"))
	}
	expect := func(t *testing.T, m *Manager, when string, want bool) {
		t.Helper()
		if got := open(m); got != want {
			t.Fatalf("%s: alert open = %t, want %t", when, got, want)
		}
	}
	check := func(m *Manager, times int, status string) {
		for range times {
			m.CheckStorage(row(status))
		}
	}

	t.Run("lost and back", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 1, "available")
		check(m, 1, "inactive")
		expect(t, m, "after one inactive poll", false)
		check(m, 1, "inactive")
		expect(t, m, "after two", true)
		check(m, 5, "available")
		expect(t, m, "after it came back", false)
	})
	t.Run("unmounted on purpose", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 10, "inactive")
		expect(t, m, "never seen active", false)
	})
	t.Run("one blip", func(t *testing.T) {
		m := newTestManager(t)
		for range 4 {
			check(m, 1, "available")
			check(m, 1, "inactive")
		}
		expect(t, m, "never twice in a row", false)
	})
	t.Run("row kept from an earlier poll", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 1, "available")
		kept := row("inactive")
		for range 5 {
			m.CheckStorage(kept)
		}
		expect(t, m, "one observation shown again", false)
	})
	t.Run("not meant for this node", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 1, "available")
		for range 5 {
			other := row("inactive")
			other.Nodes = []string{"pve2"}
			m.CheckStorage(other)
		}
		expect(t, m, "assigned to pve2", false)
	})
	t.Run("switched off in Proxmox", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 1, "available")
		check(m, 5, "disabled")
		expect(t, m, "disabled", false)
	})
	t.Run("alert restored after a restart", func(t *testing.T) {
		m := newTestManager(t)
		check(m, 1, "available")
		check(m, 2, "inactive")
		m.mu.Lock()
		clear(m.storageActivity)
		m.mu.Unlock()
		check(m, 10, "inactive")
		expect(t, m, "still inactive", true)
	})
}
