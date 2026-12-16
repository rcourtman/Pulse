package host

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKernelInventoryContract(t *testing.T) {
	image := KernelImage{Package: "linux-image-6.12.121+deb13-amd64", Version: "6.12.121-1", Architecture: "amd64", Release: "6.12.121+deb13-amd64"}
	k := &KernelInventory{Images: []KernelImage{image}}
	b, err := json.Marshal(PackageUpdateStatus{KernelInventory: k})
	if err != nil || strings.Contains(string(b), "kernelInventory") != DevelopmentAPTMetadata {
		t.Fatalf("development field: %s %v", b, err)
	}
	if !DevelopmentAPTMetadata {
		if k.Validated() != nil || k.Clone() != nil {
			t.Fatal("release retained inventory")
		}
		return
	}
	for _, im := range []KernelImage{
		image,
		{"linux-image-unsigned-6.8.0-107-generic", "6.8.0-107.107~22.04.1", "amd64", "6.8.0-107-generic"},
		{"linux-image-6.12.121+deb13-amd64-unsigned", "6.12.121-1", "amd64", "6.12.121+deb13-amd64"},
		{"pve-kernel-6.2.16-5-pve", "6.2.16-6", "amd64", "6.2.16-5-pve"},
		{"proxmox-kernel-7.0.14-34-pve-signed", "7.0.14-34", "amd64", "7.0.14-34-pve"},
	} {
		input := &KernelInventory{Images: []KernelImage{im}}
		out := input.Validated()
		if out.Unverified || len(out.Images) != 1 || out.Images[0] != im {
			t.Fatal(im)
		}
		out.Images[0].Package = "changed"
		if input.Images[0] != im {
			t.Fatal("aliased inventory")
		}
	}
	invalid := image
	invalid.Version = "/private/path"
	for _, bad := range []*KernelInventory{
		{}, {Images: []KernelImage{image, invalid}}, {Images: []KernelImage{image, image}},
		{Images: make([]KernelImage, MaxKernelImages+1)}, {Unverified: true, Images: k.Images},
		{Images: []KernelImage{{Package: "unrelated", Version: "1", Release: "1", Architecture: "amd64"}}},
	} {
		if out := bad.Validated(); !out.Unverified || len(out.Images) != 0 {
			t.Fatal("partial or invalid inventory forwarded")
		}
	}
}
