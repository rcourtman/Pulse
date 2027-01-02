package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func recreatedTestHost(containers ...models.DockerContainer) models.DockerHost {
	return models.DockerHost{ID: "h", AgentID: "a", Hostname: "h", DisplayName: "h", Status: "online", Containers: containers}
}

func pendingImageUpdate(id, name, image string) models.DockerContainer {
	return models.DockerContainer{ID: id, Name: name, Image: image, State: "running", UpdateStatus: &models.DockerContainerUpdateStatus{
		UpdateAvailable: true, CurrentDigest: "sha256:old", LatestDigest: "sha256:new", LastChecked: time.Now(),
	}}
}

func TestRecreatedContainerClosesTheOldAlertBeforeTheNewOneOpens(t *testing.T) {
	m := unreadSectionManager(t)
	transitions := make(chan string, 8)
	m.SubscribeLifecycleCallback(func(event LifecycleEvent) { transitions <- event.Type + " " + event.Alert.ResourceID })
	sick := func(id string) models.DockerContainer {
		return models.DockerContainer{ID: id, Name: "db", State: "running", Health: "unhealthy"}
	}
	m.CheckDockerHost(recreatedTestHost(sick("old")))
	m.CheckDockerHost(recreatedTestHost(sick("new")))

	want := []string{"fired docker:h/old", "resolved docker:h/old", "fired docker:h/new"}
	for i, expected := range want {
		select {
		case got := <-transitions:
			if got != expected {
				t.Fatalf("transition %d = %q, want %q", i, got, expected)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no transition %d, want %q", i, expected)
		}
	}
	closed := m.GetRecentlyResolved()
	if len(closed) != 1 || closed[0].Resolution == nil || closed[0].Resolution.Reason != string(AlertResolutionContainerRecreated) {
		t.Fatalf("closed = %+v, want one that says the container was recreated", closed)
	}

	// Recreated and healthy again is a recovery.
	m.CheckDockerHost(recreatedTestHost(models.DockerContainer{ID: "third", Name: "db", State: "running", Health: "healthy"}))
	if left := m.GetActiveAlerts(); len(left) != 0 {
		t.Fatalf("still open: %+v", left)
	}
	for _, resolved := range m.GetRecentlyResolved() {
		if resolved.ResourceID == "docker:h/new" && resolved.Resolution != nil {
			t.Fatalf("recovery reported as %+v", resolved.Resolution)
		}
	}
}

func TestPendingImageUpdateKeepsItsAgeWhenTheContainerIsRecreated(t *testing.T) {
	for _, restart := range []bool{false, true} {
		m := unreadSectionManager(t)
		m.mu.Lock()
		m.config.DockerDefaults.UpdateAlertDelayHours = 24
		m.mu.Unlock()
		updates := func() (found []Alert) {
			for _, alert := range m.GetActiveAlerts() {
				if alert.Type == "docker-container-update" {
					found = append(found, alert)
				}
			}
			return found
		}
		m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("one", "web", "nginx:1")))
		ageDockerUpdateStateForTest(m, 20*time.Hour)
		// Recreated on the way, four hours before the alert is due.
		m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("two", "web", "nginx:1")))
		if got := updates(); len(got) != 0 {
			t.Fatalf("alert before the delay: %+v", got)
		}
		ageDockerUpdateStateForTest(m, 5*time.Hour)
		m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("two", "web", "nginx:1")))
		first := updates()
		if len(first) != 1 {
			t.Fatal("no alert after 25 hours, the recreation restarted the delay")
		}

		if restart {
			m.mu.Lock()
			clear(m.dockerUpdateFirstSeen)
			clear(m.dockerUpdateFirstSeenByIdentity)
			m.mu.Unlock()
		}
		m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("three", "web", "nginx:1")))
		after := updates()
		if len(after) != 1 || after[0].ResourceID != "docker:h/three" || !after[0].StartTime.Equal(first[0].StartTime) {
			t.Fatalf("restart %v: after recreating with the alert open = %+v, want it at once with the same start", restart, after)
		}

		// Another image under the same name waits its own delay.
		m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("four", "web", "caddy:2")))
		if got := updates(); len(got) != 0 {
			t.Fatalf("a different image inherited the age: %+v", got)
		}
	}
}

func TestRecreatedContainerWithoutAKnownUpdateDoesNotClaimOne(t *testing.T) {
	for name, test := range map[string]struct {
		status    *models.DockerContainerUpdateStatus
		recovered bool
	}{
		"pinned":        {&models.DockerContainerUpdateStatus{Error: "digest-pinned image", LastChecked: time.Now()}, true},
		"built locally": {&models.DockerContainerUpdateStatus{Error: "local image", LastChecked: time.Now()}, true},
		"check failed":  {&models.DockerContainerUpdateStatus{Error: "registry timeout", LastChecked: time.Now()}, false},
		"not checked":   {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := unreadSectionManager(t)
			m.mu.Lock()
			m.config.DockerDefaults.UpdateAlertDelayHours = 24
			m.mu.Unlock()
			m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("one", "web", "nginx:1")))
			ageDockerUpdateStateForTest(m, 25*time.Hour)
			m.CheckDockerHost(recreatedTestHost(pendingImageUpdate("one", "web", "nginx:1")))
			if open := m.GetActiveAlerts(); len(open) != 1 {
				t.Fatalf("open = %+v, want the update alert", open)
			}

			m.CheckDockerHost(recreatedTestHost(models.DockerContainer{ID: "two", Name: "web", Image: "nginx:1", State: "running", UpdateStatus: test.status}))
			closed := m.GetRecentlyResolved()
			if len(closed) != 1 || (closed[0].Resolution == nil) != test.recovered {
				t.Fatalf("closed = %+v, want one with recovered = %v", closed, test.recovered)
			}
			if !test.recovered && !strings.Contains(closed[0].Resolution.Summary, "if the new container has the same problem") {
				t.Fatalf("summary = %q claims a problem nobody saw", closed[0].Resolution.Summary)
			}
		})
	}
}
