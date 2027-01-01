import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesPodsTable } from '../KubernetesPodsTable';

// Generated Kubernetes names render as a truncating head and a kept tail, so
// the full name is the text of the name wrapper rather than of one text node.
const kubernetesName =
  (name: string) =>
  (_content: string, element: Element | null): boolean =>
    element?.hasAttribute('data-kubernetes-name') === true && element.textContent === name;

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

describe('KubernetesPodsTable', () => {
  it('keeps placement and age visible in the phone column set', () => {
    const { container } = render(() => (
      <KubernetesPodsTable
        resources={[makeResource({ id: 'checkout-api' })]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    expect(headers.find((header) => header.textContent?.includes('Pod'))).toHaveClass(
      'platform-table-mobile-w-30',
    );
    expect(headers.find((header) => header.textContent?.includes('Age'))).toHaveClass(
      'platform-table-mobile-w-10',
    );
    expect(headers.find((header) => header.textContent?.includes('Scope'))).toHaveClass(
      'platform-table-mobile-w-20',
    );
  });

  it('renders native Pod status, container readiness, ownership, and placement fields', () => {
    render(() => (
      <KubernetesPodsTable
        resources={[
          makeResource({
            id: 'checkout-api-6c746d5bcf-c7z2p',
            customUrl: 'https://checkout-pod.internal',
            kubernetes: {
              clusterId: 'prod-euw1',
              namespace: 'services',
              nodeName: 'prod-euw1-k8s-02',
              podName: 'checkout-api-6c746d5bcf-c7z2p',
              podPhase: 'Running',
              podContainers: [
                {
                  name: 'checkout-api',
                  image: 'ghcr.io/pulse-demo/checkout-api:2026.04',
                  ready: true,
                  restartCount: 2,
                  state: 'running',
                },
                {
                  name: 'metrics-sidecar',
                  image: 'ghcr.io/pulse-demo/metrics-sidecar:1.9',
                  ready: false,
                  restartCount: 1,
                  state: 'waiting',
                },
              ],
              restarts: 3,
              ownerKind: 'Deployment',
              ownerName: 'checkout-api',
              image: 'ghcr.io/pulse-demo/checkout-api:2026.04',
              uptimeSeconds: 7_200,
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Pod')).toBeInTheDocument();
    expect(screen.getByText('Scope')).toBeInTheDocument();
    expect(screen.getByText('Node')).toBeInTheDocument();
    expect(screen.getByText('Status')).toBeInTheDocument();
    expect(screen.getByText('Ready')).toBeInTheDocument();
    expect(screen.getByText('Restarts')).toBeInTheDocument();
    expect(screen.getByText('Owner')).toBeInTheDocument();
    expect(screen.getByText('Image')).toBeInTheDocument();
    expect(screen.getByText('Age')).toBeInTheDocument();

    expect(screen.getByText(kubernetesName('checkout-api-6c746d5bcf-c7z2p'))).toBeInTheDocument();
    // One cluster in view: the scope cell shows the namespace and keeps the
    // full cluster/namespace scope on hover.
    const scopeCell = screen.getByText('services').closest('[data-kubernetes-scope]');
    expect(scopeCell).toHaveAttribute('title', 'prod-euw1/services');
    // Assistive technology gets the full scope in place of the shortened text.
    expect(screen.getByText('services')).toHaveAttribute('aria-hidden', 'true');
    expect(scopeCell?.querySelector('.sr-only')).toHaveTextContent('prod-euw1/services');
    expect(screen.getByText(kubernetesName('prod-euw1-k8s-02'))).toBeInTheDocument();
    // Narrow columns truncate the head and keep the generated tail, so
    // replicas and nodes stay distinguishable. The title keeps the full name.
    const podName = screen.getByText(kubernetesName('checkout-api-6c746d5bcf-c7z2p'));
    expect(podName).toHaveAttribute('title', 'checkout-api-6c746d5bcf-c7z2p');
    expect(podName.querySelector('[data-kubernetes-name-tail]')).toHaveTextContent('-c7z2p');
    expect(podName.querySelector('.truncate')).toHaveTextContent('checkout-api-6c746d5bcf');
    expect(
      screen
        .getByText(kubernetesName('prod-euw1-k8s-02'))
        .querySelector('[data-kubernetes-name-tail]'),
    ).toHaveTextContent('-02');
    // Raw phase is Running, but the metrics-sidecar container is not ready;
    // the status column shows the mapped label, not the phase, in the
    // amber its row dot shows.
    const status = document.querySelector('[data-kubernetes-pod-status]');
    expect(status).toHaveTextContent('Not ready');
    expect(status).toHaveClass('text-amber-700');
    // A phone hides Status, so attention labels stack below the pod name to avoid clipping.
    const phoneStatus = document.querySelector('[data-kubernetes-pod-status-phone]');
    expect(phoneStatus).toHaveTextContent('Not ready');
    expect(phoneStatus).toHaveClass(
      'platform-table-phone-only-inline',
      'text-[11px]',
      'leading-tight',
      'text-amber-700',
    );
    expect(phoneStatus).toHaveClass('min-w-0', 'truncate');
    expect(phoneStatus).not.toHaveClass('sr-only');
    expect(phoneStatus?.parentElement).toHaveClass('flex-col');
    expect(phoneStatus?.parentElement).not.toHaveClass('items-center');
    expect(screen.getByText('1/2')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByText('Deployment/checkout-api')).toBeInTheDocument();
    expect(screen.getByText('ghcr.io/pulse-demo/checkout-api:2026.04')).toBeInTheDocument();
    expect(screen.getByText('2h')).toBeInTheDocument();
    expect(
      document.querySelector('[data-kubernetes-pod-row="checkout-api-6c746d5bcf-c7z2p"]'),
    ).not.toBeNull();
    expect(
      screen.getByRole('link', {
        name: 'Open web interface for checkout-api-6c746d5bcf-c7z2p',
      }),
    ).toHaveAttribute('href', 'https://checkout-pod.internal');
    expect(
      screen.getByText(kubernetesName('checkout-api-6c746d5bcf-c7z2p')).closest('a'),
    ).toBeNull();
  });

  it('copies a generated name without a break between its head and tail', () => {
    const { container } = render(() => (
      <KubernetesPodsTable
        resources={[
          makeResource({
            id: 'cron-nightly-backfill-28918234',
            kubernetes: {
              clusterId: 'prod-euw1',
              namespace: 'batch',
              nodeName: 'prod-euw1-k8s-02',
              podName: 'cron-nightly-backfill-28918234',
              podPhase: 'Running',
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    // Head and tail are flex items, so a browser copy would put a line break
    // between them; a selection inside one name copies as the name.
    const podName = screen.getByText(kubernetesName('cron-nightly-backfill-28918234'));
    expect(podName.querySelector('[data-kubernetes-name-tail]')).toHaveTextContent('-28918234');
    const copy = (selected: Node) => {
      const range = document.createRange();
      range.selectNodeContents(selected);
      window.getSelection()?.removeAllRanges();
      window.getSelection()?.addRange(range);
      const setData = vi.fn();
      const event = new Event('copy', { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', { value: { setData } });
      podName.dispatchEvent(event);
      return { setData, prevented: event.defaultPrevented };
    };
    const inside = copy(podName);
    expect(inside.setData).toHaveBeenCalledWith('text/plain', 'cron-nightly-backfill-28918234');
    expect(inside.prevented).toBe(true);
    // A selection wider than the name (a whole row) is left to the browser.
    const wider = copy(container);
    expect(wider.setData).not.toHaveBeenCalled();
    expect(wider.prevented).toBe(false);
  });

  it('renders pod rows with status mapped from podPhase + container readiness, attention rows first', () => {
    render(() => (
      <KubernetesPodsTable
        resources={[
          makeResource({
            id: 'happy-pod',
            kubernetes: {
              podPhase: 'Running',
              podContainers: [{ ready: true, state: 'running' }],
            },
          }),
          makeResource({
            id: 'crashing-pod',
            kubernetes: {
              podPhase: 'Running',
              podContainers: [{ ready: false, state: 'waiting', reason: 'CrashLoopBackOff' }],
            },
          }),
          makeResource({
            id: 'not-ready-pod',
            kubernetes: {
              podPhase: 'Running',
              podContainers: [
                { ready: true, state: 'running' },
                { ready: false, state: 'running' },
              ],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    const rows = Array.from(document.querySelectorAll('[data-kubernetes-pod-row]')).map((row) =>
      row.getAttribute('data-kubernetes-pod-row'),
    );
    expect(rows).toEqual(['crashing-pod', 'not-ready-pod', 'happy-pod']);
    // The failure reason is visible cell text, not just a dot tooltip.
    // Each label reads twice: the Status column and the phone line under the name.
    expect(screen.getAllByText('CrashLoopBackOff')).toHaveLength(2);
    expect(screen.getAllByText('Not ready')).toHaveLength(2);
    expect(
      screen.getAllByTitle('CrashLoopBackOff').some((el) => el.classList.contains('bg-red-500')),
    ).toBe(true);
    expect(
      screen.getAllByTitle('Not ready').some((el) => el.classList.contains('bg-amber-500')),
    ).toBe(true);
    expect(
      screen.getAllByTitle('Running').some((el) => el.classList.contains('bg-emerald-500')),
    ).toBe(true);
  });

  it('keeps the cluster in the scope cell when several clusters are in view', () => {
    render(() => (
      <KubernetesPodsTable
        resources={[
          makeResource({
            id: 'eu-pod',
            kubernetes: { clusterName: 'prod-eu', namespace: 'services', podName: 'eu-pod' },
          }),
          makeResource({
            id: 'us-pod',
            kubernetes: { clusterName: 'prod-us', namespace: 'services', podName: 'us-pod' },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    const scopes = [...document.querySelectorAll('[data-kubernetes-scope]')];
    expect(scopes.map((scope) => scope.textContent).sort()).toEqual([
      'prod-eu/services',
      'prod-us/services',
    ]);
  });

  it('shows Stale data for a stale Running pod while preserving CrashLoopBackOff above staleness', () => {
    const staleRunning = makeResource({
      id: 'api-stale-1',
      status: 'online',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-11-26T10:00:00Z' } },
      kubernetes: {
        clusterName: 'prod-eu',
        namespace: 'services',
        podName: 'api-stale-1',
        podPhase: 'Running',
        podContainers: [{ name: 'api', ready: true, state: 'running' }],
      },
    });
    const staleCrash = makeResource({
      id: 'worker-crash-1',
      status: 'degraded',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-11-26T10:00:00Z' } },
      kubernetes: {
        clusterName: 'prod-eu',
        namespace: 'services',
        podName: 'worker-crash-1',
        podPhase: 'Running',
        podContainers: [
          { name: 'worker', ready: false, state: 'waiting', reason: 'CrashLoopBackOff' },
        ],
      },
    });

    const { container } = render(() => (
      <KubernetesPodsTable
        resources={[staleRunning, staleCrash]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    const runningRow = container.querySelector('[data-kubernetes-pod-row="api-stale-1"]');
    expect(runningRow?.querySelector('[data-kubernetes-pod-status="warning"]')).toHaveTextContent(
      'Stale data',
    );
    expect(
      runningRow?.querySelector('[data-kubernetes-pod-status-phone="warning"]'),
    ).toHaveTextContent('Stale data');

    const crashRow = container.querySelector('[data-kubernetes-pod-row="worker-crash-1"]');
    expect(crashRow?.querySelector('[data-kubernetes-pod-status="danger"]')).toHaveTextContent(
      'CrashLoopBackOff',
    );
    expect(
      crashRow?.querySelector('[data-kubernetes-pod-status-phone="danger"]'),
    ).toHaveTextContent('CrashLoopBackOff');
    expect(crashRow?.querySelector('[data-kubernetes-stale="pod"]')).toHaveTextContent(
      'Stale data',
    );
    // Avoid duplicating "Stale data" when the status label already says Stale data.
    expect(runningRow?.querySelector('[data-kubernetes-stale="pod"]')).toBeNull();
  });

  it('qualifies health-stale Running pods and shows live-aged Collection error status on collection-errored pods without duplicating cues', () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date('2026-12-01T18:18:00Z'));
      const healthStalePod = makeResource({
        id: 'edge-web-1',
        status: 'online',
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
        kubernetes: {
          clusterName: 'edge-us',
          namespace: 'default',
          podName: 'edge-web-1',
          podPhase: 'Running',
          podContainers: [{ name: 'web', ready: true, state: 'running' }],
        },
      });
      const erroredPod = makeResource({
        id: 'api-err-1',
        status: 'online',
        sourceStatus: {
          kubernetes: {
            status: 'error',
            lastSeen: '2026-12-01T18:00:00Z',
            error: '403 Forbidden: pods is forbidden',
          },
        },
        kubernetes: {
          clusterName: 'prod-eu',
          namespace: 'services',
          podName: 'api-err-1',
          podPhase: 'Running',
          podContainers: [{ name: 'api', ready: true, state: 'running' }],
        },
      });
      const erroredCrashPod = makeResource({
        id: 'api-crash-err-1',
        status: 'degraded',
        sourceStatus: {
          kubernetes: {
            status: 'error',
            lastSeen: '2026-12-01T18:00:00Z',
            error: '403 Forbidden: pods is forbidden',
          },
        },
        kubernetes: {
          clusterName: 'prod-eu',
          namespace: 'services',
          podName: 'api-crash-err-1',
          podPhase: 'Running',
          podContainers: [
            { name: 'api', ready: false, state: 'waiting', reason: 'CrashLoopBackOff' },
          ],
        },
      });

      const { container } = render(() => (
        <KubernetesPodsTable
          resources={[healthStalePod, erroredPod, erroredCrashPod]}
          emptyIcon={<span />}
          emptyTitle="No pods"
          emptyDescription="No pods"
          showToolbar={false}
        />
      ));

      const edgeRow = container.querySelector('[data-kubernetes-pod-row="edge-web-1"]');
      expect(edgeRow?.querySelector('[data-kubernetes-pod-status="warning"]')).toHaveTextContent(
        'Stale data · 14m',
      );

      const errRow = container.querySelector('[data-kubernetes-pod-row="api-err-1"]');
      expect(errRow?.querySelector('[data-kubernetes-pod-status="warning"]')).toHaveTextContent(
        'Collection error · 18m',
      );
      expect(
        errRow?.querySelector('[data-kubernetes-pod-status-phone="warning"]'),
      ).toHaveTextContent('Collection error · 18m');
      expect(errRow?.querySelector('[data-kubernetes-stale="pod"]')).toBeNull();

      const crashErrRow = container.querySelector('[data-kubernetes-pod-row="api-crash-err-1"]');
      expect(crashErrRow?.querySelector('[data-kubernetes-pod-status="danger"]')).toHaveTextContent(
        'CrashLoopBackOff',
      );
      expect(crashErrRow?.querySelector('[data-kubernetes-stale="pod"]')).toHaveTextContent(
        'Collection error · 18m',
      );

      vi.advanceTimersByTime(60_000);
      expect(errRow?.querySelector('[data-kubernetes-pod-status="warning"]')).toHaveTextContent(
        'Collection error · 19m',
      );
      expect(crashErrRow?.querySelector('[data-kubernetes-stale="pod"]')).toHaveTextContent(
        'Collection error · 19m',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('gives Ready, Restarts, and Age balanced phone column widths without header collision', () => {
    const { container } = render(() => (
      <KubernetesPodsTable
        resources={[
          makeResource({
            id: 'web-0',
            status: 'online',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              podName: 'web-0',
              podPhase: 'Running',
              podContainers: [{ name: 'web', ready: true, state: 'running' }],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    const headers = Array.from(container.querySelectorAll('thead th'));
    expect(headers.find((th) => th.textContent?.includes('Ready'))).toHaveClass(
      'platform-table-mobile-w-15',
    );
    expect(headers.find((th) => th.textContent?.includes('Restarts'))).toHaveClass(
      'platform-table-mobile-w-15',
    );
    expect(headers.find((th) => th.textContent?.includes('Age'))).toHaveClass(
      'platform-table-mobile-w-10',
    );
  });

  it('dims retained Ready, Restarts, and Age cells on stale pods while keeping healthy pods undimmed', () => {
    const healthyPod = makeResource({
      id: 'pod-healthy',
      name: 'web-healthy-0',
      status: 'online',
      sourceStatus: { kubernetes: { status: 'connected' } },
      kubernetes: {
        clusterName: 'prod',
        namespace: 'apps',
        podName: 'web-healthy-0',
        podPhase: 'Running',
        podContainers: [{ name: 'web', ready: true, state: 'running', restartCount: 0 }],
      },
    });
    const stalePod = makeResource({
      id: 'pod-stale',
      name: 'web-stale-0',
      status: 'online',
      sourceStatus: { kubernetes: { status: 'stale', lastSeen: '2026-12-22T06:00:00Z' } },
      kubernetes: {
        clusterName: 'prod',
        namespace: 'apps',
        podName: 'web-stale-0',
        podPhase: 'Running',
        podContainers: [{ name: 'web', ready: true, state: 'running', restartCount: 2 }],
      },
    });

    const { container } = render(() => (
      <KubernetesPodsTable
        resources={[healthyPod, stalePod]}
        emptyIcon={<span />}
        emptyTitle="No pods"
        emptyDescription="No pods"
        showToolbar={false}
      />
    ));

    // Columns: Pod(0), Scope(1), Node(2), Status(3), Ready(4), Restarts(5), Owner(6), Image(7), Age(8)
    const healthyCells = Array.from(
      container.querySelectorAll('[data-kubernetes-pod-row="pod-healthy"] td'),
    );
    const staleCells = Array.from(
      container.querySelectorAll('[data-kubernetes-pod-row="pod-stale"] td'),
    );
    for (const idx of [4, 5, 8]) {
      expect(healthyCells[idx]).not.toHaveClass('last-known-reading');
      expect(staleCells[idx]).toHaveClass('last-known-reading');
    }
    expect(staleCells[0]).not.toHaveClass('last-known-reading');
  });
});
