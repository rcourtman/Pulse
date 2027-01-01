package agentexec

import (
	"fmt"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const (
	// DockerImageRemovalProtocolVersion is what an agent reports at
	// registration when it can remove one unused image. The server never infers
	// this from an agent version, so an older agent offers no removal.
	DockerImageRemovalProtocolVersion = 1

	DockerImageOperationRemove        = "remove_docker_image"
	DockerImageRemoveOperationVersion = 1
	DockerImageRemoveReceiptKind      = "pulse.docker_image_remove_result"
	DockerImageRemoveReceiptVersion   = 1

	dockerImageRemoveDefaultTimeout = 120
)

// DockerImageRemovePayload removes one image by its immutable ID. ExpectedTag
// is the only tag the person saw on it, or empty for an untagged image. There
// is deliberately no force, prune, or volume field.
type DockerImageRemovePayload struct {
	RequestID        string `json:"request_id"`
	ActionID         string `json:"action_id"`
	Operation        string `json:"operation"`
	OperationVersion int    `json:"operation_version"`
	RequestDigest    string `json:"request_digest"`
	Runtime          string `json:"runtime"`
	ImageID          string `json:"image_id"`
	ExpectedTag      string `json:"expected_tag,omitempty"`
	Timeout          int    `json:"timeout,omitempty"`
}

// DockerImageRemoveResultPayload reports what the agent did. Removed is true
// only when a read after the deletion found that the image is gone. A reason
// code means that nothing was deleted.
type DockerImageRemoveResultPayload struct {
	RequestID        string `json:"request_id"`
	ActionID         string `json:"action_id"`
	Operation        string `json:"operation"`
	OperationVersion int    `json:"operation_version"`
	RequestDigest    string `json:"request_digest"`
	ImageID          string `json:"image_id"`
	MutationStarted  bool   `json:"mutation_started"`
	ReadbackRan      bool   `json:"readback_ran"`
	Removed          bool   `json:"removed"`
	ReasonCode       string `json:"reason_code,omitempty"`
	Error            string `json:"error,omitempty"`
	Duration         int64  `json:"duration_ms"`
}

// DockerImageRemoveOutcome is what the Docker module found after it asked the
// daemon to delete the image.
type DockerImageRemoveOutcome struct {
	ReadbackRan bool
	Removed     bool
	Error       string
}

func DecodeDockerImageRemovePayload(data []byte) (DockerImageRemovePayload, error) {
	var payload DockerImageRemovePayload
	if err := decodeStrictDockerLifecycle(data, &payload); err != nil {
		return DockerImageRemovePayload{}, err
	}
	if err := ValidateDockerImageRemovePayload(&payload); err != nil {
		return DockerImageRemovePayload{}, err
	}
	return payload, nil
}

func DecodeDockerImageRemoveResultPayload(data []byte) (DockerImageRemoveResultPayload, error) {
	var result DockerImageRemoveResultPayload
	if err := decodeStrictDockerLifecycle(data, &result); err != nil {
		return DockerImageRemoveResultPayload{}, err
	}
	if err := ValidateDockerImageRemoveResultPayload(&result); err != nil {
		return DockerImageRemoveResultPayload{}, err
	}
	return result, nil
}

func BindDockerImageRemovePayload(payload *DockerImageRemovePayload) error {
	if payload == nil {
		return fmt.Errorf("docker image remove payload is required")
	}
	payload.Operation = DockerImageOperationRemove
	payload.OperationVersion = DockerImageRemoveOperationVersion
	digest, err := dockerImageRemoveRequestDigest(*payload)
	if err != nil {
		return err
	}
	payload.RequestDigest = digest
	return nil
}

func dockerImageRemoveRequestDigest(payload DockerImageRemovePayload) (string, error) {
	return operationreceipt.DigestCanonicalJSON(struct {
		ActionID         string `json:"action_id"`
		Operation        string `json:"operation"`
		OperationVersion int    `json:"operation_version"`
		Runtime          string `json:"runtime"`
		ImageID          string `json:"image_id"`
		ExpectedTag      string `json:"expected_tag"`
	}{payload.ActionID, payload.Operation, payload.OperationVersion, payload.Runtime, payload.ImageID, payload.ExpectedTag})
}

func ValidateDockerImageRemovePayload(payload *DockerImageRemovePayload) error {
	if payload == nil {
		return fmt.Errorf("docker image remove payload is required")
	}
	if !validDockerImageRemoveIdentity(payload.RequestID, payload.ActionID) {
		return fmt.Errorf("invalid docker image remove request or action id")
	}
	if payload.Operation != DockerImageOperationRemove || payload.OperationVersion != DockerImageRemoveOperationVersion {
		return fmt.Errorf("unsupported docker image operation %q version %d", payload.Operation, payload.OperationVersion)
	}
	// Podman is refused until its image API is known to behave the same.
	if payload.Runtime != "docker" {
		return fmt.Errorf("unsupported container runtime %q", payload.Runtime)
	}
	if !docker.IsImageID(payload.ImageID) {
		return fmt.Errorf("image id must be a full immutable sha256 id")
	}
	if len(payload.ExpectedTag) > 512 || strings.TrimSpace(payload.ExpectedTag) != payload.ExpectedTag {
		return fmt.Errorf("invalid expected image tag")
	}
	digest, err := dockerImageRemoveRequestDigest(*payload)
	if err != nil {
		return err
	}
	if payload.RequestDigest != digest {
		return fmt.Errorf("docker image remove request digest mismatch")
	}
	if payload.Timeout < 0 || payload.Timeout > 300 {
		return fmt.Errorf("docker image remove timeout must be between 0 and 300 seconds")
	}
	if payload.Timeout == 0 {
		payload.Timeout = dockerImageRemoveDefaultTimeout
	}
	return nil
}

func ValidateDockerImageRemoveResultPayload(result *DockerImageRemoveResultPayload) error {
	if result == nil {
		return fmt.Errorf("docker image remove result is required")
	}
	if !validDockerImageRemoveIdentity(result.RequestID, result.ActionID) ||
		result.Operation != DockerImageOperationRemove || result.OperationVersion != DockerImageRemoveOperationVersion ||
		!docker.IsImageID(result.ImageID) || !hostUpdateInventoryHashPattern.MatchString(result.RequestDigest) {
		return fmt.Errorf("invalid docker image remove result binding")
	}
	if len(result.Error) > 1024 {
		return fmt.Errorf("docker image remove result exceeds bounded contract")
	}
	if result.ReasonCode != "" && (result.MutationStarted || !IsActionRefusalReasonCode(result.ReasonCode)) {
		return fmt.Errorf("invalid docker image remove refusal reason")
	}
	if result.Removed && (!result.MutationStarted || !result.ReadbackRan || result.Error != "") {
		return fmt.Errorf("a removed docker image requires a deletion and a readback")
	}
	if !result.Removed && result.ReasonCode == "" && result.Error == "" {
		return fmt.Errorf("an image that was not removed requires a reason")
	}
	return nil
}

func validDockerImageRemoveIdentity(requestID, actionID string) bool {
	for _, id := range []string{requestID, actionID} {
		if id == "" || len(id) > maxRequestIDLength || strings.TrimSpace(id) != id {
			return false
		}
	}
	return true
}

func DockerImageRemoveOperationIdentity(agentID string, payload DockerImageRemovePayload) operationreceipt.Identity {
	return operationreceipt.Identity{AttemptID: payload.RequestID, ActionID: payload.ActionID, OperationKind: payload.Operation, OperationVersion: payload.OperationVersion, RequestDigest: payload.RequestDigest, AgentID: strings.TrimSpace(agentID)}
}

// DockerImageRemoveResultMatchesIdentity binds a result to the operation that
// was admitted for it.
func DockerImageRemoveResultMatchesIdentity(identity operationreceipt.Identity, result DockerImageRemoveResultPayload) bool {
	return result.RequestID == identity.AttemptID && result.ActionID == identity.ActionID && result.Operation == identity.OperationKind &&
		result.OperationVersion == identity.OperationVersion && result.RequestDigest == identity.RequestDigest
}

func ValidateDockerImageRemoveResultForRequest(req DockerImageRemovePayload, result DockerImageRemoveResultPayload) error {
	if err := ValidateDockerImageRemovePayload(&req); err != nil {
		return err
	}
	if err := ValidateDockerImageRemoveResultPayload(&result); err != nil {
		return err
	}
	if !DockerImageRemoveResultMatchesIdentity(DockerImageRemoveOperationIdentity("", req), result) || result.ImageID != req.ImageID {
		return fmt.Errorf("docker image remove result identity mismatch")
	}
	return nil
}
