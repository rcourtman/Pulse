package config

import (
	"time"

	"github.com/rs/zerolog"
)

type normalizationDiagnostic struct {
	event   *zerolog.Event
	message string
}

// A nil sink preserves immediate logging for independent normalizer calls.
// Runtime config saves collect the diagnostics until policy publication.
type normalizationLog func(normalizationDiagnostic)

func (report normalizationLog) record(event *zerolog.Event, message string) {
	if event == nil {
		return
	}
	if report == nil {
		event.Msg(message)
		return
	}
	report(normalizationDiagnostic{event: event, message: message})
}

// NormalizeForRuntime prepares owned config for publication without writing to
// the diagnostic sink. Call emit once, if non-nil, after releasing the policy
// lock. The returned quiet-hours location belongs to the normalized policy.
func NormalizeForRuntime(config *AlertConfig) (loc *time.Location, emit func()) {
	var pending []normalizationDiagnostic
	report := normalizationLog(func(d normalizationDiagnostic) { pending = append(pending, d) })

	NormalizeAlertConfigAliases(config)
	NormalizeStorageDefaults(config)
	report.normalizeDockerDefaults(config)
	NormalizePMGDefaults(config)
	report.normalizePBSDefaults(config)
	NormalizeSnapshotDefaults(config)
	NormalizeBackupDefaults(config)
	rehomeLegacyHostDiskOverrides(config)
	NormalizeRecoveryOverrides(config)
	report.normalizeNodeDefaults(config)
	report.normalizeAgentDefaults(config)
	report.normalizeKubernetesDefaults(config)
	report.normalizeTrueNASDefaults(config)
	report.normalizeVMwareDefaults(config)
	NormalizeGeneralSettings(config)
	NormalizeTimeThresholds(config)
	config.MetricEvaluationWindows = NormalizeMetricEvaluationWindows(config.MetricEvaluationWindows)
	config.GuestDefaults.PoweredOffSeverity = NormalizePoweredOffSeverity(config.GuestDefaults.PoweredOffSeverity)
	config.NodeDefaults.PoweredOffSeverity = NormalizePoweredOffSeverity(config.NodeDefaults.PoweredOffSeverity)
	config.DockerIgnoredContainerPrefixes = NormalizeDockerIgnoredPrefixes(config.DockerIgnoredContainerPrefixes)
	config.Schedule.InitialNotify = NormalizeNotificationDeliveryTarget(config.Schedule.InitialNotify)
	NormalizeEscalationConfig(&config.Schedule.Escalation)

	report.validateHysteresisThresholds(config)
	loc = report.validateQuietHoursTimezone(config)
	if len(pending) == 0 {
		return loc, nil
	}
	return loc, func() {
		for _, d := range pending {
			d.event.Msg(d.message)
		}
	}
}
