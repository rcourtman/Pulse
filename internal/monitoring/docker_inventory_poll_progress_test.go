package monitoring

import (
	"bytes"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rs/zerolog"
)

type heldDockerInventoryDiagnostic struct {
	message string
	entered chan struct{}
	release chan struct{}
}

func (w heldDockerInventoryDiagnostic) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(w.message)) {
		select {
		case w.entered <- struct{}{}:
		default:
		}
		<-w.release
	}
	return len(p), nil
}

func TestDockerInventoryConfigurationLogDoesNotBlockPollPlanning(t *testing.T) {
	collector := &routedInventoryCollector{}
	for _, tc := range []struct {
		name, message string
		before, after DockerInventoryCollector
	}{
		{
			name:    "enable",
			message: "Docker inventory collection enabled for LXC containers",
			after:   collector,
		},
		{
			name:    "disable",
			message: "Docker inventory collection disabled for LXC containers",
			before:  collector,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Monitor{
				config: &config.Config{
					PVEPollingInterval: 30 * time.Second,
					PBSPollingInterval: 40 * time.Second,
				},
				taskQueue:                NewTaskQueue(),
				pveClients:               map[string]PVEClientInterface{"fixture-ve": nil},
				pbsClients:               map[string]*pbs.Client{"fixture-pbs": nil},
				dockerInventoryCollector: tc.before,
			}
			writer := heldDockerInventoryDiagnostic{
				message: tc.message,
				entered: make(chan struct{}, 1),
				release: make(chan struct{}),
			}
			restore := setPackageTestLogOutput(t, writer, zerolog.InfoLevel)
			defer restore()

			setterDone := make(chan struct{})
			go func() {
				defer close(setterDone)
				m.SetDockerInventoryCollector(tc.after)
			}()
			planned := make(chan DockerInventoryCollector, 1)
			planningStarted := false
			defer func() {
				close(writer.release)
				<-setterDone
				if planningStarted {
					<-planned
				}
			}()

			select {
			case <-writer.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("configuration did not reach its existing Info diagnostic")
			}

			// Exercise ordinary queue admission, not just a lock probe.
			now := time.Now()
			planningStarted = true
			go func() {
				m.planScheduledPolls(t.Context(), now)
				planned <- m.GetDockerInventoryCollector()
			}()
			select {
			case got := <-planned:
				planningStarted = false
				if got != tc.after {
					t.Errorf("published collector = %v, want %v", got, tc.after)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("PVE/PBS poll planning or collector read stalled behind the Docker inventory diagnostic")
			}
			for _, want := range []ScheduledTask{
				{InstanceType: InstanceTypePVE, InstanceName: "fixture-ve", NextRun: now, Interval: 30 * time.Second},
				{InstanceType: InstanceTypePBS, InstanceName: "fixture-pbs", NextRun: now, Interval: 40 * time.Second},
			} {
				got, ok := m.taskQueue.Get(want.InstanceType, want.InstanceName)
				if !ok || !got.NextRun.Equal(want.NextRun) || got.Interval != want.Interval {
					t.Errorf("queued task = %+v (found %v), want %+v", got, ok, want)
				}
			}
		})
	}
}
