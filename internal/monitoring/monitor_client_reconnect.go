package monitoring

import (
	"context"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	monitorerrors "github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

var newPMGClientFunc = pmg.NewClientWithContext

var connRetryDelays = []time.Duration{
	5 * time.Second,
	10 * time.Second,
	20 * time.Second,
	40 * time.Second,
	60 * time.Second,
}

// retryFailedConnections restores clients missing after initialization. Keep
// one serial retry loop per provider so a slow constructor cannot keep other
// providers out of ordinary polling. Each loop owns its own capped backoff.
func (m *Monitor) retryFailedConnections(ctx context.Context) {
	var workers sync.WaitGroup
	var pveDone, pbsDone, pmgDone bool
	workers.Go(func() { pveDone = retryMissingClients(ctx, InstanceTypePVE, m.retryPVEClients) })
	workers.Go(func() { pbsDone = retryMissingClients(ctx, InstanceTypePBS, m.retryPBSClients) })
	workers.Go(func() { pmgDone = retryMissingClients(ctx, InstanceTypePMG, m.retryPMGClients) })
	workers.Wait()
	if pveDone && pbsDone && pmgDone && ctx.Err() == nil {
		log.Info().Msg("all client connections established successfully")
	}
}

// A pass reports true only when it finds no missing, enabled clients.
func retryMissingClients(ctx context.Context, kind InstanceType, pass func(context.Context, time.Duration) bool) bool {
	defer recoverFromPanic("retryFailedConnections/" + string(kind))

	for retryIndex := 0; ctx.Err() == nil; retryIndex++ {
		delay := 60 * time.Second
		if retryIndex < len(connRetryDelays) {
			delay = connRetryDelays[retryIndex]
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if pass(ctx, delay) {
			return true
		}
	}
	return false
}

// holdsRefusedLogin keeps a server that keeps refusing the saved password from
// getting a login a minute, which a lockout policy may count.
func (m *Monitor) holdsRefusedLogin(kind InstanceType, name string) bool {
	return m.ensureBreaker(schedulerKey(kind, name)).holdsRefusedLogin(time.Now())
}

func (m *Monitor) retryPVEClients(ctx context.Context, delay time.Duration) bool {
	m.mu.RLock()
	var missingPVE []config.PVEInstance
	connectionTimeout := time.Duration(0)
	if m.config != nil {
		connectionTimeout = m.config.ConnectionTimeout
		for _, instance := range m.config.PVEInstances {
			if _, exists := m.pveClients[instance.Name]; !instance.Disabled && !exists {
				missingPVE = append(missingPVE, instance)
			}
		}
	}
	m.mu.RUnlock()
	if len(missingPVE) == 0 {
		return true
	}

	log.Info().
		Str("type", string(InstanceTypePVE)).
		Int("missingPVE", len(missingPVE)).
		Dur("nextRetry", delay).
		Msg("Attempting to reconnect failed clients")

	for _, pve := range missingPVE {
		if ctx.Err() != nil {
			return false
		}
		if m.holdsRefusedLogin(InstanceTypePVE, pve.Name) {
			continue
		}
		if pve.IsCluster && len(pve.ClusterEndpoints) > 0 && m.agentProxyTransport(pve.ProxyAgentID, "pve") == nil {
			// Create cluster client
			endpoints, endpointFingerprints, conflictingEndpoints := m.buildClusterEndpointsForReconnect(pve)

			clientConfig := config.CreateProxmoxConfig(&pve)
			clientConfig.Timeout = connectionTimeout
			clusterClient, err := proxmox.NewClusterClientWithContext(ctx, pve.Name, clientConfig, endpoints, endpointFingerprints, conflictingEndpoints...)
			if ctx.Err() != nil {
				return false
			}
			if err != nil {
				monErr := monitorerrors.WrapConnectionError("recreate_pve_cluster_client", pve.Name, pveStartupFailureError(err))
				log.Warn().Err(monErr).Str("instance", pve.Name).Msg("Failed to reconnect cluster client, will retry")
				m.publishPVEStartupFailure(pve, monErr)
				continue
			}

			m.replacePVEClient(pve.Name, clusterClient)

			log.Info().
				Str("instance", pve.Name).
				Str("cluster", pve.ClusterName).
				Msg("Cluster client recreated; awaiting connectivity poll")
			continue
		}

		// Create regular client (or outbound agent-proxied client when ProxyAgentID is set)
		clientConfig := config.CreateProxmoxConfig(&pve)
		clientConfig.Timeout = connectionTimeout
		var (
			client PVEClientInterface
			err    error
		)
		if transport := m.agentProxyTransport(pve.ProxyAgentID, "pve"); transport != nil {
			if clientConfig.Host == "" {
				clientConfig.Host = "https://127.0.0.1:8006"
			}
			client, err = proxmox.NewClientWithTransport(ctx, clientConfig, transport)
		} else {
			client, err = newProxmoxClientFunc(ctx, clientConfig)
		}
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			monErr := monitorerrors.WrapConnectionError("recreate_pve_client", pve.Name, pveStartupFailureError(err))
			log.Warn().
				Err(monErr).
				Str("instance", pve.Name).
				Msg("Failed to reconnect PVE client, will retry")
			m.publishPVEStartupFailure(pve, monErr)
			continue
		}

		m.replacePVEClient(pve.Name, client)

		log.Info().
			Str("instance", pve.Name).
			Msg("PVE client recreated; awaiting connectivity poll")
	}
	return false
}

func (m *Monitor) retryPBSClients(ctx context.Context, delay time.Duration) bool {
	m.mu.RLock()
	var missingPBS []config.PBSInstance
	if m.config != nil {
		for _, instance := range m.config.PBSInstances {
			if _, exists := m.pbsClients[instance.Name]; !instance.Disabled && !exists {
				missingPBS = append(missingPBS, instance)
			}
		}
	}
	m.mu.RUnlock()
	if len(missingPBS) == 0 {
		return true
	}

	log.Info().
		Str("type", string(InstanceTypePBS)).
		Int("missingPBS", len(missingPBS)).
		Dur("nextRetry", delay).
		Msg("Attempting to reconnect failed clients")

	for _, pbsInst := range missingPBS {
		if ctx.Err() != nil {
			return false
		}
		if m.holdsRefusedLogin(InstanceTypePBS, pbsInst.Name) {
			continue
		}
		clientConfig := config.CreatePBSConfig(&pbsInst)
		clientConfig.Timeout = 60 * time.Second
		var (
			client *pbs.Client
			err    error
		)
		if transport := m.agentProxyTransport(pbsInst.ProxyAgentID, "pbs"); transport != nil {
			if clientConfig.Host == "" {
				clientConfig.Host = "https://127.0.0.1:8007"
			}
			client, err = pbs.NewClientWithTransport(ctx, clientConfig, transport)
		} else {
			client, err = pbs.NewClientWithContext(ctx, clientConfig)
		}
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			monErr := monitorerrors.WrapConnectionError("recreate_pbs_client", pbsInst.Name, err)
			log.Warn().
				Err(monErr).
				Str("instance", pbsInst.Name).
				Msg("Failed to reconnect PBS client, will retry")
			m.recordTaskResult(InstanceTypePBS, pbsInst.Name, monErr)
			if m.stalenessTracker != nil {
				m.stalenessTracker.UpdateError(InstanceTypePBS, pbsInst.Name)
			}
			m.publishPBSConnectionOutcome(models.PBSInstance{
				ID:       PBSMonitorResourceID(pbsInst.Name),
				Name:     pbsInst.Name,
				Host:     pbsInst.Host,
				GuestURL: pbsInst.GuestURL,
				Version:  "unknown",
				LastSeen: time.Now(),
			}, monErr)
			continue
		}

		m.replacePBSClient(pbsInst.Name, client)

		log.Info().
			Str("instance", pbsInst.Name).
			Msg("PBS client recreated; awaiting connectivity poll")
	}
	return false
}

