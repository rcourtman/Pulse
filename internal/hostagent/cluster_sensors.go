package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// clusterPeer represents a discovered Proxmox cluster node.
type clusterPeer struct {
	Name   string // Proxmox node name
	IP     string // Node IP address from cluster status
	Online bool   // Whether the node is online
	Local  bool   // Whether this is the local node
}

// pveshClusterStatus is the JSON shape returned by `pvesh get /cluster/status`.
type pveshClusterStatus struct {
	Type   string `json:"type"` // "cluster" or "node"
	Name   string `json:"name"`
	IP     string `json:"ip,omitempty"`
	Local  int    `json:"local,omitempty"` // 1 if this is the local node
	Online int    `json:"online,omitempty"`
	// Other fields exist but we only need these
}

const (
	clusterSensorsPerPeerTimeout = 8 * time.Second
	clusterSensorsTotalBudget    = 15 * time.Second

	// clusterPeerFailureWarnInterval bounds how often the same failure for
	// the same peer is repeated at warn level. Collection runs every agent
	// interval, so an unbounded warning would flood the journal exactly as
	// the failed logins already flood the peer's auth log.
	clusterPeerFailureWarnInterval = time.Hour
)

// clusterSSHKeyCandidates are root's default identities that Proxmox
// cluster trust may use. `pvecm` sets up mutual trust with the RSA key, while
// an administrator may also have created an unrelated Ed25519 key. Every one
// that exists is offered: `ssh -i` replaces ssh's default identity list, so
// offering only the first found key locked the agent out of peers that trust
// the other one (#3064).
var clusterSSHKeyCandidates = []string{
	"/root/.ssh/id_ed25519",
	"/root/.ssh/id_rsa",
}

// Peer read failure classes. They describe the observed ssh outcome only and
// never carry the peer's output.
const (
	clusterPeerFailureAuth    = "authentication refused"
	clusterPeerFailureTimeout = "timed out"
	clusterPeerFailureConnect = "connection failed"
)

// clusterPeerFailureLog rate-limits peer read failure warnings per peer and
// failure class, and reports recovery once after a warned failure.
type clusterPeerFailureLog struct {
	mu     sync.Mutex
	warned map[string]clusterPeerFailureEntry
}

type clusterPeerFailureEntry struct {
	reason string
	at     time.Time
}

// shouldWarn reports whether this failure should be logged at warn level now:
// the first time, when the failure class changes, or once the interval has
// passed since the last warning for this peer.
func (l *clusterPeerFailureLog) shouldWarn(peer, reason string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.warned == nil {
		l.warned = make(map[string]clusterPeerFailureEntry)
	}
	if prev, ok := l.warned[peer]; ok && prev.reason == reason && now.Sub(prev.at) < clusterPeerFailureWarnInterval {
		return false
	}
	l.warned[peer] = clusterPeerFailureEntry{reason: reason, at: now}
	return true
}

// recovered clears a peer's warned failure and reports whether one existed.
func (l *clusterPeerFailureLog) recovered(peer string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.warned[peer]; !ok {
		return false
	}
	delete(l.warned, peer)
	return true
}

// classifyClusterPeerFailure maps a failed peer read to a fixed class. The
// remote command always exits 0 (`|| true`), so a command error is an ssh
// transport or authentication failure, or the per-peer deadline.
func classifyClusterPeerFailure(ctx context.Context, output string, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return clusterPeerFailureTimeout
	}
	if strings.Contains(output, "Permission denied") || strings.Contains(err.Error(), "Permission denied") {
		return clusterPeerFailureAuth
	}
	return clusterPeerFailureConnect
}

