package dockeragent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog"
)

// A tag's index changes whenever any platform or build attestation in it does.
// Rebuilding an unchanged Dockerfile with buildx pushes a new index around the
// same amd64 manifest, which is not an update for an amd64 host.
func TestCollectRepublishedIndexWithSameImageIsNotAnUpdate(t *testing.T) {
	t.Parallel()
	sum := func(body string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) }
	manifest := func(config string) string {
		return `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"` + config + `"},"layers":[]}`
	}
	index := func(platform, attestation string) string {
		return `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[` +
			`{"digest":"` + platform + `","platform":{"architecture":"amd64","os":"linux"}},` +
			`{"digest":"` + attestation + `","annotations":{"vnd.docker.reference.type":"attestation-manifest"},"platform":{"architecture":"unknown","os":"unknown"}}]}`
	}
	runningConfig, newConfig := sum("running config"), sum("new config")
	running, rebuilt := manifest(runningConfig), manifest(newConfig)
	runningIndex := index(sum(running), sum("attestation 1"))

	for _, tc := range []struct {
		name       string
		tag        string
		wantUpdate bool
	}{
		{"attestation changed", index(sum(running), sum("attestation 2")), false},
		{"image changed", index(sum(rebuilt), sum("attestation 2")), true},
	} {
		for _, containerd := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, containerd %v", tc.name, containerd), func(t *testing.T) {
				checker, host := newTestRegistry(t, func(w http.ResponseWriter, r *http.Request) {
					bodies := map[string]string{"app:1": tc.tag, sum(running): running, sum(rebuilt): rebuilt}
					_, ref, _ := strings.Cut(r.URL.Path, "/v2/app/manifests/")
					if ref == "1" {
						ref = "app:1"
					}
					body, ok := bodies[ref]
					if !ok {
						http.NotFound(w, r)
						return
					}
					mediaType := "application/vnd.oci.image.manifest.v1+json"
					if ref == "app:1" {
						mediaType = "application/vnd.oci.image.index.v1+json"
					}
					w.Header().Set("Content-Type", mediaType)
					w.Header().Set("Docker-Content-Digest", sum(body))
					if r.Method == http.MethodGet {
						_, _ = w.Write([]byte(body))
					}
				})
				// The containerd image store identifies an image by its index
				// and reports the platform manifest on the container. The
				// older store identifies it by its config.
				inspect := baseInspect()
				inspect.Config.Image = host + "/app:1"
				local := image.InspectResponse{ID: runningConfig, RepoDigests: []string{host + "/app@" + sum(runningIndex)}, Architecture: "amd64", Os: "linux"}
				if containerd {
					local.ID = sum(runningIndex)
					local.Descriptor = &ocispec.Descriptor{Digest: digest.Digest(sum(runningIndex))}
					inspect.ImageManifestDescriptor = &ocispec.Descriptor{Digest: digest.Digest(sum(running))}
				}
				agent := &Agent{logger: zerolog.Nop(), runtime: RuntimeDocker, prevContainerCPU: make(map[string]cpuSample), registryChecker: checker, docker: &fakeDockerClient{
					containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
						return inspect, nil, nil
					},
					containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
						return statsReader(t, containertypes.StatsResponse{}), nil
					},
					imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
						return local, nil, nil
					},
				}}
				for range 2 { // The second result comes from the cache.
					got, err := agent.collectContainer(t.Context(), containertypes.Summary{ID: strings.Repeat("a", 64), Names: []string{"/app"}, Image: inspect.Config.Image, ImageID: local.ID, State: "running"})
					if err != nil {
						t.Fatal(err)
					}
					status := got.UpdateStatus
					if status == nil || status.Error != "" || status.UpdateAvailable != tc.wantUpdate ||
						status.CurrentDigest != sum(runningIndex) || status.LatestDigest != sum(tc.tag) {
						t.Fatalf("got %+v, want update %v", status, tc.wantUpdate)
					}
				}
			})
		}
	}
}
