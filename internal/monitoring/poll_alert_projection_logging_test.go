package monitoring

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

type dockerInventoryReadCounter struct {
	*unifiedresources.MonitorAdapter
	reads int
}

func (s *dockerInventoryReadCounter) DockerHosts() []*unifiedresources.DockerHostView {
	s.reads++
	return s.MonitorAdapter.DockerHosts()
}

func TestPeriodicPollReadsDockerInventoryOnlyForDockerAlertCleanup(t *testing.T) {
	t.Parallel()
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	active, resolved := seedPollAlertProjection(t, manager)
	m := newScheduleFixture(t.Context(), false, nil)
	m.alertManager = manager
	known := models.DockerHost{ID: "present", DisplayName: "Present fixture", Status: "online"}
	orphan := models.DockerHost{ID: "missing", DisplayName: "Missing fixture"}
	m.state.AddRemovedDockerHost(models.RemovedDockerHost{ID: orphan.ID, RemovedAt: time.Now()})
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{DockerHosts: []models.DockerHost{known}})
	store := &dockerInventoryReadCounter{MonitorAdapter: unifiedresources.NewMonitorAdapter(registry)}
	m.resourceStore = store

	m.poll(t.Context(), nil)
	if store.reads != 0 {
		t.Errorf("non-Docker alert projection read Docker inventory %d time(s)", store.reads)
	}
	got := m.state.GetSnapshot()
	if len(got.ActiveAlerts) != 1 || got.ActiveAlerts[0].ID != active || !got.ActiveAlerts[0].Acknowledged {
		t.Errorf("expected acknowledged non-Docker alert, got %+v", got.ActiveAlerts)
	}
	assertPollAlertResolution(t, got, resolved)

	for i := 0; i < 3; i++ {
		manager.HandleDockerHostOffline(known)
		manager.HandleDockerHostOffline(orphan)
	}
	before := store.reads
	m.poll(t.Context(), nil)
	if store.reads != before+1 {
		t.Errorf("Docker alert cleanup made %d inventory reads, want 1", store.reads-before)
	}
	got = m.state.GetSnapshot()
	wantKnown := alerts.DockerHostResourceID(known.ID)
	wantOrphan := alerts.DockerHostResourceID(orphan.ID)
	if len(got.ActiveAlerts) != 2 || !slices.ContainsFunc(got.ActiveAlerts, func(a models.Alert) bool {
		return a.ResourceID == wantKnown
	}) {
		t.Errorf("expected only the non-Docker and known Docker alerts, got %+v", got.ActiveAlerts)
	}
	if !slices.ContainsFunc(got.RecentlyResolved, func(r models.ResolvedAlert) bool {
		return r.Alert.ResourceID == wantOrphan && !r.ResolvedTime.IsZero()
	}) {
		t.Errorf("expected the orphan's resolution, got %+v", got.RecentlyResolved)
	}
}

func BenchmarkPeriodicDockerAlertInventory(b *testing.B) {
	for _, hasDockerAlert := range []bool{false, true} {
		b.Run(fmt.Sprintf("DockerAlert=%t", hasDockerAlert), func(b *testing.B) {
			hosts := make([]models.DockerHost, 256)
			for i := range hosts {
				id := fmt.Sprintf("fixture-%03d", i)
				hosts[i] = models.DockerHost{ID: id, DisplayName: id, Status: "online"}
			}
			registry := unifiedresources.NewRegistry(nil)
			registry.IngestSnapshot(models.StateSnapshot{DockerHosts: hosts})
			manager := alerts.NewManagerWithDataDir(b.TempDir())
			defer manager.Stop()
			m := &Monitor{state: models.NewState(), alertManager: manager, resourceStore: unifiedresources.NewMonitorAdapter(registry)}
			if !manager.RaiseSystemAlert(alerts.SystemAlertInput{Type: "fixture-non-docker", Level: alerts.AlertLevelWarning, Message: "Fixture warning"}) {
				b.Fatal("could not seed warning")
			}
			if hasDockerAlert {
				for i := 0; i < 3; i++ {
					manager.HandleDockerHostOffline(hosts[0])
				}
			}
			m.projectAlertState(false)
			b.ReportAllocs()
			for b.Loop() {
				m.projectAlertState(false)
			}
		})
	}
}

func seedPollAlertProjection(t *testing.T, m *alerts.Manager) (string, string) {
	t.Helper()
	const active, resolved = "poll-projection-active", "poll-projection-resolved"
	for _, kind := range []string{active, resolved} {
		if !m.RaiseSystemAlert(alerts.SystemAlertInput{Type: kind, Level: alerts.AlertLevelWarning, Message: kind}) {
			t.Fatalf("could not seed %s", kind)
		}
	}
	if err := m.AcknowledgeAlert(alerts.SystemAlertID(active), "fixture-operator"); err != nil {
		t.Fatal(err)
	}
	if !m.ClearSystemAlert(resolved) {
		t.Fatal("could not seed recent resolution")
	}
	return alerts.SystemAlertID(active), alerts.SystemAlertID(resolved)
}

