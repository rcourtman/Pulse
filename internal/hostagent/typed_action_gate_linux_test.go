package hostagent

import (
	"context"
	"errors"
	"testing"
	"time"
)

// An install inside a container can take hours and may not hold up the node.
func TestContainerInstallLeavesOtherTypedActionsFree(t *testing.T) {
	if typedActionGate(typedActionCatalogContainerPackage) == typedActionGate(typedActionCatalogPackage) {
		t.Fatal("a container install shares the node's gate")
	}
	typedActionContainerGate <- struct{}{}
	defer func() { <-typedActionContainerGate }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	supervisor := typedActionSupervisor{allow: func(typedActionCatalog, string, []string) error { return nil }}
	result := runTypedActionCommandUnder(ctx, supervisor, nil, typedActionCatalogContainerPackage, "pct", "exec", "105", "--", "dpkg", "--audit")
	if !errors.Is(result.err, context.DeadlineExceeded) {
		t.Fatalf("a second container command did not wait: %v", result.err)
	}
}
