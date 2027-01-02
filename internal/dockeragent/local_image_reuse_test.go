package dockeragent

import (
	"context"
	"testing"
	"time"

	"github.com/moby/moby/api/types/image"
	"github.com/rs/zerolog"
)

// Every container asks for its image's digests on every report. The daemon must
// be asked once per image, and again as soon as anything about it can differ.
func TestLocalImageDigestsAreReusedUntilTheImageCanDiffer(t *testing.T) {
	t.Parallel()
	const name, oldID, newID = "registry.invalid/app:1", "sha256:old-image", "sha256:new-image"
	tags := map[string][]string{oldID: {name}}
	digests := map[string]string{oldID: "sha256:old", newID: "sha256:new"}
	inspects := 0
	checker := NewRegistryChecker(zerolog.Nop())
	agent := &Agent{logger: zerolog.Nop(), registryChecker: checker, docker: &fakeDockerClient{
		imageListFn: func(context.Context, dockerImageListOptions) ([]image.Summary, error) {
			var list []image.Summary
			for id, names := range tags {
				list = append(list, image.Summary{ID: id, RepoTags: names, RepoDigests: []string{"registry.invalid/app@" + digests[id]}})
			}
			return list, nil
		},
		imageInspectWithRawFn: func(_ context.Context, id string) (image.InspectResponse, []byte, error) {
			inspects++
			return image.InspectResponse{RepoDigests: []string{"registry.invalid/app@" + digests[id]}}, nil, nil
		},
	}}
	// One report: four containers of the image, then the image list.
	report := func(id, wantDigest string, wantInspects int, what string) {
		t.Helper()
		inspects = 0
		for range 4 {
			local, known := agent.localImageDigestsForUpdateCheck(context.Background(), id, name)
			if !known || len(local.digests) != 1 || local.digests[0] != wantDigest {
				t.Fatalf("%s: digests = %v, known = %v; want %s", what, local.digests, known, wantDigest)
			}
		}
		if inspects != wantInspects {
			t.Fatalf("%s: %d image reads, want %d", what, inspects, wantInspects)
		}
		if _, err := agent.collectImages(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
	}

	report(oldID, "sha256:old", 1, "first report")
	report(oldID, "sha256:old", 1, "first report after the image was listed")
	report(oldID, "sha256:old", 0, "unchanged")
	report(oldID, "sha256:old", 0, "unchanged")

	// A pull of the same image can add a digest without changing its ID.
	digests[oldID] = "sha256:republished"
	if _, err := agent.collectImages(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	report(oldID, "sha256:republished", 1, "new digest under the same ID")
	report(oldID, "sha256:republished", 0, "unchanged")

	// The tag moves to another image. The running container keeps the old one.
	tags[oldID], tags[newID] = nil, []string{name}
	if _, err := agent.collectImages(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	report(oldID, "sha256:republished", 1, "retagged")

	// The container is recreated on the new image, and is right at once.
	report(newID, "sha256:new", 1, "recreated")
	report(newID, "sha256:new", 0, "unchanged")

	// A check someone asks for reads the image again.
	checker.ForceCheck()
	report(newID, "sha256:new", 1, "manual check")

	entry := checker.localImages.entries[newID]
	entry.freshUntil = time.Now().Add(-time.Second)
	checker.localImages.entries[newID] = entry
	report(newID, "sha256:new", 1, "refresh interval over")
}
