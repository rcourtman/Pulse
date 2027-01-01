package vmware

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// collectInventoryWithOverrides reads the standard test vCenter with some
// endpoints answered by the overrides instead.
func collectInventoryWithOverrides(t *testing.T, overrides map[string]http.HandlerFunc) *InventorySnapshot {
	t.Helper()
	server := newVMwareTestServer(t, vmwareTestServerConfig{})
	t.Cleanup(server.Close)
	standard := server.Config.Handler
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for suffix, handler := range overrides {
			if strings.HasSuffix(r.URL.Path, suffix) {
				handler(w, r)
				return
			}
		}
		standard.ServeHTTP(w, r)
	})
	client, err := NewClient(ClientConfig{
		Host:               server.URL,
		Username:           "admin",
		Password:           "secret",
		InsecureSkipVerify: true,
		Timeout:            5 * time.Second,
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

func forbidden(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "forbidden", http.StatusForbidden)
}

func TestClientKeepsAlarmsWhenALaterSignalReadFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		path      string
		alarmName string
	}{
		{"events", "/QueryEvents", "VM replication fault"},
		{"recent tasks", "/recentTask", "VM replication fault"},
		{"task info", "/Task/task-21/info", "VM replication fault"},
		{"alarm name", "/Alarm/alarm-21/info", "alarm-21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := collectInventoryWithOverrides(t, map[string]http.HandlerFunc{tc.path: forbidden})
			vm := snapshot.VMs[0]
			if vm.OverallStatus != "green" || len(vm.TriggeredAlarms) != 1 ||
				vm.TriggeredAlarms[0].OverallStatus != "red" || vm.TriggeredAlarms[0].Name != tc.alarmName {
				t.Fatalf("status = %q, alarms = %+v, want green and one red %q", vm.OverallStatus, vm.TriggeredAlarms, tc.alarmName)
			}
			reported := false
			for _, issue := range snapshot.EnrichmentIssues {
				reported = reported || (issue.EntityID == "vm-201" && issue.Category == "permission")
			}
			if !reported {
				t.Fatalf("the failed read was not reported: %+v", snapshot.EnrichmentIssues)
			}
		})
	}
}

func TestClientReadsPlainStringTaskNames(t *testing.T) {
	snapshot := collectInventoryWithOverrides(t, map[string]http.HandlerFunc{
		"/Task/task-21/info": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"PowerOnVM_Task","descriptionId":"VirtualMachine.powerOn","state":"error","error":{"localizedMessage":"No host is compatible"}}`))
		},
	})
	vm := snapshot.VMs[0]
	if len(vm.RecentTasks) != 1 || vm.RecentTasks[0].Name != "PowerOnVM_Task" || vm.RecentTasks[0].ErrorMessage != "No host is compatible" {
		t.Fatalf("recent tasks = %+v, issues = %+v", vm.RecentTasks, snapshot.EnrichmentIssues)
	}
	if len(vm.RecentEvents) != 1 {
		t.Fatalf("events = %+v, issues = %+v", vm.RecentEvents, snapshot.EnrichmentIssues)
	}
}
