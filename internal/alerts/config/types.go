package config

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
)

// AlertLevel represents the severity of an alert
type AlertLevel string

const (
	AlertLevelInfo     AlertLevel = "info"
	AlertLevelWarning  AlertLevel = "warning"
	AlertLevelCritical AlertLevel = "critical"
)

// NormalizeAlertLevel keeps the alert severity vocabulary stable at every
// persistence and API boundary. "error" is the only supported legacy alias:
// older mock/history payloads used it for connectivity failures, whose live
// alert equivalent is critical. Unknown values retain the historical warning
// fallback instead of accidentally becoming informational.
func NormalizeAlertLevel(level AlertLevel) AlertLevel {
	switch strings.ToLower(strings.TrimSpace(string(level))) {
	case string(AlertLevelInfo):
		return AlertLevelInfo
	case string(AlertLevelCritical), "error":
		return AlertLevelCritical
	default:
		return AlertLevelWarning
	}
}

// ActivationState represents the alert notification activation state
type ActivationState string

const (
	ActivationPending ActivationState = "pending_review"
	ActivationActive  ActivationState = "active"
	ActivationSnoozed ActivationState = "snoozed"
)

func NormalizePoweredOffSeverity(level AlertLevel) AlertLevel {
	switch strings.ToLower(string(level)) {
	case string(AlertLevelCritical):
		return AlertLevelCritical
	default:
		return AlertLevelWarning
	}
}

// HysteresisThreshold represents a threshold with hysteresis
type HysteresisThreshold struct {
	Trigger float64 `json:"trigger"` // Threshold to trigger alert
	Clear   float64 `json:"clear"`   // Threshold to clear alert
}

// ThresholdConfig represents threshold configuration
type ThresholdConfig struct {
	Disabled            bool                 `json:"disabled,omitempty"`            // Completely disable alerts for this guest
	DisableConnectivity bool                 `json:"disableConnectivity,omitempty"` // Disable node offline/connectivity/powered-off alerts
	PoweredOffSeverity  AlertLevel           `json:"poweredOffSeverity,omitempty"`  // Severity for powered-off alerts
	CPU                 *HysteresisThreshold `json:"cpu,omitempty"`
	Memory              *HysteresisThreshold `json:"memory,omitempty"`
	Disk                *HysteresisThreshold `json:"disk,omitempty"`
	DiskRead            *HysteresisThreshold `json:"diskRead,omitempty"`
	DiskWrite           *HysteresisThreshold `json:"diskWrite,omitempty"`
	NetworkIn           *HysteresisThreshold `json:"networkIn,omitempty"`
	NetworkOut          *HysteresisThreshold `json:"networkOut,omitempty"`
	Usage               *HysteresisThreshold `json:"usage,omitempty"`              // For storage devices
	Temperature         *HysteresisThreshold `json:"temperature,omitempty"`        // For node CPU temperature
	DiskTemperature     *HysteresisThreshold `json:"diskTemperature,omitempty"`    // For host SMART temperatures
	SMARTHealthFailure  *int                 `json:"smartHealthFailure,omitempty"` // 1 alerts on failed SMART health, 0 disables
	SMARTReallocated    *int64               `json:"smartReallocated,omitempty"`   // Reallocated-sector count; 0 disables
	SMARTPending        *int64               `json:"smartPending,omitempty"`       // Pending-sector count; 0 disables
	SMARTUncorrectable  *int64               `json:"smartUncorrectable,omitempty"` // Offline-uncorrectable count; 0 disables
	SMARTMediaErrors    *int64               `json:"smartMediaErrors,omitempty"`   // Media-error count; 0 disables
	SMARTCRCErrorDelta  *int64               `json:"smartCrcErrorDelta,omitempty"` // Increase between reports; 0 disables
	SMARTLifeWarning    *int                 `json:"smartLifeWarning,omitempty"`   // Remaining-life warning percentage; 0 disables
	SMARTLifeCritical   *int                 `json:"smartLifeCritical,omitempty"`  // Remaining-life critical percentage; 0 disables
	SMARTSpareWarning   *int                 `json:"smartSpareWarning,omitempty"`  // NVMe spare warning percentage; 0 disables
	SMARTSpareCritical  *int                 `json:"smartSpareCritical,omitempty"` // NVMe spare critical percentage; 0 disables
	Backup              *BackupAlertConfig   `json:"backup,omitempty"`
	Snapshot            *SnapshotAlertConfig `json:"snapshot,omitempty"`
	Note                *string              `json:"note,omitempty"`
}

