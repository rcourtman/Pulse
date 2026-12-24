import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { PROBE_AGENT_STALE_ERROR, type ProbeAgentOption } from '@/utils/availabilityProbeAgents';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';
import { AvailabilityChecksTable, type AvailabilityChecksView } from '../AvailabilityChecksTable';
import {
  getAvailabilityCheckLastReadingMs,
  isAvailabilityCheckStale,
  summarizeStaleAvailabilityChecks,
} from '../availabilityViewPresentation';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/api/availabilityHistory', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/availabilityHistory')>()),
  AvailabilityHistoryAPI: { batch: vi.fn(async () => ({ targets: [] })) },
}));

const BASE_NOW = Date.parse('2026-12-05T12:00:00.000Z');

const makeCheck = (
  id: string,
  name: string,
  availabilityOverrides: Partial<NonNullable<Resource['availability']>> = {},
  resourceOverrides: Partial<Resource> = {},
): Resource =>
  ({
    id,
    name,
    displayName: name,
    type: 'network-endpoint',
    platformId: id,
    platformType: 'availability',
    sourceType: 'api',
    sources: ['availability'],
    status: 'online',
    lastSeen: BASE_NOW - 10_000,
    availability: {
      targetId: id,
      protocol: 'https',
      address: `${id}.lab.local`,
      enabled: true,
      available: true,
      latencyMillis: 12,
      lastChecked: new Date(BASE_NOW - 20_000).toISOString(),
      pollIntervalSeconds: 60,
      ...availabilityOverrides,
    },
    ...resourceOverrides,
  }) as Resource;

