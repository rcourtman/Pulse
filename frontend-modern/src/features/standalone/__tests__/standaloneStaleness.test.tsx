import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createStore } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { AgentsMachinesTable } from '../AgentsMachinesTable';
import { StandaloneVirtualMachinesTable } from '../StandaloneVirtualMachinesTable';
import {
  describeCollectionErrorStandaloneMachines,
  describeStaleStandaloneMachines,
  describeStaleStandaloneVMs,
  getAgentReadingsLastKnownReason,
  getStandaloneMachineStaleness,
  getStandaloneMachineStatusIndicator,
  getStandaloneVMStaleness,
  hasExplicitBackendAgentStaleness,
} from '../standaloneStaleness';
import {
  buildStandalonePostureSummary,
  getStandaloneResourceStatusIndicator,
  sortStandaloneResourcesByAttention,
} from '../standalonePageModel';
import { getResourceMetricsHistoryDeferredMetrics } from '@/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel';
import { filterStandaloneVMs, mapStandaloneVMStatus } from '../standaloneVmTableModel';

vi.mock('@/components/Infrastructure/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: (props: { resource: Resource }) => (
    <div data-testid={`mock-drawer-${props.resource.id}`} />
  ),
}));

vi.mock('@/api/agentMetadata', () => ({
  AgentMetadataAPI: {
    getAllMetadata: vi.fn(async () => ({})),
    deleteMetadata: vi.fn(async () => undefined),
  },
}));

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: {
    deleteAgent: vi.fn(async () => undefined),
  },
}));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} as Record<string, Alert> }),
}));

const NOW = Date.parse('2026-11-28T05:00:00Z');

const makeMachine = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: overrides.id ?? 'agent:edge-nas',
    name: overrides.name ?? 'edge-nas',
    displayName: overrides.displayName ?? overrides.name ?? 'edge-nas',
    type: 'agent',
    platformId: 'agent',
    platformType: 'agent',
    sourceType: 'agent',
    sources: ['agent'],
    status: 'online',
    lastSeen: NOW - 15_000,
    cpu: { current: 31 },
    memory: { current: 54, used: 16 * 1024 ** 3, total: 32 * 1024 ** 3 },
    agent: {
      agentId: 'edge-nas',
      agentVersion: '6.10.0',
      osName: 'Ubuntu',
      osVersion: '24.04',
      stale: false,
      lastReportAt: new Date(NOW - 15_000).toISOString(),
    },
    ...overrides,
  }) as Resource;

