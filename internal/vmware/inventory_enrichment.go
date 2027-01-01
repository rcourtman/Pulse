package vmware

import (
	"errors"
	"strings"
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

// isOptionalReadError reports whether an optional read may fail with err without
// failing the whole refresh.
func isOptionalReadError(err error) bool {
	var connectionErr *ConnectionError
	return errors.As(err, &connectionErr) && connectionErr != nil &&
		isNonFatalInventoryEnrichmentCategory(connectionErr.Category)
}

func isNonFatalInventoryEnrichmentCategory(category string) bool {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "permission", "not_found", "unavailable", "endpoint":
		return true
	default:
		return false
	}
}
