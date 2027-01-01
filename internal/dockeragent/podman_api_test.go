package dockeragent

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/rs/zerolog"
)

const podmanTestID = "563e06b357a29c08262374e971c077b6972f5c4ad2c3f963d057c704c8fb90e0"

// newPodmanTestAgent serves replies recorded from Podman 4.9.3.
func newPodmanTestAgent(t *testing.T, libpod http.HandlerFunc) *Agent {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "p.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/libpod/") {
			libpod(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"cause":"runtime error: invalid memory address or nil pointer dereference","message":"runtime error: invalid memory address or nil pointer dereference","response":500}`)
	}))
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	runtimeClient, err := newMobyDockerClient(client.WithHost("unix://" + socket))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtimeClient.Close() })
	return &Agent{docker: newSwappableDockerClient(runtimeClient), runtime: RuntimePodman, logger: zerolog.Nop()}
}

func TestPodmanUsageIsReadWhereTheDockerAPIFails(t *testing.T) {
	for name, network := range map[string]string{
		"Podman 4": `"NetInput":70,"NetOutput":30`,
		"Podman 5": `"Network":{"eth0":{"RxBytes":70,"TxBytes":30}}`,
	} {
		t.Run(name, func(t *testing.T) {
			agent := newPodmanTestAgent(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v4.0.0/libpod/containers/stats" || r.URL.Query().Get("containers") != podmanTestID || r.URL.Query().Get("stream") != "false" {
					t.Errorf("request = %s", r.URL)
				}
				_, _ = io.WriteString(w, `{"Error":null,"Stats":[{"ContainerID":"`+podmanTestID+`","CPUNano":42058030,"SystemNano":1798838285046306929,"MemUsage":45056,"MemLimit":16868573184,"BlockInput":5,"BlockOutput":6,`+network+`}]}`)
			})
			stats, err := agent.readContainerStats(context.Background(), podmanTestID)
			if err != nil {
				t.Fatal(err)
			}
			usage, limit, _ := calculateMemoryUsage(stats)
			rx, tx := summarizeNetworkIO(stats)
			io := summarizeBlockIO(stats)
			if usage != 45056 || limit != 16868573184 || rx != 70 || tx != 30 || io == nil || io.ReadBytes != 5 || io.WriteBytes != 6 ||
				stats.CPUStats.CPUUsage.TotalUsage != 42058030 || !stats.Read.Equal(time.Unix(0, 1798838285046306929)) {
				t.Fatalf("usage=%d limit=%d rx=%d tx=%d io=%+v stats=%+v", usage, limit, rx, tx, io, stats)
			}
		})
	}
}

func TestPodmanWithoutItsOwnAPIKeepsTheContainer(t *testing.T) {
	agent := newPodmanTestAgent(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "forbidden", http.StatusForbidden) })
	if _, err := agent.readContainerStats(context.Background(), podmanTestID); err != nil {
		t.Fatalf("the container would leave the inventory: %v", err)
	}
	agent.refreshPodmanPods(context.Background())
	if meta := agent.withPodmanPod(nil, podmanTestID); meta != nil {
		t.Fatalf("pod = %+v", meta)
	}
}

func TestPodmanPodsNameTheirContainers(t *testing.T) {
	agent := newPodmanTestAgent(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"Id":"alone","Pod":"","PodName":"","IsInfra":false},{"Id":"infra","Pod":"p1","PodName":"web","IsInfra":true},{"Id":"app","Pod":"p1","PodName":"web","IsInfra":false}]`)
	})
	agent.refreshPodmanPods(context.Background())
	if meta := agent.withPodmanPod(nil, "alone"); meta != nil {
		t.Fatalf("a container outside pods got %+v", meta)
	}
	if meta := agent.withPodmanPod(nil, "infra"); meta == nil || meta.PodName != "web" || !meta.Infra {
		t.Fatalf("infra = %+v", meta)
	}
	if meta := agent.withPodmanPod(extractPodmanMetadata(map[string]string{"io.podman.compose.project": "shop"}), "app"); meta == nil ||
		meta.PodID != "p1" || meta.Infra || meta.ComposeProject != "shop" {
		t.Fatalf("app = %+v", meta)
	}
}
