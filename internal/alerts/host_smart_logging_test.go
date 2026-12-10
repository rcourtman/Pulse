package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestHostSMARTCleanupDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	for _, scenario := range []string{"departure", "node-ownership", "disabled-rule-on-empty-report"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSMARTLifecycleFixture(t)
			// Only SMART risk clears should reach the gated log: the fixture
			// normally also opens a separate temperature alert for this disk.
			tempID := canonicalMetricStateID(hostDiskTemperatureResourceID(f.host.ID, "/dev/sda"), "diskTemperature")
			if !f.m.ClearAlert(tempID) {
				t.Fatal("fixture did not open an independent temperature alert")
			}
			wantResolved := []string{f.healthID, f.wearID}
			switch scenario {
			case "departure":
				f.host.Sensors.SMART = []models.HostDiskSMART{f.host.Sensors.SMART[1]}
				for range hostSMARTRiskAbsenceConfirmations - 1 {
					f.m.CheckHost(f.host)
					f.held(t)
				}
			case "node-ownership":
				f.host.LinkedNodeID = "fixture-pve-node"
				f.host.Sensors.SMART = nil
			case "disabled-rule-on-empty-report":
				// Exercise cleanup from the report, not config-save reconciliation.
				off, zero := 0, int64(0)
				f.m.mu.Lock()
				f.m.config.AgentDefaults.SMARTHealthFailure = &off
				f.m.config.AgentDefaults.SMARTPending = &zero
				f.m.mu.Unlock()
				f.host.Sensors.SMART = nil
				wantResolved = wantResolved[:1]
			}

			peer := platformConnectionSnapshot("independent-pve", "Independent PVE", ConnectionStateStale)
			for range 2 {
				f.m.CheckConnection(peer)
			}
			const message = "Alert cleared"
			count := captureTestLogs(t)
			entered, release, reportDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var first sync.Once
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == message {
					first.Do(func() { close(entered) })
					<-release
				}
			}
			testLogCapture.mu.Unlock()
			go func() {
				defer close(reportDone)
				f.m.CheckHost(f.host)
			}()
			defer func() {
				close(release)
				<-reportDone
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != len(wantResolved) {
					t.Errorf("clear diagnostics = %d, want %d", got, len(wantResolved))
				}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("SMART cleanup did not reach its clear diagnostic")
			}

			progress := make(chan []Alert, 1)
			go func() {
				f.m.CheckConnection(peer)
				progress <- f.m.GetActiveAlerts()
			}()
			select {
			case active := <-progress:
				peerActive, healthActive, wearActive := false, false, false
				for _, alert := range active {
					peerActive = peerActive || alert.ResourceID == peer.ID
					healthActive = healthActive || alert.ID == f.healthID
					wearActive = wearActive || alert.ID == f.wearID
				}
				if !peerActive || healthActive || wearActive != (len(wantResolved) == 1) {
					t.Fatalf("while log blocked: peer=%t health=%t wear=%t; want peer=true, health=false, wear=%t",
						peerActive, healthActive, wearActive, len(wantResolved) == 1)
				}
			case <-time.After(time.Second):
				t.Cleanup(func() { <-progress })
				t.Fatal("SMART clear diagnostic blocked unrelated connection evaluation or alert read")
			}
			f.resolved(t, wantResolved...)
		})
	}
}
