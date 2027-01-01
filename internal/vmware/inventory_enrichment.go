package vmware

import (
	"errors"
	"strings"

	"github.com/rs/zerolog/log"
)

func classifyInventoryEnrichmentIssue(stage, entityType, entityID string, err error) (*InventoryEnrichmentIssue, bool) {
	if err == nil {
		return nil, false
	}
	var connectionErr *ConnectionError
	if !errors.As(err, &connectionErr) || connectionErr == nil {
		return nil, false
	}
	if !isNonFatalInventoryEnrichmentCategory(connectionErr.Category) {
		return nil, false
	}
	return &InventoryEnrichmentIssue{
		Stage:      strings.TrimSpace(stage),
		EntityType: strings.TrimSpace(entityType),
		EntityID:   strings.TrimSpace(entityID),
		Category:   strings.TrimSpace(connectionErr.Category),
		Message:    strings.TrimSpace(connectionErr.Message),
	}, true
}

func isNonFatalInventoryEnrichmentCategory(category string) bool {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "permission", "not_found", "unavailable", "endpoint":
		return true
	default:
		return false
	}
}

// recovered turns a panic in one of the collection's goroutines into a failed
// read. The poller cannot recover it there, so it would end the whole server.
func recovered(read func() error) func() error {
	return func() (err error) {
		defer func() {
			if panicked := recover(); panicked != nil {
				log.Error().Str("component", "vmware_client").Interface("panic", panicked).Stack().
					Msg("Recovered from panic while reading VMware inventory")
				err = errors.New("internal error while reading VMware inventory")
			}
		}()
		return read()
	}
}
