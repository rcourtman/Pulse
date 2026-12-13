import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import { Route, Router } from '@solidjs/router';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { DockerAlertsTable } from '../DockerAlertsTable';
import { buildDockerIncidentRows, filterDockerIncidents } from '../dockerPageModel';

// Record drawers link to the object they are about, which needs a router.
const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));

const makeResource = ({
  id,
  type = 'agent',
  ...overrides
}: Partial<Resource> & Pick<Resource, 'id'>): Resource => ({
  id,
  name: id,
  displayName: id,
  platformId: 'lab',
  platformType: 'docker',
  sourceType: 'agent',
  sources: ['docker'],
  status: 'online',
  type,
  lastSeen: 1_700_000_000_000,
  ...overrides,
});

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', '/');
});

describe('DockerAlertsTable', () => {
  it('links an alert drawer to its container, and not to a tab that cannot focus it', async () => {
    const incidents = buildDockerIncidentRows([
      makeResource({
        id: 'ctr-payments',
        type: 'app-container',
        name: 'payments-worker',
        displayName: 'payments-worker',
        docker: { hostname: 'edge-01' },
        incidents: [
          { code: 'docker_container_restarting', severity: 'warning', summary: 'Restart loop' },
        ],
      }),
      makeResource({
        id: 'img-stale',
        type: 'docker-image',
        name: 'ghcr.io/pulse-demo/api:2026.04',
        displayName: 'ghcr.io/pulse-demo/api:2026.04',
        incidents: [
          { code: 'docker_image_update', severity: 'info', summary: 'Image update available' },
        ],
      }),
    ]);
    renderInRouter(() => (
      <DockerAlertsTable
        incidents={incidents}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No alerts"
        showToolbar={false}
      />
    ));

    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for payments-worker' }),
    );
    const link = within(screen.getByTestId('docker-alert-detail')).getByRole('link', {
      name: 'Open payments-worker',
    });
    expect(link).toHaveAttribute('href', '/docker/overview?q=payments-worker');
    // The drawer contains its clicks; the link still navigates in the app.
    await fireEvent.click(link);
    await waitFor(() => expect(window.location.pathname).toBe('/docker/overview'));
    expect(window.location.search).toBe('?q=payments-worker');

    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for ghcr.io/pulse-demo/api:2026.04' }),
    );
    expect(screen.getAllByTestId('docker-alert-detail')).toHaveLength(1);
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });

  it('renders incident rows critical → warning → info with severity-coloured dots', () => {
    const incidents = buildDockerIncidentRows([
      makeResource({
        id: 'host-edge',
        type: 'agent',
        name: 'edge-01',
        docker: { hostname: 'edge-01', runtime: 'docker' },
        incidents: [
          { code: 'docker_host_down', severity: 'critical', summary: 'Engine unreachable' },
        ],
      }),
      makeResource({
        id: 'ctr-payments',
        type: 'app-container',
        name: 'payments-worker',
        docker: { hostname: 'edge-01' },
        incidents: [
          {
            code: 'docker_container_restarting',
            severity: 'warning',
            summary: 'Restart loop',
          },
        ],
      }),
      makeResource({
        id: 'img-stale',
        type: 'docker-image',
        name: 'ghcr.io/pulse-demo/api:2026.04',
        incidents: [
          { code: 'docker_image_update', severity: 'info', summary: 'Image update available' },
        ],
      }),
    ]);

    renderInRouter(() => (
      <DockerAlertsTable
        incidents={incidents}
        emptyIcon={<span />}
        emptyTitle="No Docker alerts"
        emptyDescription="No Docker alerts"
        showToolbar={false}
      />
    ));

    const rows = Array.from(document.querySelectorAll('[data-docker-alert-row]')).map((row) =>
      row.getAttribute('data-docker-alert-row'),
    );
    expect(rows[0]).toContain('host-edge:incident:docker_host_down');
    expect(rows[1]).toContain('ctr-payments:incident:docker_container_restarting');
    expect(rows[2]).toContain('img-stale:incident:docker_image_update');

    expect(screen.getAllByTitle('Critical')[0]).toHaveClass('bg-red-500');
    expect(screen.getAllByTitle('Warning')[0]).toHaveClass('bg-amber-500');
    expect(screen.getAllByTitle('Info')[0]).toHaveClass('bg-slate-400');

    expect(screen.getByText('Engine unreachable')).toBeInTheDocument();
    expect(screen.getByText('Restart loop')).toBeInTheDocument();
    expect(screen.getByText('Image update available')).toBeInTheDocument();
  });

  it('renders the empty-state fallback when given no incidents', () => {
    renderInRouter(() => (
      <DockerAlertsTable
        incidents={[]}
        emptyIcon={<span data-testid="empty-icon" />}
        emptyTitle="No Docker alerts"
        emptyDescription="Active alerts appear here."
        showToolbar={false}
      />
    ));
    expect(screen.getByText('No Docker alerts')).toBeInTheDocument();
    expect(document.querySelector('[data-docker-alert-row]')).toBeNull();
  });

  it('surfaces stale-reading cues, search matches, and drawer warning on stale Docker alerts and clears them on recovery', async () => {
    const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
    const staleContainer = makeResource({
      id: 'ctr-payments',
      type: 'app-container',
      name: 'payments-worker',
      displayName: 'payments-worker',
      docker: { hostname: 'edge-01', runtime: 'docker' },
      sourceStatus: {
        docker: { status: 'stale', lastSeen: minutesAgo(14) },
        agent: { status: 'stale', lastSeen: minutesAgo(56) },
      },
      health: {
        verdict: 'critical',
        reasons: [{ code: 'telemetry_stale', detail: '56m' }],
      },
      incidents: [
        { code: 'docker_container_oom', severity: 'critical', summary: 'Container OOMKilled' },
      ],
    });
    const freshContainer = makeResource({
      id: 'ctr-web',
      type: 'app-container',
      name: 'web-proxy',
      displayName: 'web-proxy',
      docker: { hostname: 'edge-02', runtime: 'docker' },
      sourceStatus: {
        docker: { status: 'online', lastSeen: minutesAgo(1) },
        agent: { status: 'stale', lastSeen: minutesAgo(43) },
      },
      health: {
        verdict: 'attention',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
      incidents: [
        { code: 'docker_container_restarting', severity: 'warning', summary: 'Restart loop' },
      ],
    });

    const [resources, setResources] = createSignal([staleContainer, freshContainer]);
    const allIncidents = buildDockerIncidentRows(resources());
    expect(
      filterDockerIncidents(allIncidents, 'stale data', 'all').map((row) => row.resourceId),
    ).toEqual(['ctr-payments']);
    expect(filterDockerIncidents(allIncidents, 'no docker report', 'all')).toHaveLength(1);
    expect(filterDockerIncidents(allIncidents, '56m', 'all')).toHaveLength(0);

    renderInRouter(() => (
      <DockerAlertsTable
        incidents={buildDockerIncidentRows(resources())}
        emptyIcon={<span />}
        emptyTitle="No Docker alerts"
        emptyDescription="Active alerts appear here."
        showToolbar={false}
      />
    ));

    const staleRow = screen.getByText('Container OOMKilled').closest('tr')!;
    const freshRow = screen.getByText('Restart loop').closest('tr')!;
    expect(within(staleRow).getByText('Stale data · 14m')).toHaveAttribute(
      'data-platform-alert-stale',
      'docker',
    );
    expect(within(staleRow).getByTitle('Critical')).toHaveClass('bg-red-500');
    expect(within(freshRow).queryByText(/Stale data/)).not.toBeInTheDocument();

    await fireEvent.click(staleRow);
    const notice = screen.getByTestId('docker-alert-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('No Docker report for 14m');
    expect(notice).not.toHaveTextContent('56m');
    expect(notice).toHaveTextContent(
      'This alert reflects the last report received and may no longer be current.',
    );

    setResources([
      makeResource({
        ...staleContainer,
        sourceStatus: {
          ...staleContainer.sourceStatus,
          docker: { status: 'online', lastSeen: minutesAgo(0) },
        },
      }),
      freshContainer,
    ]);

    await waitFor(() => {
      expect(screen.queryByText(/Stale data/)).not.toBeInTheDocument();
      expect(screen.queryByTestId('docker-alert-stale-readings-notice')).not.toBeInTheDocument();
      const recoveredRow = screen
        .getByRole('button', { name: 'Collapse details for payments-worker' })
        .closest('tr')!;
      expect(within(recoveredRow).getByTitle('Critical')).toHaveClass('bg-red-500');
      expect(screen.getByTestId('docker-alert-detail')).toBeInTheDocument();
    });
  });

  it('ticks Docker alert stale cues and open drawer notices live from sourceStatus.docker.lastSeen', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const staleContainer = makeResource({
        id: 'ctr-live-alert',
        type: 'app-container',
        name: 'billing-worker',
        displayName: 'billing-worker',
        docker: { hostname: 'docker-eu-01', runtime: 'docker' },
        sourceStatus: {
          docker: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
        incidents: [
          { code: 'docker_container_oom', severity: 'critical', summary: 'Container OOMKilled' },
        ],
      });

      renderInRouter(() => (
        <DockerAlertsTable
          incidents={buildDockerIncidentRows([staleContainer])}
          emptyIcon={<span />}
          emptyTitle="No Docker alerts"
          emptyDescription="Active alerts appear here."
          showToolbar={false}
        />
      ));

      const row = screen.getByText('Container OOMKilled').closest('tr')!;
      expect(within(row).getByText('Stale data · 25m')).toHaveAttribute(
        'data-platform-alert-stale',
        'docker',
      );
      await fireEvent.click(row);
      const notice = screen.getByTestId('docker-alert-stale-readings-notice');
      expect(notice).toHaveTextContent('No Docker report for 25m');

      vi.advanceTimersByTime(60_000);
      expect(within(row).getByText('Stale data · 26m')).toBeInTheDocument();
      expect(notice).toHaveTextContent('No Docker report for 26m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('distinguishes Docker collection-error alert rows from quiet stale alerts, ticks their Docker report age live, and clears on recovery', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const collectionFailed = makeResource({
        id: 'ctr-err-timed',
        type: 'app-container',
        name: 'checkout-api',
        displayName: 'checkout-api',
        docker: { hostname: 'docker-prod-01', runtime: 'docker' },
        sourceStatus: {
          docker: {
            status: 'error',
            lastSeen: new Date(now - 18 * 60_000).toISOString(),
            error: 'dial unix /var/run/docker.sock: permission denied',
          },
          agent: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
        },
        health: { verdict: 'critical', reasons: [{ code: 'telemetry_stale', detail: '55m' }] },
        incidents: [
          { code: 'docker_container_oom', severity: 'critical', summary: 'Checkout OOMKilled' },
        ],
      });
      const collectionFailedUnaged = makeResource({
        id: 'ctr-err-unaged',
        type: 'app-container',
        name: 'auth-proxy',
        displayName: 'auth-proxy',
        docker: { hostname: 'docker-prod-02', runtime: 'docker' },
        sourceStatus: {
          docker: {
            status: 'unauthorized',
            lastSeen: '0001-01-01T00:00:00Z',
          },
        },
        incidents: [
          {
            code: 'docker_container_restarting',
            severity: 'warning',
            summary: 'Auth restart loop',
          },
        ],
      });
      const quietStale = makeResource({
        id: 'ctr-quiet-stale',
        type: 'app-container',
        name: 'cache-worker',
        displayName: 'cache-worker',
        docker: { hostname: 'docker-prod-03', runtime: 'docker' },
        sourceStatus: {
          docker: { status: 'stale', lastSeen: new Date(now - 14 * 60_000).toISOString() },
        },
        incidents: [
          { code: 'docker_container_unhealthy', severity: 'warning', summary: 'Cache unhealthy' },
        ],
      });

      const [resources, setResources] = createSignal([
        collectionFailed,
        collectionFailedUnaged,
        quietStale,
      ]);
      const allIncidents = buildDockerIncidentRows(resources());
      expect(
        filterDockerIncidents(allIncidents, 'collection error', 'all').map((r) => r.resourceId),
      ).toEqual(['ctr-err-timed', 'ctr-err-unaged']);
      expect(
        filterDockerIncidents(allIncidents, 'stale data', 'all').map((r) => r.resourceId),
      ).toEqual(['ctr-quiet-stale']);

      renderInRouter(() => (
        <DockerAlertsTable
          incidents={buildDockerIncidentRows(resources())}
          emptyIcon={<span />}
          emptyTitle="No Docker alerts"
          emptyDescription="Active alerts appear here."
          showToolbar={false}
        />
      ));

      const timedRow = screen.getByText('Checkout OOMKilled').closest('tr')!;
      const unagedRow = screen.getByText('Auth restart loop').closest('tr')!;
      const staleRow = screen.getByText('Cache unhealthy').closest('tr')!;

      expect(within(timedRow).getByText('Collection error · 18m')).toHaveAttribute(
        'data-platform-alert-stale',
        'docker',
      );
      expect(within(timedRow).getByTitle('Critical')).toHaveClass('bg-red-500');
      expect(within(unagedRow).getByText('Collection error')).toHaveAttribute(
        'data-platform-alert-stale',
        'docker',
      );
      expect(within(staleRow).getByText('Stale data · 14m')).toBeInTheDocument();

      await fireEvent.click(timedRow);
      const notice = screen.getByTestId('docker-alert-stale-readings-notice');
      expect(notice).toHaveTextContent('Collection error.');
      expect(notice).toHaveTextContent('dial unix /var/run/docker.sock: permission denied');
      expect(notice).toHaveTextContent('Last Docker report: 18m ago');
      expect(notice).not.toHaveTextContent('55m');

      vi.advanceTimersByTime(60_000);
      expect(within(timedRow).getByText('Collection error · 19m')).toBeInTheDocument();
      expect(notice).toHaveTextContent('Last Docker report: 19m ago');

      setResources([
        makeResource({
          ...collectionFailed,
          sourceStatus: {
            ...collectionFailed.sourceStatus,
            docker: { status: 'online', lastSeen: new Date(now + 60_000).toISOString() },
          },
        }),
        collectionFailedUnaged,
        quietStale,
      ]);

      expect(within(timedRow).queryByText(/Collection error|Stale data/)).not.toBeInTheDocument();
      expect(screen.queryByTestId('docker-alert-stale-readings-notice')).not.toBeInTheDocument();
      expect(screen.getByTestId('docker-alert-detail')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
