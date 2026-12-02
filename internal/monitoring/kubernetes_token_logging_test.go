package monitoring

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rs/zerolog"
)

type heldKubernetesTokenDiagnostic struct {
	message string
	entered chan struct{}
	release chan struct{}
}

func (w heldKubernetesTokenDiagnostic) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(w.message)) {
		select {
		case w.entered <- struct{}{}:
		default:
		}
		<-w.release
	}
	return len(p), nil
}

func TestKubernetesTokenDiagnosticsDoNotBlockMonitoring(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		remove        bool
	}{
		{"bind", "Bound Kubernetes agent token to agent identity", false},
		{"unbind", "Unbound Kubernetes agent token from removed cluster", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newKubernetesTestMonitor()
			m.config.PVEPollingInterval = 30 * time.Second
			m.config.PBSPollingInterval = 40 * time.Second
			m.taskQueue = NewTaskQueue()
			m.pveClients = map[string]PVEClientInterface{"fixture-ve": nil}
			m.pbsClients = map[string]*pbs.Client{"fixture-pbs": nil}

			token := config.APITokenRecord{ID: "fixture-token"}
			m.config.APITokens = []config.APITokenRecord{token}
			report := agentsk8s.Report{
				Cluster: agentsk8s.ClusterInfo{ID: "fixture-cluster"},
				Agent:   agentsk8s.AgentInfo{ID: "fixture-agent"},
			}
			if tc.remove {
				if _, err := m.ApplyKubernetesReport(report, &token); err != nil {
					t.Fatalf("seed Kubernetes report: %v", err)
				}
			}
			writer := heldKubernetesTokenDiagnostic{tc.message, make(chan struct{}, 1), make(chan struct{})}
			restore := setPackageTestLogOutput(t, writer, zerolog.DebugLevel)
			defer restore()

			actionDone := make(chan error, 1)
			go func() {
				if tc.remove {
					_, err := m.RemoveKubernetesCluster(report.Cluster.ID)
					actionDone <- err
				} else {
					_, err := m.ApplyKubernetesReport(report, &token)
					actionDone <- err
				}
			}()
			peersDone := make(chan error, 1)
			peersStarted := false
			released := false
			defer func() {
				if !released {
					close(writer.release)
					if err := <-actionDone; err != nil {
						t.Errorf("original action after releasing diagnostic: %v", err)
					}
				}
				if peersStarted {
					<-peersDone
				}
			}()

			select {
			case <-writer.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not reach the existing Debug diagnostic")
			}
			now := time.Now()
			peersStarted = true
			go func() {
				m.planScheduledPolls(t.Context(), now)
				_, err := m.ApplyKubernetesReport(agentsk8s.Report{
					Cluster: agentsk8s.ClusterInfo{ID: "peer-cluster"},
				}, nil)
				if err != nil {
					peersDone <- err
					return
				}
				m.mu.RLock()
				binding, bound := m.kubernetesTokenBindings[token.ID]
				_, removed := m.removedKubernetesClusters[report.Cluster.ID]
				m.mu.RUnlock()
				if bound == tc.remove || removed != tc.remove || (bound && binding != report.Agent.ID) {
					peersDone <- fmt.Errorf("token transition not committed: binding=%q bound=%t removed=%t", binding, bound, removed)
					return
				}
				peersDone <- nil
			}()
			select {
			case err := <-peersDone:
				peersStarted = false
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("peer poll planning or report application stalled behind the Kubernetes token diagnostic")
			}
			for _, want := range []ScheduledTask{
				{InstanceType: InstanceTypePVE, InstanceName: "fixture-ve", NextRun: now, Interval: 30 * time.Second},
				{InstanceType: InstanceTypePBS, InstanceName: "fixture-pbs", NextRun: now, Interval: 40 * time.Second},
			} {
				got, ok := m.taskQueue.Get(want.InstanceType, want.InstanceName)
				if !ok || !got.NextRun.Equal(want.NextRun) || got.Interval != want.Interval {
					t.Errorf("queued task = %+v (found %v), want %+v", got, ok, want)
				}
			}
			for _, cluster := range m.state.GetKubernetesClusters() {
				if cluster.ID == "peer-cluster" {
					close(writer.release)
					released = true
					if err := <-actionDone; err != nil {
						t.Fatalf("original action after releasing diagnostic: %v", err)
					}
					return
				}
			}
			t.Fatal("peer report returned without publishing its cluster")
		})
	}
}
