package chat

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"encoding/json"
	"math"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/cost"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestRestrictInvestigationProviderToolsForResourceType(t *testing.T) {
	t.Parallel()
	providerTools := []providers.Tool{
		{Name: agentcapabilities.PulseQueryToolName},
		{Name: agentcapabilities.PulseMetricsToolName},
		{Name: agentcapabilities.PulseStorageToolName},
		{Name: agentcapabilities.PulseDockerToolName},
		{Name: agentcapabilities.PulseKubernetesToolName},
		{Name: agentcapabilities.PulseReadToolName},
		{Name: agentcapabilities.PulseKnowledgeToolName},
		{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
		{Name: agentcapabilities.PatrolProposeActionToolName},
	}
	filtered, err := restrictInvestigationProviderToolsForResourceType(providerTools, "app-container")
	if err != nil {
		t.Fatalf("restrict Docker investigation: %v", err)
	}
	var names []string
	for _, tool := range filtered {
		names = append(names, tool.Name)
	}
	want := []string{
		agentcapabilities.PulseQueryToolName,
		agentcapabilities.PulseDockerToolName,
		agentcapabilities.PulseReadToolName,
		agentcapabilities.PatrolActionCapabilitiesToolName,
		agentcapabilities.PatrolProposeActionToolName,
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("Docker investigation tools = %v, want %v", names, want)
	}

	unchanged, err := restrictInvestigationProviderToolsForResourceType(providerTools, "future-resource-kind")
	if err != nil {
		t.Fatalf("unknown resource type: %v", err)
	}
	if !reflect.DeepEqual(unchanged, providerTools) {
		t.Fatalf("unknown resource type changed governed profile: %v", unchanged)
	}
	unchanged[0].Name = "mutated"
	if providerTools[0].Name == "mutated" {
		t.Fatal("unknown-type fallback aliased the provider manifest")
	}
}

