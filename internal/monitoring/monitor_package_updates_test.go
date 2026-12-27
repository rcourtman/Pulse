package monitoring

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestConvertHostPackageUpdateStatusPreservesTypedInventoryWithoutAliasing(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	input := &agentshost.PackageUpdateStatus{
		Supported: true, Manager: " apt ", InventoryHash: " sha256:" + strings.Repeat("a", 64) + " ", PendingCount: 2, CheckedAt: now.Add(24 * time.Hour), RebootRequired: true,
		Packages: []agentshost.PackageUpdate{{Name: " openssl ", InstalledVersion: " 1.0 ", AvailableVersion: " 1.1 "}},
	}
	got := convertHostPackageUpdateStatus(&agentshost.Report{Host: agentshost.HostInfo{PackageUpdates: input}}, now)
	if got == nil || !got.Supported || got.Manager != "apt" || got.InventoryHash != "sha256:"+strings.Repeat("a", 64) || got.PendingCount != 2 || !got.RebootRequired || !got.CheckedAt.Equal(input.CheckedAt) || !got.ObservedAt.Equal(now) {
		t.Fatalf("status = %#v", got)
	}
	if len(got.Packages) != 1 || got.Packages[0].Name != "openssl" || got.Packages[0].InstalledVersion != "1.0" || got.Packages[0].AvailableVersion != "1.1" {
		t.Fatalf("packages = %#v", got.Packages)
	}
	input.Packages[0].Name = "mutated"
	if got.Packages[0].Name != "openssl" {
		t.Fatalf("converted package state aliases report input: %#v", got.Packages)
	}
}

func TestAPTRefreshMarkerRequiresConsentedValidSnapshot(t *testing.T) {
	now := time.Now().UTC()
	marker := now.Add(-time.Hour)
	for _, tc := range []struct {
		name   string
		change func(*agentshost.HostInfo)
	}{
		{"valid", func(*agentshost.HostInfo) {}},
		{"legacy", func(h *agentshost.HostInfo) { h.APTChecksEnabled = nil }},
		{"denied", func(h *agentshost.HostInfo) { h.APTChecksEnabled = new(false) }},
		{"unsupported", func(h *agentshost.HostInfo) { h.PackageUpdates.Supported = false }},
		{"not APT", func(h *agentshost.HostInfo) { h.PackageUpdates.Manager = "other" }},
		{"failure", func(h *agentshost.HostInfo) { h.PackageUpdates.Error = "failed" }},
		{"invalid count", func(h *agentshost.HostInfo) { h.PackageUpdates.PendingCount = -1 }},
		{"unknown issue", func(h *agentshost.HostInfo) { h.PackageUpdates.APTMetadataIssue = "untrusted text" }},
		{"conflicting issue", func(h *agentshost.HostInfo) {
			h.PackageUpdates.APTMetadataIssue = agentshost.APTListsMissing
			h.PackageUpdates.APTRefreshMarkerAt = marker
		}},
		{"after simulation", func(h *agentshost.HostInfo) { h.PackageUpdates.APTRefreshMarkerAt = now.Add(time.Second) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := agentshost.HostInfo{APTChecksEnabled: new(true), PackageUpdates: &agentshost.PackageUpdateStatus{Supported: true, Manager: "apt", CheckedAt: now, APTRefreshMarkerAt: marker}}
			tc.change(&h)
			got := convertHostPackageUpdateStatus(&agentshost.Report{Agent: agentshost.AgentInfo{Version: "dev"}, Host: h}, now)
			if tc.name == "denied" {
				if got != nil {
					t.Fatal("consent denied but inventory retained")
				}
				return
			}
			var want time.Time
			if tc.name == "valid" && agentshost.DevelopmentAPTMetadata {
				want = marker
			}
			if got == nil || got.APTMetadataIssue != "" || !got.APTRefreshMarkerAt.Equal(want) || !got.CheckedAt.Equal(now) {
				t.Fatalf("expected %v: %+v", want, got)
			}
			for _, issue := range []string{agentshost.APTListsMissing, agentshost.APTRefreshUnknown, agentshost.APTScanIncomplete, agentshost.APTMetadataUnverifiable} {
				h.PackageUpdates.APTRefreshMarkerAt = time.Time{}
				h.PackageUpdates.APTMetadataIssue = issue
				tc.change(&h)
				got = convertHostPackageUpdateStatus(&agentshost.Report{Agent: agentshost.AgentInfo{Version: "dev"}, Host: h}, now)
				wantIssue := ""
				if agentshost.DevelopmentAPTMetadata && tc.name == "valid" {
					wantIssue = issue
				}
				if got == nil || got.APTMetadataIssue != wantIssue || !got.APTRefreshMarkerAt.IsZero() {
					t.Fatalf("issue %s: %+v", issue, got)
				}
			}
		})
	}
}

func TestConvertHostStorageCleanupStatusPreservesAgentCheckedAndServerObservedTimes(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	input := &agentshost.StorageCleanupStatus{
		Supported: true, Provider: " apt-package-cache ", Fingerprint: " sha256:" + strings.Repeat("b", 64) + " ", ReclaimableBytes: 512 * 1024 * 1024, CheckedAt: now.Add(48 * time.Hour), Error: " ",
	}
	got := convertHostStorageCleanupStatus(input, now)
	if got == nil || !got.Supported || got.Provider != "apt-package-cache" || got.Fingerprint != "sha256:"+strings.Repeat("b", 64) || got.ReclaimableBytes != 512*1024*1024 || !got.CheckedAt.Equal(input.CheckedAt) || !got.ObservedAt.Equal(now) || got.Error != "" {
		t.Fatalf("status = %#v", got)
	}
}

