package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/stretchr/testify/require"
)

type heldDockerAckLog struct {
	commandID string
	entered   chan []byte
	release   chan struct{}
}

func (w *heldDockerAckLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("Docker host acknowledged command")) && bytes.Contains(p, []byte(w.commandID)) {
		select {
		case w.entered <- bytes.Clone(p):
		default:
		}
		<-w.release
	}
	return len(p), nil
}

func TestDockerAckLogDoesNotBlockPeerReports(t *testing.T) {
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "absent-legacy.key"))
	handler, monitor := newDockerAgentHandlers(t, nil)
	hostID := seedDockerHost(t, monitor)
	peer := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{ID: "peer-agent", Version: "1.0.0", IntervalSeconds: 30},
		Host: agentsdocker.HostInfo{
			Hostname: "peer-host", MachineID: "peer-machine", UptimeSeconds: 60,
		},
		Timestamp: time.Now().UTC().Add(-time.Second),
	}
	first, err := monitor.ApplyDockerReport(peer, nil)
	require.NoError(t, err)
	require.NotEqual(t, hostID, first.ID)

	cmd, err := monitor.QueueDockerHostStop(hostID)
	require.NoError(t, err)
	_, dispatched := monitor.FetchDockerCommandForHost(hostID)
	require.NotNil(t, dispatched)
	require.Equal(t, cmd.ID, dispatched.ID)
	body, err := json.Marshal(map[string]string{"agentId": hostID, "status": "completed", "message": "Stopped"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/agents/docker/commands/"+cmd.ID+"/ack", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	sink := &heldDockerAckLog{cmd.ID, make(chan []byte, 1), make(chan struct{})}
	setTestLogTarget(t, sink)

	ackDone := make(chan struct{})
	var peerDone chan struct{}
	go func() {
		defer close(ackDone)
		handler.HandleCommandAck(rec, req)
	}()
	release := func() {
		close(sink.release)
		<-ackDone
		if peerDone != nil {
			<-peerDone
		}
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	var raw []byte
	select {
	case raw = <-sink.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("did not reach the Docker acknowledgement diagnostic")
	}

	var applied models.DockerHost
	var applyErr error
	peer.Timestamp = peer.Timestamp.Add(time.Second)
	peer.Host.UptimeSeconds = 61
	peerDone = make(chan struct{})
	go func() {
		defer close(peerDone)
		applied, applyErr = monitor.ApplyDockerReport(peer, nil)
	}()
	select {
	case <-peerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("independent Docker report did not complete while the acknowledgement diagnostic was held")
	}
	require.NoError(t, applyErr)
	require.Equal(t, first.ID, applied.ID)
	stored, ok := monitor.GetDockerHost(first.ID)
	require.True(t, ok)
	require.True(t, stored.LastSeen.After(first.LastSeen))
	require.EqualValues(t, 61, stored.UptimeSeconds)

	_, found := monitor.GetDockerHost(hostID)
	require.False(t, found, "successful stop must have finished host removal before logging")
	var record map[string]any
	require.NoError(t, json.Unmarshal(raw, &record))
	require.Equal(t, hostID, record["dockerHostID"])
	require.Equal(t, cmd.ID, record["commandID"])
	require.Equal(t, monitoring.DockerCommandStatusCompleted, record["status"])

	release()
	release = nil
	require.Equal(t, http.StatusOK, rec.Code)
	var response struct {
		Success bool
		AgentID string
		Command models.DockerHostCommandStatus
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Equal(t, hostID, response.AgentID)
	require.Equal(t, cmd.ID, response.Command.ID)
	require.Equal(t, monitoring.DockerCommandStatusCompleted, response.Command.Status)
	require.Equal(t, "Stopped", strings.TrimSpace(response.Command.Message))
}
