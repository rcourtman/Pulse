package proxmox

import (
	"context"
	"testing"
)

// Replies as the Perl code of Proxmox VE 7, 8 and 9 builds them. Each must be
// read whole: one odd row must not cost the rest of the list.
func TestProxmoxReplyShapesAcrossVersions(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, path, data string
		rows             int
		read             func(*Client) (int, error)
	}{
		{"containers with fractional and text cpus", "/nodes/pve/lxc",
			`[{"vmid":101,"status":"stopped","name":"a","type":"lxc","cpus":"0.5","mem":0,"template":1},{"vmid":102,"status":"running","name":"b","type":"lxc","cpus":0.5,"pressurecpusome":"0.00"},{"vmid":103,"status":"running","name":"c","type":"lxc","cpus":"4","lock":"backup","tags":""}]`, 3,
			func(c *Client) (int, error) { v, err := c.GetContainers(ctx, "pve"); return len(v), err }},
		{"guests of an offline node", "/cluster/resources",
			`[{"id":"qemu/100","type":"qemu","vmid":100,"node":"gone","status":"unknown"},{"id":"qemu/101","type":"qemu","vmid":101,"node":"pve","name":null,"status":"running","template":0,"maxcpu":0.5,"cpu":0.01,"memhost":1024,"hastate":"started"}]`, 2,
			func(c *Client) (int, error) { v, err := c.GetClusterResources(ctx, "vm"); return len(v), err }},
		{"inactive and disabled storage", "/nodes/pve/storage",
			`[{"storage":"off","type":"nfs","content":"backup","active":0,"enabled":0,"shared":1,"total":0,"used":0,"avail":0},{"storage":"none","type":"iscsi","content":"none","active":1,"enabled":1,"shared":1,"total":0,"used":0,"avail":0},{"storage":"local","type":"dir","content":"iso,import","active":1,"enabled":1,"shared":0,"total":3,"used":1,"avail":2,"used_fraction":0.333333333333333,"formats":{"supported":["raw"],"default":"raw"}}]`, 3,
			func(c *Client) (int, error) { v, err := c.GetStorage(ctx, "pve"); return len(v), err }},
		{"backups from files and from PBS", "/nodes/pve/storage/s/content",
			`[{"volid":"s:backup/vzdump-qemu-100-2024_01_01-00_00_00.vma.zst","content":"backup","format":"vma.zst","subtype":"qemu","ctime":1704067200,"size":10,"vmid":100,"notes":"a","protected":1},{"volid":"s:backup/ct/101/2024-01-01T00:00:00Z","content":"backup","format":"pbs-ct","subtype":"lxc","ctime":1704067200,"size":1,"vmid":101,"encrypted":"1","verification":{"state":"ok","upid":"UPID:x"}},{"volid":"s:101/x","content":"rootdir","format":"subvol","size":0,"used":0,"vmid":101,"parent":null,"vtype":"ct-vol"}]`, 2,
			func(c *Client) (int, error) { v, err := c.GetStorageContent(ctx, "pve", "s"); return len(v), err }},
		{"container snapshots without a memory flag", "/nodes/pve/lxc/101/snapshot",
			`[{"name":"before","snaptime":1704067200,"description":"","snapstate":"delete"},{"name":"current","digest":"x","running":0,"description":"You are here!","parent":"before"}]`, 1,
			func(c *Client) (int, error) { v, err := c.GetContainerSnapshots(ctx, "pve", 101); return len(v), err }},
		{"interfaces of a stopped container", "/nodes/pve/lxc/101/interfaces", `null`, 0,
			func(c *Client) (int, error) { v, err := c.GetContainerInterfaces(ctx, "pve", 101); return len(v), err }},
		{"disks with unknown wear and speed", "/nodes/pve/disks/list",
			`[{"devpath":"/dev/sda","rpm":-1,"wearout":"N/A","health":"UNKNOWN","size":1000,"type":"unknown","gpt":1,"osdid":-1,"serial":"1","wwn":"unknown","vendor":"ATA","model":"M"},{"devpath":"/dev/nvme0n1","rpm":0,"wearout":99.5,"health":"PASSED","size":1000,"type":"nvme","osdid":"3","osdid-list":["3"],"serial":null},{"devpath":"/dev/sdb","rpm":"7200","wearout":"N/A","health":"OK","size":1000,"type":"hdd"}]`, 3,
			func(c *Client) (int, error) { v, err := c.GetDisks(ctx, "pve"); return len(v), err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := tc.read(wireShapeClient(t, tc.path, tc.data))
			if err != nil || rows != tc.rows {
				t.Fatalf("read %d rows, want %d, err = %v", rows, tc.rows, err)
			}
		})
	}
}
