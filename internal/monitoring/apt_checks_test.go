package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestAPTCheckStateAcrossUpgrade(t *testing.T) {
	var report agentshost.Report
	report.Agent.Version = "current"
	report.Host.MachineID = "one"
	assert := func(prior models.Host, want string) {
		t.Helper()
		if got := aptCheckState(report, prior); got != want {
			t.Fatalf("prior %q, got %q, want %q", prior.APTCheckState, got, want)
		}
	}
	assert(models.Host{}, "")
	report.Host.PackageUpdates = &agentshost.PackageUpdateStatus{Manager: "apt", Supported: true, CheckedAt: time.Now()}
	assert(models.Host{}, "automatic") // A successful zero is still a report.
	report.Host.PackageUpdates.Error = "failed"
	assert(models.Host{}, "")
	report.Host.PackageUpdates = nil
	report.Host.APTChecksEnabled = new(false)
	assert(models.Host{}, "disabled")
	assert(models.Host{AgentVersion: "old"}, "disabled-after-upgrade")
	assert(models.Host{APTCheckState: "automatic", MachineID: "two"}, "disabled")
	assert(models.Host{APTCheckState: "automatic", IdentityConflict: &models.HostIdentityConflict{}}, "disabled")
	assert(models.Host{APTCheckState: "automatic", MachineID: "one"}, "disabled-after-upgrade")
	prior := hostFromContinuityEntry(config.HostContinuityEntry{MachineID: "one", APTCheckState: "disabled-after-upgrade"})
	assert(prior, "disabled-after-upgrade")
	report.Host.APTChecksEnabled = new(true)
	assert(prior, "enabled")
	report.Host.APTChecksEnabled = new(false)
	report.Agent.UpdatedFrom = "old"
	assert(models.Host{}, "disabled-after-upgrade")
	for _, state := range []string{"enabled", "disabled"} {
		assert(models.Host{APTCheckState: state, AgentVersion: "old"}, "disabled")
	}
}
