import { Suspense } from 'solid-js';
import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { PMGInstance } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  ProxmoxMailGatewayMailFlow,
  classifySpamScoreTone,
  describeMailGatewayDegradation,
  formatCompactSpamCount,
  getMailGatewayStaleNotice,
  hasStaleMailGatewayReadings,
} from '../ProxmoxMailGatewayDrawer';

const apiFetchMock = vi.hoisted(() => vi.fn());

vi.mock('@/utils/apiClient', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/utils/apiClient')>()),
  apiFetch: (...args: unknown[]) => apiFetchMock(...args),
}));

const gateway = {
  id: 'pmg-unified-eu',
  type: 'pmg',
  name: 'mail-gateway-eu',
  displayName: 'mail-gateway-eu',
  platformType: 'proxmox-pmg',
  sourceType: 'api',
  status: 'online',
  lastSeen: Date.now(),
  pmg: { instanceId: 'pmg-main', version: '8.1.2', nodeCount: 1 },
} as unknown as Resource;

const longDomain = 'customer-support-notifications.eu-west.example-holdings.co.uk';

const instance: PMGInstance = {
  id: 'pmg-main',
  name: 'mail-gateway-eu',
  host: 'https://pmg.example:8006',
  status: 'online',
  version: '8.1.2',
  connectionHealth: 'healthy',
  lastSeen: '2026-10-22T10:00:00Z',
  lastUpdated: '2026-10-22T10:00:00Z',
  mailStats: {
    timeframe: 'day',
    countTotal: 1500,
    countIn: 1200,
    countOut: 300,
    spamIn: 140,
    spamOut: 2,
    virusIn: 3,
    virusOut: 0,
    bouncesIn: 12,
    bouncesOut: 4,
    bytesIn: 52_428_800,
    bytesOut: 10_485_760,
    greylistCount: 40,
    junkIn: 9,
    averageProcessTimeMs: 412.4,
    rblRejects: 77,
    pregreetRejects: 5,
    updatedAt: '2026-10-22T10:00:00Z',
  },
  quarantine: { spam: 21, virus: 1, attachment: 2, blacklisted: 0 },
  spamDistribution: [
    { score: '0', count: 900 },
    { score: '5', count: 30 },
    { score: '10+', count: 8 },
  ],
  relayDomains: [{ domain: 'example.com', comment: 'Primary' }, { domain: 'example.org' }],
  domainStats: [{ domain: longDomain, mailCount: 800, spamCount: 90, virusCount: 1, bytes: 1024 }],
  nodes: [
    {
      name: 'pmg-node-1',
      status: 'online',
      role: 'master',
      uptime: 86_400,
      loadAvg: '0.12',
      queueStatus: {
        active: 1,
        deferred: 2,
        hold: 0,
        incoming: 0,
        total: 3,
        oldestAge: 1800,
        updatedAt: '2026-10-22T10:00:00Z',
      },
    },
  ],
};

const respond = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

