package monitoring

import (
	"context"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

func (m *Monitor) collectVMsWithNodes(ctx context.Context, instanceName string, prevGuests previousGuestContext, retention *guestRetention, client PVEClientInterface, nodes []proxmox.Node, nodeEffectiveStatus map[string]string) []models.VM {
	startTime := time.Now()

	type nodeResult struct {
		node             string
		vms              []models.VM
		templateSubjects map[string]struct{}
		templates        []guestPlacement
		err              error
	}

	resultChan := make(chan nodeResult, len(nodes))
	var wg sync.WaitGroup
	var panics pollPanics

	onlineNodes := 0
	for _, node := range nodes {
		if nodeEffectiveStatus[node.Node] == "online" {
			onlineNodes++
		}
	}

	prevVMByID := prevGuests.vmsByID
	vmIDToHostAgent := prevGuests.hostAgentsByVMID

	log.Debug().
		Str("instance", instanceName).
		Int("totalNodes", len(nodes)).
		Int("onlineNodes", onlineNodes).
		Msg("Starting parallel VM polling")

	for _, node := range nodes {
		if nodeEffectiveStatus[node.Node] != "online" {
			log.Debug().
				Str("node", node.Node).
				Str("status", node.Status).
				Msg("Skipping offline node for VM polling")
			continue
		}

		wg.Add(1)
		go func(n proxmox.Node) {
			defer wg.Done()
			defer panics.capture()

			nodeStart := time.Now()
			vms, err := readPVENodeGuestList(ctx, n.Node, client.GetVMs)
			if err != nil {
				monErr := errors.NewMonitorError(errors.ErrorTypeAPI, "get_vms", instanceName, err).WithNode(n.Node)
				log.Error().Err(monErr).Str("node", n.Node).Msg("failed to get VMs; deferring node poll until next cycle")
				notePVEReadFailure(ctx, "pve_virtual_machines", instanceName, n.Node, err)
				resultChan <- nodeResult{node: n.Node, err: err}
				return
			}

			nodeVMs, nodeTemplateSubjects := m.pollNodeVMsWithClusterResourceBuilder(ctx, instanceName, n.Node, vms, client, prevVMByID, vmIDToHostAgent)
			nodeDuration := time.Since(nodeStart)
			log.Debug().
				Str("node", n.Node).
				Int("vms", len(nodeVMs)).
				Dur("duration", nodeDuration).
				Msg("Node VM polling completed")

			var templates []guestPlacement
			if retention != nil && len(nodeTemplateSubjects) > 0 {
				for i := range vms {
					g := &vms[i]
					if g.Template == 1 {
						templates = append(templates, guestPlacement{int(g.VMID), "qemu", g.UID})
					}
				}
			}
			resultChan <- nodeResult{node: n.Node, vms: nodeVMs, templateSubjects: nodeTemplateSubjects, templates: templates}
		}(node)
	}

	go func() {
		wg.Wait()
		close(resultChan)
	}()

	var allVMs []models.VM
	qemuTemplateSubjects := make(map[string]struct{})
	successfulNodes := 0
	failedNodes := 0
	failedNodeNames := make(map[string]struct{})

	for result := range resultChan {
		if result.err != nil {
			failedNodes++
			failedNodeNames[result.node] = struct{}{}
			continue
		}
		successfulNodes++
		if retention != nil {
			delete(retention.vms, result.node)
			retention.templates = append(retention.templates, result.templates...)
		}
		allVMs = append(allVMs, result.vms...)
		for key := range result.templateSubjects {
			qemuTemplateSubjects[key] = struct{}{}
		}
	}
	panics.rethrow()
	if failedNodes == 0 && successfulNodes > 0 {
		stagePVEGuestEffect(ctx, func() { m.updatePVEBackupTemplateSubjectsForType(instanceName, "qemu", qemuTemplateSubjects) })
	}

	preservedVMs := 0
	if retention == nil && len(failedNodeNames) > 0 {
		retained, _ := m.retainedGuestsForFailedNodes(instanceName, failedNodeNames, prevGuests)
		allVMs = append(allVMs, retained...)
		preservedVMs = len(retained)
	}
	if preservedVMs > 0 {
		log.Warn().
			Str("instance", instanceName).
			Int("preservedVMs", preservedVMs).
			Int("failedNodes", failedNodes).
			Msg("Preserved prior VMs for nodes whose enumeration failed")
	}

	stagePVEGuestEffect(ctx, func() { m.recordGuestMetrics(allVMs, nil, startTime) })

	duration := time.Since(startTime)
	log.Debug().
		Str("instance", instanceName).
		Int("totalVMs", len(allVMs)).
		Int("successfulNodes", successfulNodes).
		Int("failedNodes", failedNodes).
		Dur("duration", duration).
		Msg("Parallel VM polling completed")

	return allVMs
}

// pollVMsWithNodes retains the focused single-kind polling entry point used by
// tests and maintenance callers. The production guest cycle uses
// collectVMsWithNodes and publishes both guest kinds atomically.
func (m *Monitor) pollVMsWithNodes(ctx context.Context, instanceName string, clusterName string, isCluster bool, client PVEClientInterface, nodes []proxmox.Node, nodeEffectiveStatus map[string]string) {
	previous := m.previousGuestContextForInstance(instanceName)
	retention := newGuestRetention(nodeEffectiveStatus)
	vms := m.collectVMsWithNodes(ctx, instanceName, previous, retention, client, nodes, nodeEffectiveStatus)
	vms, _ = m.retainUnobservedGuests(instanceName, retention, previous, vms, nil)
	m.state.UpdateVMsForInstance(instanceName, vms)
}