// collectClusterSensors discovers Proxmox cluster siblings and collects temperature
// data from each via SSH. Returns nil if not in a cluster or no peers are reachable.
func (a *Agent) collectClusterSensors(ctx context.Context) []agentshost.ClusterNodeSensors {
	if !a.cfg.EnableProxmox || a.cfg.DisableClusterPeerSensors {
		return nil
	}

	// Only collect on Linux (Proxmox is Linux-only)
	if a.collector.GOOS() != "linux" {
		return nil
	}

	budgetCtx, budgetCancel := context.WithTimeout(ctx, clusterSensorsTotalBudget)
	defer budgetCancel()

	// Discover cluster peers
	peers, err := a.discoverClusterPeers(budgetCtx)
	if err != nil {
		a.logger.Debug().Err(err).Msg("Failed to discover cluster peers for sensor collection")
		return nil
	}

	// Filter to online, remote peers only
	var remotePeers []clusterPeer
	for _, p := range peers {
		if !p.Local && p.Online && p.IP != "" {
			remotePeers = append(remotePeers, p)
		}
	}

	if len(remotePeers) == 0 {
		return nil
	}

	// Find SSH keys for inter-node communication
	sshKeyPaths := a.findClusterSSHKeys()
	if len(sshKeyPaths) == 0 {
		a.logger.Debug().Msg("No Proxmox cluster SSH key found, skipping cluster sensor collection")
		return nil
	}

	// Collect from all peers in parallel
	type peerResult struct {
		NodeName string
		Sensors  agentshost.Sensors
		OK       bool
	}

	var wg sync.WaitGroup
	results := make([]peerResult, len(remotePeers))

	for i, peer := range remotePeers {
		wg.Add(1)
		go func(idx int, p clusterPeer) {
			defer wg.Done()

			peerCtx, peerCancel := context.WithTimeout(budgetCtx, clusterSensorsPerPeerTimeout)
			defer peerCancel()

			sensors, err := a.collectPeerSensors(peerCtx, p, sshKeyPaths)
			if err != nil {
				a.logClusterPeerFailure(peerCtx, p, sshKeyPaths, err)
				return
			}
			if a.clusterPeerFailures.recovered(strings.ToLower(p.Name)) {
				a.logger.Info().
					Str("peer", p.Name).
					Str("ip", p.IP).
					Msg("Cluster peer temperature collection over SSH recovered")
			}

			results[idx] = peerResult{
				NodeName: strings.ToLower(p.Name),
				Sensors:  sensors,
				OK:       true,
			}
		}(i, peer)
	}

	wg.Wait()

	// Build result slice from successful collections
	now := time.Now().UTC().Format(time.RFC3339)
	var clusterSensors []agentshost.ClusterNodeSensors
	for _, r := range results {
		if r.OK && len(r.Sensors.TemperatureCelsius) > 0 {
			clusterSensors = append(clusterSensors, agentshost.ClusterNodeSensors{
				NodeName:    r.NodeName,
				Sensors:     r.Sensors,
				CollectedAt: now,
			})
		}
	}

	if len(clusterSensors) > 0 {
		a.logger.Debug().
			Int("peerCount", len(remotePeers)).
			Int("successCount", len(clusterSensors)).
			Msg("Collected cluster peer sensor data")
	}

	return clusterSensors
}

// discoverClusterPeers runs pvesh to get the cluster node list.
func (a *Agent) discoverClusterPeers(ctx context.Context) ([]clusterPeer, error) {
	output, err := a.collector.CommandCombinedOutput(ctx, "pvesh", "get", "/cluster/status", "--output-format", "json")
	if err != nil {
		return nil, err
	}

	return parseClusterStatus(output)
}

// parseClusterStatus parses the JSON output of `pvesh get /cluster/status`.
func parseClusterStatus(jsonOutput string) ([]clusterPeer, error) {
	var entries []pveshClusterStatus
	if err := json.Unmarshal([]byte(jsonOutput), &entries); err != nil {
		return nil, err
	}

	var peers []clusterPeer
	for _, entry := range entries {
		if entry.Type != "node" {
			continue
		}
		peers = append(peers, clusterPeer{
			Name:   entry.Name,
			IP:     entry.IP,
			Online: entry.Online == 1,
			Local:  entry.Local == 1,
		})
	}

	return peers, nil
}

