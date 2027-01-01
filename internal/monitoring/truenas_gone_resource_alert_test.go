package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// simulatedNAS answers the TrueNAS REST API with bodies a test can change.
type simulatedNAS struct {
	mu     sync.Mutex
	bodies map[string]string
	codes  map[string]int
	srv    *httptest.Server
}

func newSimulatedNAS(t *testing.T, host, serial, uuid string) *simulatedNAS {
	s := &simulatedNAS{codes: map[string]int{}, bodies: map[string]string{
		"/system/info":    `{"hostname":"` + host + `","version":"TrueNAS-SCALE-24.10.2","uptime_seconds":86400,"system_serial":"` + serial + `","physmem":16000000000}`,
		"/pool":           `[{"id":1,"guid":"111","name":"tank","status":"ONLINE","healthy":true,"size":1000,"allocated":400,"free":600,"topology":{"data":[{"type":"MIRROR","name":"mirror-0","guid":"9","status":"ONLINE","stats":{"read_errors":0,"write_errors":0,"checksum_errors":0},"children":[{"type":"DISK","name":"sda1","guid":"10","path":"/dev/sda1","device":"sda1","disk":"sda","status":"ONLINE","stats":{"read_errors":0,"write_errors":0,"checksum_errors":0}},{"type":"DISK","name":"sdb1","guid":"11","path":"/dev/sdb1","device":"sdb1","disk":"sdb","status":"ONLINE","stats":{"read_errors":0,"write_errors":0,"checksum_errors":0}}]}]}}]`,
		"/boot/get_state": `{"id":"boot-pool","name":"boot-pool","guid":"222","status":"ONLINE","healthy":true,"size":100,"allocated":10,"free":90,"topology":{"data":[]}}`,
		"/pool/dataset":   `[{"id":"tank","name":"tank","pool":"tank","used":{"parsed":300},"available":{"parsed":500},"readonly":{"parsed":false}},{"id":"tank/media","name":"tank/media","pool":"tank","used":{"parsed":200},"available":{"parsed":500},"readonly":{"parsed":false}}]`,
		"/disk":           `[{"identifier":"{serial}` + serial + `A","name":"sda","serial":"` + serial + `A","size":1000,"model":"WD","type":"HDD","rotationrate":7200},{"identifier":"{serial}` + serial + `B","name":"sdb","serial":"` + serial + `B","size":1000,"model":"WD","type":"HDD","rotationrate":7200}]`,
		"/alert/list":     `[]`,
		"/service":        `[{"id":1,"service":"cifs","enable":true,"state":"RUNNING","pids":[1]}]`,
		"/app":            `[{"id":"plex","name":"plex","state":"RUNNING","version":"1"},{"id":"jelly","name":"jelly","state":"RUNNING","version":"1"}]`,
		"/vm":             `[{"id":1,"name":"win","uuid":"` + uuid + `","memory":1024,"vcpus":1,"cores":1,"threads":1,"status":{"state":"RUNNING","domain_state":"RUNNING","pid":10}}]`,
		"/sharing/smb":    `[]`,
		"/sharing/nfs":    `[]`,
	}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		p := strings.TrimPrefix(r.URL.Path, "/api/v2.0")
		if c := s.codes[p]; c != 0 {
			http.Error(w, "denied", c)
			return
		}
		b, ok := s.bodies[p]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(b))
	}))
	t.Cleanup(s.srv.Close)
	return s
}
func (s *simulatedNAS) set(p, b string) { s.mu.Lock(); s.bodies[p] = b; s.mu.Unlock() }
func (s *simulatedNAS) replace(p, a, b string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.Contains(s.bodies[p], a) {
		panic("no " + a)
	}
	s.bodies[p] = strings.ReplaceAll(s.bodies[p], a, b)
}
func (s *simulatedNAS) code(p string, c int) { s.mu.Lock(); s.codes[p] = c; s.mu.Unlock() }

type simulatedNASMonitor struct {
	t *testing.T
	f *platformConnectionFixture
	m *platformConnectionMonitor
}

func newSimulatedNASMonitor(t *testing.T, nas map[string]*simulatedNAS) *simulatedNASMonitor {
	f := newPlatformConnectionFixture(t)
	var list []config.TrueNASInstance
	for id, s := range nas {
		list = append(list, trueNASInstanceForServer(t, id, s.srv.URL, true))
	}
	if err := f.persistence.SaveTrueNASConfig(list); err != nil {
		t.Fatal(err)
	}
	m := f.startPlatforms(t)
	c := m.alertManager.GetConfig()
	c.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 0, "temperature": 0}}
	m.alertManager.UpdateConfig(c)
	m.nas.syncConnections()
	return &simulatedNASMonitor{t, f, m}
}
func (r *simulatedNASMonitor) poll(n int) {
	for range n {
		r.m.nas.mu.Lock()
		for id := range r.m.nas.configsByOrg["default"] {
			r.m.nas.ensureConnectionRuntimeStatusLocked("default", id).nextPollAt = time.Now().Add(-time.Second)
		}
		r.m.nas.mu.Unlock()
		r.m.nas.pollAll(context.Background())
		r.m.publish()
	}
}

