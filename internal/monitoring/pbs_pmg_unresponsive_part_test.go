package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
)

// A poll has twice the time of one request, as with the default settings.
const (
	unresponsivePollTime    = 3 * time.Second
	unresponsiveRequestTime = unresponsivePollTime / 2
)

// A datastore on storage that stopped responding (a dead NFS mount) accepts
// requests and never answers. The server and its other datastores still work.
func TestPBSUnresponsiveDatastoreDoesNotTakeTheServerOffline(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := strings.TrimPrefix(r.URL.Path, "/api2/json"); {
		case strings.HasPrefix(path, "/admin/datastore/dead/"):
			<-r.Context().Done()
		case path == "/version":
			fmt.Fprint(w, `{"data":{"version":"3.4.2"}}`)
		case path == "/admin/datastore":
			fmt.Fprint(w, `{"data":[{"store":"dead"},{"store":"good"}]}`)
		case path == "/admin/datastore/good/status":
			fmt.Fprint(w, `{"data":{"total":1000,"used":200,"avail":800}}`)
		case path == "/admin/datastore/good/gc":
			fmt.Fprint(w, `{"data":{"store":"good"}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	instance := config.PBSInstance{Name: "pbs", Host: server.URL, MonitorDatastores: true, MonitorGarbageJobs: true}
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture", Timeout: unresponsiveRequestTime})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), unresponsivePollTime)
	defer cancel()
	m.pollPBSInstance(ctx, "pbs", client)

	got := pbsInstanceByName(t, m.state.GetSnapshot(), "pbs")
	if got.Status != "online" || got.ConnectionHealth != "healthy" {
		t.Errorf("server = %s/%s, want online/healthy", got.Status, got.ConnectionHealth)
	}
	if len(got.Datastores) != 2 || got.Datastores[0].Status != "unavailable" || got.Datastores[1].Used != 200 {
		t.Errorf("datastores = %+v, want dead unavailable and good read", got.Datastores)
	}
	status := m.pollStatusMap["pbs::pbs"]
	if status.ConsecutiveFailures != 0 || !strings.Contains(status.LastErrorMessage, "pbs_datastore_status") {
		t.Errorf("poll = %+v, want a partial read naming the datastore status", *status)
	}
}

// Datastores on slow disks answer every read, each after a few seconds on the
// scale of a real poll. That is slow, not unresponsive: nothing may be given up.
func TestPBSSlowDatastoresAreAllRead(t *testing.T) {
	t.Parallel()
	const datastores = 12
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if strings.HasPrefix(path, "/admin/datastore/") {
			time.Sleep(unresponsivePollTime / 40)
		}
		switch {
		case path == "/version":
			fmt.Fprint(w, `{"data":{"version":"3.4.2"}}`)
		case path == "/admin/datastore":
			stores := make([]string, datastores)
			for i := range stores {
				stores[i] = fmt.Sprintf(`{"store":"store%d"}`, i)
			}
			fmt.Fprintf(w, `{"data":[%s]}`, strings.Join(stores, ","))
		case strings.HasSuffix(path, "/rrd"):
			fmt.Fprint(w, `{"data":[{"time":1,"dedup_factor":2}]}`)
		case strings.HasSuffix(path, "/status"):
			fmt.Fprint(w, `{"data":{"total":1000,"used":200,"avail":800}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{{Name: "pbs", Host: server.URL, MonitorDatastores: true}})
	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture", Timeout: unresponsiveRequestTime})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), unresponsivePollTime)
	defer cancel()
	m.pollPBSInstance(ctx, "pbs", client)

	got := pbsInstanceByName(t, m.state.GetSnapshot(), "pbs")
	if got.Status != "online" || len(got.Datastores) != datastores {
		t.Fatalf("server %s with %d datastores, want online with %d", got.Status, len(got.Datastores), datastores)
	}
	for i, ds := range got.Datastores {
		if ds.Name != fmt.Sprintf("store%d", i) || ds.Status != "available" || ds.Used != 200 || ds.DeduplicationFactor != 2 {
			t.Errorf("datastore %d = %+v, want it read", i, ds)
		}
	}
	if status := m.pollStatusMap["pbs::pbs"]; strings.Contains(status.LastErrorMessage, "datastore") || strings.Contains(status.LastErrorMessage, "namespace") {
		t.Errorf("poll reported %q, want no failed datastore read", status.LastErrorMessage)
	}
}

// A cluster member that does not respond holds up the reads the gateway passes
// on to it, not the gateway's own statistics.
func TestPMGUnresponsiveMemberLeavesTimeForGatewayReads(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := strings.TrimPrefix(r.URL.Path, "/api2/json"); {
		case strings.HasPrefix(path, "/nodes/dead/"):
			<-r.Context().Done()
		case path == "/version":
			fmt.Fprint(w, `{"data":{"version":"8.1"}}`)
		case path == "/config/cluster/status":
			fmt.Fprint(w, `{"data":[{"name":"dead","type":"node","conn_error":"timeout"},{"name":"good","type":"master"}]}`)
		case strings.HasSuffix(path, "/qshape"):
			fmt.Fprint(w, `{"data":[{"domain":"TOTAL","total":3}]}`)
		case path == "/statistics/mail":
			fmt.Fprint(w, `{"data":{"count":5}}`)
		case strings.HasPrefix(path, "/quarantine/"):
			fmt.Fprint(w, `{"data":{"count":1}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	m := pmgScopeMonitor(allPMGScope())
	client, err := pmg.NewClient(pmg.ClientConfig{Host: server.URL, TokenName: "fixture@pmg!reader", TokenValue: "fixture", Timeout: unresponsiveRequestTime})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), unresponsivePollTime)
	defer cancel()
	m.pollPMGInstance(ctx, "gateway", client)

	got := m.state.GetSnapshot().PMGInstances[0]
	if got.MailStats == nil || got.Quarantine == nil {
		t.Errorf("mail statistics %v and quarantine %v, want both read", got.MailStats, got.Quarantine)
	}
	if len(got.Nodes) != 2 || got.Nodes[0].QueueStatus != nil || got.Nodes[1].QueueStatus == nil {
		t.Errorf("nodes = %+v, want the queues of the member that answers only", got.Nodes)
	}
	if status := m.pollStatusMap["pmg::gateway"]; status.ConsecutiveFailures != 0 {
		t.Errorf("poll counted as a connection failure: %+v", *status)
	}
}
