package licensing

import (
	"fmt"
	"sync"
	"testing"
)

// Two activations can finish together, such as a v5 migration and a key entered
// by hand. The one in use has to be the one that a restart reads back.
func TestConcurrentActivationsSaveTheOneInUse(t *testing.T) {
	setupTestPublicKey(t)
	persistence, err := NewPersistence(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService()
	svc.SetPersistence(persistence)
	for round := range 40 {
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 4 {
			resp := replacementActivation(t)
			resp.Installation.InstallationID = fmt.Sprintf("inst_%d_%d", round, i)
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, err := svc.applyActivationResponse(resp, "fp-status", "", persistence, ActivationContinuity{}); err != nil {
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		saved, err := persistence.LoadActivationState()
		if err != nil || saved == nil {
			t.Fatalf("saved activation: %v, %v", saved, err)
		}
		if inUse := svc.GetActivationState().InstallationID; saved.InstallationID != inUse {
			t.Fatalf("round %d: saved %s, in use %s", round, saved.InstallationID, inUse)
		}
	}
}
