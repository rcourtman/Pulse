package licensing

import (
	"sync"
	"testing"
)

// Activating in two tabs, or opening several pages after an upgrade, makes the
// first saves of an installation run together. Each creates the encryption key
// if it is missing, so they must agree on one.
func TestConcurrentFirstSavesStayReadable(t *testing.T) {
	for range 50 {
		dir := t.TempDir()
		shared, err := NewPersistence(dir)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range 8 {
			p := shared
			if i >= 4 {
				if p, err = NewPersistence(dir); err != nil {
					t.Fatal(err)
				}
			}
			wg.Go(func() {
				<-start
				if i%2 == 0 {
					if err := p.SaveActivationState(testInstallationStatusState(1)); err != nil {
						t.Errorf("save activation: %v", err)
					}
					return
				}
				if err := p.Save("legacy-license"); err != nil {
					t.Errorf("save license: %v", err)
				}
			})
		}
		close(start)
		wg.Wait()

		restarted, err := NewPersistence(dir)
		if err != nil {
			t.Fatal(err)
		}
		if state, err := restarted.LoadActivationState(); err != nil || state == nil || state.InstallationID != "inst_status" {
			t.Fatalf("activation cannot be read after a restart: found=%v err=%v", state != nil, err)
		}
		if key, err := restarted.Load(); err != nil || key != "legacy-license" {
			t.Fatalf("license cannot be read after a restart: %v", err)
		}
	}
}

// A page can read the saved license while the first save creates the key.
func TestLicenseReadDuringFirstSave(t *testing.T) {
	p, err := NewPersistence(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Save("legacy-license"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := p.Save("legacy-license"); err != nil {
				t.Errorf("save license: %v", err)
			}
		})
		wg.Go(func() {
			if key, err := p.Load(); err != nil || key != "legacy-license" {
				t.Errorf("load license = %q, %v", key, err)
			}
		})
	}
	wg.Wait()
}