func TestAPTInspectionIssueAdmission(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		change func(*agentshost.Report)
	}{
		{"valid", nil},
		{"legacy", func(r *agentshost.Report) { r.Host.APTChecksEnabled = nil }},
		{"release agent", func(r *agentshost.Report) { r.Agent.Version = "6.11.0" }},
		{"revoked", func(r *agentshost.Report) { r.Host.APTChecksEnabled = new(false) }},
		{"unsupported", func(r *agentshost.Report) { r.Host.PackageUpdates.Supported = false }},
		{"other manager", func(r *agentshost.Report) { r.Host.PackageUpdates.Manager = "other" }},
		{"success", func(r *agentshost.Report) { r.Host.PackageUpdates.Error = "" }},
		{"unknown", func(r *agentshost.Report) { r.Host.PackageUpdates.APTInspectionIssue = "arbitrary text" }},
		{"undated", func(r *agentshost.Report) { r.Host.PackageUpdates.CheckedAt = time.Time{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &agentshost.PackageUpdateStatus{Supported: true, Manager: "apt", Error: agentshost.APTInspectionFailed, CheckedAt: now, APTInspectionIssue: agentshost.APTTempReadOnly}
			r := &agentshost.Report{Agent: agentshost.AgentInfo{Version: "dev"}, Host: agentshost.HostInfo{APTChecksEnabled: new(true), PackageUpdates: p}}
			if tc.change != nil {
				tc.change(r)
			}
			got := convertHostPackageUpdateStatus(r, now)
			if tc.name == "revoked" {
				if got != nil {
					t.Fatal("retained evidence after opt-out")
				}
				return
			}
			var want agentshost.APTInspectionIssue
			if tc.change == nil && agentshost.DevelopmentAPTMetadata {
				want = agentshost.APTTempReadOnly
			}
			if got == nil || got.APTInspectionIssue != want || got.Error != p.Error || !got.APTRefreshMarkerAt.IsZero() {
				t.Fatalf("unexpected failure projection: %+v", got)
			}
		})
	}
}

func TestAgentLXCPackageUpdatesReachOnlyTheirContainer(t *testing.T) {
	m, inventory := livePointReadFixture(0)
	updates := &agentshost.PackageUpdateStatus{Supported: true, Manager: "apt", InventoryHash: "sha256:" + strings.Repeat("a", 64), PendingCount: 4, CheckedAt: livePointReadTime}
	inventory.Containers[0].PackageUpdates = updates
	inventory.Containers = append(inventory.Containers, agentshost.ProxmoxLXCContainer{VMID: 999, Name: "not admitted", PackageUpdates: updates})
	report := &agentshost.Report{ProxmoxLXC: inventory, Host: agentshost.HostInfo{APTChecksEnabled: new(true)}}
	container := func() models.Container {
		ct := models.Container{Instance: "pve-a", Node: "node-a", VMID: 100, Name: "web", Status: "running"}
		m.enrichContainerWithAgentLXCFilesystems("pve-a", "node-a", &ct, livePointReadTime)
		return ct
	}

	m.applyAgentLXCFilesystems("node-id", "agent-a", inventory, livePointReadTime, 30)
	m.applyAgentLXCPackageUpdates("node-id", "agent-b", report, livePointReadTime)
	if ct := container(); ct.PackageUpdates != nil {
		t.Fatalf("took updates from an agent that isn't the node's: %+v", ct.PackageUpdates)
	}
	m.applyAgentLXCPackageUpdates("node-id", "agent-a", report, livePointReadTime)
	ct := container()
	if ct.PackageUpdates == nil || ct.PackageUpdates.PendingCount != 4 || ct.PackageUpdateAgentID != "agent-a" {
		t.Fatalf("container = %+v from %q", ct.PackageUpdates, ct.PackageUpdateAgentID)
	}
	if len(m.proxmoxLXCFilesystemsCache) != 1 {
		t.Fatal("updates admitted a container that its report did not")
	}
	report.Host.APTChecksEnabled = new(false)
	m.applyAgentLXCPackageUpdates("node-id", "agent-a", report, livePointReadTime)
	if ct := container(); ct.PackageUpdates != nil {
		t.Fatal("kept updates after the machine withdrew its permission")
	}
}

func TestConvertHostPackageUpdateStatusLimitsTheList(t *testing.T) {
	t.Parallel()
	input := &agentshost.PackageUpdateStatus{Supported: true, Manager: "apt", PendingCount: 5000}
	for range input.PendingCount {
		input.Packages = append(input.Packages, agentshost.PackageUpdate{Name: "p"})
	}
	got := convertHostPackageUpdateStatus(&agentshost.Report{Host: agentshost.HostInfo{PackageUpdates: input}}, time.Now())
	if got.PendingCount != 5000 || len(got.Packages) != maxHostPackageUpdates {
		t.Fatalf("count = %d, listed = %d", got.PendingCount, len(got.Packages))
	}
}