const makeVm = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: overrides.id ?? 'agent:edge-nas:libvirt:kvm-api',
    name: overrides.name ?? 'kvm-api',
    displayName: overrides.displayName ?? overrides.name ?? 'kvm-api',
    parentId: overrides.parentId ?? 'agent:edge-nas',
    parentName: overrides.parentName ?? 'edge-nas',
    type: 'vm',
    platformId: 'agent',
    platformType: 'agent',
    sourceType: 'agent',
    sources: ['agent'],
    technology: 'libvirt',
    status: 'online',
    lastSeen: NOW - 15_000,
    virtualMachine: { runtimeState: 'running', hypervisor: 'libvirt', vcpus: 4 },
    ...overrides,
  }) as Resource;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: NOW });
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();
    },
  );
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('standaloneStaleness helpers', () => {
  it('detects backend telemetry_stale and sourceStatus.agent impairment even when agent.stale is false and lastSeen looks recent', () => {
    const backendStale = makeMachine({
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '16m' }] },
      sourceStatus: {
        agent: {
          status: 'stale',
          lastSeen: new Date(NOW - 16 * 60_000).toISOString(),
          error: 'agent heartbeat timed out',
        },
      },
      agent: {
        agentVersion: '6.10.0',
        stale: false,
        lastReportAt: new Date(NOW - 16 * 60_000).toISOString(),
      },
    });

    const notice = getStandaloneMachineStaleness(backendStale, NOW);
    expect(notice).not.toBeNull();
    expect(notice?.badge).toBe('Stale · 16m');
    expect(notice?.compactBadge).toBe('Stale');
    expect(notice?.detail).toContain('Agent has stopped reporting.');
    expect(notice?.detail).toContain('Last error: agent heartbeat timed out.');
    expect(getStandaloneMachineStatusIndicator(backendStale, NOW)).toEqual({
      variant: 'warning',
      label: 'Stale',
    });
  });

  it('does not mark offline or awaiting-first-report machines as stale', () => {
    const offline = makeMachine({
      status: 'offline',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
    });
    const pending = makeMachine({
      status: 'unknown',
      sourceStatus: { agent: { status: 'pending' } },
      agent: { stale: true },
    });

    expect(getStandaloneMachineStaleness(offline, NOW)).toBeNull();
    expect(getStandaloneMachineStaleness(pending, NOW)).toBeNull();
    expect(getStandaloneMachineStatusIndicator(offline, NOW).variant).toBe('danger');
  });

  it('keeps never-polled unknown or pending agent sources quiet without an error while surfacing explicit errors', () => {
    const unknownMachine = makeMachine({
      status: 'online',
      sourceStatus: { agent: { status: 'unknown' } },
    });
    const pendingOnlineMachine = makeMachine({
      status: 'online',
      sourceStatus: { agent: { status: 'pending' } },
    });
    const erroredUnknownMachine = makeMachine({
      status: 'online',
      sourceStatus: { agent: { status: 'unknown', error: 'TLS handshake failed' } },
    });
    const unknownVm = makeVm({
      sourceStatus: { agent: { status: 'unknown' } },
    });
    const pendingVm = makeVm({
      sourceStatus: { agent: { status: 'pending' } },
    });
    const erroredVm = makeVm({
      sourceStatus: { agent: { status: 'unknown', error: 'libvirt socket timeout' } },
    });

    expect(getStandaloneMachineStaleness(unknownMachine, NOW)).toBeNull();
    expect(getStandaloneMachineStaleness(pendingOnlineMachine, NOW)).toBeNull();
    expect(hasExplicitBackendAgentStaleness(unknownMachine)).toBe(false);
    expect(hasExplicitBackendAgentStaleness(pendingOnlineMachine)).toBe(false);
    expect(getStandaloneMachineStaleness(erroredUnknownMachine, NOW)).toMatchObject({
      kind: 'collection-error',
      badge: 'Collection error',
      compactBadge: 'Collection error',
      detailLead: 'Agent collection failed.',
      error: 'TLS handshake failed',
    });
    expect(getStandaloneMachineStatusIndicator(erroredUnknownMachine, NOW)).toEqual({
      variant: 'warning',
      label: 'Collection error',
    });
    expect(hasExplicitBackendAgentStaleness(erroredUnknownMachine)).toBe(true);

    expect(getStandaloneVMStaleness(unknownVm, undefined, NOW)).toBeNull();
    expect(getStandaloneVMStaleness(pendingVm, undefined, NOW)).toBeNull();
    expect(getStandaloneVMStaleness(erroredVm, undefined, NOW)).toMatchObject({
      badge: 'stale',
      error: 'libvirt socket timeout',
    });
  });

  it('ignores unrelated stale availability or docker sources when the Pulse Agent source is online', () => {
    const healthyAgentWithStaleAvailability = makeMachine({
      id: 'agent:edge-live',
      name: 'edge-live',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(NOW).toISOString() },
        availability: { status: 'stale', lastSeen: new Date(NOW - 12 * 60_000).toISOString() },
      },
    });
    const noAgentSourceWithStaleDocker = makeMachine({
      id: 'agent:docker-only-stale',
      name: 'docker-only-stale',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '9m' }] },
      sourceStatus: {
        docker: { status: 'stale', lastSeen: new Date(NOW - 9 * 60_000).toISOString() },
      },
    });
    const vmWithStaleAvailability = makeVm({
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(NOW).toISOString() },
        availability: { status: 'stale', lastSeen: new Date(NOW - 12 * 60_000).toISOString() },
      },
    });

    expect(getStandaloneMachineStaleness(healthyAgentWithStaleAvailability, NOW)).toBeNull();
    expect(hasExplicitBackendAgentStaleness(healthyAgentWithStaleAvailability)).toBe(false);
    expect(getStandaloneMachineStatusIndicator(healthyAgentWithStaleAvailability, NOW)).toEqual({
      variant: 'success',
      label: 'Online',
    });
    expect(getStandaloneMachineStaleness(noAgentSourceWithStaleDocker, NOW)).toBeNull();
    expect(hasExplicitBackendAgentStaleness(noAgentSourceWithStaleDocker)).toBe(false);
    expect(
      getStandaloneVMStaleness(vmWithStaleAvailability, healthyAgentWithStaleAvailability, NOW),
    ).toBeNull();
  });

  it('propagates parent host staleness and VM telemetry_stale to standalone VMs', () => {
    const staleHost = makeMachine({
      id: 'agent:lab-unraid',
      name: 'lab-unraid',
      lastSeen: NOW - 14 * 60_000,
      agent: { stale: true, lastReportAt: new Date(NOW - 14 * 60_000).toISOString() },
    });
    const vmOnStaleHost = makeVm({
      id: 'agent:lab-unraid:libvirt:kvm-billing',
      name: 'kvm-billing',
      parentId: 'agent:lab-unraid',
      parentName: 'lab-unraid',
      sourceStatus: { agent: { status: 'online' } },
    });

    const notice = getStandaloneVMStaleness(vmOnStaleHost, staleHost, NOW);
    expect(notice?.badge).toBe('stale · 14m');
    expect(mapStandaloneVMStatus(vmOnStaleHost, staleHost, NOW)).toBe('attention');

    const machinesById = new Map([[staleHost.id, staleHost]]);
    expect(
      filterStandaloneVMs(
        [vmOnStaleHost],
        'stale',
        'attention',
        machinesById,
        undefined,
        undefined,
        NOW,
      ).map((vm) => vm.id),
    ).toEqual([vmOnStaleHost.id]);
  });

  it('formats deduplicated stale source banners for machines and VMs', () => {
    expect(
      describeStaleStandaloneMachines([
        { name: 'edge-nas', age: '16m' },
        { name: 'lab-unraid', age: '14m' },
      ]),
    ).toContain('edge-nas (16m) and lab-unraid (14m)');
    expect(
      describeStaleStandaloneVMs([
        { name: 'lab-unraid', age: '14m' },
        { name: 'lab-unraid', age: '14m' },
      ]),
    ).toContain('lab-unraid (14m)');
  });

  it('ranks never-reported and longest-silent hosts first and keeps longest duplicate VM host staleness', () => {
    const machineBanner = describeStaleStandaloneMachines(
      [
        { name: 'alpha-edge', age: '8m', lastReadingMs: NOW - 8 * 60_000 },
        { name: 'bravo-nas', age: '12m', lastReadingMs: NOW - 12 * 60_000 },
        { name: 'charlie-lab', age: '25m', lastReadingMs: null },
        { name: 'delta-vault', age: '42m', lastReadingMs: NOW - 42 * 60_000 },
        { name: 'zulu-never', age: null, lastReadingMs: null },
      ],
      NOW,
    );
    expect(machineBanner).toContain(
      'Telemetry is stale for zulu-never (no reading time reported), delta-vault (42m), charlie-lab (25m), +2 more.',
    );

    const vmBanner = describeStaleStandaloneVMs(
      [
        { name: 'alpha-edge', age: '8m', lastReadingMs: NOW - 8 * 60_000 },
        { name: 'bravo-nas', age: '12m', lastReadingMs: NOW - 12 * 60_000 },
        { name: 'charlie-lab', age: '15m', lastReadingMs: NOW - 15 * 60_000 },
        { name: 'charlie-lab', age: '25m', lastReadingMs: null },
        { name: 'delta-vault', age: '42m', lastReadingMs: NOW - 42 * 60_000 },
        { name: 'zulu-never', age: null, lastReadingMs: null },
      ],
      NOW,
    );
    expect(vmBanner).toContain(
      'Host agent telemetry is stale for zulu-never (no reading time reported), delta-vault (42m), charlie-lab (25m), +2 more.',
    );
  });

  it('treats Go zero timestamps as unset and falls back to VM sourceStatus.agent.lastSeen', () => {
    const zeroTime = '0001-01-01T00:00:00Z';
    const neverReportedMachine = makeMachine({
      id: 'agent:zulu-never',
      name: 'zulu-never',
      lastSeen: Date.parse(zeroTime),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '' }] },
      sourceStatus: { agent: { status: 'unknown', lastSeen: zeroTime, error: 'TLS failed' } },
      agent: { agentVersion: '6.10.0', stale: true },
    });
    const machineNotice = getStandaloneMachineStaleness(neverReportedMachine, NOW);
    expect(machineNotice?.kind).toBe('stale');
    expect(machineNotice?.age).toBeNull();
    expect(machineNotice?.lastReadingMs).toBeNull();
    expect(machineNotice?.badge).toBe('Stale data');

    const vmWithAgentLastSeenOnly = makeVm({
      id: 'agent:edge-nas:libvirt:kvm-solo',
      name: 'kvm-solo',
      sourceStatus: {
        agent: {
          status: 'stale',
          lastSeen: new Date(NOW - 19 * 60_000).toISOString(),
        },
      },
    });
    const vmNotice = getStandaloneVMStaleness(vmWithAgentLastSeenOnly, undefined, NOW);
    expect(vmNotice?.age).toBe('19m');
    expect(vmNotice?.lastReadingMs).toBe(NOW - 19 * 60_000);
    expect(vmNotice?.badge).toBe('stale · 19m');
  });
});

