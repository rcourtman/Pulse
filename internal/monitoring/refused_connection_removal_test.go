package monitoring

import (
	"fmt"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Dropping one refused connection must not discard a reading that another
// connection stores at the same moment.
func TestRemovingRefusedConnectionKeepsOtherReadings(t *testing.T) {
	t.Parallel()
	m := newPBSHealthAuthorityMonitor(nil)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			name := fmt.Sprintf("good-%d", i)
			m.state.UpdatePBSInstance(models.PBSInstance{ID: "pbs-" + name, Name: name})
			m.state.UpdatePMGInstance(models.PMGInstance{ID: "pmg-" + name, Name: name})
		})
		wg.Go(func() {
			m.removeFailedPBSNode("refused")
			m.removeFailedPMGInstance("refused")
		})
	}
	wg.Wait()
	snapshot := m.state.GetSnapshot()
	if len(snapshot.PBSInstances) != 50 || len(snapshot.PMGInstances) != 50 {
		t.Errorf("%d Backup Servers and %d Mail Gateways left, want 50 each", len(snapshot.PBSInstances), len(snapshot.PMGInstances))
	}
}
