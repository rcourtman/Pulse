import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render as solidRender, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import type { Resource } from '@/types/resource';
import {
  ResourceDetailDrawer,
  getSpecializedTabAvailabilityMessage,
} from '@/components/Infrastructure/ResourceDetailDrawer';
import { resetAIRuntimeState } from '@/stores/aiRuntimeState';

const render = (...args: Parameters<typeof solidRender>): ReturnType<typeof solidRender> => {
  const result = solidRender(...args);
  const details = result.container.querySelector<HTMLDetailsElement>(
    '[data-testid="resource-technical-details"]',
  );
  if (details) {
    details.open = true;
    fireEvent(details, new Event('toggle'));
  }
  const platformDetails = result.container.querySelector<HTMLDetailsElement>(
    '[data-testid="resource-platform-details"]',
  );
  if (platformDetails) {
    platformDetails.open = true;
    fireEvent(platformDetails, new Event('toggle'));
  }
  return result;
};

const wsState = vi.hoisted(() => ({ pmg: [] as any[] }));
const reconnectSpy = vi.hoisted(() => vi.fn());

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({
    activeAlerts: {},
    state: wsState,
    connected: () => true,
    initialDataReceived: () => true,
    reconnecting: () => false,
    reconnect: reconnectSpy,
  }),
  useDarkMode: () => () => false,
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getFacetBundle: vi.fn().mockResolvedValue({
      capabilities: [],
      relationships: [],
      recentChanges: [],
    }),
  },
}));

vi.mock('@/api/ai', () => ({
  AIAPI: {
    getResourceIntelligence: vi.fn().mockResolvedValue({
      resource_id: 'resource-1',
      health: {
        score: 92,
        grade: 'A',
        trend: 'stable',
        factors: [],
        prediction: 'Stable',
      },
      recent_changes: [
        {
          id: 'change-1',
          observedAt: '2026-03-01T00:00:00Z',
          resourceId: 'resource-1',
          kind: 'config_update',
          sourceType: 'pulse_diff',
          confidence: 'high',
          reason: 'Updated canonical config',
        },
      ],
      dependencies: ['storage-1'],
      dependents: ['vm-child'],
      correlations: [
        {
          source_id: 'storage-1',
          source_name: 'Storage 1',
          source_type: 'storage',
          target_id: 'resource-1',
          target_name: 'Host 1',
          target_type: 'vm',
          event_pattern: 'disk_full -> restart',
          occurrences: 2,
          avg_delay: 125000000000,
          confidence: 0.875,
          last_seen: '2026-03-01T00:15:00Z',
          description: 'Disk pressure often precedes restarts',
        },
      ],
      note_count: 3,
    }),
  },
}));

class ResizeObserverMock {
  constructor(_callback: ResizeObserverCallback) {}
  observe() {}
  unobserve() {}
  disconnect() {}
}

if (typeof globalThis.ResizeObserver === 'undefined') {
  vi.stubGlobal('ResizeObserver', ResizeObserverMock);
}

const baseResource = (overrides: Partial<Resource>): Resource => ({
  id: 'resource-1',
  type: 'agent',
  name: 'host-1',
  displayName: 'host-1',
  platformId: 'host-1',
  platformType: 'agent',
  sourceType: 'hybrid',
  status: 'online',
  lastSeen: Date.now(),
  platformData: { sources: ['agent', 'proxmox'] },
  ...overrides,
});

beforeEach(() => {
  resetAIRuntimeState();
});

afterEach(() => {
  resetAIRuntimeState();
  vi.clearAllMocks();
});

