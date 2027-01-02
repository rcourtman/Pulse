package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// The name has its own endpoint but shares one saved record with the notes and
// the web address.
func TestDockerHostRenameAndMetadataPatchKeepEachOther(t *testing.T) {
	agents, monitor := newDockerAgentHandlers(t, nil)
	hostID := seedDockerHost(t, monitor)
	persistence := config.NewMultiTenantPersistence(t.TempDir())
	p, err := persistence.GetPersistence("default")
	require.NoError(t, err)
	p.SetMetadataStores(nil, monitor.DockerMetadataStore(), nil)
	metadata := NewDockerMetadataHandler(persistence)

	for i := range 40 {
		name, note := fmt.Sprintf("name-%d", i), fmt.Sprintf("note-%d", i)
		requests := []func(){func() {
			serveJSON(t, agents.HandleSetCustomDisplayName, http.MethodPut,
				"/api/agents/docker/runtimes/"+hostID+"/display-name", fmt.Sprintf(`{"displayName":%q}`, name))
		}}
		for range 6 {
			requests = append(requests, func() {
				serveJSON(t, metadata.HandleUpdateRuntimeMetadata, http.MethodPut,
					dockerRuntimeMetadataPathPrefix+hostID, fmt.Sprintf(`{"notes":[%q]}`, note))
			})
		}
		runTogether(requests...)
		saved := monitor.DockerMetadataStore().GetHostMetadata(hostID)
		require.NotNil(t, saved)
		require.Equal(t, name, saved.CustomDisplayName)
		require.Equal(t, []string{note}, saved.Notes)
	}
}