// logClusterPeerFailure records a failed peer read. Every failure stays at
// debug level; a warning names the peer and failure class once per class and
// interval, so an operator can learn why a peer's temperatures are missing
// without reading the peer's auth log. Peer output is never logged.
func (a *Agent) logClusterPeerFailure(ctx context.Context, p clusterPeer, sshKeyPaths []string, err error) {
	var output string
	var peerErr *clusterPeerReadError
	if errors.As(err, &peerErr) {
		output = peerErr.output
	}
	reason := classifyClusterPeerFailure(ctx, output, err)
	a.logger.Debug().
		Err(err).
		Str("peer", p.Name).
		Str("ip", p.IP).
		Str("reason", reason).
		Msg("Failed to collect sensors from cluster peer")
	if !a.clusterPeerFailures.shouldWarn(strings.ToLower(p.Name), reason, a.collector.Now()) {
		return
	}
	event := a.logger.Warn().
		Str("peer", p.Name).
		Str("ip", p.IP).
		Str("reason", reason).
		Strs("keysOffered", sshKeyPaths)
	if reason == clusterPeerFailureAuth {
		event = event.Str("hint", "the peer accepted none of the offered root SSH keys; if every cluster node runs its own Pulse agent, --disable-cluster-peer-sensors stops these peer reads")
	}
	event.Msg("Cannot read temperatures from Proxmox cluster peer over SSH; repeated failures are logged at debug level for the next hour")
}

// clusterPeerReadError carries ssh's own output for failure classification.
// It is not logged.
type clusterPeerReadError struct {
	err    error
	output string
}

func (e *clusterPeerReadError) Error() string { return e.err.Error() }
func (e *clusterPeerReadError) Unwrap() error { return e.err }

// findClusterSSHKeys returns every existing root identity that Proxmox
// inter-node SSH trust may use, in the order ssh offers them. Proxmox
// clusters set up mutual root SSH trust during `pvecm add`.
func (a *Agent) findClusterSSHKeys() []string {
	var keys []string
	for _, path := range clusterSSHKeyCandidates {
		if _, err := a.collector.Stat(path); err == nil {
			keys = append(keys, path)
		}
	}
	return keys
}

// collectPeerSensors SSHes to a peer node and runs `sensors -j` to collect temperature data.
func (a *Agent) collectPeerSensors(ctx context.Context, peer clusterPeer, sshKeyPaths []string) (agentshost.Sensors, error) {
	// StrictHostKeyChecking=no is intentional here: Proxmox cluster nodes have
	// mutual root SSH trust set up by `pvecm add`, but the local known_hosts
	// may not include all peer IPs (e.g., after adding a new node). Since the
	// agent already runs as root inside the trusted cluster network and only
	// reads temperature data, the MITM risk is acceptable. This differs from
	// the Pulse server SSH path which manages its own known_hosts file.
	args := make([]string, 0, 2*len(sshKeyPaths)+12)
	for _, keyPath := range sshKeyPaths {
		args = append(args, "-i", keyPath)
	}
	args = append(args,
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"root@"+peer.IP,
		"sensors -j 2>/dev/null || true",
	)
	output, err := a.collector.CommandCombinedOutput(ctx, "ssh", args...)
	if err != nil {
		return agentshost.Sensors{}, &clusterPeerReadError{err: err, output: output}
	}

	// ssh's stderr is part of this output. It can complain about one offered
	// key, such as one with loose permissions, and still log in with another,
	// so the reading starts at the JSON object.
	if start := strings.Index(output, "{"); start > 0 {
		output = output[start:]
	}
	output = strings.TrimSpace(output)
	if output == "" || output == "{}" {
		return agentshost.Sensors{}, nil
	}

	// Parse using the shared sensors parser
	tempData, err := a.collector.SensorsParse(output)
	if err != nil {
		return agentshost.Sensors{}, err
	}

	if !tempData.Available {
		return agentshost.Sensors{}, nil
	}

	// Convert to flat sensor format using the shared helper. Peer readings
	// only feed node temperature, so the native inventory, which belongs to
	// each host's own agent report, is not repeated for every peer.
	result := convertTemperatureDataToSensors(tempData)
	result.Native = nil
	return result, nil
}
