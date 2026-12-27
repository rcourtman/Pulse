package monitoring

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// containerNetworkDetails holds parsed network interface information from container config.
type containerNetworkDetails struct {
	Name      string
	MAC       string
	Addresses []string
	// Where Proxmox plugs the device in. An empty Bridge means not known.
	Bridge   string
	VLAN     int
	Firewall bool
}

// containerMountMetadata holds parsed mount point information from container config.
type containerMountMetadata struct {
	Key        string
	Mountpoint string
	Source     string
	Size       int64
}

// ensureContainerRootDiskEntry adds a root disk entry to a container if none exists.
func ensureContainerRootDiskEntry(container *models.Container) {
	if container == nil || len(container.Disks) > 0 {
		return
	}

	total := container.Disk.Total
	used := container.Disk.Used
	if total > 0 && used > total {
		used = total
	}

	free := total - used
	if free < 0 {
		free = 0
	}

	usage := container.Disk.Usage
	if total > 0 && usage <= 0 {
		usage = safePercentage(float64(used), float64(total))
	}

	container.Disks = []models.Disk{
		{
			Total:      total,
			Used:       used,
			Free:       free,
			Usage:      usage,
			Mountpoint: "/",
			Type:       "rootfs",
		},
	}
}

// convertContainerDiskInfo converts Proxmox container disk info to the models format.
// Mount points that only exist in the container config (the normal case — stock
// Proxmox reports no per-mount usage through the status API) are surfaced with
// the configured capacity and a -1 usage sentinel so they still appear in the UI.
func convertContainerDiskInfo(status *proxmox.Container, metadata map[string]containerMountMetadata) []models.Disk {
	disks := make([]models.Disk, 0)
	seen := make(map[string]struct{})

	if status != nil && len(status.DiskInfo) > 0 {
		for name, info := range status.DiskInfo {
			total := clampToInt64(info.Total)
			used := clampToInt64(info.Used)
			if total > 0 && used > total {
				used = total
			}
			free := total - used
			if free < 0 {
				free = 0
			}

			disk := models.Disk{
				Total: total,
				Used:  used,
				Free:  free,
			}

			if total > 0 {
				disk.Usage = safePercentage(float64(used), float64(total))
			}

			label := strings.TrimSpace(name)
			lowerLabel := strings.ToLower(label)
			metadataKey := lowerLabel
			if strings.EqualFold(label, "rootfs") || label == "" {
				metadataKey = "rootfs"
			}
			seen[metadataKey] = struct{}{}
			mountpoint := ""
			device := ""

			if metadata != nil {
				if meta, ok := metadata[metadataKey]; ok {
					mountpoint = strings.TrimSpace(meta.Mountpoint)
					device = strings.TrimSpace(meta.Source)
				}
			}

			if strings.EqualFold(label, "rootfs") || label == "" {
				if mountpoint == "" {
					mountpoint = "/"
				}
				disk.Type = "rootfs"
				if device == "" {
					device = sanitizeRootFSDevice(status.RootFS)
				}
			} else {
				if mountpoint == "" {
					mountpoint = label
				}
				disk.Type = lowerLabel
			}

			disk.Mountpoint = mountpoint
			if disk.Device == "" && device != "" {
				disk.Device = device
			}

			disks = append(disks, disk)
		}
	}

	if len(metadata) > 0 {
		keys := make([]string, 0, len(metadata))
		for key := range metadata {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			if _, ok := seen[key]; ok {
				continue
			}
			meta := metadata[key]
			if strings.TrimSpace(meta.Key) == "" {
				meta.Key = key
			}
			disks = append(disks, diskFromContainerMountMetadata(meta))
		}
	}

	if len(disks) > 1 {
		sort.SliceStable(disks, func(i, j int) bool {
			return disks[i].Mountpoint < disks[j].Mountpoint
		})
	}

	if len(disks) == 0 {
		return nil
	}

	return disks
}

