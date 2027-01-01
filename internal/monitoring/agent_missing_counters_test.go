package monitoring

import (
	"slices"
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
