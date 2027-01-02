package alerts

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// resourceGapInbox is what a user would have been sent.
type resourceGapInbox struct {
	mu       sync.Mutex
	fired    []string
	resolved []string
}

func resourceGapName(alert *Alert) string {
	return alert.Type + " " + string(alert.Level) + " " + alert.ResourceID
}

// take waits for the sends already started and returns what arrived since the
// last call. It only works inside a synctest bubble.
func (i *resourceGapInbox) take() (fired, resolved []string) {
	synctest.Wait()
	i.mu.Lock()
	defer i.mu.Unlock()
	fired, resolved = i.fired, i.resolved
	i.fired, i.resolved = nil, nil
	slices.Sort(fired)
	slices.Sort(resolved)
	return fired, resolved
}

// inResourceGapBubble runs body on a fake clock with a manager that alerts on
// the first reading and sends at once.
func inResourceGapBubble(t *testing.T, body func(t *testing.T, m *Manager, inbox *resourceGapInbox)) {
	t.Helper()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		m := NewManagerWithDataDir(dir)
		defer m.Stop()
		inbox := &resourceGapInbox{}
		m.SetAlertCallback(func(alert *Alert) {
			inbox.mu.Lock()
			defer inbox.mu.Unlock()
			inbox.fired = append(inbox.fired, resourceGapName(alert))
		})
		m.SetResolvedAlertCallback(func(alert *ResolvedAlert) {
			inbox.mu.Lock()
			defer inbox.mu.Unlock()
			inbox.resolved = append(inbox.resolved, resourceGapName(alert.Alert))
		})
		resourceGapConfigure(m, func(config *AlertConfig) {
			config.Enabled = true
			config.ActivationState = ActivationActive
			config.FlappingEnabled = false
			config.TimeThresholds = map[string]int{}
			config.MetricTimeThresholds = map[string]map[string]int{"all": {
				"cpu": 0, "memory": 0, "disk": 0, "usage": 0, "diskTemperature": 0, "temperature": 0,
			}}
		})
		body(t, m, inbox)
	})
}

func resourceGapConfigure(m *Manager, change func(*AlertConfig)) {
	config := m.GetConfig()
	if config.Overrides == nil {
		config.Overrides = map[string]ThresholdConfig{}
	}
	change(&config)
	m.UpdateConfig(config)
}

func resourceGapOpen(m *Manager) []string {
	open := []string{}
	for _, alert := range m.GetActiveAlerts() {
		open = append(open, resourceGapName(&alert))
	}
	slices.Sort(open)
	return open
}

// resourceGapDayPasses makes every open alert look last checked 25 hours ago,
// which is what a day without a poll leaves behind. The manager's own hourly
// cleanup may be due at this very moment, so it goes first.
func resourceGapDayPasses(m *Manager) {
	synctest.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, alert := range m.activeAlerts {
		alert.LastSeen = alert.LastSeen.Add(-25 * time.Hour)
		if !alert.HeldAt.IsZero() {
			alert.HeldAt = alert.HeldAt.Add(-25 * time.Hour)
		}
	}
}

func expectResourceGap(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n got: %s\nwant: %s", when, strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
}

func resourceGapDockerHost(id string, containers ...models.DockerContainer) models.DockerHost {
	return models.DockerHost{ID: id, AgentID: "agent-" + id, Hostname: id, DisplayName: id, Status: "online", Containers: containers}
}

