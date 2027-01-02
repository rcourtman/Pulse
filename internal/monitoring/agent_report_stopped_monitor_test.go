package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func newDeletableTenant(t *testing.T, orgID string) (*config.MultiTenantPersistence, *MultiTenantMonitor, *Monitor) {
	t.Helper()
	mtp, p := newTestTenantPersistence(t)
	if err := mtp.SaveOrganization(&models.Organization{ID: orgID, DisplayName: orgID}); err != nil {
		t.Fatal(err)
	}
	manager := NewMultiTenantMonitor(&config.Config{DataPath: p.GetConfigDir()}, mtp, nil)
	t.Cleanup(manager.Stop)
	monitor, err := manager.GetMonitor(orgID)
	if err != nil {
		t.Fatalf("GetMonitor: %v", err)
	}
	return mtp, manager, monitor
}

func stoppedMonitorDockerReport(at time.Time) agentsdocker.Report {
	return agentsdocker.Report{
		Agent:     agentsdocker.AgentInfo{ID: "late-docker", IntervalSeconds: 30},
		Host:      agentsdocker.HostInfo{Hostname: "late-docker", MachineID: "late-docker-machine"},
		Timestamp: at,
	}
}

// A request can resolve the organization's monitor just before the
// organization is deleted, and apply its report just after.
func TestAgentReportAfterTenantDeletionLeavesNothingBehind(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name  string
		apply func(m *Monitor) error
	}{
		{"host", func(m *Monitor) error {
			_, err := m.ApplyHostReport(agentshost.Report{
				Host:      agentshost.HostInfo{ID: "late-host", MachineID: "late-host", Hostname: "late-host", Platform: "linux"},
				Agent:     agentshost.AgentInfo{ID: "late-host"},
				Timestamp: now,
			}, nil)
			return err
		}},
		{"docker", func(m *Monitor) error {
			_, err := m.ApplyDockerReport(stoppedMonitorDockerReport(now), nil)
			return err
		}},
		{"kubernetes", func(m *Monitor) error {
			_, err := m.ApplyKubernetesReport(agentsk8s.Report{
				Agent:     agentsk8s.AgentInfo{ID: "late-cluster"},
				Cluster:   agentsk8s.ClusterInfo{ID: "late-cluster"},
				Timestamp: now,
			}, nil)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mtp, manager, monitor := newDeletableTenant(t, "leaving")
			if err := manager.BeginTenantDeletion("leaving"); err != nil {
				t.Fatalf("BeginTenantDeletion: %v", err)
			}
			if err := mtp.DeleteOrganization("leaving"); err != nil {
				t.Fatalf("DeleteOrganization: %v", err)
			}
			manager.FinishTenantDeletion("leaving")

			if err := tc.apply(monitor); err == nil {
				t.Error("a stopped monitor accepted a report that nobody will see")
			}
			if mtp.OrgExists("leaving") {
				t.Error("the report brought the deleted organization back")
			}
		})
	}
}

func TestTenantDeletionWaitsForAgentReportInFlight(t *testing.T) {
	previous := tenantDeletionShutdownTimeout
	tenantDeletionShutdownTimeout = 20 * time.Millisecond
	t.Cleanup(func() { tenantDeletionShutdownTimeout = previous })

	mtp, manager, monitor := newDeletableTenant(t, "leaving")
	release := monitor.lockDockerReportApplication("late-docker")
	reported := make(chan struct{})
	go func() {
		defer close(reported)
		_, _ = monitor.ApplyDockerReport(stoppedMonitorDockerReport(time.Now().UTC()), nil)
	}()
	waitForSecondApplyLockUser(t, monitor, "docker:late-docker", func() bool { return false })

	err := manager.BeginTenantDeletion("leaving")
	release()
	<-reported
	if err == nil {
		t.Fatal("deletion went on while a report could still write to the organization's files")
	}

	tenantDeletionShutdownTimeout = previous
	if err := manager.BeginTenantDeletion("leaving"); err != nil {
		t.Fatalf("deletion after the report finished: %v", err)
	}
	if err := mtp.DeleteOrganization("leaving"); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}
	manager.FinishTenantDeletion("leaving")
	if mtp.OrgExists("leaving") {
		t.Fatal("the deleted organization is still there")
	}
}
