package monitoring

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

const (
	storageRecoveryInterval = time.Minute
	// A reload interrupts monitoring for a moment. Space them out when they do
	// not help.
	storageRecoveryMaxInterval = time.Hour
)

// RecoverStorage reloads monitoring once files that could not be opened at
// startup can be opened again: metrics history, the notification queue, the alert
// history and the alert settings. A full or locked disk used to keep them off
// until someone restarted Pulse. It returns when ctx ends.
func (rm *ReloadableMonitor) RecoverStorage(ctx context.Context, reload func() error) {
	rm.recoverStorage(ctx, reload, storageRecoveryInterval)
}

func (rm *ReloadableMonitor) recoverStorage(ctx context.Context, reload func() error, interval time.Duration) {
	wait := interval
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		mtm := rm.GetMultiTenantMonitor()
		if mtm == nil {
			continue
		}
		mtm.mu.RLock()
		monitors := slices.Collect(maps.Values(mtm.monitors))
		mtm.mu.RUnlock()

		missing, ready := false, false
		for _, monitor := range monitors {
			if monitor == nil || !monitor.startupStorageMissing() {
				continue
			}
			missing = true
			if err := monitor.probeStartupStorage(); err != nil {
				log.Debug().Err(err).Msg("Storage that failed at startup is still unavailable")
			} else {
				ready = true
			}
		}
		if !missing {
			wait = interval
			continue
		}
		if !ready || ctx.Err() != nil {
			continue
		}
		log.Info().Msg("Storage that failed at startup is available again; reloading monitoring to use it")
		if err := reload(); err != nil {
			log.Error().Err(err).Msg("Failed to reload monitoring after storage became available")
		}
		wait = min(wait*2, storageRecoveryMaxInterval)
	}
}

func (m *Monitor) notificationStorageMissing() bool {
	return m.notificationMgr != nil && errors.Is(m.notificationMgr.ConfigurationError(), notifications.ErrNotificationStorageAuthority)
}

func (m *Monitor) alertSettingsMissing() bool {
	return m.alertConfigErr != nil && m.alertManager.GetConfig().ActivationState == alerts.ActivationPending
}

func (m *Monitor) startupStorageMissing() bool {
	return m.metricsStoreErr != nil || m.notificationStorageMissing() || m.alertSettingsMissing() ||
		m.alertManager.EventLogFailedAtStart()
}

// probeStartupStorage returns nil when a reload would bring at least one of the
// missing files back. It opens them the way startup does.
func (m *Monitor) probeStartupStorage() error {
	var failures []error
	if m.alertSettingsMissing() {
		// Settings without activation are the defaults Pulse saved itself.
		settings, err := m.configPersist.LoadAlertConfig()
		if err == nil && settings.ActivationState != alerts.ActivationPending {
			return nil
		}
		failures = append(failures, errors.Join(errors.New("alert settings are not restored"), err))
	}
	if m.alertManager.EventLogFailedAtStart() {
		err := m.alertManager.ProbeEventLog()
		if err == nil {
			return nil
		}
		failures = append(failures, err)
	}
	if m.metricsStoreErr == nil && !m.notificationStorageMissing() {
		return errors.Join(failures...)
	}
	if err := probeFreeSpace(m.config.DataPath); err != nil {
		return errors.Join(append(failures, err)...)
	}
	if m.metricsStoreErr != nil {
		storeConfig := m.metricsStoreConfig
		storeConfig.BusyTimeout = time.Second
		store, err := metrics.NewStore(storeConfig)
		if err == nil {
			return store.Close()
		}
		failures = append(failures, err)
	}
	if m.notificationStorageMissing() {
		queue, err := notifications.NewNotificationQueue(m.config.DataPath)
		if err == nil {
			return queue.Stop()
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// probeFreeSpace writes a small file. An existing database opens on a full disk
// but cannot save anything.
func probeFreeSpace(dir string) error {
	file, err := os.CreateTemp(dir, ".space-check-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(bytes.Repeat([]byte{1}, 1<<20))
	return errors.Join(err, file.Sync(), file.Close())
}