const mountTable = (
  resources: Resource[],
  options: {
    view?: AvailabilityChecksView;
    probeAgentOptions?: ProbeAgentOption[];
  } = {},
) => {
  const [view, setView] = createSignal<AvailabilityChecksView>(options.view ?? 'table');
  const rendered = render(() => (
    <Router>
      <Route
        path="/"
        component={() => (
          <AvailabilityChecksTable
            resources={resources}
            view={view()}
            onViewChange={setView}
            probeAgentOptions={options.probeAgentOptions}
            emptyIcon={<span />}
            emptyTitle="No checks"
            emptyDescription="Add checks"
          />
        )}
      />
    </Router>
  ));
  return { ...rendered, view, setView };
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('AvailabilityChecksTable stale-readings banner', () => {
  it('omits the banner for fresh online, fresh offline, paused, pending, unknown-freshness, and fresh unresolved checks', () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    mountTable([
      makeCheck('fresh-ok', 'Core API'),
      makeCheck(
        'fresh-offline',
        'Payments Gateway',
        {
          available: false,
          lastError: 'connection refused',
          lastChecked: new Date(BASE_NOW - 15_000).toISOString(),
          consecutiveFailures: 3,
          failureThreshold: 2,
        },
        { status: 'offline' },
      ),
      makeCheck('paused-old', 'Maintenance Target', {
        enabled: false,
        lastChecked: new Date(BASE_NOW - 90 * 60_000).toISOString(),
      }),
      makeCheck(
        'never-checked',
        'Pending Target',
        { available: undefined, lastChecked: undefined },
        { status: 'unknown' },
      ),
      makeCheck('unknown-freshness', 'Legacy Check', {
        pollIntervalSeconds: undefined,
        lastChecked: new Date(BASE_NOW - 10 * 60_000).toISOString(),
      }),
      makeCheck('unresolved-fresh', 'NAS Console', {
        correlationState: 'unresolved',
      }),
    ]);

    expect(screen.queryByTestId('availability-checks-stale-banner')).not.toBeInTheDocument();
  });

  it('shows a paused check as paused, without a failure or an attention count', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    const paused = makeCheck(
      'paused',
      'Radarr',
      { enabled: false, available: false, latencyMillis: undefined, lastChecked: undefined },
      { status: 'unknown' },
    );
    const { setView } = mountTable([paused, makeCheck('ok', 'Jellyfin')]);

    const row = document.querySelector('[data-availability-check-row="paused"]');
    expect(row).toHaveTextContent('paused');
    expect(row).not.toHaveTextContent(/failed|Never|Not checked|Freshness/);
    expect(screen.getByRole('button', { name: /^Attention/ })).toHaveTextContent('0');

    setView('fleet');
    const tile = await screen.findByRole('button', { name: 'Open details for Radarr' });
    expect(tile).toHaveTextContent('paused');
    expect(tile).not.toHaveTextContent(/failed|Not checked/);
  });

  it('names up to three stale checks longest silence first with probe-agent and multi-location attribution across Table and Fleet views', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    const checks = [
      makeCheck('fresh-ok', 'Core PostgreSQL'),
      makeCheck('stale-15m', 'Edge API', {
        lastChecked: new Date(BASE_NOW - 15 * 60_000).toISOString(),
        reportingLocations: 1,
        expectedLocations: 2,
        locations: [
          { locationId: 'pulse:local', kind: 'pulse' },
          { locationId: 'agent:edge-lon', kind: 'agent', probeAgentId: 'edge-lon' },
        ],
      }),
      makeCheck(
        'stale-42m',
        'Checkout Probe',
        {
          lastChecked: new Date(BASE_NOW - 42 * 60_000).toISOString(),
          probeAgentId: 'edge-lon',
          available: false,
          lastError: 'i/o timeout',
        },
        { status: 'offline' },
      ),
      makeCheck('stale-28m', 'Branch Router', {
        lastChecked: new Date(BASE_NOW - 28 * 60_000).toISOString(),
        probeAgentId: 'edge-nyc',
      }),
      makeCheck('stale-9m', 'DNS Resolver', {
        lastChecked: new Date(BASE_NOW - 9 * 60_000).toISOString(),
      }),
      makeCheck('stale-6m', 'Ingress TLS', {
        lastChecked: new Date(BASE_NOW - 6 * 60_000).toISOString(),
      }),
    ];

    const { setView } = mountTable(checks, {
      view: 'table',
      probeAgentOptions: [
        { id: 'edge-lon', label: 'Edge London' },
        { id: 'edge-nyc', label: 'Edge NYC' },
      ],
    });

    const expectBannerContent = () => {
      const banner = screen.getByTestId('availability-checks-stale-banner');
      expect(banner).toHaveAttribute('role', 'status');
      expect(banner).toHaveTextContent('Some availability check readings are stale.');
      const detail = screen.getByTestId('availability-checks-stale-banner-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last availability check reading: Checkout Probe (via Edge London) 42 mins ago, Branch Router (via Edge NYC) 28 mins ago, Edge API (1/2 locations) 15 mins ago and 2 more checks.',
      );
    };

    expectBannerContent();
    // Existing per-row stale cue and latency stay intact in Table view.
    const edgeRow = document.querySelector('[data-availability-check-row="stale-15m"]');
    expect(edgeRow?.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale',
    );
    expect(edgeRow?.textContent).toContain('12 ms');

    // Switching to Fleet view keeps the same single banner above the fleet grid.
    setView('fleet');
    expect(await screen.findByTestId('availability-fleet-grid')).toBeInTheDocument();
    expect(screen.getAllByTestId('availability-checks-stale-banner')).toHaveLength(1);
    expectBannerContent();
  });

  it('disambiguates duplicate stale check names by endpoint', () => {
    const checks = [
      makeCheck('eu-health', 'API Health', {
        address: 'api-eu.example.test',
        lastChecked: new Date(BASE_NOW - 25 * 60_000).toISOString(),
      }),
      makeCheck('us-health', 'API Health', {
        address: 'api-us.example.test',
        lastChecked: new Date(BASE_NOW - 12 * 60_000).toISOString(),
        probeAgentId: 'probe-us',
      }),
    ];

    const summary = summarizeStaleAvailabilityChecks(checks, BASE_NOW, [
      { id: 'probe-us', label: 'US Probe' },
    ]);

    expect(summary.map((item) => item.name)).toEqual([
      'API Health (api-eu.example.test)',
      'API Health (api-us.example.test, via US Probe)',
    ]);
  });

  it('recognizes silent remote probe-agent checks in both the banner and row cue even without a poll interval', () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    const remoteSilent = makeCheck(
      'remote-silent',
      'Warehouse VPN',
      {
        pollIntervalSeconds: undefined,
        probeOutcome: 'indeterminate',
        lastError: PROBE_AGENT_STALE_ERROR,
        probeAgentId: 'probe-wh',
        lastChecked: new Date(BASE_NOW - 19 * 60_000).toISOString(),
      },
      { status: 'degraded' },
    );

    const { container } = mountTable([remoteSilent], {
      probeAgentOptions: [{ id: 'probe-wh', label: 'Warehouse Agent' }],
    });

    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Warehouse VPN (via Warehouse Agent) 19 mins ago.',
    );
    const row = container.querySelector('[data-availability-check-row="remote-silent"]');
    expect(row?.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report',
    );
  });

  it('uses backend telemetry_stale age when lastChecked is absent and never falls back to a linked agent lastSeen', () => {
    const backendStale = makeCheck(
      'backend-stale',
      'Legacy Endpoint',
      {
        pollIntervalSeconds: undefined,
        lastChecked: undefined,
      },
      {
        lastSeen: BASE_NOW - 5_000,
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '19m' }],
        },
      } as Partial<Resource>,
    );

    expect(getAvailabilityCheckLastReadingMs(backendStale)).toBeNull();
    expect(isAvailabilityCheckStale(backendStale, BASE_NOW)).toBe(true);

    const unrelatedImpaired = makeCheck(
      'unrelated-impaired',
      'Host With Stale Agent',
      {
        pollIntervalSeconds: undefined,
        lastChecked: undefined,
      },
      {
        sourceStatus: {
          agent: { status: 'stale', error: 'agent disconnected' },
        },
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '19m' }],
        },
      } as Partial<Resource>,
    );
    expect(isAvailabilityCheckStale(unrelatedImpaired, BASE_NOW)).toBe(false);

    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });
    mountTable([backendStale]);
    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Legacy Endpoint (no report for 19m).',
    );

    const shortTimestamped = makeCheck('short-ts', 'Fast Check', {
      lastChecked: new Date(BASE_NOW - 8 * 60_000).toISOString(),
    });
    const longerTimestamped = makeCheck('long-ts', 'Core Check', {
      lastChecked: new Date(BASE_NOW - 40 * 60_000).toISOString(),
    });
    const neverRead = makeCheck(
      'never-read',
      'Broken Probe',
      {
        pollIntervalSeconds: undefined,
        lastChecked: undefined,
        probeOutcome: 'indeterminate',
        lastError: PROBE_AGENT_STALE_ERROR,
      },
      {
        sourceStatus: {
          availability: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      } as Partial<Resource>,
    );
    const ordered = summarizeStaleAvailabilityChecks(
      [shortTimestamped, backendStale, longerTimestamped, neverRead],
      BASE_NOW,
    );
    expect(ordered.map((item) => item.id)).toEqual([
      'never-read',
      'long-ts',
      'backend-stale',
      'short-ts',
    ]);
  });

  it('tracks active search and status filters and hides when filtered rows have no stale checks', () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    mountTable([
      makeCheck('fresh-ok', 'Core PostgreSQL'),
      makeCheck('stale-a', 'Auth API', {
        lastChecked: new Date(BASE_NOW - 14 * 60_000).toISOString(),
      }),
      makeCheck('stale-b', 'Billing API', {
        lastChecked: new Date(BASE_NOW - 8 * 60_000).toISOString(),
      }),
    ]);

    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Auth API 14 mins ago and Billing API 8 mins ago.',
    );

    // Filtering to Healthy hides stale checks and removes the banner.
    fireEvent.click(screen.getByRole('button', { name: /^Healthy/ }));
    expect(screen.queryByTestId('availability-checks-stale-banner')).not.toBeInTheDocument();

    // Filtering to Degraded restores the banner.
    fireEvent.click(screen.getByRole('button', { name: /^Attention/ }));
    expect(screen.getByTestId('availability-checks-stale-banner')).toBeInTheDocument();

    // Searching narrows the banner to the matching stale check.
    const search = screen.getByRole('textbox', { name: 'Search availability checks' });
    fireEvent.input(search, { target: { value: 'Billing' } });
    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Billing API 8 mins ago.',
    );

    // Filtered-empty hides the banner cleanly.
    fireEvent.input(search, { target: { value: 'no-such-check' } });
    expect(screen.queryByTestId('availability-checks-stale-banner')).not.toBeInTheDocument();
  });

  it('appears automatically when a mounted check ages past validUntil and ticks its age live', () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    mountTable([
      makeCheck('aging-check', 'Edge Ingress', {
        lastChecked: new Date(BASE_NOW - 60_000).toISOString(),
        evidence: {
          validUntil: new Date(BASE_NOW + 10_000).toISOString(),
        } as NonNullable<Resource['availability']>['evidence'],
      }),
    ]);

    expect(screen.queryByTestId('availability-checks-stale-banner')).not.toBeInTheDocument();

    vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Edge Ingress 1 min ago.',
    );

    vi.advanceTimersByTime(60_000);
    expect(screen.getByTestId('availability-checks-stale-banner-detail')).toHaveTextContent(
      'Last availability check reading: Edge Ingress 2 mins ago.',
    );
  });

  it('ticks stale row, Fleet tile, and open-drawer silence ages live across Table and Fleet views with aria-live="off"', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    const staleCheck = makeCheck('stale-api', 'Edge API', {
      lastChecked: new Date(BASE_NOW - 15 * 60_000).toISOString(),
    });
    const remoteSilent = makeCheck(
      'remote-silent',
      'Warehouse VPN',
      {
        pollIntervalSeconds: undefined,
        probeOutcome: 'indeterminate',
        lastError: PROBE_AGENT_STALE_ERROR,
        probeAgentId: 'probe-wh',
        lastChecked: new Date(BASE_NOW - 19 * 60_000).toISOString(),
      },
      { status: 'degraded' },
    );

    const { container, setView } = mountTable([staleCheck, remoteSilent], {
      view: 'table',
      probeAgentOptions: [{ id: 'probe-wh', label: 'Warehouse Agent' }],
    });

    const apiRow = container.querySelector('[data-availability-check-row="stale-api"]')!;
    const remoteRow = container.querySelector('[data-availability-check-row="remote-silent"]')!;
    expect(apiRow.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale · 15m',
    );
    expect(remoteRow.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report · 19m',
    );

    // Open the stale check drawer in Table view.
    fireEvent.click(apiRow);
    const tableNotice = screen.getByTestId('availability-check-stale-notice');
    expect(tableNotice).toHaveAttribute('role', 'status');
    expect(tableNotice).toHaveTextContent('Readings are stale.');
    const tableNoticeDetail = screen.getByTestId('availability-check-stale-notice-detail');
    expect(tableNoticeDetail).toHaveAttribute('aria-live', 'off');
    expect(tableNoticeDetail).toHaveTextContent('Last check 15m ago.');

    // Advance clock by 60s and verify row cues, banner, and open drawer advance in lockstep.
    vi.advanceTimersByTime(60_000);
    expect(apiRow.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale · 16m',
    );
    expect(remoteRow.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report · 20m',
    );
    expect(screen.getByTestId('availability-check-stale-notice-detail')).toHaveTextContent(
      'Last check 16m ago.',
    );

    // Switch to Fleet view and verify tiles and expanded Fleet drawer match.
    setView('fleet');
    await screen.findByTestId('availability-fleet-grid');
    const apiTile = container.querySelector('[data-availability-fleet-tile="stale-api"]')!;
    const remoteTile = container.querySelector('[data-availability-fleet-tile="remote-silent"]')!;
    expect(apiTile.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale · 16m',
    );
    expect(remoteTile.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report · 20m',
    );

    fireEvent.click(remoteTile);
    const fleetNotice = screen.getByTestId('availability-check-stale-notice');
    expect(fleetNotice).toHaveAttribute('role', 'status');
    expect(fleetNotice).toHaveTextContent('No recent probe report.');
    const fleetNoticeDetail = screen.getByTestId('availability-check-stale-notice-detail');
    expect(fleetNoticeDetail).toHaveAttribute('aria-live', 'off');
    expect(fleetNoticeDetail).toHaveTextContent('Last check 20m ago.');

    vi.advanceTimersByTime(60_000);
    expect(remoteTile.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report · 21m',
    );
    expect(screen.getByTestId('availability-check-stale-notice-detail')).toHaveTextContent(
      'Last check 21m ago.',
    );
  });

  it('surfaces backend telemetry_stale checks without pollIntervalSeconds as Stale across status filters, rows, Fleet tiles, and drawers while suppressing Go zero-time', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: BASE_NOW });

    const backendStale = makeCheck(
      'backend-stale',
      'Legacy Endpoint',
      {
        pollIntervalSeconds: undefined,
        lastChecked: undefined,
        available: true,
        latencyMillis: 14,
      },
      {
        status: 'online',
        lastSeen: BASE_NOW - 5_000,
        health: {
          verdict: 'stale',
          reasons: [{ code: 'telemetry_stale', detail: '19m' }],
        },
      } as Partial<Resource>,
    );
    const zeroTimeStale = makeCheck(
      'zero-time-stale',
      'Broken Probe',
      {
        pollIntervalSeconds: undefined,
        lastChecked: '0001-01-01T00:00:00Z',
        probeOutcome: 'indeterminate',
        lastError: PROBE_AGENT_STALE_ERROR,
      },
      {
        status: 'degraded',
        sourceStatus: {
          availability: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      } as Partial<Resource>,
    );

    const { container, setView } = mountTable([backendStale, zeroTimeStale]);

    // Backend-stale check leaves Healthy and joins Degraded with an amber Stale indicator and cue.
    expect(screen.getByRole('button', { name: 'Healthy, 0' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 2' })).toBeInTheDocument();

    const row = container.querySelector('[data-availability-check-row="backend-stale"]')!;
    expect(row.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale · 19m',
    );
    const resultCell = row.querySelectorAll('td')[3]?.querySelector('span.shrink-0');
    expect(resultCell).toHaveTextContent('14 ms');
    expect(resultCell?.className).toContain('text-amber-');
    expect(resultCell?.className).not.toContain('emerald');

    const zeroRow = container.querySelector('[data-availability-check-row="zero-time-stale"]')!;
    expect(zeroRow.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'No recent probe report',
    );
    expect(zeroRow.textContent).not.toContain('739');

    fireEvent.click(row);
    expect(screen.getByTestId('availability-check-stale-notice-detail')).toHaveTextContent(
      'No check reading for 19m.',
    );

    // Same truthful Stale · 19m cue and amber result tone on Fleet view.
    setView('fleet');
    await screen.findByTestId('availability-fleet-grid');
    const tile = container.querySelector('[data-availability-fleet-tile="backend-stale"]')!;
    expect(tile.querySelector('[data-availability-attention-cue="stale"]')).toHaveTextContent(
      'Stale · 19m',
    );
    expect(tile.textContent).toContain('14 ms');
  });
});