// QuietHours represents quiet hours configuration
type QuietHours struct {
	Enabled  bool                  `json:"enabled"`
	Start    string                `json:"start"` // 24-hour format "HH:MM"
	End      string                `json:"end"`   // 24-hour format "HH:MM"
	Timezone string                `json:"timezone"`
	Days     map[string]bool       `json:"days"` // monday, tuesday, etc.
	Suppress QuietHoursSuppression `json:"suppress"`
}

// QuietHoursSuppression controls which alert categories are silenced during quiet hours.
type QuietHoursSuppression struct {
	Performance bool `json:"performance"`
	Storage     bool `json:"storage"`
	Offline     bool `json:"offline"`
}

// EscalationLevel represents an escalation rule
type EscalationLevel struct {
	After          int      `json:"after"`                    // minutes after initial alert
	Notify         string   `json:"notify"`                   // backward-compatible channel fallback
	DestinationIDs []string `json:"destinationIds,omitempty"` // exact logical destinations: email, apprise, webhook:<id>
}

// EscalationConfig represents alert escalation configuration
type EscalationConfig struct {
	Enabled        bool              `json:"enabled"`
	Levels         []EscalationLevel `json:"levels"`
	RepeatCritical bool              `json:"repeatCritical,omitempty"`
	RepeatEvery    int               `json:"repeatEvery,omitempty"` // minutes after the final level
}

// GroupingConfig represents alert grouping configuration
type GroupingConfig struct {
	Enabled bool `json:"enabled"`
	Window  int  `json:"window"`  // seconds
	ByNode  bool `json:"byNode"`  // Group alerts by node
	ByGuest bool `json:"byGuest"` // Group alerts by guest type
}

// ScheduleConfig represents alerting schedule configuration
type ScheduleConfig struct {
	QuietHours      QuietHours       `json:"quietHours"`
	Cooldown        int              `json:"cooldown"`        // minutes
	MaxAlertsHour   int              `json:"maxAlertsHour"`   // max alerts per hour per resource
	InitialNotify   string           `json:"initialNotify"`   // "email", "webhook", "apprise", or "all"
	NotifyOnResolve bool             `json:"notifyOnResolve"` // Send notification when alert clears
	Escalation      EscalationConfig `json:"escalation"`
	Grouping        GroupingConfig   `json:"grouping"`
}

// NormalizeNotificationDeliveryTarget keeps schedule delivery routing backward
// compatible while rejecting unknown values from persisted or API config.
func NormalizeNotificationDeliveryTarget(target string) string {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "email":
		return "email"
	case "webhook", "webhooks":
		return "webhook"
	case "apprise":
		return "apprise"
	default:
		return "all"
	}
}

const (
	MinEscalationDelayMinutes      = 5
	MaxEscalationDelayMinutes      = 180
	DefaultEscalationRepeatMinutes = 30
	MinEscalationRepeatMinutes     = 5
	MaxEscalationRepeatMinutes     = 180
	maxEscalationDestinations      = 32
)

