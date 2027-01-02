package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

var (
	removableImageID = "sha256:" + strings.Repeat("a", 64)
	otherImageID     = "sha256:" + strings.Repeat("b", 64)
)

func imageRemoveRequest(t *testing.T, imageID, tag string) agentexec.DockerImageRemovePayload {
	t.Helper()
	req := agentexec.DockerImageRemovePayload{RequestID: "request-1", ActionID: "action-1", Runtime: "docker", ImageID: imageID, ExpectedTag: tag}
	if err := agentexec.BindDockerImageRemovePayload(&req); err != nil {
		t.Fatal(err)
	}
	return req
}

// imageDaemon is an HTTP stand-in for the parts of the Docker API that image
// removal uses, so the test covers the real client and its query string.
type imageDaemon struct {
	image         image.InspectResponse
	imageErr      int
	containers    []containertypes.Summary
	containersErr int
	deleteStatus  int
	deleteMessage string
	keepImage     bool
	deletes       []string
	listAll       bool
}

func (d *imageDaemon) agent(t *testing.T) *Agent {
	t.Helper()
	fail := func(w http.ResponseWriter, status int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	gone := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/containers/json"):
			d.listAll = r.URL.Query().Get("all") == "1" && r.URL.Query().Get("filters") == ""
			if d.containersErr != 0 {
				fail(w, d.containersErr, "broken")
				return
			}
			_ = json.NewEncoder(w).Encode(d.containers)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/images/"):
			if gone {
				fail(w, http.StatusNotFound, "No such image")
				return
			}
			if d.imageErr != 0 {
				fail(w, d.imageErr, "broken")
				return
			}
			_ = json.NewEncoder(w).Encode(d.image)
		case r.Method == http.MethodDelete:
			d.deletes = append(d.deletes, r.URL.Path[strings.Index(r.URL.Path, "/images/"):]+"?"+r.URL.RawQuery)
			gone = !d.keepImage && d.deleteStatus != http.StatusConflict
			if d.deleteStatus != 0 {
				fail(w, d.deleteStatus, d.deleteMessage)
				return
			}
			_ = json.NewEncoder(w).Encode([]image.DeleteResponse{{Deleted: removableImageID}})
		default:
			fail(w, http.StatusTeapot, "unexpected "+r.Method+" "+r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	docker, err := newMobyDockerClient(client.WithHost("tcp://"+server.Listener.Addr().String()), client.WithAPIVersion("1.44"))
	if err != nil {
		t.Fatal(err)
	}
	return &Agent{docker: docker, runtime: RuntimeDocker, logger: zerolog.Nop()}
}

func TestTypedImageRemoveDeletesOnlyTheReviewedUnusedImage(t *testing.T) {
	t.Parallel()
	tagged := image.InspectResponse{ID: removableImageID, RepoTags: []string{"ghcr.io:5000/app:1"}, RepoDigests: []string{"ghcr.io:5000/app@" + otherImageID}}
	container := func(imageID, state string, names ...string) containertypes.Summary {
		return containertypes.Summary{ID: "c", ImageID: imageID, State: containertypes.ContainerState(state), Names: names}
	}
	tests := []struct {
		name   string
		daemon imageDaemon
		tag    string
		refuse string
	}{
		{name: "unused tagged image", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(otherImageID, "running", "/web")}}, tag: "ghcr.io:5000/app:1"},
		{name: "unused untagged image", daemon: imageDaemon{image: image.InspectResponse{ID: removableImageID, RepoDigests: []string{"app@" + otherImageID}}}},
		{name: "image whose tag moved away", daemon: imageDaemon{image: image.InspectResponse{ID: removableImageID}}, tag: "app:1", refuse: agentexec.ActionRefusalTargetStateChanged},
		{name: "image that got a tag", daemon: imageDaemon{image: tagged}, refuse: agentexec.ActionRefusalTargetStateChanged},
		{name: "another image under the same ID request", daemon: imageDaemon{image: image.InspectResponse{ID: otherImageID}}, refuse: agentexec.ActionRefusalTargetStateChanged},
		{name: "image that is gone", daemon: imageDaemon{imageErr: http.StatusNotFound}, refuse: agentexec.ActionRefusalTargetStateChanged},
		{name: "image that cannot be read", daemon: imageDaemon{imageErr: http.StatusInternalServerError}, refuse: agentexec.ActionRefusalTargetInspectionUnavailable},
		{name: "two tags", daemon: imageDaemon{image: image.InspectResponse{ID: removableImageID, RepoTags: []string{"app:1", "app:2"}}}, tag: "app:1", refuse: agentexec.ActionRefusalDockerImageSeveralNames},
		{name: "two repositories", daemon: imageDaemon{image: image.InspectResponse{ID: removableImageID, RepoTags: []string{"app:1"}, RepoDigests: []string{"mirror/app@" + otherImageID}}}, tag: "app:1", refuse: agentexec.ActionRefusalDockerImageSeveralNames},
		{name: "running container", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(removableImageID, "running", "/web")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalDockerImageInUse},
		{name: "stopped container", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(removableImageID, "exited", "/web")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalDockerImageInUse},
		{name: "created container", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(removableImageID, "created", "/web")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalDockerImageInUse},
		{name: "rollback copy of a recent update", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(removableImageID, "exited", "/web"+backupContainerMarker+"20270101_120000")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalDockerImageKeptForRollback},
		{name: "rollback copy and another container", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container(removableImageID, "exited", "/web"+backupContainerMarker+"20270101_120000"), container(removableImageID, "dead", "/old")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalDockerImageInUse},
		{name: "container without an image ID", daemon: imageDaemon{image: tagged, containers: []containertypes.Summary{container("", "running", "/web")}}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalTargetInspectionUnavailable},
		{name: "containers that cannot be listed", daemon: imageDaemon{image: tagged, containersErr: http.StatusInternalServerError}, tag: "ghcr.io:5000/app:1", refuse: agentexec.ActionRefusalTargetInspectionUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			agent := test.daemon.agent(t)
			req := imageRemoveRequest(t, removableImageID, test.tag)
			preflightErr := agent.TypedImageRemovePreflight(context.Background(), req)
			if len(test.daemon.deletes) != 0 {
				t.Fatal("the check deleted something")
			}
			outcome, err := agent.TypedImageRemove(context.Background(), req)
			if test.refuse == "" {
				want := "/images/" + removableImageID + "?noprune=1"
				if preflightErr != nil || err != nil || !outcome.Removed || !test.daemon.listAll || len(test.daemon.deletes) != 1 || test.daemon.deletes[0] != want {
					t.Fatalf("preflight=%v outcome=%+v err=%v listAll=%v deletes=%v, want one %q", preflightErr, outcome, err, test.daemon.listAll, test.daemon.deletes, want)
				}
				return
			}
			for _, got := range []error{preflightErr, err} {
				if got == nil || agentexec.ActionPreflightReasonCode(got, "") != test.refuse {
					t.Fatalf("refusal = %v, want %s", got, test.refuse)
				}
			}
			if len(test.daemon.deletes) != 0 {
				t.Fatalf("a refused image was deleted: %v", test.daemon.deletes)
			}
		})
	}
}

