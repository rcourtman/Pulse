package tools

import (
	"encoding/json"
	"math"
	"sort"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/cost"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type snapshotProviderStub struct {
	snap models.StateSnapshot
}

func (s snapshotProviderStub) ReadSnapshot() models.StateSnapshot { return s.snap }

type connectionHealthStub struct {
	health map[string]bool
}

func (c connectionHealthStub) GetConnectionHealth() map[string]bool { return c.health }

func measureProviderTools(t *testing.T, manifest []providers.Tool) (totalBytes int, totalTokens int, perTool map[string]int) {
	t.Helper()
	perTool = make(map[string]int, len(manifest))
	for _, tool := range manifest {
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatalf("marshal tool %s: %v", tool.Name, err)
		}
		totalBytes += len(raw)
		perTool[tool.Name] = int(math.Ceil(float64(len(raw)) / 4.0))
	}
	totalTokens = int(math.Ceil(float64(totalBytes) / 4.0))
	return totalBytes, totalTokens, perTool
}

func TestToolSchemaTokenOverheadMeasurement(t *testing.T) {
	fullRegistry := unifiedresources.NewRegistry(nil)
	fullRegistry.IngestSnapshot(models.StateSnapshot{
		Nodes:              []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
		DockerHosts:        []models.DockerHost{{ID: "docker-1", Hostname: "lab-host", Status: "online"}},
		KubernetesClusters: []models.KubernetesCluster{{ID: "k8s-1", Name: "cluster-1"}},
		PMGInstances:       []models.PMGInstance{{ID: "pmg-1", Name: "pmg-1"}},
	})

	exec := NewPulseToolExecutor(ExecutorConfig{
		ReadState:    fullRegistry,
		ControlLevel: ControlLevelControlled,
	})
	exec.ApplyExecutionProfile(ProfilePatrolDetection)
	allTools := exec.AssistantProviderTools(agentcapabilities.AssistantProviderToolOptions{})
	if len(allTools) == 0 {
		t.Fatal("expected non-empty Patrol detection tool manifest")
	}

	type toolCost struct {
		name   string
		tokens int
	}
	totalBytes, totalTokens, byName := measureProviderTools(t, allTools)
	costs := make([]toolCost, 0, len(byName))
	for name, tok := range byName {
		costs = append(costs, toolCost{name: name, tokens: tok})
	}
	sort.Slice(costs, func(i, j int) bool { return costs[i].tokens > costs[j].tokens })

	t.Logf("Patrol detection unscoped manifest: %d tools, %d bytes (~%d tokens)", len(allTools), totalBytes, totalTokens)
	for _, c := range costs {
		t.Logf("  %-32s ~%4d tokens", c.name, c.tokens)
	}

	for _, name := range []string{
		agentcapabilities.PulseDockerToolName,
		agentcapabilities.PulseKubernetesToolName,
		agentcapabilities.PulsePMGToolName,
		agentcapabilities.PulseStorageToolName,
	} {
		if byName[name] == 0 {
			t.Fatalf("expected measurable schema overhead for %s", name)
		}
	}

	pveSavings := byName[agentcapabilities.PulseDockerToolName] + byName[agentcapabilities.PulseKubernetesToolName] + byName[agentcapabilities.PulsePMGToolName]
	dockerSavings := byName[agentcapabilities.PulseKubernetesToolName] + byName[agentcapabilities.PulsePMGToolName] + byName[agentcapabilities.PulseStorageToolName]
	if pveSavings == 0 || dockerSavings == 0 {
		t.Fatalf("expected non-zero token savings (pve=%d, docker=%d)", pveSavings, dockerSavings)
	}

	// Estimate direct input token cost impact at 120 scheduled runs/month (6h cadence = 4/day * 30d),
	// assuming 3 provider turns per run on Claude Sonnet 4.6.
	const monthlyTurns = int64(4 * 30 * 3)
	beforeUSD, ok, _ := cost.EstimateUSD("anthropic", "claude-sonnet-4-6", int64(totalTokens)*monthlyTurns, 0)
	afterPVEUSD, _, _ := cost.EstimateUSD("anthropic", "claude-sonnet-4-6", int64(totalTokens-pveSavings)*monthlyTurns, 0)
	afterDockerUSD, _, _ := cost.EstimateUSD("anthropic", "claude-sonnet-4-6", int64(totalTokens-dockerSavings)*monthlyTurns, 0)
	if !ok {
		t.Fatal("expected canonical pricing entry for claude-sonnet-4-6")
	}
	t.Logf("Plain Proxmox estate: saves ~%d tokens/turn (%.1f%% of tool schema); 360 turns/mo tool-schema input cost $%.4f -> $%.4f",
		pveSavings, float64(pveSavings)*100.0/float64(totalTokens), beforeUSD, afterPVEUSD)
	t.Logf("Docker-only estate: saves ~%d tokens/turn (%.1f%% of tool schema); 360 turns/mo tool-schema input cost $%.4f -> $%.4f",
		dockerSavings, float64(dockerSavings)*100.0/float64(totalTokens), beforeUSD, afterDockerUSD)
}

