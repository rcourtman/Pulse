import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { AlertConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';
import { resolveMetricDisplayThresholds } from '@/utils/metricThresholds';
import {
  CEPH_COLUMN_WEIGHTS,
  CEPH_PHONE_COLUMNS,
  CEPH_PHONE_COLUMN_WIDTHS,
  ProxmoxCephTable,
} from '../ProxmoxCephTable';

const activeAlerts: Record<string, unknown> = {};
let mockAlertConfig: AlertConfig | null = null;

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: (
      scope: Parameters<typeof resolveMetricDisplayThresholds>[1],
      metric: Parameters<typeof resolveMetricDisplayThresholds>[2],
      resourceIds?: string | string[],
    ) => resolveMetricDisplayThresholds(mockAlertConfig, scope, metric, resourceIds),
  }),
}));

const makeCluster = (id: string): Resource => ({
  id,
  type: 'ceph',
  name: id,
  displayName: id,
  platformId: 'homelab',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  status: 'online',
  lastSeen: 1_700_000_000_000,
  disk: { total: 10_000, used: 4_000, free: 6_000, current: 40 },
  ceph: {
    healthStatus: 'HEALTH_OK',
    numMons: 3,
    numMgrs: 2,
    numOsds: 4,
    numOsdsUp: 4,
    numOsdsIn: 4,
    numPGs: 128,
    pools: [
      {
        name: 'rbd-primary',
        storedBytes: 32_212_254_720,
        availableBytes: 20_079_751_168,
        objects: 1_764_309,
        percentUsed: 59.2,
      },
    ],
    services: [],
  },
});

afterEach(() => {
  cleanup();
  mockAlertConfig = null;
  for (const key of Object.keys(activeAlerts)) delete activeAlerts[key];
});

