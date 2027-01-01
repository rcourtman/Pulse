package dockeragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	swarmtypes "github.com/moby/moby/api/types/swarm"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
	"github.com/moby/moby/client/pkg/versions"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/gluetunprobe"
)

type dockerFilters map[string]map[string]bool

func newDockerFilters() dockerFilters {
	return make(dockerFilters)
}

func (f dockerFilters) Add(key, value string) {
	if _, ok := f[key]; ok {
		f[key][value] = true
		return
	}
	f[key] = map[string]bool{value: true}
}

func (f dockerFilters) Get(key string) []string {
	values := f[key]
	if len(values) == 0 {
		return []string{}
	}

	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	return result
}

func (f dockerFilters) Len() int {
	return len(f)
}

func (f dockerFilters) toClientFilters() client.Filters {
	if len(f) == 0 {
		return nil
	}

	out := make(client.Filters, len(f))
	for key, values := range f {
		copied := make(map[string]bool, len(values))
		for value, enabled := range values {
			copied[value] = enabled
		}
		out[key] = copied
	}
	return out
}

type dockerContainerListOptions struct {
	All     bool
	Filters dockerFilters
}

type dockerStatsResponseReader struct {
	Body io.ReadCloser
}

type dockerImagePullOptions struct {
	RegistryAuth string
	// Platform is the platform to pull; nil leaves the choice to the daemon.
	Platform *v1.Platform
}

type dockerContainerStopOptions struct {
	Signal  string
	Timeout *int
}

type dockerContainerStartOptions struct {
	CheckpointID  string
	CheckpointDir string
}

type dockerContainerRestartOptions struct {
	Signal  string
	Timeout *int
}

type dockerContainerRemoveOptions struct {
	RemoveVolumes bool
	RemoveLinks   bool
	Force         bool
}

type dockerServiceListOptions struct {
	Status bool
}

type dockerImageListOptions struct {
	All        bool
	SharedSize bool
	Filters    dockerFilters
}

type dockerVolumeListOptions struct {
	Filters dockerFilters
}

type dockerNetworkListOptions struct {
	Filters dockerFilters
}

type dockerDiskUsageOptions struct {
	Containers bool
	Images     bool
	BuildCache bool
	Volumes    bool
	Verbose    bool
}

type dockerTaskListOptions struct {
	Filters dockerFilters
}

type dockerNodeListOptions struct {
	Filters dockerFilters
}

type dockerSecretListOptions struct {
	Filters dockerFilters
}

type dockerConfigListOptions struct {
	Filters dockerFilters
}

// eventLogReadTime is how long the daemon may take to read back its event log.
const eventLogReadTime = 3 * time.Second

