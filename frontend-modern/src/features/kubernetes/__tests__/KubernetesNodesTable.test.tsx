import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { KubernetesNodesTable } from '../KubernetesNodesTable';

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: () => <div data-testid="responsive-metric-cell" />,
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: () => <div data-testid="stacked-memory-bar" />,
}));

// The websocket's activeAlerts is a Solid store, so rows must follow it live.
const activeAlertsRef = vi.hoisted(() => ({ current: {} as Record<string, Alert> }));

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsRef.current }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 85 }),
  }),
}));

const makeNodeResource = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'k8s:prod-west:node:worker-01',
  name: 'worker-01',
  displayName: 'worker-01',
  platformId: 'prod-west',
  platformType: 'kubernetes',
  sourceType: 'hybrid',
  status: 'online',
  type: 'k8s-node',
  lastSeen: 1_700_000_000_000,
  uptime: 86_400,
  cpu: { current: 42 },
  memory: { total: 32_000, used: 20_000, free: 12_000, current: 62.5 },
  kubernetes: {
    clusterId: 'prod-west',
    clusterName: 'prod-west',
    nodeName: 'worker-01',
    ready: true,
    roles: ['worker'],
    kubeletVersion: 'v1.31.3',
    containerRuntimeVersion: 'containerd://1.7.20',
    capacityCpuCores: 8,
    capacityMemoryBytes: 32_000,
    capacityPods: 110,
  },
  ...overrides,
});

const [activeAlerts, setActiveAlerts] = createStore<Record<string, Alert>>({});
activeAlertsRef.current = activeAlerts;

afterEach(() => {
  cleanup();
  setActiveAlerts(reconcile({}));
  vi.clearAllMocks();
});

