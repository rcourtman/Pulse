package dockeragent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/distribution/reference"
	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
)

const NetworkJournal = "docker-network-update.json"

// NetworkUpdateBlock carries a bounded refusal, never host configuration
// or the contents of the updater's command line.
type NetworkUpdateBlock string

const (
	CASelected NetworkUpdateBlock = "ca-selected"
	CARunning  NetworkUpdateBlock = "ca-running"
	CAUnknown  NetworkUpdateBlock = "ca-unknown"
)

func (b NetworkUpdateBlock) Error() string {
	switch b {
	case CASelected:
		return "CA Auto Update manages part of this VPN group. To update with Pulse, exclude Gluetun and all its clients in CA Auto Update, then refresh."
	case CARunning:
		return "CA Auto Update is running. Wait for it to finish, then refresh."
	default:
		return "Pulse cannot verify CA Auto Update settings. Check the plugin and host access on Unraid, then refresh."
	}
}

// v1 checked cached health only. Require explicit host enrollment in the
// version that also proves a live path through the shared network.
const GluetunRuntime = "pulse-gluetun-v2"
const GluetunRuntimePath = "/usr/local/sbin/pulse-gluetun-runtime-v2"
const GluetunStartRefusal = "client start refused: no healthy Gluetun in the client network namespace"

// VPNStart is reported only for a client whose last start the runtime refused.
// It never schedules work or grants permission to start a container.
type VPNStart string

const (
	VPNWaiting     VPNStart = "waiting"
	VPNReady       VPNStart = "ready"
	VPNUnavailable VPNStart = "unavailable"
)

func (v VPNStart) Valid() bool {
	return v == VPNWaiting || v == VPNReady || v == VPNUnavailable
}

func (v VPNStart) Blocked() bool { return v != "" && v != VPNReady }

// The provider's own VPN probe, rather than a generic running check, must
// succeed both before the outage and before any client is allowed to start.
func GluetunProvider(in ct.InspectResponse) bool {
	if in.Config == nil || in.HostConfig == nil || in.Config.Healthcheck == nil || in.HostConfig.NetworkMode != network.NetworkBridge {
		return false
	}
	name, err := reference.ParseNormalizedNamed(in.Config.Image)
	if err != nil || name.Name() != "docker.io/qmcgaw/gluetun" {
		return false
	}
	switch strings.Join(in.Config.Healthcheck.Test, " ") {
	case "CMD /gluetun-entrypoint healthcheck", "CMD-SHELL /gluetun-entrypoint healthcheck":
	default:
		return false
	}
	for _, item := range in.Config.Env {
		k, v, _ := strings.Cut(item, "=")
		if k == "FIREWALL" && !slices.Contains([]string{"on", "true", "enabled", "yes", "1"}, strings.ToLower(v)) {
			return false
		}
	}
	return true
}

// NetworkGroup is the complete, ordered review. The provider is first.
// ConfigHash covers the local create configuration without sending it.
type NetworkGroup struct {
	Members  []NetworkMember `json:"members"`
	Revision string          `json:"revision"`
}

type NetworkMember struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Image          string `json:"image"`
	ImageID        string `json:"imageId"`
	Target         string `json:"target,omitempty"`
	Running        bool   `json:"running"`
	ConfigHash     string `json:"configHash"`
	StartupRuntime string `json:"startupRuntime,omitempty"`
	RestartPolicy  string `json:"restartPolicy"`
}

type NetworkChange struct {
	Group          NetworkGroup `json:"group"`
	UpgradeClients string       `json:"upgradeClients"`
}

func (g *NetworkGroup) Clone() *NetworkGroup {
	if g == nil || !featurerelease.DockerNetworkUpdate() {
		return nil
	}
	return &NetworkGroup{Members: slices.Clone(g.Members), Revision: g.Revision}
}

func (g *NetworkGroup) Fingerprint() string {
	b, _ := json.Marshal(g.Members)
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
}

// Review returns the public action parameters retained for another
// approver, including when the original inventory has already changed.
// The revision separately binds IDs and local configuration fingerprints.
func (g *NetworkGroup) Review() []map[string]any {
	rows := make([]map[string]any, 0, len(g.Members))
	for _, m := range g.Members {
		rows = append(rows, map[string]any{"name": m.Name, "running": m.Running, "image": m.Image, "imageId": m.ImageID, "target": m.Target})
	}
	return rows
}

func (g *NetworkGroup) Valid(id string) bool {
	return g.validMembers(id) && g.Members[0].Target != ""
}

// ValidObservation describes the running daemon, never an upgrade request.
func (g *NetworkGroup) ValidObservation(id string) bool {
	return g.validMembers(id) && !slices.ContainsFunc(g.Members, func(m NetworkMember) bool { return m.Target != "" })
}

func (g *NetworkGroup) validMembers(id string) bool {
	if !featurerelease.DockerNetworkUpdate() || g == nil || len(g.Members) < 2 || len(g.Members) > 16 || g.Members[0].ID != id || !g.Members[0].Running {
		return false
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i, m := range g.Members {
		// The named host runtime guards every client start, including Docker
		// restarts outside the agent. Never accept partial opt-in.
		if m.RestartPolicy != "no" && m.RestartPolicy != "unless-stopped" {
			return false
		}
		if i == 0 {
			if m.StartupRuntime != "" {
				return false
			}
		} else if m.StartupRuntime != g.Members[1].StartupRuntime || (m.StartupRuntime != "" && (m.StartupRuntime != GluetunRuntime || g.Members[0].Name != "gluetun")) || (m.RestartPolicy == "unless-stopped" && m.StartupRuntime == "") {
			return false
		}
		if !composeHashPattern.MatchString("sha256:"+m.ID) || !composeNamePattern.MatchString(m.Name) || ids[m.ID] || names[m.Name] || (i > 1 && g.Members[i-1].Name >= m.Name) ||
			!composeHashPattern.MatchString(m.ImageID) || !composeHashPattern.MatchString(m.ConfigHash) || (m.Target != "" && !composeHashPattern.MatchString(m.Target)) || len(m.Image) > 512 || strings.Contains(m.Image, "@") {
			return false
		}
		if _, err := reference.ParseNormalizedNamed(m.Image); err != nil {
			return false
		}
		ids[m.ID], names[m.Name] = true, true
	}
	return g.Revision == g.Fingerprint()
}

// UpgradeClients is a canonical comma-separated selection in review order.
// The provider always upgrades, all other clients retain their image ID.
func (c *NetworkChange) Valid(id string) bool {
	if c == nil || !c.Group.Valid(id) {
		return false
	}
	var selected []string
	for _, m := range c.Group.Members[1:] {
		if m.Target != "" && c.Upgrades(m) {
			selected = append(selected, m.Name)
		}
	}
	return strings.Join(selected, ",") == c.UpgradeClients
}

func (c *NetworkChange) Upgrades(m NetworkMember) bool {
	return m.ID == c.Group.Members[0].ID || slices.Contains(strings.Split(c.UpgradeClients, ","), m.Name)
}
