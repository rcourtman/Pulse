package monitoring

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	recoverystore "github.com/rcourtman/pulse-go-rewrite/internal/recovery/store"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A guest that left the inventory keeps its snapshots until its node says that
// it has no such guest. They and their alert then go, without a restart.
func TestSnapshotsOfDeletedGuestGoOnceProxmoxConfirmsIt(t *testing.T) {
	t.Parallel()
	for kind, directory := range map[string]string{"qemu": "qemu-server", "lxc": "lxc"} {
		t.Run(kind, func(t *testing.T) {
			m := snapshotCollectionMonitor(t, kind, true)
			m.recoveryIngestRunning = true // hold the batches so the test can read them
			old := proxmox.Snapshot{Name: "weekly", SnapTime: time.Now().Add(-16 * 24 * time.Hour).Unix()}
			deleted := kind + "/node-b/202"
			client := &snapshotCollectionClient{replies: map[string]snapshotCollectionReply{
				kind + "/node-a/101": {snapshots: []proxmox.Snapshot{old}}, deleted: {snapshots: []proxmox.Snapshot{old}}}}
			m.pollGuestSnapshots(context.Background(), "site", client)
			snapshotCollectionAlert(t, m, "site:node-b:202")

			state := m.state.GetSnapshot()
			m.state.UpdateGuestsForInstance("site",
				slices.DeleteFunc(state.VMs, func(g models.VM) bool { return g.Instance != "site" || g.VMID == 202 }),
				slices.DeleteFunc(state.Containers, func(g models.Container) bool { return g.Instance != "site" || g.VMID == 202 }))
			for _, unproven := range []snapshotCollectionReply{{snapshots: []proxmox.Snapshot{old}}, {}, {err: errors.New("API error 596: node offline")}} {
				client.replies[deleted] = unproven
				m.pollGuestSnapshots(context.Background(), "site", client)
				if _, kept := snapshotCollectionByID(m)["site-node-b-202-weekly"]; !kept {
					t.Fatalf("reply %+v removed the snapshots of an unread guest", unproven)
				}
			}

			client.replies[deleted] = snapshotCollectionReply{err: guestConfigMissingError(t, kind, directory)}
			m.recoveryIngestPending = nil
			m.pollGuestSnapshots(context.Background(), "site", client)
			if got := snapshotCollectionByID(m); len(got) != 1 {
				t.Errorf("snapshots after the guest was deleted = %v, want only guest 101's", got)
			}
			if open := m.GetState().ActiveAlerts; len(open) != 1 || open[0].ResourceID != "site:node-a:101" {
				t.Errorf("open alerts = %+v, want only guest 101's", open)
			}
			if len(m.recoveryIngestPending) != 1 || m.recoveryIngestPending[0].reconcile == nil {
				t.Fatalf("recovery batches = %+v, want one that reconciles", m.recoveryIngestPending)
			}
			if _, ok := m.recoveryIngestPending[0].reconcile.snapshotGuests[recoverystore.PVESnapshotGuest{Node: "node-b", Kind: kind, VMID: 202}]; !ok {
				t.Error("stored snapshots of the deleted guest stay in Recovery")
			}
		})
	}
}

func guestConfigMissingError(t *testing.T, kind, directory string) error {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"data":null,"message":"Configuration file 'nodes/node-b/%s/202.conf' does not exist\n"}`, directory)
	}))
	defer server.Close()
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "root@pam!t", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if kind == "lxc" {
		_, err = client.GetContainerSnapshots(context.Background(), "node-b", 202)
	} else {
		_, err = client.GetVMSnapshots(context.Background(), "node-b", 202)
	}
	return err
}
