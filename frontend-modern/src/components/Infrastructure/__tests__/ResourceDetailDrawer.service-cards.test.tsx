import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, within } from '@solidjs/testing-library';

import { markSystemSettingsLoadedWithDefaults } from '@/stores/systemSettings';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '@/components/Infrastructure/ResourceDetailDrawer';

const expandPlatformDetails = (getByTestId: (id: string) => HTMLElement): void => {
  // Platform context sits inside the Overview's one Details disclosure.
  const details = getByTestId('resource-technical-details') as HTMLDetailsElement;
  details.open = true;
  fireEvent(details, new Event('toggle'));
};

const wsState = vi.hoisted(() => ({ pmg: [] as any[] }));
const wsActiveAlerts = vi.hoisted(() => ({}) as Record<string, any>);
const reconnectSpy = vi.hoisted(() => vi.fn());

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({
    state: wsState,
    activeAlerts: wsActiveAlerts,
    connected: () => true,
    initialDataReceived: () => true,
    reconnecting: () => false,
    reconnect: reconnectSpy,
  }),
  useDarkMode: () => () => false,
}));

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: () => <div data-testid="stacked-disk-bar" />,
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
    getSettings: vi.fn().mockResolvedValue({}),
    getResourceIntelligence: vi.fn().mockResolvedValue({
      resource_id: 'resource-1',
      health: {
        score: 92,
        grade: 'A',
        trend: 'stable',
        factors: [],
        prediction: 'Stable',
      },
      recent_changes: [],
      dependencies: [],
      dependents: [],
      correlations: [],
      note_count: 0,
    }),
  },
}));

const baseResource = (overrides: Partial<Resource>): Resource => ({
  id: 'resource-1',
  type: 'agent',
  name: 'host-1',
  displayName: 'host-1',
  platformId: 'host-1',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  status: 'online',
  lastSeen: Date.now(),
  platformData: { sources: ['proxmox'] },
  ...overrides,
});

const openAlert = (overrides: Record<string, unknown>) => ({
  id: 'alert-1',
  type: 'cpu',
  level: 'warning',
  resourceId: 'resource-1',
  resourceName: 'host-1',
  node: 'host-1',
  instance: 'agent',
  message: 'Agent CPU at 97%',
  value: 97,
  threshold: 90,
  startTime: '2026-10-06T10:00:00Z',
  acknowledged: false,
  ...overrides,
});

afterEach(() => {
  for (const id of Object.keys(wsActiveAlerts)) delete wsActiveAlerts[id];
});

