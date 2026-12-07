import { cleanup, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { ProxmoxCephTable } from '../ProxmoxCephTable';

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ detectionEnabled: () => true }),
}));

const makeCluster = (
  id: string,
  overrides: Partial<NonNullable<Resource['ceph']>> = {},
): Resource =>
  ({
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
      numOsds: 18,
      numOsdsUp: 18,
      numOsdsIn: 18,
      numPGs: 512,
      pools: [],
      services: [
        { type: 'mon', running: 3, total: 3 },
        { type: 'mgr', running: 2, total: 2 },
        { type: 'mds', running: 2, total: 2 },
      ],
      ...overrides,
    },
  }) as unknown as Resource;

describe('ProxmoxCephTable monitor evidence', () => {
  afterEach(cleanup);

  it('reports monitor runtime counts, not quorum, and keeps the other service counts', () => {
    render(() => (
      <ProxmoxCephTable
        resources={[
          makeCluster('ceph-healthy'),
          makeCluster('ceph-degraded', {
            healthStatus: 'HEALTH_WARN',
            services: [
              { type: 'mon', running: 2, total: 3 },
              { type: 'mgr', running: 2, total: 2 },
              { type: 'mds', running: 1, total: 2 },
            ],
          }),
          makeCluster('ceph-critical', {
            healthStatus: 'HEALTH_ERR',
            healthMessage: 'Native MON_DOWN check',
            services: [
              { type: 'mon', running: 1, total: 3 },
              { type: 'mgr', running: 0, total: 2 },
            ],
          }),
          makeCluster('ceph-stopped', { services: [{ type: 'mon', running: 0, total: 3 }] }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const healthyRow = screen.getByText('ceph-healthy').closest('tr')!;
    expect(screen.getByRole('columnheader', { name: 'Monitors' })).toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: 'Quorum' })).toBeNull();
    expect(within(healthyRow).getByText('3/3 running')).toBeInTheDocument();
    expect(within(healthyRow).getByText('MON 3/3')).toBeInTheDocument();
    expect(within(healthyRow).getByText('MGR 2/2')).toBeInTheDocument();
    expect(within(healthyRow).getByText('MDS 2/2')).toBeInTheDocument();
    expect(healthyRow.textContent).not.toContain('MON 3 · MGR 2');

    const degradedRow = screen.getByText('ceph-degraded').closest('tr')!;
    expect(within(degradedRow).getByText('2/3 running')).toHaveClass('text-amber-700');
    expect(within(degradedRow).getByText('MDS 1/2')).toHaveClass('text-amber-700');

    const criticalRow = screen.getByText('ceph-critical').closest('tr')!;
    expect(within(criticalRow).getByText('1/3 running')).toHaveClass('text-amber-700');
    expect(within(criticalRow).getByText('MGR 0/2')).toHaveClass('text-red-600');
    expect(within(criticalRow).getByText('Native MON_DOWN check')).toBeInTheDocument();
    const stoppedRow = screen.getByText('ceph-stopped').closest('tr')!;
    expect(within(stoppedRow).getByText('0/3 running')).toHaveClass('text-red-600');
    expect(screen.queryByText(/^(In|No) quorum$/)).toBeNull();
  });

  it('distinguishes topology-only, unreported, and invalid daemon counts', () => {
    render(() => (
      <ProxmoxCephTable
        resources={[
          makeCluster('topology-only', { numMons: 5, services: undefined }),
          makeCluster('unreported', { numMons: 0, services: [] }),
          makeCluster('legacy-omitted', { numMons: undefined, services: [] }),
          makeCluster('invalid-runtime', {
            numMons: 3,
            services: [{ type: 'mon', running: 4, total: 3 }],
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Ceph clusters"
        emptyDescription="No clusters"
      />
    ));

    const row = (name: string) => within(screen.getByText(name).closest('tr')!);
    expect(row('topology-only').getByText('5 reported')).toBeInTheDocument();
    expect(row('unreported').getByText('Not reported')).toHaveClass('text-muted');
    expect(row('legacy-omitted').getByText('Not reported')).toBeInTheDocument();
    expect(row('invalid-runtime').getByText('3 reported')).toBeInTheDocument();
    expect(screen.queryByText(/^(In|No) quorum$/)).toBeNull();
  });
});
