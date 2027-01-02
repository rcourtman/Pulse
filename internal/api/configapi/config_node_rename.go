package configapi

import (
	"context"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

func connectionNames(cfg *config.Config, nodeType string) []string {
	var names []string
	switch nodeType {
	case "pve":
		for _, instance := range cfg.PVEInstances {
			names = append(names, instance.Name)
		}
	case "pbs":
		for _, instance := range cfg.PBSInstances {
			names = append(names, instance.Name)
		}
	case "pmg":
		for _, instance := range cfg.PMGInstances {
			names = append(names, instance.Name)
		}
	}
	return names
}

// followConnectionRename moves what people attached to a connection's resources
// to its new name: guest links, notes and tags, and alert overrides. Call it
// after the connection is saved and before the monitor reloads. The rename
// stands when a move fails, and the records stay under the old name.
func (h *ConfigHandlers) followConnectionRename(ctx context.Context, nodeType, oldName, newName string) {
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	// Older configurations can hold two connections with one name. Records that
	// may belong to the other one are left alone.
	withNewName := 0
	for _, name := range connectionNames(h.getConfig(ctx), nodeType) {
		if name == oldName {
			return
		}
		if name == newName {
			withNewName++
		}
	}
	persistence := h.getPersistence(ctx)
	if withNewName != 1 || persistence == nil {
		return
	}

	if nodeType == "pve" {
		if err := persistence.GetGuestMetadataStore().RenameInstance(oldName, newName); err != nil {
			log.Error().Err(err).Str("from", oldName).Str("to", newName).Msg("Failed to move guest links and notes to the renamed connection")
		}
	}
	alertConfig, err := persistence.LoadAlertConfig()
	if err != nil {
		log.Error().Err(err).Str("from", oldName).Str("to", newName).Msg("Failed to read alert overrides for the renamed connection")
		return
	}
	if !alerts.RenameConnectionOverrides(alertConfig.Overrides, nodeType, oldName, newName) {
		return
	}
	if err := persistence.SaveAlertConfig(*alertConfig); err != nil {
		log.Error().Err(err).Str("from", oldName).Str("to", newName).Msg("Failed to move alert overrides to the renamed connection")
	}
}
