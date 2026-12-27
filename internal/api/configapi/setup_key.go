package configapi

import (
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// proxmoxInstallGrantWithheldKey marks an agent token that was made with a
// setup key. The Proxmox install grant can replace the credential of a
// connection already saved, so such a token does not carry it.
const proxmoxInstallGrantWithheldKey = "proxmox_install_grant_withheld"

const pveNodeAlreadyMonitoredMessage = "Pulse already monitors this node through its cluster"

// isSetupKeyRequest reports whether a setup key signed this request. Such a key
// may add connections, and must not change one that exists.
func isSetupKeyRequest(r *http.Request) bool {
	record := internalauth.GetAPIToken(r.Context())
	return record != nil && record.HasScope(config.ScopeSetupAssist) && !record.HasScope(config.ScopeWildcard)
}

// pveInstanceWouldMerge reports whether adding instance would fold it into one
// already saved, which can change that one's settings.
func pveInstanceWouldMerge(existing []config.PVEInstance, instance config.PVEInstance) bool {
	before, _ := config.ConsolidatePVEInstances(existing)
	after, _ := config.ConsolidatePVEInstances(append(before[:len(before):len(before)], instance))
	return len(after) <= len(before)
}
