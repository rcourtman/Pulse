package config

import (
	"strconv"
	"strings"
)

// RenameInstance moves the records of a Proxmox VE connection's guests to its
// new name. Guest IDs start with the connection name, so without this a rename
// leaves every link, note and tag behind.
func (s *GuestMetadataStore) RenameInstance(oldName, newName string) error {
	oldPrefix, newPrefix := oldName+":", newName+":"
	if oldPrefix == ":" || newPrefix == ":" || oldPrefix == newPrefix {
		return nil
	}
	return s.UpdateAll(func(records map[string]*GuestMetadata) bool {
		moved := make(map[string]*GuestMetadata)
		for id, meta := range records {
			guest, ok := strings.CutPrefix(id, oldPrefix)
			if !ok || meta == nil {
				continue
			}
			node, vmid, ok := strings.Cut(guest, ":")
			if _, err := strconv.Atoi(vmid); !ok || node == "" || err != nil {
				continue
			}
			moved[newPrefix+guest] = meta
			delete(records, id)
		}
		for id, meta := range moved {
			// A record left from an earlier rename back and forth is only worth
			// keeping when the live one has nothing a person entered.
			if existing := records[id]; existing == nil || meta.hasUserFields() || !existing.hasUserFields() {
				records[id] = meta
			}
		}
		return len(moved) > 0
	})
}

func (m *GuestMetadata) hasUserFields() bool {
	return m.CustomURL != "" || m.Description != "" || len(m.Tags) > 0 || len(m.Notes) > 0 || len(m.IgnoredMetrics) > 0
}
