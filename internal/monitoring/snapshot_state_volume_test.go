package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type snapshotStateVolumeClient struct {
	mockPVEClientExtra
	api *proxmox.Client
}

func (c *snapshotStateVolumeClient) GetVMSnapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error) {
	return c.api.GetVMSnapshots(ctx, node, vmid)
}

func (c *snapshotStateVolumeClient) GetStorage(ctx context.Context, node string) ([]proxmox.Storage, error) {
	return c.api.GetStorage(ctx, node)
}

func (c *snapshotStateVolumeClient) GetStorageContent(ctx context.Context, node, storage string) ([]proxmox.StorageContent, error) {
	return c.api.GetStorageContent(ctx, node, storage)
}

// No Proxmox storage plugin lists a disk snapshot (volume@snapshot). The memory
// saved with a VM snapshot is a volume of its own, vm-<vmid>-state-<snapshot>.
func TestSnapshotSizeAlertReadsSavedMemoryVolume(t *testing.T) {
	t.Parallel()
	const stateSize = int64(17179869184 + 524288000) // 2 x 8 GiB memory + 500 MiB
	for name, tc := range map[string]struct{ content, row string }{
		"block storage":         {"images,rootdir", `"volid":"disks:vm-101-state-pre-upgrade","format":"raw"`},
		"file storage":          {"images", `"volid":"disks:101/vm-101-state-pre-upgrade.raw","format":"raw","used":4096,"parent":null`},
		"saved memory storages": {"vm-state", `"volid":"disks:vm-101-state-pre-upgrade","format":"raw","vtype":"vm-state"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var contentDown atomic.Bool
			snapAt := time.Now().Add(-time.Hour).Unix()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api2/json/nodes/node-a/qemu/101/snapshot":
					fmt.Fprintf(w, `{"data":[{"name":"pre-upgrade","snaptime":%d,"vmstate":1,"description":""},{"name":"disk-only","snaptime":%d,"vmstate":0,"description":"","parent":"pre-upgrade"},{"name":"current","digest":"d","running":1,"description":"You are here!","parent":"disk-only"}]}`, snapAt, snapAt+60)
				case "/api2/json/nodes/node-a/storage":
					fmt.Fprintf(w, `{"data":[{"storage":"disks","type":"lvmthin","content":%q,"active":1,"enabled":1,"shared":0,"total":100,"used":1,"avail":99}]}`, tc.content)
				case "/api2/json/nodes/node-a/storage/disks/content":
					if contentDown.Load() {
						http.Error(w, `{"data":null}`, http.StatusInternalServerError)
						return
					}
					fmt.Fprintf(w, `{"data":[{"volid":"disks:vm-101-disk-0","content":"images","format":"raw","size":34359738368,"vmid":101},{%s,"content":"images","size":%d,"vmid":101}]}`, tc.row, stateSize)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			api, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			m := snapshotCollectionMonitor(t, "qemu", false)
			cfg := m.alertManager.GetConfig()
			cfg.SnapshotDefaults = alerts.SnapshotAlertConfig{Enabled: true, WarningSizeGiB: 10, CriticalSizeGiB: 100}
			m.alertManager.UpdateConfig(cfg)

			for _, down := range []bool{false, true} {
				contentDown.Store(down)
				m.pollGuestSnapshots(context.Background(), "site", &snapshotStateVolumeClient{api: api})
				rows := snapshotCollectionByID(m)
				if got := rows["site-node-a-101-pre-upgrade"].SizeBytes; got != stateSize {
					t.Fatalf("storage down=%t: snapshot with memory has size %d, want %d", down, got, stateSize)
				}
				if got := rows["site-node-a-101-disk-only"].SizeBytes; got != 0 {
					t.Fatalf("storage down=%t: disk-only snapshot has size %d, want unknown", down, got)
				}
				if active := m.alertManager.GetActiveAlerts(); len(active) != 1 || active[0].Metadata["primaryMetric"] != "size" {
					t.Fatalf("storage down=%t: size alerts = %+v, want one", down, active)
				}
			}
		})
	}
}

// A directory storage often holds both backups and VM disks. The saved memory
// listed beside them is neither a backup nor proof that backups are visible.
func TestSavedSnapshotMemoryIsNotABackup(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/nodes/node-a/storage":
			fmt.Fprint(w, `{"data":[{"storage":"local","type":"dir","content":"images,backup","active":1,"enabled":1,"shared":0,"total":100,"used":1,"avail":99}]}`)
		case "/api2/json/nodes/node-a/storage/local/content":
			fmt.Fprint(w, `{"data":[{"volid":"local:101/vm-101-state-pre.raw","content":"images","format":"raw","size":17704157184,"used":4096,"parent":null,"vmid":101},{"volid":"local:backup/vzdump-qemu-101-2026_01_02-03_04_05.vma.zst","content":"backup","format":"vma.zst","size":1000,"ctime":1767323045,"vmid":101,"subtype":"qemu"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	api, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	m := snapshotCollectionMonitor(t, "qemu", false)
	m.pollStorageBackupsWithNodes(context.Background(), "site", &snapshotStateVolumeClient{api: api}, []proxmox.Node{{Node: "node-a", Status: "online"}}, map[string]string{"node-a": "online"})
	backups := m.state.GetSnapshot().PVEBackups.StorageBackups
	if len(backups) != 1 || backups[0].Volid != "local:backup/vzdump-qemu-101-2026_01_02-03_04_05.vma.zst" {
		t.Fatalf("storage backups = %+v, want only the vzdump file", backups)
	}
	if listsBackup([]proxmox.StorageContent{{Volid: "local:101/vm-101-state-pre.raw", Content: "images", VMID: 101}}) {
		t.Fatal("saved VM memory counted as a visible backup")
	}
}
