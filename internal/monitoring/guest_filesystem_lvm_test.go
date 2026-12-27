package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// qemu-ga names a filesystem after its own block device (dm-1) but lists the
// partition below the volume group as its disk, the same one for every volume.
func TestVMFilesystemEqualSizedLVMVolumesAreAllCounted(t *testing.T) {
	t.Parallel()
	row := func(name, mount string, used int) string {
		return fmt.Sprintf(`{"name":%q,"mountpoint":%q,"type":"xfs","total-bytes":1000,"total-bytes-privileged":1000,"used-bytes":%d,"disk":[{"bus-type":"scsi","bus":0,"unit":0,"target":0,"dev":"/dev/sda3","serial":"0QEMU_QEMU_HARDDISK_drive-scsi0","pci-controller":{"domain":0,"bus":9,"slot":1,"function":0}}]}`, name, mount, used)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/config") {
			fmt.Fprint(w, `{"data":{}}`)
			return
		}
		fmt.Fprintf(w, `{"data":{"result":[%s]}}`, strings.Join([]string{
			row("dm-0", "/", 100), row("dm-1", "/home", 900), row("dm-1", "/srv/home", 900),
		}, ","))
	}))
	defer server.Close()
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "fixture@pve!pulse", TokenValue: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	filesystems, err := client.GetVMFSInfo(context.Background(), "node", 105)
	if err != nil {
		t.Fatal(err)
	}
	summary := (&Monitor{}).summarizeVMFSInfo("lvm", proxmox.ClusterResource{}, filesystems)
	if summary.totalBytes != 2000 || summary.usedBytes != 1000 {
		t.Fatalf("disk usage = %d of %d, want 1000 of 2000 with the bind mount counted once", summary.usedBytes, summary.totalBytes)
	}
}
