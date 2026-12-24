package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestVMMemoryAlertsIgnoreReadingsThatCountCache(t *testing.T) {
	t.Parallel()
	const guestID = "pve-1:node-1:101"
	stateID := canonicalMetricStateID(guestID, "memory")

	check := func(m *Manager, source, osName string, usage float64) {
		m.CheckGuest(models.VM{
			ID: guestID, VMID: 101, Name: "app", Node: "node-1", Instance: "pve-1", Status: "running", OSName: osName,
			Memory: models.Memory{Total: 20 << 30, Usage: usage, Observation: models.MemoryObservation{
				State: "current", Source: source, ObservedAt: time.Now().Add(-time.Second),
			}},
		}, "pve-1")
	}
	open := func(m *Manager) *Alert {
		m.mu.RLock()
		defer m.mu.RUnlock()
		alert, _ := m.getActiveAlertNoLock(stateID)
		return alert
	}
	newManager := func(t *testing.T) *Manager {
		m := newTestManager(t)
		disableTestTimeThresholds(m)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.GuestDefaults.Memory = &HysteresisThreshold{Trigger: 85, Clear: 80}
		m.mu.Unlock()
		return m
	}

	for _, tc := range []struct {
		source, osName string
		want           bool
	}{
		{"status-mem", "Ubuntu", false},
		{"status-mem", "", false},
		{"status-freemem", "", false},
		{"cluster-resources", "", false},
		{"derived-total-minus-used", "", false},
		{"status-mem", "Microsoft Windows Server 2022", true},
		{"guest-agent-meminfo", "Ubuntu", true},
		{"available-field", "", true},
		{"agent", "", true},
	} {
		t.Run(tc.source+"/"+tc.osName, func(t *testing.T) {
			m := newManager(t)
			check(m, tc.source, tc.osName, 96)
			if got := open(m) != nil; got != tc.want {
				t.Fatalf("alert open = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("container listing leaves cache out", func(t *testing.T) {
		m := newManager(t)
		m.CheckGuest(models.Container{
			ID: guestID, VMID: 101, Name: "app", Node: "node-1", Instance: "pve-1", Status: "running", Type: "lxc",
			Memory: models.Memory{Total: 20 << 30, Usage: 96, Observation: models.MemoryObservation{
				State: "current", Source: "cluster-resources", ObservedAt: time.Now().Add(-time.Second),
			}},
		}, "pve-1")
		if open(m) == nil {
			t.Fatal("a container short of memory raised no alert")
		}
	})

	t.Run("an alert raised from the guest's own figure outlives its agent for a day", func(t *testing.T) {
		m := newManager(t)
		now := time.Now()
		m.now = func() time.Time { return now }
		check(m, "guest-agent-meminfo", "", 96)
		check(m, "status-mem", "", 99)
		now = now.Add(23 * time.Hour)
		check(m, "status-mem", "", 99)
		if open(m) == nil {
			t.Fatal("alert closed although nothing showed the memory was freed")
		}
		// The guest's own figure starts the day again.
		check(m, "guest-agent-meminfo", "", 96)
		check(m, "status-mem", "", 99)
		now = now.Add(23 * time.Hour)
		// A dip that does not reach the clear level proves nothing either way.
		check(m, "status-mem", "", 82)
		if open(m) == nil {
			t.Fatal("alert closed soon after the guest confirmed it")
		}
		now = now.Add(time.Hour)
		check(m, "status-mem", "", 99)
		if open(m) != nil {
			t.Fatal("alert is stuck after its agent was removed")
		}
	})

	t.Run("low usage is a recovery even with cache included", func(t *testing.T) {
		m := newManager(t)
		check(m, "guest-agent-meminfo", "", 96)
		check(m, "status-mem", "", 60)
		if open(m) != nil {
			t.Fatal("alert stayed open although even usage with cache is low")
		}
	})

	t.Run("an alert an earlier version raised on cache is closed with its reason", func(t *testing.T) {
		m := newManager(t)
		now := time.Now()
		m.now = func() time.Time { return now }
		check(m, "guest-agent-meminfo", "", 96)
		m.mu.Lock()
		alert, _ := m.getActiveAlertNoLock(stateID)
		delete(alert.Metadata, guestMemoryReadingKey)
		m.mu.Unlock()
		check(m, "status-mem", "", 96)
		if open(m) == nil {
			t.Fatal("alert closed before the guest agent had time to answer")
		}
		now = now.Add(15 * time.Minute)
		check(m, "status-mem", "", 96)
		if open(m) != nil {
			t.Fatal("false alert from an earlier version is still open")
		}
		resolved := m.GetRecentlyResolved()
		if len(resolved) != 1 || resolved[0].Resolution == nil || resolved[0].Resolution.Reason != string(AlertResolutionReadingCountsCache) {
			t.Fatalf("close does not say why: %+v", resolved)
		}
	})

	t.Run("a missed agent read does not restart the wait before an alert", func(t *testing.T) {
		m := newManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{"guest": 1}
		m.config.MetricTimeThresholds = nil
		m.mu.Unlock()
		check(m, "guest-agent-meminfo", "", 90)
		time.Sleep(600 * time.Millisecond)
		check(m, "status-mem", "", 93)
		if open(m) != nil {
			t.Fatal("a reading that counts cache raised an alert")
		}
		time.Sleep(600 * time.Millisecond)
		check(m, "guest-agent-meminfo", "", 90)
		if open(m) == nil {
			t.Fatal("the missed read restarted the wait")
		}
	})

	t.Run("a user can choose to alert on readings that count cache", func(t *testing.T) {
		m := newManager(t)
		now := time.Now()
		m.now = func() time.Time { return now }
		include := func(on bool) {
			m.mu.Lock()
			m.config.VMMemoryAlertsIncludeCache = on
			m.mu.Unlock()
		}
		include(true)
		check(m, "status-mem", "", 96)
		if open(m) == nil {
			t.Fatal("no alert although readings with cache were allowed")
		}
		now = now.Add(48 * time.Hour)
		check(m, "status-mem", "", 97)
		if alert := open(m); alert == nil || alert.Value != 97 {
			t.Fatalf("alert closed or stopped updating while still allowed: %+v", alert)
		}
		include(false)
		check(m, "status-mem", "", 97)
		now = now.Add(15 * time.Minute)
		check(m, "status-mem", "", 97)
		if open(m) != nil {
			t.Fatal("alert stayed open after the choice was turned off")
		}
	})

	t.Run("rule filters follow the same choice", func(t *testing.T) {
		m := newManager(t)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.config.CustomRules = []CustomAlertRule{{
			Enabled: true,
			FilterConditions: FilterStack{LogicalOperator: "AND", Filters: []FilterCondition{
				{Type: "metric", Field: "memory", Operator: ">", Value: 90.0},
			}},
			Thresholds: ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 50, Clear: 45}},
		}}
		vm := models.VM{ID: guestID, Status: "running", Memory: models.Memory{Usage: 96, Observation: models.MemoryObservation{
			State: "current", Source: "status-mem", ObservedAt: time.Now().Add(-time.Second),
		}}}
		for on, want := range map[bool]float64{false: 85, true: 50} {
			m.config.VMMemoryAlertsIncludeCache = on
			if got := m.getGuestThresholds(vm, guestID).Memory.Trigger; got != want {
				t.Fatalf("include cache %v: trigger = %v, want %v", on, got, want)
			}
		}
	})
}
