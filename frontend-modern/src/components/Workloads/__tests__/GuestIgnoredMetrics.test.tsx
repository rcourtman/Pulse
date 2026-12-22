import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createRoot } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GuestMetadataAPI } from '@/api/guestMetadata';
import {
  dispatchResourceMetadataChanged,
  RESOURCE_METADATA_CHANGED_EVENT,
} from '@/utils/resourceMetadataEvents';
import type { WorkloadGuest } from '@/types/workloads';
import { GuestRow } from '../GuestRow';
import { GuestIgnoredMetricsField } from '../GuestIgnoredMetricsField';
import { GuestDrawerOverview } from '../GuestDrawerOverview';
import { useWorkloadGuestMetadataState } from '../useWorkloadGuestMetadataState';
import { createWorkloadSortComparator } from '../workloadSelectors';

const mocks = vi.hoisted(() => ({
  canWriteMetadata: true,
  readOnly: false,
}));

vi.mock('@/stores/sessionCapabilities', () => ({
  sessionCanWriteMonitoringMetadata: () => mocks.canWriteMetadata,
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyIsReadOnly: () => mocks.readOnly,
}));

vi.mock('@/api/guestMetadata', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/guestMetadata')>();
  return {
    ...actual,
    GuestMetadataAPI: {
      getMetadata: vi.fn(),
      getAllMetadata: vi.fn(),
      updateMetadata: vi.fn(),
      deleteMetadata: vi.fn(),
    },
  };
});

function makeApplianceGuest(overrides: Partial<WorkloadGuest> = {}): WorkloadGuest {
  return {
    id: 'pve-lab:pve1:101',
    canonicalResourceId: 'pve:pve-lab:qemu:101',
    vmid: 101,
    name: 'cisco-c9800-cl',
    node: 'pve1',
    instance: 'pve-lab',
    type: 'qemu',
    workloadType: 'vm',
    platformType: 'proxmox-pve',
    platformScopes: ['proxmox-pve'],
    status: 'running',
    template: false,
    cpu: 0.145,
    cpus: 4,
    memory: {
      total: 16 * 1024 ** 3,
      used: 15.9 * 1024 ** 3,
      free: 0.1 * 1024 ** 3,
      usage: 99.4,
      observation: {
        state: 'current',
        source: 'status-mem',
        observedAt: new Date().toISOString(),
      },
    },
    disk: {
      total: 50 * 1024 ** 3,
      used: 17 * 1024 ** 3,
      free: 33 * 1024 ** 3,
      usage: 34,
    },
    diskRead: 0,
    diskWrite: 0,
    networkIn: 0,
    networkOut: 0,
    uptime: 86400,
    lastSeen: new Date().toISOString(),
    ...overrides,
  } as WorkloadGuest;
}

