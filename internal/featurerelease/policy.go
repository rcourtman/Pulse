// Package featurerelease decides feature availability from the embedded
// registry and the binary's identity. It never grants collection permission.
package featurerelease

import (
	"regexp"
	"strings"

	featureregistry "github.com/rcourtman/pulse-go-rewrite/frontend-modern/src/utils"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
)

// The server is stamped by release_ldflags.sh. The standalone agent already
// carries an independently validated stamp, even when built without -tags release.
// Never consult the update channel, environment, or a VERSION file.
var serverVersion string

type build struct {
	development bool
	preview     bool
}

var previewSuffix = regexp.MustCompile(`^(alpha|beta)\.[1-9][0-9]*$`)

func previewVersion(version string) bool {
	if strings.Contains(version, "+") || strings.TrimSpace(version) != version {
		return false
	}
	canonical, err := agentidentity.Version(version)
	base, stage, _ := strings.Cut(canonical, "-")
	return err == nil && base != "v0.0.0" && previewSuffix.MatchString(stage)
}

func identify(server, agentStamp string, development bool) build {
	if agentStamp != "" {
		version, err := agentidentity.ParseReleaseIdentity(agentStamp)
		if err != nil || server != "" || strings.Contains(agentStamp, "+") {
			return build{}
		}
		return build{preview: previewVersion(version)}
	}
	return build{development: development && server == "", preview: previewVersion(server)}
}

func (b build) allows(stage string) bool {
	return b.development || stage == "released" || (stage == "preview" && b.preview)
}

var (
	current            = identify(serverVersion, agentidentity.ReleaseIdentity, developmentBuild)
	softwareStage      = featureregistry.Stage("softwareUpdates")
	dockerNetworkStage = featureregistry.Stage("dockerNetworkUpdate")
	pushChecksStage    = featureregistry.Stage("availabilityPushChecks")
	guestHistoryStage  = featureregistry.Stage("proxmoxGuestHistory")
	guestCleanupStage  = featureregistry.Stage("proxmoxGuestCleanup")
	simpleStartStage   = featureregistry.Stage("simpleStart")
)

// Preview reports eligibility for Preview-stage features only. An RC shares
// the update channel with alpha and beta but has the stable feature set.
func Preview() bool { return current.preview }

func DockerNetworkUpdate() bool { return current.allows(dockerNetworkStage) }

func DockerNetworkReporter(version string) bool {
	return current.acceptsReporter(dockerNetworkStage, version)
}

// AvailabilityPushChecks reports whether new push checks can be created. A
// saved one keeps working either way, so no job quietly stops being watched.
func AvailabilityPushChecks() bool { return current.allows(pushChecksStage) }

func SoftwareUpdates() bool { return current.allows(softwareStage) }

// ProxmoxGuestHistory reports whether Pulse remembers which guest first held a
// VMID, so that a new guest with a reused VMID isn't taken for the old one.
func ProxmoxGuestHistory() bool { return current.allows(guestHistoryStage) }

// ProxmoxGuestCleanup reports whether a complete guest list may drop guests
// it no longer names. That removes data, so it needs its own approval.
func ProxmoxGuestCleanup() bool { return current.allows(guestCleanupStage) }

// SimpleStart reports whether a new install starts with few pages. An install
// set up while this is off never starts simple, so turning it on later takes no
// page away from anyone.
func SimpleStart() bool { return current.allows(simpleStartStage) }

// SoftwareReporter checks the original report on ingestion and queue replay.
// A version string alone cannot switch on a held receiver.
func SoftwareReporter(version string) bool {
	return current.acceptsReporter(softwareStage, version)
}

func (b build) acceptsReporter(stage, version string) bool {
	if !b.allows(stage) {
		return false
	}
	if version == "dev" {
		return true
	}
	if stage == "released" {
		_, err := agentidentity.Version(version)
		return err == nil
	}
	return stage == "preview" && previewVersion(version)
}
