import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@solidjs/testing-library';
import { createRoot, createSignal } from 'solid-js';
import { NodesAPI } from '@/api/nodes';
import type { NodeConfigWithStatus } from '@/types/nodes';
import { useInfrastructureConfiguredNodesState } from '../useInfrastructureConfiguredNodesState';

vi.mock('@/api/nodes', () => ({ NodesAPI: { updateNode: vi.fn(), getNodes: vi.fn() } }));
vi.mock('@/hooks/useUnifiedResources', () => ({
  useUnifiedResources: () => ({ resources: () => [], aggregations: () => null }),
}));
import type { ConnectedInfrastructureItem } from '@/types/api';
import type { UnifiedAgentRow } from '../infrastructureOperationsModel';
import infrastructureInstallerSectionSource from '../InfrastructureInstallerSection.tsx?raw';
import infrastructureOperationsModelSource from '../infrastructureOperationsModel.tsx?raw';
import useInfrastructureConfiguredNodesStateSource from '../useInfrastructureConfiguredNodesState.ts?raw';
import useInfrastructureInstallStateSource from '../useInfrastructureInstallState.tsx?raw';
import { resolveAgentCommandPlatform } from '@/utils/agentInstallCommand';
import { FailureLogsInstallOption } from '../InfrastructureInstallerSection';
import {
  getInstallerOptionArgs,
  getPowerShellInstallerOptionEnv,
} from '../useInfrastructureInstallState';
import {
  INSTALL_PROFILE_OPTIONS,
  buildCommandsByPlatform,
  getCapabilityManagementPath,
  getCapabilitySurfaceLabel,
  getPlatformConnectionsViewForCapability,
  hasMachineInstallActions,
  getPowerShellInstallProfileEnvFromFlags,
  getStopMonitoringScopeLabel,
  rowFromConnectedInfrastructureItem,
} from '../infrastructureOperationsModel';

