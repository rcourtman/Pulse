package host

import (
	"regexp"
	"slices"
	"strings"
)

const MaxKernelImages = 32

// AllowsKernelInventory checks the original wire permissions on both
// ingestion and replay. Replay also needs the current local permissions.
func (r *Report) AllowsKernelInventory() bool {
	return DevelopmentAPTMetadata && r.Agent.Version == "dev" && r.Host.KernelInventoryEnabled &&
		r.Host.APTChecksEnabled != nil && *r.Host.APTChecksEnabled
}

// KernelInventory shares its enclosing APT snapshot's check time. A missing
// inventory carries no evidence. An inconclusive check never reports a count.
type KernelInventory struct {
	Unverified bool          `json:"unverified,omitempty"`
	Images     []KernelImage `json:"images,omitempty"`
}

// KernelImage identifies a package and the release recorded in its manifest.
// Neither bootability nor the running kernel can be inferred from this record.
type KernelImage struct {
	Package      string `json:"package"`
	Version      string `json:"version"`
	Architecture string `json:"architecture"`
	Release      string `json:"release"`
}

func (k *KernelInventory) IsZero() bool { return !DevelopmentAPTMetadata || k == nil }

func (k *KernelInventory) Clone() *KernelInventory {
	if k.IsZero() {
		return nil
	}
	return &KernelInventory{Unverified: k.Unverified, Images: slices.Clone(k.Images)}
}

var (
	kernelRelease        = regexp.MustCompile(`^[0-9][a-z0-9.+~-]{0,126}$`)
	kernelPackageVersion = regexp.MustCompile(`^[0-9][a-zA-Z0-9.+:~-]{0,127}$`)
	kernelArchitecture   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
)

func (i KernelImage) valid() bool {
	if !kernelRelease.MatchString(i.Release) || !kernelPackageVersion.MatchString(i.Version) || !kernelArchitecture.MatchString(i.Architecture) {
		return false
	}
	switch i.Package {
	case "linux-image-" + i.Release, "linux-image-unsigned-" + i.Release, "linux-image-" + i.Release + "-unsigned":
		return true
	case "pve-kernel-" + i.Release, "proxmox-kernel-" + i.Release, "proxmox-kernel-" + i.Release + "-signed":
		return strings.HasSuffix(i.Release, "-pve")
	}
	return false
}

// Validated rejects partial, duplicate or unrelated records as a unit. Never
// forward paths or diagnostics from the collector or from a queued report.
func (k *KernelInventory) Validated() *KernelInventory {
	if k.IsZero() {
		return nil
	}
	unknown := &KernelInventory{Unverified: true}
	if k.Unverified || len(k.Images) == 0 || len(k.Images) > MaxKernelImages {
		return unknown
	}
	seen := make(map[string]bool, len(k.Images))
	for _, img := range k.Images {
		if !img.valid() || seen[img.Release] {
			return unknown
		}
		seen[img.Release] = true
	}
	return k.Clone()
}
