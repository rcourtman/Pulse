package dockeragent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/distribution/reference"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
)

const NetworkJournal = "docker-network-update.json"

// NetworkGroup is the complete, ordered review. The provider is first.
// ConfigHash covers the local create configuration without sending it.
type NetworkGroup struct {
	Members  []NetworkMember `json:"members"`
	Revision string          `json:"revision"`
}

type NetworkMember struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Image         string `json:"image"`
	ImageID       string `json:"imageId"`
	Target        string `json:"target,omitempty"`
	Running       bool   `json:"running"`
	ConfigHash    string `json:"configHash"`
	RestartPolicy string `json:"restartPolicy"`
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
	if !featurerelease.DockerNetworkUpdate() || g == nil || len(g.Members) < 2 || len(g.Members) > 16 || g.Members[0].ID != id || !g.Members[0].Running || g.Members[0].Target == "" {
		return false
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i, m := range g.Members {
		// The daemon can restart a client before its network provider is
		// healthy. Require explicit evidence even for a stopped client.
		// A missing field also rejects plans made by older development agents.
		if m.RestartPolicy != "no" && !(i == 0 && m.RestartPolicy == "unless-stopped") {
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
