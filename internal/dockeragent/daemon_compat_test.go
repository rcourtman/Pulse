package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

// simulatedDaemon answers the Docker API on a unix socket, so these tests read
// replies through the same client library the agent uses.
type simulatedDaemon struct {
	apiVersion    atomic.Value // string
	minAPIVersion atomic.Value // string
	replies       map[string]string
	failing       atomic.Value // string: path that answers HTTP 500
}

func startSimulatedDaemon(t *testing.T, apiVersion string, replies map[string]string) (*simulatedDaemon, string) {
	t.Helper()
	d := &simulatedDaemon{replies: replies}
	d.apiVersion.Store(apiVersion)
	d.minAPIVersion.Store("1.24")
	d.failing.Store("")

	dir, err := os.MkdirTemp("", "pd")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: d}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = os.RemoveAll(dir)
	})
	return d, "unix://" + socket
}

func (d *simulatedDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	maximum := d.apiVersion.Load().(string)
	minimum := d.minAPIVersion.Load().(string)
	w.Header().Set("Api-Version", maximum)
	w.Header().Set("Ostype", "linux")
	if r.URL.Path == "/_ping" {
		_, _ = w.Write([]byte("OK"))
		return
	}
	version, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v"), "/")
	// Wording from the daemon's api/server/middleware/version.go.
	refusal := ""
	if version > maximum {
		refusal = "client version " + version + " is too new. Maximum supported API version is " + maximum
	} else if version < minimum {
		refusal = "client version " + version + " is too old. Minimum supported API version is " + minimum +
			", please upgrade your client to a newer version"
	}
	if refusal != "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": refusal})
		return
	}
	if path == d.failing.Load().(string) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"simulated failure"}`))
		return
	}
	reply, ok := d.replies[path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"page not found"}`))
		return
	}
	_, _ = w.Write([]byte(reply))
}

func daemonReplies() map[string]string {
	return map[string]string{
		"info":            `{"ID":"daemon-1","Name":"nas","ServerVersion":"27.5.1","InitBinary":"docker-init","NCPU":4,"MemTotal":8000000000,"Swarm":{"LocalNodeState":"inactive"}}`,
		"containers/json": `[]`,
		"images/json":     `[{"Id":"sha256:aa","RepoTags":["app:1"],"Created":1734537169,"Size":100,"SharedSize":-1,"Containers":-1}]`,
		"volumes":         `{"Volumes":[{"Name":"app-data","Driver":"local","Mountpoint":"/v","Scope":"local","Labels":null,"Options":null}],"Warnings":null}`,
		"networks":        `[]`,
		"system/df":       `{"LayersSize":100,"Images":[{"Id":"sha256:aa","RepoTags":["app:1"],"Size":100,"SharedSize":0,"Containers":1}],"Containers":[],"Volumes":[{"Name":"app-data","Driver":"local","Mountpoint":"/v","Scope":"local","UsageData":{"Size":2048,"RefCount":1}}],"BuildCache":[]}`,
	}
}

func simulatedDaemonAgent(t *testing.T, host string) *Agent {
	t.Helper()
	swap(t, &hostmetricsCollect, func(context.Context, []string) (hostmetrics.Snapshot, error) {
		return hostmetrics.Snapshot{}, nil
	})
	swap(t, &buildRuntimeCandidatesFn, func(RuntimeKind) []runtimeCandidate {
		return []runtimeCandidate{{host: host, label: "simulated"}}
	})
	logger := zerolog.Nop()
	cli, info, kind, err := connectRuntime(RuntimeDocker, &logger)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return &Agent{
		cfg:             Config{IncludeContainers: true},
		logger:          logger,
		docker:          newSwappableDockerClient(cli),
		daemonHost:      cli.DaemonHost(),
		runtime:         kind,
		runtimePref:     RuntimeDocker,
		runtimeVer:      info.ServerVersion,
		registryChecker: newRegistryCheckerWithConfig(logger, false),
	}
}

func mustBuildReport(t *testing.T, agent *Agent) agentsdocker.Report {
	t.Helper()
	report, err := agent.buildReport(context.Background())
	if err != nil {
		t.Fatalf("buildReport: %v", err)
	}
	return report
}

// Docker 27 and earlier wrote the gateway of an automatically chosen IPv6
// subnet with its prefix length. The client library reads a plain address
// there, so one such network used to hide every network on the host.
func TestNetworksWithOlderDockerIPv6Gateway(t *testing.T) {
	replies := daemonReplies()
	replies["networks"] = `[
		{"Name":"bridge","Id":"n1","Created":"2024-12-01T10:00:00Z","Scope":"local","Driver":"bridge","EnableIPv6":false,
		 "IPAM":{"Driver":"default","Options":null,"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]},
		 "Internal":false,"Attachable":false,"Ingress":false,"ConfigFrom":{"Network":""},"ConfigOnly":false,"Containers":{},"Options":{},"Labels":{}},
		{"Name":"dual","Id":"n2","Created":"2024-12-01T10:00:00Z","Scope":"local","Driver":"bridge","EnableIPv6":true,
		 "IPAM":{"Driver":"default","Options":{},"Config":[{"Subnet":"172.18.0.0/16","Gateway":"172.18.0.1"},{"Subnet":"fd4b:1f1c:2d3e::/64","Gateway":"fd4b:1f1c:2d3e::1/64"}]},
		 "Internal":false,"Attachable":false,"Ingress":false,"ConfigFrom":{"Network":""},"ConfigOnly":false,"Containers":{},"Options":{},"Labels":{"range":"fd00::1/64"}}]`
	_, host := startSimulatedDaemon(t, "1.47", replies)
	agent := simulatedDaemonAgent(t, host)

	networks := mustBuildReport(t, agent).Networks
	if len(networks) != 2 {
		t.Fatalf("networks = %+v, want bridge and dual", networks)
	}
	dual := networks[1]
	if len(dual.Subnets) != 2 || dual.Subnets[1].Gateway != "fd4b:1f1c:2d3e::1" || dual.Subnets[1].Subnet != "fd4b:1f1c:2d3e::/64" {
		t.Fatalf("dual subnets = %+v", dual.Subnets)
	}
	if dual.Labels["range"] != "fd00::1/64" {
		t.Fatalf("labels changed: %v", dual.Labels)
	}
}

