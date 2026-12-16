//go:build !linux || release

package hostagent

import (
	"context"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func inspectInstalledKernels(context.Context) *agentshost.KernelInventory { return nil }
