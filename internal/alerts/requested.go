package alerts

import (
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// A requested alert is one somebody asked for on a particular resource, in
// their own words ("tell me if this stops"). Patrol reads the words and checks
// the condition; from there it is an alert like any other, with the same list,
// history, acknowledgement, quiet hours and destinations.
//
// The settings that decide which alerts Pulse raises by itself do not apply to
// it. Turning alerts off, maintenance and the resource's own monitoring policy
// do.
const (
	requestedAlertTypePrefix = "requested-"

	RequestedDownAlertType         = "requested-down"
	RequestedDiskAlertType         = "requested-disk"
	RequestedDiskForecastAlertType = "requested-disk-forecast"
	RequestedCPUAlertType          = "requested-cpu"
	RequestedMemoryAlertType       = "requested-memory"
	RequestedTemperatureAlertType  = "requested-temperature"
	RequestedAppAlertType          = "requested-app"

	requestedAlertIDKey      = "requestId"
	requestedAlertTextKey    = "request"
	requestedAlertFailing    = "failing"
	requestedAlertPassing    = "passing"
	requestedAlertMountpoint = "mountpoint"
)

// RequestedAlert is one check of a request that failed.
type RequestedAlert struct {
	RequestID string
	// Request is what the person wrote.
	Request  string
	Type     string
	Level    AlertLevel
	Resource unifiedresources.Resource
	Message  string
	Summary  string
	// Value and Threshold are set for a request that names a limit.
	Value, Threshold float64
	// Mountpoint is the filesystem a disk request is about, when there are several.
	Mountpoint string
}

// IsRequestedAlertType reports whether an alert type belongs to a request.
func IsRequestedAlertType(alertType string) bool {
	return strings.HasPrefix(alertType, requestedAlertTypePrefix)
}

func requestedAlertStateKey(requestID string) string {
	return requestedAlertTypePrefix + strings.TrimSpace(requestID)
}

func requestedAlertStateID(requestID, resourceID string) string {
	return canonicalDiscreteStateStateID(resourceID, requestedAlertStateKey(requestID))
}

// RaiseRequestedAlert reports that a requested condition holds, and returns
// since when the person has been told. Raising it again refreshes the alert.
// When one of Pulse's own alerts already told them the same thing, that alert
// answers the request and no second one is raised.
func (m *Manager) RaiseRequestedAlert(request RequestedAlert, now time.Time) (time.Time, bool) {
	resourceID := unifiedresources.CanonicalResourceID(request.Resource.ID)
	if m == nil || resourceID == "" || strings.TrimSpace(request.RequestID) == "" || !IsRequestedAlertType(request.Type) {
		return time.Time{}, false
	}
	alertID := requestedAlertStateID(request.RequestID, resourceID)
	m.mu.RLock()
	enabled := m.config.Enabled
	_, open := m.getActiveAlertNoLock(alertID)
	var answered time.Time
	if !open {
		answered = m.requestAnsweredSinceNoLock(request, resourceID)
	}
	m.mu.RUnlock()
	if !enabled {
		return time.Time{}, false
	}
	if !answered.IsZero() {
		return answered, true
	}

	metadata := map[string]interface{}{
		"resourceType":        string(request.Resource.Type),
		requestedAlertIDKey:   request.RequestID,
		requestedAlertTextKey: request.Request,
	}
	if request.Mountpoint != "" {
		metadata[requestedAlertMountpoint] = request.Mountpoint
	}
	name := unifiedResourceAlertName(request.Resource)
	node := unifiedResourceAlertNode(request.Resource)
	instance := unifiedResourceAlertInstance(request.Resource, string(request.Resource.Type))
	if guest := request.Resource.Proxmox; guest != nil && guest.NodeName != "" {
		node, instance = guest.NodeName, guest.Instance
	}
	if node == "" {
		node = name
	}
	if !m.evaluateRequestedAlert(request.RequestID, resourceID, request.Resource.Type, request.Level, requestedAlertFailing, now, canonicalLifecycleAlertParams{
		AlertType:    request.Type,
		ResourceName: name,
		Node:         node,
		Instance:     instance,
		Message:      request.Message,
		Summary:      request.Summary,
		Value:        request.Value,
		Threshold:    request.Threshold,
		Metadata:     metadata,
	}) {
		return time.Time{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if alert, found := m.getActiveAlertNoLock(alertID); found && alert != nil {
		return alert.StartTime, true
	}
	// Maintenance or the resource's monitoring policy holds it back.
	return time.Time{}, false
}

// RecoverRequestedAlert reports that a requested condition no longer holds.
func (m *Manager) RecoverRequestedAlert(requestID, resourceID string, now time.Time) {
	resourceID = unifiedresources.CanonicalResourceID(resourceID)
	if m == nil || resourceID == "" {
		return
	}
	m.mu.RLock()
	alert, open := m.getActiveAlertNoLock(requestedAlertStateID(requestID, resourceID))
	var name string
	var level AlertLevel
	var resourceType unifiedresources.ResourceType
	if open && alert != nil {
		name, level = alert.ResourceName, alert.Level
		resourceType = unifiedresources.ResourceType(alertMetadataString(alert, "resourceType"))
	}
	m.mu.RUnlock()
	if !open || alert == nil {
		// Held back by maintenance, it can still be waiting to be raised.
		m.forgetRequestedAlert(requestID, resourceID)
		return
	}
	m.evaluateRequestedAlert(requestID, resourceID, resourceType, level, requestedAlertPassing, now, canonicalLifecycleAlertParams{ResourceName: name})
}

func (m *Manager) evaluateRequestedAlert(requestID, resourceID string, resourceType unifiedresources.ResourceType, level AlertLevel, observed string, now time.Time, params canonicalLifecycleAlertParams) bool {
	stateKey := requestedAlertStateKey(requestID)
	spec, err := buildCanonicalDiscreteStateSpec(resourceID, params.ResourceName, resourceType, level, 1, false, stateKey, []string{requestedAlertFailing})
	if err != nil {
		log.Warn().Err(err).Str("resourceID", resourceID).Str("requestID", requestID).Msg("Skipping invalid requested alert")
		return false
	}
	params.Spec = spec
	params.Evidence = alertspecs.AlertEvidence{
		ObservedAt:    now,
		DiscreteState: &alertspecs.DiscreteStateEvidence{StateKey: stateKey, Observed: observed},
	}
	params.AlertID = requestedAlertStateID(requestID, resourceID)
	params.ResourceID = resourceID
	params.AddToRecent, params.AddToHistory, params.RateLimit = true, true, true
	_, evaluated := m.evaluateCanonicalLifecycleAlert(params)
	return evaluated
}

func (m *Manager) forgetRequestedAlert(requestID, resourceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forgetSpecNoLock(resourceID, canonicalDiscreteStateSpecID(resourceID, requestedAlertStateKey(requestID)), requestedAlertStateID(requestID, resourceID), m.policyNow())
}

// RequestedAlertsOpen returns since when each resource of a request has an open
// alert.
func (m *Manager) RequestedAlertsOpen(requestID string) map[string]time.Time {
	open := make(map[string]time.Time)
	if m == nil {
		return open
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, alert := range m.activeAlerts {
		if alert != nil && IsRequestedAlertType(alert.Type) && alertMetadataString(alert, requestedAlertIDKey) == requestID {
			open[alert.ResourceID] = alert.StartTime
		}
	}
	return open
}

// RetireRequestedAlerts closes the alerts of requests nobody has any more. It
// says nothing: a request that was deleted or paused is not a recovery.
func (m *Manager) RetireRequestedAlerts(wanted func(requestID, resourceID string) bool) {
	if m == nil || wanted == nil {
		return
	}
	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	var retired []string
	for key, alert := range m.activeAlerts {
		if alert != nil && IsRequestedAlertType(alert.Type) && !wanted(alertMetadataString(alert, requestedAlertIDKey), alert.ResourceID) {
			retired = append(retired, key)
		}
	}
	for _, key := range retired {
		m.retireActiveAlertNoLock(key, "request-removed", &logs)
	}
	if len(retired) > 0 {
		m.saveActiveAlertsAsync("retired requested alerts")
	}
}

// SendsNotifications reports whether alerts reach anybody at the moment.
func (m *Manager) SendsNotifications() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Enabled && m.config.ActivationState == ActivationActive
}

// ToldAbout reports whether somebody already heard about an active alert, or
// chose not to hear more about it.
func (m *Manager) ToldAbout(alertID string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	alert, found := m.getActiveAlertNoLock(alertID)
	return found && m.alertToldNoLock(alert)
}

func (m *Manager) alertToldNoLock(alert *Alert) bool {
	if alert == nil {
		return false
	}
	_, snoozed := alertSnoozeUntil(alert, m.policyNow())
	return alert.LastNotified != nil || alert.Acknowledged || snoozed
}

// requestAnsweredSinceNoLock looks for one of Pulse's own alerts that already
// says what a request asks about.
func (m *Manager) requestAnsweredSinceNoLock(request RequestedAlert, resourceID string) time.Time {
	sending := m.config.ActivationState == ActivationActive
	var since time.Time
	for _, alert := range m.activeAlerts {
		if alert == nil || IsRequestedAlertType(alert.Type) {
			continue
		}
		// While notifications are off neither alert reaches anybody, and one line
		// in the list is enough.
		if sending && !m.alertToldNoLock(alert) {
			continue
		}
		wanted := &Alert{Type: request.Type, Threshold: request.Threshold, Level: request.Level, Metadata: map[string]interface{}{requestedAlertMountpoint: request.Mountpoint}}
		if saysTheSame(alert, wanted) && m.alertSubjectNoLock(alert) == resourceID && (since.IsZero() || alert.StartTime.Before(since)) {
			since = alert.StartTime
		}
	}
	return since
}

// answeredByRequestNoLock reports whether a requested alert already told
// somebody what one of Pulse's own alerts is about to say.
func (m *Manager) answeredByRequestNoLock(alert *Alert) bool {
	if alert == nil || IsRequestedAlertType(alert.Type) || requestedAlertClass(alert) == "" {
		return false
	}
	subject := ""
	for _, requested := range m.activeAlerts {
		if requested == nil || !IsRequestedAlertType(requested.Type) || !m.alertToldNoLock(requested) || !saysTheSame(requested, alert) {
			continue
		}
		if subject == "" {
			subject = m.alertSubjectNoLock(alert)
		}
		if subject == requested.ResourceID {
			return true
		}
	}
	return false
}

// saysTheSame reports whether somebody who was told about one alert learns
// nothing from another on the same resource. A higher limit or a more serious
// level is news.
func saysTheSame(told, next *Alert) bool {
	class := requestedAlertClass(told)
	if class == "" || class != requestedAlertClass(next) {
		return false
	}
	if next.Threshold > told.Threshold || (next.Level == AlertLevelCritical && told.Level != AlertLevelCritical) {
		return false
	}
	toldMount, nextMount := alertMetadataString(told, requestedAlertMountpoint), alertMetadataString(next, requestedAlertMountpoint)
	return toldMount == "" || nextMount == "" || toldMount == nextMount
}

// requestedAlertClass names what an alert is about, for the conditions a
// request can also be about. A forecast is never the same as a limit.
func requestedAlertClass(alert *Alert) string {
	switch alert.Type {
	case RequestedDownAlertType, "powered-off", "connectivity", "offline", "docker-container-state", "docker-host-offline", HostOfflineAlertType:
		return "down"
	case RequestedDiskAlertType, "disk":
		return "disk"
	case RequestedCPUAlertType, "cpu":
		return "cpu"
	case RequestedMemoryAlertType, "memory":
		return "memory"
	case RequestedTemperatureAlertType, "temperature":
		return "temperature"
	default:
		return ""
	}
}

// AlertSubject returns the canonical ID of the unified resource an alert is
// about.
func (m *Manager) AlertSubject(alert *Alert) string {
	if m == nil || alert == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.alertSubjectNoLock(alert)
}

// alertSubjectNoLock returns the unified resource an alert is about. A
// filesystem's alert belongs to the machine it is on.
func (m *Manager) alertSubjectNoLock(alert *Alert) string {
	ref := strings.TrimSpace(alert.ResourceID)
	if identity, ok := parseGuestAlertIdentity(ref); ok && strings.HasPrefix(identity.resourceSuffix, "-disk-") {
		ref = strings.TrimSuffix(ref, identity.resourceSuffix)
	} else if owner, _, found := strings.Cut(ref, "/disk:"); found {
		ref = owner
	}
	if m.resourceIntentResolver != nil {
		if resourceID, found := m.resourceIntentResolver(ref); found {
			return unifiedresources.CanonicalResourceID(resourceID)
		}
	}
	return unifiedresources.CanonicalResourceID(ref)
}
