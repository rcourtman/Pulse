import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { beforeAll, afterEach, describe, expect, it, vi } from 'vitest';
import { LazyResourceDetailDrawer } from '@/components/Infrastructure/LazyResourceDetailDrawer';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';

beforeAll(async () => {
  await Promise.all([LazyResourceDetailDrawer.preload(), LazyGuestDrawerHistory.preload()]);
}, 30_000);

import { createSignal, onCleanup } from 'solid-js';
import type { AvailabilityHistoryTarget } from '@/api/availabilityHistory';
import type { Resource } from '@/types/resource';
import { AvailabilityFleetView } from '../AvailabilityFleetView';
import { groupAvailabilityChecks } from '../availabilityViewPresentation';
import { getStandaloneResourceStatusIndicator } from '../standalonePageModel';

const drawerMounts = vi.hoisted(() => ({ count: 0 }));

vi.mock('@/components/Infrastructure/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: (props: {
    resource: Resource;
    onClose?: () => void;
    presentation?: string;
    statusIndicator?: { variant: string; label: string };
  }) => {
    drawerMounts.count += 1;
    onCleanup(() => {
      drawerMounts.count -= 1;
    });
    return (
      <div
        data-testid="resource-detail-drawer"
        data-resource-id={props.resource.id}
        data-resource-status={props.resource.status}
        data-presentation={props.presentation}
        data-status-variant={props.statusIndicator?.variant}
      >
        <button type="button" onClick={props.onClose}>
          Close
        </button>
      </div>
    );
  },
}));

const resource = (index: number): Resource =>
  ({
    id: `availability:target-${index}`,
    name: `Service ${index}`,
    displayName: `Service ${index}`,
    type: 'network-endpoint',
    platformId: `target-${index}`,
    platformType: 'availability',
    sourceType: 'api',
    sources: ['availability'],
    status: index % 5 === 0 ? 'offline' : 'online',
    lastSeen: Date.parse('2026-08-30T11:59:00Z'),
    availability: {
      targetId: `target-${index}`,
      protocol: index % 2 === 0 ? 'https' : 'tcp',
      address: `service-${index}.lab.local`,
      enabled: true,
      available: index % 5 !== 0,
      outcome: index % 5 === 0 ? 'unreachable' : 'reachable',
      latencyMillis: index % 5 === 0 ? undefined : 10 + index,
      lastChecked: '2026-08-30T11:59:00Z',
      pollIntervalSeconds: 60,
    },
  }) as Resource;

const history = (index: number): AvailabilityHistoryTarget => ({
  targetId: `target-${index}`,
  summary: {
    reachableSeconds: 3600,
    unreachableSeconds: index % 5 === 0 ? 600 : 0,
    indeterminateSeconds: 300,
    unknownSeconds: 82_500,
    coveragePercent: 4.51,
    availabilityPercent: index % 5 === 0 ? 85.71 : 100,
    reachableLatencyMillis: { average: 15 + index, min: 8, max: 42 },
  },
  buckets: [
    {
      start: '2026-08-30T08:00:00Z',
      end: '2026-08-30T09:00:00Z',
      reachableSeconds: 3600,
      unreachableSeconds: 0,
      indeterminateSeconds: 0,
      unknownSeconds: 0,
      latencyMillis: { average: 12, min: 8, max: 16 },
    },
    {
      start: '2026-08-30T09:00:00Z',
      end: '2026-08-30T10:00:00Z',
      reachableSeconds: 0,
      unreachableSeconds: 0,
      indeterminateSeconds: 3600,
      unknownSeconds: 0,
    },
    {
      start: '2026-08-30T10:00:00Z',
      end: '2026-08-30T11:00:00Z',
      reachableSeconds: 0,
      unreachableSeconds: index % 5 === 0 ? 3600 : 0,
      indeterminateSeconds: 0,
      unknownSeconds: index % 5 === 0 ? 0 : 3600,
    },
    {
      start: '2026-08-30T11:00:00Z',
      end: '2026-08-30T12:00:00Z',
      reachableSeconds: 3600,
      unreachableSeconds: 0,
      indeterminateSeconds: 0,
      unknownSeconds: 0,
      latencyMillis: { average: 18, min: 14, max: 22 },
    },
  ],
  revisionBoundaries: [{ revision: 2, at: '2026-08-30T10:30:00Z' }],
});

afterEach(cleanup);

