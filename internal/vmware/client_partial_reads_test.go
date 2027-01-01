package vmware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// collectWithReplies polls the shared test vCenter with some paths answering
// differently. A reply starting with "{" or "[" is a 200 body; anything else is
// a refused read.
func collectWithReplies(t *testing.T, replies map[string]string) *InventorySnapshot {
	t.Helper()
	base := newVMwareTestServer(t, vmwareTestServerConfig{})
	t.Cleanup(base.Close)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply, ok := replies[r.URL.Path]
		switch {
		case !ok:
			base.Config.Handler.ServeHTTP(w, r)
		case reply == "":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(reply))
		}
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(ClientConfig{
		Host:               server.URL,
		Username:           "administrator@vsphere.local",
		Password:           "secret",
		InsecureSkipVerify: true,
		Timeout:            2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	snapshot, err := client.CollectInventory(context.Background())
	if err != nil {
		t.Fatalf("CollectInventory: %v", err)
	}
	return snapshot
}

func recordNamed(t *testing.T, snapshot *InventorySnapshot, kind unifiedresources.ResourceType) unifiedresources.Resource {
	t.Helper()
	for _, record := range FixtureRecords(*snapshot) {
		if record.Resource.Type == kind {
			return record.Resource
		}
	}
	t.Fatalf("no %s record", kind)
	return unifiedresources.Resource{}
}

// An alarm that was read must reach alerting even when a later optional read of
// the same object fails.
func TestCollectInventoryKeepsAlarmsWhenAnotherReadFails(t *testing.T) {
	const vi = "/sdk/vim25/9.0.0.0/"
	for name, path := range map[string]string{
		"events":     vi + "EventManager/EventManager/QueryEvents",
		"tasks":      vi + "VirtualMachine/vm-201/recentTask",
		"task info":  vi + "Task/task-21/info",
		"alarm name": vi + "Alarm/alarm-21/info",
		"status":     vi + "VirtualMachine/vm-201/overallStatus",
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := collectWithReplies(t, map[string]string{path: ""})
			alarms := snapshot.VMs[0].TriggeredAlarms
			if len(alarms) != 1 || alarms[0].OverallStatus != "red" || alarms[0].Name == "" {
				t.Fatalf("vm alarms = %+v, want the red alarm", alarms)
			}
			if incidents := recordNamed(t, snapshot, unifiedresources.ResourceTypeVM).Incidents; len(incidents) != 1 {
				t.Fatalf("vm incidents = %+v, want one", incidents)
			}
			if len(snapshot.EnrichmentIssues) == 0 {
				t.Fatal("the failed read is not reported")
			}
		})
	}
}

// When a host is lost, vCenter marks its VMs disconnected but keeps their last
// power state.
func TestCollectInventoryDoesNotShowUnmanagedVMAsRunning(t *testing.T) {
	const runtime = "/sdk/vim25/9.0.0.0/VirtualMachine/vm-201/runtime"
	for state, want := range map[string]unifiedresources.ResourceStatus{
		"connected":    unifiedresources.StatusOnline,
		"disconnected": unifiedresources.StatusWarning,
		"orphaned":     unifiedresources.StatusWarning,
		"inaccessible": unifiedresources.StatusWarning,
		"invalid":      unifiedresources.StatusWarning,
	} {
		t.Run(state, func(t *testing.T) {
			snapshot := collectWithReplies(t, map[string]string{
				runtime: `{"_typeName":"VirtualMachineRuntimeInfo","host":{"_typeName":"ManagedObjectReference","type":"HostSystem","value":"host-101"},"connectionState":"` + state + `","powerState":"poweredOn"}`,
				"/sdk/vim25/9.0.0.0/VirtualMachine/vm-201/triggeredAlarmState": `[]`,
			})
			vm := recordNamed(t, snapshot, unifiedresources.ResourceTypeVM)
			if vm.Status != want {
				t.Fatalf("status = %q, want %q", vm.Status, want)
			}
			if vm.VMware.ConnectionState != state {
				t.Fatalf("connection state = %q, want %q", vm.VMware.ConnectionState, state)
			}
		})
	}
}

// The API leaves free_space out, or null, when it does not know it.
func TestCollectInventoryDatastoreUnknownFreeSpaceIsNotFull(t *testing.T) {
	const list = "/api/vcenter/datastore"
	for name, reply := range map[string]string{
		"absent": `[{"datastore":"datastore-11","name":"nvme-primary","type":"VMFS","capacity":100}]`,
		"null":   `[{"datastore":"datastore-11","name":"nvme-primary","type":"VMFS","capacity":100,"free_space":null}]`,
	} {
		t.Run(name, func(t *testing.T) {
			datastore := recordNamed(t, collectWithReplies(t, map[string]string{list: reply}), unifiedresources.ResourceTypeStorage)
			if datastore.Metrics != nil && datastore.Metrics.Disk != nil {
				t.Fatalf("usage = %+v, want none", *datastore.Metrics.Disk)
			}
		})
	}

	full := `[{"datastore":"datastore-11","name":"nvme-primary","type":"VMFS","capacity":100,"free_space":0}]`
	datastore := recordNamed(t, collectWithReplies(t, map[string]string{list: full}), unifiedresources.ResourceTypeStorage)
	if datastore.Metrics == nil || datastore.Metrics.Disk == nil || datastore.Metrics.Disk.Percent != 100 {
		t.Fatalf("a full datastore should read 100%%, got %+v", datastore.Metrics)
	}
}
