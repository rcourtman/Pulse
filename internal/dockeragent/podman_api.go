package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	containertypes "github.com/moby/moby/api/types/container"

	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const (
	// Podman answers its own API on the same socket. It accepts any version
	// from 4.0.0 on here, as far as these two reads go.
	podmanAPIPrefix            = "/v4.0.0/libpod"
	podmanAPICallTimeout       = 10 * time.Second
	maxPodmanContainerListBody = 32 * 1024 * 1024
)

// podmanAPI is a runtime client that can read Podman's own API. The
// Docker-compatible one names no pods and, in Podman 4 and 5, has no usage for
// a container with only a memory reservation.
type podmanAPI interface {
	PodmanGet(ctx context.Context, path string, query url.Values, limit int64, out any) error
}

func (m *mobyDockerClient) PodmanGet(ctx context.Context, path string, query url.Values, limit int64, out any) error {
	dial := m.Dialer()
	transport := &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://podman"+podmanAPIPrefix+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("podman %s: %s", path, resp.Status)
	}
	payload, err := readBodyWithLimit(resp.Body, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(payload, out)
}

func (s *swappableDockerClient) PodmanGet(ctx context.Context, path string, query url.Values, limit int64, out any) error {
	api, ok := s.get().(podmanAPI)
	if !ok {
		return errors.New("runtime client has no Podman API")
	}
	return api.PodmanGet(ctx, path, query, limit, out)
}

// podmanStatsFailed recognises the error Podman 4 and 5 send, after a 200
// status, in place of the usage of a container with only a memory reservation.
func podmanStatsFailed(payload []byte) bool {
	var failure struct {
		Cause    string `json:"cause"`
		Response int    `json:"response"`
	}
	return json.Unmarshal(payload, &failure) == nil && failure.Cause != "" && failure.Response >= http.StatusBadRequest
}

type podmanStats struct {
	ContainerID string
	CPUNano     uint64
	// SystemNano is when Podman read the counters, in Unix nanoseconds.
	SystemNano  uint64
	MemUsage    uint64
	MemLimit    uint64
	BlockInput  uint64
	BlockOutput uint64
	// Podman 4 sends the network totals and Podman 5 each interface.
	NetInput  uint64
	NetOutput uint64
	Network   map[string]struct{ RxBytes, TxBytes uint64 }
}

func (s podmanStats) asDocker() containertypes.StatsResponse {
	stats := containertypes.StatsResponse{ID: s.ContainerID}
	if s.SystemNano > 0 && s.SystemNano <= 1<<63-1 {
		stats.Read = time.Unix(0, int64(s.SystemNano)).UTC()
	}
	stats.CPUStats.CPUUsage.TotalUsage = s.CPUNano
	stats.MemoryStats.Usage = s.MemUsage
	stats.MemoryStats.Limit = s.MemLimit
	stats.BlkioStats.IoServiceBytesRecursive = []containertypes.BlkioStatEntry{
		{Op: "read", Value: s.BlockInput},
		{Op: "write", Value: s.BlockOutput},
	}
	stats.Networks = make(map[string]containertypes.NetworkStats, len(s.Network)+1)
	for name, counters := range s.Network {
		stats.Networks[name] = containertypes.NetworkStats{RxBytes: counters.RxBytes, TxBytes: counters.TxBytes}
	}
	if len(s.Network) == 0 && (s.NetInput > 0 || s.NetOutput > 0) {
		stats.Networks["total"] = containertypes.NetworkStats{RxBytes: s.NetInput, TxBytes: s.NetOutput}
	}
	return stats
}

func (a *Agent) readPodmanStats(ctx context.Context, containerID string) (containertypes.StatsResponse, error) {
	api, ok := a.docker.(podmanAPI)
	if !ok {
		return containertypes.StatsResponse{}, errors.New("runtime client has no Podman API")
	}
	var reply struct {
		Error any
		Stats []podmanStats
	}
	query := url.Values{"containers": {containerID}, "stream": {"false"}}
	if err := api.PodmanGet(ctx, "/containers/stats", query, maxContainerStatsBodyBytes, &reply); err != nil {
		return containertypes.StatsResponse{}, err
	}
	if len(reply.Stats) != 1 || reply.Stats[0].ContainerID != containerID {
		return containertypes.StatsResponse{}, fmt.Errorf("podman returned no usage for the container (error: %v)", reply.Error)
	}
	return reply.Stats[0].asDocker(), nil
}

type podmanPodMember struct {
	ID      string `json:"Id"`
	Pod     string
	PodName string
	IsInfra bool
}

// refreshPodmanPods notes which pod each container is in. A failed read keeps
// the last answer: a container never changes pods.
func (a *Agent) refreshPodmanPods(ctx context.Context) {
	api, ok := a.docker.(podmanAPI)
	if !ok {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, podmanAPICallTimeout)
	defer cancel()
	var listed []podmanPodMember
	if err := api.PodmanGet(callCtx, "/containers/json", url.Values{"all": {"true"}}, maxPodmanContainerListBody, &listed); err != nil {
		a.logger.Debug().Err(err).Msg("Could not read Podman pods")
		return
	}
	pods := make(map[string]podmanPodMember)
	for _, member := range listed {
		if member.Pod != "" {
			pods[member.ID] = member
		}
	}
	a.podmanPodsMu.Lock()
	a.podmanPods = pods
	a.podmanPodsMu.Unlock()
}

// withPodmanPod adds the container's pod to what its labels say.
func (a *Agent) withPodmanPod(meta *agentsdocker.PodmanContainer, containerID string) *agentsdocker.PodmanContainer {
	a.podmanPodsMu.Lock()
	member, inPod := a.podmanPods[containerID]
	a.podmanPodsMu.Unlock()
	if !inPod {
		return meta
	}
	if meta == nil {
		meta = &agentsdocker.PodmanContainer{}
	}
	meta.PodID, meta.PodName, meta.Infra = member.Pod, member.PodName, member.IsInfra
	return meta
}
