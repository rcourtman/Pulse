package unifiedresources

import (
	"encoding/hex"
	"strings"
	"time"
)

const HostAPTTelemetryMaxClockSkew = 5 * time.Minute

func ValidHostAPTDigest(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) != len("sha256:")+64 || !strings.HasPrefix(value, "sha256:") {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	return err == nil && value == strings.ToLower(value)
}

func hostAPTTelemetryFresh(checkedAt, observedAt, now time.Time, maxAge time.Duration) bool {
	if checkedAt.IsZero() || observedAt.IsZero() || maxAge <= 0 {
		return false
	}
	checkedAt = checkedAt.UTC()
	observedAt = observedAt.UTC()
	now = now.UTC()
	if checkedAt.After(now.Add(HostAPTTelemetryMaxClockSkew)) || observedAt.After(now.Add(HostAPTTelemetryMaxClockSkew)) {
		return false
	}
	if observedAt.Before(checkedAt.Add(-HostAPTTelemetryMaxClockSkew)) {
		return false
	}
	return now.Sub(checkedAt) <= maxAge && now.Sub(observedAt) <= maxAge
}

func HostPackageUpdateTelemetryFresh(status *AgentPackageUpdateMeta, now time.Time) bool {
	return status != nil && hostAPTTelemetryFresh(status.CheckedAt, status.ObservedAt, now, HostPackageUpdateFreshness)
}

func HostStorageCleanupTelemetryFresh(status *AgentStorageCleanupMeta, now time.Time) bool {
	return status != nil && hostAPTTelemetryFresh(status.CheckedAt, status.ObservedAt, now, HostStorageCleanupFreshness)
}

// RunsProxmox reports whether a machine runs Proxmox itself. The agent installs
// with "apt-get upgrade", which holds packages back, and Proxmox warns that
// this can leave its own machines partly upgraded or broken.
func RunsProxmox(resource Resource) bool {
	if resource.Type != "" && resource.Type != ResourceTypeAgent {
		return false
	}
	// The agent inside a guest can carry the guest's Proxmox details. They say
	// what it runs on, not what it runs.
	inGuest := resource.Agent != nil && (resource.Agent.LinkedVMID != "" || resource.Agent.LinkedContainerID != "")
	return (resource.Proxmox != nil && !inGuest) || resource.PBS != nil || resource.PMG != nil ||
		(resource.Agent != nil && strings.Contains(strings.ToLower(resource.Agent.OSName), "proxmox"))
}
