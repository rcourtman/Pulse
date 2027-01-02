package proxmox

import (
	"errors"
	"fmt"
	"strings"
)

// IsGuestConfigMissing reports that Proxmox answered a guest request by saying
// that the node holds no configuration for that guest. It is the node's own
// answer about one guest, unlike a timeout, a refusal or an unreachable node.
func IsGuestConfigMissing(err error) bool {
	var response *apiResponseError
	return errors.As(err, &response) && response.guestConfigMissing
}

// guestConfigMissing matches the message only for the node, kind and VMID in
// the request path.
func guestConfigMissing(path string, body []byte) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "nodes" {
		return false
	}
	directory := map[string]string{"qemu": "qemu-server", "lxc": "lxc"}[parts[2]]
	message, ok := guestAgentErrorMessage(body)
	return ok && directory != "" && strings.TrimSpace(message) ==
		fmt.Sprintf("Configuration file 'nodes/%s/%s/%s.conf' does not exist", parts[1], directory, parts[3])
}
