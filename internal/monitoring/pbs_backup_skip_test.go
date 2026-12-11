package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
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

func TestPBSBackupOccupiedAdmissionDoesNotCopyRoster(t *testing.T) {
	small := newOccupiedPBSBackupAttempt(t, 1)
	large := newOccupiedPBSBackupAttempt(t, 64)
	smallAllocs := testing.AllocsPerRun(100, small)
	largeAllocs := testing.AllocsPerRun(100, large)
	t.Logf("occupied scan: %.0f allocations with one datastore, %.0f with 64 (32 namespaces each)", smallAllocs, largeAllocs)
	if largeAllocs > smallAllocs {
		t.Fatalf("rejecting a scan allocated more for a larger roster: %.0f vs %.0f", largeAllocs, smallAllocs)
	}
}

func newOccupiedPBSBackupAttempt(t testing.TB, stores int) func() {
	t.Helper()
	const name = "fixture"
	m := &Monitor{config: &config.Config{EnableBackupPolling: true, BackupPollingInterval: time.Hour}}
	cfg := &config.PBSInstance{MonitorBackups: true, MonitorDatastores: true}
	client := &pbs.Client{}
	m.replacePBSClient(name, client)
	// The last admission is older than the cadence, but its slot is still
	// owned. The next foreground poll reaches the ownership gate, not the
	// cheap pre-cadence skip.
	last := time.Now().Add(-2 * time.Hour)
	owner, reason := m.beginPBSBackupPoll(name, client, time.Time{}, last)
	if owner == nil {
		t.Fatalf("claim original scan: %s", reason)
	}
	t.Cleanup(func() {
		m.mu.RLock()
		current, scheduled := m.pbsBackupPollers[name], m.lastPBSBackupPoll[name]
		m.mu.RUnlock()
		if current != owner || !scheduled.Equal(last) {
			t.Error("rejected attempt changed ownership or cadence")
		}
		m.finishPBSBackupPoll(name, owner)
	})
	datastores := make([]models.PBSDatastore, stores)
	namespaceErrors := make(map[string]error)
	for i := range datastores {
		datastores[i] = models.PBSDatastore{
			Name:       "store-" + strconv.Itoa(i),
			Namespaces: make([]models.PBSNamespace, 32),
		}
		if i%8 == 0 {
			namespaceErrors[datastores[i].Name] = io.ErrUnexpectedEOF
		}
	}
	logger := zerolog.Nop()
	return func() {
		m.pollPBSBackupsAsyncWithLogger(name, client, cfg, datastores, namespaceErrors, nil, &logger)
	}
}