describe('ResourceDetailDrawer runtime and identity cards', () => {
  it('keeps generic Assistant and context-copy actions out of the drawer header', () => {
    const { queryByRole } = render(() => (
      <ResourceDetailDrawer resource={baseResource({ displayName: 'Home Assistant' })} />
    ));

    expect(queryByRole('button', { name: 'Ask Pulse Assistant about Home Assistant' })).toBeNull();
    expect(queryByRole('button', { name: 'Copy Pulse context for Home Assistant' })).toBeNull();
  });

  it('states the primary machine address once and keeps other addresses and failed coverage on refresh', () => {
    const ipv6 = '2001:db8:abcd:abcd:abcd:abcd:abcd:1234';
    const ipv4 = '192.0.2.19';
    const machine = baseResource({ sourceType: 'agent', platformData: { sources: ['agent'] } });
    const [current, setCurrent] = createSignal({ ...machine, identity: { ips: [ipv6, ipv4] } });
    const view = render(() => <ResourceDetailDrawer resource={current()} />);
    const facts = () => view.getByTestId('resource-drawer-facts');
    const identity = () => view.getByTestId('resource-identity-section');
    expect(facts()).toHaveTextContent(`Primary IP ${ipv6}`);
    expect(view.getAllByText(ipv6)).toHaveLength(1);
    expect(within(identity()).getByText('Other IP addresses')).toBeVisible();
    expect(within(identity()).getByText(ipv4)).toBeVisible();
    expect(view.queryByText('Operator context')).toBeNull();

    // An unchanged address must remain selectable while fresh readings arrive.
    const address = within(facts()).getByText(ipv6);
    setCurrent({ ...current(), memory: { current: 25, total: 4096, used: 1024 } });
    expect(within(facts()).getByText(ipv6)).toBe(address);
    expect(facts()).toHaveTextContent('RAM');

    setCurrent({
      ...machine,
      identity: { ips: [ipv4, '  '] },
      sourceStatus: { agent: { status: 'error', error: 'Collection failed' } },
    });
    expect(facts()).toHaveTextContent(`Primary IP ${ipv4}`);
    expect(view.getAllByText(ipv4)).toHaveLength(1);
    expect(view.queryByText(ipv6)).toBeNull();
    expect(view.queryByText('Other IP addresses')).toBeNull();
    expect(view.getByText('Pulse coverage')).toBeVisible();

    setCurrent({ ...machine, identity: { ips: ['', ipv6] } });
    expect(view.queryByText('Primary IP')).toBeNull();
    expect(within(identity()).getByText(ipv6)).toBeVisible();
    setCurrent({ ...machine, identity: { ips: [] } });
    expect(view.queryByText(ipv6)).toBeNull();
    expect(view.queryByText('IP Addresses')).toBeNull();
  });

  it('keeps address rows under Details for provider guests', () => {
    const ip = '192.0.2.32';
    const view = render(() => (
      <ResourceDetailDrawer resource={baseResource({ type: 'vm', identity: { ips: [ip] } })} />
    ));
    expect(view.getByTestId('resource-current-state-section')).toHaveTextContent(ip);
    expect(view.getByTestId('resource-identity-section')).toHaveTextContent(ip);
  });

  it('omits empty operator context without repeating healthy source status', () => {
    const resource = baseResource({
      platformData: {
        sources: ['agent', 'proxmox'],
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date().toISOString() },
          proxmox: { status: 'online', lastSeen: new Date().toISOString() },
        },
      },
    });

    const { container, getByTestId, getByText, queryByRole } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(() => getByText('Summary')).toThrow();
    expect(() => getByText('Operator context')).toThrow();
    expect(() => getByText('Pulse coverage')).toThrow();
    expect(queryByRole('link', { name: 'Open related workloads for host-1' })).toBeNull();
    expect(() => getByText('Mode')).toThrow();
    expect(() => getByText('Hybrid')).toThrow();
    expect(() => getByText('Platform ID')).toThrow();
    expect(() => getByTestId('resource-current-state-section')).toThrow();
    expect(queryByRole('button', { name: 'Show details' })).toBeNull();
    expect(() => getByText('Runtime')).toThrow();
    expect(container.querySelector('.text-\\[11px\\].text-muted.truncate')).toBeNull();
    const headerBadges = getByTestId('resource-header-badges');
    expect(within(headerBadges).getAllByText('Agent')).toHaveLength(1);
    expect(within(headerBadges).getByText('PVE')).toBeInTheDocument();
  });

  it('explains degraded host storage posture in the current state card', () => {
    const resource = baseResource({
      status: 'degraded',
      agent: {
        storagePostureSummary: 'Unraid array is running without parity protection',
        rebuildSummary: 'Unraid array is running check',
      },
    });

    const { getByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(getByText('Needs attention')).toBeInTheDocument();
    expect(getByText('Unraid array is running without parity protection')).toBeInTheDocument();
    expect(getByText('Unraid array is running check')).toBeInTheDocument();
  });

  it('uses canonical system identity in the drawer header for Unraid agent hosts', () => {
    const resource = baseResource({
      platformType: 'agent',
      sourceType: 'hybrid',
      sources: ['agent', 'docker'],
      platformData: {
        sources: ['kubernetes'],
        agent: {
          platform: 'linux',
          osName: 'Unraid OS 7.2.2',
          osVersion: '7.2.2',
        },
      },
    });

    const { getByTestId, queryByText } = render(() => <ResourceDetailDrawer resource={resource} />);
    const headerBadges = getByTestId('resource-header-badges');

    expect(within(headerBadges).getByText('Unraid 7.2.2')).toBeInTheDocument();
    expect(queryByText('K8s')).toBeNull();
  });

  it('uses terse availability notices for specialized tabs', () => {
    expect(getSpecializedTabAvailabilityMessage('mail')).toBe('PMG resources only.');
    expect(getSpecializedTabAvailabilityMessage('namespaces')).toBe('Kubernetes clusters only.');
  });

  it('keeps host detail cards behind a secondary overview disclosure', async () => {
    const resource = baseResource({
      platformData: {
        sources: ['agent'],
        agent: {
          agentId: 'agent-1',
          hostname: 'host-1',
          platform: 'linux',
          osName: 'Ubuntu',
          osVersion: '24.04',
          kernelVersion: '6.8.0',
          architecture: 'x86_64',
          uptimeSeconds: 7200,
          cpuCount: 8,
          agentVersion: '1.2.3',
          memory: { total: 16 * 1024 * 1024 * 1024 },
          networkInterfaces: [
            {
              name: 'eth0',
              mac: '00:11:22:33:44:55',
              addresses: ['192.0.2.10'],
            },
          ],
          disks: [
            {
              mountpoint: '/',
              total: 100 * 1024 * 1024 * 1024,
              used: 50 * 1024 * 1024 * 1024,
            },
          ],
        },
      },
    });

    const { getByRole, getByText, getByTestId, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(getByText('Machine')).toBeInTheDocument();
    expect(getByText('System, Hardware, Network, and Disks')).toBeInTheDocument();
    expect(queryByText('Hardware')).toBeNull();
    expect(queryByText('Network')).toBeNull();

    fireEvent.click(getByRole('button', { name: 'Show details' }));

    await waitFor(() => {
      expect(getByText('Hardware')).toBeInTheDocument();
    });
    expect(getByTestId('resource-secondary-sections').classList.contains('space-y-3')).toBe(true);
    expect(getByTestId('resource-support-sections').classList.contains('flex')).toBe(true);
    expect(getByTestId('resource-support-sections').classList.contains('flex-wrap')).toBe(true);
    expect(
      Array.from(getByTestId('resource-support-sections').children).map((node) =>
        node.getAttribute('data-testid'),
      ),
    ).toEqual(['resource-host-details-section']);
    expect(
      getByTestId('resource-host-details-section').querySelector('.mt-3.flex.flex-wrap'),
    ).toBeTruthy();
    expect(
      getByTestId('resource-host-details-section')
        .querySelector('.mt-3.flex.flex-wrap')
        ?.classList.contains('*:min-w-[220px]'),
    ).toBe(true);
    expect(getByText('Network')).toBeInTheDocument();
    expect(getByText('Disks')).toBeInTheDocument();
    expect(getByText('eth0')).toBeInTheDocument();
    expect(getByTestId('disks-card-total')).not.toHaveTextContent('Last known');
  });

  // A Proxmox node keeps its row online while its linked agent is silent.
  it.each(['offline', 'online'] as const)(
    "shows a silent agent's retained disk usage and sensors as last known on a %s row",
    async (status) => {
      const GiB = 1024 * 1024 * 1024;
      const resource = baseResource({
        status,
        platformData: { sources: ['agent'] },
        agent: {
          agentId: 'agent-1',
          agentVersion: '1.2.3',
          hostname: 'host-1',
          platform: 'linux',
          stale: true,
          disks: [
            { mountpoint: '/', total: 100 * GiB, used: 93 * GiB },
            { mountpoint: '/data', total: 100 * GiB, used: 41 * GiB },
          ],
          sensors: { temperatureCelsius: { cpu_package: 45 } },
        },
      });

      const { getByRole, getByTestId, getByText, queryAllByTestId } = render(() => (
        <ResourceDetailDrawer resource={resource} />
      ));
      fireEvent.click(getByRole('button', { name: 'Show details' }));

      await waitFor(() => {
        expect(getByTestId('disks-card-total')).toBeInTheDocument();
      });
      expect(getByTestId('disks-card-total')).toHaveTextContent('Last known 67% · 134 GB / 200 GB');
      const root = getByText('Last known 93%');
      expect(root).toHaveClass('text-muted');
      expect(root.closest('[title]')).toHaveAttribute(
        'title',
        'Last known reading, not current: host agent stopped reporting',
      );
      expect(queryAllByTestId('disks-card-mount-bar')).toHaveLength(0);
      expect(getByText('45°C (last known)')).toBeInTheDocument();
    },
  );

  it('shows PVE API network inventory when no linked agent supplies interfaces', async () => {
    const resource = baseResource({
      type: 'agent',
      platformType: 'proxmox-pve',
      sourceType: 'api',
      platformData: {
        sources: ['proxmox'],
        proxmox: {
          nodeName: 'pve-1',
          pveVersion: '8.4.1',
          kernelVersion: '6.8.12',
          networkInterfaces: [
            { name: 'eno1', addresses: [] },
            { name: 'vmbr0', addresses: ['192.0.2.10/24', '2001:db8::10/64'] },
          ],
        },
      },
    });

    const { getByRole, getByText, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(getByText('System, Hardware, Storage, and Network')).toBeInTheDocument();
    expect(queryByText('vmbr0')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show host' }));

    await waitFor(() => expect(getByText('vmbr0')).toBeInTheDocument());
    expect(getByText('eno1')).toBeInTheDocument();
    expect(getByText('192.0.2.10/24')).toBeInTheDocument();
    expect(getByText('2001:db8::10/64')).toBeInTheDocument();
  });

  it('surfaces VMware read-only placement and signal context on the shared drawer path', () => {
    const resource = baseResource({
      type: 'vm',
      name: 'app-01',
      displayName: 'App 01',
      platformId: 'vc-1:vm:vm-201',
      platformType: 'vmware-vsphere',
      sourceType: 'api',
      platformData: {
        sources: ['vmware'],
        vmware: {
          connectionName: 'Lab VC',
          vcenterHost: 'vc.lab.local',
          entityType: 'VirtualMachine',
          overallStatus: 'green',
          powerState: 'poweredOn',
          datacenterName: 'Lab DC',
          clusterName: 'Compute Cluster',
          clusterHaEnabled: true,
          clusterDrsEnabled: false,
          resourcePoolName: 'Production',
          runtimeHostName: 'esxi-01.lab.local',
          datastoreNames: ['shared-vsan'],
          guestOsFamily: 'ubuntu64Guest',
          guestHostname: 'app-01.lab.local',
          guestIpAddresses: ['192.0.2.50'],
          networkAdapters: [
            {
              nic: '4000',
              label: 'Network adapter 1',
              type: 'VMXNET3',
              macAddress: '00:50:56:aa:bb:cc',
              networkName: 'VM Network',
              state: 'CONNECTED',
              startConnected: true,
              allowGuestControl: true,
            },
          ],
          virtualDisks: [
            {
              disk: '2000',
              label: 'Hard disk 1',
              type: 'SCSI',
              scsiBus: 0,
              scsiUnit: 1,
              backingType: 'VMDK_FILE',
              vmdkFile: '[shared-vsan] app-01/app-01.vmdk',
              datastoreName: 'shared-vsan',
              capacityBytes: 107374182400,
            },
          ],
          tools: {
            runState: 'RUNNING',
            versionStatus: 'CURRENT',
            version: '12.4.0',
            installType: 'OPEN_VM_TOOLS',
            upgradePolicy: 'MANUAL',
            autoUpdateSupported: true,
            installAttemptCount: 1,
            guestRebootRequested: true,
            guestRebootComponents: ['drivers'],
            guestRebootRequestTime: '2026-03-30T18:20:00Z',
          },
          hardware: {
            guestOs: 'UBUNTU_64',
            instantCloneFrozen: false,
            version: 'VMX_20',
            upgradePolicy: 'AFTER_CLEAN_SHUTDOWN',
            upgradeVersion: 'VMX_21',
            upgradeStatus: 'PENDING',
            bootType: 'EFI',
            efiLegacyBoot: false,
            bootNetworkProtocol: 'IPV4',
            bootDelayMilliseconds: 5000,
            bootRetry: true,
            bootRetryDelayMilliseconds: 10000,
            enterSetupMode: false,
            bootDevices: [
              { type: 'DISK', disks: ['2000'] },
              { type: 'ETHERNET', nic: '4000' },
            ],
            cpuCoresPerSocket: 2,
            cpuHotAddEnabled: true,
            cpuHotRemoveEnabled: false,
            memoryHotAddEnabled: true,
            memoryHotAddIncrementMib: 256,
            memoryHotAddLimitMib: 16384,
          },
          cpuCount: 4,
          memorySizeMib: 8192,
          activeAlarmCount: 1,
          activeAlarmSummary: 'Host fan degraded',
          recentTaskCount: 1,
          recentTaskSummary: 'Create snapshot (success)',
          snapshotCount: 2,
          currentSnapshotId: 'snapshot-202',
          snapshotTree: [
            {
              snapshot: 'snapshot-201',
              name: 'pre-upgrade',
              description: 'Before application upgrade',
              createdAt: '2026-03-28T18:15:00Z',
              state: 'poweredOn',
              quiesced: true,
              children: [
                {
                  snapshot: 'snapshot-202',
                  name: 'post-migration-checkpoint',
                  createdAt: '2026-03-29T18:15:00Z',
                  state: 'poweredOn',
                  current: true,
                  quiesced: false,
                },
              ],
            },
          ],
        },
      },
      vmware: {
        connectionName: 'Lab VC',
        vcenterHost: 'vc.lab.local',
        entityType: 'VirtualMachine',
        overallStatus: 'green',
        powerState: 'poweredOn',
        datacenterName: 'Lab DC',
        clusterName: 'Compute Cluster',
        clusterHaEnabled: true,
        clusterDrsEnabled: false,
        resourcePoolName: 'Production',
        runtimeHostName: 'esxi-01.lab.local',
        datastoreNames: ['shared-vsan'],
        guestOsFamily: 'ubuntu64Guest',
        guestHostname: 'app-01.lab.local',
        guestIpAddresses: ['192.0.2.50'],
        networkAdapters: [
          {
            nic: '4000',
            label: 'Network adapter 1',
            type: 'VMXNET3',
            macAddress: '00:50:56:aa:bb:cc',
            networkName: 'VM Network',
            state: 'CONNECTED',
            startConnected: true,
            allowGuestControl: true,
          },
        ],
        virtualDisks: [
          {
            disk: '2000',
            label: 'Hard disk 1',
            type: 'SCSI',
            scsiBus: 0,
            scsiUnit: 1,
            backingType: 'VMDK_FILE',
            vmdkFile: '[shared-vsan] app-01/app-01.vmdk',
            datastoreName: 'shared-vsan',
            capacityBytes: 107374182400,
          },
        ],
        tools: {
          runState: 'RUNNING',
          versionStatus: 'CURRENT',
          version: '12.4.0',
          installType: 'OPEN_VM_TOOLS',
          upgradePolicy: 'MANUAL',
          autoUpdateSupported: true,
          installAttemptCount: 1,
          guestRebootRequested: true,
          guestRebootComponents: ['drivers'],
          guestRebootRequestTime: '2026-03-30T18:20:00Z',
        },
        hardware: {
          guestOs: 'UBUNTU_64',
          instantCloneFrozen: false,
          version: 'VMX_20',
          upgradePolicy: 'AFTER_CLEAN_SHUTDOWN',
          upgradeVersion: 'VMX_21',
          upgradeStatus: 'PENDING',
          bootType: 'EFI',
          efiLegacyBoot: false,
          bootNetworkProtocol: 'IPV4',
          bootDelayMilliseconds: 5000,
          bootRetry: true,
          bootRetryDelayMilliseconds: 10000,
          enterSetupMode: false,
          bootDevices: [
            { type: 'DISK', disks: ['2000'] },
            { type: 'ETHERNET', nic: '4000' },
          ],
          cpuCoresPerSocket: 2,
          cpuHotAddEnabled: true,
          cpuHotRemoveEnabled: false,
          memoryHotAddEnabled: true,
          memoryHotAddIncrementMib: 256,
          memoryHotAddLimitMib: 16384,
        },
        cpuCount: 4,
        memorySizeMib: 8192,
        activeAlarmCount: 1,
        activeAlarmSummary: 'Host fan degraded',
        recentTaskCount: 1,
        recentTaskSummary: 'Create snapshot (success)',
        snapshotCount: 2,
        currentSnapshotId: 'snapshot-202',
        snapshotTree: [
          {
            snapshot: 'snapshot-201',
            name: 'pre-upgrade',
            description: 'Before application upgrade',
            createdAt: '2026-03-28T18:15:00Z',
            state: 'poweredOn',
            quiesced: true,
            children: [
              {
                snapshot: 'snapshot-202',
                name: 'post-migration-checkpoint',
                createdAt: '2026-03-29T18:15:00Z',
                state: 'poweredOn',
                current: true,
                quiesced: false,
              },
            ],
          },
        ],
      },
    });

    const { getByTestId, queryByRole } = render(() => <ResourceDetailDrawer resource={resource} />);

    // vSphere sections are plain tables in the one Details disclosure, and
    // what needs a look (pending hardware upgrade, Tools reboot, an alarm) is
    // lifted to Worth checking rather than buried two toggles deep.
    expect(queryByRole('button', { name: 'Show vSphere' })).toBeNull();
    const lifted = within(getByTestId('resource-drawer-exceptions'));
    expect(lifted.getByText('Upgrade status')).toBeInTheDocument();
    expect(lifted.getByText('Pending')).toBeInTheDocument();
    expect(lifted.getByText('Guest reboot')).toBeInTheDocument();
    expect(lifted.getByText('Requested')).toBeInTheDocument();
    expect(lifted.getByText(/Host fan degraded/)).toBeInTheDocument();
    const section = getByTestId('resource-technical-details');
    expect(within(section).getByText('Placement')).toBeInTheDocument();
    expect(within(section).getByText('Guest')).toBeInTheDocument();
    expect(within(section).getByText('Virtual hardware')).toBeInTheDocument();
    expect(within(section).getByText('VMware Tools')).toBeInTheDocument();
    expect(within(section).getByText('Virtual disks')).toBeInTheDocument();
    expect(within(section).getByText('Signals')).toBeInTheDocument();
    expect(within(section).getByText('Snapshot tree')).toBeInTheDocument();
    expect(within(section).getByText('vc.lab.local')).toBeInTheDocument();
    expect(within(section).getAllByText('Compute Cluster').length).toBeGreaterThan(0);
    expect(within(section).getByText('Cluster services')).toBeInTheDocument();
    expect(within(section).getByText('HA enabled · DRS disabled')).toBeInTheDocument();
    expect(within(section).getByText('esxi-01.lab.local')).toBeInTheDocument();
    expect(within(section).getByText('ubuntu64Guest')).toBeInTheDocument();
    expect(within(section).getByText('Hardware version')).toBeInTheDocument();
    expect(within(section).getByText('VMX 20')).toBeInTheDocument();
    expect(within(section).getByText('CPU topology')).toBeInTheDocument();
    expect(within(section).getByText('4 vCPU · 2 cores/socket')).toBeInTheDocument();
    expect(within(section).getByText('OK (green)')).toBeInTheDocument();
    // Boot order, install type, and the default-case Version status row no
    // longer render: they live in the raw API payload and the drawer keeps
    // hardware/tools sections focused on actionable operator state.
    expect(within(section).queryByText('Boot order')).toBeNull();
    expect(within(section).queryByText('Open VM Tools')).toBeNull();
    expect(within(section).getByText('Run state')).toBeInTheDocument();
    // Lifted rows move rather than repeat.
    expect(within(section).queryByText('Upgrade status')).toBeNull();
    expect(within(section).queryByText('Guest reboot')).toBeNull();
    expect(within(section).getByText('Hard disk 1')).toBeInTheDocument();
    expect(within(section).getByText(/SCSI 0:1 · 100 GB · shared-vsan/)).toBeInTheDocument();
    expect(within(section).getByText('Network adapter 1')).toBeInTheDocument();
    expect(within(section).getByText(/VMXNET3 · VM Network/)).toBeInTheDocument();
    expect(within(section).getByText(/Create snapshot \(success\)/)).toBeInTheDocument();
    expect(within(section).getByText('2 snapshots')).toBeInTheDocument();
    expect(within(section).getByText('pre-upgrade')).toBeInTheDocument();
    expect(within(section).getByText('- post-migration-checkpoint')).toBeInTheDocument();
    expect(within(section).getByText(/current · poweredOn/)).toBeInTheDocument();
  });

  it('keeps source provenance in the header when no source health issue is present', () => {
    const resource = baseResource({
      sourceType: 'api',
      platformData: {
        sources: ['pmg'],
      },
    });

    const { getByTestId, queryByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(queryByText('Pulse coverage')).toBeNull();
    expect(within(getByTestId('resource-header-badges')).getByText('PMG')).toBeInTheDocument();
    expect(queryByText('Mode')).toBeNull();
    expect(queryByText('Platform ID')).toBeNull();
    // Routine inventory waits under the Overview's Details disclosure.
    expect(getByTestId('resource-technical-details').tagName).toBe('DETAILS');
    expect(queryByText('Show details')).toBeNull();
  });

  it('shows the sources row when canonical source health is degraded', () => {
    const resource = baseResource({
      platformData: {
        sources: ['agent', 'proxmox'],
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date().toISOString() },
          proxmox: { status: 'degraded', lastSeen: new Date().toISOString() },
        },
      },
    });

    const { getByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(getByText('Pulse coverage')).toBeInTheDocument();
    expect(getByText('1/2 degraded')).toBeInTheDocument();
  });

  it('keeps current state free of source mode rows', () => {
    const resource = baseResource({
      sourceType: null as unknown as Resource['sourceType'],
      platformType: null as unknown as Resource['platformType'],
      platformData: {
        sources: [],
      },
    });

    const { queryByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(queryByText('Operator context')).toBeNull();
    expect(queryByText('Mode')).toBeNull();
    expect(queryByText('Unknown')).toBeNull();
  });

  it('shows identity aliases and fallback message when identity metadata is sparse', () => {
    const resource = baseResource({
      id: 'pmg-main',
      type: 'pmg',
      name: 'pmg-main',
      displayName: 'PMG Main',
      platformId: 'pmg-main',
      platformType: 'proxmox-pmg',
      sourceType: 'api',
      identity: {
        hostname: 'pmg.local',
      },
      platformData: {
        sources: ['pmg'],
        pmg: {
          instanceId: 'pmg-main',
        },
      },
    });

    const { getByText, getAllByText, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(getByText('Identity')).toBeInTheDocument();
    expect(getByText('Aliases')).toBeInTheDocument();
    expect(getAllByText('pmg-main').length).toBeGreaterThan(0);
    expect(queryByText('No identity metadata yet.')).toBeNull();

    const sparse = baseResource({
      id: 'host-min',
      name: 'host-min',
      displayName: 'Host Min',
      platformId: 'host-min',
      sourceType: 'agent',
      identity: undefined,
      parentId: undefined,
      clusterId: undefined,
      discoveryTarget: undefined,
      tags: [],
      platformData: { sources: ['agent'] },
    });

    const sparseRender = render(() => <ResourceDetailDrawer resource={sparse} />);
    expect(sparseRender.getByText('No identity metadata yet.')).toBeInTheDocument();
  });

  it('moves the primary identity into the identity card instead of the header subtitle', () => {
    const resource = baseResource({
      displayName: 'delly',
      name: 'delly',
      platformId: 'delly',
      canonicalIdentity: {
        displayName: 'delly',
        hostname: 'delly',
        primaryId: 'node:homelab-delly',
        aliases: ['node:homelab-delly', 'delly'],
      },
      identity: {
        hostname: 'delly',
      },
    });

    const { container, getByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(container.querySelector('.text-\\[11px\\].text-muted.truncate')).toBeNull();
    expect(getByText('Primary ID')).toBeInTheDocument();
    expect(getByText('Primary ID').parentElement?.textContent).toContain('node:homelab-delly');
  });

  it('shows the canonical metrics target once, as the Primary ID', () => {
    const resource = baseResource({
      id: 'hash-docker-resource',
      type: 'docker-host',
      name: 'Tower',
      displayName: 'Tower',
      platformId: 'tower',
      platformType: 'docker',
      sourceType: 'agent',
      identity: {
        hostname: 'tower.local',
      },
      metricsTarget: {
        resourceType: 'docker-host',
        resourceId: 'docker-host-1',
      },
      platformData: {
        sources: ['docker', 'agent'],
        docker: {
          hostSourceId: 'docker-host-1',
          hostname: 'tower.local',
        },
      },
    });

    const { container, getByText, getAllByText, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    // The metrics target is the Primary ID, so neither its row nor an alias
    // repeats it.
    expect(queryByText('Metrics Target')).toBeNull();
    expect(getAllByText('docker-host:docker-host-1')).toHaveLength(1);
    expect(getByText('Aliases')).toBeInTheDocument();
    expect(getAllByText('docker-host-1').length).toBeGreaterThan(0);
    expect(container.querySelector('.text-\\[11px\\].text-muted.truncate')).toBeNull();
    expect(getByText('Primary ID').parentElement?.textContent).toContain(
      'docker-host:docker-host-1',
    );
  });

  it('renders aliases inline when few exist and collapses when many exist', () => {
    const inlineResource = baseResource({
      type: 'agent',
      platformData: {
        sources: ['agent'],
        agent: {
          agentId: 'agent-inline-1',
          hostname: 'inline-host.local',
        },
      },
      identity: undefined,
      parentId: undefined,
      clusterId: undefined,
      discoveryTarget: undefined,
      tags: [],
    });

    const inlineRender = render(() => <ResourceDetailDrawer resource={inlineResource} />);
    const inlineAliases = inlineRender.getByText('Aliases');
    expect(inlineAliases).toBeInTheDocument();
    expect(inlineAliases.closest('summary')).toBeNull();
    // Few aliases need no collapse of their own: their only enclosing
    // disclosure is the Overview's Details section.
    expect(inlineAliases.closest('details')).toBe(
      inlineRender.getByTestId('resource-technical-details'),
    );
    expect(inlineRender.getByText('agent-inline-1')).toBeInTheDocument();
    // A long alias wraps inside the drawer cell instead of spilling past it.
    expect(inlineRender.getByText('agent-inline-1')).toHaveClass('max-w-full', 'wrap-anywhere');
    expect(inlineRender.getAllByText('inline-host.local').length).toBeGreaterThan(0);

    const overflowResource = baseResource({
      type: 'agent',
      platformData: {
        sources: ['agent', 'proxmox'],
        agent: {
          agentId: 'agent-overflow-1',
          hostname: 'overflow-host.local',
        },
        proxmox: {
          nodeName: 'overflow-node-1',
        },
      },
      discoveryTarget: {
        resourceType: 'agent',
        agentId: 'overflow-host-id',
        resourceId: 'overflow-resource-id',
      },
      identity: {
        hostname: 'overflow-identity-host',
      },
      tags: [],
    });

    const overflowRender = render(() => <ResourceDetailDrawer resource={overflowResource} />);
    const overflowAliases = overflowRender.getByText('Aliases');
    expect(overflowAliases).toBeInTheDocument();
    expect(overflowAliases.closest('summary')).toBeNull();
    expect(overflowRender.getByText(/^\+\d+$/)).toBeInTheDocument();
  });

  it('surfaces policy governance details and the safe summary', () => {
    const resource = baseResource({
      id: 'sensitive-resource-1',
      name: 'sensitive-host',
      displayName: 'Sensitive Host',
      platformId: 'platform-1',
      policy: {
        sensitivity: 'restricted',
        routing: {
          scope: 'local-only',
          redact: ['hostname', 'ip-address', 'alias'],
        },
      },
      aiSafeSummary: 'restricted host summary safe for remote provider consumption',
    });

    const { getAllByText, getByRole, getByText, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(getByText('Context')).toBeInTheDocument();
    expect(queryByText('Governance')).toBeNull();
    expect(queryByText('Safe Summary')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show context' }));
    expect(getByText('Governance')).toBeInTheDocument();
    expect(getByText('Redactions')).toBeInTheDocument();
    expect(getByText('Safe Summary')).toBeInTheDocument();
    expect(getAllByText('Restricted').length).toBeGreaterThan(0);
    expect(getAllByText('Local Only').length).toBeGreaterThan(0);
    expect(getByText('Hostname')).toBeInTheDocument();
    expect(getByText('IP Address')).toBeInTheDocument();
    expect(
      getAllByText('restricted host summary safe for remote provider consumption').length,
    ).toBeGreaterThan(0);
    expect(getByText('Sensitive Host')).toBeInTheDocument();
    expect(queryByText('sensitive-host')).toBeNull();
  });

  it('uses the governed policy helper when aiSafeSummary is absent', () => {
    const resource = baseResource({
      id: 'governed-resource-1',
      name: 'governed-host',
      displayName: 'Governed Host',
      policy: {
        sensitivity: 'restricted',
        routing: {
          scope: 'local-only',
          redact: ['hostname'],
        },
      },
    });

    const { getAllByText, getByRole, getByText, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expect(getByText('Context')).toBeInTheDocument();
    expect(queryByText('Safe Summary')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show context' }));
    expect(getByText('Safe Summary')).toBeInTheDocument();
    expect(getAllByText('redacted by policy').length).toBeGreaterThan(0);
  });

  it('surfaces canonical analysis context for the resource overview', async () => {
    const resource = baseResource({});
    const { getByRole, getByTestId, getByText, queryByRole, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    // Platform context sits inside the Overview's Details, opened by render().
    await waitFor(() => expect(getByTestId('resource-platform-details')).toBeInTheDocument());
    await waitFor(() => expect(getByText('Context')).toBeInTheDocument());

    expect(queryByText('Analysis')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show context' }));
    await waitFor(() => {
      expect(
        within(getByTestId('resource-investigation-context')).getByText('Analysis'),
      ).toBeInTheDocument();
    });
    const contextSection = getByTestId('resource-investigation-context');
    expect(contextSection.querySelector('table')).toBeTruthy();
    expect(contextSection.querySelector('tbody')).toBeTruthy();
    expect(contextSection.querySelectorAll('tbody[class*="shadow-xs"]')).toHaveLength(1);
    expect(getByText('Health')).toBeInTheDocument();
    expect(getByText('A · 92/100')).toBeInTheDocument();
    expect(getByText('Trend')).toBeInTheDocument();
    expect(getByText('stable')).toBeInTheDocument();
    expect(getByText('Notes')).toBeInTheDocument();
    expect(getByText('3')).toBeInTheDocument();
    // Correlations now render inline inside the expanded context panel
    // rather than behind a separate Show/Hide correlations toggle, so they
    // are visible as soon as Show context is clicked.
    await waitFor(() => {
      expect(getByText('Storage 1')).toBeInTheDocument();
    });
    // Cross-jump to /infrastructure?resource=... retired with the legacy
    // surface; dependency / dependent labels render as plain text now.
    expect(
      queryByRole('link', {
        name: 'Open dependency resource storage-1 in Infrastructure',
      }),
    ).toBeNull();
    expect(
      queryByRole('link', {
        name: 'Open dependent resource vm-child in Infrastructure',
      }),
    ).toBeNull();
    expect(getByText('Storage 1')).toBeInTheDocument();
    expect(getByText('Host 1')).toBeInTheDocument();
    expect(getByText('Disk Full → Restart')).toBeInTheDocument();
    expect(getByText(/2 occurrences · avg delay 2m · 88% confidence/)).toBeInTheDocument();
    expect(getByText('Disk pressure often precedes restarts')).toBeInTheDocument();
    expect(getByText('Latest canonical change')).toBeInTheDocument();
    const latestChangeItem = getByText('Config update: Updated canonical config').closest('li');
    expect(latestChangeItem).not.toBeNull();
    expect(getByText('Updated canonical config')).toBeInTheDocument();
    expect(latestChangeItem).toHaveTextContent(/just now|m ago|h ago|d ago/);
  });

  it('qualifies drawer disks, RAID, thermals, native sensors, and custom metrics when canonical sourceStatus.agent is stale or failed, and keeps quiet pending sources out of Pulse coverage', async () => {
    const staleCanonical = baseResource({
      id: 'agent:edge-stale',
      type: 'agent',
      platformType: 'agent',
      sourceType: 'agent',
      status: 'online',
      sourceStatus: {
        agent: { status: 'stale', lastSeen: new Date(Date.now() - 18 * 60_000).toISOString() },
      },
      agent: {
        agentId: 'edge-stale',
        hostname: 'edge-stale.lan',
        stale: false,
        disks: [
          {
            device: '/dev/nvme0n1p2',
            mountpoint: '/',
            type: 'ext4',
            total: 500 * 1024 ** 3,
            used: 340 * 1024 ** 3,
            free: 160 * 1024 ** 3,
          },
        ],
        raid: [
          {
            device: '/dev/md0',
            name: 'md0',
            level: 'raid1',
            state: 'clean',
            totalDevices: 2,
            activeDevices: 2,
            workingDevices: 2,
            failedDevices: 0,
            spareDevices: 0,
            devices: [],
          },
        ],
        sensors: {
          temperatureCelsius: { cpu_package: 58 },
          native: [
            {
              id: 'spd5118-i2c-0-50/temp1',
              chip: 'spd5118-i2c-0-50',
              channel: 'temp1',
              label: 'DIMM A1',
              kind: 'temperature',
              unit: 'celsius',
              value: 46.5,
              status: 'ok',
            },
          ],
          custom: [
            {
              id: 'ups-load',
              group: 'UPS',
              name: 'Load',
              kind: 'number',
              unit: '%',
              value: 24,
              status: 'ok',
              observedAt: '2026-12-21T18:00:00Z',
            },
          ],
        },
      },
      platformData: {
        sources: ['agent'],
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(Date.now() - 18 * 60_000).toISOString() },
        },
      },
    });

    const { getByTestId, unmount } = render(() => (
      <ResourceDetailDrawer resource={staleCanonical} initialShowHostDetails />
    ));

    const hostSection = getByTestId('resource-host-details-section');
    expect(hostSection).toHaveTextContent('46.5°C (last known)');
    expect(hostSection).toHaveTextContent('24% (last known)');
    expect(hostSection).toHaveTextContent(/Disks.*last known/i);
    expect(hostSection).toHaveTextContent(/RAID.*last known/i);
    unmount();

    const pendingSecondary = baseResource({
      id: 'agent:prod-live',
      type: 'agent',
      platformType: 'agent',
      sourceType: 'hybrid',
      status: 'online',
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date().toISOString() },
        docker: { status: 'pending' },
      },
      platformData: {
        sources: ['agent', 'docker'],
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date().toISOString() },
          docker: { status: 'pending' },
        },
      },
    });
    const renderedPending = render(() => <ResourceDetailDrawer resource={pendingSecondary} />);
    expect(renderedPending.queryByText('Pulse coverage')).toBeNull();
    expect(renderedPending.queryByText(/unhealthy/i)).toBeNull();
  });
});
