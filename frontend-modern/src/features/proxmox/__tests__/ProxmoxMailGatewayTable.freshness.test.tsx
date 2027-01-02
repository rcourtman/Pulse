import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { ProxmoxMailGatewayTable } from '../ProxmoxMailGatewayTable';

const activeAlerts: Record<string, Alert> = {};

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ detectionEnabled: () => true }),
}));

vi.mock('@/utils/apiClient', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/utils/apiClient')>()),
  apiFetch: vi.fn(async () => new Response(JSON.stringify(null), { status: 200 })),
}));

vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getFacetBundle: vi.fn().mockResolvedValue({
      capabilities: [],
      relationships: [],
      recentChanges: [],
    }),
  },
}));

vi.mock('@/api/ai', () => ({
  AIAPI: {
    getResourceIntelligence: vi.fn().mockResolvedValue(null),
  },
}));

const makeGateway = (opts: {
  id: string;
  name: string;
  instanceId: string;
  status?: Resource['status'];
  pmgSourceStatus?: 'online' | 'ok' | 'stale' | 'error' | 'pending';
  pmgSourceError?: string;
  health?: Resource['health'];
  agentHostname?: string;
  identityHostname?: string;
}): Resource =>
  ({
    id: opts.id,
    type: 'pmg',
    name: opts.name,
    displayName: opts.name,
    platformType: 'proxmox-pmg',
    sourceType: 'api',
    status: opts.status ?? 'online',
    uptime: 86_400,
    lastSeen: Date.now(),
    sourceStatus: opts.pmgSourceStatus
      ? {
          pmg: {
            status: opts.pmgSourceStatus,
            ...(opts.pmgSourceError ? { error: opts.pmgSourceError } : {}),
          },
        }
      : undefined,
    ...(opts.health ? { health: opts.health } : {}),
    ...(opts.agentHostname ? { agent: { hostname: opts.agentHostname } } : {}),
    ...(opts.identityHostname ? { identity: { hostname: opts.identityHostname } } : {}),
    canonicalIdentity: {
      primaryId: `agent:${opts.instanceId}`,
      aliases: [opts.instanceId, opts.name],
    },
    metricsTarget: { resourceType: 'agent', resourceId: opts.instanceId },
    pmg: {
      instanceId: opts.instanceId,
      nodeCount: 2,
      mailStats: { countIn: 1200, spamIn: 45, virusIn: 1 },
      quarantine: { spam: 12, virus: 0, attachment: 0, blacklisted: 0 },
      queueTotal: 4,
      queueDeferred: 1,
    },
  }) as unknown as Resource;