describe('AvailabilityFleetView', () => {
  it('keeps open details bound to the selected ID in the current fleet, not the clicked snapshot', () => {
    const original = resource(1);
    const [resources, setResources] = createSignal([original]);
    render(() => (
      <AvailabilityFleetView
        resources={resources()}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Open details for Service 1' }));
    setResources([{ ...original, status: 'offline' }]);
    expect(screen.getByTestId('resource-detail-drawer')).toHaveAttribute(
      'data-resource-status',
      'offline',
    );
    setResources([]);
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
    setResources([original]);
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
  });

  it('renders fifty keyboard-accessible attention tiles with non-color history labels', () => {
    const resources = Array.from({ length: 50 }, (_, index) => resource(index));
    const historyByTarget = new Map(
      resources.map((_item, index) => [`target-${index}`, history(index)]),
    );

    const view = render(() => (
      <AvailabilityFleetView
        resources={resources}
        historyByTarget={historyByTarget}
        historyLoading={false}
      />
    ));

    expect(view.container.querySelectorAll('[data-availability-fleet-tile]')).toHaveLength(50);
    expect(screen.getByText('Reachable')).toBeInTheDocument();
    expect(screen.getByText('Unreachable')).toBeInTheDocument();
    expect(screen.getByText('Indeterminate')).toBeInTheDocument();
    expect(screen.getByText('Unknown')).toBeInTheDocument();
    expect(
      view.container.querySelector('[data-testid="availability-state-strip"]'),
    ).toHaveAttribute('aria-label', expect.stringContaining('indeterminate'));
    expect(
      view.container.querySelectorAll('[data-testid="availability-latency-line"]').length,
    ).toBeGreaterThan(0);
    expect(screen.getAllByText(/Insufficient coverage/)).toHaveLength(50);

    const tile = screen.getByRole('button', { name: 'Open details for Service 0' });
    expect(tile).toHaveAttribute('type', 'button');
    fireEvent.click(tile);
    expect(screen.getByTestId('resource-detail-drawer')).toHaveAttribute(
      'data-resource-id',
      'availability:target-0',
    );
  });

  it('counts edits to a check, not its creation', () => {
    const boundary = (revision: number) => ({ revision, at: '2026-08-30T10:30:00Z' });
    render(() => (
      <AvailabilityFleetView
        resources={[resource(1), resource(2)]}
        historyByTarget={
          new Map([
            ['target-1', { ...history(1), revisionBoundaries: [boundary(1)] }],
            ['target-2', { ...history(2), revisionBoundaries: [boundary(1), boundary(2)] }],
          ])
        }
        historyLoading={false}
      />
    ));
    expect(
      screen.getByRole('button', { name: 'Open details for Service 1' }),
    ).not.toHaveTextContent(/revision/);
    expect(screen.getByRole('button', { name: 'Open details for Service 2' })).toHaveTextContent(
      '1 revision',
    );
  });

  it('makes each tile a disclosure for the shared drawer, closed by a second click', () => {
    render(() => (
      <AvailabilityFleetView
        resources={[resource(1), resource(5)]}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));

    const first = screen.getByRole('button', { name: 'Open details for Service 1' });
    const second = screen.getByRole('button', { name: 'Open details for Service 5' });
    expect(first).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('availability-fleet-detail')).not.toBeInTheDocument();

    fireEvent.click(first);
    // The drawer opens right after its tile as a full-width grid item, so it
    // lands beneath that tile's row rather than below the whole fleet.
    const detail = screen.getByTestId('availability-fleet-detail');
    expect(first).toHaveAttribute('aria-controls', detail.id);
    expect(first.nextElementSibling).toBe(detail);
    expect(detail).toHaveClass('col-span-full');
    expect(screen.getByTestId('availability-fleet-grid')).toHaveClass('grid-flow-row-dense');
    expect(first).toHaveAttribute('aria-expanded', 'true');
    expect(first).toHaveClass('border-blue-500');
    // The same drawer the checks table opens, headed by the tile's own dot.
    const drawer = screen.getByTestId('resource-detail-drawer');
    expect(drawer).toHaveAttribute('data-presentation', 'table-row');
    expect(drawer).toHaveAttribute(
      'data-status-variant',
      getStandaloneResourceStatusIndicator(resource(1), Date.now()).variant,
    );

    fireEvent.click(second);
    expect(first).toHaveAttribute('aria-expanded', 'false');
    expect(second).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('resource-detail-drawer')).toHaveAttribute(
      'data-status-variant',
      getStandaloneResourceStatusIndicator(resource(5), Date.now()).variant,
    );

    fireEvent.click(second);
    expect(second).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
  });

  it('returns focus to the tile when the drawer is closed from its header', async () => {
    render(() => (
      <AvailabilityFleetView
        resources={[resource(1), resource(2)]}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));

    const tile = screen.getByRole('button', { name: 'Open details for Service 2' });
    fireEvent.click(tile);
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    await Promise.resolve();
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
    expect(tile).toHaveAttribute('aria-expanded', 'false');
    expect(tile).toHaveFocus();
  });

  it('moves keyboard focus from withdrawn details or tiles to the nearest surviving tile', async () => {
    const original = [resource(1), resource(2), resource(3), resource(4)];
    const [resources, setResources] = createSignal(original);
    render(() => (
      <AvailabilityFleetView
        resources={resources()}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));

    const tile = (index: number) =>
      screen.getByRole('button', { name: `Open details for Service ${index}` });
    fireEvent.click(tile(2));
    screen.getByRole('button', { name: 'Close' }).focus();
    // Service 3 also left. Service 1 was closer than Service 4 in the old order.
    setResources([original[0], original[3]]);
    await Promise.resolve();
    expect(tile(1)).toHaveFocus();
    expect(screen.queryByTestId('availability-fleet-detail')).not.toBeInTheDocument();

    setResources(original);
    expect(tile(2)).toHaveAttribute('aria-expanded', 'false');
    expect(tile(1)).toHaveFocus();
    setResources(original.slice(1));
    await Promise.resolve();
    expect(tile(2)).toHaveFocus();
    expect(tile(2)).toHaveAttribute('aria-expanded', 'false');
  });

  it('keeps grouped tiles mounted through live updates and moves focus on when a group empties', async () => {
    const inGroup = (index: number, group: string): Resource => {
      const check = resource(index);
      return { ...check, availability: { ...check.availability!, group } };
    };
    const [resources, setResources] = createSignal([inGroup(1, 'Media'), inGroup(2, 'Network')]);
    render(() => (
      <AvailabilityFleetView
        resources={resources()}
        groups={groupAvailabilityChecks(resources(), Date.parse('2026-08-30T12:00:00Z'))}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));
    expect(screen.getAllByRole('heading').map((heading) => heading.textContent)).toEqual([
      expect.stringMatching(/^Media1 check/),
      expect.stringMatching(/^Network1 check/),
    ]);
    const tile = screen.getByRole('button', { name: 'Open details for Service 2' });
    tile.focus();

    setResources([inGroup(1, 'Media'), { ...inGroup(2, 'Network'), lastSeen: Date.now() }]);
    expect(screen.getByRole('button', { name: 'Open details for Service 2' })).toBe(tile);
    expect(tile).toHaveFocus();

    setResources([inGroup(1, 'Media')]);
    await Promise.resolve();
    expect(screen.getByRole('button', { name: 'Open details for Service 1' })).toHaveFocus();
  });

  it('does not recover focus when another control owns it or takes it before recovery', async () => {
    const original = [resource(1), resource(2)];
    const [resources, setResources] = createSignal(original);
    render(() => (
      <>
        <button type="button">Outside fleet</button>
        <AvailabilityFleetView
          resources={resources()}
          historyByTarget={new Map()}
          historyLoading={false}
        />
      </>
    ));
    const outside = screen.getByRole('button', { name: 'Outside fleet' });
    const firstTile = () => screen.getByRole('button', { name: 'Open details for Service 1' });
    fireEvent.click(firstTile());
    outside.focus();
    setResources(original.slice(1));
    await Promise.resolve();
    expect(outside).toHaveFocus();

    setResources(original);
    firstTile().focus();
    setResources(original.slice(1));
    outside.focus();
    outside.blur();
    await Promise.resolve();
    expect(document.body).toHaveFocus();
  });

  it('keeps an open drawer mounted when a live snapshot replaces the resources', () => {
    const [resources, setResources] = createSignal([resource(1), resource(2)]);
    render(() => (
      <AvailabilityFleetView
        resources={resources()}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Open details for Service 2' }));
    expect(drawerMounts.count).toBe(1);
    const drawer = screen.getByTestId('resource-detail-drawer');
    const close = screen.getByRole('button', { name: 'Close' });
    close.focus();

    // New objects for the same checks, as the websocket store delivers them.
    setResources([resource(1), { ...resource(2), status: 'offline' } as Resource]);

    expect(screen.getByTestId('resource-detail-drawer')).toBe(drawer);
    expect(drawerMounts.count).toBe(1);
    expect(drawer).toHaveAttribute('data-resource-status', 'offline');
    expect(close).toHaveFocus();
  });

  it('keeps current health visible when history is unavailable and announces Retry alert', () => {
    const onRetry = vi.fn();
    render(() => (
      <AvailabilityFleetView
        resources={[resource(1)]}
        historyByTarget={new Map()}
        historyLoading={false}
        historyError="request failed"
        onRetryHistory={onRetry}
      />
    ));

    const alert = screen.getByTestId('availability-fleet-history-error');
    expect(alert).toHaveAttribute('role', 'alert');
    expect(alert).toHaveTextContent('History unavailable. Current health is unchanged.');
    const retryBtn = screen.getByRole('button', { name: 'Retry' });
    expect(retryBtn).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(retryBtn.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    fireEvent.click(retryBtn);
    expect(onRetry).toHaveBeenCalledOnce();
    expect(screen.getByText('History unavailable')).toBeInTheDocument();
    expect(screen.getByText('Reachable')).toBeInTheDocument();
  });

  it('displays selected multi-day history window labels and emits range changes', () => {
    const onRangeChange = vi.fn();
    render(() => (
      <AvailabilityFleetView
        resources={[resource(1)]}
        historyByTarget={
          new Map([
            [
              'target-1',
              {
                targetId: 'target-1',
                summary: {
                  reachableSeconds: 5 * 86_400,
                  unreachableSeconds: 0,
                  indeterminateSeconds: 0,
                  unknownSeconds: 25 * 86_400,
                  coveragePercent: 16.7,
                  availabilityPercent: 100,
                },
                buckets: [
                  {
                    start: '2026-10-22T00:00:00Z',
                    end: '2026-11-21T00:00:00Z',
                    reachableSeconds: 5 * 86_400,
                    unreachableSeconds: 0,
                    indeterminateSeconds: 0,
                    unknownSeconds: 25 * 86_400,
                  },
                ],
              },
            ],
          ])
        }
        historyLoading={false}
        historyRange="30d"
        onHistoryRangeChange={onRangeChange}
      />
    ));

    expect(screen.getByText('30-day evidence · reachable latency only')).toBeInTheDocument();
    expect(screen.getByTestId('availability-state-strip')).toHaveAttribute(
      'aria-label',
      '30-day state history: 1 unknown',
    );
    expect(screen.getByText('Insufficient coverage · 5d observed')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '1y' }));
    expect(onRangeChange).toHaveBeenCalledWith('365d');
  });

  it('qualifies stale, freshness-unknown, and unresolved tiles visibly and preserves multi-location reporting and latency', () => {
    const now = Date.parse('2026-12-03T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);

    const { container } = render(() => (
      <AvailabilityFleetView
        resources={[
          {
            ...resource(1),
            id: 'availability:stale-multi',
            name: 'Edge API gateway',
            displayName: 'Edge API gateway',
            availability: {
              targetId: 'stale-multi',
              protocol: 'https',
              address: 'api.edge.lab.local',
              path: '/health',
              enabled: true,
              available: true,
              latencyMillis: 12,
              lastChecked: new Date(now - 15 * 60_000).toISOString(),
              pollIntervalSeconds: 60,
              reportingLocations: 1,
              expectedLocations: 2,
              locations: [
                { locationId: 'pulse', kind: 'pulse' },
                { locationId: 'agent:host-edge-01', kind: 'agent', probeAgentId: 'host-edge-01' },
              ],
            } as unknown as Resource['availability'],
          },
          {
            ...resource(2),
            id: 'availability:unknown-freshness',
            name: 'MQTT power meter',
            displayName: 'MQTT power meter',
            availability: {
              targetId: 'unknown-freshness',
              protocol: 'tcp',
              address: 'power-meter-01.lab.local',
              port: 1883,
              enabled: true,
              available: true,
              latencyMillis: 7,
              lastChecked: new Date(now - 8 * 60_000).toISOString(),
            },
          },
          {
            ...resource(3),
            id: 'availability:fresh-ok',
            name: 'Core PostgreSQL',
            displayName: 'Core PostgreSQL',
            availability: {
              targetId: 'fresh-ok',
              protocol: 'tcp',
              address: 'pg.lab.local',
              port: 5432,
              enabled: true,
              available: true,
              latencyMillis: 4,
              lastChecked: new Date(now - 20_000).toISOString(),
              pollIntervalSeconds: 60,
            },
          },
        ]}
        historyByTarget={new Map()}
        historyLoading={false}
      />
    ));

    const staleTile = container.querySelector(
      '[data-availability-fleet-tile="availability:stale-multi"]',
    )!;
    expect(staleTile.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale',
    );
    expect(staleTile.textContent).toContain('12 ms');
    expect(staleTile.textContent).toContain('1/2 locations reporting');
    expect(staleTile.textContent).not.toContain('Local Pulse');

    const unknownTile = container.querySelector(
      '[data-availability-fleet-tile="availability:unknown-freshness"]',
    )!;
    const unknownCue = unknownTile.querySelector(
      '[data-availability-attention-cue="freshness-unknown"]',
    );
    expect(unknownCue).toHaveTextContent('Freshness unknown');
    const unknownResult = unknownCue?.previousElementSibling;
    expect(unknownResult).toHaveTextContent('7 ms');
    expect(unknownResult?.className).toContain('text-amber-');
    expect(unknownResult?.className).not.toContain('emerald');

    const freshTile = container.querySelector(
      '[data-availability-fleet-tile="availability:fresh-ok"]',
    )!;
    expect(freshTile.querySelector('[data-availability-attention-cue]')).toBeNull();
    expect(freshTile.textContent).toContain('4 ms');

    vi.restoreAllMocks();
  });
});
