package vmware

import (
	"testing"

	"golang.org/x/sync/errgroup"
)

func TestRecoveredTurnsPanicIntoFailedRead(t *testing.T) {
	var group errgroup.Group
	group.Go(recovered(func() error { panic("bad reply") }))
	group.Go(recovered(func() error { return nil }))
	if err := group.Wait(); err == nil || err.Error() != "internal error while reading VMware inventory" {
		t.Fatalf("error = %v", err)
	}
}