describe('ProxmoxCephTable', () => {
  it('keeps one phone projection of five values that each fit whole', () => {
    // Quorum yields its track on phones: six columns clipped the cluster name,
    // the health word, and every figure, and the monitor and manager counts are
    // itemised in the expansion's Services table.
    expect(CEPH_PHONE_COLUMNS).toEqual(['cluster', 'health', 'osds', 'pools', 'capacity']);
    expect(CEPH_PHONE_COLUMN_WIDTHS).toEqual({
      cluster: 36,
      health: 21,
      osds: 13,
      pools: 12,
      capacity: 18,
    });
    expect(
      CEPH_PHONE_COLUMNS.reduce((total, column) => total + CEPH_PHONE_COLUMN_WIDTHS[column], 0),
    ).toBe(100);
  });

  it('returns focus to the cluster disclosure after closing an auto-opened detail', async () => {
    render(() => (
      <ProxmoxCephTable
        resources={[makeCluster('ceph-main')]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const disclosure = screen.getByRole('button', { name: 'Collapse details for ceph-main' });
    const close = screen.getByRole('button', { name: 'Collapse ceph-main details' });
    close.focus();
    await fireEvent.click(close);

    await waitFor(() => expect(disclosure).toHaveFocus());
    expect(disclosure).toHaveAccessibleName('Expand details for ceph-main');
  });

  it('shows every pool figure in the pools card without a nested expansion', () => {
    render(() => (
      <ProxmoxCephTable
        resources={[makeCluster('ceph-main')]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const pools = screen.getByTestId('ceph-cluster-pools');
    expect(pools).toHaveTextContent('rbd-primary');
    expect(pools).toHaveTextContent('1,764,309 objects');
    expect(pools).toHaveTextContent('59.2% used');
    expect(screen.queryByRole('button', { name: /details for rbd-primary/ })).toBeNull();
    // Pool names sit above their figures and wrap: they are compared and copied.
    expect(within(pools).getByText('rbd-primary')).toHaveClass('whitespace-normal');
  });

  it('returns focus to the disclosure for a cluster opened by the user', async () => {
    render(() => (
      <ProxmoxCephTable
        resources={[makeCluster('ceph-main'), makeCluster('ceph-lab')]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const disclosure = screen.getByRole('button', { name: 'Expand details for ceph-lab' });
    await fireEvent.click(disclosure);
    const close = screen.getByRole('button', { name: 'Collapse ceph-lab details' });
    close.focus();
    await fireEvent.click(close);

    await waitFor(() => expect(disclosure).toHaveFocus());
    expect(disclosure).toHaveAccessibleName('Expand details for ceph-lab');
  });

  it('gives every desktop column a weighted share instead of the remainder', () => {
    render(() => (
      <ProxmoxCephTable
        resources={[
          {
            ...makeCluster('ceph-main'),
            ceph: { ...makeCluster('ceph-main').ceph!, fsid: '8f1c2d3e-fsid' },
          },
        ]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const columns = [...document.querySelectorAll<HTMLElement>('col[data-proxmox-ceph-column]')];
    expect(columns.map((column) => column.dataset.proxmoxCephColumn)).toEqual([
      'cluster',
      'health',
      'quorum',
      'osds',
      'pgs',
      'pools',
      'capacity',
      'services',
      'detail',
    ]);
    const widths = columns.map((column) => Number.parseFloat(column.style.width));
    // The unsized Services column used to receive ~4% and clip to "mon…".
    expect(Math.min(...widths)).toBeGreaterThan(4);
    expect(widths.reduce((total, width) => total + width, 0)).toBeCloseTo(100, 1);
    expect(Object.values(CEPH_COLUMN_WEIGHTS).every((weight) => weight > 0)).toBe(true);
  });

  it('keeps the FSID out of the row and whole in the expansion', () => {
    render(() => (
      <ProxmoxCephTable
        resources={[
          {
            ...makeCluster('ceph-main'),
            ceph: { ...makeCluster('ceph-main').ceph!, fsid: '8f1c2d3e-fsid' },
          },
        ]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    expect(screen.queryByRole('columnheader', { name: 'FSID' })).toBeNull();
    expect(document.querySelector('[data-inline-detail-for="ceph-main"]')).toHaveTextContent(
      '8f1c2d3e-fsid',
    );
  });

  it.each(['ERR', 'HEALTH_ERR'])(
    'keeps %s critical when no managers are reported',
    async (healthStatus) => {
      const cluster = makeCluster('ceph-critical');
      cluster.ceph = {
        ...cluster.ceph!,
        healthStatus,
        services: [{ type: 'mgr', running: 0, total: 0 }],
      };
      render(() => (
        <ProxmoxCephTable
          resources={[cluster]}
          emptyIcon={<span />}
          emptyTitle="No Ceph clusters"
          emptyDescription="No clusters"
        />
      ));

      expect(screen.getByRole('cell', { name: 'Critical' })).toBeInTheDocument();
      const heading = screen.getByRole('heading', { level: 2, name: 'ceph-critical' });
      expect(heading.parentElement?.querySelector('[aria-label="Critical"]')).not.toBeNull();
      expect(screen.getByTestId('ceph-cluster-services')).toHaveTextContent('None reported');
      const critical = screen.getByRole('button', { name: 'Critical, 1' });
      await fireEvent.click(critical);
      expect(critical).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByRole('cell', { name: 'Critical' })).toBeInTheDocument();
      await fireEvent.click(screen.getByRole('button', { name: 'All, 1' }));
      expect(critical).toHaveAttribute('aria-pressed', 'false');
    },
  );

  it("heads the drawer with the row's own health verdict", () => {
    // A cluster without a reported health status reads healthy in its row, so
    // the drawer header must not show a grey "Unknown" beside it.
    const cluster = makeCluster('ceph-main');
    cluster.ceph = { ...cluster.ceph!, healthStatus: '' };
    render(() => (
      <ProxmoxCephTable
        resources={[cluster]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const heading = screen.getByRole('heading', { level: 2, name: 'ceph-main' });
    expect(heading.parentElement?.querySelector('[aria-label="Healthy"]')).not.toBeNull();
    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Manage' })).toBeInTheDocument();
    expect(screen.queryByTestId('drawer-attention-section')).toBeNull();
    expect(screen.queryByTestId('drawer-no-attention')).toBeNull();
  });

  it('lifts health warnings, down OSDs and full pools into Worth checking', () => {
    const cluster = makeCluster('ceph-main');
    cluster.ceph = {
      ...cluster.ceph!,
      healthStatus: 'HEALTH_WARN',
      healthMessage: '1 osds down',
      healthChecks: [{ code: 'OSD_DOWN', severity: 'HEALTH_WARN', summary: '1 osds down' }],
      numOsdsUp: 3,
      pools: [{ ...cluster.ceph!.pools![0], name: 'rbd-full', percentUsed: 93.4 }],
    };
    render(() => (
      <ProxmoxCephTable
        resources={[cluster]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const lifted = screen.getByTestId('ceph-cluster-drawer-exceptions');
    expect(lifted).toHaveTextContent('1 osds down');
    expect(lifted).toHaveTextContent('3 of 4 up, 4 in');
    expect(lifted).toHaveTextContent('Pool rbd-full');
    expect(lifted).toHaveTextContent('93.4% used');
  });

  it('offers toolbar Clear filters and empty-state Reset filters recovery with AA status contrast', async () => {
    const healthy = makeCluster('ceph-healthy');
    const warn = {
      ...makeCluster('ceph-warn'),
      ceph: {
        ...makeCluster('ceph-warn').ceph!,
        healthStatus: 'HEALTH_WARN',
        numOsdsUp: 3,
      },
    };
    render(() => (
      <ProxmoxCephTable
        resources={[healthy, warn]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    expect(
      within(screen.getByText('ceph-healthy').closest('tr')!).getByText('Healthy'),
    ).toHaveClass('text-emerald-700');
    const warnRow = screen.getByText('ceph-warn').closest('tr')!;
    expect(within(warnRow).getByText('Warning')).toHaveClass('text-amber-700');
    expect(within(warnRow).getByText('3/4').closest('span')).toHaveClass('text-amber-700');

    const search = screen.getByPlaceholderText('Search clusters, pools, FSID');
    await fireEvent.input(search, { target: { value: 'no-such-cluster' } });
    expect(screen.getByText('No clusters match current filters')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('ceph-healthy')).toBeVisible();
    expect(screen.getByText('ceph-warn')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('colours Ceph pool bars and Worth checking rows from storage overrides and defaults', () => {
    mockAlertConfig = {
      enabled: true,
      guestDefaults: {},
      nodeDefaults: {},
      storageDefault: { trigger: 85, clear: 80 },
      overrides: {
        'agent:homelab-ceph-pool-bulk': { usage: { trigger: 95, clear: 90 } },
        'homelab-ceph-pool-fast-nvme': { usage: { trigger: 70, clear: 65 } },
      },
    };
    const cluster: Resource = {
      ...makeCluster('ceph-main'),
      ceph: {
        ...makeCluster('ceph-main').ceph!,
        pools: [
          {
            name: 'bulk',
            storedBytes: 88,
            availableBytes: 12,
            objects: 10,
            percentUsed: 88,
          },
          {
            name: 'default-rbd',
            storedBytes: 86,
            availableBytes: 14,
            objects: 10,
            percentUsed: 86,
          },
          {
            name: 'fast-nvme',
            storedBytes: 74,
            availableBytes: 26,
            objects: 10,
            percentUsed: 74,
          },
        ],
      },
    };

    render(() => (
      <ProxmoxCephTable
        resources={[cluster]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const exceptions = screen.getByTestId('ceph-cluster-drawer-exceptions');
    expect(exceptions).not.toHaveTextContent('Pool bulk');
    expect(exceptions).toHaveTextContent('Pool default-rbd');
    expect(exceptions).toHaveTextContent('Pool fast-nvme');

    const pools = screen.getByTestId('ceph-cluster-pools');
    expect(
      within(pools).getByRole('progressbar', { name: 'bulk used' }).querySelector('.progress-fill'),
    ).toHaveClass('bg-metric-normal-bg');
    expect(
      within(pools)
        .getByRole('progressbar', { name: 'default-rbd used' })
        .querySelector('.progress-fill'),
    ).toHaveClass('bg-metric-critical-bg');
    expect(
      within(pools)
        .getByRole('progressbar', { name: 'fast-nvme used' })
        .querySelector('.progress-fill'),
    ).toHaveClass('bg-metric-critical-bg');
  });
});
