import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesDeploymentsTable } from '../KubernetesDeploymentsTable';

const makeResource = ({
  id,
  type = 'k8s-deployment',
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
  vi.useRealTimers();
});

describe('KubernetesDeploymentsTable', () => {
  it('renders Deployment status fields from the Kubernetes apps API contract', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-05-24T17:00:00Z'));

    render(() => (
      <KubernetesDeploymentsTable
        resources={[
          makeResource({
            id: 'checkout-api',
            customUrl: 'https://checkout.internal',
            kubernetes: {
              clusterId: 'prod-euw1',
              clusterName: 'Production EUW1',
              namespace: 'services',
              resourceKind: 'Deployment',
              resourceUid: 'deploy-uid-1',
              deploymentUid: 'deploy-uid-1',
              desiredReplicas: 4,
              updatedReplicas: 3,
              readyReplicas: 2,
              availableReplicas: 2,
              observedGeneration: 12,
              createdAt: '2026-05-24T15:00:00Z',
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No deployments"
        emptyDescription="No deployments"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Deployment')).toBeInTheDocument();
    expect(screen.getByText('Namespace')).toBeInTheDocument();
    expect(screen.getByText('Cluster')).toBeInTheDocument();
    expect(screen.getByText('Desired')).toBeInTheDocument();
    expect(screen.getByText('Updated')).toBeInTheDocument();
    expect(screen.getByText('Ready')).toBeInTheDocument();
    expect(screen.getByText('Rdy')).toBeInTheDocument();
    expect(screen.getByText('Available')).toBeInTheDocument();
    expect(screen.getByText('Avail')).toBeInTheDocument();
    // observedGeneration is deliberately not a column: the raw number is
    // unactionable without the spec generation beside it.
    expect(screen.queryByText('Observed')).toBeNull();
    expect(screen.getByText('Age')).toBeInTheDocument();

    expect(screen.getByText('checkout-api')).toBeInTheDocument();
    expect(screen.getByText('services', { selector: 'td' })).toBeInTheDocument();
    expect(screen.getByText('Production EUW1')).toBeInTheDocument();
    expect(screen.getByText('4')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getAllByText('2')).toHaveLength(2);
    expect(document.querySelector('.k8s-deployment-ready-total')).toHaveTextContent('/4');
    expect(screen.queryByText('12')).toBeNull();
    expect(screen.getByText('2h ago')).toBeInTheDocument();
    expect(
      document.querySelector('[data-kubernetes-deployment-row="checkout-api"]'),
    ).not.toBeNull();
    expect(
      screen.getByRole('link', { name: 'Open web interface for checkout-api' }),
    ).toHaveAttribute('href', 'https://checkout.internal');
    expect(screen.getByText('checkout-api').closest('a')).toBeNull();
  });

  it('names the cluster on narrow rows in one Scope column and keeps both columns when wide', () => {
    const { container } = render(() => (
      <KubernetesDeploymentsTable
        resources={['Production EU', 'Staging EU'].map((clusterName) =>
          makeResource({
            id: `${clusterName}-checkout-api`,
            name: 'checkout-api',
            kubernetes: { clusterId: clusterName, clusterName, namespace: 'services' },
          }),
        )}
        emptyIcon={<span />}
        emptyTitle="No deployments"
        emptyDescription="No deployments"
        showToolbar={false}
      />
    ));

    const scopes = [...container.querySelectorAll('td [data-kubernetes-scope]')];
    expect(scopes.map((scope) => scope.textContent).sort()).toEqual([
      'Production EU/services',
      'Staging EU/services',
    ]);
    for (const scope of scopes) {
      expect(scope.closest('td')).toHaveClass('k8s-deployment-scope-column');
      expect(scope.closest('td')).not.toHaveClass('hidden');
    }
    expect(screen.getByText('Scope').closest('th')).toHaveClass('k8s-deployment-scope-column');
    for (const heading of ['Namespace', 'Cluster']) {
      expect(screen.getByText(heading).closest('th')).toHaveClass('hidden', 'md:table-cell');
    }
  });

  it('maps Deployment status from replica progress and orders attention rows first', () => {
    render(() => (
      <KubernetesDeploymentsTable
        resources={[
          makeResource({
            id: 'healthy',
            kubernetes: { desiredReplicas: 3, readyReplicas: 3 },
          }),
          makeResource({
            id: 'partial',
            kubernetes: { desiredReplicas: 3, readyReplicas: 1 },
          }),
          makeResource({
            id: 'broken',
            kubernetes: { desiredReplicas: 3, readyReplicas: 0 },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No deployments"
        emptyDescription="No deployments"
        showToolbar={false}
      />
    ));

    const rows = Array.from(document.querySelectorAll('[data-kubernetes-deployment-row]')).map(
      (row) => row.getAttribute('data-kubernetes-deployment-row'),
    );
    expect(rows).toEqual(['broken', 'partial', 'healthy']);
    expect(screen.getByTitle('0 / 3 ready')).toHaveClass('bg-red-500');
    expect(screen.getByTitle('1 / 3 ready')).toHaveClass('bg-amber-500');
    expect(screen.getByTitle('Ready')).toHaveClass('bg-emerald-500');
    // The Ready count behind each verdict reads in its dot's colour.
    const readyCell = (variant: string) =>
      document.querySelector(`[data-kubernetes-deployment-ready="${variant}"]`);
    expect(readyCell('danger')).toHaveClass('text-red-600');
    expect(readyCell('warning')).toHaveClass('text-amber-700');
    expect(readyCell('success')).toHaveClass('text-base-content');
  });

  it('sizes the tablet band for a long name and keeps Desired for wide tables', () => {
    const { container } = render(() => (
      <KubernetesDeploymentsTable
        resources={[
          makeResource({
            id: 'ingress-nginx-controller',
            kubernetes: {
              namespace: 'ingress-nginx',
              resourceKind: 'Deployment',
              desiredReplicas: 2,
              readyReplicas: 2,
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No deployments"
        emptyDescription="No deployments"
        showToolbar={false}
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    const byLabel = (label: string) =>
      headers.find((th) => th.textContent?.includes(label)) as HTMLElement | undefined;
    // The band gives the name about a third of the row and the counts little.
    expect(byLabel('Deployment')?.style.getPropertyValue('--platform-table-band-width')).toBe(
      '36%',
    );
    expect(byLabel('Ready')?.style.getPropertyValue('--platform-table-band-width')).toBe('9.5%');
    // Ready already shows the desired count as its denominator (2/2).
    const desired = byLabel('Desired');
    expect(desired).toHaveClass('hidden', 'md:table-cell');
    expect(desired?.style.getPropertyValue('--platform-table-band-width')).toBe('');
  });

  it('surfaces stale readings on retained ready deployments while keeping shortfall severity first', () => {
    const staleReady = makeResource({
      id: 'stale-ready',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-11-26T10:00:00Z' } },
      kubernetes: { desiredReplicas: 3, readyReplicas: 3 },
    });
    const staleBroken = makeResource({
      id: 'stale-broken',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-11-26T10:00:00Z' } },
      kubernetes: { desiredReplicas: 3, readyReplicas: 0 },
    });

    const { container } = render(() => (
      <KubernetesDeploymentsTable
        resources={[staleReady, staleBroken]}
        emptyIcon={<span />}
        emptyTitle="No deployments"
        emptyDescription="No deployments"
        showToolbar={false}
      />
    ));

    const readyRow = container.querySelector('[data-kubernetes-deployment-row="stale-ready"]');
    expect(readyRow?.querySelector('[title="Stale data"]')).toHaveClass('bg-amber-500');
    expect(readyRow?.querySelector('[data-kubernetes-stale="deployment"]')).toHaveTextContent(
      'Stale data',
    );
    expect(readyRow?.querySelector('[data-kubernetes-deployment-ready="warning"]')).toHaveClass(
      'text-amber-700',
    );

    const brokenRow = container.querySelector('[data-kubernetes-deployment-row="stale-broken"]');
    expect(brokenRow?.querySelector('[title="0 / 3 ready"]')).toHaveClass('bg-red-500');
    expect(brokenRow?.querySelector('[data-kubernetes-stale="deployment"]')).toHaveTextContent(
      'Stale data',
    );

    // Retained replica counts and age cells dim on stale deployments.
    const readyCells = Array.from(
      container.querySelectorAll('[data-kubernetes-deployment-row="stale-ready"] td'),
    );
    for (const idx of [4, 5, 6, 7, 8]) {
      expect(readyCells[idx]).toHaveClass('last-known-reading');
    }
    expect(readyCells[0]).not.toHaveClass('last-known-reading');
  });
});
