package websocket

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func gapStateOrg(t *testing.T, message Message, wantType string) string {
	t.Helper()
	payload, ok := message.Data.(map[string]interface{})
	if message.Type != wantType || !ok {
		t.Fatalf("message = %#v, want a %s state", message, wantType)
	}
	org, _ := payload["org"].(string)
	return org
}

// A dashboard that asks for the full state must get its own organization's.
// Clients from before organizations existed belong to the default one.
func TestGapRequestedStateIsTheClientsOwnOrganizations(t *testing.T) {
	t.Parallel()
	hub := NewHub(func(orgID string) interface{} { return map[string]string{"org": orgID} })
	for orgID, want := range map[string]string{"org-a": "org-a", "org-b": "org-b", "default": "default", "": "default"} {
		client := &Client{hub: hub, id: "client-" + orgID, orgID: orgID, send: make(chan []byte, 4)}
		hub.mu.Lock()
		hub.clients[client] = true
		hub.mu.Unlock()
		hub.sendRequestedState(client)
		if got := gapStateOrg(t, readClientMessage(t, client, 5*time.Second), "rawData"); got != want {
			t.Errorf("client of %q was sent the infrastructure of %q", orgID, got)
		}
	}
}

// gapNextFrame returns the next frame that is not part of connecting.
func gapNextFrame(t *testing.T, client *Client) string {
	t.Helper()
	for {
		select {
		case data := <-client.send:
			var message Message
			if err := json.Unmarshal(data, &message); err != nil {
				t.Fatal(err)
			}
			if message.Type != "welcome" && message.Type != "initialState" {
				return string(data)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("client %s was sent nothing", client.id)
		}
	}
}

// When one organization's infrastructure changes, only its dashboards may be
// sent the new state. The marker event that follows proves that nothing was
// queued for the others before it.
func TestGapStateChangeOfOneOrganizationStaysWithIt(t *testing.T) {
	t.Parallel()
	for name, broadcast := range map[string]func(*Hub){
		"current state": func(hub *Hub) { hub.BroadcastCurrentStateToTenant("org-a") },
		"given state": func(hub *Hub) {
			hub.BroadcastStateToTenant("org-a", map[string]string{"host": "org-a-changed"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			hub := NewHub(func(orgID string) interface{} { return map[string]string{"host": orgID + "-changed"} })
			hub.coalesceWindow = time.Millisecond
			go hub.Run()
			t.Cleanup(hub.Stop)
			// Every dashboard already shows its organization's state.
			connect := func(orgID string) *Client {
				client := registerTenantTestClient(t, hub, orgID, orgID)
				if _, sent, err := client.queueFullState("initialState", map[string]string{"host": orgID}); err != nil || !sent {
					t.Fatalf("initial state sent = %t, err = %v", sent, err)
				}
				return client
			}
			owner := connect("org-a")
			others := []*Client{connect("org-b"), connect("default")}

			broadcast(hub)
			if frame := gapNextFrame(t, owner); !strings.Contains(frame, "org-a-changed") {
				t.Fatalf("org-a was sent %s, want its changed state", frame)
			}
			for _, client := range others {
				hub.BroadcastMessageToTenant(client.orgID, Message{Type: "marker"})
				if frame := gapNextFrame(t, client); !strings.Contains(frame, "marker") {
					t.Errorf("%s was sent %s after a change in org-a", client.orgID, frame)
				}
			}
		})
	}
}
