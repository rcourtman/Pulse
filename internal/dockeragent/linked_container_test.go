package dockeragent

import (
	"context"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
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