// diskFromContainerMountMetadata builds a disk entry for a mount point known
// only from the container config. Capacity comes from the config's size
// parameter when present; live usage is unavailable, signalled by Usage -1.
func diskFromContainerMountMetadata(meta containerMountMetadata) models.Disk {
	diskType := strings.ToLower(strings.TrimSpace(meta.Key))
	if diskType == "" {
		diskType = "rootfs"
	}

	mountpoint := strings.TrimSpace(meta.Mountpoint)
	if mountpoint == "" {
		if diskType == "rootfs" {
			mountpoint = "/"
		} else {
			mountpoint = diskType
		}
	}

	disk := models.Disk{
		Mountpoint: mountpoint,
		Device:     strings.TrimSpace(meta.Source),
		Type:       diskType,
		Usage:      -1,
	}
	if meta.Size > 0 {
		disk.Total = meta.Size
	}
	return disk
}

// mergeContainerDisksPreservingExisting appends discovered disks to the
// existing list, keeping the existing entry when both describe the same mount.
func mergeContainerDisksPreservingExisting(existing, discovered []models.Disk) []models.Disk {
	if len(existing) == 0 {
		return discovered
	}
	if len(discovered) == 0 {
		return existing
	}

	merged := append([]models.Disk{}, existing...)
	seen := make(map[string]struct{}, len(existing))
	for _, disk := range existing {
		seen[containerDiskIdentity(disk)] = struct{}{}
	}

	for _, disk := range discovered {
		key := containerDiskIdentity(disk)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, disk)
	}

	if len(merged) > 1 {
		sort.SliceStable(merged, func(i, j int) bool {
			return merged[i].Mountpoint < merged[j].Mountpoint
		})
	}

	return merged
}

func containerDiskIdentity(disk models.Disk) string {
	if mountpoint := strings.ToLower(strings.TrimSpace(disk.Mountpoint)); mountpoint != "" {
		return "mount:" + mountpoint
	}
	if diskType := strings.ToLower(strings.TrimSpace(disk.Type)); diskType != "" {
		return "type:" + diskType
	}
	return "device:" + strings.ToLower(strings.TrimSpace(disk.Device))
}

// sanitizeRootFSDevice extracts the device path from a rootfs config string.
func sanitizeRootFSDevice(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	if idx := strings.Index(root, ","); idx != -1 {
		root = root[:idx]
	}
	return root
}

// parseContainerRawIPs extracts IP addresses from raw JSON data.
func parseContainerRawIPs(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var data interface{}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil
	}
	return collectIPsFromInterface(data)
}

// collectIPsFromInterface recursively extracts IP addresses from various data types.
func collectIPsFromInterface(value interface{}) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		return sanitizeGuestAddressStrings(v)
	case []interface{}:
		results := make([]string, 0, len(v))
		for _, item := range v {
			results = append(results, collectIPsFromInterface(item)...)
		}
		return results
	case []string:
		results := make([]string, 0, len(v))
		for _, item := range v {
			results = append(results, sanitizeGuestAddressStrings(item)...)
		}
		return results
	case map[string]interface{}:
		results := make([]string, 0)
		for _, key := range []string{"ip", "ip6", "ipv4", "ipv6", "address", "value"} {
			if val, ok := v[key]; ok {
				results = append(results, collectIPsFromInterface(val)...)
			}
		}
		return results
	case json.Number:
		return sanitizeGuestAddressStrings(v.String())
	default:
		return nil
	}
}

// sanitizeGuestAddressStrings cleans and validates IP address strings.
func sanitizeGuestAddressStrings(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}

	lower := strings.ToLower(value)
	switch lower {
	case "dhcp", "manual", "static", "auto", "none", "n/a", "unknown", "0.0.0.0", "::", "::1":
		return nil
	}

	parts := strings.FieldsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';'
	})

	if len(parts) > 1 {
		results := make([]string, 0, len(parts))
		for _, part := range parts {
			results = append(results, sanitizeGuestAddressStrings(part)...)
		}
		return results
	}

	if idx := strings.Index(value, "/"); idx > 0 {
		value = strings.TrimSpace(value[:idx])
	}

	lower = strings.ToLower(value)

	if idx := strings.Index(value, "%"); idx > 0 {
		value = strings.TrimSpace(value[:idx])
		lower = strings.ToLower(value)
	}

	if strings.HasPrefix(value, "127.") || strings.HasPrefix(lower, "0.0.0.0") {
		return nil
	}

	if strings.HasPrefix(lower, "fe80") {
		return nil
	}

	if strings.HasPrefix(lower, "::1") {
		return nil
	}

	return []string{value}
}