type dockerClient interface {
	CheckGluetunPath(context.Context, int, ...int) bool
	Info(ctx context.Context) (systemtypes.Info, error)
	DaemonHost() string
	ContainerList(ctx context.Context, options dockerContainerListOptions) ([]containertypes.Summary, error)
	ContainerInspectWithRaw(ctx context.Context, containerID string, size bool) (containertypes.InspectResponse, []byte, error)
	ContainerStatsOneShot(ctx context.Context, containerID string) (dockerStatsResponseReader, error)
	ContainerInspect(ctx context.Context, containerID string) (containertypes.InspectResponse, error)
	// ContainerLogTail returns the raw stream of the container's last lines
	// of stdout and stderr. The stream is multiplexed unless the container
	// has a TTY.
	ContainerLogTail(ctx context.Context, containerID string, lines int) (io.ReadCloser, error)
	ImagePull(ctx context.Context, ref string, options dockerImagePullOptions) (io.ReadCloser, error)
	// ContainerEvents returns the container events the daemon still has since
	// the given time, oldest first.
	ContainerEvents(ctx context.Context, since time.Time) ([]events.Message, error)
	ContainerStop(ctx context.Context, containerID string, options dockerContainerStopOptions) error
	ContainerRestart(ctx context.Context, containerID string, options dockerContainerRestartOptions) error
	SetContainerRestartPolicy(ctx context.Context, containerID string, policy containertypes.RestartPolicy) error
	ContainerRename(ctx context.Context, containerID, newName string) error
	ContainerCreate(ctx context.Context, config *containertypes.Config, hostConfig *containertypes.HostConfig, networkingConfig *network.NetworkingConfig, platform *v1.Platform, containerName string) (containertypes.CreateResponse, error)
	NetworkConnect(ctx context.Context, networkID, containerID string, config *network.EndpointSettings) error
	ContainerStart(ctx context.Context, containerID string, options dockerContainerStartOptions) error
	ContainerRemove(ctx context.Context, containerID string, options dockerContainerRemoveOptions) error
	ImageList(ctx context.Context, options dockerImageListOptions) ([]image.Summary, error)
	VolumeList(ctx context.Context, options dockerVolumeListOptions) ([]volume.Volume, error)
	NetworkList(ctx context.Context, options dockerNetworkListOptions) ([]network.Summary, error)
	DiskUsage(ctx context.Context, options dockerDiskUsageOptions) (client.DiskUsageResult, error)
	ServiceList(ctx context.Context, options dockerServiceListOptions) ([]swarmtypes.Service, error)
	TaskList(ctx context.Context, options dockerTaskListOptions) ([]swarmtypes.Task, error)
	NodeList(ctx context.Context, options dockerNodeListOptions) ([]swarmtypes.Node, error)
	SecretList(ctx context.Context, options dockerSecretListOptions) ([]swarmtypes.Secret, error)
	ConfigList(ctx context.Context, options dockerConfigListOptions) ([]swarmtypes.Config, error)
	ImageInspectWithRaw(ctx context.Context, imageID string) (image.InspectResponse, []byte, error)
	Close() error
}

type mobyDockerClient struct {
	*client.Client
}

func newMobyDockerClient(opts ...client.Opt) (dockerClient, error) {
	cli, err := client.New(opts...)
	if err != nil {
		return nil, err
	}
	return &mobyDockerClient{Client: cli}, nil
}

// gatewayWithPrefix matches an IPAM gateway written as an address and prefix
// length, such as "fd00::1/64".
var gatewayWithPrefix = regexp.MustCompile(`("Gateway"\s*:\s*"[0-9A-Fa-f:.]+)/[0-9]{1,3}"`)

// Daemon PIDs are only meaningful for the enrolled local engine.
func (m *mobyDockerClient) CheckGluetunPath(ctx context.Context, pid int, clients ...int) bool {
	switch m.DaemonHost() {
	case "unix:///var/run/docker.sock", "unix:///run/docker.sock":
		return gluetunprobe.Check(ctx, pid, clients...)
	default:
		return false
	}
}

func (m *mobyDockerClient) Info(ctx context.Context) (systemtypes.Info, error) {
	result, err := m.Client.Info(ctx, client.InfoOptions{})
	if err != nil {
		return systemtypes.Info{}, err
	}
	return result.Info, nil
}

func (m *mobyDockerClient) ContainerList(ctx context.Context, options dockerContainerListOptions) ([]containertypes.Summary, error) {
	result, err := m.Client.ContainerList(ctx, client.ContainerListOptions{
		All:     options.All,
		Filters: options.Filters.toClientFilters(),
	})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) ContainerInspectWithRaw(ctx context.Context, containerID string, size bool) (containertypes.InspectResponse, []byte, error) {
	result, err := m.Client.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{Size: size})
	if err != nil {
		return containertypes.InspectResponse{}, nil, err
	}
	return result.Container, result.Raw, nil
}