describe('AgentsMachinesTable stale telemetry presentation', () => {
  it('surfaces backend-stale hosts in Degraded with banner, inline cue, searchable error, drawer notice, and clears on recovery', async () => {
    const [machines, setMachines] = createStore<Resource[]>([
      makeMachine({
        id: 'agent:edge-nas',
        name: 'edge-nas',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '16m' }] },
        sourceStatus: {
          agent: {
            status: 'stale',
            lastSeen: new Date(NOW - 16 * 60_000).toISOString(),
            error: 'agent heartbeat timed out',
          },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(NOW - 16 * 60_000).toISOString(),
        },
      }),
      makeMachine({ id: 'agent:prod-worker', name: 'prod-worker' }),
    ]);

    render(() => (
      <AgentsMachinesTable
        resources={machines}
        emptyIcon={<span />}
        emptyTitle="No machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /Telemetry is stale for edge-nas \(16m\)/,
    );
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 1' })).toBeInTheDocument();
    expect(document.querySelectorAll('[data-agent-machine-stale-cue]')).toHaveLength(1);

    // Search matches stale error text
    const search = screen.getByPlaceholderText('Search machines');
    await fireEvent.input(search, { target: { value: 'heartbeat timed out' } });
    expect(document.querySelectorAll('[data-agents-machine-row]')).toHaveLength(1);
    await fireEvent.input(search, { target: { value: '' } });

    // Expanding stale machine shows inline drawer notice
    await fireEvent.click(document.querySelector('[data-agents-machine-row="agent:edge-nas"]')!);
    expect(screen.getByTestId('agent-machine-stale-notice')).toHaveTextContent(
      /Last error: agent heartbeat timed out\./,
    );

    // Live recovery clears banner, row cue, and drawer notice
    setMachines(0, {
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: { agent: { status: 'online', lastSeen: new Date(NOW).toISOString() } },
      lastSeen: NOW,
      agent: { agentVersion: '6.10.0', stale: false, lastReportAt: new Date(NOW).toISOString() },
    });
    expect(screen.queryByTestId('agent-machines-stale-banner')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-machine-stale-notice')).not.toBeInTheDocument();
    expect(document.querySelectorAll('[data-agent-machine-stale-cue]')).toHaveLength(0);
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeInTheDocument();
  });

  it('qualifies stale machine temperatures as last-known and keeps live agents with stale availability healthy', async () => {
    const [machines, setMachines] = createStore<Resource[]>([
      makeMachine({
        id: 'agent:stale-temp',
        name: 'stale-temp',
        temperature: 76,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '16m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 16 * 60_000).toISOString() },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: true,
          lastReportAt: new Date(NOW - 16 * 60_000).toISOString(),
        },
      }),
      makeMachine({
        id: 'agent:live-with-stale-probe',
        name: 'live-with-stale-probe',
        temperature: 48,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '11m' }] },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(NOW).toISOString() },
          availability: { status: 'stale', lastSeen: new Date(NOW - 11 * 60_000).toISOString() },
        },
      }),
    ]);

    render(() => (
      <AgentsMachinesTable
        resources={machines}
        emptyIcon={<span />}
        emptyTitle="No machines"
        emptyDescription="Empty"
      />
    ));

    await fireEvent.click(screen.getByRole('button', { name: 'View' }));
    const viewDialog = screen.getByRole('region', { name: 'View preferences' });
    await fireEvent.click(within(viewDialog).getByTitle('Choose which columns to display'));
    await fireEvent.click(screen.getByLabelText('Temp'));

    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 1' })).toBeInTheDocument();
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(/stale-temp/);
    expect(screen.getByTestId('agent-machines-stale-banner')).not.toHaveTextContent(
      /live-with-stale-probe/,
    );

    const staleRow = document.querySelector('[data-agents-machine-row="agent:stale-temp"]')!;
    const liveRow = document.querySelector(
      '[data-agents-machine-row="agent:live-with-stale-probe"]',
    )!;
    expect(staleRow.querySelector('[data-temperature-reading="last-known"]')).toHaveTextContent(
      /76°C/,
    );
    expect(liveRow.querySelector('[data-temperature-reading="last-known"]')).toBeNull();

    setMachines(0, {
      health: { verdict: 'ok', reasons: [] },
      sourceStatus: { agent: { status: 'online', lastSeen: new Date(NOW).toISOString() } },
      lastSeen: NOW,
      agent: { agentVersion: '6.10.0', stale: false, lastReportAt: new Date(NOW).toISOString() },
    });
    expect(staleRow.querySelector('[data-temperature-reading="last-known"]')).toBeNull();
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeInTheDocument();
  });

  it('orders never-reported and longest-silent machines first, suppresses Go zero lastSeen, and ticks live', () => {
    const zeroTime = '0001-01-01T00:00:00Z';
    const machines: Resource[] = [
      makeMachine({
        id: 'agent:alpha-edge',
        name: 'alpha-edge',
        lastSeen: NOW - 8 * 60_000,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '8m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 8 * 60_000).toISOString() },
        },
        agent: { stale: true, lastReportAt: new Date(NOW - 8 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:bravo-nas',
        name: 'bravo-nas',
        lastSeen: NOW - 12 * 60_000,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 12 * 60_000).toISOString() },
        },
        agent: { stale: true, lastReportAt: new Date(NOW - 12 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:charlie-lab',
        name: 'charlie-lab',
        lastSeen: NOW - 15 * 60_000,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 15 * 60_000).toISOString() },
        },
        agent: { stale: true, lastReportAt: new Date(NOW - 15 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:delta-vault',
        name: 'delta-vault',
        lastSeen: NOW - 42 * 60_000,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '42m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 42 * 60_000).toISOString() },
        },
        agent: { stale: true, lastReportAt: new Date(NOW - 42 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:zulu-never',
        name: 'zulu-never',
        lastSeen: Date.parse(zeroTime),
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '' }] },
        sourceStatus: {
          agent: { status: 'unknown', lastSeen: zeroTime, error: 'TLS handshake failed' },
        },
        agent: { stale: true },
      }),
    ];

    render(() => (
      <AgentsMachinesTable
        resources={machines}
        emptyIcon={<span />}
        emptyTitle="No machines"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveAttribute('role', 'status');
    expect(screen.getByTestId('agent-machines-stale-banner-detail')).toHaveAttribute(
      'aria-live',
      'off',
    );
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /Telemetry is stale for zulu-never \(no reading time reported\), delta-vault \(42m\), charlie-lab \(15m\), \+2 more\./,
    );
    const zuluRow = document.querySelector('[data-agents-machine-row="agent:zulu-never"]')!;
    expect(zuluRow).not.toHaveTextContent(/739954d/);

    const deltaRow = document.querySelector('[data-agents-machine-row="agent:delta-vault"]')!;
    fireEvent.click(deltaRow);
    expect(screen.getByTestId('agent-machine-stale-notice')).toHaveAttribute('role', 'status');
    expect(screen.getByTestId('agent-machine-stale-notice-detail')).toHaveAttribute(
      'aria-live',
      'off',
    );
    expect(screen.getByTestId('agent-machine-stale-notice-detail')).toHaveTextContent(
      /Last report 42m ago\./,
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /Telemetry is stale for zulu-never \(no reading time reported\), delta-vault \(43m\), charlie-lab \(16m\), \+2 more\./,
    );
    expect(screen.getByTestId('agent-machine-stale-notice-detail')).toHaveTextContent(
      /Last report 43m ago\./,
    );
  });

  it('separates explicit agent collection errors from quiet staleness across banners, rows, Agent tags, search, drawers, and History', async () => {
    const [machines, setMachines] = createStore<Resource[]>([
      makeMachine({
        id: 'agent:nas-auth-01',
        name: 'nas-auth-01',
        lastSeen: NOW - 18 * 60_000,
        sourceStatus: {
          agent: {
            status: 'unauthorized',
            lastSeen: new Date(NOW - 18 * 60_000).toISOString(),
            error: 'API token rejected by host agent',
          },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(NOW - 18 * 60_000).toISOString(),
        },
      }),
      makeMachine({
        id: 'agent:edge-err-02',
        name: 'edge-err-02',
        lastSeen: NOW - 12 * 60_000,
        sourceStatus: {
          agent: {
            status: 'error',
            lastSeen: new Date(NOW - 12 * 60_000).toISOString(),
            error: 'collector probe failed: permission denied',
          },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(NOW - 12 * 60_000).toISOString(),
        },
      }),
      makeMachine({
        id: 'agent:unaged-unauth-03',
        name: 'unaged-unauth-03',
        lastSeen: Date.parse('0001-01-01T00:00:00Z'),
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '43m' }] },
        sourceStatus: {
          agent: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
          availability: { status: 'stale', lastSeen: new Date(NOW - 43 * 60_000).toISOString() },
        },
        agent: { agentVersion: '6.10.0', stale: false },
      }),
      makeMachine({
        id: 'agent:lab-quiet-04',
        name: 'lab-quiet-04',
        lastSeen: NOW - 25 * 60_000,
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 25 * 60_000).toISOString() },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: true,
          lastReportAt: new Date(NOW - 25 * 60_000).toISOString(),
        },
      }),
      makeMachine({ id: 'agent:prod-live-05', name: 'prod-live-05' }),
    ]);

    expect(
      describeCollectionErrorStandaloneMachines(
        [
          { name: 'nas-auth-01', age: '18m', lastReadingMs: NOW - 18 * 60_000 },
          { name: 'edge-err-02', age: '12m', lastReadingMs: NOW - 12 * 60_000 },
        ],
        NOW,
      ),
    ).toBe(
      'Agent collection failed for nas-auth-01 (18m) and edge-err-02 (12m). CPU, memory, disk, and sensor readings shown are last known values until collection recovers.',
    );

    // Unaged unauthorized host does not borrow unrelated availability staleness age (43m).
    const unagedNotice = getStandaloneMachineStaleness(machines[2], NOW);
    expect(unagedNotice).toMatchObject({
      kind: 'collection-error',
      badge: 'Collection error',
      compactBadge: 'Collection error',
      age: null,
      detailLead: 'Agent authentication failed.',
    });
    expect(unagedNotice?.detail).not.toContain('43m');

    // Deferred History carries the collection-error detail instead of quiet staleness wording.
    const deferredAuth = getResourceMetricsHistoryDeferredMetrics(machines[0], NOW);
    expect(deferredAuth.cpu?.message).toContain('Agent authentication failed.');
    expect(deferredAuth.cpu?.message).toContain('API token rejected by host agent');
    const deferredErr = getResourceMetricsHistoryDeferredMetrics(machines[1], NOW);
    expect(deferredErr.cpu?.message).toContain('Agent collection failed.');
    expect(deferredErr.cpu?.message).toContain('collector probe failed: permission denied');

    render(() => (
      <AgentsMachinesTable
        resources={machines}
        emptyIcon={<span />}
        emptyTitle="No machines"
        emptyDescription="Empty"
      />
    ));

    // Separate collection-error and quiet-stale banners render independently.
    expect(screen.getByTestId('agent-machines-collection-error-banner')).toHaveAttribute(
      'role',
      'status',
    );
    expect(screen.getByTestId('agent-machines-collection-error-banner-detail')).toHaveAttribute(
      'aria-live',
      'off',
    );
    expect(screen.getByTestId('agent-machines-collection-error-banner')).toHaveTextContent(
      /Agent collection failed for unaged-unauth-03 \(no reading time reported\), nas-auth-01 \(18m\), and edge-err-02 \(12m\)\./,
    );
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /Telemetry is stale for lab-quiet-04 \(25m\)\./,
    );

    // Row indicators, inline cues, and Agent column tags distinguish collection errors from quiet staleness.
    const authRow = document.querySelector('[data-agents-machine-row="agent:nas-auth-01"]')!;
    const errRow = document.querySelector('[data-agents-machine-row="agent:edge-err-02"]')!;
    const quietRow = document.querySelector('[data-agents-machine-row="agent:lab-quiet-04"]')!;
    expect(
      within(authRow as HTMLElement).getByRole('img', { name: 'Collection error' }),
    ).toBeInTheDocument();
    expect(
      authRow.querySelector('[data-agent-machine-freshness="collection-error"]'),
    ).toHaveTextContent(/Collection error · 18m/);
    expect(authRow).toHaveTextContent(/6\.10\.0\s*\(error\)/);
    expect(
      errRow.querySelector('[data-agent-machine-freshness="collection-error"]'),
    ).toHaveTextContent(/Collection error · 12m/);
    expect(quietRow.querySelector('[data-agent-machine-freshness="stale"]')).toHaveTextContent(
      /Stale · 25m/,
    );
    expect(quietRow).toHaveTextContent(/6\.10\.0\s*\(stale\)/);

    // Search for "collection error" matches only collection-error hosts (including unaged unauthorized).
    const search = screen.getByPlaceholderText('Search machines');
    await fireEvent.input(search, { target: { value: 'collection error' } });
    expect(
      Array.from(document.querySelectorAll('[data-agents-machine-row]')).map((el) =>
        el.getAttribute('data-agents-machine-row'),
      ),
    ).toEqual(['agent:edge-err-02', 'agent:nas-auth-01', 'agent:unaged-unauth-03']);

    // Search for "stale data" still finds all impaired machines (collection errors and quiet stale).
    await fireEvent.input(search, { target: { value: 'stale data' } });
    expect(document.querySelectorAll('[data-agents-machine-row]')).toHaveLength(4);
    await fireEvent.input(search, { target: { value: '' } });

    // Expanding unauthorized row shows Agent authentication failed notice.
    await fireEvent.click(authRow);
    expect(screen.getByTestId('agent-machine-stale-notice')).toHaveTextContent(
      /Agent authentication failed\. Last report 18m ago\. Showing last known readings\. Last error: API token rejected by host agent\./,
    );

    // Live ticks advance both banners.
    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('agent-machines-collection-error-banner')).toHaveTextContent(
      /nas-auth-01 \(19m\), and edge-err-02 \(13m\)/,
    );
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /lab-quiet-04 \(26m\)/,
    );

    // Recovery of collection-error hosts clears only the collection-error banner while keeping quiet staleness visible.
    for (const index of [0, 1, 2]) {
      setMachines(index, {
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(NOW + 60_000).toISOString() },
        },
        lastSeen: NOW + 60_000,
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(NOW + 60_000).toISOString(),
        },
      });
    }
    expect(screen.queryByTestId('agent-machines-collection-error-banner')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-machines-stale-banner')).toHaveTextContent(
      /Telemetry is stale for lab-quiet-04 \(26m\)\./,
    );
  });
});

