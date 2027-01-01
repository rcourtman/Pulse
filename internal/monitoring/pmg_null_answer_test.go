package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
)

// An answer without a list is not an empty list: it must neither drop the
// backups of the gateway's members nor pass for a good poll.
func TestPMGAnswerWithoutAListIsAFailedRead(t *testing.T) {
	t.Parallel()
	var broken atomic.Value
	broken.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if path == broken.Load() {
			fmt.Fprint(w, `{"data":null}`)
			return
		}
		switch path {
		case "/version":
			fmt.Fprint(w, `{"data":{"version":"8.1"}}`)
		case "/config/cluster/status":
			fmt.Fprint(w, `{"data":[{"name":"mx1","type":"master"}]}`)
		case "/nodes/mx1/backup":
			fmt.Fprint(w, `{"data":[{"filename":"a.tgz","timestamp":1700000000,"size":5}]}`)
		case "/nodes/mx1/postfix/qshape":
			fmt.Fprint(w, `{"data":[{"domain":"TOTAL","total":3}]}`)
		case "/statistics/mail", "/quarantine/spamstatus", "/quarantine/virusstatus":
			fmt.Fprint(w, `{"data":{"count":1}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(server.Close)
	m := pmgScopeMonitor(allPMGScope())
	client, err := pmg.NewClient(pmg.ClientConfig{Host: server.URL, TokenName: "fixture@pmg!reader", TokenValue: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ broken, reported string }{
		{"", ""},
		{"/config/cluster/status", "pmg_cluster_status"},
		{"/nodes/mx1/backup", "pmg_backups"},
		{"/statistics/mailcount", "pmg_mail_count"},
		{"/config/domains", "pmg_relay_domains"},
		{"", ""},
	} {
		broken.Store(step.broken)
		m.pollPMGInstance(context.Background(), "gateway", client)
		if backups := m.state.GetPMGBackupsForInstance("gateway"); len(backups) != 1 {
			t.Errorf("without %q: backups = %+v, want the one of mx1", step.broken, backups)
		}
		status := m.pollStatusMap["pmg::gateway"]
		if step.reported == "" && status.LastErrorCategory == PollErrorCategoryPartial && status.LastErrorAt.After(status.LastSuccess) ||
			!strings.Contains(status.LastErrorMessage, step.reported) || status.ConsecutiveFailures != 0 {
			t.Errorf("without %q: poll = %+v, want a failed read of %q", step.broken, *status, step.reported)
		}
	}
}
