package agentidentity

import (
	"context"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity/identitytest"
)

func TestParallelIdentityFixturesExecute(t *testing.T) {
	t.Parallel()
	// Use the same cached build in independent subtests to exercise concurrent
	// fixture writes and process starts without running a compiler for each copy.
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for range 4 {
				path := identitytest.Build(t, identitytest.Options{Version: "v6.2.1"})
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
				cancel()
				if err != nil || string(out) != "v6.2.1\n" {
					t.Fatalf("execute fresh identity fixture: output=%q err=%v", out, err)
				}
			}
		})
	}
}
