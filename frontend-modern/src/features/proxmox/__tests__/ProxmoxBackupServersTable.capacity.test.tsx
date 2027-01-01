import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AlertConfig } from '@/types/alerts';
import type { Resource, ResourcePBSDatastore } from '@/types/resource';
import { resolveMetricDisplayThresholds } from '@/utils/metricThresholds';
import { canonicalizeRealtimeResource } from '@/utils/resourceStateAdapters';
import { ProxmoxBackupServersTable } from '../ProxmoxBackupServersTable';

let mockAlertConfig: AlertConfig | null = null;

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    getMetricThresholds: (
      scope: Parameters<typeof resolveMetricDisplayThresholds>[1],
      metric: Parameters<typeof resolveMetricDisplayThresholds>[2],
      resourceIds?: string | string[],
    ) => resolveMetricDisplayThresholds(mockAlertConfig, scope, metric, resourceIds),
  }),
}));

vi.mock('@/components/Infrastructure/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: () => <div>Details</div>,
}));

afterEach(() => {
  mockAlertConfig = null;
  cleanup();
});

const datastore = (patch: Record<string, unknown> = {}): ResourcePBSDatastore =>
  ({
    name: 'tank',
    total: 1000,
    used: 400,
    available: 600,
    status: 'available',
    deduplicationFactor: 2,
    ...patch,
  }) as ResourcePBSDatastore;

const server = (store?: ResourcePBSDatastore, health = 'healthy'): Resource => ({
  id: 'pbs-capacity',
  type: 'pbs',
  name: 'pbs-capacity',
  displayName: 'pbs-capacity',
  status: 'online',
  platformId: 'pbs-capacity',
  platformType: 'proxmox-pbs',
  sourceType: 'api',
  lastSeen: 1_790_000_000_000,
  pbs: { instanceId: 'pbs-capacity', connectionHealth: health, datastores: store ? [store] : [] },
});

function usedCell(container: HTMLElement) {
  const table = container.querySelector('table')!;
  const index = Array.from(table.querySelectorAll('th')).findIndex(
    (head) => head.textContent === 'Used',
  );
  return table.querySelector('tbody tr:not([data-backup-server-group])')!.querySelectorAll('td')[
    index
  ] as HTMLElement;
}

const expandTank = () => {
  const toggle = screen.getByRole('button', {
    name: 'Expand details for pbs-capacity · datastore tank',
  });
  fireEvent.click(toggle);
  return toggle;
};

const selectedTank = () => screen.getByRole('region', { name: 'Selected PBS datastore' });
const serverHeader = (container: HTMLElement) =>
  within(container.querySelector<HTMLElement>('[data-backup-server-group="pbs-capacity"]')!);

