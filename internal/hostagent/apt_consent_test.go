package hostagent

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
	gohost "github.com/shirou/gopsutil/v4/host"
)

func TestAPTConsentAcrossUpgradeAndRevocation(t *testing.T) {
	dir := t.TempDir()
	previous := "older-agent"
	for _, step := range []struct {
		name              string
		consent, commands bool
	}{
		{"upgrade with commands off", false, false},
		{"commands alone", false, true},
		{"explicit permission", true, false},
		{"revoked on restart", false, false},
	} {
		t.Run(step.name, func(t *testing.T) {
			agent, err := New(Config{
				StateDir: dir, APIToken: "fixture", UpdatedFromVersion: &previous, AgentVersion: "dev",
				EnableCommands: step.commands, EnableAPTUpdateChecks: step.consent, RunOnce: true,
				LogLevel: zerolog.Disabled,
				Collector: &mockCollector{hostInfoFn: func(context.Context) (*gohost.InfoStat, error) {
					return &gohost.InfoStat{HostID: "fixture", Hostname: "apt-host", Platform: "debian"}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { agent.stopCommandClient(true) })
			if (agent.packageUpdates != nil) != step.consent || agent.cfg.packageUpdates != nil || agent.storageCleanup == nil {
				t.Fatal("unexpected report, command or cache inspection authority")
			}
			if !step.consent && (agent.beginPackageUpdateInspection(context.Background()) != nil || agent.currentPackageUpdateStatus(context.Background()) != nil) {
				t.Fatal("unapproved collection started")
			}
			var calls atomic.Int32
			if step.consent {
				manager := agent.packageUpdates.(*packageUpdateInspector).manager
				if (manager.aptMetadata != nil) != allowAPTMetadata("dev", true) {
					t.Fatal("unexpected metadata inspection authority")
				}
				if manager.aptMetadata != nil {
					manager.aptMetadata = func(time.Time) (time.Time, string) { return time.Time{}, host.APTListsMissing }
				}
				manager.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
				manager.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
				manager.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
					calls.Add(1)
					return packageUpdateCommandResult{stdout: "Inst curl [1] (2 repo [amd64])\n"}
				}
			}
			for range 2 {
				report, err := agent.buildReport(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if flag := report.Host.APTChecksEnabled; flag == nil || *flag != step.consent {
					t.Fatal("missing or incorrect local APT permission")
				}
				status := report.Host.PackageUpdates
				if status != nil && (status.APTMetadataIssue == host.APTListsMissing) != allowAPTMetadata("dev", step.consent) {
					t.Fatal("incorrect APT metadata evidence")
				}
				if (status != nil) != step.consent || (status != nil && (status.PendingCount != 1 || calls.Load() != 1)) {
					t.Fatalf("consent=%v, calls=%d, report=%+v", step.consent, calls.Load(), status)
				}
			}
		})
	}
}

func TestAPTConsentAppliesToPersistedReports(t *testing.T) {
	for _, allow := range []bool{false, true} {
		a := &Agent{
			stateDir: t.TempDir(), cfg: Config{EnableAPTUpdateChecks: allow}, logger: zerolog.Nop(),
			reportBuffer:      utils.New[host.Report](2),
			observerReporters: []*observerReporter{{target: ObserverTarget{ID: "second"}, reportBuffer: utils.New[host.Report](2)}},
		}
		report := host.Report{Host: host.HostInfo{
			Hostname: "keep",
			PackageUpdates: &host.PackageUpdateStatus{
				PendingCount: 1, InventoryHash: "old", Packages: []host.PackageUpdate{{Name: "private"}},
				APTRefreshMarkerAt: time.Now(), APTMetadataIssue: host.APTListsMissing, APTInspectionIssue: host.APTTempReadOnly,
			},
		}}
		a.reportBuffer.Push(report)
		a.observerReporters[0].reportBuffer.Push(report)
		a.persistBuffer()
		a.persistObserverBuffers()
		a.reportBuffer.Pop()
		a.observerReporters[0].reportBuffer.Pop()
		a.loadPersistedBuffer()
		a.loadPersistedObserverBuffers()
		for _, queue := range []*utils.Queue[host.Report]{a.reportBuffer, a.observerReporters[0].reportBuffer} {
			got, ok := queue.Pop()
			if got.Host.PackageUpdates != nil && (!got.Host.PackageUpdates.APTRefreshMarkerAt.IsZero() || got.Host.PackageUpdates.APTMetadataIssue != "" || got.Host.PackageUpdates.APTInspectionIssue != "") {
				t.Fatal("replayed development evidence after switching builds")
			}
			if !ok || got.Host.Hostname != "keep" || (got.Host.PackageUpdates != nil) != allow || got.Host.APTChecksEnabled != nil {
				t.Fatalf("allow=%v: wrong restored report %+v", allow, got.Host)
			}
		}
	}
}

func TestAPTInspectionIssueReplayRequiresCurrentAndOriginalConsent(t *testing.T) {
	for _, tc := range []struct {
		version           string
		original, current bool
	}{
		{"dev", true, true},
		{"dev", false, true},
		{"dev", true, false},
		{"6.11.0", true, true},
	} {
		a := &Agent{
			agentVersion: tc.version, stateDir: t.TempDir(), cfg: Config{EnableAPTUpdateChecks: tc.current},
			logger: zerolog.Nop(), reportBuffer: utils.New[host.Report](1),
		}
		a.reportBuffer.Push(host.Report{
			Agent: host.AgentInfo{Version: "dev"},
			Host: host.HostInfo{
				APTChecksEnabled: &tc.original,
				PackageUpdates: &host.PackageUpdateStatus{
					Manager: "apt", Supported: true, CheckedAt: time.Now(),
					Error: host.APTInspectionFailed, APTInspectionIssue: host.APTTempReadOnly,
				},
			},
		})
		a.persistBuffer()
		a.reportBuffer.Pop()
		a.loadPersistedBuffer()
		item, ok := a.reportBuffer.Pop()
		status := item.Host.PackageUpdates
		if !ok || (status != nil) != tc.current {
			t.Fatalf("unexpected replay for %+v", tc)
		}
		if status != nil {
			var want host.APTInspectionIssue
			if tc.original && allowAPTMetadata(tc.version, tc.current) {
				want = host.APTTempReadOnly
			}
			if status.APTInspectionIssue != want || status.Error != host.APTInspectionFailed {
				t.Fatalf("replayed %+v for %+v", status, tc)
			}
		}
	}
}
