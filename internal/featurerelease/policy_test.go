package featurerelease

import "testing"

func TestFeatureBuildMatrix(t *testing.T) {
	for _, tc := range []struct {
		version string
		preview bool
	}{
		{"v6.11.0-alpha.1", true},
		{"v6.11.0-beta.12", true},
		{"v6.11.0-rc.2", false},
		{"v6.11.0", false},
		{"v6.11.0-beta.0", false},
		{"v6.11.0-beta.01", false},
		{"v6.11.0-beta.1+local", false},
		{"v6.11.0-beta.1.extra", false},
		{"v0.0.0-alpha.1", false},
		{"dev", false},
		{"not-a-version-beta.1", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			stamp := "[[pulse-agent-release:v1:" + tc.version + "]]"
			for _, b := range []build{identify(tc.version, "", false), identify("", stamp, true), identify("", stamp, false)} {
				if b.preview != tc.preview || b.allows("build") || b.allows("unknown") ||
					b.allows("preview") != tc.preview || !b.allows("released") {
					t.Errorf("wrong availability: %+v", b)
				}
				if b.acceptsReporter("preview", "v6.11.0-beta.3") != tc.preview ||
					b.acceptsReporter("preview", "v6.11.0-rc.1") || b.acceptsReporter("build", "dev") {
					t.Errorf("wrong report policy: %+v", b)
				}
			}
		})
	}
	for _, b := range []build{identify("", "", false), identify("", "invalid", true), identify("v6.11.0-beta.3", "invalid", true)} {
		if b.allows("build") || b.allows("preview") {
			t.Fatalf("unidentified package enabled held work: %+v", b)
		}
	}
	dev := identify("", "", true)
	if !dev.allows("build") || !dev.allows("preview") || !dev.acceptsReporter("build", "dev") ||
		dev.acceptsReporter("build", "v6.11.0-beta.1") || dev.preview {
		t.Fatal("development and packaged preview must be independent")
	}
}

func TestSoftwareUpdatesPreview(t *testing.T) {
	if softwareStage != "preview" || SoftwareUpdates() != (current.development || current.preview) {
		t.Fatal("Software updates requires a development, alpha or beta build")
	}
	for _, version := range []string{"dev", "v6.12.0-alpha.1", "v6.12.0-beta.1"} {
		if SoftwareReporter(version) != SoftwareUpdates() {
			t.Errorf("wrong Software updates report eligibility for %s", version)
		}
	}
	for _, version := range []string{"", "v6.12.0-rc.1", "v6.12.0", "v6.12.0-beta.1+local"} {
		if SoftwareReporter(version) {
			t.Errorf("unexpected Software updates report eligibility for %q", version)
		}
	}
}

// Showing the Software updates page in stable must not start keeping guest
// history or clearing out guests there. Each of those moves on by itself.
func TestProxmoxGuestFeaturesHaveTheirOwnStage(t *testing.T) {
	if guestHistoryStage != "preview" || guestCleanupStage != "preview" {
		t.Fatalf("history %q, cleanup %q", guestHistoryStage, guestCleanupStage)
	}
	history, cleanup, page, build := guestHistoryStage, guestCleanupStage, softwareStage, current
	t.Cleanup(func() { guestHistoryStage, guestCleanupStage, softwareStage, current = history, cleanup, page, build })
	current, softwareStage = identify("v6.12.0", "", false), "released"
	if !SoftwareUpdates() || ProxmoxGuestHistory() || ProxmoxGuestCleanup() {
		t.Fatal("releasing Software updates changed how Proxmox guests are kept")
	}
}

func TestAvailabilityPushChecksHeld(t *testing.T) {
	if pushChecksStage != "build" || AvailabilityPushChecks() != current.development {
		t.Fatal("new push checks require a development build")
	}
}

func TestDockerNetworkUpdateHeld(t *testing.T) {
	if dockerNetworkStage != "build" || DockerNetworkUpdate() != current.development || DockerNetworkReporter("dev") != current.development || DockerNetworkReporter("v6.11.0-beta.1") {
		t.Fatal("VPN updates require both a development receiver and a development agent")
	}
}

func TestSimpleStartIsPreviewOnly(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{{"v6.13.0-beta.1", true}, {"v6.13.0-rc.1", false}, {"v6.13.0", false}} {
		if got := identify(tc.version, "", false).allows(simpleStartStage); got != tc.want {
			t.Fatalf("simple start on %s = %v, want %v", tc.version, got, tc.want)
		}
	}
}
