package monitoring

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// The inventory is command output from inside a guest.
func FuzzProxmoxGuestDockerInventory(f *testing.F) {
	head := proxmoxGuestDockerInventoryMarker + "\n"
	f.Add(head + "HOST\tdocker1\nUNAME\tLinux 6.8 x86_64\nCPUS\t4\nMEM\t8000000000\nVERSION\t\"27.1\"\nPS_OK\nPS\t\"abc\"\t\"web\"\t\"nginx\"\t\"running\"\t\"Up 3 days (healthy)\"\t\"0.0.0.0:80->80/tcp, [::]:80->80/tcp\"\nSTATS\t\"abc\"\t\"web\"\t\"NaN%\"\t\"1.5GiB / 999999PiB\"\t\"1e400%\"\t\"1kB / 2MB\"\t\"0B / 0B\"\n")
	f.Add(head + "NO_DOCKER\n")
	f.Add(head + "PS_OK\nPS\t\t\t\t\t\t\nSTATS\t\n")
	at := time.Unix(1_700_000_000, 0)
	f.Fuzz(func(t *testing.T, output string) {
		report, _, err := parseProxmoxGuestDockerInventory(output, models.Container{VMID: 101, Name: "docker1"}, at)
		if err != nil {
			return
		}
		if _, err := json.Marshal(report); err != nil {
			t.Fatalf("encode report: %v", err)
		}
	})
}

// Container configuration is hand-edited text on the node.
func FuzzContainerConfig(f *testing.F) {
	f.Add([]byte(`{"net0":"name=eth0,bridge=vmbr0,hwaddr=AA:BB:CC:DD:EE:FF,ip=10.0.0.2/24,ip6=auto","rootfs":"local:101/vm-101-disk-0.raw,size=8G","mp0":"tank:sub,mp=/data,size=1e99T","ostype":"debian","onboot":1}`))
	f.Add([]byte(`{"net0":"ip=","rootfs":",","mp0":"=,=","ostype":"","onboot":"x","ostemplate":"oci:x"}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		var config map[string]any
		if json.Unmarshal(raw, &config) != nil {
			return
		}
		networks := parseContainerConfigNetworks(config)
		containerConfigLeavesAddressesOpen(config)
		container := models.Container{}
		for _, detail := range networks {
			mergeContainerNetworkInterface(&container.NetworkInterfaces, detail)
		}
		container.Disks = convertContainerDiskInfo(&proxmox.Container{}, parseContainerMountMetadata(config))
		container.OSName = extractContainerOSType(config)
		extractContainerRootDeviceFromConfig(config)
		extractContainerOSTemplate(config)
		isOCIContainerByConfig(config)
		parseProxmoxOnBoot(config)
		ensureContainerRootDiskEntry(&container)
		if _, err := json.Marshal(container); err != nil {
			t.Fatalf("encode container: %v", err)
		}
	})
}