func TestGuestInvestigationProjectionRetainsBackupTool(t *testing.T) {
	t.Parallel()
	providerTools := []providers.Tool{
		{Name: agentcapabilities.PulseQueryToolName},
		{Name: agentcapabilities.PulseMetricsToolName},
		{Name: agentcapabilities.PulseStorageToolName},
		{Name: agentcapabilities.PulseDockerToolName},
		{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
		{Name: agentcapabilities.PatrolProposeActionToolName},
	}
	filtered, err := restrictInvestigationProviderToolsForResourceType(providerTools, "vm")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tool := range filtered {
		found = found || tool.Name == agentcapabilities.PulseStorageToolName
		if tool.Name == agentcapabilities.PulseDockerToolName {
			t.Fatal("guest backup evidence should not expose unrelated platform tools")
		}
	}
	if !found {
		t.Fatal("investigation filtered out collected backup evidence")
	}
}

func TestRestrictInvestigationProviderToolsAllowsUnavailableOptionalDeepRead(t *testing.T) {
	t.Parallel()
	providerTools := []providers.Tool{
		{Name: agentcapabilities.PulseQueryToolName},
		{Name: agentcapabilities.PulseMetricsToolName},
		{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
		{Name: agentcapabilities.PatrolProposeActionToolName},
	}
	filtered, err := restrictInvestigationProviderToolsForResourceType(providerTools, "vm")
	if err != nil {
		t.Fatalf("restrict VM investigation without agent deep-read adapter: %v", err)
	}
	var names []string
	for _, tool := range filtered {
		names = append(names, tool.Name)
	}
	want := []string{
		agentcapabilities.PulseQueryToolName,
		agentcapabilities.PulseMetricsToolName,
		agentcapabilities.PatrolActionCapabilitiesToolName,
		agentcapabilities.PatrolProposeActionToolName,
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("VM investigation tools = %v, want %v", names, want)
	}
}

func TestRestrictInvestigationProviderToolsRequiresEvidenceAndProposalBoundary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		resourceType string
		tools        []providers.Tool
		want         string
	}{
		{
			name:         "known type missing proposal sink",
			resourceType: "vm",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseQueryToolName},
				{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
			},
			want: agentcapabilities.PatrolProposeActionToolName,
		},
		{
			name:         "known type missing capability lookup",
			resourceType: "vm",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseQueryToolName},
				{Name: agentcapabilities.PatrolProposeActionToolName},
			},
			want: agentcapabilities.PatrolActionCapabilitiesToolName,
		},
		{
			name:         "known type missing evidence",
			resourceType: "vm",
			tools: []providers.Tool{
				{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
				{Name: agentcapabilities.PatrolProposeActionToolName},
			},
			want: "no evidence tool",
		},
		{
			name:         "unknown type missing proposal sink",
			resourceType: "future-resource-kind",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseKnowledgeToolName},
				{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
			},
			want: agentcapabilities.PatrolProposeActionToolName,
		},
		{
			name:         "empty type missing proposal sink",
			resourceType: "",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseKnowledgeToolName},
				{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
			},
			want: agentcapabilities.PatrolProposeActionToolName,
		},
		{
			name:         "unknown type missing capability lookup",
			resourceType: "future-resource-kind",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseKnowledgeToolName},
				{Name: agentcapabilities.PatrolProposeActionToolName},
			},
			want: agentcapabilities.PatrolActionCapabilitiesToolName,
		},
		{
			name:         "unknown type has only derived context",
			resourceType: "future-resource-kind",
			tools: []providers.Tool{
				{Name: agentcapabilities.PulseAlertsToolName},
				{Name: agentcapabilities.PulseKnowledgeToolName},
				{Name: agentcapabilities.PulseSummarizeToolName},
				{Name: agentcapabilities.PatrolGetFindingsToolName},
				{Name: agentcapabilities.PatrolActionCapabilitiesToolName},
				{Name: agentcapabilities.PatrolProposeActionToolName},
			},
			want: "no evidence tool",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := restrictInvestigationProviderToolsForResourceType(tc.tools, tc.resourceType); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFilterToolsForPatrol_ConfigFlags(t *testing.T) {
	t.Parallel()
	svc := &Service{
		cfg: &config.AIConfig{
			PatrolAnalyzeDocker:  false,
			PatrolAnalyzeStorage: false,
		},
	}

	tools := []providers.Tool{
		{Name: "pulse_query"},
		{Name: "pulse_alerts"},
		{Name: "patrol_get_findings"},
		{Name: "pulse_docker"},
		{Name: "pulse_storage"},
		{Name: "pulse_kubernetes"},
		{Name: "pulse_pmg"},
	}

	filtered := svc.filterToolsForPatrol(tools)

	if hasToolName(filtered, "pulse_docker") {
		t.Fatalf("expected pulse_docker to be excluded when PatrolAnalyzeDocker=false")
	}
	if hasToolName(filtered, "pulse_storage") {
		t.Fatalf("expected pulse_storage to be excluded when PatrolAnalyzeStorage=false")
	}
	if !hasToolName(filtered, "pulse_kubernetes") {
		t.Fatalf("expected pulse_kubernetes to be included for patrol")
	}
	if !hasToolName(filtered, "pulse_pmg") {
		t.Fatalf("expected pulse_pmg to be included for patrol")
	}
	if !hasToolName(filtered, "pulse_query") {
		t.Fatalf("expected pulse_query to remain included")
	}
	if hasToolName(filtered, "pulse_alerts") {
		t.Fatalf("expected interactive pulse_alerts to be excluded from the Patrol manifest")
	}
	if !hasToolName(filtered, "patrol_get_findings") {
		t.Fatalf("expected canonical patrol_get_findings to remain included")
	}
}

func TestFilterToolsForPatrol_DockerDisabled(t *testing.T) {
	t.Parallel()
	svc := &Service{
		cfg: &config.AIConfig{
			PatrolAnalyzeDocker:  false,
			PatrolAnalyzeStorage: true,
		},
	}
	tools := []providers.Tool{
		{Name: "pulse_query"},
		{Name: "pulse_alerts"},
		{Name: "patrol_get_findings"},
		{Name: "pulse_docker"},
		{Name: "pulse_storage"},
	}

	filtered := svc.filterToolsForPatrol(tools)

	if hasToolName(filtered, "pulse_docker") {
		t.Fatalf("expected pulse_docker to be excluded")
	}
	if !hasToolName(filtered, "pulse_storage") {
		t.Fatalf("expected pulse_storage to remain included")
	}
}

func TestFilterToolsForPatrol_StorageDisabled(t *testing.T) {
	t.Parallel()
	svc := &Service{
		cfg: &config.AIConfig{
			PatrolAnalyzeDocker:  true,
			PatrolAnalyzeStorage: false,
		},
	}
	tools := []providers.Tool{
		{Name: "pulse_query"},
		{Name: "pulse_docker"},
		{Name: "pulse_storage"},
	}

	filtered := svc.filterToolsForPatrol(tools)

	if hasToolName(filtered, "pulse_storage") {
		t.Fatalf("expected pulse_storage to be excluded")
	}
	if !hasToolName(filtered, "pulse_docker") {
		t.Fatalf("expected pulse_docker to remain included")
	}
}

func TestFilterToolsForPatrol_AllEnabled(t *testing.T) {
	t.Parallel()
	svc := &Service{
		cfg: &config.AIConfig{
			PatrolAnalyzeDocker:  true,
			PatrolAnalyzeStorage: true,
		},
	}
	tools := []providers.Tool{
		{Name: "pulse_query"},
		{Name: "pulse_alerts"},
		{Name: "patrol_get_findings"},
		{Name: "pulse_docker"},
		{Name: "pulse_storage"},
		{Name: "pulse_kubernetes"},
		{Name: "pulse_pmg"},
	}

	filtered := svc.filterToolsForPatrol(tools)

	for _, name := range []string{"pulse_query", "patrol_get_findings", "pulse_docker", "pulse_storage", "pulse_kubernetes", "pulse_pmg"} {
		if !hasToolName(filtered, name) {
			t.Fatalf("expected %s to be included", name)
		}
	}
	if hasToolName(filtered, "pulse_alerts") {
		t.Fatalf("expected pulse_alerts to remain Assistant-only when every Patrol subsystem is enabled")
	}
}

func hasToolName(tools []providers.Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func toolNamesOf(manifest []providers.Tool) []string {
	names := make([]string, len(manifest))
	for i, tool := range manifest {
		names[i] = tool.Name
	}
	return names
}

func assertSubsequenceOrder(t *testing.T, full []providers.Tool, filtered []providers.Tool) {
	t.Helper()
	pos := make(map[string]int, len(full))
	for i, tool := range full {
		pos[tool.Name] = i
	}
	last := -1
	for _, tool := range filtered {
		idx, ok := pos[tool.Name]
		if !ok {
			t.Fatalf("filtered manifest introduced unknown tool %q", tool.Name)
		}
		if idx <= last {
			t.Fatalf("filtered manifest reordered tools: %v", toolNamesOf(filtered))
		}
		last = idx
	}
}

func TestToolsForExecutor_PatrolCapabilityScoping(t *testing.T) {
	t.Parallel()
	cfg := &config.AIConfig{
		PatrolAnalyzeDocker:  true,
		PatrolAnalyzeStorage: true,
	}

	t.Run("plain Proxmox estate drops docker, k8s, pmg while keeping storage in deterministic order", func(t *testing.T) {
		reg := unifiedresources.NewRegistry(nil)
		reg.IngestSnapshot(models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
		})
		svc := NewService(Config{AIConfig: cfg, ReadState: reg})
		exec := svc.executor.Clone()
		exec.ApplyExecutionProfile(tools.ProfilePatrolDetection)

		raw := exec.AssistantProviderTools(agentcapabilities.AssistantProviderToolOptions{})
		got := svc.toolsForExecutor(exec, false)
		assertSubsequenceOrder(t, raw, got)

		if !hasToolName(got, agentcapabilities.PulseStorageToolName) {
			t.Fatalf("plain Proxmox estate must retain pulse_storage: %v", toolNamesOf(got))
		}
		for _, dropped := range []string{
			agentcapabilities.PulseAlertsToolName,
			agentcapabilities.PulseDockerToolName,
			agentcapabilities.PulseKubernetesToolName,
			agentcapabilities.PulsePMGToolName,
		} {
			if hasToolName(got, dropped) {
				t.Fatalf("plain Proxmox estate should omit %s: %v", dropped, toolNamesOf(got))
			}
		}
	})

	t.Run("configured-but-disconnected PMG keeps pulse_pmg on populated Proxmox estate", func(t *testing.T) {
		reg := unifiedresources.NewRegistry(nil)
		reg.IngestSnapshot(models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
		})
		svc := NewService(Config{
			AIConfig:  cfg,
			ReadState: reg,
			ConfiguredIntegrations: func() tools.ConfiguredIntegrations {
				return tools.ConfiguredIntegrations{Proxmox: true, PMG: true}
			},
		})
		exec := svc.executor.Clone()
		exec.ApplyExecutionProfile(tools.ProfilePatrolDetection)

		got := svc.toolsForExecutor(exec, false)
		if !hasToolName(got, agentcapabilities.PulsePMGToolName) {
			t.Fatalf("configured-but-disconnected PMG must retain pulse_pmg: %v", toolNamesOf(got))
		}
		if !hasToolName(got, agentcapabilities.PulseStorageToolName) {
			t.Fatalf("Proxmox estate must retain pulse_storage: %v", toolNamesOf(got))
		}
		if hasToolName(got, agentcapabilities.PulseKubernetesToolName) || hasToolName(got, agentcapabilities.PulseDockerToolName) {
			t.Fatalf("unconfigured Docker/K8s should remain omitted: %v", toolNamesOf(got))
		}
	})

	t.Run("explicit PatrolAnalyzeStorage=false still omits pulse_storage on Proxmox estate", func(t *testing.T) {
		reg := unifiedresources.NewRegistry(nil)
		reg.IngestSnapshot(models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
		})
		svc := NewService(Config{
			AIConfig: &config.AIConfig{
				PatrolAnalyzeDocker:  false,
				PatrolAnalyzeStorage: false,
			},
			ReadState: reg,
		})
		exec := svc.executor.Clone()
		exec.ApplyExecutionProfile(tools.ProfilePatrolDetection)

		got := svc.toolsForExecutor(exec, false)
		if hasToolName(got, agentcapabilities.PulseStorageToolName) {
			t.Fatalf("PatrolAnalyzeStorage=false must omit pulse_storage even on Proxmox: %v", toolNamesOf(got))
		}
	})

	t.Run("Docker-only estate drops k8s, pmg, and storage for both detection and investigation", func(t *testing.T) {
		reg := unifiedresources.NewRegistry(nil)
		reg.IngestSnapshot(models.StateSnapshot{
			DockerHosts: []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
		})
		svc := NewService(Config{AIConfig: cfg, ReadState: reg})

		for _, profile := range []tools.ExecutionProfile{tools.ProfilePatrolDetection, tools.ProfilePatrolInvestigation} {
			exec := svc.executor.Clone()
			exec.ApplyExecutionProfile(profile)
			raw := exec.AssistantProviderTools(agentcapabilities.AssistantProviderToolOptions{})
			got := svc.toolsForExecutor(exec, false)
			assertSubsequenceOrder(t, raw, got)
			if !hasToolName(got, agentcapabilities.PulseDockerToolName) {
				t.Fatalf("profile %v dropped pulse_docker on Docker estate: %v", profile, toolNamesOf(got))
			}
			for _, dropped := range []string{
				agentcapabilities.PulseKubernetesToolName,
				agentcapabilities.PulsePMGToolName,
				agentcapabilities.PulseStorageToolName,
			} {
				if hasToolName(got, dropped) {
					t.Fatalf("profile %v exposed unused %s on Docker-only estate: %v", profile, dropped, toolNamesOf(got))
				}
			}
		}
	})

	t.Run("unpopulated estate fails open and keeps all enabled Patrol tools", func(t *testing.T) {
		emptyReg := unifiedresources.NewRegistry(nil)
		svc := NewService(Config{AIConfig: cfg, ReadState: emptyReg})
		exec := svc.executor.Clone()
		exec.ApplyExecutionProfile(tools.ProfilePatrolDetection)

		got := svc.toolsForExecutor(exec, false)
		for _, want := range []string{
			agentcapabilities.PulseDockerToolName,
			agentcapabilities.PulseStorageToolName,
			agentcapabilities.PulseKubernetesToolName,
			agentcapabilities.PulsePMGToolName,
		} {
			if !hasToolName(got, want) {
				t.Fatalf("unpopulated estate must fail open and retain %s: %v", want, toolNamesOf(got))
			}
		}
	})
}