func TestPeriodicPollProjectsAlertsWithoutSnapshotDebugWrites(t *testing.T) {
	for _, diagnostic := range []string{"syncing acknowledged alert", "syncing recently resolved alerts"} {
		t.Run(diagnostic, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				manager := alerts.NewManagerWithDataDir(t.TempDir())
				defer manager.Stop()
				active, resolved := seedPollAlertProjection(t, manager)
				m := newScheduleFixture(t.Context(), false, func(context.Context) ([]proxmox.Node, error) {
					return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", CPU: 0.42, Uptime: 36000}}, nil
				})
				m.alertManager = manager

				unblock := make(chan struct{})
				var cycles sync.WaitGroup
				restore := setPackageTestLogOutput(t, heldPollLifecycleWriter{message: diagnostic, resume: unblock}, zerolog.DebugLevel)
				defer func() {
					close(unblock)
					cycles.Wait()
					restore()
				}()
				for i := 0; i < 3; i++ {
					cycles.Go(func() { m.poll(t.Context(), nil) })
					synctest.Wait()
				}
				got := m.state.GetSnapshot()
				if got.Stats.PollingCycles != 3 || m.activePollCount != 0 {
					t.Fatalf("snapshot diagnostic held periodic poll slots: cycles=%d active=%d; want 3, 0", got.Stats.PollingCycles, m.activePollCount)
				}
				if len(got.ActiveAlerts) != 1 || got.ActiveAlerts[0].ID != active ||
					!got.ActiveAlerts[0].Acknowledged || got.ActiveAlerts[0].AckTime == nil || got.ActiveAlerts[0].AckUser != "fixture-operator" {
					t.Errorf("poll did not preserve the acknowledged occurrence: %+v", got.ActiveAlerts)
				}
				assertPollAlertResolution(t, got, resolved)

				// The poll plan remains usable by an ordinary worker.
				task, ok := m.taskQueue.WaitNext(t.Context())
				if !ok || task.InstanceName != scheduleFixtureNode {
					t.Fatalf("expected the periodic planner to queue PVE: %v, %+v", ok, task)
				}
				m.executeAndRescheduleTask(t.Context(), task, nil, 0)
				node, exists := breakerFixtureNode(m, scheduleFixtureNode)
				if !exists || node.CPU != 0.42 {
					t.Errorf("queued provider poll did not publish a fresh reading: %+v", node)
				}
			})
		})
	}
}

func assertPollAlertResolution(t *testing.T, snapshot models.StateSnapshot, want string) {
	t.Helper()
	for _, row := range snapshot.RecentlyResolved {
		if row.Alert.ID == want && !row.ResolvedTime.IsZero() {
			return
		}
	}
	t.Errorf("missing recent resolution %q: %+v", want, snapshot.RecentlyResolved)
}

func TestPeriodicPollKeepsDockerPruneEvidence(t *testing.T) {
	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	_, resolved := seedPollAlertProjection(t, manager)
	m := newScheduleFixture(t.Context(), false, nil)
	m.alertManager = manager
	orphan := models.DockerHost{ID: "prune-orphan", DisplayName: "Orphan fixture"}
	m.state.AddRemovedDockerHost(models.RemovedDockerHost{ID: orphan.ID, RemovedAt: time.Now()})
	for i := 0; i < 3; i++ {
		manager.HandleDockerHostOffline(orphan)
	}
	var output syncTestLogBuffer
	restore := setPackageTestLogOutput(t, &output, zerolog.DebugLevel)
	defer restore()
	m.poll(t.Context(), nil)
	m.poll(t.Context(), nil)

	got := m.state.GetSnapshot()
	if len(got.ActiveAlerts) != 1 || got.ActiveAlerts[0].ResourceID == alerts.DockerHostResourceID(orphan.ID) {
		t.Errorf("periodic sync failed to prune the removed Docker host: %+v", got.ActiveAlerts)
	}
	assertPollAlertResolution(t, got, resolved)
	var found bool
	for _, row := range got.RecentlyResolved {
		found = found || (row.Alert.ResourceID == alerts.DockerHostResourceID(orphan.ID) && !row.ResolvedTime.IsZero())
	}
	if !found {
		t.Errorf("periodic sync lost the orphan's close evidence: %+v", got.RecentlyResolved)
	}
	if got := strings.Count(output.String(), "pruned stale docker alerts during sync"); got != 1 {
		t.Errorf("prune diagnostic count=%d, want 1", got)
	}
	m.SyncAlertState()
	for _, message := range []string{"syncing acknowledged alert", "syncing recently resolved alerts"} {
		if got := strings.Count(output.String(), message); got != 1 {
			t.Errorf("only the explicit sync should emit %q: count=%d, want 1", message, got)
		}
	}
}
