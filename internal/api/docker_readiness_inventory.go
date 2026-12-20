package api

import (
	"context"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

type dockerReadinessInventoryKey struct {
	resources *ResourceHandlers
	orgID     string
}

type dockerReadinessInventory struct {
	registry     *unified.ResourceRegistry
	reportHosts  dockerReportHostIndex
	networkUsers map[string]agentsdocker.NetworkDependents
}

// Only the read-only availability projection supplies a memo. Planning,
// preflight, and dispatch use the current registry on every check as before.
func (e dockerContainerActionExecutor) dockerReadinessRegistry(ctx context.Context) (*unified.ResourceRegistry, *dockerReadinessInventory) {
	if e.resources == nil {
		return nil, nil
	}
	key := dockerReadinessInventoryKey{resources: e.resources, orgID: GetOrgID(ctx)}
	memo := agentLookupMemoForContext(ctx)
	if memo != nil {
		if inventory := memo.dockerInventories[key]; inventory != nil {
			return inventory.registry, inventory
		}
	}
	registry, err := e.resources.buildRegistry(key.orgID)
	if err != nil {
		return nil, nil // Do not freeze a failed lookup for the rest of the pass.
	}
	if memo == nil {
		return registry, nil
	}
	if memo.dockerInventories == nil {
		memo.dockerInventories = make(map[dockerReadinessInventoryKey]*dockerReadinessInventory)
	}
	inventory := &dockerReadinessInventory{registry: registry}
	memo.dockerInventories[key] = inventory
	return registry, inventory
}

// Read the full tenant inventory once per availability pass. A filtered
// table can omit every dependent. The agent still checks the daemon before
// mutation, including when older inventory has no network modes.
func (e dockerContainerActionExecutor) dockerNetworkDependents(ctx context.Context, resource unified.Resource) []string {
	docker := resource.Docker
	if docker == nil || docker.ComposeSourceRegistered || docker.ComposeUpdate != nil {
		return nil
	}
	host := strings.TrimSpace(docker.HostSourceID)
	if host == "" || docker.ContainerID == "" {
		return nil
	}
	registry, batch := e.dockerReadinessRegistry(ctx)
	if registry == nil {
		return nil
	}
	if batch == nil {
		batch = &dockerReadinessInventory{}
	}
	if batch.networkUsers == nil {
		batch.networkUsers = make(map[string]agentsdocker.NetworkDependents)
		for _, sibling := range registry.DockerContainers() {
			mode := sibling.NetworkMode()
			if !strings.Contains(mode, ":") {
				continue
			}
			key := sibling.HostSourceID()
			if batch.networkUsers[key] == nil {
				batch.networkUsers[key] = make(agentsdocker.NetworkDependents)
			}
			batch.networkUsers[key].Add(sibling.ContainerID(), sibling.Name(), mode)
		}
	}
	return batch.networkUsers[host].For(docker.ContainerID, resource.Name)
}

// dockerCommandSessionKey is every resource field connectedDockerCommandAgentID
// reads, untrimmed as it reads them. Everything else it reads is already
// answered once per pass: the session lookups and the tenant inventory.
type dockerCommandSessionKey struct {
	agentID  string
	tokenID  string
	hostname string
}

type dockerCommandSession struct {
	agentID string
	err     error
}

// passDockerCommandAgentID answers connectedDockerCommandAgentID once per
// Docker identity for a read-only availability pass. A host's containers share
// that identity and each offers several capabilities, so a broadcast otherwise
// re-derived the same session, and formatted the same refusal error, for every
// capability of every container on the host. Outside a pass, as in planning,
// preflight and dispatch, every call resolves live.
func (e dockerContainerActionExecutor) passDockerCommandAgentID(ctx context.Context, resource unified.Resource) (string, error) {
	memo := agentLookupMemoForContext(ctx)
	if memo == nil || resource.Docker == nil {
		return e.connectedDockerCommandAgentID(ctx, resource)
	}
	key := dockerCommandSessionKey{
		agentID:  resource.Docker.AgentID,
		tokenID:  resource.Docker.TokenID,
		hostname: resource.Docker.Hostname,
	}
	if session, ok := memo.dockerSessions[key]; ok {
		return session.agentID, session.err
	}
	agentID, err := e.connectedDockerCommandAgentID(ctx, resource)
	if memo.dockerSessions == nil {
		memo.dockerSessions = make(map[dockerCommandSessionKey]dockerCommandSession)
	}
	memo.dockerSessions[key] = dockerCommandSession{agentID: agentID, err: err}
	return agentID, err
}

// passHostCommandsDisabledRefusal formats a host's commands-off refusal once
// per pass. The text depends only on the host name.
func passHostCommandsDisabledRefusal(ctx context.Context, hostName string) string {
	memo := agentLookupMemoForContext(ctx)
	if memo == nil {
		return actionlifecycle.HostCommandsDisabledRefusal(hostName)
	}
	if refusal, ok := memo.dockerRefusals[hostName]; ok {
		return refusal
	}
	refusal := actionlifecycle.HostCommandsDisabledRefusal(hostName)
	if memo.dockerRefusals == nil {
		memo.dockerRefusals = make(map[string]string)
	}
	memo.dockerRefusals[hostName] = refusal
	return refusal
}

type dockerReportHostKey struct {
	tokenID string
	agentID string // Empty for the token-wide entry.
}

// Readiness needs to know only whether a second distinct host was observed,
// not how many rows (including containers) reported for each host.
type dockerReportHostCount struct {
	first    string
	multiple bool
}

type dockerReportHostIndex map[dockerReportHostKey]dockerReportHostCount

func (index dockerReportHostIndex) add(key dockerReportHostKey, host string) {
	entry := index[key]
	if entry.first == "" {
		entry.first = host
	} else if entry.first != host {
		entry.multiple = true
	}
	index[key] = entry
}

// Build from the canonical tenant registry's Docker report identities, not
// from the filtered or coalesced rows being presented. Rows outside the
// projection still count.
func indexDockerReportHosts(reports []unified.DockerReportIdentity, onlyToken string) dockerReportHostIndex {
	index := make(dockerReportHostIndex)
	for _, report := range reports {
		tokenID := strings.TrimSpace(report.TokenID)
		hostID := strings.TrimSpace(report.HostSourceID)
		if tokenID == "" || hostID == "" || (onlyToken != "" && tokenID != onlyToken) {
			continue
		}
		index.add(dockerReportHostKey{tokenID: tokenID}, hostID)
		if agentID := strings.TrimSpace(report.AgentID); agentID != "" {
			index.add(dockerReportHostKey{tokenID: tokenID, agentID: agentID}, hostID)
		}
	}
	return index
}

func (index dockerReportHostIndex) ambiguous(tokenID, agentID string, singleTokenSession bool) bool {
	return (agentID != "" && index[dockerReportHostKey{tokenID: tokenID, agentID: agentID}].multiple) ||
		(singleTokenSession && index[dockerReportHostKey{tokenID: tokenID}].multiple)
}
