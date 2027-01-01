package dockeragent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// dockerImageRemoveCallTimeout leaves the operation time to read the result
// back. Deleting a large image can take far longer than other daemon calls.
const dockerImageRemoveCallTimeout = 90 * time.Second

// TypedImageRemovePreflight performs only the daemon reads that decide whether
// the exact image could be removed now.
func (a *Agent) TypedImageRemovePreflight(ctx context.Context, req agentexec.DockerImageRemovePayload) error {
	release, err := a.reserveImageRemoval()
	if err != nil {
		return err
	}
	release()
	return a.checkImageRemovable(ctx, req)
}

// TypedImageRemove deletes one unused image by ID. Every check runs again here,
// right before the deletion. The deletion is never forced and never retried, so
// Docker itself also refuses an image that came into use in between. An error
// means that nothing was deleted.
func (a *Agent) TypedImageRemove(ctx context.Context, req agentexec.DockerImageRemovePayload) (agentexec.DockerImageRemoveOutcome, error) {
	release, err := a.reserveImageRemoval()
	if err != nil {
		return agentexec.DockerImageRemoveOutcome{}, err
	}
	defer release()
	if err := a.checkImageRemovable(ctx, req); err != nil {
		return agentexec.DockerImageRemoveOutcome{}, err
	}

	deleteCtx, cancel := context.WithTimeout(ctx, dockerImageRemoveCallTimeout)
	deleteErr := a.docker.ImageRemove(deleteCtx, req.ImageID)
	cancel()
	if deleteErr != nil && errdefs.IsConflict(deleteErr) {
		return agentexec.DockerImageRemoveOutcome{}, agentexec.NewActionPreflightError(dockerImageConflictReason(deleteErr), deleteErr)
	}

	// The daemon's answer can be lost after it deleted the image, so only a
	// fresh read decides whether the image is gone.
	_, readErr := a.inspectImage(context.WithoutCancel(ctx), req.ImageID)
	switch {
	case errdefs.IsNotFound(readErr):
		return agentexec.DockerImageRemoveOutcome{ReadbackRan: true, Removed: true}, nil
	case readErr != nil:
		return agentexec.DockerImageRemoveOutcome{Error: "Pulse could not check whether Docker removed the image"}, nil
	case deleteErr != nil:
		a.logger.Warn().Err(deleteErr).Str("imageId", req.ImageID).Msg("Docker did not remove the image")
		return agentexec.DockerImageRemoveOutcome{ReadbackRan: true, Error: "Docker did not remove the image"}, nil
	default:
		return agentexec.DockerImageRemoveOutcome{ReadbackRan: true, Error: "Docker still lists the image"}, nil
	}
}

// reserveImageRemoval keeps image removal and container updates apart. An
// update pulls its new image before any container uses it, so for that time the
// image looks unused.
func (a *Agent) reserveImageRemoval() (func(), error) {
	if a == nil || a.docker == nil || a.cfg.HelperInventory != nil || a.runtime != RuntimeDocker {
		return nil, agentexec.NewActionPreflightError(agentexec.ActionRefusalCapabilityUnavailable, errors.New("removing images needs a direct connection to Docker"))
	}
	if !a.imageUseMu.TryLock() {
		return nil, agentexec.NewActionPreflightError(agentexec.ActionRefusalDockerUpdateRunning, errors.New("a container update is running"))
	}
	return a.imageUseMu.Unlock, nil
}

func (a *Agent) checkImageRemovable(ctx context.Context, req agentexec.DockerImageRemovePayload) error {
	refuse := agentexec.NewActionPreflightError
	if err := agentexec.ValidateDockerImageRemovePayload(&req); err != nil {
		return refuse(agentexec.ActionRefusalContractInvalid, err)
	}
	inspect, err := a.inspectImage(ctx, req.ImageID)
	if errdefs.IsNotFound(err) {
		return refuse(agentexec.ActionRefusalTargetStateChanged, errors.New("the image is no longer on this host"))
	}
	if err != nil {
		return refuse(agentexec.ActionRefusalTargetInspectionUnavailable, annotateDockerConnectionError(err))
	}
	if inspect.ID != req.ImageID {
		return refuse(agentexec.ActionRefusalTargetStateChanged, errors.New("docker returned a different image"))
	}

	tags := agentsdocker.ImageTags(inspect.RepoTags)
	if len(tags) > 1 || imageRepositoryCount(tags, inspect.RepoDigests) > 1 {
		return refuse(agentexec.ActionRefusalDockerImageSeveralNames, errors.New("the image has several names"))
	}
	if strings.Join(tags, "") != req.ExpectedTag {
		return refuse(agentexec.ActionRefusalTargetStateChanged, errors.New("the image no longer has the tag that was reviewed"))
	}

	containers, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) ([]containertypes.Summary, error) {
		return a.docker.ContainerList(callCtx, dockerContainerListOptions{All: true})
	})
	if err != nil {
		return refuse(agentexec.ActionRefusalTargetInspectionUnavailable, annotateDockerConnectionError(err))
	}
	keptForRollback := false
	for _, container := range containers {
		switch {
		case container.ImageID == "":
			return refuse(agentexec.ActionRefusalTargetInspectionUnavailable, errors.New("docker did not say which image a container uses"))
		case container.ImageID != req.ImageID:
		case isBackupContainer(container.Names):
			keptForRollback = true
		default:
			return refuse(agentexec.ActionRefusalDockerImageInUse, errors.New("a container uses the image"))
		}
	}
	if keptForRollback {
		return refuse(agentexec.ActionRefusalDockerImageKeptForRollback, errors.New("the image is kept to undo a recent update"))
	}
	return nil
}

func (a *Agent) inspectImage(ctx context.Context, imageID string) (image.InspectResponse, error) {
	return dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (image.InspectResponse, error) {
		inspect, _, err := a.docker.ImageInspectWithRaw(callCtx, imageID)
		return inspect, err
	})
}

// imageRepositoryCount counts the repositories an image belongs to. Docker
// deletes an image by ID without force only when there is at most one.
func imageRepositoryCount(tags, digests []string) int {
	repositories := map[string]struct{}{}
	for _, tag := range tags {
		repository := tag
		if colon := strings.LastIndex(tag, ":"); colon > strings.LastIndex(tag, "/") {
			repository = tag[:colon]
		}
		repositories[repository] = struct{}{}
	}
	for _, digest := range digests {
		if repository, _, ok := strings.Cut(digest, "@"); ok && repository != "<none>" {
			repositories[repository] = struct{}{}
		}
	}
	return len(repositories)
}

// dockerImageConflictReason names why Docker refused an unforced deletion.
func dockerImageConflictReason(err error) string {
	message := strings.ToLower(fmt.Sprint(err))
	switch {
	case strings.Contains(message, "container"):
		return agentexec.ActionRefusalDockerImageInUse
	case strings.Contains(message, "repositories"):
		return agentexec.ActionRefusalDockerImageSeveralNames
	case strings.Contains(message, "child"):
		return agentexec.ActionRefusalDockerImageHasChildren
	default:
		return agentexec.ActionRefusalTargetPreconditionFailed
	}
}