func (m *mobyDockerClient) ContainerStatsOneShot(ctx context.Context, containerID string) (dockerStatsResponseReader, error) {
	result, err := m.Client.ContainerStats(ctx, containerID, client.ContainerStatsOptions{
		Stream:                false,
		IncludePreviousSample: false,
	})
	if err != nil {
		return dockerStatsResponseReader{}, err
	}
	return dockerStatsResponseReader{Body: result.Body}, nil
}

func (m *mobyDockerClient) ContainerLogTail(ctx context.Context, containerID string, lines int) (io.ReadCloser, error) {
	return m.Client.ContainerLogs(ctx, containerID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       strconv.Itoa(lines),
	})
}

func (m *mobyDockerClient) ContainerInspect(ctx context.Context, containerID string) (containertypes.InspectResponse, error) {
	result, err := m.Client.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return containertypes.InspectResponse{}, err
	}
	restoreConfiguredMAC(&result.Container, result.Raw)
	return result.Container, nil
}

// restoreConfiguredMAC puts the MAC address a container was created with on its
// main network. Up to API 1.51 the daemon reports it in the configuration, which
// the client no longer decodes, and a stopped container has it nowhere else.
func restoreConfiguredMAC(inspect *containertypes.InspectResponse, raw []byte) {
	var configured struct{ Config struct{ MacAddress string } }
	if json.Unmarshal(raw, &configured) != nil || configured.Config.MacAddress == "" ||
		inspect.HostConfig == nil || inspect.NetworkSettings == nil {
		return
	}
	mac, err := net.ParseMAC(configured.Config.MacAddress)
	if err != nil {
		return
	}
	mode := string(inspect.HostConfig.NetworkMode)
	if mode == "" || mode == "default" {
		mode = "bridge"
	}
	if endpoint := inspect.NetworkSettings.Networks[mode]; endpoint != nil && len(endpoint.MacAddress) == 0 {
		endpoint.MacAddress = network.HardwareAddr(mac)
	}
}

func (m *mobyDockerClient) ContainerEvents(ctx context.Context, since time.Time) ([]events.Message, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// An end time makes the daemon send what it has and close the stream. Podman
	// reads its log until then, so an end time of now would cut the list short.
	stream := m.Client.Events(ctx, client.EventsListOptions{
		Since:   since.Format(time.RFC3339Nano),
		Until:   time.Now().Add(eventLogReadTime).Format(time.RFC3339Nano),
		Filters: client.Filters{"type": {string(events.ContainerEventType): true}},
	})
	var messages []events.Message
	for {
		select {
		case message := <-stream.Messages:
			messages = append(messages, message)
		case err := <-stream.Err:
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			return messages, nil
		}
	}
}

func (m *mobyDockerClient) ImagePull(ctx context.Context, ref string, options dockerImagePullOptions) (io.ReadCloser, error) {
	pull := client.ImagePullOptions{RegistryAuth: options.RegistryAuth}
	if options.Platform != nil {
		pull.Platforms = []v1.Platform{*options.Platform}
	}
	return m.Client.ImagePull(ctx, ref, pull)
}

func (m *mobyDockerClient) ContainerStop(ctx context.Context, containerID string, options dockerContainerStopOptions) error {
	_, err := m.Client.ContainerStop(ctx, containerID, client.ContainerStopOptions{
		Signal:  options.Signal,
		Timeout: options.Timeout,
	})
	return err
}

func (m *mobyDockerClient) ContainerRestart(ctx context.Context, containerID string, options dockerContainerRestartOptions) error {
	_, err := m.Client.ContainerRestart(ctx, containerID, client.ContainerRestartOptions{
		Signal:  options.Signal,
		Timeout: options.Timeout,
	})
	return err
}

func (m *mobyDockerClient) SetContainerRestartPolicy(ctx context.Context, containerID string, policy containertypes.RestartPolicy) error {
	_, err := m.Client.ContainerUpdate(ctx, containerID, client.ContainerUpdateOptions{RestartPolicy: &policy})
	return err
}