describe('ResourceDetailDrawer service cards', () => {
  it('renders PBS card with compact summary and job breakdown section', () => {
    const resource = baseResource({
      id: 'pbs-1',
      type: 'pbs',
      name: 'pbs-main',
      displayName: 'PBS Main',
      platformId: '192.168.0.8',
      platformType: 'proxmox-pbs',
      platformData: {
        sources: ['pbs'],
        pbs: {
          hostname: 'pbs-main.local',
          connectionHealth: 'online',
          datastoreCount: 2,
          backupJobCount: 3,
        },
      },
    });

    const { getByText, getByRole, getByTestId, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expandPlatformDetails(getByTestId);
    expect(getByText('Service')).toBeInTheDocument();
    expect(getByText('2 datastores · 3 jobs')).toBeInTheDocument();
    expect(getByText('Platform ID')).toBeInTheDocument();
    expect(queryByText('PBS Service')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    expect(getByTestId('resource-service-details-section').querySelector('.mt-3.grid')).toBeNull();
    const serviceDetails = within(getByTestId('resource-service-details-section'));
    expect(serviceDetails.getByText('PBS')).toBeInTheDocument();
    expect(serviceDetails.queryByText('Connection')).toBeNull();
    expect(serviceDetails.getAllByText('State').length).toBeGreaterThan(0);
    expect(serviceDetails.getAllByText('pbs-main.local').length).toBeGreaterThan(0);
    expect(serviceDetails.getByText('State').parentElement).toHaveClass(
      'justify-between',
      'lg:grid',
      'lg:grid-cols-[7rem_minmax(0,1fr)]',
    );
    expect(serviceDetails.getByText('Healthy')).toHaveClass('text-right', 'lg:text-left');
    expect(queryByText('Backup summary')).toBeNull();
    expect(queryByText('Job breakdown')).toBeNull();
    expect(queryByText('Types')).toBeNull();
    expect(queryByText('Show job detail')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show jobs' }));
    expect(getByText('Datastores')).toBeInTheDocument();
    expect(getByText('Jobs')).toBeInTheDocument();
    expect(getByText('Types')).toBeInTheDocument();
    // The legacy "Open Recovery Events" cross-jump was retired with the
    // standalone Recovery surface; PBS detail no longer surfaces it.
    expect(queryByText(/open recovery events/i)).toBeNull();
  });

  it('surfaces active PBS tasks before and inside job detail', () => {
    const resource = baseResource({
      id: 'pbs-2',
      type: 'pbs',
      name: 'pbs-active',
      displayName: 'PBS Active',
      platformId: '192.168.0.9',
      platformType: 'proxmox-pbs',
      platformData: {
        sources: ['pbs'],
        pbs: {
          hostname: 'pbs-active.local',
          connectionHealth: 'online',
          datastoreCount: 2,
          backupJobCount: 2,
          syncJobCount: 1,
          verifyJobCount: 1,
          backupJobs: [
            {
              id: 'backup-nightly',
              store: 'fast',
              type: 'vm',
              vmid: '100',
              lastBackup: '',
              nextRun: '',
              status: 'running',
              error: '',
            },
            {
              id: 'backup-weekly',
              store: 'archive',
              type: 'ct',
              vmid: '200',
              lastBackup: '',
              nextRun: '',
              status: 'ok',
              error: '',
            },
          ],
          syncJobs: [
            {
              id: 'sync-remote',
              store: 'fast',
              remote: 'offsite',
              status: 'queued',
              lastSync: '',
              nextRun: '',
              error: '',
            },
          ],
          verifyJobs: [
            {
              id: 'verify-1',
              store: 'fast',
              status: 'ok',
              lastVerify: '',
              nextRun: '',
              error: '',
            },
          ],
        },
      },
    });

    const { getByText, getByRole, getByTestId } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expandPlatformDetails(getByTestId);
    expect(getByText('2 datastores · 2 active tasks')).toBeInTheDocument();
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    const serviceDetails = within(getByTestId('resource-service-details-section'));
    expect(serviceDetails.getByText('Active tasks')).toBeInTheDocument();
    expect(serviceDetails.getByText('2')).toBeInTheDocument();

    fireEvent.click(getByRole('button', { name: 'Show jobs' }));
    const activeTasks = within(getByTestId('pbs-active-tasks'));
    expect(activeTasks.getByText('Backup backup-nightly')).toBeInTheDocument();
    expect(activeTasks.getByText('fast · VM 100')).toBeInTheDocument();
    expect(activeTasks.getByText('Running')).toBeInTheDocument();
    expect(activeTasks.getByText('Sync sync-remote')).toBeInTheDocument();
    expect(activeTasks.getByText('fast · Remote offsite')).toBeInTheDocument();
    expect(activeTasks.getByText('Queued')).toBeInTheDocument();
  });

  it('renders merged agent hardware for a standalone PBS host', () => {
    const resource = baseResource({
      id: 'pbs-agent-1',
      type: 'pbs',
      name: 'pbs-bare-metal',
      displayName: 'PBS Bare Metal',
      platformId: 'pbs-bare-metal',
      platformType: 'proxmox-pbs',
      sourceType: 'hybrid',
      memory: { current: 50, total: 16_000, used: 8_000, free: 8_000 },
      platformData: {
        sources: ['pbs', 'agent'],
        pbs: {
          hostname: 'pbs-bare-metal',
          connectionHealth: 'online',
          datastoreCount: 1,
        },
        agent: {
          agentId: 'agent-pbs-1',
          agentVersion: '6.4.0',
          hostname: 'pbs-bare-metal',
          osName: 'Debian GNU/Linux',
          osVersion: '13',
          kernelVersion: '6.12.0-pve',
          architecture: 'amd64',
          cpuCount: 8,
          networkInterfaces: [{ name: 'eno1', addresses: ['192.0.2.10'] }],
          disks: [{ mountpoint: '/', total: 10_000, used: 4_000, free: 6_000 }],
          sensors: { temperatureCelsius: { cpu_package: 61 } },
        },
      },
    });

    const { getByTestId } = render(() => (
      <ResourceDetailDrawer resource={resource} initialShowHostDetails />
    ));

    expandPlatformDetails(getByTestId);
    const hostDetails = within(getByTestId('resource-host-details-section'));
    expect(hostDetails.getByText('System')).toBeInTheDocument();
    expect(hostDetails.getByText('Hardware')).toBeInTheDocument();
    expect(hostDetails.getByText('Network')).toBeInTheDocument();
    expect(hostDetails.getByText('Disks')).toBeInTheDocument();
    expect(hostDetails.getByText('Thermals')).toBeInTheDocument();
    expect(hostDetails.getByText('Debian GNU/Linux 13')).toBeInTheDocument();
    expect(hostDetails.getByText('eno1')).toBeInTheDocument();
    expect(hostDetails.getByText('192.0.2.10')).toBeInTheDocument();
    expect(hostDetails.getByText('Hostname').parentElement).toHaveClass(
      'justify-between',
      'lg:grid',
      'lg:grid-cols-[7rem_minmax(0,1fr)]',
    );
    expect(hostDetails.getByText('pbs-bare-metal')).toHaveClass('text-right', 'lg:text-left');
  });

  it('shows an empty PMG queue as 0, not as unread', () => {
    // The API leaves out a queue total of 0; the node's own reading is there.
    const resource = baseResource({
      id: 'pmg-empty',
      type: 'pmg',
      name: 'pmg-empty',
      displayName: 'PMG Empty',
      platformId: '192.168.0.26',
      platformType: 'proxmox-pmg',
      platformData: {
        sources: ['pmg'],
        pmg: {
          hostname: 'pmg-empty.local',
          connectionHealth: 'healthy',
          nodeCount: 1,
          nodes: [{ name: 'pmg-empty', queueStatus: { total: 0 } }],
        },
      },
    });
    const { getByRole, getByTestId } = render(() => <ResourceDetailDrawer resource={resource} />);

    expandPlatformDetails(getByTestId);
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    const details = within(getByTestId('resource-service-details-section'));
    fireEvent.click(details.getByRole('button', { name: /show/i }));
    expect(details.getByText('Queue').parentElement).toHaveTextContent('Queue0');
    expect(details.getByText('Backlog').parentElement).toHaveTextContent('Backlog0');
  });

  it('renders PMG card with compact summary and queue/mail breakdown sections', () => {
    const resource = baseResource({
      id: 'pmg-1',
      type: 'pmg',
      name: 'pmg-main',
      displayName: 'PMG Main',
      platformId: '192.168.0.25',
      platformType: 'proxmox-pmg',
      platformData: {
        sources: ['pmg'],
        pmg: {
          hostname: 'pmg-main.local',
          connectionHealth: 'online',
          nodeCount: 1,
          lastUpdated: '2026-03-19T23:00:00Z',
          queueTotal: 519,
          queueDeferred: 12,
          queueHold: 4,
          mailCountTotal: 1200,
          spamIn: 32,
          virusIn: 2,
        },
      },
    });

    const { getByText, getByRole, getByTestId, queryByRole, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expandPlatformDetails(getByTestId);
    expect(getByText('Service')).toBeInTheDocument();
    expect(getByText('519 queued recipients · 16 delayed recipients')).toBeInTheDocument();
    expect(getByText('Platform ID')).toBeInTheDocument();
    expect(queryByText('Mail Gateway')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    expect(getByTestId('resource-service-details-section').querySelector('.mt-3.grid')).toBeNull();
    const serviceDetails = within(getByTestId('resource-service-details-section'));
    expect(serviceDetails.getByText('PMG')).toBeInTheDocument();
    expect(serviceDetails.queryByText('Connection')).toBeNull();
    expect(serviceDetails.getAllByText('State').length).toBeGreaterThan(0);
    expect(serviceDetails.getAllByText('pmg-main.local').length).toBeGreaterThan(0);
    expect(serviceDetails.getByText('State').parentElement).toHaveClass(
      'justify-between',
      'lg:grid',
      'lg:grid-cols-[7rem_minmax(0,1fr)]',
    );
    expect(serviceDetails.getByText('Healthy')).toHaveClass('text-right', 'lg:text-left');
    expect(queryByText('Mail flow summary')).toBeNull();
    expect(queryByText('Queue breakdown')).toBeNull();
    expect(queryByText('Mail processing')).toBeNull();
    expect(queryByText('Queue detail')).toBeNull();
    expect(queryByText('Mail detail')).toBeNull();
    expect(queryByText('Show mail flow detail')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show mail flow' }));
    expect(getByText('Queue')).toBeInTheDocument();
    expect(getByText('Backlog')).toBeInTheDocument();
    const pmgSupportContext = within(getByTestId('pmg-support-context'));
    expect(pmgSupportContext.getByText('Nodes')).toBeInTheDocument();
    expect(pmgSupportContext.getByText('Updated')).toBeInTheDocument();
    expect(getByText('Queue detail').closest('summary')?.textContent).toBe('Queue detail');
    expect(getByText('Mail detail').closest('summary')?.textContent).toBe('Mail detail');
    expect(queryByRole('link', { name: /open pmg thresholds/i })).toBeNull();
  });

  it('keeps PMG freshness in support context even without a node count', () => {
    const resource = baseResource({
      id: 'pmg-2',
      type: 'pmg',
      name: 'pmg-edge',
      displayName: 'PMG Edge',
      platformId: 'pmg-edge',
      platformType: 'proxmox-pmg',
      platformData: {
        sources: ['pmg'],
        pmg: {
          hostname: 'pmg-edge.local',
          connectionHealth: 'online',
          lastUpdated: '2026-03-19T23:00:00Z',
          queueTotal: 12,
          mailCountTotal: 320,
        },
      },
    });

    const { getByRole, getByTestId } = render(() => <ResourceDetailDrawer resource={resource} />);

    expandPlatformDetails(getByTestId);
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    fireEvent.click(getByRole('button', { name: 'Show mail flow' }));
    const pmgSupportContext = within(getByTestId('pmg-support-context'));
    expect(pmgSupportContext.queryByText('Nodes')).toBeNull();
    expect(pmgSupportContext.getByText('Updated')).toBeInTheDocument();
  });

  it('keeps docker update controls behind a secondary reveal', () => {
    markSystemSettingsLoadedWithDefaults();
    const resource = baseResource({
      id: 'docker-host-1',
      type: 'docker-host',
      name: 'docker-main',
      displayName: 'Docker Main',
      platformId: 'docker-main',
      platformType: 'docker',
      sourceType: 'agent',
      platformData: {
        sources: ['docker', 'agent'],
        docker: {
          hostSourceId: 'docker-host-1',
          hostname: 'docker-main.local',
          runtime: 'Docker Engine 28.0',
          containerCount: 18,
          updatesAvailableCount: 4,
        },
      },
    });

    const { getByText, getByRole, getByTestId, queryByText } = render(() => (
      <ResourceDetailDrawer resource={resource} />
    ));

    expandPlatformDetails(getByTestId);
    expect(getByText('Service')).toBeInTheDocument();
    expect(getByText('18 containers · 4 updates')).toBeInTheDocument();
    fireEvent.click(getByRole('button', { name: 'Show service' }));
    expect(getByText('Docker runtime')).toBeInTheDocument();
    expect(getByText('Containers').parentElement).toHaveClass(
      'justify-between',
      'lg:grid',
      'lg:grid-cols-[7rem_minmax(0,1fr)]',
    );
    expect(queryByText('Container Updates')).toBeNull();
    expect(queryByText('Check now')).toBeNull();
    expect(queryByText('Show update controls')).toBeNull();
    fireEvent.click(getByRole('button', { name: 'Show actions' }));
    expect(getByText('Check now')).toBeInTheDocument();
    expect(queryByText(/Update all/)).toBeNull();
    expect(
      getByText('To update a container, select Update on its row in the Containers table.'),
    ).toBeInTheDocument();
    expect(queryByText('Updates Available')).toBeNull();
    expect(queryByText('Last Check')).toBeNull();
  });

  it('renders linked HTTPS certificate posture in the resource overview', () => {
    const resource = baseResource({
      availabilityChecks: [
        {
          targetId: 'pulse-ui',
          address: 'pulse.example.test',
          protocol: 'https',
          enabled: true,
          available: true,
          lastChecked: new Date().toISOString(),
          certificateExpiryWarningDays: 30,
          certificate: {
            subject: 'pulse.example.test',
            issuer: 'Example CA',
            dnsNames: ['pulse.example.test'],
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: '2027-01-01T00:00:00Z',
            fingerprintSha256: '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',
            chainValid: true,
            hostnameValid: true,
            selfSigned: false,
            trustStatus: 'trusted',
            observedAt: '2026-08-06T12:00:00Z',
          },
        },
      ],
    });

    const { getByTestId, getByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(getByTestId('availability-probe-status')).toBeInTheDocument();
    expect(getByText('Trusted')).toBeInTheDocument();
    expect(getByText('Example CA')).toBeInTheDocument();
  });

  it('keeps the other attention reasons when an open alert already states one', () => {
    // A TrueNAS pool carries its own degraded alert and the copied disk alert.
    // One matching open alert must not hide the pool's own reason.
    const resource = baseResource({
      type: 'storage',
      status: 'degraded',
      incidentSummary: 'Device /dev/sdc has SMART test failures.',
      incidents: [
        {
          code: 'truenas_volume_status',
          severity: 'warning',
          summary: 'Pool archive is DEGRADED: one member of mirror-0 is faulted.',
        },
        {
          code: 'truenas_smart',
          severity: 'warning',
          summary: 'Device /dev/sdc has SMART test failures.',
        },
      ],
    } as Partial<Resource>);
    wsActiveAlerts['smart-sdc'] = openAlert({
      id: 'smart-sdc',
      type: 'smart',
      resourceId: 'resource-1',
      resourceName: 'archive',
      // TrueNAS alert text can differ from the incident by its full stop.
      message: 'Device /dev/sdc has SMART test failures',
    });

    const { getAllByText, getByText } = render(() => <ResourceDetailDrawer resource={resource} />);

    expect(getByText('Needs attention')).toBeInTheDocument();
    expect(
      getByText('Pool archive is DEGRADED: one member of mirror-0 is faulted.'),
    ).toBeInTheDocument();
    expect(getAllByText(/Device \/dev\/sdc has SMART test failures/)).toHaveLength(1);
  });

  it('gives each health reason the severity of its own incident', () => {
    const resource = baseResource({
      type: 'pbs',
      status: 'warning',
      incidentSummary: 'PBS datastore nearly is 99.6% full',
      incidents: [
        {
          code: 'capacity_runway_low',
          severity: 'critical',
          summary: 'PBS datastore nearly is 99.6% full',
        },
        {
          code: 'capacity_runway_low',
          severity: 'warning',
          summary: 'PBS datastore main is 91% full',
        },
      ],
    } as Partial<Resource>);

    const { getByTestId } = render(() => <ResourceDetailDrawer resource={resource} />);

    const attention = within(getByTestId('drawer-attention-section'));
    expect(attention.getAllByText('Critical')).toHaveLength(1);
    expect(attention.getAllByText('Warning')).toHaveLength(1);
  });

  it('keeps one row when an incident alert states the reason and its impact', () => {
    // Unified incident alerts on storage with consumers join the reason and its
    // impact as two sentences; neither health reason may repeat beside it.
    const resource = baseResource({
      id: 'storage-213567e8568ac638',
      type: 'storage',
      name: 'archive-tier',
      displayName: 'archive-tier',
      status: 'degraded',
      incidentSummary: 'Datastore latency above threshold',
      incidentImpactSummary: 'Affects 2 dependent resources: warehouse-db-01, etl-batch-01',
      storage: {
        postureSummary: 'Affects 2 dependent resources: warehouse-db-01, etl-batch-01',
      },
      incidents: [
        {
          code: 'vmware_alarm',
          severity: 'warning',
          summary: 'Datastore latency above threshold',
        },
      ],
    } as Partial<Resource>);
    wsActiveAlerts['datastore-latency'] = openAlert({
      id: 'datastore-latency',
      type: 'storage-incident',
      resourceId: 'storage-213567e8568ac638',
      resourceName: 'archive-tier',
      message:
        'Datastore latency above threshold. Affects 2 dependent resources: warehouse-db-01, etl-batch-01',
    });

    const { getByTestId } = render(() => <ResourceDetailDrawer resource={resource} />);

    const attention = within(getByTestId('drawer-attention-section'));
    expect(attention.getByText('1 active')).toBeInTheDocument();
    expect(
      attention.getByText(
        'Datastore latency above threshold. Affects 2 dependent resources: warehouse-db-01, etl-batch-01',
      ),
    ).toBeInTheDocument();
  });

  it('lists the open alerts of a machine and its components under Needs attention', () => {
    // Host agent alerts key on "agent:<agent id>"; disk alerts nest under it.
    // Resources carry no embedded alert list, so the drawer reads the live map.
    const resource = baseResource({
      id: 'agent-acdfdee2953587fb',
      name: 'Apollo-114',
      displayName: 'Apollo-114',
      agent: { agentId: 'host-linux-1' },
      canonicalIdentity: {
        displayName: 'Apollo-114',
        primaryId: 'agent:host-linux-1',
        aliases: ['agent:host-linux-1', 'host-linux-1', 'apollo-114'],
      },
    } as Partial<Resource>);
    wsActiveAlerts['agent:host-linux-1-cpu'] = openAlert({
      id: 'agent:host-linux-1-cpu',
      resourceId: 'agent:host-linux-1',
      resourceName: 'Apollo-114',
      message: 'Agent CPU at 97%',
    });
    wsActiveAlerts['agent:host-linux-1/disk:data-disk'] = openAlert({
      id: 'agent:host-linux-1/disk:data-disk',
      type: 'disk',
      level: 'critical',
      resourceId: 'agent:host-linux-1/disk:data',
      resourceName: 'Apollo-114 (/data)',
      message: 'Disk /data at 96%',
    });
    wsActiveAlerts['agent:host-linux-10-cpu'] = openAlert({
      id: 'agent:host-linux-10-cpu',
      resourceId: 'agent:host-linux-10',
      resourceName: 'Other host',
      message: 'Other host CPU at 99%',
    });

    const { getByTestId } = render(() => <ResourceDetailDrawer resource={resource} />);

    const attention = within(getByTestId('drawer-attention-section'));
    expect(attention.getByText('2 active')).toBeInTheDocument();
    const rows = attention.getAllByRole('listitem');
    // Most severe first.
    expect(rows[0]).toHaveTextContent('Disk /data at 96%');
    expect(rows[0]).toHaveTextContent('Apollo-114 (/data)');
    expect(rows[1]).toHaveTextContent('Agent CPU at 97%');
    expect(attention.queryByText('Other host CPU at 99%')).not.toBeInTheDocument();
  });

  it('groups sensors.native by chip inside the Thermals card for standalone machines and linked PBS hosts', () => {
    const resource = baseResource({
      id: 'agent-native-sensors',
      type: 'agent',
      name: 'ryzen-box',
      displayName: 'Ryzen Box',
      sourceType: 'agent',
      agent: {
        agentId: 'agent-ryzen-1',
        stale: false,
        sensors: {
          temperatureCelsius: { cpu_package: 62 },
          additional: { spd5118_temp1: 55.5, r8169_0_300_temp1: 58 },
          powerWatts: { cpu_package: 48.2 },
          native: [
            {
              id: 'spd5118-i2c-0-50/temp1',
              chip: 'spd5118-i2c-0-50',
              adapter: 'SMBus PIIX4 adapter at 0b00',
              channel: 'temp1',
              label: 'temp1',
              kind: 'temperature',
              unit: 'celsius',
              value: 55.5,
              status: 'ok',
            },
            {
              id: 'spd5118-i2c-0-51/temp1',
              chip: 'spd5118-i2c-0-51',
              adapter: 'SMBus PIIX4 adapter at 0b00',
              channel: 'temp1',
              label: 'temp1',
              kind: 'temperature',
              unit: 'celsius',
              value: 57.0,
              status: 'ok',
            },
            {
              id: 'r8169_0_300:00/temp1',
              chip: 'r8169_0_300:00',
              adapter: 'PCI adapter',
              channel: 'temp1',
              label: 'temp1',
              kind: 'temperature',
              unit: 'celsius',
              value: 58,
              status: 'ok',
            },
            {
              id: 'nct6798-isa-0290/temp9',
              chip: 'nct6798-isa-0290',
              channel: 'temp9',
              label: 'Open Input',
              kind: 'temperature',
              unit: 'celsius',
              value: -127,
              status: 'invalid',
            },
          ],
        },
      },
    } as Partial<Resource>);

    const { getByTestId } = render(() => (
      <ResourceDetailDrawer resource={resource} initialShowHostDetails />
    ));

    expandPlatformDetails(getByTestId);
    const hostDetails = within(getByTestId('resource-host-details-section'));
    expect(hostDetails.getByText('Thermals')).toBeInTheDocument();
    expect(hostDetails.getByText('CPU Package Power')).toBeInTheDocument();
    expect(hostDetails.getByText('48.2 W')).toBeInTheDocument();
    // Redundant flat legacy rows are suppressed once sensors.native is present.
    expect(hostDetails.queryByText('Package')).toBeNull();
    expect(hostDetails.queryByText('Spd5118 Temp1')).toBeNull();

    const nativeBlock = within(hostDetails.getByTestId('thermals-native-sensors'));
    const chipGroups = nativeBlock.getAllByTestId('native-sensor-chip-group');
    expect(chipGroups.map((el) => el.getAttribute('data-sensor-chip'))).toEqual([
      'nct6798-isa-0290',
      'r8169_0_300:00',
      'spd5118-i2c-0-50',
      'spd5118-i2c-0-51',
    ]);
    expect(nativeBlock.getByText('55.5°C')).toBeInTheDocument();
    expect(nativeBlock.getByText('57.0°C')).toBeInTheDocument();
    expect(nativeBlock.getByText('58.0°C')).toBeInTheDocument();
    expect(nativeBlock.getByText('Invalid')).toBeInTheDocument();
    expect(nativeBlock.queryByText('-127.0°C')).toBeNull();
  });
});