// A daemon upgrade can finish between two reports. The client negotiates the
// API version once, so the new daemon may refuse every later request.
func TestReconnectAfterDaemonUpgradeRefusesOldAPIVersion(t *testing.T) {
	for _, tc := range []struct{ name, before, after, afterMinimum string }{
		{"upgrade raises the minimum", "1.43", "1.52", "1.44"},
		{"rollback lowers the maximum", "1.52", "1.43", "1.24"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			daemon, host := startSimulatedDaemon(t, tc.before, daemonReplies())
			agent := simulatedDaemonAgent(t, host)
			if err := agent.collectOnce(context.Background()); err != nil {
				t.Fatalf("collect before the change: %v", err)
			}

			daemon.minAPIVersion.Store(tc.afterMinimum)
			daemon.apiVersion.Store(tc.after)
			var err error
			for i := 0; i < runtimeReconnectFailureThreshold; i++ {
				err = agent.collectOnce(context.Background())
			}
			if err != nil {
				t.Fatalf("still failing after %d reports: %v", runtimeReconnectFailureThreshold, err)
			}
		})
	}
}

func TestOneFailedListKeepsLastInventory(t *testing.T) {
	replies := daemonReplies()
	replies["networks"] = `[{"Name":"bridge","Id":"n1","Created":"2024-12-01T10:00:00Z","IPAM":{"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]}}]`
	for _, path := range []string{"images/json", "volumes", "networks"} {
		t.Run(path, func(t *testing.T) {
			daemon, host := startSimulatedDaemon(t, "1.47", replies)
			agent := simulatedDaemonAgent(t, host)
			mustBuildReport(t, agent)

			daemon.failing.Store(path)
			report := mustBuildReport(t, agent)
			if len(report.Images) != 1 || len(report.Volumes) != 1 || len(report.Networks) != 1 {
				t.Fatalf("images=%d volumes=%d networks=%d, want the last complete lists",
					len(report.Images), len(report.Volumes), len(report.Networks))
			}
		})
	}
}

func TestLastInventoryExpiresAndClears(t *testing.T) {
	failed := errors.New("failed")
	var last lastInventory[int]
	if got := last.keep(nil, failed); got != nil {
		t.Fatalf("nothing read yet, got %v", got)
	}
	last.keep([]int{1}, nil)
	if got := last.keep(nil, failed); len(got) != 1 {
		t.Fatalf("recent list dropped, got %v", got)
	}
	last.readAt = time.Now().Add(-dockerStorageUsageRefreshInterval - time.Second)
	if got := last.keep(nil, failed); got != nil {
		t.Fatalf("old list still reported, got %v", got)
	}
	last.keep([]int{1}, nil)
	last.keep(nil, nil)
	if got := last.keep(nil, failed); len(got) != 0 {
		t.Fatalf("a complete empty list was not remembered, got %v", got)
	}
}

func TestVolumeReferencesUnknownWithoutStorageSnapshot(t *testing.T) {
	daemon, host := startSimulatedDaemon(t, "1.47", daemonReplies())
	daemon.failing.Store("system/df")
	volumes := mustBuildReport(t, simulatedDaemonAgent(t, host)).Volumes
	if len(volumes) != 1 || volumes[0].RefCount != -1 {
		t.Fatalf("volumes = %+v, want an unknown reference count (-1)", volumes)
	}
}

// EnableIPv4 is part of the reply from API 1.48 (Docker 28).
func TestOlderDockerNetworksReportIPv4(t *testing.T) {
	replies := daemonReplies()
	replies["networks"] = `[
		{"Name":"bridge","Id":"n1","Created":"2024-12-01T10:00:00Z","EnableIPv6":false,"IPAM":{"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]}},
		{"Name":"six","Id":"n2","Created":"2024-12-01T10:00:00Z","EnableIPv6":true,"IPAM":{"Config":[{"Subnet":"fd4b::/64","Gateway":"fd4b::1"}]}}]`
	_, host := startSimulatedDaemon(t, "1.43", replies)
	networks := mustBuildReport(t, simulatedDaemonAgent(t, host)).Networks
	if len(networks) != 2 || !networks[0].EnableIPv4 || networks[1].EnableIPv4 {
		t.Fatalf("networks = %+v, want IPv4 on bridge only", networks)
	}
}