// dedupeStringsPreserveOrder removes duplicates from a string slice while preserving order.
func dedupeStringsPreserveOrder(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		result = append(result, v)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// parseContainerConfigNetworks extracts network interface details from container config.
func parseContainerConfigNetworks(config map[string]interface{}) []containerNetworkDetails {
	if len(config) == 0 {
		return nil
	}

	keys := make([]string, 0, len(config))
	for key := range config {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), "net") {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)

	results := make([]containerNetworkDetails, 0, len(keys))
	for _, key := range keys {
		raw := fmt.Sprint(config[key])
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		detail := containerNetworkDetails{}
		parts := strings.Split(raw, ",")
		for _, part := range parts {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			value := strings.TrimSpace(kv[1])
			switch k {
			case "name":
				detail.Name = value
			case "hwaddr", "mac", "macaddr":
				detail.MAC = strings.ToUpper(value)
			case "ip", "ip6", "ips", "ip6addr", "ip6prefix":
				detail.Addresses = append(detail.Addresses, sanitizeGuestAddressStrings(value)...)
			case "bridge":
				detail.Bridge = value
			case "tag":
				detail.VLAN = parseProxmoxVLANTag(value)
			case "firewall":
				detail.Firewall = parseProxmoxFlag(value)
			}
		}

		if detail.Name == "" {
			detail.Name = strings.TrimSpace(key)
		}
		if len(detail.Addresses) > 0 {
			detail.Addresses = dedupeStringsPreserveOrder(detail.Addresses)
		}

		if detail.Name != "" || detail.MAC != "" || len(detail.Addresses) > 0 {
			results = append(results, detail)
		}
	}

	if len(results) == 0 {
		return nil
	}

	return results
}

// containerConfigLeavesAddressesOpen reports whether a network device's address
// is decided while the container runs: by DHCP, by IPv6 autoconfiguration, or
// inside the container ("manual", or no address given at all).
func containerConfigLeavesAddressesOpen(config map[string]interface{}) bool {
	for key, raw := range config {
		if !proxmoxNetDeviceKey.MatchString(strings.ToLower(strings.TrimSpace(key))) {
			continue
		}
		hasAddress := false
		for _, part := range strings.Split(fmt.Sprint(raw), ",") {
			name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch strings.ToLower(strings.TrimSpace(name)) {
			case "ip", "ip6":
				switch strings.ToLower(strings.TrimSpace(value)) {
				case "dhcp", "auto", "manual":
					return true
				case "":
				default:
					hasAddress = true
				}
			}
		}
		if !hasAddress {
			return true
		}
	}
	return false
}

// parseContainerMountMetadata extracts mount point metadata from container config.
func parseContainerMountMetadata(config map[string]interface{}) map[string]containerMountMetadata {
	if len(config) == 0 {
		return nil
	}

	results := make(map[string]containerMountMetadata)
	for rawKey, rawValue := range config {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key != "rootfs" && !strings.HasPrefix(key, "mp") {
			continue
		}

		value := strings.TrimSpace(fmt.Sprint(rawValue))
		if value == "" {
			continue
		}

		meta := containerMountMetadata{
			Key: key,
		}

		parts := strings.Split(value, ",")
		if len(parts) > 0 {
			meta.Source = strings.TrimSpace(parts[0])
		}

		for _, part := range parts[1:] {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			switch k {
			case "mp", "mountpoint":
				meta.Mountpoint = v
			case "size":
				meta.Size = parseProxmoxVolumeSize(v)
			}
		}

		if meta.Mountpoint == "" && key == "rootfs" {
			meta.Mountpoint = "/"
		}

		results[key] = meta
	}

	if len(results) == 0 {
		return nil
	}

	return results
}

// parseProxmoxVolumeSize parses a Proxmox volume size parameter (e.g. "8G",
// "512M") into bytes. Proxmox writes sizes as a number with an optional binary
// K/M/G/T suffix; a bare number is bytes. Returns 0 when the value cannot be
// parsed.
func parseProxmoxVolumeSize(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}

	multiplier := float64(1)
	switch value[len(value)-1] {
	case 'K', 'k':
		multiplier = 1 << 10
		value = value[:len(value)-1]
	case 'M', 'm':
		multiplier = 1 << 20
		value = value[:len(value)-1]
	case 'G', 'g':
		multiplier = 1 << 30
		value = value[:len(value)-1]
	case 'T', 't':
		multiplier = 1 << 40
		value = value[:len(value)-1]
	}

	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return 0
	}
	bytes := parsed * multiplier
	if bytes > math.MaxInt64 {
		return 0
	}
	return int64(math.Round(bytes))
}