func TestTypedImageRemoveReportsWhatTheDaemonDid(t *testing.T) {
	t.Parallel()
	conflict := "conflict: unable to delete aaaaaaaaaaaa (must be forced) - image "
	tests := []struct {
		name    string
		daemon  imageDaemon
		refuse  string
		removed bool
	}{
		{name: "came into use", daemon: imageDaemon{deleteStatus: http.StatusConflict, deleteMessage: conflict + "is being used by stopped container 123"}, refuse: agentexec.ActionRefusalDockerImageInUse},
		{name: "another repository", daemon: imageDaemon{deleteStatus: http.StatusConflict, deleteMessage: conflict + "is referenced in multiple repositories"}, refuse: agentexec.ActionRefusalDockerImageSeveralNames},
		{name: "child image", daemon: imageDaemon{deleteStatus: http.StatusConflict, deleteMessage: conflict + "has dependent child images"}, refuse: agentexec.ActionRefusalDockerImageHasChildren},
		{name: "answer lost after the deletion", daemon: imageDaemon{deleteStatus: http.StatusBadGateway}, removed: true},
		{name: "failed", daemon: imageDaemon{deleteStatus: http.StatusInternalServerError, keepImage: true}},
		{name: "still listed after success", daemon: imageDaemon{keepImage: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test.daemon.image = image.InspectResponse{ID: removableImageID, RepoTags: []string{"app:1"}}
			outcome, err := test.daemon.agent(t).TypedImageRemove(context.Background(), imageRemoveRequest(t, removableImageID, "app:1"))
			if len(test.daemon.deletes) != 1 {
				t.Fatalf("deletes = %v, want exactly one", test.daemon.deletes)
			}
			if test.refuse != "" {
				if err == nil || agentexec.ActionPreflightReasonCode(err, "") != test.refuse {
					t.Fatalf("refusal = %v, want %s", err, test.refuse)
				}
				return
			}
			if err != nil || !outcome.ReadbackRan || outcome.Removed != test.removed || (outcome.Error == "") != test.removed {
				t.Fatalf("outcome = %+v err = %v, want removed=%v", outcome, err, test.removed)
			}
		})
	}
}