describe('ProxmoxMailGatewayTable stale readings notice', () => {
  afterEach(() => {
    cleanup();
    for (const key of Object.keys(activeAlerts)) delete activeAlerts[key];
  });

  it('shows the top-level stale notice when any displayed gateway has stale readings and hides it when filtered to healthy rows or after recovery', () => {
    const staleEu = makeGateway({
      id: 'pmg-eu',
      name: 'mail-gateway-eu',
      instanceId: 'pmg-main',
      pmgSourceStatus: 'stale',
    });
    const freshUs = makeGateway({
      id: 'pmg-us',
      name: 'mail-gateway-us',
      instanceId: 'pmg-edge',
      pmgSourceStatus: 'online',
    });

    const [resources, setResources] = createSignal<Resource[]>([staleEu, freshUs]);

    render(() => (
      <ProxmoxMailGatewayTable
        resources={resources()}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const notice = screen.getByTestId('proxmox-mail-gateway-stale-notice');
    expect(notice).toBeVisible();
    expect(notice).toHaveAttribute('role', 'status');
    expect(notice).toHaveTextContent('Some Mail Gateway readings are stale.');

    // Filtering to Healthy hides the stale gateway and clears the table-level notice.
    fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();

    // Filtering to Degraded displays the stale gateway and restores the notice.
    fireEvent.click(screen.getByRole('button', { name: 'Attention, 1' }));
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();

    // Back on All, search narrowing to only the fresh gateway hides the notice.
    fireEvent.click(screen.getByRole('button', { name: 'All, 2' }));
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();
    const search = screen.getByPlaceholderText('Search Mail Gateways');
    fireEvent.input(search, { target: { value: 'mail-gateway-us' } });
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
    fireEvent.input(search, { target: { value: '' } });
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();

    // Live recovery clears the notice without needing a reload.
    setResources([
      makeGateway({
        id: 'pmg-eu',
        name: 'mail-gateway-eu',
        instanceId: 'pmg-main',
        pmgSourceStatus: 'online',
      }),
      freshUs,
    ]);
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
  });

  it('keeps the stale notice visible for an offline gateway whose PMG source is also stale', () => {
    render(() => (
      <ProxmoxMailGatewayTable
        resources={[
          makeGateway({
            id: 'pmg-offline-stale',
            name: 'mail-gateway-dr',
            instanceId: 'pmg-dr',
            status: 'offline',
            pmgSourceStatus: 'stale',
          }),
        ]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Offline, 1' }));
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();
  });

  it('omits the stale notice when all displayed gateways are current', () => {
    render(() => (
      <ProxmoxMailGatewayTable
        resources={[
          makeGateway({
            id: 'pmg-eu',
            name: 'mail-gateway-eu',
            instanceId: 'pmg-main',
            pmgSourceStatus: 'online',
          }),
          makeGateway({
            id: 'pmg-us',
            name: 'mail-gateway-us',
            instanceId: 'pmg-edge',
            pmgSourceStatus: 'ok',
          }),
        ]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
  });

  it('qualifies collection-errored and backend health-stale gateways, supports error search, and surfaces detail in the drawer', () => {
    const erroredGateway = makeGateway({
      id: 'pmg-error',
      name: 'mail-gateway-error',
      instanceId: 'pmg-error',
      pmgSourceStatus: 'error',
      pmgSourceError: 'PMG API 503 Service Unavailable',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '11m' }],
      },
    });
    const pendingGateway = makeGateway({
      id: 'pmg-pending',
      name: 'mail-gateway-pending',
      instanceId: 'pmg-pending',
      pmgSourceStatus: 'pending',
    });

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[erroredGateway, pendingGateway]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const collection = screen.getByTestId('proxmox-mail-gateway-collection-notice');
    expect(collection).toBeVisible();
    expect(collection).toHaveAttribute('role', 'status');
    expect(collection).toHaveTextContent(
      'Some Mail Gateway collections failed. Affected uptime, mail-flow, quarantine, and queue figures may be missing or out of date. Check the affected Mail Gateway connections in Settings.',
    );
    expect(screen.getByTestId('proxmox-mail-gateway-collection-notice-detail')).toHaveTextContent(
      'Last Mail Gateway reading: mail-gateway-error (no report for 11m).',
    );
    // A failed poll is not reported as merely stale.
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
    expect(screen.getByText('Readings stale · 11m')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Attention, 1' })).toBeInTheDocument();

    const search = screen.getByPlaceholderText('Search Mail Gateways');
    fireEvent.input(search, { target: { value: '503' } });
    expect(screen.getByText('mail-gateway-error')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-pending')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Expand details for mail-gateway-error' }));
    const context = screen.getByTestId('pmg-drawer-degradation-context');
    expect(context).toHaveTextContent('Readings stale. Showing the last poll.');
    expect(context).toHaveTextContent(
      'PMG collection error: PMG API 503 Service Unavailable (last report 11m ago).',
    );
  });

  it('reports a failed PMG connection even when its failed attempt refreshed the source sighting', () => {
    const attemptedAt = new Date(Date.now() - 5 * 60_000).toISOString();
    const gateway = makeGateway({
      id: 'pmg-attempt',
      name: 'mail-gateway-attempt',
      instanceId: 'pmg-attempt',
      status: 'offline',
    });
    const failed: Resource = {
      ...gateway,
      sourceStatus: { pmg: { status: 'online', lastSeen: attemptedAt } },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '10h' }],
      },
      pmg: { instanceId: 'pmg-attempt', nodeCount: 0, connectionHealth: 'unhealthy' },
    };
    const [resources, setResources] = createSignal([
      failed,
      makeGateway({
        id: 'pmg-peer',
        name: 'mail-gateway-peer',
        instanceId: 'pmg-peer',
        pmgSourceStatus: 'online',
      }),
    ]);
    render(() => (
      <ProxmoxMailGatewayTable
        resources={resources()}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const collection = screen.getByTestId('proxmox-mail-gateway-collection-notice-detail');
    expect(collection).toHaveTextContent('mail-gateway-attempt (no reading time reported)');
    expect(collection).not.toHaveTextContent(/5 min|10h/);
    const toggle = screen.getByRole('button', { name: 'Expand details for mail-gateway-attempt' });
    const row = within(toggle.closest('tr')!);
    expect(row.getByText('Offline')).toBeVisible();
    expect(row.getByText('Poll failed')).toBeVisible();
    fireEvent.click(toggle);
    const context = screen.getByTestId('pmg-drawer-degradation-context');
    expect(context).toHaveTextContent(
      'Poll failed. This poll did not return readings. PMG API connection failed.',
    );
    expect(context).not.toHaveTextContent(/last report|10h/);
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();

    setResources([
      {
        ...gateway,
        status: 'online',
        sourceStatus: failed.sourceStatus,
        pmg: { ...gateway.pmg, connectionHealth: 'healthy' },
      },
      resources()[1],
    ]);
    expect(screen.queryByTestId('proxmox-mail-gateway-collection-notice')).toBeNull();
  });

  it('matches resource.agent.hostname, resource.identity.hostname, stale terms, and exclusions through the shared platform matcher', () => {
    const agentHosted = makeGateway({
      id: 'pmg-agent-edge',
      name: 'mail-gateway-edge',
      instanceId: 'pmg-edge',
      pmgSourceStatus: 'error',
      pmgSourceError: 'PMG API 503 Service Unavailable',
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '11m' }],
      },
      agentHostname: 'mx-agent-01.corp.internal',
    });
    const identityHosted = makeGateway({
      id: 'pmg-identity-core',
      name: 'mail-gateway-core',
      instanceId: 'pmg-core',
      pmgSourceStatus: 'online',
      identityHostname: 'mx-ident-02.corp.internal',
    });

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[agentHosted, identityHosted]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const search = screen.getByPlaceholderText('Search Mail Gateways');

    fireEvent.input(search, { target: { value: 'mx-agent-01.corp.internal' } });
    expect(screen.getByText('mail-gateway-edge')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-core')).toBeNull();
    expect(screen.getByTestId('proxmox-mail-gateway-collection-notice')).toBeVisible();

    fireEvent.input(search, { target: { value: 'mx-ident-02.corp.internal' } });
    expect(screen.getByText('mail-gateway-core')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-edge')).toBeNull();
    expect(screen.queryByTestId('proxmox-mail-gateway-collection-notice')).toBeNull();
    expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();

    fireEvent.input(search, { target: { value: 'stale data' } });
    expect(screen.getByText('mail-gateway-edge')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-core')).toBeNull();

    fireEvent.input(search, { target: { value: '-503' } });
    expect(screen.getByText('mail-gateway-core')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-edge')).toBeNull();

    fireEvent.input(search, { target: { value: '-mx-ident-02' } });
    expect(screen.getByText('mail-gateway-edge')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-core')).toBeNull();
  });

  it('names up to three stale Mail Gateways longest silence first, ignores linked agent timestamps, and ticks live', () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-05T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const oldestWithOnlineAgent: Resource = {
        ...makeGateway({
          id: 'pmg-eu',
          name: 'mail-gateway-eu',
          instanceId: 'pmg-eu',
          pmgSourceStatus: 'stale',
        }),
        lastSeen: now - 10_000,
        sourceStatus: {
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
          pmg: { status: 'stale', lastSeen: new Date(now - 3 * 3_600_000).toISOString() },
        },
      };
      const secondOldest: Resource = {
        ...makeGateway({
          id: 'pmg-us',
          name: 'mail-gateway-us',
          instanceId: 'pmg-us',
          pmgSourceStatus: 'error',
          pmgSourceError: '503 Service Unavailable',
        }),
        sourceStatus: {
          pmg: {
            status: 'error',
            error: '503 Service Unavailable',
            lastSeen: new Date(now - 50 * 60_000).toISOString(),
          },
        },
      };
      const thirdOldest: Resource = {
        ...makeGateway({
          id: 'pmg-ap',
          name: 'mail-gateway-ap',
          instanceId: 'pmg-ap',
          pmgSourceStatus: 'stale',
        }),
        sourceStatus: {
          pmg: { status: 'stale', lastSeen: new Date(now - 20 * 60_000).toISOString() },
        },
      };
      const fourthReportedAgeOnly: Resource = {
        ...makeGateway({
          id: 'pmg-dr',
          name: 'mail-gateway-dr',
          instanceId: 'pmg-dr',
          pmgSourceStatus: 'stale',
          health: {
            verdict: 'stale',
            reasons: [{ code: 'telemetry_stale', detail: '16m' }],
          },
        }),
        sourceStatus: {
          pmg: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      };
      const fresh: Resource = {
        ...makeGateway({
          id: 'pmg-live',
          name: 'mail-gateway-live',
          instanceId: 'pmg-live',
          pmgSourceStatus: 'online',
        }),
        sourceStatus: {
          pmg: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
        },
      };

      render(() => (
        <ProxmoxMailGatewayTable
          resources={[
            fresh,
            fourthReportedAgeOnly,
            thirdOldest,
            oldestWithOnlineAgent,
            secondOldest,
          ]}
          emptyTitle="No gateways"
          emptyDescription="No gateways"
        />
      ));

      const detail = screen.getByTestId('proxmox-mail-gateway-stale-notice-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last Mail Gateway reading: mail-gateway-eu 3 hours ago, mail-gateway-ap 20 mins ago and mail-gateway-dr (no report for 16m).',
      );
      // mail-gateway-us failed its poll, so it is named under its own notice.
      const collectionDetail = screen.getByTestId('proxmox-mail-gateway-collection-notice-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent(
        'Last Mail Gateway reading: mail-gateway-us 50 mins ago.',
      );
      expect(screen.getByText('Readings stale · 3h')).toBeInTheDocument();
      expect(screen.getByText('Readings stale · 50m')).toBeInTheDocument();
      expect(screen.getByText('Readings stale · 20m')).toBeInTheDocument();
      expect(screen.getByText('Readings stale · 16m')).toBeInTheDocument();

      // Expand mail-gateway-us drawer so its stale context ticks live with the row and banner.
      fireEvent.click(screen.getByRole('button', { name: 'Expand details for mail-gateway-us' }));
      expect(screen.getByTestId('pmg-drawer-degradation-context')).toHaveTextContent(
        'PMG collection error: 503 Service Unavailable (last report 50m ago).',
      );

      // Search narrowing to mail-gateway-dr shows its reportedAge fallback and ignores Go zero-time.
      const search = screen.getByPlaceholderText('Search Mail Gateways');
      fireEvent.input(search, { target: { value: 'mail-gateway-dr' } });
      expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mail-gateway-dr (no report for 16m).',
      );
      expect(screen.queryByTestId('proxmox-mail-gateway-collection-notice')).toBeNull();
      expect(screen.getByText('Readings stale · 16m')).toBeInTheDocument();

      // Clear search and advance the shared relative-time clock by 61 minutes.
      fireEvent.input(search, { target: { value: '' } });
      vi.advanceTimersByTime(61 * 60_000);
      expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mail-gateway-eu 4 hours ago, mail-gateway-ap 1 hour ago and mail-gateway-dr (no report for 16m).',
      );
      expect(screen.getByTestId('proxmox-mail-gateway-collection-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mail-gateway-us 1 hour ago.',
      );
      expect(screen.getByText('Readings stale · 4h')).toBeInTheDocument();
      expect(screen.getAllByText('Readings stale · 1h')).toHaveLength(2);
      expect(screen.getByText('Readings stale · 16m')).toBeInTheDocument();
      expect(screen.getByTestId('pmg-drawer-degradation-context')).toHaveTextContent(
        'PMG collection error: 503 Service Unavailable (last report 1h ago).',
      );
    } finally {
      vi.useRealTimers();
    }
  });
  it('separates failed PMG polls from silent ones, tells same-named gateways apart by host, and clears each notice independently', () => {
    vi.useFakeTimers();
    const now = Date.parse('2026-12-10T12:00:00Z');
    vi.setSystemTime(now);
    try {
      const withHost = (resource: Resource, hostname: string): Resource =>
        ({ ...resource, pmg: { ...resource.pmg, hostname } }) as Resource;
      const failedEast = withHost(
        {
          ...makeGateway({ id: 'pmg-east', name: 'mx', instanceId: 'pmg-east' }),
          sourceStatus: {
            pmg: { status: 'unauthorized', lastSeen: new Date(now - 3 * 3_600_000).toISOString() },
          },
        } as Resource,
        'mx.east.example',
      );
      const staleWest = withHost(
        {
          ...makeGateway({ id: 'pmg-west', name: 'mx', instanceId: 'pmg-west' }),
          sourceStatus: {
            pmg: { status: 'stale', lastSeen: new Date(now - 45 * 60_000).toISOString() },
          },
        } as Resource,
        'mx.west.example',
      );
      const live = withHost(
        {
          ...makeGateway({ id: 'pmg-live', name: 'mx-live', instanceId: 'pmg-live' }),
          sourceStatus: {
            pmg: { status: 'online', lastSeen: new Date(now - 10_000).toISOString() },
          },
        } as Resource,
        'mx.live.example',
      );
      const [resources, setResources] = createSignal<Resource[]>([failedEast, staleWest, live]);

      render(() => (
        <ProxmoxMailGatewayTable
          resources={resources()}
          emptyTitle="No gateways"
          emptyDescription="No gateways"
        />
      ));

      expect(screen.getByTestId('proxmox-mail-gateway-collection-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mx (mx.east.example) 3 hours ago.',
      );
      expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mx (mx.west.example) 45 mins ago.',
      );

      // Filtering to the healthy gateway clears both notices; All restores them.
      fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
      expect(screen.queryByTestId('proxmox-mail-gateway-collection-notice')).toBeNull();
      expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'All, 3' }));

      // Search for the failed gateway's host keeps only its notice, and with
      // one namesake displayed the host suffix is no longer needed.
      const search = screen.getByPlaceholderText('Search Mail Gateways');
      fireEvent.input(search, { target: { value: 'authentication failed' } });
      expect(screen.getByTestId('proxmox-mail-gateway-collection-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mx 3 hours ago.',
      );
      expect(screen.queryByTestId('proxmox-mail-gateway-stale-notice')).toBeNull();
      fireEvent.input(search, { target: { value: '' } });

      // The failed gateway recovering clears only the failure notice.
      setResources([
        {
          ...failedEast,
          sourceStatus: { pmg: { status: 'online', lastSeen: new Date(now).toISOString() } },
        } as Resource,
        staleWest,
        live,
      ]);
      expect(screen.queryByTestId('proxmox-mail-gateway-collection-notice')).toBeNull();
      expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).toHaveTextContent(
        'Last Mail Gateway reading: mx 45 mins ago.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained metric cells on stale Mail Gateway rows, classifies pending PMG errors as collection failures, and ignores unrelated source errors', () => {
    const staleGw = makeGateway({
      id: 'pmg-dim-stale',
      name: 'mx-stale',
      instanceId: 'pmg-dim-stale',
      pmgSourceStatus: 'stale',
    });
    const pendingErrorGw = makeGateway({
      id: 'pmg-pending-err',
      name: 'mx-pending-err',
      instanceId: 'pmg-pending-err',
      pmgSourceStatus: 'pending',
      pmgSourceError: 'TLS certificate expired',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '8m' }] },
    });
    const unrelatedAgentErrGw: Resource = {
      ...makeGateway({
        id: 'pmg-agent-err',
        name: 'mx-fresh-agent-err',
        instanceId: 'pmg-agent-err',
      }),
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '30m' }] },
      sourceStatus: {
        agent: { status: 'error', error: 'agent offline' },
      },
    };

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[staleGw, pendingErrorGw, unrelatedAgentErrGw]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    expect(screen.getByTestId('proxmox-mail-gateway-collection-notice-detail')).toHaveTextContent(
      'mx-pending-err',
    );
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).toHaveTextContent(
      'mx-stale',
    );
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice-detail')).not.toHaveTextContent(
      'mx-fresh-agent-err',
    );

    const staleCells = screen.getByText('mx-stale').closest('tr')!.querySelectorAll('td');
    // Instance and Version stay crisp; Nodes, Uptime, Mail in, Spam, Virus, Quarantine, Queue, Deferred dim.
    expect(staleCells[0].className).not.toContain('last-known-reading');
    expect(staleCells[1].className).not.toContain('last-known-reading');
    for (let idx = 2; idx < staleCells.length; idx++) {
      expect(staleCells[idx].className).toContain('last-known-reading');
    }

    const freshCells = screen.getByText('mx-fresh-agent-err').closest('tr')!.querySelectorAll('td');
    for (let idx = 0; idx < freshCells.length; idx++) {
      expect(freshCells[idx].className).not.toContain('last-known-reading');
    }
  });
});