// mergeContainerNetworkInterface merges network interface details into the target slice.
func mergeContainerNetworkInterface(target *[]models.GuestNetworkInterface, detail containerNetworkDetails) {
	if target == nil {
		return
	}
	if len(detail.Addresses) > 0 {
		detail.Addresses = dedupeStringsPreserveOrder(detail.Addresses)
	}

	findMatch := func() int {
		for i := range *target {
			if detail.Name != "" && (*target)[i].Name != "" && strings.EqualFold((*target)[i].Name, detail.Name) {
				return i
			}
			if detail.MAC != "" && (*target)[i].MAC != "" && strings.EqualFold((*target)[i].MAC, detail.MAC) {
				return i
			}
		}
		return -1
	}

	if idx := findMatch(); idx >= 0 {
		if detail.Name != "" && (*target)[idx].Name == "" {
			(*target)[idx].Name = detail.Name
		}
		if detail.MAC != "" && (*target)[idx].MAC == "" {
			(*target)[idx].MAC = detail.MAC
		}
		if len(detail.Addresses) > 0 {
			combined := append((*target)[idx].Addresses, detail.Addresses...)
			(*target)[idx].Addresses = dedupeStringsPreserveOrder(combined)
		}
		// Configuration is merged after the live status, and it is what the
		// next start will use, so a placement it names wins.
		if detail.Bridge != "" {
			(*target)[idx].Bridge = detail.Bridge
			(*target)[idx].VLAN = detail.VLAN
			(*target)[idx].Firewall = detail.Firewall
		}
		return
	}

	newIface := models.GuestNetworkInterface{
		Name: detail.Name,
		MAC:  detail.MAC,
	}
	if detail.Bridge != "" {
		newIface.Bridge = detail.Bridge
		newIface.VLAN = detail.VLAN
		newIface.Firewall = detail.Firewall
	}
	if len(detail.Addresses) > 0 {
		newIface.Addresses = dedupeStringsPreserveOrder(detail.Addresses)
	}
	*target = append(*target, newIface)
}

// extractContainerRootDeviceFromConfig extracts the root device path from container config.
func extractContainerRootDeviceFromConfig(config map[string]interface{}) string {
	if len(config) == 0 {
		return ""
	}
	raw, ok := config["rootfs"]
	if !ok {
		return ""
	}

	value := strings.TrimSpace(fmt.Sprint(raw))
	if value == "" {
		return ""
	}

	parts := strings.Split(value, ",")
	device := strings.TrimSpace(parts[0])
	return device
}

// lxcOSTypeDisplayNames maps Proxmox LXC ostype values to human-readable OS names.
// See: https://pve.proxmox.com/wiki/Manual:_pct.conf
var lxcOSTypeDisplayNames = map[string]string{
	"alpine":    "Alpine Linux",
	"archlinux": "Arch Linux",
	"centos":    "CentOS",
	"debian":    "Debian",
	"devuan":    "Devuan",
	"fedora":    "Fedora",
	"gentoo":    "Gentoo",
	"nixos":     "NixOS",
	"opensuse":  "openSUSE",
	"ubuntu":    "Ubuntu",
	"unmanaged": "Unmanaged",
}

// extractContainerOSType extracts and normalizes the ostype from container config.
// Returns a human-readable OS name (e.g., "Ubuntu", "Debian", "Alpine Linux").
func extractContainerOSType(config map[string]interface{}) string {
	if len(config) == 0 {
		return ""
	}

	raw, ok := config["ostype"]
	if !ok {
		return ""
	}

	ostype := strings.TrimSpace(strings.ToLower(fmt.Sprint(raw)))
	if ostype == "" {
		return ""
	}

	// Return display name if known, otherwise capitalize the ostype
	if displayName, found := lxcOSTypeDisplayNames[ostype]; found {
		return displayName
	}

	// Fallback: capitalize first letter
	if len(ostype) > 0 {
		return strings.ToUpper(ostype[:1]) + ostype[1:]
	}
	return ostype
}

