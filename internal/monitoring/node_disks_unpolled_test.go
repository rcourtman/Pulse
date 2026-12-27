package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestNodeDisksUnpolled(t *testing.T) {
	on, off := true, false
	m := &Monitor{
		state: models.NewState(),
		config: &config.Config{PVEInstances: []config.PVEInstance{
			{Name: "default"},
			{Name: "on", MonitorPhysicalDisks: &on},
			{Name: "off", MonitorPhysicalDisks: &off},
		}},
	}
	m.state.UpdateNodes([]models.Node{
		{ID: "default-node", Instance: "default"},
		{ID: "on-node", Instance: "on"},
		{ID: "off-node", Instance: "off"},
	})

	for nodeID, want := range map[string]bool{"default-node": false, "on-node": false, "off-node": true, "unknown": false} {
		if got := m.nodeDisksUnpolled(nodeID); got != want {
			t.Errorf("nodeDisksUnpolled(%q) = %v, want %v", nodeID, got, want)
		}
	}
}