// Clearing a problem on one machine must not hide the same problem on another
// whose ID merely starts the same way.
func TestRemovingAHostKeepsTheAlertsOfASimilarlyNamedOne(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		for _, id := range []string{"box", "box-2"} {
			m.CheckHost(models.Host{
				ID: id, Hostname: id, DisplayName: id, Status: "online",
				Disks: []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Total: 100, Used: 99, Free: 1, Usage: 99}},
				RAID:  []models.HostRAIDArray{{Device: "/dev/md0", Level: "raid1", State: "degraded", TotalDevices: 2, ActiveDevices: 1, FailedDevices: 1}},
				Sensors: models.HostSensorSummary{
					SMART:  []models.HostDiskSMART{{Device: "/dev/sda", Type: "sata", Temperature: 30, Health: "FAILED"}},
					Custom: []models.HostCustomSensorMetric{{ID: "ups", Name: "UPS", Status: "critical"}},
				},
			})
			m.CheckDockerHost(resourceGapDockerHost(id, models.DockerContainer{ID: "c", Name: "db", State: "running", Health: "unhealthy"}))
		}
		inbox.take()

		m.HandleHostRemoved(models.Host{ID: "box"})
		m.HandleDockerHostRemoved(models.DockerHost{ID: "box"})

		left := []string{
			"custom-sensor critical agent:box-2/custom:ups",
			"disk critical agent:box-2/disk:unknown",
			"disk-health critical agent:box-2/disk:sda",
			"docker-container-health critical docker:box-2/c",
			"raid critical agent:box-2/raid:md0",
		}
		expectResourceGap(t, "still open", resourceGapOpen(m), left...)
		if _, resolved := inbox.take(); len(resolved) != len(left) {
			t.Fatalf("closed %q, want the %d alerts of the removed host", resolved, len(left))
		}
	})
}

// One missed poll now and then is not an outage. Only consecutive misses may
// page somebody.
func TestScatteredMissedReportsNeverRaiseAnOfflineAlert(t *testing.T) {
	agent := models.Host{ID: "box", Hostname: "box", DisplayName: "box"}
	docker := resourceGapDockerHost("dock")
	node := func(status string) models.Node {
		return models.Node{ID: "lab-pve1", Name: "pve1", Instance: "lab", Status: status}
	}
	pbs := func(status string) models.PBSInstance {
		return models.PBSInstance{ID: "pbs-vault", Name: "vault", Status: status}
	}
	storage := func(status string) models.Storage {
		return models.Storage{ID: "lab-nfs", Name: "nfs", Node: "pve1", Instance: "lab", Status: status}
	}
	for name, tc := range map[string]struct {
		missed, reported func(m *Manager)
		misses           int
		want             string
	}{
		"agent": {func(m *Manager) { m.HandleHostOffline(agent) }, func(m *Manager) { m.CheckHost(agent) }, 3, "host-offline critical agent:box"},
		"docker host": {func(m *Manager) { m.HandleDockerHostOffline(docker) }, func(m *Manager) { m.CheckDockerHost(docker) }, 3,
			"docker-host-offline critical docker:dock"},
		"node":    {func(m *Manager) { m.CheckNode(node("offline")) }, func(m *Manager) { m.CheckNode(node("online")) }, 3, "connectivity critical lab-pve1"},
		"PBS":     {func(m *Manager) { m.CheckPBS(pbs("offline")) }, func(m *Manager) { m.CheckPBS(pbs("online")) }, 3, "offline critical pbs-vault"},
		"storage": {func(m *Manager) { m.CheckStorage(storage("offline")) }, func(m *Manager) { m.CheckStorage(storage("available")) }, 2, "offline warning lab-nfs"},
	} {
		t.Run(name, func(t *testing.T) {
			inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
				for range 3 {
					for range tc.misses - 1 {
						tc.missed(m)
					}
					tc.reported(m)
				}
				fired, _ := inbox.take()
				expectResourceGap(t, "sent for scattered misses", fired)

				for range tc.misses + 2 {
					tc.missed(m)
				}
				fired, _ = inbox.take()
				expectResourceGap(t, "sent for a real outage", fired, tc.want)
			})
		})
	}
}

