package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Proxmox reports a container's CPU count as cores, or cpulimit when no cores
// are set, so half a CPU arrives as 0.5. One such row must not cost the list.
func TestClusterResourcesAcceptFractionalCPUCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"qemu/100","type":"qemu","vmid":100,"node":"a","status":"running","name":"web","maxcpu":4},
			{"id":"lxc/101","type":"lxc","vmid":101,"node":"a","status":"running","name":"half","maxcpu":0.5},
			{"id":"lxc/102","type":"lxc","vmid":102,"node":"a","status":"running","name":"text","maxcpu":"1.5"},
			{"id":"lxc/103","type":"lxc","vmid":103,"node":"b","status":"unknown"}]}`))
	}))
	defer server.Close()
	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "u@pam!t", TokenValue: "x"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := client.GetClusterResources(context.Background(), "vm")
	if err != nil {
		t.Fatalf("one fractional CPU count rejected the whole guest list: %v", err)
	}
	want := []int{4, 1, 2, 0}
	if len(rows) != len(want) {
		t.Fatalf("got %d guests, want %d", len(rows), len(want))
	}
	for i, cpus := range want {
		if rows[i].MaxCPU != cpus {
			t.Errorf("%s: MaxCPU = %d, want %d", rows[i].ID, rows[i].MaxCPU, cpus)
		}
	}
}

// The per-node list sends the same value, as text on older versions.
func TestContainerCPUCountIsNeverRoundedDownToNone(t *testing.T) {
	for raw, want := range map[string]FlexInt{`0.5`: 1, `"0.5"`: 1, `"1.5"`: 2, `2`: 2, `null`: 0} {
		var ct Container
		if err := json.Unmarshal([]byte(`{"vmid":"101","cpus":`+raw+`}`), &ct); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if ct.CPUs != want || ct.VMID != 101 {
			t.Errorf("cpus %s = %d (vmid %d), want %d", raw, ct.CPUs, ct.VMID, want)
		}
	}
}
