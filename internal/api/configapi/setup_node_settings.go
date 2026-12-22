package configapi

import (
	"context"
	"errors"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// setupNodeSettings are the optional choices made in the add dialog before the
// setup command is generated. They ride the setup token, like the connection
// name, and apply only when auto-registration creates a connection. They never
// carry credentials or certificate trust, and never change a saved connection.
type setupNodeSettings struct {
	GuestURL string `json:"guestURL,omitempty"`

	MonitorBackups *bool `json:"monitorBackups,omitempty"`

	// PVE only
	MonitorVMs                 *bool    `json:"monitorVMs,omitempty"`
	MonitorContainers          *bool    `json:"monitorContainers,omitempty"`
	MonitorStorage             *bool    `json:"monitorStorage,omitempty"`
	MonitorPhysicalDisks       *bool    `json:"monitorPhysicalDisks,omitempty"`
	PhysicalDiskPollingMinutes *int     `json:"physicalDiskPollingMinutes,omitempty"`
	IncludeNodes               []string `json:"includeNodes,omitempty"`
	ExcludeNodes               []string `json:"excludeNodes,omitempty"`

	// PBS only
	MonitorDatastores    *bool    `json:"monitorDatastores,omitempty"`
	MonitorSyncJobs      *bool    `json:"monitorSyncJobs,omitempty"`
	MonitorVerifyJobs    *bool    `json:"monitorVerifyJobs,omitempty"`
	MonitorPruneJobs     *bool    `json:"monitorPruneJobs,omitempty"`
	MonitorGarbageJobs   *bool    `json:"monitorGarbageJobs,omitempty"`
	VerificationExpected *bool    `json:"verificationExpected,omitempty"`
	ExcludeDatastores    []string `json:"excludeDatastores,omitempty"`
}

// validate normalizes the node filters and rejects choices that belong to the
// other product, so a mismatch is reported instead of silently dropped.
func (s *setupNodeSettings) validate(nodeType string) error {
	if s == nil {
		return nil
	}
	pveOnly := s.MonitorVMs != nil || s.MonitorContainers != nil || s.MonitorStorage != nil ||
		s.MonitorPhysicalDisks != nil || s.PhysicalDiskPollingMinutes != nil ||
		s.IncludeNodes != nil || s.ExcludeNodes != nil
	pbsOnly := s.MonitorDatastores != nil || s.MonitorSyncJobs != nil || s.MonitorVerifyJobs != nil ||
		s.MonitorPruneJobs != nil || s.MonitorGarbageJobs != nil || s.VerificationExpected != nil ||
		s.ExcludeDatastores != nil
	if (nodeType == "pve" && pbsOnly) || (nodeType == "pbs" && pveOnly) {
		return errors.New("settings do not match type '" + nodeType + "'")
	}
	if s.PhysicalDiskPollingMinutes != nil && *s.PhysicalDiskPollingMinutes < 0 {
		return errors.New("physicalDiskPollingMinutes must not be negative")
	}

	var err error
	if s.IncludeNodes, err = validateAndNormalizePVENodeFilterList("includeNodes", s.IncludeNodes); err != nil {
		return err
	}
	s.ExcludeNodes, err = validateAndNormalizePVENodeFilterList("excludeNodes", s.ExcludeNodes)
	return err
}

func applyBoolSetting(target *bool, value *bool) {
	if value != nil {
		*target = *value
	}
}

func (s *setupNodeSettings) applyToPVE(node *config.PVEInstance) {
	if s == nil {
		return
	}
	node.GuestURL = s.GuestURL
	applyBoolSetting(&node.MonitorVMs, s.MonitorVMs)
	applyBoolSetting(&node.MonitorContainers, s.MonitorContainers)
	applyBoolSetting(&node.MonitorStorage, s.MonitorStorage)
	applyBoolSetting(&node.MonitorBackups, s.MonitorBackups)
	node.MonitorPhysicalDisks = s.MonitorPhysicalDisks
	if s.PhysicalDiskPollingMinutes != nil {
		node.PhysicalDiskPollingMinutes = *s.PhysicalDiskPollingMinutes
	}
	node.IncludeNodes = s.IncludeNodes
	node.ExcludeNodes = s.ExcludeNodes
}

func (s *setupNodeSettings) applyToPBS(node *config.PBSInstance) {
	if s == nil {
		return
	}
	node.GuestURL = s.GuestURL
	applyBoolSetting(&node.MonitorBackups, s.MonitorBackups)
	applyBoolSetting(&node.MonitorDatastores, s.MonitorDatastores)
	applyBoolSetting(&node.MonitorSyncJobs, s.MonitorSyncJobs)
	applyBoolSetting(&node.MonitorVerifyJobs, s.MonitorVerifyJobs)
	applyBoolSetting(&node.MonitorPruneJobs, s.MonitorPruneJobs)
	applyBoolSetting(&node.MonitorGarbageJobs, s.MonitorGarbageJobs)
	node.VerificationExpected = s.VerificationExpected
	node.ExcludeDatastores = s.ExcludeDatastores
}

// setupNodeSettingsContextKey carries the token's settings from validation to
// the auto-registration path within one request, like the desired name.
type setupNodeSettingsContextKey struct{}

func setupNodeSettingsFromContext(ctx context.Context) *setupNodeSettings {
	if ctx == nil {
		return nil
	}
	settings, _ := ctx.Value(setupNodeSettingsContextKey{}).(*setupNodeSettings)
	return settings
}
