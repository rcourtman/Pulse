package dockeragent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

// Docker 29 lists a container that another one links to (`--link database:db`)
// under both names in alphabetical order.
func TestContainerListKeepsAContainersOwnName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			_, _ = w.Write([]byte(`[
				{"Id":"db","Names":["/app/db","/database"],"State":"running"},
				{"Id":"cache","Names":["/app_pulse_backup_20261225_120000/cache","/cache"],"State":"running"}]`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	docker, err := newMobyDockerClient(client.WithHost(strings.Replace(server.URL, "http://", "tcp://", 1)), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Close()

	list, err := docker.ContainerList(t.Context(), dockerContainerListOptions{All: true})
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for i, want := range []string{"database", "cache"} {
		if got := trimLeadingSlash(list[i].Names); got != want {
			t.Errorf("container name = %q, want %q", got, want)
		}
		if isBackupContainer(list[i].Names) {
			t.Errorf("%s would be hidden as the update backup of the container that links to it", want)
		}
	}
}
