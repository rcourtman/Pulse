package hostagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

// JSON writes half a character as a three-byte replacement, so a cut inside one
// used to push the error back over the limit the result is checked against.
func TestLongDockerUpdateErrorStaysWithinItsLimit(t *testing.T) {
	for name, message := range map[string]string{
		"cut inside a character": strings.Repeat("a", 1023) + "é and more",
		"not text":               strings.Repeat("\xffa", 1000),
	} {
		encoded, err := json.Marshal(agentexec.DockerContainerUpdateResultPayload{Error: boundDockerUpdateError(message)})
		if err != nil {
			t.Fatal(err)
		}
		var decoded agentexec.DockerContainerUpdateResultPayload
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if len(decoded.Error) > 1024 || len(decoded.Error) < 1000 {
			t.Errorf("%s: error is %d bytes after encoding", name, len(decoded.Error))
		}
	}
}
