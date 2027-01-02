package monitoring

import (
	"testing"
	"testing/synctest"
	"time"
)

// "Alert when CPU stays high for five minutes" must not fire on the first
// reading after a server was unreachable for longer than that: nobody measured
// anything in between, and a server that has just booted is busy.
func TestGapTimeUnreachableDoesNotCountTowardAnAlertDelay(t *testing.T) {
	const delay, step = 5 * time.Minute, 10 * time.Second
	synctest.Test(t, func(t *testing.T) {
		p := newGapPVEPair(t)
		alertConfig := p.alertManager.GetConfig()
		alertConfig.TimeThresholds = map[string]int{"node": int(delay.Seconds()), "guest": int(delay.Seconds())}
		alertConfig.MetricTimeThresholds = nil
		p.alertManager.UpdateConfig(alertConfig)
		office := p.servers["office"]
		office.nodes[0].CPU = 0.99
		office.guests[0].Status, office.guests[0].CPU, office.guests[0].MaxCPU = "running", 0.99, 2
		pollFor := func(duration time.Duration) {
			for range duration / step {
				time.Sleep(step)
				p.poll(t)
			}
		}

		pollFor(2 * time.Minute)
		office.unreachable = true
		pollFor(2 * delay)
		office.unreachable = false
		pollFor(step)
		gapAssertAlerts(t, "first reading after the outage", p.Monitor, "home:pve:100")

		pollFor(delay + step)
		gapAssertAlerts(t, "CPU high for the whole delay", p.Monitor, "home:pve:100", "office-pve", "office:pve:100")
	})
}
