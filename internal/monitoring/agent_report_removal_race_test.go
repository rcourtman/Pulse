package monitoring

import (
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

// waitForLifecycleWriter returns once a removal waits for the reports that hold
// the lifecycle lock.
func waitForLifecycleWriter(t *testing.T, m *Monitor) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !m.hostAgentLifecycleMu.TryRLock() {
			return
		}
		m.hostAgentLifecycleMu.RUnlock()
		runtime.Gosched()
	}
	t.Fatal("the removal did not wait for the report")
}

// waitForSecondApplyLockUser returns once a second caller wants the apply lock
// behind key, or once done reports true.
func waitForSecondApplyLockUser(t *testing.T, m *Monitor, key string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		m.hostReportApplyLocksMu.Lock()
		lock := m.hostReportApplyLocks[key]
		waiting := lock != nil && lock.refs == 2
		m.hostReportApplyLocksMu.Unlock()
		if waiting || done() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("nothing reached the apply lock %q", key)
}

func TestDockerReportInFlightDoesNotBringBackRemovedHost(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	dockerReport := func(at time.Time) agentsdocker.Report {
		return agentsdocker.Report{
			Agent:     agentsdocker.AgentInfo{ID: "removal-race-agent", Version: "6.1.1", IntervalSeconds: 30},
			Host:      agentsdocker.HostInfo{Hostname: "removal-race", MachineID: "removal-race-machine"},
			Timestamp: at,
		}
	}

	for _, tc := range []struct {
		name   string
		remove func(m *Monitor, dockerHostID string) error
	}{
		{"docker host removal", func(m *Monitor, dockerHostID string) error {
			_, err := m.RemoveDockerHost(dockerHostID)
			return err
		}},
		{"removal of the host agent beside it", func(m *Monitor, _ string) error {
			_, err := m.RemoveHostAgent(m.state.GetHosts()[0].ID)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newHostRemovalLifecycleMonitor(t, t.TempDir())
			m.removedDockerHosts = make(map[string]time.Time)
			m.dockerTokenBindings = make(map[string]string)
			m.metricsHistory = NewMetricsHistory(10, time.Hour)
			m.dockerMetadataStore = config.NewDockerMetadataStore(t.TempDir(), nil)

			if _, err := m.ApplyHostReport(agentshost.Report{
				Host:      agentshost.HostInfo{ID: "removal-race-machine", MachineID: "removal-race-machine", Hostname: "removal-race", Platform: "linux"},
				Agent:     agentshost.AgentInfo{ID: "removal-race-agent", Version: "6.1.1", Type: "unified"},
				Timestamp: now,
			}, nil); err != nil {
				t.Fatalf("host report: %v", err)
			}
			host, err := m.ApplyDockerReport(dockerReport(now), nil)
			if err != nil {
				t.Fatalf("first docker report: %v", err)
			}

			// Park the next report after it has passed the removal check.
			release := m.lockDockerReportApplication(host.ID)
			reported := make(chan struct{})
			go func() {
				defer close(reported)
				_, _ = m.ApplyDockerReport(dockerReport(now.Add(30*time.Second)), nil)
			}()
			waitForSecondApplyLockUser(t, m, "docker:"+host.ID, func() bool { return false })

			reportHoldsLifecycle := !m.hostAgentLifecycleMu.TryLock()
			if !reportHoldsLifecycle {
				m.hostAgentLifecycleMu.Unlock()
			}

			removed := make(chan struct{})
			var removeErr error
			go func() {
				defer close(removed)
				removeErr = tc.remove(m, host.ID)
			}()
			if reportHoldsLifecycle {
				waitForLifecycleWriter(t, m)
			} else {
				<-removed
			}
			release()
			<-reported
			<-removed

			if removeErr != nil {
				t.Fatalf("remove: %v", removeErr)
			}
			if hosts := m.state.GetDockerHosts(); len(hosts) != 0 {
				t.Fatalf("removed Docker host is listed again: %q", hosts[0].ID)
			}
			if _, err := m.ApplyDockerReport(dockerReport(now.Add(time.Minute)), nil); err == nil {
				t.Fatal("a later report from the removed Docker host was accepted")
			}
		})
	}
}

// parkedOwnerFS holds the first write until release closes.
type parkedOwnerFS struct {
	blockedGuestMetadataFS
	once sync.Once
}

func (f *parkedOwnerFS) WriteFile(p string, b []byte, mode os.FileMode) error {
	f.once.Do(func() {
		close(f.entered)
		<-f.release
	})
	return os.WriteFile(p, b, mode)
}

func TestKubernetesReportInFlightDoesNotBringBackRemovedCluster(t *testing.T) {
	t.Parallel()
	fs := &parkedOwnerFS{blockedGuestMetadataFS: blockedGuestMetadataFS{entered: make(chan struct{}), release: make(chan struct{})}}
	m := newKubernetesTestMonitor()
	m.kubernetesReportOwnerStore = config.NewKubernetesReportOwnerStore(t.TempDir(), fs)
	report := agentsk8s.Report{
		Agent:     agentsk8s.AgentInfo{ID: "removal-race-agent", IntervalSeconds: 30},
		Cluster:   agentsk8s.ClusterInfo{ID: "removal-race-cluster", Name: "removal-race"},
		Timestamp: time.Now().UTC(),
	}

	// The report is parked while it saves its owner, after the removal check.
	reported := make(chan struct{})
	go func() {
		defer close(reported)
		_, _ = m.ApplyKubernetesReport(report, nil)
	}()
	<-fs.entered

	removed := make(chan struct{})
	var removeErr error
	go func() {
		defer close(removed)
		_, removeErr = m.RemoveKubernetesCluster("removal-race-cluster")
	}()
	waitForSecondApplyLockUser(t, m, "kubernetes:removal-race-cluster", func() bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		_, blocked := m.removedKubernetesClusters["removal-race-cluster"]
		return blocked
	})
	close(fs.release)
	<-reported
	<-removed

	if removeErr != nil {
		t.Fatalf("remove: %v", removeErr)
	}
	if clusters := m.state.GetKubernetesClusters(); len(clusters) != 0 {
		t.Fatalf("removed Kubernetes cluster is listed again: %q", clusters[0].ID)
	}
	if _, err := m.ApplyKubernetesReport(report, nil); err == nil {
		t.Fatal("a later report from the removed Kubernetes cluster was accepted")
	}
}
