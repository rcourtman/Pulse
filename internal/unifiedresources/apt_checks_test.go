package unifiedresources

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestAPTRefreshMarkerProjection(t *testing.T) {
	checked := time.Now().UTC()
	marker := checked.Add(-3 * time.Hour)
	host := models.Host{ID: "apt", APTCheckState: "enabled", PackageUpdates: &models.HostPackageUpdateStatus{
		Manager: "apt", Supported: true, CheckedAt: checked, APTRefreshMarkerAt: marker,
	}}
	resource, _ := resourceFromHost(host)
	got := resource.Agent.PackageUpdates
	if got == nil || !got.APTRefreshMarkerAt.Equal(marker) || !got.CheckedAt.Equal(checked) {
		t.Fatalf("lost independent marker and check timestamps: %+v", got)
	}
	host.PackageUpdates.APTRefreshMarkerAt = time.Time{}
	host.PackageUpdates.APTMetadataIssue = "incomplete"
	resource, _ = resourceFromHost(host)
	if got := resource.Agent.PackageUpdates; got == nil || got.APTMetadataIssue != "incomplete" || !got.APTRefreshMarkerAt.IsZero() {
		t.Fatalf("lost metadata issue: %+v", got)
	}
}

func TestAPTResourceNeedsPlatformEvidence(t *testing.T) {
	host := models.Host{ID: "machine", APTCheckState: "disabled-after-upgrade"}
	assert := func(want string) {
		t.Helper()
		resource, _ := resourceFromHost(host)
		if resource.Agent.APTCheckState != want || resource.Agent.PackageUpdates != nil {
			t.Fatalf("unexpected APT projection for %q: %+v", want, resource.Agent)
		}
	}
	assert("")
	host.StorageCleanup = &models.HostStorageCleanupStatus{}
	assert("unsupported")
	host.StorageCleanup = &models.HostStorageCleanupStatus{Supported: true, Provider: "apt-package-cache"}
	assert("disabled-after-upgrade")
	host.APTCheckState = "disabled"
	assert("disabled")
}
