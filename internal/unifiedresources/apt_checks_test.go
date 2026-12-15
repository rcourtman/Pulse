package unifiedresources

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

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