describe('KubernetesNodesTable', () => {
  it('keeps node identity readable on phones and demotes capacity below tablet width', () => {
    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[makeNodeResource()]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
      />
    ));

    const headers = [...container.querySelectorAll('thead th')];
    expect(headers.find((header) => header.textContent?.includes('Node'))).toHaveClass(
      'platform-table-mobile-w-38',
    );
    expect(headers.find((header) => header.textContent?.includes('Cluster'))).toHaveClass(
      'platform-table-mobile-w-20',
    );
    expect(headers.find((header) => header.textContent?.includes('Capacity'))).toHaveClass(
      'platform-table-phone-hidden',
    );
    expect(headers.find((header) => header.textContent?.includes('Role'))).toHaveClass(
      'platform-table-phone-hidden',
    );
    // The dot carries the state on phones, so the Status column is desktop-only.
    expect(headers.find((header) => header.textContent?.includes('Status'))).toHaveClass(
      'platform-table-phone-hidden',
    );
  });

  it('says why a node is not Ready in its Status column and to assistive tech', () => {
    render(() => (
      <KubernetesNodesTable
        resources={[
          makeNodeResource({ kubernetes: { ...makeNodeResource().kubernetes, ready: false } }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
      />
    ));

    // Desktop: the Status column says it. Phones: the column is demoted and a
    // phone-only screen-reader label says it, so it is never announced twice.
    const labels = screen.getAllByText('NotReady');
    expect(labels).toHaveLength(2);
    expect(labels.some((label) => label.closest('.platform-table-phone-hidden'))).toBe(true);
    expect(
      labels.some((label) => label.classList.contains('platform-table-phone-only-inline')),
    ).toBe(true);
    expect(screen.queryByLabelText('NotReady')).toBeNull();
  });

  it('keeps node identity inert and launches its web interface without expanding the row', () => {
    const node = makeNodeResource({ customUrl: 'https://worker-01.internal' });

    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[node]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
      />
    ));

    const row = container.querySelector('[data-kubernetes-node-row]') as HTMLElement;
    const launchLink = screen.getByRole('link', {
      name: 'Open web interface for worker-01',
    });

    expect(screen.getByText('worker-01').closest('a')).toBeNull();
    expect(launchLink).toHaveAttribute('href', 'https://worker-01.internal');
    expect(launchLink).toHaveAttribute('target', '_blank');
    expect(launchLink).toHaveAttribute('rel', 'noopener noreferrer');
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    fireEvent.click(launchLink);
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });
  it('tints a node row for the open alerts its drawer lists and leads with it', () => {
    const agentAlert = (id: string, resourceId: string, overrides: Partial<Alert> = {}): Alert => ({
      id,
      type: 'memory',
      level: 'critical',
      resourceId,
      resourceName: 'Prod Euw1 K8s 02',
      node: 'prod-euw1-k8s-02',
      instance: '',
      message: 'Agent memory at 100.0%',
      value: 100,
      threshold: 90,
      startTime: '2026-10-06T10:00:00Z',
      acknowledged: false,
      ...overrides,
    });
    // A node that runs a Pulse agent is an agent row; its alerts are keyed
    // "agent:<agentId>" and carry the hostname, never the row id or name.
    const agentNode = (id: string, name: string, agentId: string, ready = true) =>
      makeNodeResource({
        id,
        name,
        displayName: name,
        type: 'agent',
        agent: { agentId },
        kubernetes: { ...makeNodeResource().kubernetes, nodeName: id, ready },
      } as Partial<Resource>);
    setActiveAlerts({
      memory: agentAlert('memory', 'agent:host-k8s-node-2'),
    });

    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[
          agentNode('node-1', 'Prod Euw1 K8s 01', 'host-k8s-node-1'),
          agentNode('node-2', 'Prod Euw1 K8s 02', 'host-k8s-node-2'),
          makeNodeResource({
            id: 'node-3',
            name: 'Prod Euw1 K8s 03',
            kubernetes: { ...makeNodeResource().kubernetes, unschedulable: true },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
      />
    ));

    const row = (id: string) =>
      container.querySelector(`[data-kubernetes-node-row="${id}"]`) as HTMLElement;
    const order = () =>
      [...container.querySelectorAll('[data-kubernetes-node-row]')].map((element) =>
        element.getAttribute('data-kubernetes-node-row'),
      );
    expect(row('node-2')).toHaveClass('bg-red-50');
    expect(row('node-1')).not.toHaveClass('bg-red-50');
    // A Ready node with a critical alert leads, ahead of a cordoned node.
    expect(order()).toEqual(['node-2', 'node-3', 'node-1']);

    // The tint and the order follow the live alert store: acknowledging
    // clears both, and a new warning tints the row amber.
    setActiveAlerts('memory', 'acknowledged', true);
    expect(row('node-2')).not.toHaveClass('bg-red-50');
    expect(order()).toEqual(['node-3', 'node-1', 'node-2']);
    setActiveAlerts('memory', { acknowledged: false, level: 'warning' });
    expect(row('node-2')).toHaveClass('bg-yellow-50');
    // An expanded row drops the tint while its drawer lists the alert.
    fireEvent.click(row('node-2'));
    expect(row('node-2')).not.toHaveClass('bg-yellow-50');
    fireEvent.click(row('node-2'));
    expect(row('node-2')).toHaveClass('bg-yellow-50');
    setActiveAlerts(reconcile({}));
    expect(row('node-2')).not.toHaveClass('bg-yellow-50');
  });

  it('keeps readiness alongside the live reason in the attention list', () => {
    const node = makeNodeResource({
      id: 'merged-node',
      type: 'agent',
      agent: { agentId: 'host-02' },
    } as Partial<Resource>);
    const disk: Alert = {
      id: 'disk',
      resourceId: 'agent:host-02/disk:root',
      resourceName: 'worker-01 (/)',
      node: 'worker-01',
      instance: '',
      type: 'disk',
      level: 'warning',
      message: 'Disk usage reached 93%',
      value: 93,
      threshold: 92,
      startTime: new Date().toISOString(),
      acknowledged: false,
      metadata: { mountpoint: '/' },
      metricStatus: {
        phase: 'latched',
        value: 90,
        unit: '%',
        trigger: 92,
        recovery: 87,
        observedAt: new Date().toISOString(),
      },
    };
    setActiveAlerts({
      disk,
      cpu: {
        ...disk,
        id: 'cpu',
        resourceId: 'agent:host-02',
        type: 'cpu',
        level: 'critical',
        metricStatus: undefined,
        message: 'CPU limit exceeded',
      },
    });
    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[node]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
        showAttentionReason
      />
    ));
    const row = container.querySelector('[data-kubernetes-node-row]')!;
    expect(row).toHaveTextContent('CPU limit exceeded · +1 more');
    expect(row.querySelector('[data-kubernetes-node-status-phone]')).toHaveTextContent('Ready');
    expect(row.querySelector('[data-kubernetes-node-status-phone]')).not.toHaveClass('sr-only');
    setActiveAlerts('cpu', 'acknowledged', true);
    expect(row).toHaveTextContent('Root disk warning · 90% used');
    expect(row).not.toHaveTextContent('93%');
    setActiveAlerts('disk', 'metricStatus', 'observedAt', '2020-01-01T00:00:00Z');
    expect(row).toHaveTextContent('Root disk warning · No recent reading');
    setActiveAlerts('disk', 'acknowledged', true);
    expect(row).not.toHaveTextContent('Root disk');
  });

  it('shows Stale data in desktop Status, phone inline cue, and drawer notice for stale merged nodes', () => {
    const staleMergedNode = makeNodeResource({
      id: 'node-stale-merged',
      name: 'worker-stale',
      type: 'agent',
      status: 'online',
      sources: ['agent', 'kubernetes'],
      sourceStatus: {
        agent: { status: 'online', lastSeen: '2026-11-26T12:00:00Z' },
        kubernetes: { status: 'stale', lastSeen: '2026-11-26T10:00:00Z' },
      },
      kubernetes: {
        ...makeNodeResource().kubernetes,
        nodeName: 'worker-stale',
        ready: true,
      },
    });

    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[staleMergedNode]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={true}
      />
    ));

    const labels = screen.getAllByText(/^Stale data/);
    expect(labels).toHaveLength(2);
    expect(labels.some((label) => label.closest('.platform-table-phone-hidden'))).toBe(true);
    const phoneStatus = container.querySelector('[data-kubernetes-node-status-phone="warning"]');
    expect(phoneStatus).toHaveTextContent(/^Stale data · /);
    expect(phoneStatus).toHaveClass('platform-table-phone-only-inline', 'text-amber-700');
    expect(phoneStatus).not.toHaveClass('sr-only');

    fireEvent.click(
      container.querySelector('[data-kubernetes-node-row="node-stale-merged"]') as HTMLElement,
    );
    expect(screen.getByTestId('kubernetes-stale-readings-notice')).toHaveTextContent('Stale data.');
  });

  it('ticks stale node status badges and open drawer notices live from sourceStatus.kubernetes.lastSeen', () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const staleNode = makeNodeResource({
        id: 'node-live-tick',
        name: 'worker-live-tick',
        status: 'online',
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          kubernetes: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
        kubernetes: { ...makeNodeResource().kubernetes, nodeName: 'worker-live-tick', ready: true },
      });

      const { container } = render(() => (
        <KubernetesNodesTable
          resources={[staleNode]}
          emptyIcon={<span />}
          emptyTitle="No nodes"
          emptyDescription="No nodes"
          showToolbar={false}
        />
      ));

      const row = container.querySelector('[data-kubernetes-node-row="node-live-tick"]')!;
      expect(row).toHaveTextContent('Stale data · 25m');
      fireEvent.click(row as HTMLElement);
      const notice = screen.getByTestId('kubernetes-stale-readings-notice');
      expect(notice).toHaveTextContent('No Kubernetes report for 25m');

      vi.advanceTimersByTime(60_000);
      expect(row).toHaveTextContent('Stale data · 26m');
      expect(notice).toHaveTextContent('No Kubernetes report for 26m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows inline Stale data on NotReady stale nodes, live-aged Collection error status without duplicate cue on errored nodes, and Overview attention reasons', () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date('2026-12-01T18:18:00Z'));
      const staleNotReady = makeNodeResource({
        id: 'node-notready-stale',
        name: 'worker-notready-stale',
        status: 'degraded',
        sourceStatus: {
          kubernetes: {
            status: 'stale',
            lastSeen: '2026-12-01T18:00:00Z',
            error: 'watch stream reset by peer',
          },
        },
        kubernetes: {
          ...makeNodeResource().kubernetes,
          nodeName: 'worker-notready-stale',
          ready: false,
        },
      });
      const erroredNotReady = makeNodeResource({
        id: 'node-notready-err',
        name: 'worker-notready-err',
        status: 'degraded',
        sourceStatus: {
          kubernetes: {
            status: 'error',
            lastSeen: '2026-12-01T18:00:00Z',
            error: 'dial tcp 10.0.0.10:6443: i/o timeout',
          },
        },
        kubernetes: {
          ...makeNodeResource().kubernetes,
          nodeName: 'worker-notready-err',
          ready: false,
        },
      });
      const erroredReady = makeNodeResource({
        id: 'node-collection-err',
        name: 'worker-err-01',
        status: 'online',
        sourceStatus: {
          kubernetes: {
            status: 'error',
            lastSeen: '2026-12-01T18:00:00Z',
            error: 'dial tcp 10.0.0.10:6443: i/o timeout',
          },
        },
        kubernetes: { ...makeNodeResource().kubernetes, nodeName: 'worker-err-01', ready: true },
      });

      const { container, unmount } = render(() => (
        <KubernetesNodesTable
          resources={[staleNotReady, erroredNotReady, erroredReady]}
          emptyIcon={<span />}
          emptyTitle="No nodes"
          emptyDescription="No nodes"
          showToolbar={false}
        />
      ));

      const notReadyRow = container.querySelector(
        '[data-kubernetes-node-row="node-notready-stale"]',
      );
      expect(notReadyRow?.querySelector('[data-kubernetes-stale="node"]')).toHaveTextContent(
        'Stale data · 18m',
      );
      const errNotReadyRow = container.querySelector(
        '[data-kubernetes-node-row="node-notready-err"]',
      );
      expect(errNotReadyRow?.querySelector('[data-kubernetes-stale="node"]')).toHaveTextContent(
        'Collection error · 18m',
      );

      // Healthy node with a collection error surfaces Collection error · 18m directly as its
      // status badge and phone status line without a misleading Degraded badge or duplicate cue.
      const errRow = container.querySelector('[data-kubernetes-node-row="node-collection-err"]');
      expect(errRow?.querySelector('[data-kubernetes-stale="node"]')).toBeNull();
      expect(
        errRow?.querySelector('[data-kubernetes-node-status-phone="warning"]'),
      ).toHaveTextContent('Collection error · 18m');
      expect(errRow).toHaveTextContent('Collection error · 18m');
      expect(errRow).not.toHaveTextContent('Degraded');

      fireEvent.click(errRow as HTMLElement);
      const drawerNotice = screen.getByTestId('kubernetes-stale-readings-notice');
      expect(drawerNotice).toHaveTextContent('Collection error.');
      expect(drawerNotice).toHaveTextContent('dial tcp 10.0.0.10:6443: i/o timeout');
      expect(drawerNotice).toHaveTextContent('Last Kubernetes report: 18m ago.');

      vi.advanceTimersByTime(60_000);
      expect(
        errRow?.querySelector('[data-kubernetes-node-status-phone="warning"]'),
      ).toHaveTextContent('Collection error · 19m');
      expect(drawerNotice).toHaveTextContent('Last Kubernetes report: 19m ago.');
      unmount();

      const overviewRender = render(() => (
        <KubernetesNodesTable
          resources={[erroredReady]}
          showAttentionReason
          emptyIcon={<span />}
          emptyTitle="No nodes"
          emptyDescription="No nodes"
          showToolbar={false}
        />
      ));
      const overviewRow = overviewRender.container.querySelector(
        '[data-kubernetes-node-row="node-collection-err"]',
      );
      expect(overviewRow?.querySelector('[data-kubernetes-stale="node"]')).toBeNull();
      const overviewStatus = overviewRow?.querySelector(
        '[data-kubernetes-node-status-phone="warning"]',
      );
      expect(overviewStatus).toHaveTextContent('Collection error · 19m');
      expect(overviewStatus).toHaveAttribute(
        'title',
        expect.stringContaining('dial tcp 10.0.0.10:6443: i/o timeout'),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained CPU, Memory, and Uptime on stale pure k8s nodes while keeping live Pulse Agent metrics undimmed on hybrid nodes', () => {
    const pureStaleNode = makeNodeResource({
      id: 'node-pure-stale',
      name: 'worker-pure-stale',
      type: 'k8s-node',
      sourceStatus: {
        kubernetes: { status: 'stale', lastSeen: '2026-12-22T06:00:00Z' },
      },
      kubernetes: { ...makeNodeResource().kubernetes, nodeName: 'worker-pure-stale', ready: true },
    });
    const hybridLiveAgentNode = makeNodeResource({
      id: 'node-hybrid-live-agent',
      name: 'worker-hybrid-live-agent',
      type: 'agent',
      sources: ['agent', 'kubernetes'],
      sourceStatus: {
        agent: { status: 'connected', lastSeen: '2026-12-22T06:29:00Z' },
        kubernetes: { status: 'stale', lastSeen: '2026-12-22T06:00:00Z' },
      },
      kubernetes: {
        ...makeNodeResource().kubernetes,
        nodeName: 'worker-hybrid-live-agent',
        ready: true,
      },
    });

    const { container } = render(() => (
      <KubernetesNodesTable
        resources={[pureStaleNode, hybridLiveAgentNode]}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No nodes"
        showToolbar={false}
      />
    ));

    const pureCells = Array.from(
      container.querySelectorAll('[data-kubernetes-node-row="node-pure-stale"] td'),
    );
    const hybridCells = Array.from(
      container.querySelectorAll('[data-kubernetes-node-row="node-hybrid-live-agent"] td'),
    );

    // Columns: Node(0), Status(1), Cluster(2), Roles(3), Kubelet(4), Runtime(5), CPU(6), Memory(7), Uptime(8), Capacity(9)
    for (const idx of [6, 7, 8]) {
      expect(pureCells[idx]).toHaveClass('last-known-reading');
      expect(hybridCells[idx]).not.toHaveClass('last-known-reading');
    }
    expect(pureCells[0]).not.toHaveClass('last-known-reading');
  });
});
