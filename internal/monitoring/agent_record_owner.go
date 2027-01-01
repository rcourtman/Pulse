package monitoring

import (
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/agentbinding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// savedOwnerKeepsRecord reports whether a Docker host or Kubernetes cluster that
// is not in state still belongs to the token that reported it last. State starts
// empty after a restart and the ID is only what a report claims, so without this
// whichever agent reported first would take the record and its open alerts.
//
// It gives way as a silent record in state does (dockerHostYieldsToToken): to a
// token minted after its last report once it misses one health window, and to a
// later installer token after more. Only time in which Pulse was running counts
// as silence. A machine with other network cards, or none yet, may be a clone and waits longer. A
// token that is gone keeps nothing, and neither does one not heard for
// unreportedDockerHostRetention.
func (m *Monitor) savedOwnerKeepsRecord(store *config.DockerReportOrderStore, id string, tokenRecord *config.APITokenRecord, cards []string, now time.Time) bool {
	if store == nil || tokenRecord == nil {
		return false
	}
	saved, known := store.Get(id)
	if !known || saved.TokenID == "" || saved.TokenID == strings.TrimSpace(tokenRecord.ID) || !m.apiTokenActive(saved.TokenID, now) {
		return false
	}
	window := dockerAgentHealthWindow(saved.IntervalSeconds)
	heardSince := saved.LastReceivedAt
	if m.startTime.After(heardSince) {
		heardSince = m.startTime
	}
	silence := now.Sub(heardSince)
	if before := store.LatestAtLoad().Sub(saved.LastReceivedAt); before > 0 {
		silence += before
	}
	if silence > unreportedDockerHostRetention {
		return false
	}
	if otherNetworkCards(saved.NetworkCards, cards) || len(saved.NetworkCards) > 0 && len(cards) == 0 {
		return true
	}
	if !tokenRecord.CreatedAt.IsZero() && !saved.LastReceivedAt.After(tokenRecord.CreatedAt.Add(window)) {
		return silence <= window
	}
	return silence <= dockerReplacedTokenSilenceWindows*window ||
		!agentbinding.IssuedByInstaller(tokenRecord) ||
		saved.TokenCreatedAt.IsZero() || !saved.TokenCreatedAt.Before(tokenRecord.CreatedAt)
}

func (m *Monitor) apiTokenActive(tokenID string, now time.Time) bool {
	return slices.ContainsFunc(m.APITokenSnapshot(), func(token config.APITokenRecord) bool {
		return token.ID == tokenID && (token.ExpiresAt == nil || token.ExpiresAt.After(now))
	})
}

// dockerHostHandoverFromSavedOwner gives an agent the plain record it was kept
// off after a restart, once the saved owner no longer keeps it.
func (m *Monitor) dockerHostHandoverFromSavedOwner(report agentsdocker.Report, tokenRecord *config.APITokenRecord, ownIDs []string, hosts []*unifiedresources.DockerHostView, now time.Time) *dockerHostHandover {
	if len(ownIDs) == 0 || m.dockerReportOrderStore == nil {
		return nil
	}
	plainID := strings.TrimSpace(report.AgentKey())
	saved, known := m.dockerReportOrderStore.Get(plainID)
	if !known || saved.TokenID == "" || saved.TokenID == strings.TrimSpace(tokenRecord.ID) ||
		dockerHostIDExists(plainID, hosts) || m.savedOwnerKeepsRecord(m.dockerReportOrderStore, plainID, tokenRecord, dockerReportNetworkCards(report), now) {
		return nil
	}
	return &dockerHostHandover{hostID: plainID, oldTokenID: saved.TokenID, dropIDs: ownIDs}
}

// saveKubernetesClusterOwner also saves what an alert needs if the cluster never
// reports again after a restart.
func (m *Monitor) saveKubernetesClusterOwner(cluster models.KubernetesCluster, tokenRecord *config.APITokenRecord, receivedAt time.Time) {
	if m.kubernetesReportOwnerStore == nil {
		return
	}
	entry := config.DockerReportOrderEntry{HostID: cluster.ID, LastReceivedAt: receivedAt, IntervalSeconds: cluster.IntervalSeconds}
	entry.SetOwner(tokenRecord)
	if !cluster.Hidden && !cluster.PendingUninstall {
		entry.Name = cluster.Label()
		entry.HostAgents = m.hostAgentsOfKubernetesCluster(cluster)
	}
	if err := m.kubernetesReportOwnerStore.Upsert(entry); err != nil {
		log.Warn().Err(err).Str("k8sClusterID", cluster.ID).Msg("Could not save which agent reports a Kubernetes cluster")
	}
}

// forgetSavedOwner lets any agent report a record that the operator removed.
func forgetSavedOwner(store *config.DockerReportOrderStore, id string) {
	if store == nil {
		return
	}
	saved, known := store.Get(id)
	if !known || (saved.TokenID == "" && saved.Name == "") {
		return
	}
	saved.SetOwner(nil)
	saved.Name, saved.HostAgents = "", nil
	if err := store.Upsert(saved); err != nil {
		log.Warn().Err(err).Str("id", id).Msg("Could not clear which agent reported a removed record")
	}
}