describe('PBS datastore capacity evidence', () => {
  it('warns at the server header when reachable PBS reports unavailable datastore capacity', () => {
    const resource = server();
    resource.pbs!.datastores = [
      datastore({ name: 'archive', status: ' Unavailable ' }),
      datastore({ name: 'mirror', error: 'PRIVATE_PROVIDER_ERROR_SENTINEL' }),
      datastore({ name: 'working' }),
      datastore({ name: 'unknown', status: 'unknown' }),
    ];
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[resource]} layoutWidth={() => 360} />
    ));
    const header = serverHeader(container);
    const label = 'Capacity unavailable for 2 datastores';
    expect(header.getByText('4 datastores')).toBeVisible();
    expect(header.getByText(label)).toBeVisible();
    expect(header.getByRole('img', { name: `PBS reachable · ${label}` })).toHaveClass(
      'bg-amber-500',
    );
    expect(header.getByText('Reachable', { exact: true })).toBeVisible();
    expect(container.innerHTML).not.toContain('PRIVATE_PROVIDER_ERROR_SENTINEL');
  });

  it.each([
    [
      'provider failure zeros',
      { total: 0, used: 0, available: 0, usagePercent: 0, status: 'unavailable' },
      'Unavailable',
    ],
    ['retained failure values', { status: 'unavailable', usagePercent: 40 }, 'Unavailable'],
    [
      'explicit error with healthy status',
      { error: 'PRIVATE_PROVIDER_ERROR_SENTINEL' },
      'Unavailable',
    ],
    ['unknown status', { status: 'unknown', usagePercent: 0 }, 'Unknown'],
    ['future status', { status: 'new-provider-state' }, 'Unknown'],
    ['zero total', { total: 0, used: 0, usagePercent: 0 }, 'Unknown'],
    ['missing used', { used: undefined }, 'Unknown'],
    ['negative used', { used: -10 }, 'Unknown'],
    ['nonfinite total', { total: Infinity }, 'Unknown'],
    ['overflowed ratio', { used: Number.MAX_VALUE, total: Number.MIN_VALUE }, 'Unknown'],
  ])('shows %s as unknown evidence rather than healthy usage', async (_name, patch, label) => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[server(datastore(patch))]} layoutWidth={() => 1200} />
    ));
    const cell = usedCell(container);
    await waitFor(() => expect(within(cell).getByText(label)).toBeInTheDocument());
    expect(cell.textContent).not.toMatch(/%|0 B/);
    expect(cell.querySelector('.bg-emerald-500')).toBeNull();
    expect(cell.querySelector('[title]')?.getAttribute('title')).toContain(
      'does not mean the datastore is empty',
    );
    expect(container.textContent).not.toContain('2.0×');
    expect(container.innerHTML).not.toContain('PRIVATE_PROVIDER_ERROR_SENTINEL');
    // Unknown data isn't proof of an explicit read failure. A known unavailable
    // reading warns in the header without making the connection unreachable.
    const header = serverHeader(container);
    if (label === 'Unavailable') {
      expect(
        header.getByRole('img', {
          name: 'PBS reachable · Capacity unavailable for 1 datastore',
        }),
      ).toHaveClass('bg-amber-500');
      expect(header.getByText('Reachable', { exact: true })).toBeVisible();
    } else {
      expect(header.getByRole('img', { name: 'Healthy' })).toHaveClass('bg-emerald-500');
    }

    expandTank();
    const detail = selectedTank();
    const dot = within(detail).getByRole('img', {
      name: `Datastore capacity ${label.toLowerCase()}`,
    });
    expect(dot).toHaveClass('bg-amber-500');
    expect(detail).toHaveTextContent(`${label}. This does not mean the datastore is empty.`);
    expect(detail.innerHTML).not.toContain('PRIVATE_PROVIDER_ERROR_SENTINEL');
  });

  it.each([
    ['not_mounted', 'Not mounted', 'Datastore is not mounted'],
    ['maintenance', 'In maintenance', 'Datastore is in maintenance'],
  ])('names a datastore PBS has closed as %s', async (status, label, sentence) => {
    const closed = { total: 0, used: 0, available: 0, usagePercent: 0, status };
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[server(datastore(closed))]} layoutWidth={() => 1200} />
    ));
    const cell = usedCell(container);
    await waitFor(() => expect(cell).toHaveTextContent(label));
    expect(cell.querySelector('[title]')).toHaveAttribute(
      'title',
      `${sentence}. This does not mean the datastore is empty.`,
    );
    expandTank();
    const detail = selectedTank();
    expect(within(detail).getByRole('img', { name: sentence })).toHaveClass('bg-amber-500');
    expect(detail).toHaveTextContent(`${label}. This does not mean the datastore is empty.`);
  });

  it.each([1200, 360])('says an S3 datastore shows only its local cache (%s px)', (width) => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable
        servers={[server(datastore({ backendType: 's3' }))]}
        layoutWidth={() => width}
      />
    ));
    expect(usedCell(container)).toHaveTextContent('40.0%');
    expect(usedCell(container)).toHaveTextContent('Local cache');
    expandTank();
    expect(within(selectedTank()).getByText('Local cache capacity')).toBeVisible();
  });

  it('does not call an ordinary datastore a local cache', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable
        servers={[server(datastore({ backendType: 'filesystem' }))]}
        layoutWidth={() => 1200}
      />
    ));
    expandTank();
    expect(container).not.toHaveTextContent(/local cache/i);
  });

  it.each([NaN, -1, null, '0'])(
    'uses valid bytes even when optional percentage metadata is invalid (%s)',
    (usagePercent) => {
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[server(datastore({ usagePercent }))]}
          layoutWidth={() => 1200}
        />
      ));
      const cell = usedCell(container);
      expect(cell).toHaveTextContent('40.0%');
      expect(cell).toHaveTextContent('400 B / 1000 B');
      expect(cell.querySelector('.bg-emerald-500')).not.toBeNull();
      expect(within(cell).queryByText('Unknown')).toBeNull();
      expect(container.textContent).toContain('2.0×');
    },
  );

  it('shows a store with only reserved blocks left as full, as PBS does', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable
        servers={[server(datastore({ used: 950, available: 0, usagePercent: 100 }))]}
      />
    ));
    expect(usedCell(container)).toHaveTextContent('100.0%');
    expandTank();
    expect(selectedTank()).toHaveTextContent('0 B free');
  });

  it('keeps capacity for a read-only datastore and says it takes no backups', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[server(datastore({ status: 'read_only' }))]} />
    ));
    expect(usedCell(container)).toHaveTextContent('40.0%');
    expandTank();
    expect(within(selectedTank()).getByLabelText('Datastore is read-only')).toBeVisible();
  });

  it('withdraws retained capacity and dedup when the PBS connection is offline', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable
        servers={[server(datastore(), 'offline')]}
        layoutWidth={() => 1200}
      />
    ));
    expect(usedCell(container).textContent).toBe('Unavailable');
    expect(container.textContent).not.toContain('2.0×');
    expect(serverHeader(container).getByRole('img', { name: 'Offline' })).toHaveClass('bg-red-500');
    expect(serverHeader(container).queryByText('Capacity unavailable for 1 datastore')).toBeNull();
  });

  it.each([
    [0, '0.0%', 'bg-emerald-500'],
    [750, '75.0%', 'bg-emerald-500'],
    [800, '80.0%', 'bg-amber-500'],
    [850, '85.0%', 'bg-red-500'],
    [1100, '110.0%', 'bg-red-500'],
  ])(
    'aligns measured usage %s with default storage alert thresholds',
    async (used, label, tone) => {
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[server(datastore({ used }))]}
          layoutWidth={() => 1200}
        />
      ));
      const cell = usedCell(container);
      await waitFor(() => expect(within(cell).getByText(label)).toBeInTheDocument());
      expect(cell.querySelector(`.${tone}`)).not.toBeNull();
      expect(container.textContent).toContain('2.0×');
    },
  );

  it('colors datastore usage and drawer capacity against custom storage defaults and per-datastore overrides', async () => {
    mockAlertConfig = {
      enabled: true,
      guestDefaults: {},
      nodeDefaults: {},
      storageDefault: { trigger: 70, clear: 65 },
      overrides: {
        'pbs-capacity/archive': { usage: { trigger: 95, clear: 90 } },
        'pbs-capacity-legacy': { usage: { trigger: 60, clear: 55 } },
        'pbs-capacity/legacy': { usage: { trigger: 95, clear: 90 } },
      },
    };
    const resource = server();
    resource.pbs!.datastores = [
      datastore({ name: 'archive', used: 880, available: 120 }),
      datastore({ name: 'legacy', used: 620, available: 380 }),
      datastore({ name: 'tank', used: 720, available: 280 }),
    ];
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[resource]} layoutWidth={() => 1200} />
    ));
    const table = container.querySelector('table')!;
    const usedCol = Array.from(table.querySelectorAll('th')).findIndex(
      (head) => head.textContent === 'Used',
    );
    const dataRows = Array.from(table.querySelectorAll('tbody tr:not([data-backup-server-group])'));
    const cellFor = (index: number) => dataRows[index].querySelectorAll('td')[usedCol];

    // Rows sort alphabetically: archive (88% < 90% custom clear -> normal),
    // legacy (62% >= 60% dashed legacy override -> danger), tank (72% >= 70% default -> danger).
    expect(cellFor(0)).toHaveTextContent('88.0%');
    expect(cellFor(0).querySelector('.bg-emerald-500')).not.toBeNull();
    expect(cellFor(1)).toHaveTextContent('62.0%');
    expect(cellFor(1).querySelector('.bg-red-500')).not.toBeNull();
    expect(cellFor(2)).toHaveTextContent('72.0%');
    expect(cellFor(2).querySelector('.bg-red-500')).not.toBeNull();

    // Expanded datastore drawer carries the same alert-backed tone for Capacity.
    fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for pbs-capacity · datastore archive' }),
    );
    const archiveDetail = selectedTank();
    const archiveCapacity = within(archiveDetail)
      .getByText(/88\.0% used/)
      .closest('td');
    expect(archiveCapacity).not.toHaveClass('text-rose-700');
    expect(archiveCapacity).not.toHaveClass('text-amber-700');

    fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for pbs-capacity · datastore tank' }),
    );
    const tankDetail = selectedTank();
    expect(
      within(tankDetail)
        .getByText(/72\.0% used/)
        .closest('td'),
    ).toHaveClass('text-rose-700');
  });

  it('keeps a server without datastore inventory distinct from an unknown named store', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[server()]} layoutWidth={() => 1200} />
    ));
    expect(usedCell(container).textContent).toBe('No datastore data');
    expect(serverHeader(container).queryByText(/Capacity unavailable/)).toBeNull();
  });

  it('shows a known history gap on a compact server header even without datastore rows', () => {
    const { container } = render(() => (
      <ProxmoxBackupServersTable
        servers={[server(undefined, 'offline')]}
        incompleteHistoryReaders={new Set(['pbs-capacity'])}
        layoutWidth={() => 360}
      />
    ));
    const header = serverHeader(container);
    expect(container.querySelector('col[data-proxmox-backups-column="backups"]')).toBeNull();
    expect(header.getByText('Backup history incomplete')).toBeVisible();
    expect(header.getByRole('img', { name: 'Offline' })).toHaveClass('bg-red-500');
    expect(header.queryByText(/datastores?/)).toBeNull();
  });

  it('keeps a known failed verification visible when capacity also fails', () => {
    const resource = server(datastore({ status: 'unavailable' }));
    resource.pbs!.jobHealthEvidence = [
      {
        id: 'verify-tank',
        family: 'verify',
        store: 'tank',
        enabled: true,
        confidence: 'config-last-run',
        posture: 'critical',
        postureReason: 'last-run-failed',
      },
    ];
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[resource]} layoutWidth={() => 360} />
    ));
    expect(serverHeader(container).getByRole('img', { name: 'Verify failed' })).toHaveClass(
      'bg-red-500',
    );
    expect(serverHeader(container).getByText('Capacity unavailable for 1 datastore')).toBeVisible();
    expandTank();
    const detail = selectedTank();
    expect(within(detail).getByRole('img', { name: 'Verify failed' })).toHaveClass('bg-red-500');
    expect(detail).toHaveTextContent('Unavailable. This does not mean the datastore is empty.');
    expect(within(detail).getByText('Verify failed')).toBeVisible();
  });

  it.each(['direct', 'canonical'] as const)(
    'reconciles same-identity %s failure and recovery without remounting',
    async (transport) => {
      const present = (store: ResourcePBSDatastore): Resource => {
        const resource = server(store);
        if (transport === 'direct') return resource;
        const { pbs, ...base } = resource;
        return canonicalizeRealtimeResource({ ...base, platformData: { sources: ['pbs'], pbs } });
      };
      const [servers, setServers] = createSignal([present(datastore())]);
      const { container } = render(() => (
        <ProxmoxBackupServersTable servers={servers()} layoutWidth={() => 1200} />
      ));
      const cell = usedCell(container);
      await waitFor(() => expect(cell.textContent).toContain('40.0%'));
      const toggle = expandTank();
      toggle.focus();
      const detail = selectedTank();
      expect(within(detail).getByRole('img', { name: 'Healthy' })).toHaveClass('bg-emerald-500');
      setServers([
        present(datastore({ total: 0, used: 0, usagePercent: 0, status: 'unavailable' })),
      ]);
      await waitFor(() => expect(cell.textContent).toBe('Unavailable'));
      expect(
        serverHeader(container).getByRole('img', {
          name: 'PBS reachable · Capacity unavailable for 1 datastore',
        }),
      ).toHaveClass('bg-amber-500');
      expect(usedCell(container)).toBe(cell);
      expect(selectedTank()).toBe(detail);
      expect(
        within(detail).getByRole('img', { name: 'Datastore capacity unavailable' }),
      ).toHaveClass('bg-amber-500');
      setServers([present(datastore({ used: 0, usagePercent: 0 }))]);
      await waitFor(() => expect(cell.textContent).toContain('0.0%'));
      expect(serverHeader(container).getByRole('img', { name: 'Healthy' })).toHaveClass(
        'bg-emerald-500',
      );
      expect(
        serverHeader(container).queryByText('Capacity unavailable for 1 datastore'),
      ).toBeNull();
      expect(usedCell(container)).toBe(cell);
      expect(selectedTank()).toBe(detail);
      expect(within(detail).getByRole('img', { name: 'Healthy' })).toHaveClass('bg-emerald-500');
      expect(toggle).toHaveFocus();
      setServers([present(datastore({ used: 950, usagePercent: 95 }))]);
      await waitFor(() => expect(cell.textContent).toContain('95.0%'));
      expect(cell.querySelector('.bg-red-500')).not.toBeNull();
    },
  );
});
