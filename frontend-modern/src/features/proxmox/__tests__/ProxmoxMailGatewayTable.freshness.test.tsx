import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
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
    fireEvent.click(screen.getByRole('button', { name: 'Degraded, 1' }));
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

    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();
    expect(screen.getByText('Readings stale · 11m')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Healthy, 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Degraded, 1' })).toBeInTheDocument();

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
    expect(screen.getByTestId('proxmox-mail-gateway-stale-notice')).toBeVisible();

    fireEvent.input(search, { target: { value: 'mx-ident-02.corp.internal' } });
    expect(screen.getByText('mail-gateway-core')).toBeInTheDocument();
    expect(screen.queryByText('mail-gateway-edge')).toBeNull();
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
});