describe('infrastructure operations model', () => {
  it('keeps the complete optional signing settings wrappable without changing their values', () => {
    const note = infrastructureInstallerSectionSource
      .split('Config signing (optional)')[1]
      .split('</div>')[0];
    for (const value of [
      'PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED=true',
      'PULSE_AGENT_CONFIG_SIGNING_KEY',
      'PULSE_AGENT_CONFIG_PUBLIC_KEYS',
    ]) {
      expect(note).toContain(`<code class="wrap-anywhere">${value}</code>`);
    }
  });

  it('offers the existing private-file alternative on Linux/NAS and FreeBSD only when supplied', () => {
    const cards = buildCommandsByPlatform('prompt-command', 'windows', 'file-command');
    for (const platform of ['linux', 'freebsd'] as const) {
      expect(cards[platform].snippets.map((snippet) => snippet.command)).toEqual([
        'prompt-command',
        'file-command',
      ]);
      expect(cards[platform].snippets[1].label).toBe(
        'Install from a private token file (no terminal)',
      );
    }
    const tokenless = buildCommandsByPlatform('no-token', 'windows');
    expect(tokenless.windows.snippets).toHaveLength(1);
    expect(tokenless.linux.snippets).toHaveLength(1);
    expect(tokenless.freebsd.snippets).toHaveLength(1);
    // Do not silently point a macOS administrator at Linux's /root path.
    expect(cards.macos.snippets).toHaveLength(1);
  });
  it('builds unified rows from connected infrastructure surfaces', () => {
    const item: ConnectedInfrastructureItem = {
      id: 'agent-1',
      name: 'node-a',
      hostname: 'node-a.internal',
      status: 'active',
      linkedVmId: '101',
      scopeAgentId: 'agent-1',
      surfaces: [
        {
          id: 'surface-agent',
          kind: 'agent',
          label: 'Host telemetry',
          detail: 'Pulse is receiving host telemetry.',
          controlId: 'agent-1',
          action: 'stop-monitoring',
          idLabel: 'Agent ID',
          idValue: 'agent-1',
        },
        {
          id: 'surface-pbs',
          kind: 'pbs',
          label: 'PBS data',
          detail: 'Pulse is receiving PBS telemetry.',
          controlId: 'pbs-1',
          action: 'stop-monitoring',
          idLabel: 'PBS node ID',
          idValue: 'pbs-1',
        },
      ],
    };

    const row = rowFromConnectedInfrastructureItem(item, {
      label: 'Default',
      detail: 'Auto-detect',
      category: 'default',
    });

    expect(row.rowKey).toBe('agent-agent-1');
    expect(row.capabilities).toEqual(['agent', 'pbs']);
    expect(row.installFlags).toEqual(['--enable-proxmox', '--proxmox-type pbs']);
    expect(row.linkedVmId).toBe('101');
    expect(row.searchText).toContain('node-a.internal');
  });

  it('keeps host-managed stop monitoring scoped to the full host surface set', () => {
    const row: UnifiedAgentRow = {
      rowKey: 'agent-agent-1',
      id: 'agent-1',
      name: 'node-a',
      hostname: 'node-a.internal',
      capabilities: ['agent', 'docker', 'pbs'],
      status: 'active',
      upgradePlatform: 'linux',
      scope: {
        label: 'Default',
        detail: 'Auto-detect',
        category: 'default',
      },
      installFlags: ['--enable-docker', '--enable-proxmox', '--proxmox-type pbs'],
      searchText: 'node-a node-a.internal agent-1',
      surfaces: [
        {
          key: 'agent',
          kind: 'agent',
          label: 'Host telemetry',
          detail: 'Pulse is receiving host telemetry.',
          action: 'stop-monitoring',
        },
        {
          key: 'docker',
          kind: 'docker',
          label: 'Docker runtime data',
          detail: 'Pulse is receiving Docker telemetry.',
          action: 'stop-monitoring',
        },
        {
          key: 'pbs',
          kind: 'pbs',
          label: 'PBS data',
          detail: 'Pulse is receiving PBS telemetry.',
          action: 'stop-monitoring',
        },
      ],
    };

    expect(getStopMonitoringScopeLabel(row)).toBe('Host telemetry and Docker runtime data');
  });

  it('treats truenas surfaces as platform-managed items instead of machine installs', () => {
    const item: ConnectedInfrastructureItem = {
      id: 'truenas-main',
      name: 'Tower NAS',
      hostname: 'truenas.local',
      status: 'active',
      version: '25.04.0',
      surfaces: [
        {
          id: 'truenas:truenas.local',
          kind: 'truenas',
          label: 'TrueNAS data',
          detail:
            'System, storage, app, and recovery telemetry polled through the configured TrueNAS connection.',
          idLabel: 'Hostname',
          idValue: 'truenas.local',
        },
      ],
    };

    const row = rowFromConnectedInfrastructureItem(item, {
      label: 'N/A',
      detail: '',
      category: 'na',
    });

    expect(row.capabilities).toEqual(['truenas']);
    expect(row.installFlags).toEqual([]);
    expect(hasMachineInstallActions(row)).toBe(false);
    expect(getCapabilityManagementPath('truenas')).toBe('/settings/infrastructure');
  });

  it('treats availability probes as agentless platform-managed items', () => {
    const item: ConnectedInfrastructureItem = {
      id: 'availability:energy-meter',
      name: 'Energy meter',
      hostname: '192.0.2.44',
      status: 'active',
      surfaces: [
        {
          id: 'availability:energy-meter',
          kind: 'availability',
          label: 'Availability data',
          detail: 'Pulse is checking this network endpoint with an agentless probe.',
          idLabel: 'Target ID',
          idValue: 'energy-meter',
        },
      ],
    };

    const row = rowFromConnectedInfrastructureItem(item, {
      label: 'N/A',
      detail: '',
      category: 'na',
    });

    expect(row.capabilities).toEqual(['availability']);
    expect(row.installFlags).toEqual([]);
    expect(hasMachineInstallActions(row)).toBe(false);
    expect(getCapabilitySurfaceLabel('availability')).toBe('Availability data');
    expect(getCapabilityManagementPath('availability')).toBe('/settings/monitoring/availability');
    expect(getCapabilityManagementPath('proxmox')).toBe('/settings/infrastructure');
    expect(getCapabilityManagementPath('pbs')).toBe('/settings/infrastructure');
    expect(getCapabilityManagementPath('pmg')).toBe('/settings/infrastructure');
    expect(getCapabilityManagementPath('truenas')).toBe('/settings/infrastructure');
    expect(getPlatformConnectionsViewForCapability('availability')).toBeNull();
  });

  it('maps install-profile flags into PowerShell installer env assignments', () => {
    expect(
      getPowerShellInstallProfileEnvFromFlags([
        '--enable-docker',
        '--disable-host',
        '--enable-proxmox',
        '--proxmox-type',
        'pbs',
      ]),
    ).toEqual([
      '$env:PULSE_ENABLE_DOCKER="true"',
      '$env:PULSE_ENABLE_HOST="false"',
      '$env:PULSE_ENABLE_PROXMOX="true"',
      '$env:PULSE_PROXMOX_TYPE="pbs"',
    ]);
  });

  it('keeps api-backed TrueNAS out of the host install profile list', () => {
    expect(INSTALL_PROFILE_OPTIONS.map((option) => option.value)).not.toContain('truenas');
  });

  it('keeps the recommended auto profile aligned with unpinned Proxmox detection', () => {
    const autoProfile = INSTALL_PROFILE_OPTIONS.find((option) => option.value === 'auto');

    expect(autoProfile).toBeDefined();
    expect(autoProfile?.flags).toEqual([]);
    expect(autoProfile?.description).toContain('recommended low-overhead per-machine install path');
    expect(autoProfile?.description).toContain('leaves the type unpinned');
    expect(autoProfile?.description).toContain('every detected PVE / PBS service');
  });

  it('keeps generic host onboarding explicit about the API-first Proxmox path', () => {
    expect(infrastructureInstallerSectionSource).toContain(
      'Adding Proxmox? Start with the API connection.',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'No root agent is required for normal platform inventory and metrics',
    );
    // A shipped docs link the operator clicks from this copy.
    expect(infrastructureInstallerSectionSource).toContain('/docs/PRODUCTION_SECURITY');
  });

  it('keeps the Docker install profile aligned with the shared Docker and Podman label', () => {
    const dockerProfile = INSTALL_PROFILE_OPTIONS.find((option) => option.value === 'docker');

    expect(dockerProfile).toBeDefined();
    expect(dockerProfile?.label).toBe('Docker / Podman runtime');
    expect(dockerProfile?.description).toBe(
      'Force Docker / Podman monitoring when automatic detection is restricted, while keeping host telemetry enabled.',
    );
    expect(dockerProfile?.flags).toEqual(['--enable-docker']);
    expect(dockerProfile?.description).not.toContain('container runtime');
  });

  it('keeps Proxmox node profiles explicit about per-node telemetry coverage', () => {
    const pveProfile = INSTALL_PROFILE_OPTIONS.find((option) => option.value === 'proxmox-pve');
    const pbsProfile = INSTALL_PROFILE_OPTIONS.find((option) => option.value === 'proxmox-pbs');

    expect(pveProfile?.description).toContain('each cluster member');
    expect(pveProfile?.description).toContain('SMART data');
    expect(pbsProfile?.description).toContain('local host telemetry');
  });

  it('keeps the embedded installer section on the canonical host-install framing', () => {
    expect(infrastructureInstallerSectionSource).toContain('Install on Unraid');
    expect(infrastructureInstallerSectionSource).toContain('Run on Unraid');
    expect(infrastructureInstallerSectionSource).toContain('Install for Docker / Podman');
    expect(infrastructureInstallerSectionSource).toContain('Docker inside Proxmox LXCs');
    expect(infrastructureInstallerSectionSource).toContain(
      'PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true',
    );
    expect(infrastructureInstallerSectionSource).toMatch(
      /bounded[\s\S]{0,20}?<code>pct exec<\/code>/,
    );
    expect(infrastructureInstallerSectionSource).toContain('Install on a Kubernetes node');
    expect(infrastructureInstallerSectionSource).toContain('Generate install token');
    expect(infrastructureInstallerSectionSource).toContain('Generate token');
    expect(infrastructureInstallerSectionSource).toContain('Show token only');
    expect(infrastructureInstallerSectionSource).toContain(
      'This is the Pulse Agent handoff from first-run setup inside Add infrastructure.',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'Pulse Agent is a low-overhead background service.',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'API-backed platforms such as Proxmox start under Platform connections.',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'Use Availability checks for ping-only or agentless device monitoring.',
    );
    expect(infrastructureInstallerSectionSource).toContain('checks this Pulse URL and');
    expect(infrastructureInstallerSectionSource).toContain('before reading a Unix token');
    expect(infrastructureInstallerSectionSource).toContain(
      'For Proxmox, start with a dedicated read-only or narrowly scoped API token',
    );
    expect(infrastructureInstallerSectionSource).toContain('host-local');
    expect(infrastructureInstallerSectionSource).toContain('augmentation.');
    expect(infrastructureInstallerSectionSource).toContain('Installation commands');
    expect(infrastructureInstallerSectionSource).toContain(
      'Generate an install token first. Then copy the command for the target host and',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'follow its credential-entry instructions.',
    );
    expect(infrastructureInstallerSectionSource).toContain(
      'commands keep it separate: copy the command first, then use Show token only.',
    );
    expect(infrastructureOperationsModelSource).toContain(
      'preflights this Pulse URL, verifies the matching agent binary is available',
    );
    expect(infrastructureOperationsModelSource).toContain(
      'verifies the matching Windows agent binary is available',
    );
    expect(infrastructureOperationsModelSource).toContain('It does not work in Command Prompt.');
    expect(infrastructureOperationsModelSource).toContain('macOS may ask for your');
    expect(infrastructureOperationsModelSource).toContain('admin password');
  });

  it('keeps first-host completion handoff on Infrastructure instead of the retired dashboard', () => {
    expect(infrastructureInstallerSectionSource).toContain('Open infrastructure');
  });

  it('only auto-creates setup handoff install tokens on installer routes', async () => {
    const installStateSource = await import('../useInfrastructureInstallState.tsx?raw').then(
      (mod) => (mod as { default: string }).default,
    );

    expect(installStateSource).toContain('const SETUP_HANDOFF_INSTALL_STEPS');
    expect(installStateSource).toContain(
      'deriveAddStepFromLocation(location.pathname, location.search)',
    );
    expect(installStateSource).toContain('setupHandoffInstallStepActive() &&');
  });

  it('keeps setup-handoff token cleanup from masking API failures', () => {
    expect(useInfrastructureInstallStateSource).toContain(
      [
        '} finally {',
        '      if (!disposed) {',
        '        setIsGeneratingToken(false);',
        "        if (source === 'setup_handoff') {",
        '          setSetupHandoffAutoTokenPending(false);',
        '        }',
        '      }',
        '    }',
      ].join('\n'),
    );
    expect(useInfrastructureInstallStateSource).not.toMatch(
      /finally \{[\s\S]*?if \(disposed\) \{[\s\S]*?return;/,
    );
  });

  it('mirrors saved cluster member overrides onto cached node config', () => {
    // Both cluster override collections are write-only PUT fields. The nodes
    // cache must apply them to clusterEndpoints instead of spreading either
    // raw payload key onto config state.
    expect(useInfrastructureConfiguredNodesStateSource).toContain(
      'clusterNodeDisplayNameOverrides,',
    );
    expect(useInfrastructureConfiguredNodesStateSource).toContain(
      'applyClusterEndpointOverridesLocally(',
    );
    expect(useInfrastructureConfiguredNodesStateSource).toContain(
      'applyClusterNodeDisplayNamesLocally(',
    );
    expect(useInfrastructureConfiguredNodesStateSource).toContain(
      'clusterNodeDisplayNameOverrides?: ClusterNodeDisplayNameOverridePayload[]',
    );
    expect(useInfrastructureConfiguredNodesStateSource).not.toContain('...nodeData,');
  });

  it('keeps the retained settings state off the full-estate resource list', () => {
    expect(useInfrastructureConfiguredNodesStateSource).toContain("query: 'type=agent'");
    expect(useInfrastructureConfiguredNodesStateSource).toContain(
      "cacheKey: 'settings-configured-nodes'",
    );
    expect(useInfrastructureConfiguredNodesStateSource).toContain('aggregations()?.byType[type]');
    expect(useInfrastructureConfiguredNodesStateSource).not.toContain('useResources');
  });

  it('delegates install-token scopes to the server mint endpoint', () => {
    // The server decides scopes from the command-execution choice at mint
    // time (#1586); the frontend must not compose install-token scope lists.
    expect(useInfrastructureInstallStateSource).toContain('createHostAgentInstallToken');
    expect(useInfrastructureInstallStateSource).toContain('enableCommands: withCommands');
    expect(useInfrastructureInstallStateSource).not.toContain('SecurityAPI.createToken');
    expect(useInfrastructureInstallStateSource).not.toContain('AGENT_EXEC_SCOPE');
    expect(useInfrastructureInstallStateSource).not.toContain('AGENT_REPORT_SCOPE');
  });

  it('keeps install token scope and rendered command options atomic', () => {
    const lockIndex = useInfrastructureInstallStateSource.indexOf('setCurrentToken(null);');
    const replacementIndex = useInfrastructureInstallStateSource.indexOf(
      'generateInstallToken(source, { notifySuccess: false })',
    );

    expect(lockIndex).toBeGreaterThan(-1);
    expect(replacementIndex).toBeGreaterThan(lockIndex);
    expect(useInfrastructureInstallStateSource).toContain(
      'setEnableCommands(previousEnableCommands);',
    );
    expect(useInfrastructureInstallStateSource).toContain('setCurrentToken(supersededToken);');
    expect(useInfrastructureInstallStateSource).not.toContain('SecurityAPI.deleteToken');
    expect(infrastructureInstallerSectionSource).toContain('disabled={state.isGeneratingToken()}');
    expect(infrastructureInstallerSectionSource.replace(/\s+/g, ' ')).toContain(
      'does not reconfigure an installed agent',
    );
    expect(infrastructureInstallerSectionSource.replace(/\s+/g, ' ')).toContain(
      'Earlier tokens remain valid.',
    );
  });

  it('pins the existing agent identity in the Unix credential repair command', async () => {
    const operationsStateSource = await import('../useInfrastructureOperationsState?raw').then(
      (mod) => (mod as { default: string }).default,
    );
    const repairStart = operationsStateSource.indexOf('if (replaceCredential) {');
    expect(repairStart).toBeGreaterThanOrEqual(0);
    const repairEnd = operationsStateSource.indexOf('buildUnixAgentInstallCommand({', repairStart);
    expect(repairEnd).toBeGreaterThan(repairStart);
    const repairBranch = operationsStateSource.slice(repairStart, repairEnd);
    // A repair reinstall without the identity can register a fresh suffixed
    // agent for the same machine instead of converging. Refs discussion #1748.
    expect(repairBranch).toContain('--agent-id ${shellQuoteArg(agentId)}');
    expect(repairBranch).toContain('--hostname ${shellQuoteArg(hostname)}');
  });

  it('keeps stale Unix agent update commands on the saved-state update path', async () => {
    const operationsStateSource = await import('../useInfrastructureOperationsState?raw').then(
      (mod) => (mod as { default: string }).default,
    );
    const agentUpgradeStart = operationsStateSource.indexOf(
      'const getAgentConnectionUpgradeCommand =',
    );
    const agentUpgradeEnd = operationsStateSource.indexOf(
      'const getAgentConnectionUpgradeCommandRequiresToken',
      agentUpgradeStart,
    );
    expect(agentUpgradeStart).toBeGreaterThanOrEqual(0);
    expect(agentUpgradeEnd).toBeGreaterThan(agentUpgradeStart);
    const agentUpgradeSource = operationsStateSource.slice(agentUpgradeStart, agentUpgradeEnd);
    expect(agentUpgradeSource).toContain("const extraArgs = ['--update', ...installFlags];");
    expect(agentUpgradeSource).toContain('token: replaceCredential ? token : null,');
    expect(agentUpgradeSource).toContain('buildUnixAgentInstallCommand({');
    const requiresTokenEnd = operationsStateSource.indexOf('return {', agentUpgradeEnd);
    expect(requiresTokenEnd).toBeGreaterThan(agentUpgradeEnd);
    const requiresTokenSource = operationsStateSource.slice(agentUpgradeEnd, requiresTokenEnd);
    expect(requiresTokenSource).toContain(
      'platformOverride ?? getConnectionUpgradePlatform(connection)',
    );
    expect(requiresTokenSource).toContain("=== 'windows'");
    expect(requiresTokenSource).toContain('installState.requiresToken()');
    expect(agentUpgradeSource).not.toContain('command += ` --token ${shellQuoteArg(token)}`;');
    // Identity overrides remain inside the explicit credential-replacement branch.
    expect(agentUpgradeSource).toContain('if (replaceCredential) {');
  });

  it('resolves connection upgrade platforms through the shared caption-tolerant resolver', () => {
    // Legacy agents report gopsutil OS captions ("microsoft windows 11 pro"),
    // so the hook must route through resolveAgentCommandPlatform instead of
    // exact-matching platform tokens locally (refs #1555).
    expect(resolveAgentCommandPlatform('microsoft windows 11 pro')).toBe('windows');
    expect(resolveAgentCommandPlatform('linux')).toBe('linux');
  });

  // /api/discover is RequireAdmin + settings:write and Settings mounts this
  // hook for every settings tab, so both the one-shot read and the 30s poller
  // must consult the served infrastructure capability. Without the gate a
  // non-admin session reprinted a warn-level denial every 30 seconds for as
  // long as any settings page stayed open.
  it('gates the discovery read and its poller on the served infrastructure capability', async () => {
    const discoveryStateSource = await import('../useInfrastructureDiscoveryRuntimeState?raw').then(
      (mod) => (mod as { default: string }).default,
    );
    expect(discoveryStateSource).toContain('canReadInfrastructure: Accessor<boolean>');
    // The read guard sits ahead of the fetch...
    expect(discoveryStateSource).toMatch(
      /const loadDiscoveredNodes = async \(\) => \{\s*if \(!canReadInfrastructure\(\)\) \{\s*return;/,
    );
    // ...and the interval is only armed once the capability is granted.
    expect(discoveryStateSource).toMatch(
      /if \(!canReadInfrastructure\(\)\) \{\s*return;\s*\}\s*discoveryInterval = setInterval\(/,
    );
  });

  it('stamps discovery scans with the server clock that their ages are measured from', async () => {
    const source = await import('../useInfrastructureDiscoveryRuntimeState?raw').then(
      (module) => module.default as string,
    );
    expect(source).toContain('lastScanStartedAt: getServerNow()');
    expect(source).not.toContain('Date.now()');
  });
});

describe('configured-node trust readback', () => {
  it('reopens the actual effective server policy without caching the write-only payload', async () => {
    const existing = {
      id: 'pve-0',
      type: 'pve',
      name: 'cluster',
      host: 'https://primary.test:8006',
      status: 'disconnected',
      monitorVMs: false,
      monitorContainers: false,
      monitorStorage: false,
      monitorBackups: false,
      verifySSL: true,
      clusterEndpoints: [],
      user: 'fixture@pve',
      hasPassword: false,
      hasToken: false,
      temperature: undefined,
      monitorPhysicalDisks: false,
    } satisfies NodeConfigWithStatus;
    const returned = {
      ...existing,
      clusterEndpoints: [
        {
          nodeId: 'peer',
          nodeName: 'peer',
          host: 'https://peer.test:8006',
          ip: '',
          online: true,
          lastSeen: '',
          tlsEndpoint: 'https://peer.test:8006',
          fingerprint: 'verified-member',
        },
      ],
    };
    vi.mocked(NodesAPI.updateNode).mockResolvedValueOnce({ success: true });
    vi.mocked(NodesAPI.getNodes).mockResolvedValueOnce([returned]);
    let dispose = () => {};
    const state = createRoot((cleanup) => {
      dispose = cleanup;
      const [saving, setSaving] = createSignal(false);
      return useInfrastructureConfiguredNodesState({
        canReadInfrastructure: () => false,
        temperatureMonitoringEnabled: () => false,
        savingTemperatureSetting: saving,
        setSavingTemperatureSetting: setSaving,
      });
    });
    try {
      const ok = await state.saveNode(
        {
          fingerprint: 'verified-primary',
          clusterEndpointTrustOverrides: [
            { endpoint: 'https://peer.test:8006', fingerprint: 'verified-member' },
          ],
        },
        existing,
      );
      expect(ok).toBe(true);
      expect(NodesAPI.getNodes).toHaveBeenCalledOnce();
      expect(state.nodes()).toEqual([returned]);
      expect(state.nodes()[0]).not.toHaveProperty('clusterEndpointTrustOverrides');
      expect(state.nodes()[0]).toHaveProperty('monitorVMs', false);
    } finally {
      dispose();
    }
  });
});

// Failure logs are a choice the host owner makes when installing. The screen
// offers it, and the copied commands carry it to the installer on each platform.
describe('failure logs install option', () => {
  it('maps the install-screen choices to installer flags and PowerShell environment', () => {
    const off = { enableCommands: false, enableFailureLogs: false };
    const logsOnly = { enableCommands: false, enableFailureLogs: true };
    const both = { enableCommands: true, enableFailureLogs: true };

    expect(getInstallerOptionArgs(['--enable-docker'], off)).toEqual(['--enable-docker']);
    expect(getInstallerOptionArgs([], logsOnly)).toEqual(['--enable-failure-logs']);
    expect(getInstallerOptionArgs(['--enable-docker'], both)).toEqual([
      '--enable-docker',
      '--enable-commands',
      '--enable-failure-logs',
    ]);

    expect(getPowerShellInstallerOptionEnv([], off)).toEqual([]);
    expect(getPowerShellInstallerOptionEnv(['--enable-docker'], logsOnly)).toEqual([
      '$env:PULSE_ENABLE_DOCKER="true"',
      '$env:PULSE_ENABLE_FAILURE_LOGS="true"',
    ]);
    expect(getPowerShellInstallerOptionEnv([], both)).toEqual([
      '$env:PULSE_ENABLE_COMMANDS="true"',
      '$env:PULSE_ENABLE_FAILURE_LOGS="true"',
    ]);
  });

  it('renders the choice as a labelled checkbox that reports what the owner picked', () => {
    const onChange = vi.fn();
    const view = render(() => <FailureLogsInstallOption checked={false} onChange={onChange} />);
    const checkbox = screen.getByRole('checkbox', {
      name: 'Send the last log lines of a failed container',
    });
    expect(checkbox).not.toBeChecked();
    expect(checkbox).toHaveAccessibleDescription(
      /last 30 log lines.*masking can miss some.*--disable-failure-logs/,
    );

    fireEvent.click(checkbox);
    expect(onChange).toHaveBeenCalledWith(true);
    view.unmount();
  });
});
