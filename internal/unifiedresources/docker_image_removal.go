package unifiedresources

import (
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const (
	// DockerImageRemoveCapability removes one unused Docker image.
	DockerImageRemoveCapability = "remove_image"
	DockerImageRemoveHandler    = "docker.image.remove"
	// DockerImageIDParam carries the exact image ID the person saw.
	DockerImageIDParam = "imageId"
)

// ActionRequiresPerson reports whether only a signed-in person may plan,
// approve, and run a capability. Removing an image deletes data that Pulse
// cannot restore, so no API token, Assistant, Patrol, or policy may do it.
func ActionRequiresPerson(capabilityName string) bool {
	return strings.EqualFold(strings.TrimSpace(capabilityName), DockerImageRemoveCapability)
}

// AutomationCapabilities returns the capabilities that Assistant, Patrol, and
// API clients may be told about: all of them except those that need a person.
func AutomationCapabilities(capabilities []ResourceCapability) []ResourceCapability {
	for i, capability := range capabilities {
		if !ActionRequiresPerson(capability.Name) {
			continue
		}
		allowed := append([]ResourceCapability(nil), capabilities[:i]...)
		for _, rest := range capabilities[i+1:] {
			if !ActionRequiresPerson(rest.Name) {
				allowed = append(allowed, rest)
			}
		}
		return allowed
	}
	return capabilities
}

// dockerImageRemovalCapabilities offers removal only for an image that the last
// report shows as unused. The agent repeats the check right before it deletes.
//
// An image with several tags is left out. Docker deletes such an image only by
// force or one name at a time, and a name can move to another image between the
// check and the deletion. Podman is left out because its image API is untested.
func dockerImageRemovalCapabilities(image models.DockerImage, host models.DockerHost, now time.Time) []ResourceCapability {
	imageID := strings.TrimSpace(image.ID)
	tags := docker.ImageTags(image.RepoTags)
	if image.Containers != 0 || len(tags) > 1 || !docker.IsImageID(imageID) ||
		!strings.EqualFold(strings.TrimSpace(host.Runtime), "docker") || !dockerHostAcceptsActions(host, now) {
		return nil
	}
	for _, container := range host.Containers {
		if strings.TrimSpace(container.ImageDigest) == imageID || (len(tags) == 1 && strings.TrimSpace(container.Image) == tags[0]) {
			return nil
		}
	}

	label := fmt.Sprintf("the untagged image %s", shortDigest(imageID))
	if len(tags) == 1 {
		label = fmt.Sprintf("the image %s (%s)", tags[0], shortDigest(imageID))
	}
	return []ResourceCapability{{
		Name: DockerImageRemoveCapability,
		Type: CapabilityTypeCommon,
		Description: fmt.Sprintf("Remove %s from %s. This frees up to %s, because layers shared with other images stay. Pulse cannot undo this. To use the image again, pull or build it again.",
			label, host.Hostname, formatImageSize(image.SizeBytes)),
		MinimumApprovalLevel: ApprovalAdmin,
		AutoAuthorization:    AutoAuthorizeNever,
		Platform:             "docker",
		InternalHandler:      DockerImageRemoveHandler,
		Params: []CapabilityParam{{
			Name: DockerImageIDParam, Type: "string", Required: true, Enum: []string{imageID}, Description: "The image to remove",
		}},
	}}
}

// formatImageSize matches the size the Images table shows for the same value.
func formatImageSize(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	value, unit := float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	decimals := 1
	switch {
	case unit == 0 || value >= 100:
		decimals = 0
	case value < 10:
		decimals = 2
	}
	return fmt.Sprintf("%.*f %s", decimals, value, units[unit])
}
