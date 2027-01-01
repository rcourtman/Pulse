package api

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
)

// Revoking a remote access link must hold even when another relay setting is
// saved at the same moment.
func TestRevokedCompanionTokenStaysRevokedDuringOtherRelaySaves(t *testing.T) {
	persistence := config.NewConfigPersistence(t.TempDir())
	router := &Router{persistence: persistence, config: &config.Config{}}
	for i := range 25 {
		cfg := relay.DefaultConfig()
		cfg.AlertMinimumSeverity = "warning"
		cfg.Companion.BrowserTokenHash = "hash"
		cfg.Companion.BrowserTokenExpiresAt = 1 << 40
		require.NoError(t, persistence.SaveRelayConfig(*cfg))

		label := fmt.Sprintf("home-%d", i)
		runTogether(
			func() { serveJSON(t, router.handleRevokeCompanionBrowserToken, http.MethodDelete, "/", "") },
			func() {
				serveJSON(t, router.handleUpdateRelayConfig, http.MethodPut, "/", `{"alert_minimum_severity":"critical"}`)
			},
			func() {
				serveJSON(t, router.handleUpdateCompanionConfig, http.MethodPut, "/", fmt.Sprintf(`{"instance_label":%q}`, label))
			},
		)
		saved, err := persistence.LoadRelayConfig()
		require.NoError(t, err)
		require.Empty(t, saved.Companion.BrowserTokenHash, "the revoked link works again")
		require.Equal(t, "critical", saved.AlertMinimumSeverity)
		require.Equal(t, label, saved.Companion.InstanceLabel)
	}
}

func TestConcurrentRelaySavesLeaveOneClientToStop(t *testing.T) {
	persistence := config.NewConfigPersistence(t.TempDir())
	router := &Router{persistence: persistence, config: &config.Config{FrontendPort: 7655}}
	for i := range 10 {
		var saves []func()
		for j := range 4 {
			saves = append(saves, func() {
				serveJSON(t, router.handleUpdateRelayConfig, http.MethodPut, "/",
					fmt.Sprintf(`{"enabled":true,"server_url":"ws://127.0.0.1:1/%d-%d"}`, i, j))
			})
		}
		runTogether(saves...)
	}
	router.StopRelay()

	// A client that was stopped may still be on its way out.
	running := func() bool {
		stacks := make([]byte, 4<<20)
		return strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "relay.(*Client).Run")
	}
	for deadline := time.Now().Add(time.Second); running(); runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("a relay client is still running after StopRelay")
		}
	}
}
