package dockeragent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Exercise the real transport, not dockerClient mocks: dependency upgrades must
// negotiate older daemons and preserve recreate payloads at the new API ceiling.
func TestMobyNegotiatedContainerContracts(t *testing.T) {
	for _, version := range []string{"1.44", "1.51", "1.56"} {
		t.Run(version, func(t *testing.T) {
			var created container.CreateRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/_ping":
					w.Header().Set("API-Version", version)
				case "/v" + version + "/containers/json":
					if r.Method != http.MethodGet || r.URL.Query().Get("all") != "1" {
						t.Errorf("list request: %s %s", r.Method, r.URL)
					}
					_, _ = w.Write([]byte(`[{"Id":"fixture","Names":["/workload"],"State":"running","Image":"example:test"}]`))
				case "/v" + version + "/containers/create":
					if r.Method != http.MethodPost || r.URL.Query().Get("name") != "workload" {
						t.Errorf("create request: %s %s", r.Method, r.URL)
					}
					if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
						t.Error(err)
					}
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"Id":"replacement","Warnings":[]}`))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					http.Error(w, "unexpected", http.StatusNotFound)
				}
			}))
			defer server.Close()
			cli, err := client.New(client.WithHost(server.URL), client.WithAPIVersionNegotiation())
			if err != nil {
				t.Fatal(err)
			}
			defer cli.Close()
			listed, err := cli.ContainerList(context.Background(), client.ContainerListOptions{All: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(listed.Items) != 1 || listed.Items[0].ID != "fixture" {
				t.Fatalf("inventory: %+v", listed)
			}
			host := &container.HostConfig{Binds: []string{"persistent:/data"}, CapAdd: []string{"net_admin", "CAP_NET_ADMIN"}, CapDrop: []string{"sys_admin"}, RestartPolicy: container.RestartPolicy{Name: "unless-stopped"}}
			result, err := cli.ContainerCreate(context.Background(), client.ContainerCreateOptions{Name: "workload", Config: &container.Config{Image: "example:test", Env: []string{"MODE=test"}}, HostConfig: host})
			if err != nil {
				t.Fatal(err)
			}
			if result.ID != "replacement" || created.Image != "example:test" || !reflect.DeepEqual(created.Env, []string{"MODE=test"}) || created.HostConfig == nil {
				t.Fatalf("create result or config lost: %+v %+v", result, created)
			}
			if !reflect.DeepEqual(created.HostConfig.Binds, host.Binds) || created.HostConfig.RestartPolicy != host.RestartPolicy || !reflect.DeepEqual(created.HostConfig.CapAdd, []string{"CAP_NET_ADMIN"}) || !reflect.DeepEqual(created.HostConfig.CapDrop, []string{"CAP_SYS_ADMIN"}) {
				t.Fatalf("host configuration lost: %+v", created.HostConfig)
			}
			if !reflect.DeepEqual(host.CapAdd, []string{"net_admin", "CAP_NET_ADMIN"}) || !reflect.DeepEqual(host.CapDrop, []string{"sys_admin"}) {
				t.Fatalf("client mutated caller-owned recreation config: %+v", host)
			}
		})
	}
}

// Docker 20.10 (API 1.41) and 24 (API 1.43) take a MAC address from the
// container configuration only. A stopped container reports it only there, and
// there is no endpoint address to read, up to API 1.51.
func TestMobyKeepsConfiguredMACAddress(t *testing.T) {
	for version, inConfig := range map[string]bool{"1.41": true, "1.43": true, "1.47": false} {
		t.Run(version, func(t *testing.T) {
			var created struct {
				Image, MacAddress string
				HostConfig        struct{ Binds []string }
				NetworkingConfig  network.NetworkingConfig
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/_ping":
					w.Header().Set("API-Version", version)
				case "/v" + version + "/containers/old/json":
					_, _ = w.Write([]byte(`{"Id":"old","Config":{"Image":"example:test","MacAddress":"02:42:ac:1e:00:99"},"HostConfig":{"NetworkMode":"lan","Binds":["data:/data"]},"NetworkSettings":{"Networks":{"lan":{"MacAddress":""}}}}`))
				case "/v" + version + "/containers/create":
					if name := r.URL.Query().Get("name"); name != "app" {
						t.Errorf("name = %q", name)
					}
					if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
						t.Error(err)
					}
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"Id":"new"}`))
				default:
					http.Error(w, "unexpected "+r.URL.Path, http.StatusNotFound)
				}
			}))
			defer server.Close()
			docker, err := newMobyDockerClient(client.WithHost("tcp://"+server.Listener.Addr().String()), client.WithAPIVersionNegotiation())
			if err != nil {
				t.Fatal(err)
			}
			defer docker.Close()
			inspect, err := docker.ContainerInspect(context.Background(), "old")
			if err != nil {
				t.Fatal(err)
			}
			plan, err := buildContainerRecreatePlan(inspect)
			if err != nil {
				t.Fatal(err)
			}
			result, err := docker.ContainerCreate(context.Background(), plan.config, plan.hostConfig, plan.networkingConfig, nil, "app")
			if err != nil || result.ID != "new" {
				t.Fatalf("create = %+v, %v", result, err)
			}
			const mac = "02:42:ac:1e:00:99"
			if (created.MacAddress == mac) != inConfig || created.NetworkingConfig.EndpointsConfig["lan"].MacAddress.String() != mac {
				t.Errorf("MAC address lost: %+v", created)
			}
			if created.Image != "example:test" || !reflect.DeepEqual(created.HostConfig.Binds, []string{"data:/data"}) {
				t.Errorf("configuration lost: %+v", created)
			}
		})
	}
}