describe('Per-guest ignoredMetrics UI (#2639)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.canWriteMetadata = true;
    mocks.readOnly = false;
    if (typeof globalThis.ResizeObserver === 'undefined') {
      vi.stubGlobal(
        'ResizeObserver',
        class {
          observe() {}
          unobserve() {}
          disconnect() {}
        },
      );
    }
  });

  afterEach(() => {
    cleanup();
  });

  it('renders neutral Ignored cells in GuestRow for ignored metrics in both bars and sparklines modes', () => {
    const guest = makeApplianceGuest();
    const { container } = render(() => (
      <table>
        <tbody>
          <GuestRow
            guest={guest}
            ignoredMetrics={['memory']}
            visibleColumnIds={['name', 'cpu', 'memory', 'disk']}
            metricDisplayMode="bars"
          />
        </tbody>
      </table>
    ));

    const memCell = container.querySelector('[data-workload-col="memory"]') as HTMLElement;
    expect(memCell).toHaveTextContent('Ignored');
    expect(memCell.querySelector('[data-workload-metric-ignored="memory"]')).toBeInTheDocument();
    expect(memCell).not.toHaveTextContent('99%');
    expect(memCell).not.toHaveTextContent('May include cache');

    // Non-ignored CPU and Disk cells keep normal readings.
    const cpuCell = container.querySelector('[data-workload-col="cpu"]') as HTMLElement;
    const diskCell = container.querySelector('[data-workload-col="disk"]') as HTMLElement;
    expect(cpuCell).not.toHaveTextContent('Ignored');
    expect(diskCell).not.toHaveTextContent('Ignored');

    cleanup();

    const { container: sparkContainer } = render(() => (
      <table>
        <tbody>
          <GuestRow
            guest={guest}
            ignoredMetrics={['cpu', 'disk']}
            visibleColumnIds={['name', 'cpu', 'memory', 'disk']}
            metricDisplayMode="sparklines"
          />
        </tbody>
      </table>
    ));
    expect(
      sparkContainer.querySelector(
        '[data-workload-col="cpu"] [data-workload-metric-ignored="cpu"]',
      ),
    ).toBeInTheDocument();
    expect(
      sparkContainer.querySelector(
        '[data-workload-col="disk"] [data-workload-metric-ignored="disk"]',
      ),
    ).toBeInTheDocument();
    expect(
      sparkContainer.querySelector(
        '[data-workload-col="memory"] [data-workload-metric-ignored="memory"]',
      ),
    ).toBeNull();
  });

  it('toggles ignored metrics via GuestMetadataAPI, dispatches metadata events, and rolls back on error', async () => {
    const onChange = vi.fn();
    const events: CustomEvent[] = [];
    const listener = (event: Event) => events.push(event as CustomEvent);
    window.addEventListener(RESOURCE_METADATA_CHANGED_EVENT, listener);

    vi.mocked(GuestMetadataAPI.updateMetadata).mockResolvedValueOnce({
      id: 'pve-lab:pve1:101',
      ignoredMetrics: ['disk', 'memory'],
    });

    render(() => (
      <GuestIgnoredMetricsField
        metadataId="pve-lab:pve1:101"
        targetLabel="VM"
        ignoredMetrics={['memory']}
        onIgnoredMetricsChange={onChange}
      />
    ));

    const memCheckbox = screen.getByRole('checkbox', { name: 'Ignore Memory' });
    const diskCheckbox = screen.getByRole('checkbox', { name: 'Ignore Disk' });
    expect(memCheckbox).toBeChecked();
    expect(diskCheckbox).not.toBeChecked();

    fireEvent.click(diskCheckbox);
    await waitFor(() => {
      expect(GuestMetadataAPI.updateMetadata).toHaveBeenCalledWith('pve-lab:pve1:101', {
        ignoredMetrics: ['disk', 'memory'],
      });
    });
    expect(onChange).toHaveBeenCalledWith('pve-lab:pve1:101', ['disk', 'memory']);
    expect(events[0]?.detail).toEqual({
      metadataKind: 'guest',
      metadataId: 'pve-lab:pve1:101',
      ignoredMetrics: ['disk', 'memory'],
    });
    expect(screen.getByRole('status')).toHaveTextContent('Disk hidden from display.');

    // Error rolls back checkbox state and reports alert.
    vi.mocked(GuestMetadataAPI.updateMetadata).mockRejectedValueOnce(new Error('HTTP 500 failed'));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Ignore CPU' }));
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('HTTP 500 failed');
    });
    expect(screen.getByRole('checkbox', { name: 'Ignore CPU' })).not.toBeChecked();

    window.removeEventListener(RESOURCE_METADATA_CHANGED_EVENT, listener);
  });

  it('shows read-only ignored metrics summary when session cannot write metadata', () => {
    mocks.canWriteMetadata = false;
    render(() => (
      <GuestIgnoredMetricsField
        metadataId="pve-lab:pve1:101"
        targetLabel="VM"
        ignoredMetrics={['memory']}
      />
    ));

    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    expect(screen.getByText('Hidden from display: Memory')).toBeVisible();
    expect(
      screen.getByText('This session can view ignored metrics but not change them.'),
    ).toBeVisible();
  });

  it('omits misleading used bytes in GuestDrawerOverview facts and surfaces Ignored metrics summary', () => {
    const guest = makeApplianceGuest();
    render(() => (
      <GuestDrawerOverview
        guest={guest}
        guestOsSummary="Cisco IOS XE"
        agentHeading="Guest agent"
        agentLabel=""
        agentTitle=""
        hasAgentInfo={false}
        hasFilesystemDetails={false}
        hasNetworkInterfaces={false}
        hasOsInfo={true}
        hasWorkloadActionAgent={false}
        showInGuestAgentInstallCue={false}
        ipAddresses={['10.10.0.20']}
        networkInterfaces={[]}
        normalizedTags={[]}
        backupPresentation={null}
        workloadActionAgentTitle=""
        currentMetrics={{ cpu: 14.5, disk: 34 }}
        ignoredMetrics={['memory']}
      />
    ));

    const facts = screen.getByTestId('guest-drawer-facts');
    expect(facts).toHaveTextContent('16.0 GB RAM');
    expect(facts).not.toHaveTextContent('15.9 GB of 16.0 GB RAM');
    expect(facts).toHaveTextContent('Memory display ignored');
    expect(screen.getByTestId('guest-technical-details-sections')).toHaveTextContent(
      'Memory (hidden from display, monitoring and alerts unchanged)',
    );
  });

  it('preserves customUrl and ignoredMetrics independently across state updates and events', async () => {
    vi.mocked(GuestMetadataAPI.getAllMetadata).mockResolvedValueOnce({
      'pve-lab:pve1:101': {
        id: 'pve-lab:pve1:101',
        customUrl: 'https://wlc.example.invalid',
      },
    });

    await new Promise<void>((resolve) => {
      createRoot(async (dispose) => {
        const state = useWorkloadGuestMetadataState();
        // Wait for initial mount microtask
        await Promise.resolve();
        state.handleCustomUrlUpdate('pve-lab:pve1:101', 'https://wlc.example.invalid');
        state.handleIgnoredMetricsUpdate('pve-lab:pve1:101', ['memory']);
        expect(state.guestMetadata()['pve-lab:pve1:101']).toEqual({
          id: 'pve-lab:pve1:101',
          customUrl: 'https://wlc.example.invalid',
          ignoredMetrics: ['memory'],
        });

        // Event updating ignoredMetrics must not wipe customUrl.
        dispatchResourceMetadataChanged({
          metadataKind: 'guest',
          metadataId: 'pve-lab:pve1:101',
          ignoredMetrics: ['cpu', 'memory'],
        });
        expect(state.guestMetadata()['pve-lab:pve1:101']).toEqual({
          id: 'pve-lab:pve1:101',
          customUrl: 'https://wlc.example.invalid',
          ignoredMetrics: ['cpu', 'memory'],
        });

        // Clearing ignoredMetrics keeps customUrl; clearing customUrl removes empty entry.
        state.handleIgnoredMetricsUpdate('pve-lab:pve1:101', []);
        expect(state.guestMetadata()['pve-lab:pve1:101']).toEqual({
          id: 'pve-lab:pve1:101',
          customUrl: 'https://wlc.example.invalid',
        });
        state.handleCustomUrlUpdate('pve-lab:pve1:101', '');
        expect(state.guestMetadata()['pve-lab:pve1:101']).toBeUndefined();

        dispose();
        resolve();
      });
    });
  });

  it('sorts ignored metrics to the bottom in createWorkloadSortComparator', () => {
    const highIgnored = makeApplianceGuest({ id: 'vm-1', name: 'cisco-c9800-cl' });
    const normal = makeApplianceGuest({
      id: 'vm-2',
      name: 'ubuntu-app-01',
      memory: {
        total: 8 * 1024 ** 3,
        used: 3.7 * 1024 ** 3,
        free: 4.3 * 1024 ** 3,
        usage: 46.5,
        observation: {
          state: 'current',
          source: 'guest-agent',
          observedAt: new Date().toISOString(),
        },
      },
    });

    const descComparator = createWorkloadSortComparator('memory', 'desc', {
      isMetricIgnored: (guest, metric) => guest.id === 'vm-1' && metric === 'memory',
    })!;
    expect([highIgnored, normal].sort(descComparator).map((g) => g.id)).toEqual(['vm-2', 'vm-1']);

    const ascComparator = createWorkloadSortComparator('memory', 'asc', {
      isMetricIgnored: (guest, metric) => guest.id === 'vm-1' && metric === 'memory',
    })!;
    expect([highIgnored, normal].sort(ascComparator).map((g) => g.id)).toEqual(['vm-2', 'vm-1']);
  });
});
