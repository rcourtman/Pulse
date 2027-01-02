package alerts

import (
	"strconv"
	"strings"
)

// RenameConnectionOverrides moves the per-resource overrides of a Proxmox
// connection to its new name and reports whether any moved. Guests, backup
// servers and mail gateways are keyed by connection name, so without this a
// rename puts them back on the default thresholds. Only keys that can belong to
// no other resource are moved. nodeType is pve, pbs or pmg.
func RenameConnectionOverrides(overrides map[string]ThresholdConfig, nodeType, oldName, newName string) bool {
	if oldName == "" || newName == "" || oldName == newName {
		return false
	}
	moved := make(map[string]ThresholdConfig)
	for key, override := range overrides {
		if target := renamedConnectionOverrideKey(key, nodeType, oldName, newName); target != "" {
			moved[target] = override
			delete(overrides, key)
		}
	}
	for key, override := range moved {
		overrides[key] = override
	}
	return len(moved) > 0
}

func renamedConnectionOverrideKey(key, nodeType, oldName, newName string) string {
	switch nodeType {
	case "pbs", "pmg":
		prefix := nodeType + "-"
		if key == prefix+oldName {
			return prefix + newName
		}
		if datastore, ok := strings.CutPrefix(key, prefix+oldName+"/"); ok && nodeType == "pbs" {
			return prefix + newName + "/" + datastore
		}
	case "pve":
		base, disk := key, ""
		if rest, ok := strings.CutPrefix(key, "guest-disk:"); ok {
			split := strings.LastIndex(rest, "/disk:")
			if split < 0 {
				return ""
			}
			base, disk = rest[:split], rest[split:]
		}
		target := renamedGuestOverrideKey(base, oldName, newName)
		if target == "" || disk == "" {
			return target
		}
		return "guest-disk:" + target + disk
	}
	return ""
}

// renamedGuestOverrideKey handles guest:<connection>:<vmid> and
// <connection>:<node>:<vmid>.
func renamedGuestOverrideKey(key, oldName, newName string) string {
	if vmid, ok := strings.CutPrefix(key, "guest:"+oldName+":"); ok && isGuestVMID(vmid) {
		return "guest:" + newName + ":" + vmid
	}
	rest, ok := strings.CutPrefix(key, oldName+":")
	if !ok {
		return ""
	}
	node, vmid, ok := strings.Cut(rest, ":")
	if !ok || node == "" || !isGuestVMID(vmid) {
		return ""
	}
	return newName + ":" + rest
}

func isGuestVMID(value string) bool {
	vmid, err := strconv.Atoi(value)
	return err == nil && vmid > 0
}
