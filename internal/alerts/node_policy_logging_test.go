package alerts

import (
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestNodePolicyClearDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const (
		clearLog   = "Alert cleared"
		metricLog  = "Cleared node alert - all node alerts disabled"
		offlineLog = "Cleared offline alert - all node alerts disabled"
	)
	node := models.Node{ID: "pve-node", Name: "node1", Instance: "pve"}
	for _, message := range []string{clearLog, metricLog, offlineLog} {
		t.Run(message, func(t *testing.T) {
			m := newTestManager(t)
			start := time.Now().Add(-time.Minute)
			wantResolved := map[string]time.Time{
				canonicalMetricStateID(node.ID, "cpu"):  start,
				canonicalMetricStateID(node.ID, "disk"): start,
				canonicalConnectivityStateID(node.ID):   start,
			}
			const keep = "unrelated-active"
			m.mu.Lock()
			m.config.DisableAllNodes = true
			for id := range wantResolved {
				m.setActiveAlertNoLock(id, &Alert{ID: id, ResourceID: node.ID, StartTime: start})
			}
			m.setActiveAlertNoLock(keep, &Alert{ID: keep, ResourceID: keep, StartTime: start})
			m.mu.Unlock()

			resolved := make(chan string, len(wantResolved)+1)
			m.SetResolvedAlertCallback(func(a *ResolvedAlert) { resolved <- a.Alert.ID })
			peer := platformConnectionSnapshot("peer-pbs", "Peer PBS", ConnectionStateStale)
			// PVE connection alerts share the node policy disabled above.
			peer.Type = ConnectionTypePBS
			for range 2 {
				m.CheckConnection(peer)
			}

			count := captureTestLogs(t)
			entered, release, checkDone := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			go func() {
				defer close(checkDone)
				m.CheckNode(node)
			}()
			var peerDone chan struct{}
			unblock := sync.OnceFunc(func() {
				close(release)
				<-checkDone
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
			})
			defer unblock()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("node policy clear did not reach the diagnostic sink")
			}

			type snapshot struct {
				active   map[string]bool
				resolved map[string]time.Time
			}
			readback := make(chan snapshot, 1)
			peerDone = make(chan struct{})
			go func() {
				defer close(peerDone)
				m.CheckConnection(peer)
				got := snapshot{make(map[string]bool), make(map[string]time.Time)}
				for _, a := range m.GetActiveAlerts() {
					got.active[a.ResourceID] = true
				}
				for _, a := range m.GetRecentlyResolved() {
					got.resolved[a.ID] = a.StartTime
				}
				readback <- got
			}()
			select {
			case got := <-readback:
				if want := map[string]bool{keep: true, peer.ID: true}; !maps.Equal(got.active, want) {
					t.Errorf("active during held diagnostic = %v, want %v", got.active, want)
				}
				if !maps.EqualFunc(got.resolved, wantResolved, time.Time.Equal) {
					t.Errorf("resolved during held diagnostic = %v, want %v", got.resolved, wantResolved)
				}
			case <-time.After(time.Second):
				t.Fatal("peer alert evaluation or reads stalled behind node policy cleanup logging")
			}

			seen := make(map[string]bool)
			deadline := time.After(time.Second)
			for range wantResolved {
				select {
				case id := <-resolved:
					if _, ok := wantResolved[id]; !ok || seen[id] {
						t.Fatalf("unexpected or repeated resolution callback: %q", id)
					}
					seen[id] = true
				case <-deadline:
					t.Fatal("node resolution callbacks stalled behind a diagnostic")
				}
			}
			unblock()
			// The now-absent node alerts must not produce another clear on the next poll.
			m.CheckNode(node)
			for msg, want := range map[string]int{clearLog: 3, metricLog: 2, offlineLog: 1} {
				if got := count(zerolog.InfoLevel, msg); got != want {
					t.Errorf("%q count = %d, want %d", msg, got, want)
				}
			}
		})
	}
}