// An agent on a laptop goes offline every night. Muting that must not mute its
// failing disk, nor another machine's outage.
func TestMutingOneAgentsOfflineAlertsKeepsItsOtherAlerts(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		agents := []models.Host{}
		for _, id := range []string{"laptop", "server"} {
			agents = append(agents, models.Host{ID: id, Hostname: id, DisplayName: id,
				Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{Device: "/dev/sda", Type: "sata", Temperature: 30, Health: "FAILED"}}}})
		}
		allOffline := func() {
			for range 3 {
				for _, agent := range agents {
					m.HandleHostOffline(agent)
				}
			}
		}
		for _, agent := range agents {
			m.CheckHost(agent)
		}
		allOffline()
		inbox.take()

		resourceGapConfigure(m, func(config *AlertConfig) {
			config.Overrides["laptop"] = ThresholdConfig{DisableConnectivity: true}
		})
		allOffline()

		expectResourceGap(t, "open", resourceGapOpen(m),
			"disk-health critical agent:laptop/disk:sda",
			"disk-health critical agent:server/disk:sda",
			"host-offline critical agent:server")
		fired, _ := inbox.take()
		expectResourceGap(t, "sent after muting", fired)
	})
}

// A muted container name is muted on one host only.
func TestDisablingAContainerLeavesTheSameNameOnAnotherHostAlone(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		// A cloned VM reports the same container ID as its original.
		report := func() {
			for _, id := range []string{"one", "two"} {
				m.CheckDockerHost(resourceGapDockerHost(id, models.DockerContainer{ID: "c", Name: "/db", State: "running", Health: "unhealthy"}))
			}
		}
		report()
		fired, _ := inbox.take()
		expectResourceGap(t, "sent", fired, "docker-container-health critical docker:one/c", "docker-container-health critical docker:two/c")

		resourceGapConfigure(m, func(config *AlertConfig) {
			config.Overrides["docker:one/db"] = ThresholdConfig{Disabled: true}
		})
		report()
		expectResourceGap(t, "open", resourceGapOpen(m), "docker-container-health critical docker:two/c")
	})
}

// Scaling a Swarm service to zero, muting it or deleting it ends its alert
// without touching the service next to it.
func TestSwarmServiceAlertEndsWhenTheServiceIsNoLongerWanted(t *testing.T) {
	service := func(id string, desired int) models.DockerService {
		return models.DockerService{ID: id, Name: id, Mode: "replicated", DesiredTasks: desired}
	}
	report := func(m *Manager, services ...models.DockerService) {
		host := resourceGapDockerHost("swarm")
		host.Services = services
		m.CheckDockerHost(host)
	}
	for name, end := range map[string]func(m *Manager){
		"scaled to zero": func(m *Manager) { report(m, service("web", 0), service("api", 2)) },
		"deleted":        func(m *Manager) { report(m, service("api", 2)) },
		"muted": func(m *Manager) {
			resourceGapConfigure(m, func(config *AlertConfig) {
				config.Overrides["docker:swarm/service/web"] = ThresholdConfig{Disabled: true}
			})
			report(m, service("web", 2), service("api", 2))
		},
	} {
		t.Run(name, func(t *testing.T) {
			inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
				report(m, service("web", 2), service("api", 2))
				fired, _ := inbox.take()
				expectResourceGap(t, "sent", fired,
					"docker-service-health critical docker:swarm/service/api",
					"docker-service-health critical docker:swarm/service/web")
				end(m)
				expectResourceGap(t, "open", resourceGapOpen(m), "docker-service-health critical docker:swarm/service/api")
			})
		})
	}
}

