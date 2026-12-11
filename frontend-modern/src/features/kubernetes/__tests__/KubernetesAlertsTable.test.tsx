import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import { Route, Router } from '@solidjs/router';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesAlertsTable } from '../KubernetesAlertsTable';
import { buildKubernetesIncidentRows } from '../kubernetesPageModel';

// Record drawers link to the object they are about, which needs a router.
const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));

const makeResource = ({
  id,
  type = 'pod',
  ...overrides
}: Partial<Resource> & Pick<Resource, 'id'>): Resource => ({
  id,
  name: id,
  displayName: id,
  platformId: 'cluster-1',
  platformType: 'kubernetes',
  sourceType: 'agent',
  sources: ['kubernetes'],
  status: 'online',
  type,
  lastSeen: 1_700_000_000_000,
  ...overrides,
});

afterEach(() => {
  cleanup();
});

describe('KubernetesAlertsTable', () => {
  it('links an alert drawer to its pod, filtered on the workloads tab', async () => {
    const incidents = buildKubernetesIncidentRows([
      makeResource({
        id: 'pod-payments',
        type: 'pod',
        name: 'payments-worker-abc',
        displayName: 'payments-worker-abc',
        kubernetes: { clusterName: 'prod-eu', namespace: 'services' },
        incidents: [
          { code: 'k8s_pod_crashloop', severity: 'critical', summary: 'CrashLoopBackOff' },
        ],
      }),
    ]);
    renderInRouter(() => (
      <KubernetesAlertsTable
        incidents={incidents}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No alerts"
        showToolbar={false}
      />
    ));

    await fireEvent.click(
      screen.getByRole('button', { name: 'Expand details for payments-worker-abc' }),
    );
    expect(screen.getByRole('link', { name: 'Open payments-worker-abc' })).toHaveAttribute(
      'href',
      '/kubernetes/workloads?q=payments-worker-abc',
    );
  });

  it('renders incident rows critical → warning → info with severity-coloured dots', () => {
    const incidents = buildKubernetesIncidentRows([
      makeResource({
        id: 'pod-payments',
        type: 'pod',
        name: 'payments-worker-abc',
        kubernetes: {
          clusterName: 'prod-eu',
          namespace: 'services',
          ownerKind: 'Deployment',
          ownerName: 'payments-worker',
        },
        incidents: [
          { code: 'k8s_pod_crashloop', severity: 'critical', summary: 'CrashLoopBackOff' },
        ],
      }),
      makeResource({
        id: 'dep-checkout',
        type: 'k8s-deployment',
        name: 'checkout-api',
        kubernetes: { clusterName: 'prod-eu', namespace: 'apps' },
        incidents: [
          {
            code: 'k8s_deployment_under_replicated',
            severity: 'warning',
            summary: '1 / 3 ready',
          },
        ],
      }),
      makeResource({
        id: 'node-stale',
        type: 'k8s-node',
        name: 'edge-pop-lax-01',
        kubernetes: { clusterName: 'edge' },
        incidents: [{ code: 'k8s_node_version_drift', severity: 'info', summary: 'kubelet drift' }],
      }),
    ]);

    renderInRouter(() => (
      <KubernetesAlertsTable
        incidents={incidents}
        emptyIcon={<span />}
        emptyTitle="No K8s alerts"
        emptyDescription="No K8s alerts"
        showToolbar={false}
      />
    ));

    const rows = Array.from(document.querySelectorAll('[data-kubernetes-alert-row]')).map((row) =>
      row.getAttribute('data-kubernetes-alert-row'),
    );
    expect(rows[0]).toContain('pod-payments:incident:k8s_pod_crashloop');
    expect(rows[1]).toContain('dep-checkout:incident:k8s_deployment_under_replicated');
    expect(rows[2]).toContain('node-stale:incident:k8s_node_version_drift');

    expect(screen.getAllByTitle('Critical')[0]).toHaveClass('bg-red-500');
    expect(screen.getAllByTitle('Warning')[0]).toHaveClass('bg-amber-500');
    expect(screen.getAllByTitle('Info')[0]).toHaveClass('bg-slate-400');

    expect(screen.getByText('CrashLoopBackOff')).toBeInTheDocument();
    expect(screen.getByText('1 / 3 ready')).toBeInTheDocument();
    expect(screen.getByText('prod-eu/services')).toBeInTheDocument();
  });

  it('renders the empty-state fallback when given no incidents', () => {
    renderInRouter(() => (
      <KubernetesAlertsTable
        incidents={[]}
        emptyIcon={<span data-testid="empty-icon" />}
        emptyTitle="No K8s alerts"
        emptyDescription="Active alerts appear here."
        showToolbar={false}
      />
    ));
    expect(screen.getByText('No K8s alerts')).toBeInTheDocument();
    expect(document.querySelector('[data-kubernetes-alert-row]')).toBeNull();
  });

  it('shows stale-reading cue and drawer notice when Kubernetes polling is impaired and clears on recovery', async () => {
    const stalePod = makeResource({
      id: 'pod-payments',
      type: 'pod',
      name: 'payments-worker-abc',
      kubernetes: { clusterName: 'prod-eu', namespace: 'services' },
      sourceStatus: {
        kubernetes: { status: 'stale', error: 'apiserver connection refused' },
      },
      incidents: [{ code: 'k8s_pod_crashloop', severity: 'critical', summary: 'CrashLoopBackOff' }],
    });
    const [resources, setResources] = createSignal([stalePod]);

    renderInRouter(() => (
      <KubernetesAlertsTable
        incidents={buildKubernetesIncidentRows(resources())}
        emptyIcon={<span />}
        emptyTitle="No K8s alerts"
        emptyDescription="Active alerts appear here."
        showToolbar={false}
      />
    ));

    const row = screen.getByText('CrashLoopBackOff').closest('tr')!;
    expect(within(row).getByText('Stale data')).toHaveAttribute(
      'data-platform-alert-stale',
      'kubernetes',
    );
    expect(within(row).getByTitle('Critical')).toHaveClass('bg-red-500');

    await fireEvent.click(row);
    const notice = screen.getByTestId('kubernetes-alert-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('apiserver connection refused');
    expect(notice).toHaveTextContent(
      'This alert reflects the last report received and may no longer be current.',
    );

    setResources([
      makeResource({
        ...stalePod,
        sourceStatus: { kubernetes: { status: 'online' } },
      }),
    ]);

    await waitFor(() => {
      expect(screen.queryByText('Stale data')).not.toBeInTheDocument();
      expect(
        screen.queryByTestId('kubernetes-alert-stale-readings-notice'),
      ).not.toBeInTheDocument();
    });
  });

  it('distinguishes failure, degraded collection and silence without blaming a fresh source', async () => {
    const now = Date.now();
    const lastSeen = new Date(now - 25 * 60_000).toISOString();
    const health = {
      verdict: 'stale' as const,
      reasons: [{ code: 'telemetry_stale', detail: '7h' }],
    };
    const incidents = buildKubernetesIncidentRows(
      (
        [
          ['failed-pod', { kubernetes: { status: 'unauthorized', error: 'Forbidden', lastSeen } }],
          ['degraded-pod', { kubernetes: { status: 'warning' }, agent: { status: 'stale' } }],
          ['silent-pod', { kubernetes: { status: 'stale', lastSeen } }],
          ['fresh-pod', { kubernetes: { status: 'online' }, agent: { status: 'stale' } }],
          ['agent-only-pod', { agent: { status: 'stale' } }],
        ] as const
      ).map(([id, sourceStatus]) =>
        makeResource({
          id,
          sourceStatus,
          ...(id === 'silent-pod' ? {} : { health }),
          incidents: [
            { code: 'k8s_pod_crashloop', severity: 'critical', summary: 'CrashLoopBackOff' },
          ],
        }),
      ),
    );
    renderInRouter(() => (
      <KubernetesAlertsTable
        incidents={incidents}
        emptyIcon={<span />}
        emptyTitle="No K8s alerts"
        emptyDescription="Active alerts appear here."
        showToolbar={false}
      />
    ));

    const row = (id: string) => screen.getByText(id).closest('tr')!;
    const cue = (id: string) => row(id).querySelector('[data-platform-alert-stale]');
    expect(cue('failed-pod')).toHaveTextContent('Collection error · 25m');
    expect(cue('degraded-pod')).toHaveTextContent(/^Collection degraded$/);
    expect(cue('silent-pod')).toHaveTextContent('Stale data · 25m');
    expect(cue('fresh-pod')).toBeNull();
    expect(cue('agent-only-pod')).toBeNull();
    expect(within(row('failed-pod')).getByTitle('Critical')).toHaveClass('bg-red-500');

    await fireEvent.click(
      within(row('failed-pod')).getByRole('button', { name: /Expand details/ }),
    );
    const notice = screen.getByTestId('kubernetes-alert-stale-readings-notice');
    expect(notice).toHaveTextContent('Kubernetes collection error');
    expect(notice).toHaveTextContent('Last error: Forbidden.');
    expect(notice).toHaveTextContent('Last Kubernetes report: 25m ago.');
    expect(notice).not.toHaveTextContent('7h');
  });

  it('ticks Kubernetes alert stale cues and open drawer notices live from sourceStatus.kubernetes.lastSeen', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const stalePod = makeResource({
        id: 'pod-live-alert',
        type: 'pod',
        name: 'payments-live-abc',
        kubernetes: { clusterName: 'prod-eu', namespace: 'services' },
        sourceStatus: {
          kubernetes: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
        incidents: [
          { code: 'k8s_pod_crashloop', severity: 'critical', summary: 'CrashLoopBackOff' },
        ],
      });

      renderInRouter(() => (
        <KubernetesAlertsTable
          incidents={buildKubernetesIncidentRows([stalePod])}
          emptyIcon={<span />}
          emptyTitle="No K8s alerts"
          emptyDescription="Active alerts appear here."
          showToolbar={false}
        />
      ));

      const row = screen.getByText('CrashLoopBackOff').closest('tr')!;
      expect(within(row).getByText('Stale data · 25m')).toBeInTheDocument();
      await fireEvent.click(row);
      const notice = screen.getByTestId('kubernetes-alert-stale-readings-notice');
      expect(notice).toHaveTextContent('No Kubernetes report for 25m');

      vi.advanceTimersByTime(60_000);
      expect(within(row).getByText('Stale data · 26m')).toBeInTheDocument();
      expect(notice).toHaveTextContent('No Kubernetes report for 26m');
    } finally {
      vi.useRealTimers();
    }
  });
});