describe('ProxmoxMailGatewayMailFlow', () => {
  beforeEach(() => {
    apiFetchMock.mockReset();
    resetCreateNonSuspendingQueryCacheForTest();
  });
  afterEach(cleanup);

  it('does not attribute an aggregate warning from a quiet poll to the gateway', () => {
    const stale = {
      ...gateway,
      status: 'degraded',
      sourceStatus: { pmg: { status: 'stale' } },
      pmg: { ...gateway.pmg!, connectionHealth: 'healthy' },
    } satisfies Resource;
    expect(describeMailGatewayDegradation(stale)).toEqual([]);
    expect(
      describeMailGatewayDegradation(stale, { ...instance, status: 'warning', nodes: [] }),
    ).toEqual([]);
    expect(
      describeMailGatewayDegradation(stale, {
        ...instance,
        connectionHealth: 'degraded',
        nodes: [],
      }),
    ).toEqual([expect.stringContaining('PMG API reported degraded connection health')]);
  });

  it('shows every mail-flow figure as content cards under the drawer header', async () => {
    apiFetchMock.mockResolvedValue(respond({ data: [instance], meta: { total: 1 } }));

    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const flow = within(await screen.findByTestId('pmg-mail-flow-section'));
    expect(apiFetchMock).toHaveBeenCalledWith(
      '/api/pmg/instances?id=pmg-main',
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
    expect(flow.getByText('Mail flow (today)')).toBeInTheDocument();
    expect(flow.getByText('1,200 / 300')).toBeInTheDocument();
    expect(flow.getByText('140 / 2')).toBeInTheDocument();
    expect(flow.getByText('412ms')).toBeInTheDocument();
    expect(flow.getByText('RBL rejects').closest('tr')).toHaveTextContent('77');
    expect(flow.getByRole('img', { name: 'Inbound mail disposition breakdown' })).toBeVisible();

    const quarantine = within(screen.getByTestId('pmg-quarantine-section'));
    expect(quarantine.getAllByText('Attachment').length).toBeGreaterThanOrEqual(2);
    expect(quarantine.getAllByText('21').length).toBeGreaterThanOrEqual(2);
    expect(quarantine.getByText('87.5%')).toBeInTheDocument();

    const spamSection = screen.getByTestId('pmg-spam-scores-section');
    expect(
      within(spamSection).getByRole('img', {
        name: 'Spam score distribution',
      }),
    ).toBeInTheDocument();
    const bucketWrapper = spamSection.querySelector('[data-spam-histogram-bucket="0"]');
    // A fixed column width pushed level 10 out of the clipped card.
    expect(bucketWrapper).toHaveClass('h-full', 'min-w-0', 'justify-end');
    const bar = spamSection.querySelector('[data-spam-histogram-bar="0"]') as HTMLElement | null;
    expect(bar?.style.height).toBe('100%');
    expect(
      within(screen.getByTestId('pmg-relay-domains-section')).getByText(
        'example.com (Primary), example.org',
      ),
    ).toBeInTheDocument();

    const nodes = within(screen.getByTestId('pmg-cluster-nodes'));
    expect(nodes.getByText('pmg-node-1')).toBeInTheDocument();
    expect(nodes.getByText('1/2/0/0')).toBeInTheDocument();
    expect(nodes.getByTestId('pmg-queue-legend')).toHaveTextContent(
      'Queue: active / deferred / hold / incoming',
    );

    // Domains are compared and copied, so they wrap rather than truncate.
    const domain = within(screen.getByTestId('pmg-top-domains')).getByText(longDomain);
    expect(domain).toHaveClass('whitespace-normal', 'wrap-anywhere');
    expect(domain).not.toHaveClass('truncate');

    expect(screen.getByTestId('pmg-mail-flow-facts')).toHaveTextContent('8.1.2');
    expect(screen.getByTestId('pmg-mail-flow-facts')).toHaveTextContent('https://pmg.example:8006');
    // The drawer around this body owns the heading, status and alerts.
    expect(screen.queryByRole('heading', { level: 2 })).toBeNull();
    expect(screen.queryByTestId('drawer-attention-section')).toBeNull();
  });

  it('does not call greylisted, SPF, RBL or pregreet rejects clean mail', async () => {
    // PMG 7-9 GET /statistics/mail: count_in includes every reject, and
    // junk_in = virus + spam + greylist + SPF + RBL + pregreet (25 SPF here).
    const rejecting: PMGInstance = {
      ...instance,
      mailStats: {
        ...instance.mailStats!,
        countIn: 1000,
        spamIn: 100,
        virusIn: 5,
        bouncesIn: 20,
        greylistCount: 150,
        rblRejects: 400,
        pregreetRejects: 50,
        junkIn: 730,
      },
    };
    apiFetchMock.mockResolvedValue(respond({ data: [rejecting], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const flow = within(await screen.findByTestId('pmg-mail-flow-section'));
    expect(flow.getByText('Clean').parentElement).toHaveTextContent('Clean25025.0%');
    expect(flow.getByText('Other junk').parentElement).toHaveTextContent('Other junk252.5%');
  });

  it('does not list a cluster role as a fault when a gateway goes quiet', () => {
    // PMG's cluster status gives each member a role (master, node, or - for a
    // standalone gateway), and Pulse carries that as the node's status.
    for (const role of ['master', 'node', '-']) {
      const quiet = {
        ...gateway,
        status: 'degraded',
        sourceStatus: { pmg: { status: 'stale' } },
        pmg: {
          ...gateway.pmg!,
          connectionHealth: 'healthy',
          nodes: [{ name: 'pmg1', status: role, role }],
        },
      } as unknown as Resource;
      expect(describeMailGatewayDegradation(quiet)).toEqual([]);
    }
  });

  it('shows the oldest queued mail as a minimum age', async () => {
    // qshape's last bucket is 1280m+, so mail stuck for days reports 1280 minutes.
    const stuck: PMGInstance = {
      ...instance,
      nodes: [
        {
          ...instance.nodes![0],
          queueStatus: { ...instance.nodes![0].queueStatus!, oldestAge: 1280 * 60 },
        },
      ],
    };
    apiFetchMock.mockResolvedValue(respond({ data: [stuck], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const nodes = within(await screen.findByTestId('pmg-cluster-nodes'));
    expect(nodes.getByRole('row', { name: /pmg-node-1/ })).toHaveTextContent('≥21h');
  });

  it('does not report quarantines Pulse has not read as empty', async () => {
    // Pulse reads /quarantine/spamstatus and /quarantine/virusstatus only; the
    // API carries the other two categories as 0.
    const unread: PMGInstance = {
      ...instance,
      quarantine: { spam: 21, virus: 0, attachment: 0, blacklisted: 0 },
    };
    apiFetchMock.mockResolvedValue(respond({ data: [unread], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const quarantine = within(await screen.findByTestId('pmg-quarantine-section'));
    expect(quarantine.getAllByText('Virus').length).toBeGreaterThan(0);
    expect(quarantine.queryByText('Attachment')).toBeNull();
    expect(quarantine.queryByText('Blacklisted')).toBeNull();
  });

  it('does not show zero for a cluster node whose queue did not report', async () => {
    const partial = {
      ...instance,
      status: 'degraded',
      nodes: [...(instance.nodes ?? []), { name: 'pmg-node-missing', status: 'online' }],
    };
    apiFetchMock.mockResolvedValue(respond({ data: [partial], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const nodes = within(await screen.findByTestId('pmg-cluster-nodes'));
    expect(nodes.getByRole('row', { name: /pmg-node-missing/ })).toHaveTextContent('Not reported');
    expect(nodes.getByRole('row', { name: /pmg-node-1/ })).toHaveTextContent('1/2/0/0');
    expect(describeMailGatewayDegradation(gateway, partial)).toContain(
      'Mail queue backlog on reporting nodes: 2 deferred (3 total queued).',
    );
  });

  it('names a cluster member that Mail Gateway cannot reach', async () => {
    const cluster = {
      ...instance,
      nodes: [...(instance.nodes ?? []), { name: 'mx3', status: 'unreachable', role: 'node' }],
    };
    apiFetchMock.mockResolvedValue(respond({ data: [cluster], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const nodes = within(await screen.findByTestId('pmg-cluster-nodes'));
    const row = nodes.getByRole('row', { name: /mx3/ });
    expect(row.querySelector('[title="Unreachable"]')).not.toBeNull();
  });

  it('shows a shared error notice whose retry reads the gateway again', async () => {
    apiFetchMock.mockResolvedValueOnce(respond({ error: 'boom' }, 502));

    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Could not load mail flow for mail-gateway-eu.');

    apiFetchMock.mockResolvedValueOnce(respond({ data: [instance], meta: { total: 1 } }));
    await fireEvent.click(
      within(alert).getByRole('button', { name: 'Retry loading mail flow for mail-gateway-eu' }),
    );

    expect(await screen.findByTestId('pmg-mail-flow-section')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(apiFetchMock).toHaveBeenCalledTimes(2);
  });

  it('says plainly when the gateway has not reported mail flow', async () => {
    apiFetchMock.mockResolvedValue(respond({ data: [], meta: { total: 0 } }));

    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    expect(
      await screen.findByText('This gateway has not reported mail flow yet.'),
    ).toBeInTheDocument();
  });

  it('renders inline loading without suspending a parent Suspense boundary', async () => {
    let resolveFetch!: (value: Response) => void;
    apiFetchMock.mockReturnValue(
      new Promise<Response>((resolve) => {
        resolveFetch = resolve;
      }),
    );

    render(() => (
      <Suspense fallback={<div>Loading view...</div>}>
        <ProxmoxMailGatewayMailFlow resource={gateway} />
      </Suspense>
    ));

    expect(screen.getByText('Loading mail flow')).toBeInTheDocument();
    expect(screen.queryByText('Loading view...')).toBeNull();

    resolveFetch(respond({ data: [instance], meta: { total: 1 } }));
    expect(await screen.findByTestId('pmg-mail-flow-section')).toBeInTheDocument();
    expect(screen.queryByText('Loading view...')).toBeNull();
  });

  it('explains concrete degradation causes for degraded gateways', async () => {
    const degradedGateway = {
      ...gateway,
      id: 'pmg-unified-us',
      name: 'mail-gateway-us',
      displayName: 'mail-gateway-us',
      status: 'degraded',
      pmg: {
        instanceId: 'pmg-us',
        version: '8.1.2',
        nodeCount: 2,
        connectionHealth: 'degraded',
        queueDeferred: 7,
        queueHold: 1,
        queueTotal: 121,
      },
    } as unknown as Resource;
    const degradedInstance: PMGInstance = {
      ...instance,
      id: 'pmg-us',
      name: 'mail-gateway-us',
      status: 'degraded',
      connectionHealth: 'degraded',
      nodes: [
        {
          ...instance.nodes![0],
          name: 'pmg-us-node-2',
          status: 'degraded',
          queueStatus: {
            active: 113,
            deferred: 7,
            hold: 1,
            incoming: 0,
            total: 121,
            oldestAge: 1800,
            updatedAt: '2026-10-22T10:00:00Z',
          },
        },
      ],
    };

    expect(describeMailGatewayDegradation(degradedGateway, degradedInstance)).toEqual([
      'Cluster node pmg-us-node-2 is degraded.',
      'Mail queue backlog: 7 deferred, 1 on hold (121 total queued).',
    ]);

    apiFetchMock.mockResolvedValue(respond({ data: [degradedInstance], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={degradedGateway} />);

    const notice = await screen.findByTestId('pmg-degradation-notice');
    expect(notice).toHaveTextContent('Cluster node pmg-us-node-2 is degraded.');
    expect(notice).toHaveTextContent('7 deferred');
  });

  it('qualifies PMG collection errors and backend health staleness, ignores pending/unrelated stalls, and demotes green node dots when stale', async () => {
    const erroredGateway = {
      ...gateway,
      sourceStatus: {
        pmg: { status: 'error', error: 'PMG API 503 Service Unavailable' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '11m' }],
      },
    } satisfies Resource;
    expect(getMailGatewayStaleNotice(erroredGateway)).toEqual({
      kind: 'collection-error',
      badge: 'Readings stale · 11m',
      age: '11m',
      detail: 'PMG collection error: PMG API 503 Service Unavailable (last report 11m ago)',
      error: 'PMG API 503 Service Unavailable',
    });
    expect(hasStaleMailGatewayReadings(erroredGateway)).toBe(true);

    const healthStaleOnly = {
      ...gateway,
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '11m' }],
      },
    } satisfies Resource;
    expect(getMailGatewayStaleNotice(healthStaleOnly)).toEqual({
      kind: 'stale',
      badge: 'Readings stale · 11m',
      age: '11m',
      detail: 'No PMG report for 11m',
    });

    const pendingGateway = {
      ...gateway,
      sourceStatus: { pmg: { status: 'pending' } },
    } satisfies Resource;
    expect(getMailGatewayStaleNotice(pendingGateway)).toBeNull();

    const unrelatedStale = {
      ...gateway,
      sourceStatus: {
        pmg: { status: 'online' },
        availability: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '11m' }],
      },
    } satisfies Resource;
    expect(getMailGatewayStaleNotice(unrelatedStale)).toBeNull();

    apiFetchMock.mockResolvedValue(respond({ data: [instance], meta: { total: 1 } }));
    render(() => <ProxmoxMailGatewayMailFlow resource={erroredGateway} />);

    const nodes = within(await screen.findByTestId('pmg-cluster-nodes'));
    expect(nodes.getByTitle('Last reported online')).toBeInTheDocument();
    expect(nodes.queryByTitle('Online')).toBeNull();
  });

  it('derives live silence ages from sourceStatus.pmg.lastSeen and ignores linked agent or Go zero-time timestamps', () => {
    const now = Date.UTC(2026, 11, 5, 12, 0, 0);
    const lastSeen = now - 25 * 60_000;
    const providerTimedGateway = {
      ...gateway,
      sourceStatus: {
        agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
        pmg: {
          status: 'error',
          error: 'PMG API 503 Service Unavailable',
          lastSeen: new Date(lastSeen).toISOString(),
        },
      },
    } satisfies Resource;

    expect(getMailGatewayStaleNotice(providerTimedGateway, now)).toEqual({
      kind: 'collection-error',
      badge: 'Readings stale · 25m',
      age: '25m',
      detail: 'PMG collection error: PMG API 503 Service Unavailable (last report 25m ago)',
      error: 'PMG API 503 Service Unavailable',
      lastReadingMs: lastSeen,
    });
    expect(getMailGatewayStaleNotice(providerTimedGateway, now + 60_000)).toEqual({
      kind: 'collection-error',
      badge: 'Readings stale · 26m',
      age: '26m',
      detail: 'PMG collection error: PMG API 503 Service Unavailable (last report 26m ago)',
      error: 'PMG API 503 Service Unavailable',
      lastReadingMs: lastSeen,
    });

    const zeroTimeGateway = {
      ...gateway,
      sourceStatus: { pmg: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
    } satisfies Resource;
    expect(getMailGatewayStaleNotice(zeroTimeGateway, now)).toEqual({
      kind: 'stale',
      badge: 'Readings stale',
      age: null,
      detail: 'PMG has not updated this gateway recently',
    });
  });

  it('reports explicit PMG poll failures as collection errors even without error text, and keeps silent or pending polls apart', () => {
    const now = Date.UTC(2026, 11, 10, 12, 0, 0);
    const lastSeen = new Date(now - 3 * 3_600_000).toISOString();
    const withSource = (pmg: Record<string, unknown>, extra: Partial<Resource> = {}) =>
      ({ ...gateway, sourceStatus: { pmg }, ...extra }) as Resource;

    expect(
      getMailGatewayStaleNotice(withSource({ status: 'unauthorized', lastSeen }), now),
    ).toEqual({
      kind: 'collection-error',
      badge: 'Readings stale · 3h',
      age: '3h',
      detail: 'PMG API authentication failed (last report 3h ago)',
      lastReadingMs: now - 3 * 3_600_000,
    });
    expect(getMailGatewayStaleNotice(withSource({ status: 'failed' }), now)).toEqual({
      kind: 'collection-error',
      badge: 'Readings stale',
      age: null,
      detail: 'PMG collection failed',
    });
    expect(
      getMailGatewayStaleNotice(
        withSource({ status: 'unauthorized', error: 'PMG API 401 permission denied' }),
        now,
      ),
    ).toMatchObject({
      kind: 'collection-error',
      detail: 'PMG collection error: PMG API 401 permission denied',
    });
    // An error string on a source that never reported a status is a failed
    // poll; the same string on an explicitly stale source stays stale.
    expect(
      getMailGatewayStaleNotice(withSource({ error: 'dial tcp: connection refused' }), now)?.kind,
    ).toBe('collection-error');
    expect(
      getMailGatewayStaleNotice(
        withSource({ status: 'stale', error: 'last poll timed out', lastSeen }),
        now,
      ),
    ).toMatchObject({
      kind: 'stale',
      detail: 'PMG has not updated this gateway recently: last poll timed out (last report 3h ago)',
    });
    expect(getMailGatewayStaleNotice(withSource({ status: 'pending' }), now)).toBeNull();
  });

  it('classifies numeric spam score ranges truthfully and renders counts visibly above each bar', async () => {
    expect(classifySpamScoreTone('0')).toBe('bg-metric-normal-bg');
    expect(classifySpamScoreTone('0-1')).toBe('bg-metric-normal-bg');
    expect(classifySpamScoreTone('1-4')).toBe('bg-blue-500/60');
    expect(classifySpamScoreTone('5')).toBe('bg-metric-warning-bg');
    expect(classifySpamScoreTone('6-9')).toBe('bg-metric-warning-bg');
    expect(classifySpamScoreTone('10+')).toBe('bg-metric-critical-bg');
    expect(classifySpamScoreTone('12')).toBe('bg-metric-critical-bg');
    expect(classifySpamScoreTone('15+')).toBe('bg-metric-critical-bg');
    expect(classifySpamScoreTone('20+')).toBe('bg-metric-critical-bg');

    expect(formatCompactSpamCount(0)).toBe('0');
    expect(formatCompactSpamCount(900)).toBe('900');
    expect(formatCompactSpamCount(1_250)).toBe('1.3k');
    expect(formatCompactSpamCount(12_400)).toBe('12k');
    expect(formatCompactSpamCount(1_500_000)).toBe('1.5M');

    const rangedInstance: PMGInstance = {
      ...instance,
      spamDistribution: [
        { score: '0', count: 1_200 },
        { score: '1-4', count: 85 },
        { score: '6-9', count: 42 },
        { score: '15+', count: 14 },
        { score: '20+', count: 3 },
      ],
    };
    apiFetchMock.mockResolvedValue(respond({ data: [rangedInstance], meta: { total: 1 } }));

    render(() => <ProxmoxMailGatewayMailFlow resource={gateway} />);

    const spamSection = await screen.findByTestId('pmg-spam-scores-section');
    expect(spamSection.querySelector('[data-spam-histogram-count="0"]')).toHaveTextContent('1.2k');
    expect(spamSection.querySelector('[data-spam-histogram-count="6-9"]')).toHaveTextContent('42');
    expect(spamSection.querySelector('[data-spam-histogram-count="15+"]')).toHaveTextContent('14');
    expect(spamSection.querySelector('[data-spam-histogram-count="20+"]')).toHaveTextContent('3');
    expect(spamSection.querySelector('[data-spam-histogram-bar="6-9"]')).toHaveClass(
      'bg-metric-warning-bg',
    );
    expect(spamSection.querySelector('[data-spam-histogram-bar="15+"]')).toHaveClass(
      'bg-metric-critical-bg',
    );
    expect(spamSection.querySelector('[data-spam-histogram-bar="20+"]')).toHaveClass(
      'bg-metric-critical-bg',
    );
  });
});
