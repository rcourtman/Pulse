package monitoring

import (
	"slices"
	"strings"
	"testing"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// An interface that loses its address is reported without counters, or not at
// all, and a failed read leaves out the disks. Their counts since boot must not
// be recorded as one interval's traffic when they come back.
func TestHostRatesDoNotSpikeWhenCountersReturn(t *testing.T) {
	for _, tc := range []struct {
		name string
		lose func(*agentshost.Report)
	}{
		{"interface and disks left out", func(r *agentshost.Report) {
			r.Network, r.DiskIO = nil, nil
		}},
		{"interface listed without counters", func(r *agentshost.Report) {
			down := false
			r.Network[0] = agentshost.NetworkInterface{Name: r.Network[0].Name, LinkUp: &down}
			r.DiskIO = nil
		}},
		{"another interface stays", func(r *agentshost.Report) {
			r.Network, r.DiskIO = r.Network[1:], nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := newCounterClockAgent(time.Now().Add(-time.Hour))
			m := newCounterClockHostMonitor(t)
			var hostID string
			for slot := range 5 {
				r := agent.hostReport("stream-a", uint64(slot+1), slot, agent.collectedAt(slot))
				if tc.name == "another interface stays" {
					r.Network = append(r.Network, agentshost.NetworkInterface{Name: "idle0", Addresses: []string{"192.0.2.9/24"}, RXBytes: 5, TXBytes: 5})
				}
				if slot == 2 {
					tc.lose(&r)
				}
				host := applyCounterClockHost(t, m, r)
				hostID = host.ID
				if slot > 2 {
					wantHostTrueRates(t, "after the counters returned", host)
				}
			}
			history := counterClockHistory(m, hostID)
			for series, want := range map[string]float64{
				"agent netin":    counterClockNetInPerSecond,
				"agent netout":   counterClockNetOutPerSecond,
				"agent diskread": counterClockReadPerSecond,
			} {
				if got := slices.Max(history[series]); got > want*1.001 {
					t.Errorf("%s history = %.0f, want no point above %.0f", series, history[series], want)
				}
			}
		})
	}
}

// A bridge or bond port that has an address is listed with it but without
// counters, because its traffic is counted on the bridge. When the bridge goes
// away the port reports its count since boot, which is not one interval's traffic.
func TestHostRatesDoNotSpikeWhenAPortLeavesItsBridge(t *testing.T) {
	agent := newCounterClockAgent(time.Now().Add(-time.Hour))
	m := newCounterClockHostMonitor(t)
	var hostID string
	for slot := range 6 {
		r := agent.hostReport("stream-a", uint64(slot+1), slot, agent.collectedAt(slot))
		r.Network[0].Addresses = []string{"fe80::1/64"}
		if slot < 3 {
			bridge := r.Network[0]
			bridge.Name = "vmbr0"
			r.Network[0].RXBytes, r.Network[0].TXBytes = 0, 0
			r.Network = append(r.Network, bridge)
		}
		// Hundreds of container ports must not each take a rate series.
		for _, name := range []string{"veth1", "veth2", "veth3"} {
			r.Network = append(r.Network, agentshost.NetworkInterface{Name: name, Addresses: []string{"fe80::2/64"}})
		}
		hostID = applyCounterClockHost(t, m, r).ID
	}
	history := counterClockHistory(m, hostID)
	for series, want := range map[string]float64{"agent netin": counterClockNetInPerSecond, "agent netout": counterClockNetOutPerSecond} {
		// Slot 0 has no interval, and slot 3 is the port's first reading.
		if got := history[series]; !slices.Equal(got, []float64{want, want, want, want}) {
			t.Errorf("%s history = %.0f, want four points of %.0f", series, got, want)
		}
	}
	for key := range m.rateTracker.history {
		if strings.Contains(key, "veth") {
			t.Errorf("rate series %q kept for a port without counters", key)
		}
	}
}

// Removing a disk from the agent's exclusions puts it in the next reports with
// its count since boot, which must not enter the host's total as one interval.
func TestHostDiskRatesDoNotSpikeWhenADiskJoinsTheReport(t *testing.T) {
	agent := newCounterClockAgent(time.Now().Add(-time.Hour))
	m := newCounterClockHostMonitor(t)
	var hostID string
	for slot := range 5 {
		r := agent.hostReport("stream-a", uint64(slot+1), slot, agent.collectedAt(slot))
		if slot >= 2 {
			joined := r.DiskIO[0]
			joined.Device = "sdb"
			r.DiskIO = append(r.DiskIO, joined)
		}
		hostID = applyCounterClockHost(t, m, r).ID
	}
	history := counterClockHistory(m, hostID)
	for series, want := range map[string]float64{"agent diskread": counterClockReadPerSecond, "agent diskwrite": counterClockWritePerSecond} {
		if got := history[series]; !slices.Equal(got, []float64{want, want, 2 * want, 2 * want}) {
			t.Errorf("%s history = %.0f, want %.0f and twice that from the joined disk's second reading", series, got, want)
		}
	}
}
