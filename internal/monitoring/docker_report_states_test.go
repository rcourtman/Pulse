package monitoring

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func applyPodmanReport(t *testing.T, containers ...agentsdocker.Container) (*Monitor, models.DockerHost, map[string]unifiedresources.Resource) {
	t.Helper()
	monitor := newTestMonitor(t)
	report := supersedeTestReport("agent-podman", "6.12.0", time.Now().UTC())
	report.Host.Runtime = "podman"
	report.Containers = containers
	return applyStateReport(t, monitor, report)
}

func applyStateReport(t *testing.T, monitor *Monitor, report agentsdocker.Report) (*Monitor, models.DockerHost, map[string]unifiedresources.Resource) {
	t.Helper()
	host, err := monitor.ApplyDockerReport(report, &config.APITokenRecord{ID: "token-podman", CreatedAt: time.Now().UTC().Add(-time.Hour)})
	if err != nil {
		t.Fatalf("apply report: %v", err)
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(monitor.state.GetSnapshot())
	resources := make(map[string]unifiedresources.Resource)
	for _, resource := range registry.List() {
		if resource.Type == unifiedresources.ResourceTypeAppContainer {
			resources[resource.Name] = resource
		}
	}
	return monitor, host, resources
}

func TestApplyDockerReportKeepsPodmanDetails(t *testing.T) {
	_, host, resources := applyPodmanReport(t,
		agentsdocker.Container{ID: "c-web", Name: "web", State: "running", Podman: &agentsdocker.PodmanContainer{
			PodName: "shop", PodID: "pod-1", Infra: true,
			ComposeProject: "shop", ComposeService: "web", ComposeWorkdir: "/srv/shop", ComposeConfig: "abc",
			AutoUpdatePolicy: "registry", AutoUpdateRestart: "always", UserNS: "keep-id",
		}},
		agentsdocker.Container{ID: "c-plain", Name: "plain", State: "running"},
	)

	want := models.DockerPodmanContainer{
		PodName: "shop", PodID: "pod-1", Infra: true,
		ComposeProject: "shop", ComposeService: "web", ComposeWorkdir: "/srv/shop", ComposeConfigHash: "abc",
		AutoUpdatePolicy: "registry", AutoUpdateRestart: "always", UserNamespace: "keep-id",
	}
	if got := host.Containers[0].Podman; got == nil || *got != want {
		t.Fatalf("podman details = %+v, want %+v", got, want)
	}
	if host.Containers[1].Podman != nil {
		t.Fatalf("a container without podman details got %+v", host.Containers[1].Podman)
	}
	shown := resources["web"].Docker.Podman
	if shown == nil || shown.AutoUpdatePolicy != "registry" || shown.PodName != "shop" || !shown.Infra {
		t.Fatalf("resource podman details = %+v", shown)
	}
}

// Podman 4.9.3 answers "stopped", with the status "Exited (3) ...", for a
// container that ended without its cleanup running. Docker calls that exited.
func TestApplyDockerReportReadsPodmanStoppedAsExited(t *testing.T) {
	monitor, host, resources := applyPodmanReport(t,
		agentsdocker.Container{ID: "c-job", Name: "job", State: "stopped", Status: "Exited (3) 3 seconds ago", ExitCode: 3},
	)
	if got := host.Containers[0].State; got != "exited" {
		t.Fatalf("state = %q, want exited", got)
	}
	if got := resources["job"]; got.Status != unifiedresources.StatusOffline || got.Docker.ContainerState != "exited" {
		t.Fatalf("resource status = %q, container state = %q", got.Status, got.Docker.ContainerState)
	}

	monitor.alertManager.CheckDockerHost(host)
	requireDockerAlert(t, monitor, "docker-container-state", "Docker container 'job' exited with code 3")
}

func requireDockerAlert(t *testing.T, monitor *Monitor, alertType, message string) {
	t.Helper()
	var open []string
	for _, alert := range monitor.alertManager.GetActiveAlerts() {
		if alert.Type == alertType && alert.Message == message {
			return
		}
		open = append(open, alert.Type+": "+alert.Message)
	}
	t.Fatalf("no alert %q, open alerts: %q", message, open)
}

// Podman 4.9.3 keeps answering "stopping" for a container whose "podman stop"
// was interrupted, and no longer lets anyone read its usage.
func TestApplyDockerReportAlertsWhenPodmanContainerIsStuckStopping(t *testing.T) {
	monitor, host, _ := applyPodmanReport(t,
		agentsdocker.Container{ID: "c-stuck", Name: "stuck", State: "stopping", Status: "Stopping"},
	)
	monitor.alertManager.CheckDockerHost(host)
	requireDockerAlert(t, monitor, "docker-container-state", "Docker container 'stuck' is stopping")
}

// The typed helper and the check inside Proxmox containers only see the
// container list, where the status is the one place that has the exit code and
// the health check's result.
func TestApplyDockerReportReadsExitCodeAndHealthFromListStatus(t *testing.T) {
	started := time.Now().Add(-time.Hour)
	monitor, host, resources := applyPodmanReport(t,
		agentsdocker.Container{ID: "c-killed", Name: "killed", State: "exited", Status: "Exited (137) 4 minutes ago"},
		agentsdocker.Container{ID: "c-sick", Name: "sick", State: "running", Status: "Up 7 minutes (unhealthy)"},
		agentsdocker.Container{ID: "c-well", Name: "well", State: "running", Status: "Up 7 minutes (healthy)"},
		agentsdocker.Container{ID: "c-new", Name: "new", State: "running", Status: "Up 2 seconds (health: starting)"},
		agentsdocker.Container{ID: "c-none", Name: "none", State: "running", Status: "Up 7 minutes"},
		agentsdocker.Container{ID: "c-paused", Name: "paused", State: "paused", Status: "Up 7 minutes (Paused)"},
		// Inspected: the details win over a status line read a moment earlier.
		agentsdocker.Container{ID: "c-read", Name: "read", State: "running", Status: "Up 7 minutes (unhealthy)", StartedAt: &started},
	)
	for i, health := range []string{"", "unhealthy", "healthy", "starting", "", "", ""} {
		if container := host.Containers[i]; container.Health != health {
			t.Errorf("%s health = %q, want %q", container.Name, container.Health, health)
		}
	}
	if got := resources["killed"].Docker.ExitCode; got != 137 {
		t.Fatalf("exit code = %d, want 137", got)
	}
	monitor.alertManager.CheckDockerHost(host)
	requireDockerAlert(t, monitor, "docker-container-state", "Docker container 'killed' exited with code 137")
	requireDockerAlert(t, monitor, "docker-container-health", "Docker container 'sick' health is unhealthy")
}

func summaryReport(at time.Time) agentsdocker.Report {
	report := supersedeTestReport("agent-podman", "6.12.0", at)
	report.Host.CollectionMode = agentsdocker.CollectionModeTypedHelperSummary
	report.Containers = []agentsdocker.Container{
		{ID: "c-web", Name: "web", State: "running", Status: "Up 2 hours"},
		{ID: "c-dead", Name: "dead", State: "exited", Status: "Exited (1) 2 hours ago"},
	}
	return report
}

// A summary has no usage. It must not read as a container using no CPU.
func TestApplyDockerReportSummaryHasNoContainerUsage(t *testing.T) {
	monitor := newTestMonitor(t)
	_, host, resources := applyStateReport(t, monitor, summaryReport(time.Now().UTC()))
	if metrics := resources["web"].Metrics; metrics != nil && metrics.CPU != nil {
		t.Errorf("container CPU = %+v, want none", *metrics.CPU)
	}
	key := "docker:" + unifiedresources.DockerContainerMetricID(host.ID, "c-web")
	for _, metric := range []string{"cpu", "memory", "netin"} {
		if points := monitor.metricsHistory.GetGuestMetrics(key, metric, time.Hour); len(points) != 0 {
			t.Errorf("%s history = %+v, want none", metric, points)
		}
	}
}

// When Docker stops answering the helper, the agent keeps reporting without an
// inventory. The host is reachable, but its containers were last seen earlier.
func TestApplyDockerReportWithoutInventoryLeavesContainersStale(t *testing.T) {
	monitor := newTestMonitor(t)
	applyStateReport(t, monitor, summaryReport(time.Now().UTC().Add(-time.Second)))
	host, ok := monitor.GetDockerHost("agent-podman")
	if !ok {
		t.Fatal("no host after the first report")
	}
	host.InventoryObservedAt = time.Now().UTC().Add(-10 * time.Minute)
	monitor.state.UpsertDockerHost(host)

	incomplete := false
	report := summaryReport(time.Now().UTC())
	report.InventoryComplete, report.Containers = &incomplete, nil
	applyStateReport(t, monitor, report)

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(monitor.state.GetSnapshot())
	registry.MarkStale(time.Now(), nil)
	for _, resource := range registry.List() {
		status := resource.SourceStatus[unifiedresources.SourceDocker].Status
		switch resource.Type {
		case unifiedresources.ResourceTypeAgent:
			if status != "online" {
				t.Errorf("host source = %q, want online", status)
			}
		case unifiedresources.ResourceTypeAppContainer:
			if status != "stale" || resource.Status == unifiedresources.StatusOnline {
				t.Errorf("%s source = %q, status = %q, want stale", resource.Name, status, resource.Status)
			}
		}
	}
}

func TestApplyDockerReportWithoutInventoryHoldsContainerAlerts(t *testing.T) {
	monitor := newTestMonitor(t)
	dataDir := t.TempDir()
	monitor.alertManager.Stop()
	monitor.alertManager = alerts.NewManagerWithDataDir(dataDir)
	_, host, _ := applyStateReport(t, monitor, summaryReport(time.Now().UTC().Add(-time.Second)))
	monitor.alertManager.CheckDockerHost(host)
	requireDockerAlert(t, monitor, "docker-container-state", "Docker container 'dead' exited with code 1")

	incomplete := false
	report := summaryReport(time.Now().UTC())
	report.InventoryComplete, report.Containers = &incomplete, nil
	applyStateReport(t, monitor, report)
	// Held times are kept in the saved alerts, not in the ones Pulse shows.
	if err := monitor.alertManager.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "alerts", "active-alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "docker-container-state") || !strings.Contains(string(raw), `"heldAt"`) {
		t.Fatalf("the open alert of an unread container is not held: %s", raw)
	}
}