// NormalizeEscalationDestinationIDs keeps exact escalation routing bounded and
// credential-free. Unknown identifiers are dropped rather than widening to all
// destinations; an empty result preserves the legacy channel fallback.
func NormalizeEscalationDestinationIDs(destinationIDs []string) []string {
	if len(destinationIDs) == 0 {
		return nil
	}
	result := make([]string, 0, min(len(destinationIDs), maxEscalationDestinations))
	seen := make(map[string]struct{}, len(destinationIDs))
	for _, raw := range destinationIDs {
		id := strings.TrimSpace(raw)
		valid := id == "email" || id == "apprise"
		if strings.HasPrefix(id, "webhook:") {
			webhookID := strings.TrimSpace(strings.TrimPrefix(id, "webhook:"))
			valid = webhookID != "" && len(webhookID) <= 128 && !strings.ContainsAny(webhookID, "\r\n\x00")
			if valid {
				id = "webhook:" + webhookID
			}
		}
		if !valid {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
		if len(result) == maxEscalationDestinations {
			break
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// NormalizeEscalationConfig applies the schedule safety bounds without
// inventing repeat behavior for configurations written by older releases.
func NormalizeEscalationConfig(config *EscalationConfig) {
	if config == nil {
		return
	}
	if len(config.Levels) > maxEscalationLevels {
		config.Levels = slices.Clone(config.Levels[:maxEscalationLevels])
	}
	for index := range config.Levels {
		config.Levels[index].After = max(MinEscalationDelayMinutes, min(MaxEscalationDelayMinutes, config.Levels[index].After))
		config.Levels[index].Notify = NormalizeNotificationDeliveryTarget(config.Levels[index].Notify)
		config.Levels[index].DestinationIDs = NormalizeEscalationDestinationIDs(config.Levels[index].DestinationIDs)
	}
	if !config.RepeatCritical || len(config.Levels) == 0 {
		config.RepeatCritical = false
		config.RepeatEvery = 0
		return
	}
	if config.RepeatEvery < MinEscalationRepeatMinutes || config.RepeatEvery > MaxEscalationRepeatMinutes {
		config.RepeatEvery = DefaultEscalationRepeatMinutes
	}
}

// FilterCondition represents a single filter condition
type FilterCondition struct {
	Type     string      `json:"type"` // "metric", "text", or "raw"
	Field    string      `json:"field,omitempty"`
	Operator string      `json:"operator,omitempty"`
	Value    interface{} `json:"value,omitempty"`
	RawText  string      `json:"rawText,omitempty"`
}

// FilterStack represents a collection of filters with logical operator
type FilterStack struct {
	Filters         []FilterCondition `json:"filters"`
	LogicalOperator string            `json:"logicalOperator"` // "AND" or "OR"
}

// CustomAlertRule represents a custom alert rule with filter conditions
type CustomAlertRule struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Description      string          `json:"description,omitempty"`
	FilterConditions FilterStack     `json:"filterConditions"`
	Thresholds       ThresholdConfig `json:"thresholds"`
	Priority         int             `json:"priority"`
	Enabled          bool            `json:"enabled"`
	Notifications    struct {
		Email *struct {
			Enabled    bool     `json:"enabled"`
			Recipients []string `json:"recipients"`
		} `json:"email,omitempty"`
		Webhook *struct {
			Enabled bool   `json:"enabled"`
			URL     string `json:"url"`
		} `json:"webhook,omitempty"`
	} `json:"notifications"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DockerThresholdConfig represents Docker-specific alert thresholds
type DockerThresholdConfig struct {
	CPU                      HysteresisThreshold `json:"cpu"`                                // CPU usage % threshold (default: 80%)
	Memory                   HysteresisThreshold `json:"memory"`                             // Memory usage % threshold (default: 85%)
	Disk                     HysteresisThreshold `json:"disk"`                               // Writable layer usage % threshold (default: 85%)
	RestartCount             int                 `json:"restartCount"`                       // Number of restarts to trigger alert (default: 3)
	RestartWindow            int                 `json:"restartWindow"`                      // Time window in seconds for restart loop detection (default: 300 = 5min)
	MemoryWarnPct            int                 `json:"memoryWarnPct"`                      // Memory limit % to trigger warning (default: 90)
	MemoryCriticalPct        int                 `json:"memoryCriticalPct"`                  // Memory limit % to trigger critical (default: 95)
	ServiceWarnGapPct        int                 `json:"serviceWarnGapPercent"`              // % of desired tasks missing to trigger warning (default: 10)
	ServiceCritGapPct        int                 `json:"serviceCriticalGapPercent"`          // % of desired tasks missing to trigger critical (default: 50)
	StateDisableConnectivity bool                `json:"stateDisableConnectivity,omitempty"` // Disable container offline/state alerts globally
	StatePoweredOffSeverity  AlertLevel          `json:"statePoweredOffSeverity,omitempty"`  // Default severity for container state/offline alerts
	UpdateAlertDelayHours    int                 `json:"updateAlertDelayHours,omitempty"`    // Hours to wait before alerting on available image updates (default: 24, -1 = disabled)
}

// PMGThresholdConfig represents Proxmox Mail Gateway-specific alert thresholds
type PMGThresholdConfig struct {
	QueueTotalWarning       int `json:"queueTotalWarning"`       // Total queue depth warning threshold (default: 500)
	QueueTotalCritical      int `json:"queueTotalCritical"`      // Total queue depth critical threshold (default: 1000)
	OldestMessageWarnMins   int `json:"oldestMessageWarnMins"`   // Oldest queued message age warning in minutes (default: 30)
	OldestMessageCritMins   int `json:"oldestMessageCritMins"`   // Oldest queued message age critical in minutes (default: 60)
	DeferredQueueWarn       int `json:"deferredQueueWarn"`       // Deferred queue depth warning (default: 200)
	DeferredQueueCritical   int `json:"deferredQueueCritical"`   // Deferred queue depth critical (default: 500)
	HoldQueueWarn           int `json:"holdQueueWarn"`           // Hold queue depth warning (default: 100)
	HoldQueueCritical       int `json:"holdQueueCritical"`       // Hold queue depth critical (default: 300)
	QuarantineSpamWarn      int `json:"quarantineSpamWarn"`      // Spam quarantine absolute warning (default: 2000)
	QuarantineSpamCritical  int `json:"quarantineSpamCritical"`  // Spam quarantine absolute critical (default: 5000)
	QuarantineVirusWarn     int `json:"quarantineVirusWarn"`     // Virus quarantine absolute warning (default: 2000)
	QuarantineVirusCritical int `json:"quarantineVirusCritical"` // Virus quarantine absolute critical (default: 5000)
	QuarantineGrowthWarnPct int `json:"quarantineGrowthWarnPct"` // Growth % to trigger warning (default: 25)
	QuarantineGrowthWarnMin int `json:"quarantineGrowthWarnMin"` // Minimum message growth for warning (default: 250)
	QuarantineGrowthCritPct int `json:"quarantineGrowthCritPct"` // Growth % to trigger critical (default: 50)
	QuarantineGrowthCritMin int `json:"quarantineGrowthCritMin"` // Minimum message growth for critical (default: 500)
}

// ThresholdCountUnset marks a Docker or PMG count threshold that the decoded
// JSON did not carry. These thresholds are plain ints where 0 is Off, so
// without a marker a value an older alerts.json predates would read as Off.
// NormalizeDockerDefaults and NormalizePMGDefaults replace it with the factory
// value before the config is used or saved.
const ThresholdCountUnset = math.MinInt32

func unsetDockerThresholdCounts() DockerThresholdConfig {
	return DockerThresholdConfig{
		RestartCount:      ThresholdCountUnset,
		RestartWindow:     ThresholdCountUnset,
		MemoryWarnPct:     ThresholdCountUnset,
		MemoryCriticalPct: ThresholdCountUnset,
	}
}

// UnmarshalJSON leaves count thresholds the JSON omits unset, so they take
// their factory value instead of Off.
func (c *DockerThresholdConfig) UnmarshalJSON(data []byte) error {
	type plain DockerThresholdConfig
	decoded := plain(unsetDockerThresholdCounts())
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*c = DockerThresholdConfig(decoded)
	return nil
}

func unsetPMGThresholdCounts() PMGThresholdConfig {
	return PMGThresholdConfig{
		QueueTotalWarning:       ThresholdCountUnset,
		QueueTotalCritical:      ThresholdCountUnset,
		OldestMessageWarnMins:   ThresholdCountUnset,
		OldestMessageCritMins:   ThresholdCountUnset,
		DeferredQueueWarn:       ThresholdCountUnset,
		DeferredQueueCritical:   ThresholdCountUnset,
		HoldQueueWarn:           ThresholdCountUnset,
		HoldQueueCritical:       ThresholdCountUnset,
		QuarantineSpamWarn:      ThresholdCountUnset,
		QuarantineSpamCritical:  ThresholdCountUnset,
		QuarantineVirusWarn:     ThresholdCountUnset,
		QuarantineVirusCritical: ThresholdCountUnset,
		QuarantineGrowthWarnPct: ThresholdCountUnset,
		QuarantineGrowthWarnMin: ThresholdCountUnset,
		QuarantineGrowthCritPct: ThresholdCountUnset,
		QuarantineGrowthCritMin: ThresholdCountUnset,
	}
}

// UnmarshalJSON leaves thresholds the JSON omits unset, so they take their
// factory value instead of Off.
func (c *PMGThresholdConfig) UnmarshalJSON(data []byte) error {
	type plain PMGThresholdConfig
	decoded := plain(unsetPMGThresholdCounts())
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*c = PMGThresholdConfig(decoded)
	return nil
}

// SnapshotAlertConfig represents snapshot age alert configuration
type SnapshotAlertConfig struct {
	Enabled         bool    `json:"enabled"`
	WarningDays     int     `json:"warningDays"`
	CriticalDays    int     `json:"criticalDays"`
	WarningSizeGiB  float64 `json:"warningSizeGiB,omitempty"`
	CriticalSizeGiB float64 `json:"criticalSizeGiB,omitempty"`
}

// BackupAlertConfig represents backup age alert configuration
type BackupAlertConfig struct {
	// Coverage and freshness edits alone must follow the global alert switch.
	InheritEnabled bool `json:"inheritEnabled,omitempty"`
	Enabled        bool `json:"enabled"`
	WarningDays    int  `json:"warningDays"`
	CriticalDays   int  `json:"criticalDays"`
	// Indicator thresholds for the dashboard (separate from alert thresholds)
	FreshHours int `json:"freshHours"` // Backups newer than this show as green (default: 24)
	StaleHours int `json:"staleHours"` // Backups older than FreshHours but newer than this show as amber (default: 72)
	// Global backup alert filters
	AlertOrphaned *bool    `json:"alertOrphaned,omitempty"` // Alert on backups that do not match a known guest (default: true)
	IgnoreVMIDs   []string `json:"ignoreVMIDs,omitempty"`   // Skip alerts for matching VMIDs (supports prefix*)
	// ExcludeFromCoverage marks a per-workload override as intentionally not
	// backed up in Recovery Coverage. Ignored on global BackupDefaults.
	ExcludeFromCoverage bool `json:"excludeFromCoverage,omitempty"`
}

// GuestLookup describes a guest identity used for snapshot/backup evaluations.
type GuestLookup struct {
	ResourceID string
	Name       string
	Instance   string
	Node       string
	Type       string
	VMID       int
	Tags       []string
}

// AlertConfig represents the complete alert configuration
type AlertConfig struct {
	// Zero keeps machine package notifications off, including on upgrade.
	PackageUpdateMinimum uint32 `json:"packageUpdateMinimum,omitempty"`
	// SecurityUpdateAlerts warns when a machine has any security update waiting.
	SecurityUpdateAlerts bool `json:"securityUpdateAlerts,omitempty"`
	// IdentitySchemaVersion records which persisted alert-identity migration
	// has been applied. It is additive so older Pulse releases safely ignore it;
	// after a rollback, a newer release can rerun the idempotent migration.
	IdentitySchemaVersion          int                            `json:"identitySchemaVersion,omitempty"`
	Enabled                        bool                           `json:"enabled"`
	ActivationState                ActivationState                `json:"activationState,omitempty"`
	ObservationWindowHours         int                            `json:"observationWindowHours,omitempty"`
	ActivationTime                 *time.Time                     `json:"activationTime,omitempty"`
	GuestDefaults                  ThresholdConfig                `json:"guestDefaults"`
	NodeDefaults                   ThresholdConfig                `json:"nodeDefaults"`
	AgentDefaults                  ThresholdConfig                `json:"agentDefaults"`
	StorageDefault                 HysteresisThreshold            `json:"storageDefault"`
	DiskFillByType                 map[string]HysteresisThreshold `json:"diskFillByType,omitempty"`
	DiskTempByType                 map[string]HysteresisThreshold `json:"diskTempByType,omitempty"`
	DockerDefaults                 DockerThresholdConfig          `json:"dockerDefaults"`
	DockerMutedContainerHosts      map[string]bool                `json:"dockerMutedContainerHosts,omitempty"`
	DockerIgnoredContainerPrefixes []string                       `json:"dockerIgnoredContainerPrefixes,omitempty"`
	IgnoredGuestPrefixes           []string                       `json:"ignoredGuestPrefixes,omitempty"`
	// VMMemoryAlertsIncludeCache lets a VM's memory alerts use a Proxmox reading
	// that counts the guest's cache as used. Off, such a reading alerts only on
	// Windows, where Pulse has no better one.
	VMMemoryAlertsIncludeCache   bool                       `json:"vmMemoryAlertsIncludeCache"`
	GuestTagWhitelist            []string                   `json:"guestTagWhitelist,omitempty"`
	GuestTagBlacklist            []string                   `json:"guestTagBlacklist,omitempty"`
	PMGDefaults                  PMGThresholdConfig         `json:"pmgDefaults"`
	PBSDefaults                  ThresholdConfig            `json:"pbsDefaults"`
	KubernetesDefaults           ThresholdConfig            `json:"kubernetesDefaults"`
	TrueNASDefaults              ThresholdConfig            `json:"truenasDefaults"`
	TrueNASDiskDefaults          ThresholdConfig            `json:"truenasDiskDefaults"`
	VMwareDefaults               ThresholdConfig            `json:"vmwareDefaults"`
	SnapshotDefaults             SnapshotAlertConfig        `json:"snapshotDefaults"`
	BackupDefaults               BackupAlertConfig          `json:"backupDefaults"`
	Overrides                    map[string]ThresholdConfig `json:"overrides"` // keyed by resource ID
	CustomRules                  []CustomAlertRule          `json:"customRules,omitempty"`
	Schedule                     ScheduleConfig             `json:"schedule"`
	DisableAllNodes              bool                       `json:"disableAllNodes"`              // Disable all alerts for Proxmox nodes
	DisableAllGuests             bool                       `json:"disableAllGuests"`             // Disable all alerts for VMs/containers
	DisableAllAgents             bool                       `json:"disableAllAgents"`             // Disable all alerts for Pulse agents
	DisableAllStorage            bool                       `json:"disableAllStorage"`            // Disable all alerts for storage
	DisableAllPBS                bool                       `json:"disableAllPBS"`                // Disable all alerts for PBS servers
	DisableAllPMG                bool                       `json:"disableAllPMG"`                // Disable all alerts for PMG instances
	DisableAllDockerHosts        bool                       `json:"disableAllDockerHosts"`        // Disable all alerts for Docker hosts
	DisableAllDockerContainers   bool                       `json:"disableAllDockerContainers"`   // Disable all alerts for Docker containers
	DisableAllDockerServices     bool                       `json:"disableAllDockerServices"`     // Disable all alerts for Docker services
	DisableAllKubernetes         bool                       `json:"disableAllKubernetes"`         // Disable all alerts for Kubernetes resources
	DisableAllTrueNAS            bool                       `json:"disableAllTrueNAS"`            // Disable all alerts for TrueNAS resources
	DisableAllVMware             bool                       `json:"disableAllVMware"`             // Disable all alerts for VMware vSphere resources
	DisableAllNodesOffline       bool                       `json:"disableAllNodesOffline"`       // Disable node offline/connectivity alerts globally
	DisableAllGuestsOffline      bool                       `json:"disableAllGuestsOffline"`      // Disable guest powered-off alerts globally
	DisableAllAgentsOffline      bool                       `json:"disableAllAgentsOffline"`      // Disable agent offline alerts globally
	DisableAllPBSOffline         bool                       `json:"disableAllPBSOffline"`         // Disable PBS offline alerts globally
	DisableAllPMGOffline         bool                       `json:"disableAllPMGOffline"`         // Disable PMG offline alerts globally
	DisableAllDockerHostsOffline bool                       `json:"disableAllDockerHostsOffline"` // Disable Docker host offline alerts globally
	DisableAllKubernetesOffline  bool                       `json:"disableAllKubernetesOffline"`  // Disable alerts for Kubernetes clusters that stop reporting
	MinimumDelta                 float64                    `json:"minimumDelta"`                 // Minimum % change to trigger new alert
	SuppressionWindow            int                        `json:"suppressionWindow"`            // Minutes to suppress duplicate alerts
	HysteresisMargin             float64                    `json:"hysteresisMargin"`             // Default margin for legacy thresholds
	TimeThresholds               map[string]int             `json:"timeThresholds"`               // Per-type delays: guest, node, agent, storage, pbs
	MetricTimeThresholds         map[string]map[string]int  `json:"metricTimeThresholds"`         // Optional per-metric delays keyed by resource type
	MetricEvaluationWindows      map[string]map[string]int  `json:"metricEvaluationWindows"`      // Rolling-average seconds keyed by resource type and metric; explicit zero uses the current value
	MaxAlertAgeDays              int                        `json:"maxAlertAgeDays"`              // Inactivity limit in days for unacknowledged alert cleanup (0 = disabled)
	MaxAcknowledgedAgeDays       int                        `json:"maxAcknowledgedAgeDays"`       // Maximum age for acknowledged alerts (0 = disabled)
	AutoAcknowledgeAfterHours    int                        `json:"autoAcknowledgeAfterHours"`    // Auto-acknowledge alerts after X hours (0 = disabled)
	FlappingEnabled              bool                       `json:"flappingEnabled"`              // Enable flapping detection
	FlappingWindowSeconds        int                        `json:"flappingWindowSeconds"`        // Time window for counting state changes
	FlappingThreshold            int                        `json:"flappingThreshold"`            // Number of state changes to trigger flapping
	FlappingCooldownMinutes      int                        `json:"flappingCooldownMinutes"`      // Cooldown period after flapping detected

	// AlertHygieneDefaultsMigrated marks a config written since the one-time
	// recovery of flapping detection and alert TTL cleanup defaults that
	// pre-f7ac26b573 Thresholds-page saves silently zeroed on disk. Once true,
	// explicit false/0 values are preserved verbatim.
	AlertHygieneDefaultsMigrated bool `json:"alertHygieneDefaultsMigrated,omitempty"`

	// TrueNASDiskTemperatureByType marks a config written since an unset
	// TrueNASDiskDefaults.Temperature means each TrueNAS disk follows the
	// disk temperature policy for its type. An older config carries the
	// former flat factory value, which nobody chose, and normalization drops
	// it once.
	TrueNASDiskTemperatureByType bool `json:"truenasDiskTemperatureByType,omitempty"`
}

// UnmarshalJSON accepts canonical v6 alert config keys.
func (c *AlertConfig) UnmarshalJSON(data []byte) error {
	type alias AlertConfig
	// A config written before the Docker or PMG sections existed carries
	// neither key, so their count thresholds start unset rather than at the
	// zero that means Off.
	decoded := alias{
		DockerDefaults: unsetDockerThresholdCounts(),
		PMGDefaults:    unsetPMGThresholdCounts(),
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*c = AlertConfig(decoded)

	raw := make(map[string]json.RawMessage)
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	NormalizeAlertConfigAliases(c)
	return nil
}

// NormalizeAlertConfigAliases strips deprecated aliases and unavailable settings.
func NormalizeAlertConfigAliases(config *AlertConfig) {
	if config == nil {
		return
	}

	if !featurerelease.SoftwareUpdates() {
		config.PackageUpdateMinimum = 0
		config.SecurityUpdateAlerts = false
	}

	if config.TimeThresholds != nil {
		for key := range config.TimeThresholds {
			typeKey := CanonicalAlertResourceType(key)
			if typeKey == "" || typeKey == "all" {
				continue
			}
			if isUnsupportedLegacyAlertResourceType(typeKey) {
				delete(config.TimeThresholds, key)
			}
		}
	}

	for _, keyedMetrics := range []map[string]map[string]int{
		config.MetricTimeThresholds,
		config.MetricEvaluationWindows,
	} {
		for key := range keyedMetrics {
			typeKey := CanonicalAlertResourceType(key)
			if typeKey == "" || typeKey == "all" {
				continue
			}
			if isUnsupportedLegacyAlertResourceType(typeKey) {
				delete(keyedMetrics, key)
			}
		}
	}
}
