import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, renderHook, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type Accessor } from 'solid-js';

import { ChartsAPI, type AllMetricsHistoryResponse } from '@/api/charts';
import { createDockerHistoryLens } from '@/features/docker/dockerRowHistoryLens';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { Node } from '@/types/api';
import type { WorkloadGuest } from '@/types/workloads';

import { useWorkloadsControlsState } from '../useWorkloadsControlsState';
import { useWorkloadTableMetricHistory } from '../useWorkloadTableMetricHistory';
import {
  WORKLOAD_TABLE_HISTORY_INFRA_METRICS,
  WORKLOAD_TABLE_HISTORY_MAX_POINTS,
  WORKLOAD_TABLE_HISTORY_POLL_MS,
  type WorkloadTableMetricHistoryRange,
} from '../workloadMetricHistoryModel';

const guest = {
  id: 'cluster-a:pve1:101',
  name: 'api-101',
  type: 'qemu',
  workloadType: 'vm',
  metricsTarget: {
    resourceType: 'vm',
    resourceId: 'metrics-vm-101',
  },
} as WorkloadGuest;

const historyResponse = (
  range: WorkloadTableMetricHistoryRange,
  value: number,
): AllMetricsHistoryResponse => ({
  resourceType: 'vm',
  resourceId: 'metrics-vm-101',
  range,
  start: 1,
  end: 2,
  metrics: {
    cpu: [{ timestamp: 2, value, min: value, max: value }],
  },
  source: 'store',
});

function HistoryProbe(props: {
  activeGuest: Accessor<WorkloadGuest | null>;
  prefetchGuests?: Accessor<readonly WorkloadGuest[]>;
  range: Accessor<WorkloadTableMetricHistoryRange>;
}) {
  const reader = useWorkloadTableMetricHistory({
    activeGuest: props.activeGuest,
    enabled: () => false,
    onDemand: () => true,
    prefetchGuests: props.prefetchGuests,
    range: props.range,
    selectedNode: () => null,
    series: 'guests',
  });

  const activeHistoryValue = () => {
    const active = props.activeGuest();
    return active ? (reader.getGuestMetricSeries(active, 'cpu')[0]?.points[0]?.value ?? '') : '';
  };

  return <div data-testid="active-history-value">{activeHistoryValue()}</div>;
}

const node = { id: 'cluster-a-pve1', name: 'pve1', instance: 'cluster-a' } as Node;
const point = (value: number) => [{ timestamp: 2, value, min: value, max: value }];

function SeriesProbe(props: { series: 'guests' | 'nodes' }) {
  const reader = useWorkloadTableMetricHistory({
    enabled: () => true,
    range: () => '1h',
    series: props.series,
  });
  const latest = (series: ReturnType<typeof reader.getGuestMetricSeries>) =>
    series[0]?.points.at(-1)?.value ?? 'none';

  return (
    <div data-testid="series-values">
      {`guest=${latest(reader.getGuestMetricSeries(guest, 'cpu'))} node=${latest(
        reader.getNodeMetricSeries(node, 'cpu'),
      )}`}
    </div>
  );
}

