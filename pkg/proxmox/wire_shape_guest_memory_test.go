package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// wireShapeClient answers one API path with the given data value.
func wireShapeClient(t *testing.T, path, data string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json"+path {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"data":%s}`, data)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "u@pam!t", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// PVE::CGroup::get_memory_stat subtracts two cgroup files that are read one
// after the other, and nothing on the way to the API clamps the result.
func TestGuestMemoryJustBelowZeroKeepsInventory(t *testing.T) {
	ctx := context.Background()

	containers, err := wireShapeClient(t, "/nodes/pve/lxc", `[
		{"vmid":101,"status":"running","name":"idle","type":"lxc","cpus":1,"mem":-4096,"swap":-8192,"maxmem":536870912,"maxswap":0},
		{"vmid":102,"status":"running","name":"busy","type":"lxc","cpus":"2","mem":104857600,"swap":4096,"maxmem":536870912,"maxswap":536870912}]`).GetContainers(ctx, "pve")
	if err != nil || len(containers) != 2 {
		t.Fatalf("containers = %+v, err = %v", containers, err)
	}
	if containers[0].Mem != 0 || containers[0].Swap != 0 || containers[0].MaxMem != 536870912 {
		t.Errorf("idle container = %+v", containers[0])
	}
	if containers[1].Mem != 104857600 || containers[1].Swap != 4096 || containers[1].CPUs != 2 {
		t.Errorf("busy container = %+v", containers[1])
	}

	resources, err := wireShapeClient(t, "/cluster/resources", `[
		{"id":"lxc/101","type":"lxc","vmid":101,"node":"pve","status":"running","name":"idle","template":0,"maxcpu":1,"mem":-4096,"maxmem":536870912},
		{"id":"qemu/100","type":"qemu","vmid":100,"node":"pve","status":"running","name":"vm","template":0,"maxcpu":2,"mem":1073741824,"maxmem":2147483648},
		{"id":"qemu/200","type":"qemu","vmid":200,"node":"gone","status":"unknown"}]`).GetClusterResources(ctx, "vm")
	if err != nil || len(resources) != 3 {
		t.Fatalf("resources = %+v, err = %v", resources, err)
	}
	if resources[0].Mem != 0 || resources[1].Mem != 1073741824 || resources[1].MaxCPU != 2 {
		t.Errorf("resources = %+v", resources)
	}

	vms, err := wireShapeClient(t, "/nodes/pve/qemu", `[
		{"vmid":100,"status":"running","name":"vm","cpus":2,"mem":-4096,"memhost":-4096,"maxmem":2147483648}]`).GetVMs(ctx, "pve")
	if err != nil || len(vms) != 1 || vms[0].Mem != 0 || vms[0].CPUs != 2 {
		t.Errorf("vms = %+v, err = %v", vms, err)
	}

	status, err := wireShapeClient(t, "/nodes/pve/qemu/100/status/current", `{"vmid":100,"status":"running","cpus":2,"mem":-4096,"maxmem":2147483648,"agent":1,"ha":{"managed":0}}`).GetVMStatus(ctx, "pve", 100)
	if err != nil || status.Mem != 0 || status.MaxMem != 2147483648 || !status.Agent.IsAvailable() {
		t.Errorf("status = %+v, err = %v", status, err)
	}
}

// PVE::LXC::vmstatus reads the host's uptime once, then each container's
// process start time, so a container restarted in between comes out negative.
func TestContainerRestartedDuringReadKeepsInventory(t *testing.T) {
	ctx := context.Background()

	containers, err := wireShapeClient(t, "/nodes/pve/lxc", `[
		{"vmid":101,"status":"running","name":"restarted","type":"lxc","cpus":1,"mem":4096,"maxmem":536870912,"uptime":-2},
		{"vmid":102,"status":"running","name":"other","type":"lxc","cpus":1,"mem":4096,"maxmem":536870912,"uptime":90}]`).GetContainers(ctx, "pve")
	if err != nil || len(containers) != 2 || containers[0].Uptime != 0 || containers[1].Uptime != 90 {
		t.Errorf("containers = %+v, err = %v", containers, err)
	}

	resources, err := wireShapeClient(t, "/cluster/resources", `[
		{"id":"lxc/101","type":"lxc","vmid":101,"node":"pve","status":"running","uptime":-2},
		{"id":"lxc/102","type":"lxc","vmid":102,"node":"pve","status":"running","uptime":90}]`).GetClusterResources(ctx, "vm")
	if err != nil || len(resources) != 2 || resources[0].Uptime != 0 || resources[1].Uptime != 90 {
		t.Errorf("resources = %+v, err = %v", resources, err)
	}
}