func TestTypedImageRemoveNeedsADirectDockerConnection(t *testing.T) {
	t.Parallel()
	req := imageRemoveRequest(t, removableImageID, "app:1")
	daemon := &imageDaemon{image: image.InspectResponse{ID: removableImageID, RepoTags: []string{"app:1"}}}
	podman, monitoringOnly := daemon.agent(t), daemon.agent(t)
	podman.runtime = RuntimePodman
	monitoringOnly.cfg.HelperInventory = &helperInventoryStub{}
	for name, agent := range map[string]*Agent{"podman": podman, "monitoring only": monitoringOnly, "not connected": {runtime: RuntimeDocker}} {
		if _, err := agent.TypedImageRemove(context.Background(), req); agentexec.ActionPreflightReasonCode(err, "") != agentexec.ActionRefusalCapabilityUnavailable {
			t.Errorf("%s: refusal = %v", name, err)
		}
	}
	if len(daemon.deletes) != 0 {
		t.Fatalf("deleted: %v", daemon.deletes)
	}
}

// An update pulls its new image before a container uses it, so the image looks
// unused for that time.
func TestImageRemovalWaitsForARunningUpdate(t *testing.T) {
	t.Parallel()
	daemon := &imageDaemon{image: image.InspectResponse{ID: removableImageID, RepoTags: []string{"app:1"}}}
	remover := daemon.agent(t)
	req := imageRemoveRequest(t, removableImageID, "app:1")
	var duringUpdate error
	agent := &Agent{runtime: RuntimeDocker, logger: zerolog.Nop()}
	agent.docker = &fakeDockerClient{containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
		_, duringUpdate = agent.TypedImageRemove(context.Background(), req)
		return containertypes.InspectResponse{}, errors.New("stop the update here")
	}}
	agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if agentexec.ActionPreflightReasonCode(duringUpdate, "") != agentexec.ActionRefusalDockerUpdateRunning {
		t.Fatalf("removal during an update = %v", duringUpdate)
	}
	agent.docker = remover.docker
	if outcome, err := agent.TypedImageRemove(context.Background(), req); err != nil || !outcome.Removed {
		t.Fatalf("removal after the update: outcome=%+v err=%v", outcome, err)
	}
}

// Runs the same checks against a real engine. It makes and removes only its own
// empty images and containers that never start.
func TestIntegrationTypedImageRemove(t *testing.T) {
	if os.Getenv("PULSE_RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set PULSE_RUN_DOCKER_INTEGRATION=1 on a disposable Docker engine")
	}
	socket := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")
	if _, err := net.Dial("unix", socket); err != nil {
		t.Fatalf("set DOCKER_HOST to the disposable engine's socket: %v", err)
	}
	api, err := newMobyDockerClient(client.WithHost("unix://"+socket), client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	agent := &Agent{docker: api, runtime: RuntimeDocker, logger: zerolog.Nop()}
	ctx := context.Background()
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	suffix := updateIntegrationSuffix(t)
	makeImage := func(name string) (tag, id string) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+suffix), 0o600); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "image.tar")
		if out, err := exec.Command("tar", "-C", dir, "-cf", archive, ".").CombinedOutput(); err != nil {
			t.Fatalf("tar: %v %s", err, out)
		}
		tag = "pulse-it-" + suffix + "/" + name + ":1"
		docker("import", archive, tag)
		t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", tag).Run() })
		return tag, docker("image", "inspect", "--format", "{{.Id}}", tag)
	}
	reason := func(tag, id string) string {
		t.Helper()
		outcome, err := agent.TypedImageRemove(ctx, imageRemoveRequest(t, id, tag))
		if err != nil {
			docker("image", "inspect", id)
			return agentexec.ActionPreflightReasonCode(err, "")
		}
		if !outcome.Removed {
			t.Fatalf("outcome = %+v", outcome)
		}
		return ""
	}

	tag, id := makeImage("stopped")
	container := docker("create", tag, "/none")
	if got := reason(tag, id); got != agentexec.ActionRefusalDockerImageInUse {
		t.Errorf("image of a created container: %q", got)
	}
	docker("rename", container, "pulse-it-"+suffix+backupContainerMarker+"20270101_120000")
	if got := reason(tag, id); got != agentexec.ActionRefusalDockerImageKeptForRollback {
		t.Errorf("image of a rollback copy: %q", got)
	}
	docker("rm", container)
	docker("tag", tag, "pulse-it-"+suffix+"/other:1")
	if got := reason(tag, id); got != agentexec.ActionRefusalDockerImageSeveralNames {
		t.Errorf("image with two names: %q", got)
	}
	docker("image", "rm", "pulse-it-"+suffix+"/other:1")

	// The tag now points at another image. Neither may go.
	replacementTag, replacementID := makeImage("replacement")
	docker("tag", replacementTag, tag)
	docker("image", "rm", replacementTag)
	if exec.Command("docker", "image", "inspect", id).Run() == nil {
		if got := reason(tag, id); got != agentexec.ActionRefusalTargetStateChanged {
			t.Errorf("image that lost its tag: %q", got)
		}
		if got := reason("", id); got != "" {
			t.Errorf("unused untagged image: %q", got)
		}
	}
	if got := reason(tag, replacementID); got != "" {
		t.Errorf("unused tagged image: %q", got)
	}
}