// TrueNAS stops listing an app, dataset or disk that was deleted or pulled, so
// nothing would ever evaluate its alerts again.
func TestAlertsOfResourcesTrueNASNoLongerListsClose(t *testing.T) {
	nas := newSimulatedNAS(t, "nas1", "S1", "11111111-2222-3333-4444-555555555555")
	r := newSimulatedNASMonitor(t, map[string]*simulatedNAS{"a": nas})
	healthyApps, healthyDatasets, healthyDisks := nas.bodies["/app"], nas.bodies["/pool/dataset"], nas.bodies["/disk"]

	nas.replace("/app", `"plex","state":"RUNNING"`, `"plex","state":"CRASHED"`)
	nas.replace("/pool/dataset", `"used":{"parsed":200},"available":{"parsed":500}`, `"used":{"parsed":9900},"available":{"parsed":10}`)
	nas.replace("/disk", `[{`, `[{"identifier":"{serial}S1C","name":"sdc","serial":"S1C","size":1000,"model":"WD","type":"HDD","rotationrate":7200},{`)
	nas.set("/alert/list", `[{"id":"a1","klass":"SMART","level":"CRITICAL","formatted":"Device: /dev/sdc, Self-Test Log error count increased from 0 to 1.","source":"SMART","args":{"name":"sdc","serial":"S1C"},"dismissed":false,"datetime":{"$date":1707400000000}}]`)
	nas.replace("/boot/get_state", `"status":"ONLINE"`, `"status":"DEGRADED"`)
	r.poll(3)
	r.m.assertAlertNames(t, "with problems", "nas1", "sdc", "plex", "tank/media", "boot-pool")

	// Apps and the boot pool are read separately. A refused or failed read
	// says nothing about them, and neither does publishing one poll again.
	nas.code("/app", http.StatusInternalServerError)
	nas.code("/boot/get_state", http.StatusForbidden)
	r.poll(4)
	r.m.assertAlertNames(t, "with apps and boot pool unread", "nas1", "sdc", "plex", "tank/media", "boot-pool")
	nas.code("/app", 0)
	nas.code("/boot/get_state", 0)

	// TrueNAS can list no apps at all while its app service is down.
	crashed := nas.bodies["/app"]
	nas.set("/app", `[]`)
	r.poll(4)
	r.m.assertAlertNames(t, "with the app service down", "nas1", "sdc", "plex", "tank/media", "boot-pool")
	nas.set("/app", crashed)
	r.poll(1)

	reasons := make(chan alerts.AlertResolutionReason, 8)
	r.m.alertManager.SetResolvedAlertCallback(func(alert *alerts.ResolvedAlert) {
		switch alert.ResourceName {
		case "plex", "sdc", "tank/media":
			if alert.Resolution == nil {
				t.Errorf("%s ended as a recovery", alert.ResourceName)
				reasons <- ""
				return
			}
			reasons <- alert.Resolution.Reason
		}
	})
	nas.set("/app", strings.ReplaceAll(healthyApps, `{"id":"plex","name":"plex","state":"RUNNING","version":"1"},`, ""))
	nas.set("/pool/dataset", healthyDatasets[:strings.Index(healthyDatasets, `,{"id":"tank/media"`)]+"]")
	nas.set("/disk", healthyDisks)
	r.poll(2)
	r.m.publish()
	r.m.publish()
	r.m.assertAlertNames(t, "missing from two polls", "nas1", "sdc", "plex", "tank/media", "boot-pool")
	r.poll(1)
	r.m.assertAlertNames(t, "missing from three polls", "nas1", "boot-pool")
	for range 3 {
		select {
		case reason := <-reasons:
			if reason != alerts.AlertResolutionNoLongerMonitored {
				t.Errorf("reason = %q", reason)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("an alert closed without telling anyone")
		}
	}
}

// SMART often still passes on a disk that ZFS has faulted. With a Pulse agent on
// the same NAS, the agent's verdict used to show that disk as online.
func TestFaultedTrueNASDiskIsNotOnlineBesideAnAgent(t *testing.T) {
	nas := newSimulatedNAS(t, "nas1", "S1", "11111111-2222-3333-4444-555555555555")
	r := newSimulatedNASMonitor(t, map[string]*simulatedNAS{"a": nas})
	r.m.state.UpsertHost(models.Host{
		ID: "h1", Hostname: "nas1", Status: "online", Platform: "linux", MachineID: "m1", IntervalSeconds: 30, LastSeen: time.Now(),
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{
			{Device: "sda", Serial: "S1A", Model: "WD", Health: "PASSED", Type: "sata"},
			{Device: "sdb", Serial: "S1B", Model: "WD", Health: "PASSED", Type: "sata"},
		}},
	})
	statuses := func() map[string]unifiedresources.ResourceStatus {
		got := make(map[string]unifiedresources.ResourceStatus)
		for _, resource := range r.m.resourceStore.(*unifiedresources.MonitorAdapter).GetAll() {
			if resource.PhysicalDisk != nil {
				if len(resource.Sources) != 2 {
					t.Fatalf("disk %s is read from %v, want the agent and TrueNAS", resource.PhysicalDisk.Serial, resource.Sources)
				}
				got[resource.PhysicalDisk.Serial] = resource.Status
			}
		}
		return got
	}
	assert := func(when string, faulted unifiedresources.ResourceStatus) {
		t.Helper()
		if got := statuses(); got["S1A"] != unifiedresources.StatusOnline || got["S1B"] != faulted {
			t.Fatalf("%s: %v, want S1B %s", when, got, faulted)
		}
	}
	r.poll(1)
	assert("healthy", unifiedresources.StatusOnline)
	healthy := nas.bodies["/pool"]
	nas.replace("/pool", `"disk":"sdb","status":"ONLINE"`, `"disk":"sdb","status":"FAULTED"`)
	r.poll(1)
	assert("faulted", unifiedresources.StatusWarning)
	nas.set("/pool", healthy)
	r.poll(1)
	assert("replaced", unifiedresources.StatusOnline)
}