func (m *mobyDockerClient) ContainerRename(ctx context.Context, containerID, newName string) error {
	_, err := m.Client.ContainerRename(ctx, containerID, client.ContainerRenameOptions{NewName: newName})
	return err
}

func (m *mobyDockerClient) ContainerCreate(ctx context.Context, config *containertypes.Config, hostConfig *containertypes.HostConfig, networkingConfig *network.NetworkingConfig, platform *v1.Platform, containerName string) (containertypes.CreateResponse, error) {
	if versions.LessThan(m.Client.ClientVersion(), "1.44") && networkingConfig != nil && !strings.HasPrefix(m.DaemonHost(), "http") {
		for _, endpoint := range networkingConfig.EndpointsConfig {
			if endpoint != nil && len(endpoint.MacAddress) != 0 {
				return m.createWithConfigMAC(ctx, config, hostConfig, networkingConfig, platform, containerName, endpoint.MacAddress.String())
			}
		}
	}
	result, err := m.Client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:           config,
		HostConfig:       hostConfig,
		NetworkingConfig: networkingConfig,
		Platform:         platform,
		Name:             containerName,
	})
	if err != nil {
		return containertypes.CreateResponse{}, err
	}
	return containertypes.CreateResponse{ID: result.ID, Warnings: result.Warnings}, nil
}

// createWithConfigMAC creates a container with a MAC address of its own on
// Docker 24 and older. Those read it from the container configuration only,
// where the client can no longer put it, and ignore it on the network.
func (m *mobyDockerClient) createWithConfigMAC(ctx context.Context, config *containertypes.Config, hostConfig *containertypes.HostConfig, networkingConfig *network.NetworkingConfig, platform *v1.Platform, containerName, mac string) (containertypes.CreateResponse, error) {
	var created containertypes.CreateResponse
	encoded, err := json.Marshal(containertypes.CreateRequest{Config: config, HostConfig: hostConfig, NetworkingConfig: networkingConfig})
	if err != nil {
		return created, err
	}
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&fields); err != nil {
		return created, err
	}
	fields["MacAddress"] = mac
	if encoded, err = json.Marshal(fields); err != nil {
		return created, err
	}
	query := url.Values{"name": {containerName}}
	if platform != nil {
		query.Set("platform", path.Join(platform.OS, platform.Architecture, platform.Variant))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/v"+m.Client.ClientVersion()+"/containers/create?"+query.Encode(), bytes.NewReader(encoded))
	if err != nil {
		return created, err
	}
	req.Header.Set("Content-Type", "application/json")
	dial := m.Client.Dialer()
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return created, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return created, err
	}
	if resp.StatusCode != http.StatusCreated {
		var failure struct{ Message string }
		if json.Unmarshal(body, &failure) != nil || failure.Message == "" {
			failure.Message = resp.Status
		}
		return created, fmt.Errorf("Error response from daemon: %s", failure.Message)
	}
	return created, json.Unmarshal(body, &created)
}

func (m *mobyDockerClient) NetworkConnect(ctx context.Context, networkID, containerID string, config *network.EndpointSettings) error {
	_, err := m.Client.NetworkConnect(ctx, networkID, client.NetworkConnectOptions{
		Container:      containerID,
		EndpointConfig: config,
	})
	return err
}

func (m *mobyDockerClient) ContainerStart(ctx context.Context, containerID string, options dockerContainerStartOptions) error {
	_, err := m.Client.ContainerStart(ctx, containerID, client.ContainerStartOptions{
		CheckpointID:  options.CheckpointID,
		CheckpointDir: options.CheckpointDir,
	})
	return err
}

func (m *mobyDockerClient) ContainerRemove(ctx context.Context, containerID string, options dockerContainerRemoveOptions) error {
	_, err := m.Client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{
		RemoveVolumes: options.RemoveVolumes,
		RemoveLinks:   options.RemoveLinks,
		Force:         options.Force,
	})
	return err
}