func TestToolsForExecutor_PatrolBeforeAfterMeasurement(t *testing.T) {
	t.Parallel()
	cfg := &config.AIConfig{
		PatrolAnalyzeDocker:  true,
		PatrolAnalyzeStorage: true,
	}
	measure := func(manifest []providers.Tool) (bytes int, tokens int) {
		for _, tool := range manifest {
			raw, err := json.Marshal(tool)
			if err != nil {
				t.Fatalf("marshal %s: %v", tool.Name, err)
			}
			bytes += len(raw)
		}
		return bytes, int(math.Ceil(float64(bytes) / 4.0))
	}

	estates := []struct {
		name string
		snap models.StateSnapshot
	}{
		{
			name: "plain-proxmox",
			snap: models.StateSnapshot{
				Nodes: []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
				VMs:   []models.VM{{ID: "vm-100", VMID: 100, Name: "app", Node: "pve1", Status: "running"}},
			},
		},
		{
			name: "docker-only",
			snap: models.StateSnapshot{
				DockerHosts: []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
			},
		},
		{
			name: "mixed-full",
			snap: models.StateSnapshot{
				Nodes:              []models.Node{{ID: "node-1", Name: "pve1", Status: "online"}},
				DockerHosts:        []models.DockerHost{{ID: "docker-1", Hostname: "lab", Status: "online"}},
				KubernetesClusters: []models.KubernetesCluster{{ID: "k8s-1", Name: "k3s"}},
				PMGInstances:       []models.PMGInstance{{ID: "pmg-1", Name: "pmg1"}},
			},
		},
	}

	for _, estate := range estates {
		reg := unifiedresources.NewRegistry(nil)
		reg.IngestSnapshot(estate.snap)
		svc := NewService(Config{AIConfig: cfg, ReadState: reg})
		exec := svc.executor.Clone()
		exec.ApplyExecutionProfile(tools.ProfilePatrolDetection)

		raw := exec.AssistantProviderTools(agentcapabilities.AssistantProviderToolOptions{})
		before := svc.filterToolsForPatrol(raw)
		after := svc.toolsForExecutor(exec, false)

		beforeBytes, beforeTokens := measure(before)
		afterBytes, afterTokens := measure(after)
		savedTokens := beforeTokens - afterTokens
		const monthlyTurns = int64(4 * 30 * 3) // 6h cadence * 30d * 3 turns/run
		beforeUSD, _, _ := cost.EstimateUSD("anthropic", "claude-sonnet-4-6", int64(beforeTokens)*monthlyTurns, 0)
		afterUSD, _, _ := cost.EstimateUSD("anthropic", "claude-sonnet-4-6", int64(afterTokens)*monthlyTurns, 0)
		t.Logf("%-14s tools=%d->%d bytes=%d->%d tokens=%d->%d saved=%d (%.1f%%) 360-turn-sonnet=$%.4f->$%.4f",
			estate.name, len(before), len(after), beforeBytes, afterBytes, beforeTokens, afterTokens,
			savedTokens, float64(savedTokens)*100.0/float64(beforeTokens), beforeUSD, afterUSD)
		if estate.name != "mixed-full" && savedTokens <= 0 {
			t.Fatalf("%s expected positive token savings, got before=%d after=%d", estate.name, beforeTokens, afterTokens)
		}
		if estate.name == "mixed-full" && savedTokens != 0 {
			t.Fatalf("mixed-full estate should keep all tools unchanged, got saved=%d", savedTokens)
		}
	}
}