// A mirror that loses a disk, rebuilds and is whole again is one incident: one
// message when it breaks, one when it is over.
func TestRAIDRepairIsOneIncidentFromFailureToRecovery(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		report := func(array models.HostRAIDArray) {
			array.Device, array.Level, array.TotalDevices = "/dev/md0", "raid1", 2
			m.CheckHost(models.Host{ID: "box", Hostname: "box", DisplayName: "box", RAIDInventoryComplete: true, RAID: []models.HostRAIDArray{array}})
			time.Sleep(time.Minute)
		}
		report(models.HostRAIDArray{State: "degraded", ActiveDevices: 1, FailedDevices: 1})
		started := m.GetActiveAlerts()[0].StartTime
		report(models.HostRAIDArray{State: "degraded", ActiveDevices: 1, FailedDevices: 1})
		report(models.HostRAIDArray{State: "active", Operation: "recovery", RebuildPercent: 40, ActiveDevices: 2})
		expectResourceGap(t, "open while rebuilding", resourceGapOpen(m), "raid warning agent:box/raid:md0")
		if got := m.GetActiveAlerts()[0].StartTime; !got.Equal(started) {
			t.Fatalf("the rebuild restarted the incident at %s, want %s", got, started)
		}
		fired, resolved := inbox.take()
		expectResourceGap(t, "sent", fired, "raid critical agent:box/raid:md0")
		expectResourceGap(t, "resolved before the repair ended", resolved)

		report(models.HostRAIDArray{State: "clean", ActiveDevices: 2})
		_, resolved = inbox.take()
		expectResourceGap(t, "resolved", resolved, "raid warning agent:box/raid:md0")
		expectResourceGap(t, "open", resourceGapOpen(m))
	})
}

// Snapshots are listed per Proxmox connection. Reading one connection says
// nothing about another's snapshots, and deleting one snapshot of a guest says
// nothing about its others.
func TestSnapshotAlertsEndOnlyWithTheirOwnSnapshot(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		resourceGapConfigure(m, func(config *AlertConfig) {
			config.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 30}
		})
		snapshot := func(instance, name string) models.GuestSnapshot {
			return models.GuestSnapshot{ID: instance + "-pve1-100-" + name, Name: name, Instance: instance, Node: "pve1", Type: "qemu", VMID: 100,
				Time: time.Now().Add(-10 * 24 * time.Hour)}
		}
		names := func() []string {
			open := []string{}
			for _, alert := range m.GetActiveAlerts() {
				open = append(open, alert.Instance+" "+metadataStringValue(alert.Metadata, "snapshotName"))
			}
			slices.Sort(open)
			return open
		}
		m.CheckSnapshotsForInstance("home", []models.GuestSnapshot{snapshot("home", "old")}, nil)
		m.CheckSnapshotsForInstance("lab", []models.GuestSnapshot{snapshot("lab", "before"), snapshot("lab", "after")}, nil)
		expectResourceGap(t, "open", names(), "home old", "lab after", "lab before")
		inbox.take()

		m.CheckSnapshotsForInstance("lab", []models.GuestSnapshot{snapshot("lab", "after")}, nil)
		expectResourceGap(t, "open after deleting one", names(), "home old", "lab after")
		m.CheckSnapshotsForInstance("lab", nil, nil)
		expectResourceGap(t, "open after deleting both", names(), "home old")
		if fired, resolved := inbox.take(); len(fired) != 0 || len(resolved) != 2 {
			t.Fatalf("sent %q, resolved %q, want two recoveries only", fired, resolved)
		}
	})
}