func (m *mobyDockerClient) ImageList(ctx context.Context, options dockerImageListOptions) ([]image.Summary, error) {
	result, err := m.Client.ImageList(ctx, client.ImageListOptions{
		All:        options.All,
		SharedSize: options.SharedSize,
		Filters:    options.Filters.toClientFilters(),
	})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) VolumeList(ctx context.Context, options dockerVolumeListOptions) ([]volume.Volume, error) {
	result, err := m.Client.VolumeList(ctx, client.VolumeListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) NetworkList(ctx context.Context, options dockerNetworkListOptions) ([]network.Summary, error) {
	result, err := m.Client.NetworkList(ctx, client.NetworkListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil && len(options.Filters) == 0 && strings.Contains(err.Error(), "ParseAddr(") {
		return m.networkListWithGatewayPrefixes(ctx)
	}
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

// networkListWithGatewayPrefixes reads GET /networks from Docker 27 and
// earlier. Those daemons write the gateway of an automatically chosen IPv6
// subnet with its prefix length. The client library reads a plain address
// there and rejects the reply for every network on the host, so this asks
// again over the client's own connection and drops the prefix length.
func (m *mobyDockerClient) networkListWithGatewayPrefixes(ctx context.Context) ([]network.Summary, error) {
	host, err := client.ParseHostURL(m.DaemonHost())
	if err != nil {
		return nil, err
	}
	basePath := ""
	if host.Scheme == "tcp" {
		basePath = strings.TrimSuffix(host.Path, "/")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+basePath+"/v"+m.ClientVersion()+"/networks", nil)
	if err != nil {
		return nil, err
	}
	dial := m.Dialer()
	resp, err := (&http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}).RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list networks: daemon answered %s", resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var networks []network.Summary
	if err := json.Unmarshal(gatewayWithPrefix.ReplaceAll(data, []byte(`$1"`)), &networks); err != nil {
		return nil, err
	}
	return networks, nil
}

func (m *mobyDockerClient) DiskUsage(ctx context.Context, options dockerDiskUsageOptions) (client.DiskUsageResult, error) {
	result, err := m.Client.DiskUsage(ctx, client.DiskUsageOptions{
		Containers: options.Containers,
		Images:     options.Images,
		BuildCache: options.BuildCache,
		Volumes:    options.Volumes,
		Verbose:    options.Verbose,
	})
	// Moby formats response-body errors as text. Keep the deadline visible
	// to storage scan backoff even when the daemon stalls mid-response.
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		return result, context.DeadlineExceeded
	}
	return result, err
}

func (m *mobyDockerClient) ServiceList(ctx context.Context, options dockerServiceListOptions) ([]swarmtypes.Service, error) {
	result, err := m.Client.ServiceList(ctx, client.ServiceListOptions{Status: options.Status})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) TaskList(ctx context.Context, options dockerTaskListOptions) ([]swarmtypes.Task, error) {
	result, err := m.Client.TaskList(ctx, client.TaskListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) NodeList(ctx context.Context, options dockerNodeListOptions) ([]swarmtypes.Node, error) {
	result, err := m.Client.NodeList(ctx, client.NodeListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) SecretList(ctx context.Context, options dockerSecretListOptions) ([]swarmtypes.Secret, error) {
	result, err := m.Client.SecretList(ctx, client.SecretListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) ConfigList(ctx context.Context, options dockerConfigListOptions) ([]swarmtypes.Config, error) {
	result, err := m.Client.ConfigList(ctx, client.ConfigListOptions{Filters: options.Filters.toClientFilters()})
	if err != nil {
		return nil, err
	}
	return result.Items, nil
}

func (m *mobyDockerClient) ImageInspectWithRaw(ctx context.Context, imageID string) (image.InspectResponse, []byte, error) {
	result, err := m.Client.ImageInspect(ctx, imageID)
	if err != nil {
		return image.InspectResponse{}, nil, err
	}
	return result.InspectResponse, nil, nil
}