describe('StandaloneVirtualMachinesTable stale telemetry presentation', () => {
  it('flags VMs on stale hosts with banner, Attention bucket, stale dot title, drawer notice, and clears on recovery', async () => {
    const [machines, setMachines] = createStore<Resource[]>([
      makeMachine({
        id: 'agent:lab-unraid',
        name: 'lab-unraid',
        lastSeen: NOW - 14 * 60_000,
        agent: { stale: true, lastReportAt: new Date(NOW - 14 * 60_000).toISOString() },
      }),
      makeMachine({ id: 'agent:prod-worker', name: 'prod-worker' }),
    ]);
    const vms = [
      makeVm({
        id: 'agent:lab-unraid:libvirt:kvm-billing',
        name: 'kvm-billing',
        parentId: 'agent:lab-unraid',
        parentName: 'lab-unraid',
      }),
      makeVm({
        id: 'agent:prod-worker:libvirt:kvm-fresh-db',
        name: 'kvm-fresh-db',
        parentId: 'agent:prod-worker',
        parentName: 'prod-worker',
      }),
    ];

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={vms}
        machines={machines}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTestId('standalone-vms-stale-banner')).toHaveTextContent(
      /Host agent telemetry is stale for lab-unraid \(14m\)/,
    );
    expect(screen.getByRole('button', { name: 'Running, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 1' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Running · Stale' })).toBeInTheDocument();

    // Expanding stale VM shows inline drawer notice
    await fireEvent.click(
      document.querySelector('[data-standalone-vm-row="agent:lab-unraid:libvirt:kvm-billing"]')!,
    );
    expect(screen.getByTestId('standalone-vm-stale-notice')).toHaveTextContent(
      /Host agent has not reported recently \(14m ago\)/,
    );

    // Parent host recovery clears banner and moves VM back to Running
    setMachines(0, {
      lastSeen: NOW,
      agent: { stale: false, lastReportAt: new Date(NOW).toISOString() },
    });
    expect(screen.queryByTestId('standalone-vms-stale-banner')).not.toBeInTheDocument();
    expect(screen.queryByTestId('standalone-vm-stale-notice')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Running, 2' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 0' })).toBeInTheDocument();
  });

  it('orders never-reported and longest-silent VM hosts first, keeps longest per-host staleness, and ticks live', () => {
    const zeroTime = '0001-01-01T00:00:00Z';
    const machines: Resource[] = [
      makeMachine({
        id: 'agent:alpha-edge',
        name: 'alpha-edge',
        lastSeen: NOW - 8 * 60_000,
        agent: { stale: true, lastReportAt: new Date(NOW - 8 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:bravo-nas',
        name: 'bravo-nas',
        lastSeen: NOW - 12 * 60_000,
        agent: { stale: true, lastReportAt: new Date(NOW - 12 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:charlie-lab',
        name: 'charlie-lab',
        lastSeen: NOW - 15 * 60_000,
        agent: { stale: true, lastReportAt: new Date(NOW - 15 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:delta-vault',
        name: 'delta-vault',
        lastSeen: NOW - 42 * 60_000,
        agent: { stale: true, lastReportAt: new Date(NOW - 42 * 60_000).toISOString() },
      }),
      makeMachine({
        id: 'agent:zulu-never',
        name: 'zulu-never',
        lastSeen: Date.parse(zeroTime),
        sourceStatus: { agent: { status: 'unknown', lastSeen: zeroTime, error: 'TLS failed' } },
        agent: { stale: true },
      }),
    ];
    const vms: Resource[] = [
      makeVm({
        id: 'vm:alpha',
        name: 'kvm-alpha',
        parentId: 'agent:alpha-edge',
        parentName: 'alpha-edge',
      }),
      makeVm({
        id: 'vm:bravo',
        name: 'kvm-bravo',
        parentId: 'agent:bravo-nas',
        parentName: 'bravo-nas',
      }),
      makeVm({
        id: 'vm:charlie-1',
        name: 'kvm-charlie-1',
        parentId: 'agent:charlie-lab',
        parentName: 'charlie-lab',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
      }),
      makeVm({
        id: 'vm:charlie-2',
        name: 'kvm-charlie-2',
        parentId: 'agent:charlie-lab',
        parentName: 'charlie-lab',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '25m' }] },
      }),
      makeVm({
        id: 'vm:delta',
        name: 'kvm-delta',
        parentId: 'agent:delta-vault',
        parentName: 'delta-vault',
      }),
      makeVm({
        id: 'vm:zulu',
        name: 'kvm-zulu',
        parentId: 'agent:zulu-never',
        parentName: 'zulu-never',
        sourceStatus: { agent: { status: 'unknown', error: 'libvirt socket timeout' } },
      }),
    ];

    render(() => (
      <StandaloneVirtualMachinesTable
        vms={vms}
        machines={machines}
        emptyIcon={<span />}
        emptyTitle="No VMs"
        emptyDescription="Empty"
      />
    ));

    expect(screen.getByTestId('standalone-vms-stale-banner')).toHaveAttribute('role', 'status');
    expect(screen.getByTestId('standalone-vms-stale-banner-detail')).toHaveAttribute(
      'aria-live',
      'off',
    );
    expect(screen.getByTestId('standalone-vms-stale-banner')).toHaveTextContent(
      /Host agent telemetry is stale for zulu-never \(no reading time reported\), delta-vault \(42m\), charlie-lab \(25m\), \+2 more\./,
    );
    expect(document.querySelector('[data-standalone-vm-row="vm:zulu"]')).not.toHaveTextContent(
      /739954d/,
    );

    const deltaVmRow = document.querySelector('[data-standalone-vm-row="vm:delta"]')!;
    fireEvent.click(deltaVmRow);
    expect(screen.getByTestId('standalone-vm-stale-notice')).toHaveAttribute('role', 'status');
    expect(screen.getByTestId('standalone-vm-stale-notice-detail')).toHaveAttribute(
      'aria-live',
      'off',
    );
    expect(screen.getByTestId('standalone-vm-stale-notice-detail')).toHaveTextContent(
      /\(42m ago\)/,
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('standalone-vms-stale-banner')).toHaveTextContent(
      /Host agent telemetry is stale for zulu-never \(no reading time reported\), delta-vault \(43m\), charlie-lab \(25m\), \+2 more\./,
    );
    expect(screen.getByTestId('standalone-vm-stale-notice-detail')).toHaveTextContent(
      /\(43m ago\)/,
    );
  });

  it('anchors default standalone staleness evaluation to synced server time under skewed browser clocks', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedFastMs = serverMs + 3_600_000;
    vi.setSystemTime(skewedFastMs);

    try {
      const liveAgent = makeMachine({
        id: 'agent:skew-live',
        name: 'skew-live',
        lastSeen: serverMs - 30_000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(serverMs - 30_000).toISOString() },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(serverMs - 30_000).toISOString(),
        },
      });
      const staleAgent = makeMachine({
        id: 'agent:skew-stale',
        name: 'skew-stale',
        lastSeen: serverMs - 25 * 60_000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(serverMs - 25 * 60_000).toISOString() },
        },
        agent: {
          agentVersion: '6.10.0',
          stale: false,
          lastReportAt: new Date(serverMs - 25 * 60_000).toISOString(),
        },
      });

      // Before sync, +1h fast clock falsely marks liveAgent stale.
      expect(getStandaloneMachineStaleness(liveAgent)?.badge).toBe('Stale · 1h');

      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedFastMs - 20,
        responseReceivedAtMs: skewedFastMs,
      });

      expect(getStandaloneMachineStaleness(liveAgent)).toBeNull();
      expect(getStandaloneMachineStaleness(staleAgent)?.badge).toBe('Stale · 25m');
      expect(
        describeStaleStandaloneMachines([
          { name: 'skew-stale', age: null, lastReadingMs: serverMs - 25 * 60_000 },
        ]),
      ).toContain('skew-stale (25m)');

      // Under a -1h slow clock, synced server time still detects genuine staleness.
      resetServerClockOffset();
      const skewedSlowMs = serverMs - 3_600_000;
      vi.setSystemTime(skewedSlowMs);
      expect(getStandaloneMachineStaleness(staleAgent)).toBeNull();

      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedSlowMs - 20,
        responseReceivedAtMs: skewedSlowMs,
      });
      expect(getStandaloneMachineStaleness(staleAgent)?.badge).toBe('Stale · 25m');
    } finally {
      resetServerClockOffset();
    }
  });

  it('prefers agent-owned report timestamps over stale multi-source lastSeen and aligns posture and attention sort with canonical sourceStatus', () => {
    const hybridLive = makeMachine({
      id: 'agent:hybrid-live',
      name: 'hybrid-live',
      lastSeen: NOW - 12 * 60_000,
      sources: ['agent', 'docker'],
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(NOW - 20_000).toISOString() },
        docker: { status: 'stale', lastSeen: new Date(NOW - 12 * 60_000).toISOString() },
      },
      agent: {
        agentVersion: '6.11.0',
        stale: false,
        lastReportAt: new Date(NOW - 20_000).toISOString(),
      },
    });
    const canonicalStale = makeMachine({
      id: 'agent:canonical-stale',
      name: 'canonical-stale',
      lastSeen: NOW - 15_000,
      sourceStatus: {
        agent: { status: 'stale', lastSeen: new Date(NOW - 18 * 60_000).toISOString() },
      },
      agent: {
        agentVersion: '6.11.0',
        stale: false,
        lastReportAt: new Date(NOW - 18 * 60_000).toISOString(),
      },
    });
    const collectionError = makeMachine({
      id: 'agent:collection-err',
      name: 'collection-err',
      lastSeen: NOW - 15_000,
      sourceStatus: {
        agent: {
          status: 'unauthorized',
          lastSeen: new Date(NOW - 12 * 60_000).toISOString(),
          error: 'agent token revoked',
        },
      },
      agent: {
        agentVersion: '6.11.0',
        stale: false,
        lastReportAt: new Date(NOW - 12 * 60_000).toISOString(),
      },
    });

    expect(getStandaloneMachineStaleness(hybridLive, NOW)).toBeNull();
    expect(getStandaloneResourceStatusIndicator(hybridLive, NOW)).toEqual({
      variant: 'success',
      label: 'Online',
    });
    expect(getStandaloneResourceStatusIndicator(canonicalStale, NOW)).toEqual({
      variant: 'warning',
      label: 'Stale',
    });
    expect(getStandaloneResourceStatusIndicator(collectionError, NOW)).toEqual({
      variant: 'warning',
      label: 'Collection error',
    });

    expect(
      buildStandalonePostureSummary([hybridLive, canonicalStale, collectionError], NOW),
    ).toMatchObject({
      total: 3,
      normal: 1,
      warning: 2,
      attention: 2,
    });
    expect(
      sortStandaloneResourcesByAttention([hybridLive, canonicalStale, collectionError], NOW).map(
        (item) => item.id,
      ),
    ).toEqual(['agent:canonical-stale', 'agent:collection-err', 'agent:hybrid-live']);
  });

  it('derives last-known reasons for standalone and hybrid agents from canonical sourceStatus without false-triggering on unrelated stale sources', () => {
    const staleCanonical = makeMachine({
      sourceStatus: {
        agent: { status: 'stale', lastSeen: new Date(NOW - 18 * 60_000).toISOString() },
      },
      agent: { stale: false },
    });
    const collectionFailed = makeMachine({
      sourceStatus: { agent: { status: 'unauthorized', error: 'token revoked' } },
      agent: { stale: false },
    });
    const hybridTrueNASWithStaleAgent = makeMachine({
      id: 'truenas:nas-01',
      platformType: 'truenas',
      sources: ['truenas', 'agent'],
      sourceStatus: {
        truenas: { status: 'online', lastSeen: new Date(NOW - 10_000).toISOString() },
        agent: { status: 'stale', lastSeen: new Date(NOW - 19 * 60_000).toISOString() },
      },
      agent: { stale: false },
    });
    const hybridLiveAgentWithStaleDocker = makeMachine({
      sources: ['agent', 'docker'],
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(NOW - 10_000).toISOString() },
        docker: { status: 'stale', lastSeen: new Date(NOW - 12 * 60_000).toISOString() },
      },
      agent: { stale: false },
    });
    const quietPendingAgent = makeMachine({
      sourceStatus: { agent: { status: 'pending' } },
      agent: { stale: false },
    });

    expect(getAgentReadingsLastKnownReason(staleCanonical)).toBe('host agent stopped reporting');
    expect(getAgentReadingsLastKnownReason(collectionFailed)).toBe('host agent collection failed');
    expect(getAgentReadingsLastKnownReason(hybridTrueNASWithStaleAgent)).toBe(
      'host agent stopped reporting',
    );
    expect(getAgentReadingsLastKnownReason(hybridLiveAgentWithStaleDocker)).toBeUndefined();
    expect(getAgentReadingsLastKnownReason(quietPendingAgent)).toBeUndefined();
  });

  it('dims retained metric cells on stale and collection-errored machine rows and restores opacity on live recovery', () => {
    const [machines, setMachines] = createStore<Resource[]>([
      makeMachine({
        id: 'agent:live-row',
        name: 'live-row',
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(NOW - 10_000).toISOString() },
        },
      }),
      makeMachine({
        id: 'agent:stale-row',
        name: 'stale-row',
        sourceStatus: {
          agent: { status: 'stale', lastSeen: new Date(NOW - 18 * 60_000).toISOString() },
        },
        agent: {
          agentVersion: '6.11.0',
          stale: false,
          lastReportAt: new Date(NOW - 18 * 60_000).toISOString(),
        },
      }),
      makeMachine({
        id: 'agent:error-row',
        name: 'error-row',
        sourceStatus: {
          agent: {
            status: 'unauthorized',
            lastSeen: new Date(NOW - 12 * 60_000).toISOString(),
            error: 'agent token revoked',
          },
        },
        agent: {
          agentVersion: '6.11.0',
          stale: false,
          lastReportAt: new Date(NOW - 12 * 60_000).toISOString(),
        },
      }),
    ]);

    render(() => (
      <AgentsMachinesTable
        resources={machines}
        emptyIcon={<span />}
        emptyTitle="No machines"
        emptyDescription="Empty"
      />
    ));

    const dimmedCount = (id: string) =>
      document.querySelectorAll(`[data-agents-machine-row="${id}"] td.last-known-reading`).length;

    expect(dimmedCount('agent:live-row')).toBe(0);
    expect(dimmedCount('agent:stale-row')).toBeGreaterThanOrEqual(3);
    expect(dimmedCount('agent:error-row')).toBeGreaterThanOrEqual(3);

    // Live recovery restores full opacity on the recovered row.
    setMachines(1, {
      sourceStatus: { agent: { status: 'online', lastSeen: new Date(NOW).toISOString() } },
      lastSeen: NOW,
      agent: { agentVersion: '6.11.0', stale: false, lastReportAt: new Date(NOW).toISOString() },
    });
    expect(dimmedCount('agent:stale-row')).toBe(0);
    expect(dimmedCount('agent:error-row')).toBeGreaterThanOrEqual(3);
  });
});
