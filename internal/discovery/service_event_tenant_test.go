package discovery

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	pkgdiscovery "github.com/rcourtman/pulse-go-rewrite/pkg/discovery"
)

type recordedDiscoveryEvents struct {
	orgIDs []string
	msgs   []websocket.Message
}

func (r *recordedDiscoveryEvents) BroadcastMessageToTenant(orgID string, msg websocket.Message) {
	r.orgIDs = append(r.orgIDs, orgID)
	r.msgs = append(r.msgs, msg)
}

func TestDiscoveryCallbacksKeepOwningOrganization(t *testing.T) {
	for _, orgID := range []string{"org-a", "default", ""} {
		t.Run("org="+orgID, func(t *testing.T) {
			events := &recordedDiscoveryEvents{}
			service := NewService(nil, orgID, time.Minute, "192.0.2.0/24", nil)
			service.wsHub = events
			service.scannerFactory = func(config.DiscoveryConfig) (discoveryScanner, error) {
				return &fakeScanner{result: &pkgdiscovery.DiscoveryResult{
					Servers: []pkgdiscovery.DiscoveredServer{{IP: "192.0.2.10", Port: 8006, Type: "pve"}},
				}}, nil
			}
			service.performScan()
			if len(events.msgs) != 1 || events.msgs[0].Type != "discovery_update" {
				t.Fatalf("events = %+v, want one discovery_update", events.msgs)
			}
			if events.orgIDs[0] != orgID {
				t.Errorf("event targets org %q, want %q", events.orgIDs[0], orgID)
			}
			// Everyone who may read monitoring data receives this message.
			// The addresses and products a scan found are for administrators.
			wire, err := json.Marshal(events.msgs[0])
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{"192.0.2", "8006", "pve", "servers", "subnet", "environment"} {
				if strings.Contains(string(wire), private) {
					t.Errorf("live update carries scan details (%q): %s", private, wire)
				}
			}
			if result, _ := service.GetCachedResult(); len(result.Servers) != 1 {
				t.Errorf("result for /api/discover = %+v, want the server found", result)
			}
		})
	}
}
