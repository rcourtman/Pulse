package dockeragent

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

// Docker 29.10 lists a container that others link to under every link name as
// well, sorted: ["/app/db", "/zdb"] for "docker run --name app --link zdb:db".
func TestLinkedContainerKeepsItsOwnName(t *testing.T) {
	t.Parallel()
	agent := &Agent{
		runtime: RuntimeDocker,
		logger:  zerolog.Nop(),
		docker: &fakeDockerClient{
			containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
				return baseInspect(), nil, nil
			},
		},
	}
	agent.docker.(*fakeDockerClient).containerStatsOneShotFn = func(context.Context, string) (dockerStatsResponseReader, error) {
		return statsReader(t, containertypes.StatsResponse{}), nil
	}
	got, err := agent.collectContainer(context.Background(), containertypes.Summary{
		ID: "db0123456789abcdef", Names: []string{"/app/db", "/zdb"}, State: "exited", Status: "Exited (0) 1 hour ago",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "zdb" {
		t.Errorf("name = %q, want zdb", got.Name)
	}
	if isBackupContainer([]string{"/app_pulse_backup_20270101_190954/db", "/zdb"}) {
		t.Error("a container linked to by a backup was taken for a backup itself")
	}
	if !isBackupContainer([]string{"/app/db", "/zdb_pulse_backup_20270101_190954"}) {
		t.Error("a linked backup was not recognised")
	}
}

// On Docker 29.10 an update of "db" left "web" (--link db:db) linked to the
// stopped backup. The next start of "web" failed with "Cannot link to a non
// running container", also when its own update was rolled back.
func TestUpdateContainerRefusesContainerOthersLinkTo(t *testing.T) {
	t.Parallel()
	run := func(names ...string) (ContainerUpdateResult, bool) {
		pulled := false
		agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
			containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
				return []containertypes.Summary{{ID: "container1", Names: names}, {ID: "web", Names: []string{"/web"}}}, nil
			},
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				return baseInspect(), nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				pulled = true
				return nil, errors.New("pull reached")
			},
		}}
		return agent.updateContainerWithProgress(context.Background(), "container1", nil), pulled
	}
	result, pulled := run("/app", "/web/db")
	if pulled || result.ReasonCode != agentexec.ActionRefusalDockerNetworkShared || !strings.Contains(result.Error, "(web)") {
		t.Fatalf("result = %+v pulled=%t, want a refusal naming web", result, pulled)
	}
	// A backup's link disappears with the backup.
	if result, pulled := run("/app", "/web_pulse_backup_20270101_190954/db"); !pulled {
		t.Fatalf("a link from a backup blocked the update: %+v", result)
	}
}
