package alerts

import (
	"sync"
	"weak"
)

// ActiveAlertCount is the number of open alerts of one level and type.
type ActiveAlertCount struct {
	Level AlertLevel
	Type  string
	Count int
}

type activeAlertLabels struct {
	level     AlertLevel
	alertType string
}

// activeAlertSources holds every running manager, one per organization. Weak
// references, so a manager that is never stopped is not kept alive for this.
var activeAlertSources struct {
	sync.Mutex
	managers map[weak.Pointer[Manager]]struct{}
	// seen keeps a label pair reported, as zero, after its last alert cleared.
	seen map[activeAlertLabels]struct{}
}

func (m *Manager) countActiveAlerts() {
	activeAlertSources.Lock()
	defer activeAlertSources.Unlock()
	if activeAlertSources.managers == nil {
		activeAlertSources.managers = make(map[weak.Pointer[Manager]]struct{})
	}
	activeAlertSources.managers[weak.Make(m)] = struct{}{}
}

func (m *Manager) stopCountingActiveAlerts() {
	activeAlertSources.Lock()
	defer activeAlertSources.Unlock()
	delete(activeAlertSources.managers, weak.Make(m))
}

// ActiveAlertCounts counts the open alerts of every running manager. It reads
// the recovery projection, which has its own lock, so a metrics scrape neither
// waits for an evaluation nor holds one up.
func ActiveAlertCounts() []ActiveAlertCount {
	activeAlertSources.Lock()
	defer activeAlertSources.Unlock()
	if activeAlertSources.seen == nil {
		activeAlertSources.seen = make(map[activeAlertLabels]struct{})
	}
	counts := make(map[activeAlertLabels]int, len(activeAlertSources.seen))
	for source := range activeAlertSources.managers {
		m := source.Value()
		if m == nil {
			delete(activeAlertSources.managers, source)
			continue
		}
		m.activeRecoveryMu.RLock()
		for _, alert := range m.activeRecoveryState {
			if alert != nil {
				labels := activeAlertLabels{alert.Level, alert.Type}
				activeAlertSources.seen[labels] = struct{}{}
				counts[labels]++
			}
		}
		m.activeRecoveryMu.RUnlock()
	}
	result := make([]ActiveAlertCount, 0, len(activeAlertSources.seen))
	for labels := range activeAlertSources.seen {
		result = append(result, ActiveAlertCount{Level: labels.level, Type: labels.alertType, Count: counts[labels]})
	}
	return result
}