afterEach(() => {
  cleanup();
  resetCreateNonSuspendingQueryCacheForTest();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('useWorkloadTableMetricHistory', () => {
  it.each([
    ['guests', 'guest=11 node=none', 'workloads'],
    ['nodes', 'guest=none node=22', 'infrastructure'],
  ] as const)(
    'polls only the summary its %s rows read',
    async (series, expectedValues, polledRoute) => {
      vi.useFakeTimers();
      const workloadSpy = vi.spyOn(ChartsAPI, 'getWorkloadCharts').mockResolvedValue({
        data: { [guest.id]: { cpu: point(11) } },
        dockerData: {},
        guestTypes: {},
        timestamp: 2,
        stats: { oldestDataTimestamp: 1 },
      });
      const infrastructureSpy = vi
        .spyOn(ChartsAPI, 'getInfrastructureSummaryCharts')
        .mockResolvedValue({
          nodeData: { [node.id]: { cpu: point(22) } },
          timestamp: 2,
          stats: { oldestDataTimestamp: 1 },
        });
      const [polledSpy, idleSpy] =
        polledRoute === 'workloads'
          ? [workloadSpy, infrastructureSpy]
          : [infrastructureSpy, workloadSpy];

      render(() => <SeriesProbe series={series} />);
      await vi.advanceTimersByTimeAsync(0);

      expect(screen.getByTestId('series-values')).toHaveTextContent(expectedValues);
      expect(polledSpy).toHaveBeenCalledTimes(1);
      expect(idleSpy).not.toHaveBeenCalled();

      await vi.advanceTimersByTimeAsync(WORKLOAD_TABLE_HISTORY_POLL_MS * 2);
      expect(polledSpy).toHaveBeenCalledTimes(3);
      expect(idleSpy).not.toHaveBeenCalled();
    },
  );

  it('reads both estate summaries straight from the charts API without persisting them', async () => {
    const workloadSpy = vi.spyOn(ChartsAPI, 'getWorkloadCharts').mockResolvedValue({
      data: { [guest.id]: { cpu: point(11) } },
      dockerData: {},
      guestTypes: {},
      timestamp: 2,
      stats: { oldestDataTimestamp: 1 },
    });
    const infrastructureSpy = vi
      .spyOn(ChartsAPI, 'getInfrastructureSummaryCharts')
      .mockResolvedValue({
        nodeData: {},
        agentData: { [node.id]: { cpu: point(33) } },
        timestamp: 2,
        stats: { oldestDataTimestamp: 1 },
      });
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem');

    render(() => (
      <>
        <SeriesProbe series="guests" />
        <SeriesProbe series="nodes" />
      </>
    ));

    await waitFor(() => {
      expect(screen.getAllByTestId('series-values').map((el) => el.textContent)).toEqual([
        'guest=11 node=none',
        'guest=none node=33',
      ]);
    });
    expect(workloadSpy).toHaveBeenCalledWith('1h', expect.any(AbortSignal), {
      maxPoints: WORKLOAD_TABLE_HISTORY_MAX_POINTS,
      nodeId: undefined,
    });
    expect(infrastructureSpy).toHaveBeenCalledWith('1h', expect.any(AbortSignal), {
      metrics: WORKLOAD_TABLE_HISTORY_INFRA_METRICS,
    });
    // The query layer retains each read across remounts; nothing reads a
    // persisted copy, so the summaries must not be written to storage.
    expect(setItemSpy).not.toHaveBeenCalled();
  });

  it.each([
    { hasNodeSeries: true, expectedDisk: '0.49,0.88' },
    { hasNodeSeries: false, expectedDisk: 'none' },
  ])(
    'keeps a PVE target in nodeData (node series present: $hasNodeSeries)',
    async ({ hasNodeSeries, expectedDisk }) => {
      const nativeId = 'north-pve-42';
      const pve = {
        ...node,
        name: 'Renamed member',
        metricsTarget: { resourceType: 'node', resourceId: nativeId },
      } satisfies Node;
      const linked = {
        ...node,
        id: 'linked-canonical-row',
        linkedAgentId: 'linked-agent',
        metricsTarget: { resourceType: 'agent', resourceId: 'linked-agent' },
      } satisfies Node;
      const disk = (...values: number[]) => ({
        disk: values.map((value, index) => ({ timestamp: index + 1, value })),
      });
      const infrastructureSpy = vi
        .spyOn(ChartsAPI, 'getInfrastructureSummaryCharts')
        .mockResolvedValue({
          nodeData: {
            'north:pve:42': disk(25, 26), // A different ID, not an alias for the typed target.
            ...(hasNodeSeries ? { [nativeId]: disk(0.49, 0.88) } : {}),
          },
          agentData: { [nativeId]: disk(82, 88, 94), 'linked-agent': disk(12, 24) },
          dockerHostData: { [nativeId]: disk(60, 70) },
          timestamp: 3,
          stats: { oldestDataTimestamp: 1 },
        });

      function NodeHistoryProbe() {
        const reader = useWorkloadTableMetricHistory({
          enabled: () => true,
          range: () => '1h',
          series: 'nodes',
        });
        const diskValues = (row: Node) =>
          reader
            .getNodeMetricSeries(row, 'disk')[0]
            ?.points.map(({ value }) => value)
            .join(',') || 'none';
        return (
          <>
            <div data-testid="pve-disk">{diskValues(pve)}</div>
            <div data-testid="linked-disk">{diskValues(linked)}</div>
          </>
        );
      }

      render(() => <NodeHistoryProbe />);
      // The independent linked series shows that the summary is loaded, even
      // when the typed node should still draw nothing.
      await waitFor(() => expect(screen.getByTestId('linked-disk').textContent).toBe('12,24'));
      expect(screen.getByTestId('pve-disk').textContent).toBe(expectedDisk);
      expect(infrastructureSpy).toHaveBeenCalledTimes(1);
    },
  );

  // A sparkline under a new History range must never keep drawing the old
  // range's data while the new range loads, for either estate summary.
  it.each([
    ['guests', 'getWorkloadCharts', 'guest=11 node=none', 'guest=12 node=none'],
    ['nodes', 'getInfrastructureSummaryCharts', 'guest=none node=22', 'guest=none node=23'],
  ] as const)(
    'clears the old range from the %s summary while the new range is pending',
    async (series, route, oneHourValues, twelveHourValues) => {
      const [range, setRange] = createSignal<WorkloadTableMetricHistoryRange>('1h');
      let release12h!: () => void;
      const pending12h = new Promise<void>((resolve) => {
        release12h = resolve;
      });
      const bump = (requested: string | undefined) => (requested === '12h' ? 1 : 0);
      const workloadSpy = vi
        .spyOn(ChartsAPI, 'getWorkloadCharts')
        .mockImplementation(async (requested) => {
          if (requested === '12h') await pending12h;
          return {
            data: { [guest.id]: { cpu: point(11 + bump(requested)) } },
            dockerData: {},
            guestTypes: {},
            timestamp: 2,
            stats: { oldestDataTimestamp: 1 },
          };
        });
      const infrastructureSpy = vi
        .spyOn(ChartsAPI, 'getInfrastructureSummaryCharts')
        .mockImplementation(async (requested) => {
          if (requested === '12h') await pending12h;
          return {
            nodeData: { [node.id]: { cpu: point(22 + bump(requested)) } },
            timestamp: 2,
            stats: { oldestDataTimestamp: 1 },
          };
        });
      const spy = route === 'getWorkloadCharts' ? workloadSpy : infrastructureSpy;

      function RangedSeriesProbe() {
        const reader = useWorkloadTableMetricHistory({
          enabled: () => true,
          range,
          series,
        });
        const latest = (values: ReturnType<typeof reader.getGuestMetricSeries>) =>
          values[0]?.points.at(-1)?.value ?? 'none';
        return (
          <div data-testid="series-values">
            {`guest=${latest(reader.getGuestMetricSeries(guest, 'cpu'))} node=${latest(
              reader.getNodeMetricSeries(node, 'cpu'),
            )}`}
          </div>
        );
      }

      render(() => <RangedSeriesProbe />);
      await waitFor(() => {
        expect(screen.getByTestId('series-values')).toHaveTextContent(oneHourValues);
      });

      setRange('12h');
      await waitFor(() => {
        expect(spy).toHaveBeenCalledWith('12h', expect.any(AbortSignal), expect.anything());
      });
      expect(screen.getByTestId('series-values')).toHaveTextContent('guest=none node=none');

      release12h();
      await waitFor(() => {
        expect(screen.getByTestId('series-values')).toHaveTextContent(twelveHourValues);
      });
    },
  );

  it('bounds slow-estate warming and prioritizes a distant active guest', async () => {
    const guests = Array.from({ length: 500 }, (_, index) => ({
      ...guest,
      id: `cluster-a:pve1:${index}`,
      name: `guest-${index}`,
      metricsTarget: {
        resourceType: 'vm',
        resourceId: `metrics-vm-${index}`,
      },
    })) as WorkloadGuest[];
    const [activeGuest, setActiveGuest] = createSignal<WorkloadGuest | null>(null);
    const [range] = createSignal<WorkloadTableMetricHistoryRange>('1h');
    const calls: string[] = [];
    const resolvers = new Map<string, () => void>();
    let inFlight = 0;
    let maxInFlight = 0;

    vi.spyOn(ChartsAPI, 'getMetricsHistory').mockImplementation((params) => {
      calls.push(params.resourceId);
      inFlight += 1;
      maxInFlight = Math.max(maxInFlight, inFlight);
      return new Promise<AllMetricsHistoryResponse>((resolve) => {
        resolvers.set(params.resourceId, () => {
          inFlight -= 1;
          resolve({
            ...historyResponse('1h', 10),
            resourceId: params.resourceId,
          });
        });
      });
    });

    render(() => (
      <HistoryProbe activeGuest={activeGuest} prefetchGuests={() => guests} range={range} />
    ));

    await waitFor(() => expect(calls).toHaveLength(4));
    expect(calls).toEqual(['metrics-vm-0', 'metrics-vm-1', 'metrics-vm-2', 'metrics-vm-3']);
    expect(maxInFlight).toBe(4);

    setActiveGuest(guests[400]);
    await Promise.resolve();
    expect(calls).toHaveLength(4);

    resolvers.get('metrics-vm-0')?.();
    await waitFor(() => expect(calls).toHaveLength(5));
    expect(calls[4]).toBe('metrics-vm-400');
    expect(maxInFlight).toBe(4);
  });

  it('warms visible guest history before the pointer reaches the row', async () => {
    const secondGuest = {
      ...guest,
      id: 'cluster-a:pve1:102',
      name: 'api-102',
      metricsTarget: {
        resourceType: 'vm',
        resourceId: 'metrics-vm-102',
      },
    } as WorkloadGuest;
    const [activeGuest, setActiveGuest] = createSignal<WorkloadGuest | null>(null);
    const [range] = createSignal<WorkloadTableMetricHistoryRange>('1h');
    const historySpy = vi.spyOn(ChartsAPI, 'getMetricsHistory').mockImplementation((params) =>
      Promise.resolve({
        ...historyResponse('1h', params.resourceId === 'metrics-vm-102' ? 20 : 10),
        resourceId: params.resourceId,
      }),
    );

    render(() => (
      <HistoryProbe
        activeGuest={activeGuest}
        prefetchGuests={() => [guest, secondGuest]}
        range={range}
      />
    ));

    await waitFor(() => {
      expect(historySpy).toHaveBeenCalledTimes(2);
    });
    setActiveGuest(secondGuest);

    await waitFor(() => {
      expect(screen.getByTestId('active-history-value')).toHaveTextContent('20');
    });
    expect(historySpy).toHaveBeenCalledTimes(2);
  });

  it('loads only the active row and clears the old range while its replacement is pending', async () => {
    const [activeGuest, setActiveGuest] = createSignal<WorkloadGuest | null>(null);
    const [range, setRange] = createSignal<WorkloadTableMetricHistoryRange>('1h');
    let resolve12h!: (value: AllMetricsHistoryResponse) => void;
    const pending12h = new Promise<AllMetricsHistoryResponse>((resolve) => {
      resolve12h = resolve;
    });
    const historySpy = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockImplementation((params) =>
        params.range === '12h' ? pending12h : Promise.resolve(historyResponse('1h', 10)),
      );

    render(() => <HistoryProbe activeGuest={activeGuest} range={range} />);

    expect(historySpy).not.toHaveBeenCalled();
    setActiveGuest(guest);

    await waitFor(() => {
      expect(historySpy).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceType: 'vm',
          resourceId: 'metrics-vm-101',
          range: '1h',
          maxPoints: 36,
          signal: expect.any(AbortSignal),
        }),
      );
      expect(screen.getByTestId('active-history-value')).toHaveTextContent('10');
    });

    setActiveGuest({ ...guest });
    await Promise.resolve();
    expect(historySpy).toHaveBeenCalledTimes(1);

    setRange('12h');
    await waitFor(() => {
      expect(historySpy).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceType: 'vm',
          resourceId: 'metrics-vm-101',
          range: '12h',
          maxPoints: 36,
          signal: expect.any(AbortSignal),
        }),
      );
    });
    expect(screen.getByTestId('active-history-value').textContent).toBe('');

    resolve12h(historyResponse('12h', 20));
    await waitFor(() => {
      expect(screen.getByTestId('active-history-value')).toHaveTextContent('20');
    });
  });
  it('resolves scoped selections to native chart IDs and drops ambiguous native filters', async () => {
    const scopedNode = { ...node, id: 'native-b', instance: 'lab', name: 'east-pve1' };
    const [inventory, setInventory] = createSignal<Node[]>([scopedNode]);
    const workloadSpy = vi.spyOn(ChartsAPI, 'getWorkloadCharts').mockResolvedValue({
      data: {},
      dockerData: {},
      guestTypes: {},
      timestamp: 2,
      stats: { oldestDataTimestamp: 1 },
    });
    render(() => {
      useWorkloadTableMetricHistory({
        enabled: () => true,
        range: () => '1h',
        series: 'guests',
        selectedNode: () => 'node|lab|east-pve1',
        nodes: inventory,
      });
      return <div />;
    });
    await waitFor(() =>
      expect(workloadSpy).toHaveBeenCalledWith('1h', expect.any(AbortSignal), {
        maxPoints: WORKLOAD_TABLE_HISTORY_MAX_POINTS,
        nodeId: 'native-b',
      }),
    );
    setInventory([scopedNode, { ...scopedNode, instance: 'lab-east', name: 'pve1' }]);
    await waitFor(() =>
      expect(workloadSpy).toHaveBeenLastCalledWith('1h', expect.any(AbortSignal), {
        maxPoints: WORKLOAD_TABLE_HISTORY_MAX_POINTS,
        nodeId: undefined,
      }),
    );
    expect(workloadSpy).toHaveBeenCalledTimes(2);
  });

  it('keeps the hover and range choices made on the workloads tables for Docker rows', () => {
    localStorage.clear();
    const workloads = renderHook(
      () =>
        useWorkloadsControlsState({
          viewMode: () => 'all',
          showFilters: () => false,
          setShowFilters: () => undefined,
        }),
      {
        wrapper: (props) => (
          <Router>
            <Route path="*" component={() => <>{props.children}</>} />
          </Router>
        ),
      },
    );
    workloads.result.setWorkloadMetricHoverMode('details');
    workloads.result.setWorkloadMetricHistoryRange('24h');
    workloads.cleanup();

    const docker = renderHook(createDockerHistoryLens);
    expect(docker.result.hoverMode()).toBe('details');
    expect(docker.result.range()).toBe('24h');
    localStorage.clear();
  });
});