// parseProxmoxOnBoot extracts the onboot (autostart) setting from a Proxmox
// guest config map. Returns nil only when the config is empty/unavailable or
// the value is unrecognised. When the onboot key is absent from a valid config,
// returns false because Proxmox's default is "do not start on boot".
func parseProxmoxOnBoot(config map[string]interface{}) *bool {
	if len(config) == 0 {
		return nil
	}
	raw, ok := config["onboot"]
	if !ok || raw == nil {
		v := false
		return &v
	}
	s := strings.TrimSpace(fmt.Sprint(raw))
	if s == "" {
		return nil
	}
	if s == "1" || strings.EqualFold(s, "yes") || strings.EqualFold(s, "true") {
		v := true
		return &v
	}
	if s == "0" || strings.EqualFold(s, "no") || strings.EqualFold(s, "false") {
		v := false
		return &v
	}
	return nil
}

// extractContainerOSTemplate extracts the ostemplate value from container config.
// This is the template used to create the container, which may be an LXC template
// or an OCI image reference (Proxmox VE 9.1+).
func extractContainerOSTemplate(config map[string]interface{}) string {
	if len(config) == 0 {
		return ""
	}

	// Try common field names for the template
	for _, key := range []string{"ostemplate", "template"} {
		if raw, ok := config[key]; ok {
			if value := strings.TrimSpace(fmt.Sprint(raw)); value != "" {
				return value
			}
		}
	}

	return ""
}

// isOCITemplate returns true if the ostemplate string indicates an OCI container image.
// Proxmox VE 9.1+ supports pulling OCI images from registries like Docker Hub.
// OCI templates typically have formats like:
//   - "oci:docker.io/library/alpine:latest"
//   - "docker:alpine:latest"
//   - "local:vztmpl/oci-alpine-latest.tar.gz" (pulled OCI image stored locally)
func isOCITemplate(template string) bool {
	if template == "" {
		return false
	}

	template = strings.ToLower(strings.TrimSpace(template))

	// Explicit OCI prefix
	if strings.HasPrefix(template, "oci:") {
		return true
	}

	// Docker Hub shorthand (docker:image:tag)
	if strings.HasPrefix(template, "docker:") {
		return true
	}

	// Check for common OCI registry URLs
	ociRegistries := []string{
		"docker.io/",
		"ghcr.io/",
		"gcr.io/",
		"quay.io/",
		"registry.hub.docker.com/",
		"mcr.microsoft.com/",
		"public.ecr.aws/",
	}
	for _, registry := range ociRegistries {
		if strings.Contains(template, registry) {
			return true
		}
	}

	// Check for locally stored OCI images (typically have "oci" in the filename)
	// e.g., "local:vztmpl/oci-alpine-3.18.tar.xz"
	if strings.Contains(template, "/oci-") || strings.Contains(template, "/oci_") {
		return true
	}

	return false
}

// isOCIContainerByConfig detects OCI containers by examining their configuration.
// Proxmox VE 9.1+ OCI containers have specific config markers:
//   - "entrypoint" field is set (only OCI containers have this)
//   - "ostype" is often "unmanaged" for OCI containers
//   - "cmode" is often "console" for OCI containers
//
// This is useful because Proxmox doesn't persist the ostemplate after container creation.
func isOCIContainerByConfig(config map[string]interface{}) bool {
	if len(config) == 0 {
		return false
	}

	// Primary indicator: OCI containers have an "entrypoint" field
	// Traditional LXC containers don't have this field
	if _, hasEntrypoint := config["entrypoint"]; hasEntrypoint {
		return true
	}

	// Secondary check: "unmanaged" ostype with console cmode is a strong hint
	// (though not definitive as users could manually configure this)
	ostype, _ := config["ostype"].(string)
	cmode, _ := config["cmode"].(string)
	if ostype == "unmanaged" && cmode == "console" {
		// Check for other OCI indicators like lxc.signal.halt: SIGTERM
		// (which is set by Proxmox for OCI containers)
		if lxc, ok := config["lxc"]; ok {
			lxcStr := fmt.Sprint(lxc)
			if strings.Contains(lxcStr, "lxc.signal.halt") {
				return true
			}
		}
	}

	return false
}
