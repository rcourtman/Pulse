package monitoring

// ConnectionPollEvidence returns the recorded poll and breaker fields used to
// evaluate platform connection alerts, keyed by exact scheduler identity. The
// caller owns the roster. Unlike SchedulerHealth, this never consults provider
// catalogues, reads the queues, or refreshes metrics. Missing evidence remains
// missing; a configured connection without a result is still pending.
func (m *Monitor) ConnectionPollEvidence(keys []string) map[string]InstanceHealth {
	type observation struct {
		key     string
		status  pollStatus
		breaker *circuitBreaker
	}
	observations := make([]observation, 0, len(keys))
	m.mu.RLock()
	for _, key := range keys {
		status, breaker := m.pollStatusMap[key], m.circuitBreakers[key]
		if status == nil && breaker == nil {
			continue
		}
		entry := observation{key: key, breaker: breaker}
		if status != nil {
			entry.status = *status
		}
		observations = append(observations, entry)
	}
	m.mu.RUnlock()

	evidence := make(map[string]InstanceHealth, len(observations))
	for _, entry := range observations {
		status := entry.status
		health := InstanceHealth{
			Key: entry.key,
			PollStatus: InstancePollStatus{
				LastSuccess:         timePtr(status.LastSuccess),
				ConsecutiveFailures: status.ConsecutiveFailures,
				FirstFailureAt:      timePtr(status.FirstFailureAt),
			},
			Breaker: InstanceBreaker{State: "closed"},
		}
		if !status.LastErrorAt.IsZero() && status.LastErrorMessage != "" {
			health.PollStatus.LastError = &ErrorDetail{
				At:       status.LastErrorAt,
				Message:  status.LastErrorMessage,
				Category: status.LastErrorCategory,
			}
		}
		if entry.breaker != nil {
			health.Breaker.State, _, _ = entry.breaker.State()
		}
		evidence[entry.key] = health
	}
	return evidence
}
