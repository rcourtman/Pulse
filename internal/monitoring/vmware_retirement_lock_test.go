package monitoring

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
	"github.com/rs/zerolog"
)

type vmwareHeldSideEffect struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *vmwareHeldSideEffect) hold() {
	h.once.Do(func() { close(h.entered) })
	<-h.release
}

func (h *vmwareHeldSideEffect) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("VMware poller failed to build provider")) {
		h.hold()
	}
	return len(p), nil
}

type vmwareHeldClose struct {
	vmwarePollerProvider
	block *vmwareHeldSideEffect
}

func (p *vmwareHeldClose) Close() {
	p.block.hold()
	p.vmwarePollerProvider.Close()
}

func TestVMwarePollerPublishesReconciliationBeforeSideEffects(t *testing.T) {
	for _, transition := range []string{"replace", "remove", "failed-build"} {
		t.Run(transition, func(t *testing.T) {
			mtp, persistence := newTestTenantPersistence(t)
			conn := config.NewVMwareVCenterInstance()
			conn.ID, conn.Name, conn.Host = "lab-vc", "Lab vCenter", "old.example.test"
			conn.Username, conn.Password = "fixture-user", "fixture-password"

			block := &vmwareHeldSideEffect{entered: make(chan struct{}), release: make(chan struct{})}
			old := vmware.NewProvider(vmware.InventorySnapshot{
				ConnectionID: conn.ID, CollectedAt: time.Now(),
				Hosts: []vmware.InventoryHost{{Host: "host-old", Name: "Old Host"}},
			})
			var previous vmwarePollerProvider = old
			if transition != "failed-build" {
				previous = &vmwareHeldClose{vmwarePollerProvider: old, block: block}
			}
			replacement := vmware.NewProvider(vmware.InventorySnapshot{})
			poller := NewVMwarePoller(mtp, time.Minute)
			poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
				if instance.Host == conn.Host {
					return previous, nil
				}
				if transition == "failed-build" {
					return nil, errors.New("fixture provider initialization failure")
				}
				return replacement, nil
			}
			if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{conn}); err != nil {
				t.Fatal(err)
			}
			poller.syncConnections()
			poller.pollAll(context.Background())
			if len(poller.GetCurrentRecordsForOrg("default")) != 1 {
				t.Fatal("fixture did not publish the original inventory")
			}

			edited := conn
			edited.Host = "new.example.test"
			saved := []config.VMwareVCenterInstance{edited}
			if transition == "remove" {
				saved = nil
			}
			if err := persistence.SaveVMwareConfig(saved); err != nil {
				t.Fatal(err)
			}
			if transition == "failed-build" {
				setPackageTestLogOutput(t, block, zerolog.WarnLevel)
			}

			done := make(chan struct{})
			go func() {
				defer close(done)
				poller.syncConnections()
			}()
			defer func() {
				close(block.release)
				<-done
			}()

			select {
			case <-block.entered:
			case <-done:
				t.Fatal("reconciliation returned without performing the expected side effect")
			case <-time.After(3 * time.Second):
				t.Fatal("reconciliation never reached the held side effect")
			}
			if !poller.mu.TryLock() {
				t.Fatal("inventory lock held during retirement side effect")
			}
			poller.mu.Unlock()

			entries := poller.providerEntries()
			records := poller.GetCurrentRecordsForOrg("default")
			switch transition {
			case "replace":
				if len(entries) != 1 || entries[0].provider != replacement || len(records) != 1 {
					t.Fatal("replacement must own the connection while last accepted inventory remains available")
				}
			case "remove", "failed-build":
				if len(entries) != 0 || len(records) != 0 {
					t.Fatal("retired connection still owns a provider or inventory")
				}
				if transition == "failed-build" {
					summary := poller.ConnectionSummaries("default", saved)[conn.ID]
					if summary.Poll == nil || summary.Poll.LastError == nil || summary.Observed != nil {
						t.Fatalf("expected current failure and no stale observation, got %+v", summary)
					}
				}
			}
		})
	}
}