func TestPulseToolExecutor_IntegrationPresence(t *testing.T) {
	t.Run("fails open when neither read state nor snapshot has inventory", func(t *testing.T) {
		emptyExec := NewPulseToolExecutor(ExecutorConfig{})
		if got := emptyExec.IntegrationPresence(); got.Populated {
			t.Fatalf("expected unpopulated presence without read state, got %+v", got)
		}

		emptyReg := unifiedresources.NewRegistry(nil)
		emptyReg.IngestSnapshot(models.StateSnapshot{})
		bootExec := NewPulseToolExecutor(ExecutorConfig{
			ReadState: emptyReg,
			ConfiguredIntegrations: func() ConfiguredIntegrations {
				return ConfiguredIntegrations{Proxmox: true}
			},
		})
		got := bootExec.IntegrationPresence()
		if got.Populated {
			t.Fatalf("expected fail-open Populated=false before first runtime inventory arrives, got %+v", got)
		}
		if !got.Proxmox || !got.Storage {
			t.Fatalf("expected configured Proxmox and Storage capability bits preserved, got %+v", got)
		}
	})

	t.Run("plain Proxmox estate keeps pulse_storage even without PBS or storage pool rows", func(t *testing.T) {
		pveReg := unifiedresources.NewRegistry(nil)
		pveReg.IngestSnapshot(models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
			VMs:   []models.VM{{ID: "vm-100", VMID: 100, Name: "web", Node: "pve1", Status: "running"}},
		})
		exec := NewPulseToolExecutor(ExecutorConfig{ReadState: pveReg})
		got := exec.IntegrationPresence()
		if !got.Populated || !got.Proxmox || !got.Storage || got.Docker || got.Kubernetes || got.PMG {
			t.Fatalf("unexpected plain Proxmox presence: %+v", got)
		}
	})

	t.Run("Docker-only estate drops k8s, pmg, and storage", func(t *testing.T) {
		dockerReg := unifiedresources.NewRegistry(nil)
		dockerReg.IngestSnapshot(models.StateSnapshot{
			DockerHosts: []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
		})
		exec := NewPulseToolExecutor(ExecutorConfig{ReadState: dockerReg})
		got := exec.IntegrationPresence()
		if !got.Populated || !got.Docker || got.Proxmox || got.Kubernetes || got.PMG || got.Storage {
			t.Fatalf("unexpected Docker-only presence: %+v", got)
		}
	})

	t.Run("configured-but-disconnected PMG and TrueNAS retain capabilities and survive Clone", func(t *testing.T) {
		dockerReg := unifiedresources.NewRegistry(nil)
		dockerReg.IngestSnapshot(models.StateSnapshot{
			DockerHosts: []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
		})
		exec := NewPulseToolExecutor(ExecutorConfig{
			ReadState: dockerReg,
			ConfiguredIntegrations: func() ConfiguredIntegrations {
				return ConfiguredIntegrations{PMG: true, Storage: true}
			},
		})
		cloned := exec.Clone()
		got := cloned.IntegrationPresence()
		if !got.Populated || !got.Docker || !got.PMG || !got.Storage || got.Kubernetes {
			t.Fatalf("expected cloned executor to retain configured PMG and Storage capabilities, got %+v", got)
		}
	})

	t.Run("disconnected PMG and PBS in ConnectionHealth retain capabilities", func(t *testing.T) {
		dockerReg := unifiedresources.NewRegistry(nil)
		dockerReg.IngestSnapshot(models.StateSnapshot{
			DockerHosts: []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
		})
		exec := NewPulseToolExecutor(ExecutorConfig{
			ReadState: dockerReg,
			ConnectionHealth: connectionHealthStub{
				health: map[string]bool{
					"pmg-mail01": false,
					"pbs-backup": false,
				},
			},
		})
		got := exec.IntegrationPresence()
		if !got.Populated || !got.Docker || !got.PMG || !got.Storage || got.Kubernetes {
			t.Fatalf("expected failed connection health entries to retain PMG and Storage, got %+v", got)
		}
	})

	t.Run("host-only estate with RAID or Ceph retains pulse_storage without SMART physical disks", func(t *testing.T) {
		raidReg := unifiedresources.NewRegistry(nil)
		raidReg.IngestSnapshot(models.StateSnapshot{
			Hosts: []models.Host{{
				ID:       "host-raid-1",
				Hostname: "nas-linux",
				Status:   "online",
				RAID:     []models.HostRAIDArray{{Device: "/dev/md0", Level: "raid1", State: "clean"}},
			}},
		})
		raidExec := NewPulseToolExecutor(ExecutorConfig{ReadState: raidReg})
		gotRaid := raidExec.IntegrationPresence()
		if !gotRaid.Populated || !gotRaid.Storage || gotRaid.Proxmox || gotRaid.Docker || gotRaid.Kubernetes || gotRaid.PMG {
			t.Fatalf("expected RAID-only host estate to retain Storage, got %+v", gotRaid)
		}

		cephReg := unifiedresources.NewRegistry(nil)
		cephReg.IngestSnapshot(models.StateSnapshot{
			Hosts: []models.Host{{
				ID:       "host-ceph-1",
				Hostname: "ceph-linux",
				Status:   "online",
				Ceph:     &models.HostCephCluster{FSID: "fsid-1"},
			}},
		})
		cephExec := NewPulseToolExecutor(ExecutorConfig{ReadState: cephReg})
		gotCeph := cephExec.IntegrationPresence()
		if !gotCeph.Populated || !gotCeph.Storage || gotCeph.Proxmox || gotCeph.Docker || gotCeph.Kubernetes || gotCeph.PMG {
			t.Fatalf("expected Ceph-only host estate to retain Storage, got %+v", gotCeph)
		}
	})

	t.Run("snapshot fallback preserves disconnected connection health and backup artifacts", func(t *testing.T) {
		exec := NewPulseToolExecutor(ExecutorConfig{
			StateProvider: snapshotProviderStub{
				snap: models.StateSnapshot{
					Hosts: []models.Host{{ID: "host-1", Hostname: "linux-1", Status: "online"}},
					ConnectionHealth: map[string]bool{
						"pve-main": false,
					},
				},
			},
		})
		got := exec.IntegrationPresence()
		if !got.Populated || !got.Proxmox || !got.Storage || got.Docker || got.Kubernetes || got.PMG {
			t.Fatalf("expected snapshot connection health to retain Proxmox and Storage, got %+v", got)
		}
	})
}
