package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// readNativeReplicationJobs serves replies shaped like PVE::API2::ReplicationConfig
// index and PVE::API2::Replication job_status, which returns one object.
func readNativeReplicationJobs(t *testing.T, config string, status func(http.ResponseWriter, *http.Request)) []ReplicationJob {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/cluster/replication" {
			fmt.Fprintf(w, `{"data":[%s]}`, config)
			return
		}
		status(w, r)
	}))
	defer server.Close()
	client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "test@pve!token", TokenValue: "secret", Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jobs, err := client.GetReplicationStatus(ctx)
	if err != nil {
		t.Fatalf("GetReplicationStatus: %v", err)
	}
	return jobs
}

func readNativeReplicationJob(t *testing.T, config, status string) ReplicationJob {
	t.Helper()
	jobs := readNativeReplicationJobs(t, config, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"data":%s}`, status)
	})
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs, want 1", len(jobs))
	}
	return jobs[0]
}

func TestReplicationNextSyncPlaceholderIsNotADate(t *testing.T) {
	const base = `"id":"100-0","type":"local","guest":100,"jobnum":0,"source":"pve1","target":"pve2","schedule":"*/15"`
	cases := []struct {
		name, extra, status string
		wantUnix            int64
		wantState           string
	}{
		{"never run", "", `"last_try":0,"last_sync":0,"fail_count":0,"next_sync":900`, 0, "pending"},
		{"schedule now", "", `"last_try":0,"last_sync":1735689600,"fail_count":0,"duration":4.2,"next_sync":900`, 0, "pending"},
		{"marked for removal", `,"remove_job":"full"`, `"last_try":1735689600,"last_sync":1735689600,"fail_count":0,"next_sync":1`, 0, ""},
		{"disabled before first run", `,"disable":1`, `"last_try":0,"last_sync":0,"fail_count":0,"next_sync":900`, 0, ""},
		{"overdue job keeps its date", "", `"last_try":1735689600,"last_sync":1735689600,"fail_count":0,"next_sync":1735690500`, 1735690500, ""},
		{"first run on a future date", "", `"last_try":0,"last_sync":0,"fail_count":0,"next_sync":4102444800`, 4102444800, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config := `{` + base + tc.extra + `}`
			job := readNativeReplicationJob(t, config, `{`+base+tc.extra+`,"vmtype":"qemu",`+tc.status+`}`)
			if job.NextSyncUnix != tc.wantUnix || (job.NextSyncTime != nil) != (tc.wantUnix != 0) {
				t.Errorf("next sync = %d (%v), want %d", job.NextSyncUnix, job.NextSyncTime, tc.wantUnix)
			}
			if job.State != tc.wantState {
				t.Errorf("State = %q, want %q", job.State, tc.wantState)
			}
		})
	}
}

func TestReplicationRunningJobReadsAsSyncing(t *testing.T) {
	const config = `{"id":"100-0","type":"local","guest":100,"jobnum":0,"source":"pve1","target":"pve2"}`
	const running = `{"id":"100-0","type":"local","guest":100,"jobnum":0,"source":"pve1","target":"pve2","vmtype":"qemu",` +
		`"last_try":1735690500,"last_sync":1735689600,"fail_count":0,"duration":4.2,"next_sync":1735691400,"pid":4711}`
	job := readNativeReplicationJob(t, config, running)
	if job.State != "syncing" || job.Status != "syncing" {
		t.Errorf("State = %q, Status = %q, want syncing", job.State, job.Status)
	}
	// The run in progress does not change how the last finished one ended.
	if job.LastSyncStatus != "ok" || job.NextSyncUnix != 1735691400 {
		t.Errorf("LastSyncStatus = %q, NextSyncUnix = %d", job.LastSyncStatus, job.NextSyncUnix)
	}
}

func TestReplicationUnsetScheduleReadsAsProxmoxDefault(t *testing.T) {
	const config = `{"id":"100-0","type":"local","guest":100,"jobnum":0,"source":"pve1","target":"pve2"}`
	job := readNativeReplicationJob(t, config, `{"id":"100-0","source":"pve1","last_try":1735689600,"last_sync":1735689600,"fail_count":0,"next_sync":1735690500}`)
	if job.Schedule != "*/15" {
		t.Errorf("Schedule = %q, want Proxmox's default */15", job.Schedule)
	}
}

// pveproxy answers for a powered-off node only after its own connection attempt
// fails. One such source node must not cost the other nodes' jobs their reading.
func TestReplicationUnreachableSourceKeepsOtherJobs(t *testing.T) {
	for name, wait := range map[string]time.Duration{
		"connection refused late": 3 * time.Second,
		"no answer":               30 * time.Second,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var config []string
			for id := 100; id < 104; id++ {
				config = append(config, fmt.Sprintf(`{"id":"%d-0","type":"local","guest":%d,"jobnum":0,"source":"pve1","target":"pve2"}`, id, id))
			}
			config = append(config, `{"id":"200-0","type":"local","guest":200,"jobnum":0,"source":"pve2","target":"pve3"}`)
			jobs := readNativeReplicationJobs(t, strings.Join(config, ","), func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api2/json/nodes/pve1/") {
					select {
					case <-r.Context().Done():
					case <-time.After(wait):
						w.WriteHeader(595)
					}
					return
				}
				fmt.Fprint(w, `{"data":{"id":"200-0","source":"pve2","last_try":1735689600,"last_sync":1735689600,"fail_count":0,"next_sync":1735690500}}`)
			})
			if len(jobs) != 5 {
				t.Fatalf("got %d jobs, want 5", len(jobs))
			}
			for _, job := range jobs[:4] {
				if job.LastSyncStatus != "" {
					t.Errorf("job %s on the unreachable node reads %q", job.ID, job.LastSyncStatus)
				}
			}
			if jobs[4].LastSyncStatus != "ok" {
				t.Errorf("job on the reachable node reads %q, want ok", jobs[4].LastSyncStatus)
			}
		})
	}
}
