package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rs/zerolog"
)

func TestPBSBackupSkipLogExplainsWhyNoScanStarted(t *testing.T) {
	setPackageTestLogOutput(t, io.Discard, zerolog.DebugLevel)
	for _, tc := range []struct {
		name, want string
		arrange    func(*Monitor, *config.PBSInstance, *pbs.Client)
	}{
		{"connection backups off", "backup collection disabled for this connection", func(_ *Monitor, cfg *config.PBSInstance, _ *pbs.Client) {
			cfg.MonitorBackups = false
		}},
		{"connection datastores off", "datastore monitoring disabled for this connection", func(_ *Monitor, cfg *config.PBSInstance, _ *pbs.Client) {
			cfg.MonitorDatastores = false
		}},
		{"global polling off", "backup polling globally disabled", func(m *Monitor, _ *config.PBSInstance, _ *pbs.Client) {
			m.config.EnableBackupPolling = false
		}},
		{"waiting for cadence", "next run scheduled for ", func(m *Monitor, _ *config.PBSInstance, _ *pbs.Client) {
			m.lastPBSBackupPoll = map[string]time.Time{"fixture": time.Now()}
		}},
		{"connection replaced", "PBS client is no longer current", func(m *Monitor, _ *config.PBSInstance, _ *pbs.Client) {
			m.replacePBSClient("fixture", &pbs.Client{})
		}},
		{"previous scan still running after reschedule", "a backup scan is already in progress", func(m *Monitor, _ *config.PBSInstance, _ *pbs.Client) {
			m.pbsBackupPollers = map[string]*pbsBackupPoll{"fixture": {}}
		}},
		{"runtime stopped", "monitoring runtime has stopped", func(m *Monitor, _ *config.PBSInstance, _ *pbs.Client) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			m.setRuntimeContext(ctx, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			logger := zerolog.New(&log).Level(zerolog.DebugLevel)
			m := &Monitor{config: &config.Config{EnableBackupPolling: true, BackupPollingInterval: time.Hour}}
			cfg := &config.PBSInstance{MonitorBackups: true, MonitorDatastores: true}
			client := &pbs.Client{}
			m.replacePBSClient("fixture", client)
			tc.arrange(m, cfg, client)
			oldOwner, previous := m.pbsBackupPollers["fixture"], m.lastPBSBackupPoll["fixture"]
			m.pollPBSBackupsAsyncWithLogger("fixture", client, cfg, nil, nil, nil, &logger)
			if m.pbsBackupPollers["fixture"] != oldOwner || !m.lastPBSBackupPoll["fixture"].Equal(previous) {
				t.Fatal("skipped scan changed its owner or cadence")
			}

			var entry struct{ Level, Message, Instance, Reason string }
			decoder := json.NewDecoder(&log)
			if err := decoder.Decode(&entry); err != nil {
				t.Fatalf("decode skip log: %v", err)
			}
			if entry.Level != "debug" || entry.Message != "Skipping PBS backup polling this cycle" ||
				entry.Instance != "fixture" || !strings.HasPrefix(entry.Reason, tc.want) {
				t.Fatalf("skip log = %+v, want instance fixture and reason %q", entry, tc.want)
			}
			if err := decoder.Decode(&entry); err != io.EOF {
				t.Fatalf("expected exactly one log line, got %+v (%v)", entry, err)
			}

			infoLogger := logger.Level(zerolog.InfoLevel)
			m.pollPBSBackupsAsyncWithLogger("fixture", client, cfg, nil, nil, nil, &infoLogger)
			if log.Len() != 0 {
				t.Fatalf("routine skip produced an Info log: %s", &log)
			}
		})
	}
}
