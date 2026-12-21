package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/onboarding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/testutil"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestMSPOnboardingAcceptedReports(t *testing.T) {
	testutil.SetMockMode(t, false)
	t.Setenv("PULSE_PROVIDER_HOSTED", "true")
	t.Setenv("PULSE_TENANT_ID", "client")
	t.Setenv("PULSE_TELEMETRY", "true")
	t.Setenv(onboarding.UntilEnv, time.Now().Add(time.Hour).Format(time.RFC3339Nano))
	for _, kind := range []string{"host", "docker", "kubernetes"} {
		t.Run(kind, func(t *testing.T) {
			m := newTestMonitor(t)
			m.SetOrgID("client")
			dir := t.TempDir()
			t.Setenv("PULSE_DATA_DIR", dir)
			token := &config.APITokenRecord{ID: "fixture-token"}
			if _, err := m.ApplyHostReport(agentshost.Report{}, token); err == nil {
				t.Fatal("empty host report accepted")
			}
			if e, err := onboarding.Read(dir); err != nil || !e.First.IsZero() {
				t.Fatalf("invalid report counted: %v %v", e, err)
			}
			before := time.Now()
			skew := before.Add(-time.Hour)
			var err error
			switch kind {
			case "host":
				_, err = m.ApplyHostReport(agentshost.Report{Agent: agentshost.AgentInfo{ID: "agent"}, Host: agentshost.HostInfo{ID: "machine", Hostname: "private"}, Timestamp: skew}, token)
			case "docker":
				_, err = m.ApplyDockerReport(agentsdocker.Report{Agent: agentsdocker.AgentInfo{ID: "agent"}, Host: agentsdocker.HostInfo{Hostname: "private", MachineID: "machine", DockerVersion: "27.0.0"}, Timestamp: skew}, token)
			case "kubernetes":
				m = newKubernetesTestMonitor()
				m.SetOrgID("client")
				_, err = m.ApplyKubernetesReport(agentsk8s.Report{Agent: agentsk8s.AgentInfo{ID: "agent"}, Cluster: agentsk8s.ClusterInfo{ID: "cluster", Name: "private"}, Timestamp: skew}, token)
			}
			if err != nil {
				t.Fatal(err)
			}
			e, err := onboarding.Read(dir)
			if err != nil || e.First.Before(before) || e.First.After(time.Now()) || !e.AfterWeek.IsZero() {
				t.Fatalf("receipt: %v %v", e, err)
			}
		})
	}
}
