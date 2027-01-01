package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

type storageErrorStubClient struct {
	PVEClientInterface
	storageErr error
}

func (s *storageErrorStubClient) GetAllStorage(context.Context) ([]proxmox.Storage, error) {
	return nil, nil
}

func (s *storageErrorStubClient) GetStorage(context.Context, string) ([]proxmox.Storage, error) {
	return nil, s.storageErr
}

func TestIsStorageQueryTimeoutError(t *testing.T) {
	t.Parallel()
	if isStorageQueryTimeoutError(nil) {
		t.Fatal("nil error should not be a timeout")
	}
	if !isStorageQueryTimeoutError(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded should be classified as timeout")
	}
	if !isStorageQueryTimeoutError(errors.New("Get https://pve:8006/api2/json/nodes/pve1/storage: net/http: timeout awaiting response headers")) {
		t.Fatal("response header timeout should be classified as timeout")
	}
	if isStorageQueryTimeoutError(errors.New("API error 403: permission check failed")) {
		t.Fatal("403 permission error should not be classified as timeout")
	}
}

func TestPollStorageWithNodes_TimeoutDoesNotBlameDatastoreAuditPermissions(t *testing.T) {
	var logBuf syncTestLogBuffer
	restoreLogs := setPackageTestLogOutput(t, &logBuf, zerolog.InfoLevel)
	defer restoreLogs()

	m := &Monitor{
		config: &config.Config{
			PVEInstances: []config.PVEInstance{{Name: "pve1", DisableCeph: true}},
		},
		state: models.NewState(),
	}
	nodes := []proxmox.Node{{Node: "pve1", Status: "online"}}
	client := &storageErrorStubClient{
		storageErr: errors.New("Get https://pve:8006/api2/json/nodes/pve1/storage: net/http: timeout awaiting response headers"),
	}

	m.pollStorageWithNodes(context.Background(), "pve1", client, nodes)

	logs := logBuf.String()
	if !strings.Contains(logs, "All nodes timed out retrieving storage") {
		t.Fatalf("expected timeout summary log, got: %s", logs)
	}
	if strings.Contains(logs, "Datastore.Audit") {
		t.Fatalf("timeout-only storage failure must not log Datastore.Audit permission warning, got: %s", logs)
	}
}

func TestPollStorageWithNodes_PermissionFailureStillLogsDatastoreAuditHint(t *testing.T) {
	var logBuf syncTestLogBuffer
	restoreLogs := setPackageTestLogOutput(t, &logBuf, zerolog.InfoLevel)
	defer restoreLogs()

	m := &Monitor{
		config: &config.Config{
			PVEInstances: []config.PVEInstance{{Name: "pve1", DisableCeph: true}},
		},
		state: models.NewState(),
	}
	nodes := []proxmox.Node{{Node: "pve1", Status: "online"}}
	client := &storageErrorStubClient{
		storageErr: errors.New("API error 403: permission check failed"),
	}

	m.pollStorageWithNodes(context.Background(), "pve1", client, nodes)

	logs := logBuf.String()
	if !strings.Contains(logs, "Datastore.Audit") {
		t.Fatalf("expected Datastore.Audit permission warning for 403 failure, got: %s", logs)
	}
}

// A cluster member gives up after 30 seconds on a node whose storage list
// hangs and answers 596. That is the same timeout as one Pulse meets itself, so
// the stores that still answer one by one must be refreshed.
func TestStorageListForwardingTimeoutRefreshesIndividualStores(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/storage":
			_, _ = w.Write([]byte(`{"data":[{"storage":"local","type":"dir","content":"iso"},{"storage":"nas","type":"nfs","content":"backup"}]}`))
		case "/api2/json/nodes/pve1/storage/local/status":
			_, _ = w.Write([]byte(`{"data":{"total":1000,"used":250,"avail":750,"active":1,"enabled":1,"type":"dir","content":"iso"}}`))
		default:
			w.WriteHeader(596)
		}
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestPVEMonitor("lab")
	t.Cleanup(m.alertManager.Stop)
	t.Cleanup(m.notificationMgr.Stop)
	m.pollStorageWithNodes(t.Context(), "lab", client, []proxmox.Node{{Node: "pve1", Status: "online"}})
	for _, storage := range m.state.GetSnapshot().Storage {
		if storage.Name == "local" && storage.Used == 250 {
			return
		}
	}
	t.Fatalf("storage = %+v, want the local store's current reading", m.state.GetSnapshot().Storage)
}
