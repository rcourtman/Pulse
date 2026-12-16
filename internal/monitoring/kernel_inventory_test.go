package monitoring

import (
	"encoding/json"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestKernelInventoryReportLifecycle(t *testing.T) {
	m := issue1654Monitor()
	now := time.Now().UTC().Add(-time.Minute)
	for i, tc := range []struct {
		name, version  string
		apt            *bool
		kernel, accept bool
	}{
		{"missing consent", "dev", nil, true, false},
		{"APT only", "dev", new(true), false, false},
		{"both", "dev", new(true), true, true},
		{"kernel revoked", "dev", new(true), false, false},
		{"enabled again", "dev", new(true), true, true},
		{"APT revoked", "dev", new(false), true, false},
		{"release agent", "6.12.0", new(true), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := now.Add(time.Duration(i) * time.Second)
			r := issue1654Report(at)
			r.Agent.Version = tc.version
			r.Host.KernelVersion = "running"
			r.Host.APTChecksEnabled = tc.apt
			r.Host.KernelInventoryEnabled = tc.kernel
			r.Host.PackageUpdates = &host.PackageUpdateStatus{Manager: "apt", Supported: true, CheckedAt: at}
			// Force a development wire record even in a release server test.
			payload := []byte(`{"images":[{"package":"proxmox-kernel-7.0.14-34-pve-signed","version":"7.0.14-34","architecture":"amd64","release":"7.0.14-34-pve"}]}`)
			if err := json.Unmarshal(payload, &r.Host.PackageUpdates.KernelInventory); err != nil {
				t.Fatal(err)
			}
			model, err := m.ApplyHostReport(r, nil)
			if err != nil {
				t.Fatal(err)
			}
			resource := u.HostIngestRecord(model).Resource
			view := u.NewHostView(&resource)
			status := view.PackageUpdates()
			if (status != nil) != (tc.apt == nil || *tc.apt) || view.KernelVersion() != "running" {
				t.Fatal("changed base telemetry")
			}
			want := tc.accept && host.DevelopmentAPTMetadata
			if (status != nil && status.KernelInventory != nil) != want {
				t.Fatalf("unexpected inventory %#v", status)
			}
			if !want {
				return
			}
			r.Host.PackageUpdates.KernelInventory.Images[0].Release = "changed"
			if len(status.KernelInventory.Images) != 1 || model.PackageUpdates.KernelInventory.Images[0].Release != "7.0.14-34-pve" {
				t.Fatal("invalid or aliased host model")
			}
			model.PackageUpdates.KernelInventory.Images[0].Release = "changed"
			status.KernelInventory.Images[0].Release = "also changed"
			if view.PackageUpdates().KernelInventory.Images[0].Release != "7.0.14-34-pve" {
				t.Fatal("aliased resource")
			}
		})
	}
}
