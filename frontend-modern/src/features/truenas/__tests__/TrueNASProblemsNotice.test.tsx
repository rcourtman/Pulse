import { cleanup, render, screen } from '@solidjs/testing-library';
import { MemoryRouter, Route } from '@solidjs/router';
import { afterEach, describe, expect, it } from 'vitest';
import type { RecoveryPoint } from '@/types/recovery';
import type { Resource } from '@/types/resource';
import { TrueNASProblemsNotice } from '../TrueNASProblemsNotice';
import {
  buildTrueNASServiceRows,
  listTrueNASFailedReplications,
  listTrueNASServicesDown,
} from '../truenasPageModel';

const run = (task: string, outcome: string, hoursAgo: number, connectionId = 'nas-1') =>
  ({
    id: `${connectionId}-${task}-${hoursAgo}`,
    platform: 'truenas',
    provider: 'truenas',
    kind: 'backup',
    mode: 'remote',
    outcome,
    completedAt: new Date(Date.now() - hoursAgo * 3_600_000).toISOString(),
    details: { connectionId, taskId: task, taskName: task, hostname: 'nas' },
  }) as unknown as RecoveryPoint;

const services = (entries: Array<[string, string, boolean]>) =>
  buildTrueNASServiceRows([
    {
      id: 'agent:nas',
      type: 'agent',
      name: 'nas',
      status: 'online',
      truenas: {
        services: entries.map(([service, state, enabled]) => ({ service, state, enabled })),
      },
    } as unknown as Resource,
  ]);

const renderNotice = (
  servicesDown: ReturnType<typeof services>,
  failedReplications: RecoveryPoint[],
) =>
  render(() => (
    <MemoryRouter>
      <Route
        path="*"
        component={() => (
          <TrueNASProblemsNotice
            servicesDown={servicesDown}
            failedReplications={failedReplications}
          />
        )}
      />
    </MemoryRouter>
  ));

describe('TrueNASProblemsNotice', () => {
  afterEach(cleanup);

  it('lists only services that should be running', () => {
    const rows = services([
      ['smartd', 'STOPPED', true],
      ['ssh', 'STOPPED', false],
      ['nfs', 'RUNNING', true],
    ]);
    expect(listTrueNASServicesDown(rows).map((row) => row.service.service)).toEqual(['smartd']);
  });

  it("reads each task's latest run, so a failure a later run made good is left out", () => {
    const failed = listTrueNASFailedReplications([
      run('recovered', 'failed', 30),
      run('recovered', 'success', 6),
      run('broken', 'success', 30),
      run('broken', 'failed', 6),
      // The same task ID on another system is another task.
      run('recovered', 'failed', 40, 'nas-2'),
      { ...run('snapshot', 'failed', 1), kind: 'snapshot', mode: 'snapshot' } as RecoveryPoint,
    ]);
    expect(failed.map((point) => point.id)).toEqual(['nas-1-broken-6', 'nas-2-recovered-40']);
  });

  it('names each problem and links to its tab', async () => {
    renderNotice(services([['smartd', 'STOPPED', true]]), [run('offsite', 'failed', 26)]);
    expect(await screen.findByTestId('truenas-overview-services-down')).toHaveTextContent(
      'SMART is not running on nas, but is set to start at boot.',
    );
    expect(screen.getByTestId('truenas-overview-replication-failed')).toHaveTextContent(
      'Replication offsite failed on nas 1 day ago.',
    );
    expect(screen.getByRole('link', { name: 'Open Services' })).toHaveAttribute(
      'href',
      '/truenas/services',
    );
    expect(screen.getByRole('link', { name: 'Open Protection' })).toHaveAttribute(
      'href',
      '/truenas/protection',
    );
  });

  it('names three and counts the rest, and shows nothing when all is well', async () => {
    const { unmount } = renderNotice(
      [],
      ['a', 'b', 'c', 'd', 'e'].map((task) => run(task, 'failed', 2)),
    );
    expect(await screen.findByRole('link', { name: 'Open all 5 in Protection' })).toBeVisible();
    expect(screen.getAllByText(/^Replication . failed$/)).toHaveLength(3);
    unmount();
    renderNotice([], []);
    expect(screen.queryByTestId('truenas-overview-problems')).not.toBeInTheDocument();
  });
});
