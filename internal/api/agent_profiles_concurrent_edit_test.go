package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// The settings page and the Assistant edit the same profile files. Each edit
// below is its own, so all of them must be saved.
func TestProfileEditsFromThePageAndTheAssistantAreAllSaved(t *testing.T) {
	const count = 8
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	persistence, err := mtp.GetPersistence("default")
	require.NoError(t, err)
	page := NewConfigProfileHandler(mtp)
	assistant := NewAssistantAgentProfileManager(persistence, nil)

	sharedID, _, _, err := assistant.ApplyAgentScope(context.Background(), "first", "", map[string]interface{}{"enable_host": true})
	require.NoError(t, err)

	var edits []func()
	var profiles, agents []string
	for i := range count {
		pageAgent, scopedAgent, assignedAgent := fmt.Sprintf("page-%d", i), fmt.Sprintf("scoped-%d", i), fmt.Sprintf("assigned-%d", i)
		profiles = append(profiles, pageAgent, buildScopeProfileName("", scopedAgent))
		agents = append(agents, pageAgent, scopedAgent, assignedAgent)
		edits = append(edits,
			func() {
				serveJSON(t, page.ServeHTTP, http.MethodPost, "/", fmt.Sprintf(`{"name":%q,"config":{}}`, pageAgent))
			},
			func() {
				serveJSON(t, page.ServeHTTP, http.MethodPost, "/assignments", fmt.Sprintf(`{"agent_id":%q,"profile_id":%q}`, pageAgent, sharedID))
			},
			func() {
				if _, _, _, err := assistant.ApplyAgentScope(context.Background(), scopedAgent, "", map[string]interface{}{"enable_host": true}); err != nil {
					t.Error(err)
				}
			},
			func() {
				if _, err := assistant.AssignProfile(context.Background(), assignedAgent, sharedID); err != nil {
					t.Error(err)
				}
			},
		)
	}
	runTogether(edits...)

	profiles = append(profiles, buildScopeProfileName("", "first"))
	agents = append(agents, "first")
	savedProfiles, err := persistence.LoadAgentProfiles()
	require.NoError(t, err)
	var names []string
	for _, profile := range savedProfiles {
		names = append(names, profile.Name)
	}
	require.ElementsMatch(t, profiles, names)

	assignments, err := persistence.LoadAgentProfileAssignments()
	require.NoError(t, err)
	var assigned []string
	for _, assignment := range assignments {
		assigned = append(assigned, assignment.AgentID)
	}
	require.ElementsMatch(t, agents, assigned)

	versions, err := persistence.LoadAgentProfileVersions()
	require.NoError(t, err)
	require.Len(t, versions, len(profiles))
	changes, err := persistence.LoadProfileChangeLogs()
	require.NoError(t, err)
	require.Len(t, changes, len(profiles)+len(agents))
}
