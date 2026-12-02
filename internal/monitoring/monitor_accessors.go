package monitoring

import "github.com/rcourtman/pulse-go-rewrite/internal/config"

// GetConfig returns the current configuration used by the monitor
func (m *Monitor) GetConfig() *config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// TryGetConfig returns the monitor's configuration without blocking if m.mu is
// write-locked, reporting contended=true when the caller must defer off-path.
func (m *Monitor) TryGetConfig() (*config.Config, bool) {
	if m == nil {
		return nil, false
	}
	if !m.mu.TryRLock() {
		return nil, true
	}
	defer m.mu.RUnlock()
	return m.config, false
}
