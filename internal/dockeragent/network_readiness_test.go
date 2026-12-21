package dockeragent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	ct "github.com/moby/moby/api/types/container"
)

func TestDockerNetworkByparrReadiness(t *testing.T) {
	start := time.Now().UTC()
	positive := `{"msg":"Byparr is working!","version":"3.1.1","userAgent":"browser"}`
	probe := &ct.HealthcheckResult{Start: start.Add(time.Second)}
	in := ct.InspectResponse{
		Config: &ct.Config{Image: "ghcr.io/thephaseless/byparr:latest", Healthcheck: &ct.HealthConfig{
			Test: []string{"CMD-SHELL", byparrProbe}, Interval: 15 * time.Minute, Timeout: 30 * time.Second, StartPeriod: 5 * time.Second, Retries: 3,
		}},
		State: &ct.State{Running: true, StartedAt: start.Format(time.RFC3339Nano), Health: &ct.Health{Status: ct.Healthy, Log: []*ct.HealthcheckResult{probe}}},
	}
	if readinessTimeout(in) < 16*time.Minute {
		t.Fatal("startup deadline precedes second Docker check")
	}
	for _, invalid := range []string{"", `{"detail":"Could not reach the target"}`, `{"msg":"Byparr is working!"}`, positive[:len(positive)-1], positive + positive} {
		probe.Output = invalid
		if networkReady(in) {
			t.Fatalf("accepted invalid application result %q", invalid)
		}
	}
	probe.Output = "  % Total  \r100 123\n" + positive + "\r100 123\n"
	if !networkReady(in) {
		t.Fatal("valid application response rejected")
	}
	probe.Start = start.Add(-time.Second)
	if networkReady(in) {
		t.Fatal("used prior start")
	}
	probe.Start = start.Add(time.Second)
	probe.ExitCode = 7
	if networkReady(in) {
		t.Fatal("accepted failed probe")
	}
	probe.ExitCode = 0
	in.State.Health.Status = ct.Starting
	if networkReady(in) {
		t.Fatal("accepted pending check")
	}
	in.State.Health.Status = ct.Healthy
	in.State.Health.Log = nil
	if networkReady(in) {
		t.Fatal("accepted missing log")
	}
	in.Config.Image = "example.org/byparr:latest"
	if !networkReady(in) || readinessTimeout(in) != 2*time.Minute {
		t.Fatal("unrelated image changed")
	}
	in.Config.Image = "ghcr.io/thephaseless/byparr:latest"
	in.Config.Healthcheck.Test = []string{"CMD", "custom"}
	if !networkReady(in) || readinessTimeout(in) != 2*time.Minute {
		t.Fatal("custom check changed")
	}
}

func TestDockerNetworkWaitsForByparrWithoutLosingProvider(t *testing.T) {
	for _, mode := range []string{"delayed", "stale-green", "vpn-lost", "timeout", "application-error"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now().UTC()
				provider := ct.InspectResponse{ID: "vpn", Image: "image", Name: "/gluetun",
					Config:     &ct.Config{Image: "qmcgaw/gluetun:latest", Healthcheck: &ct.HealthConfig{Test: []string{"CMD", "/gluetun-entrypoint", "healthcheck"}}},
					HostConfig: &ct.HostConfig{NetworkMode: "bridge"},
					State:      &ct.State{Running: true, StartedAt: start.Format(time.RFC3339Nano), Health: &ct.Health{Status: ct.Healthy}},
				}
				client := ct.InspectResponse{ID: "app", Image: "app-image", Name: "/byparr",
					Config:     &ct.Config{Image: "ghcr.io/thephaseless/byparr:latest", Healthcheck: &ct.HealthConfig{Test: []string{"CMD-SHELL", byparrProbe}, Interval: 15 * time.Minute, Timeout: 30 * time.Second, StartPeriod: 5 * time.Second, Retries: 3}},
					HostConfig: &ct.HostConfig{NetworkMode: "container:vpn"},
					State:      &ct.State{Running: true, StartedAt: provider.State.StartedAt, Health: &ct.Health{Status: ct.Starting}},
				}
				d := &fakeDockerClient{containerInspectFn: func(ctx context.Context, id string) (ct.InspectResponse, error) {
					age := time.Since(start)
					if id == "vpn" {
						if mode == "vpn-lost" && age >= time.Minute {
							provider.State.Health.Status = ct.Unhealthy
						}
						return provider, nil
					}
					if age >= 15*time.Minute+10*time.Second && mode != "timeout" {
						output := `{"msg":"Byparr is working!","version":"3.1.1","userAgent":"browser"}`
						if mode == "application-error" {
							output = `{"detail":"upstream failed"}`
						}
						client.State.Health = &ct.Health{Status: ct.Healthy, Log: []*ct.HealthcheckResult{{Start: time.Now(), Output: output}}}
					}
					return client, nil
				}}
				d.gluetunPathFn = func(context.Context, int, ...int) bool {
					return mode != "stale-green" || time.Since(start) < time.Minute
				}
				tx := networkTransaction{agent: &Agent{docker: d}, slots: make([]networkSlot, 2), providerStarted: provider.State.StartedAt}
				for i, in := range []ct.InspectResponse{provider, client} {
					m := &tx.slots[i].member
					m.Name = in.Name[1:]
					m.ID, m.ImageID, m.Running = in.ID, in.Image, true
				}
				err := tx.activate(t.Context(), 1, true)
				if (err == nil) != (mode == "delayed") || (mode == "vpn-lost" || mode == "stale-green") && time.Since(start) > 61*time.Second || mode == "timeout" && time.Since(start) != 17*time.Minute {
					t.Fatalf("unexpected readiness after %v: %v", time.Since(start), err)
				}
			})
		})
	}
}
