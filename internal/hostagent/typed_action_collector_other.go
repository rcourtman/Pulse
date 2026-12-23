//go:build !linux

package hostagent

import "context"

// Proxmox nodes and APT hosts run Linux, so there is nothing to run elsewhere.
var collectorTypedActionHasProxmox = func() bool { return false }

func prepareCollectorTypedActions(context.Context, typedActionSupervisor) (string, error) {
	return "", errCollectorTypedActionsNotApplicable
}