func (m *Monitor) retryPMGClients(ctx context.Context, delay time.Duration) bool {
	m.mu.RLock()
	var missingPMG []config.PMGInstance
	if m.config != nil {
		for _, instance := range m.config.PMGInstances {
			if _, exists := m.pmgClients[instance.Name]; !instance.Disabled && !exists {
				missingPMG = append(missingPMG, instance)
			}
		}
	}
	m.mu.RUnlock()
	if len(missingPMG) == 0 {
		return true
	}

	log.Info().
		Str("type", string(InstanceTypePMG)).
		Int("missingPMG", len(missingPMG)).
		Dur("nextRetry", delay).
		Msg("Attempting to reconnect failed clients")

	for _, pmgInst := range missingPMG {
		if ctx.Err() != nil {
			return false
		}
		if m.holdsRefusedLogin(InstanceTypePMG, pmgInst.Name) {
			continue
		}
		clientConfig := config.CreatePMGConfig(&pmgInst)
		if clientConfig.Timeout <= 0 {
			clientConfig.Timeout = 45 * time.Second
		}
		client, err := newPMGClientFunc(ctx, clientConfig)
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			monErr := monitorerrors.WrapConnectionError("recreate_pmg_client", pmgInst.Name, err)
			log.Warn().
				Err(monErr).
				Str("instance", pmgInst.Name).
				Msg("Failed to reconnect PMG client, will retry")
			m.publishPMGStartupFailure(pmgInst, monErr)
			continue
		}

		m.replacePMGClient(pmgInst.Name, client)

		log.Info().
			Str("instance", pmgInst.Name).
			Msg("PMG client recreated; awaiting connectivity poll")
	}
	return false
}