// A guest backed up to both PVE storage and PBS is protected by whichever is
// newest, in whatever order the two are listed.
func TestAnOldBackupDoesNotAlertWhileAnotherTargetHasAFreshOne(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		resourceGapConfigure(m, func(config *AlertConfig) {
			config.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
		})
		guests := map[string]GuestLookup{
			"lab:pve1:100": {ResourceID: "lab:pve1:100", Name: "db", Instance: "lab", Node: "pve1", Type: "qemu", VMID: 100},
			"lab:pve1:101": {ResourceID: "lab:pve1:101", Name: "web", Instance: "lab", Node: "pve1", Type: "qemu", VMID: 101},
		}
		byVMID := map[string][]GuestLookup{"100": {guests["lab:pve1:100"]}, "101": {guests["lab:pve1:101"]}}
		backup := func(guest string, provider recovery.Provider, days int) recovery.ProtectionRollup {
			at := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
			return recovery.ProtectionRollup{RollupID: string(provider) + guest, Providers: []recovery.Provider{provider}, LastSuccessAt: &at,
				SubjectRef: &recovery.ExternalRef{Type: "proxmox-vm", ID: guest}}
		}
		web := backup("lab:pve1:101", recovery.ProviderProxmoxPVE, 10)
		old := backup("lab:pve1:100", recovery.ProviderProxmoxPVE, 10)
		fresh := backup("lab:pve1:100", recovery.ProviderProxmoxPBS, 1)

		m.CheckBackups([]recovery.ProtectionRollup{web, old, fresh}, guests, byVMID)
		m.CheckBackups([]recovery.ProtectionRollup{fresh, old, web}, guests, byVMID)
		fired, _ := inbox.take()
		expectResourceGap(t, "sent", fired, "backup-age warning lab:pve1:101")

		m.CheckBackups([]recovery.ProtectionRollup{web, old}, guests, byVMID)
		fired, _ = inbox.take()
		expectResourceGap(t, "sent once the fresh one is gone", fired, "backup-age warning lab:pve1:100")

		m.CheckBackups([]recovery.ProtectionRollup{web, old, fresh}, guests, byVMID)
		_, resolved := inbox.take()
		expectResourceGap(t, "resolved by a fresh one", resolved, "backup-age warning lab:pve1:100")
		expectResourceGap(t, "open", resourceGapOpen(m), "backup-age warning lab:pve1:101")
	})
}

func resourceGapDiskIncident(id string, severity storagehealth.RiskLevel) unifiedresources.Resource {
	return unifiedresources.Resource{
		ID: "disk:" + id, Type: unifiedresources.ResourceTypePhysicalDisk, Name: id,
		PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: "/dev/" + id},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "truenas", NativeID: "smart-" + id, Code: "truenas_smart", Severity: severity, Summary: id + " has SMART errors",
		}},
	}
}

// Muting one disk's provider alert closes that alert only, and unmuting it
// while the disk is still failing tells the user again.
func TestMutingOneResourceEndsOnlyItsProviderIncident(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		sync := func() {
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{
				resourceGapDiskIncident("ada0", storagehealth.RiskCritical), resourceGapDiskIncident("ada1", storagehealth.RiskCritical),
			})
			time.Sleep(10 * time.Minute)
		}
		sync()
		inbox.take()

		resourceGapConfigure(m, func(config *AlertConfig) { config.Overrides["disk:ada0"] = ThresholdConfig{Disabled: true} })
		sync()
		expectResourceGap(t, "open while muted", resourceGapOpen(m), "disk-health critical disk:ada1")
		fired, _ := inbox.take()
		expectResourceGap(t, "sent while muted", fired)

		resourceGapConfigure(m, func(config *AlertConfig) { delete(config.Overrides, "disk:ada0") })
		sync()
		fired, _ = inbox.take()
		expectResourceGap(t, "sent after unmuting", fired, "disk-health critical disk:ada0")
	})
}

// A provider incident is announced when it opens and once more when it turns
// critical, not on every poll and not when it eases.
func TestProviderIncidentIsAnnouncedAgainOnlyWhenItTurnsCritical(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		const warning, critical = "disk-health warning disk:ada0", "disk-health critical disk:ada0"
		for i, step := range []struct {
			severity storagehealth.RiskLevel
			sent     []string
		}{
			{storagehealth.RiskWarning, []string{warning}},
			{storagehealth.RiskWarning, nil},
			{storagehealth.RiskCritical, []string{critical}},
			{storagehealth.RiskCritical, nil},
			{storagehealth.RiskWarning, nil},
		} {
			m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{resourceGapDiskIncident("ada0", step.severity)})
			time.Sleep(10 * time.Minute)
			fired, resolved := inbox.take()
			if !slices.Equal(fired, step.sent) || len(resolved) != 0 {
				t.Fatalf("step %d: sent %q, resolved %q, want %q and no recovery", i, fired, resolved, step.sent)
			}
		}
		expectResourceGap(t, "open", resourceGapOpen(m), warning)
	})
}
