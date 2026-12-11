package monitoring

import (
	"bytes"
	"testing"
	"testing/synctest"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestPVERetirementLogDoesNotBlockPeerPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		peer := &backupLifecycleClient{label: "peer-current"}
		m := newBackupLifecycleMonitor(peer, "qemu")
		m.pveClients["site-b"] = &guestPollOwnershipClient{}
		m.state.UpdateVMsForInstance("site-b", []models.VM{{ID: "retiring-vm", Instance: "site-b", VMID: 101}})

		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		defer setPackageTestLogOutput(t, pollRecoveryWriter(func(p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"message":"Retired consolidated PVE instance from runtime state"`)) &&
				bytes.Contains(p, []byte(`"instance":"site-b"`)) {
				close(entered)
				<-release
			}
			return len(p), nil
		}), zerolog.InfoLevel)()
		go func() {
			defer close(done)
			m.retirePVEInstanceRuntime("site-b")
		}()
		defer func() {
			close(release)
			<-done
		}()
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("retirement did not reach its diagnostic")
		}

		// The log reports completed retirement: the old connection and its
		// live state must already be gone, even while the sink is held.
		_, present := m.getPVEClient("site-b")
		require.False(t, present)
		before := m.state.GetSnapshot()
		require.Len(t, before.VMs, 1)
		require.Equal(t, "site-a", before.VMs[0].Instance)
		require.Empty(t, before.PVEBackups.StorageBackups)

		// A blocking mutex read would keep the synctest bubble from becoming
		// idle on the old implementation. Check the exact fence first.
		if !m.pveGuestPublicationMu.TryRLock() {
			t.Fatal("retirement diagnostic still holds the peer publication fence")
		}
		m.pveGuestPublicationMu.RUnlock()

		ctx, guest := m.beginPVEGuestPoll(t.Context(), "site-a", peer)
		require.NotNil(t, guest)
		defer m.finishPVEGuestPoll("site-a", guest)
		vm := before.VMs[0]
		vm.CPU = .42
		m.publishPVEGuests(ctx, "site-a", []models.VM{vm}, nil)
		scheduleBackupLifecycle(m, peer)
		synctest.Wait()

		after := m.state.GetSnapshot()
		require.Len(t, after.VMs, 1)
		require.Equal(t, vm.ID, after.VMs[0].ID)
		require.Equal(t, vm.CPU, after.VMs[0].CPU)
		require.Len(t, after.PVEBackups.StorageBackups, 1)
		require.Equal(t, "site-a", after.PVEBackups.StorageBackups[0].Instance)
		require.Contains(t, after.PVEBackups.StorageBackups[0].Volid, "peer-current")
		t.Log("retired state cleared and peer guest and backup publications advanced with the retirement log held")
	})
}
