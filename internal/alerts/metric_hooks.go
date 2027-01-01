package alerts

// Metric hooks for integrating with Prometheus
var (
	recordAlertFired        func(*Alert)
	recordAlertResolved     func(*Alert)
	recordAlertSuppressed   func(string)
	recordAlertAcknowledged func()
)

// SetMetricHooks registers callbacks for recording alert metrics.
// - fired: called when an alert opens, sent or not (in recordAlertEventWithDiagnostics)
// - resolved: called when an alert is resolved (in safeCallResolvedAlertCallback)
// - suppressed: called when an alert is held for flapping or the hourly limit
// - acknowledged: called when an alert is acknowledged (in safeCallAcknowledgedCallback)
func SetMetricHooks(fired func(*Alert), resolved func(*Alert), suppressed func(string), acknowledged func()) {
	recordAlertFired = fired
	recordAlertResolved = resolved
	recordAlertSuppressed = suppressed
	recordAlertAcknowledged = acknowledged
}
