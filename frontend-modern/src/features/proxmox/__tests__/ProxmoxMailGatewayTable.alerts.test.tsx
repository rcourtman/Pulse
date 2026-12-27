import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { beforeAll, afterEach, describe, expect, it, vi } from 'vitest';
import { LazyResourceDetailDrawer } from '@/components/Infrastructure/LazyResourceDetailDrawer';
import { LazyGuestDrawerHistory } from '@/components/Workloads/LazyGuestDrawerHistory';

beforeAll(async () => {
  await Promise.all([LazyResourceDetailDrawer.preload(), LazyGuestDrawerHistory.preload()]);
}, 30_000);

import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  ProxmoxMailGatewayTable,
  mailGatewayAlertColumn,
  resolveMailGatewayMailIn,
  resolveMailGatewayQuarantineTotal,
} from '../ProxmoxMailGatewayTable';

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

// The row opens the canonical resource drawer; its remote reads stay quiet.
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

const gateway = (id: string, name: string, instanceId: string): Resource =>
  ({
    id,
    type: 'pmg',
    name,
    displayName: name,
    platformType: 'proxmox-pmg',
    sourceType: 'api',
    status: 'online',
    lastSeen: Date.now(),
    canonicalIdentity: { primaryId: `agent:${instanceId}`, aliases: [instanceId, name] },
    // The backend points a gateway's metrics target at its PMG source id,
    // which is the id its alerts carry.
    metricsTarget: { resourceType: 'agent', resourceId: instanceId },
    pmg: { instanceId, nodeCount: 1, mailCountTotal: 10, queueTotal: 3, queueDeferred: 1 },
  }) as unknown as Resource;

describe('ProxmoxMailGatewayTable open alerts', () => {
  afterEach(() => {
    cleanup();
    for (const key of Object.keys(activeAlerts)) delete activeAlerts[key];
  });

  it('marks the alerting number on an online gateway, keyed by its instance id', async () => {
    activeAlerts['pmg-main::oldest'] = {
      id: 'pmg-main::oldest',
      type: 'message-age',
      level: 'warning',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      node: 'https://pmg.example:8006',
      message: 'PMG mail-gateway-eu has messages queued for 41 minutes (threshold: 30 minutes)',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[
          gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main'),
          gateway('pmg-unified-us', 'mail-gateway-us', 'pmg-edge'),
        ]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    // The row names its state; the queue number still carries the specific alert.
    const queue = document.querySelector('[data-mail-gateway-alert-column="queue"]');
    expect(queue?.getAttribute('title')).toContain('queued for 41 minutes');
    expect(queue?.className).toContain('text-amber-700');
    expect(queue?.querySelector('.sr-only')?.textContent).toContain('Message Age:');
    expect(document.querySelectorAll('[data-mail-gateway-alert-column]')).toHaveLength(1);
    const nameCell = screen.getByText('mail-gateway-eu').closest('td');
    expect(within(nameCell!).getByText('Needs attention')).toBeVisible();
    expect(nameCell?.querySelector('[data-mail-gateway-alert-summary]')).toHaveClass('sr-only');
    expect(nameCell).not.toHaveTextContent('Message Age');

    fireEvent.click(screen.getByRole('button', { name: /mail-gateway-eu/ }));
    // The row opens the gateway's resource drawer, whose Overview lists the
    // same alert the row marks.
    const attention = await screen.findByTestId('drawer-attention-section');
    expect(attention).toHaveTextContent(/queued for 41 minutes \(threshold: 30 minutes\)/);
    expect(attention).toBeVisible();
    expect(screen.queryByTestId('drawer-no-attention')).toBeNull();
    // The header dot repeats the row's verdict.
    const heading = screen.getByRole('heading', { level: 2, name: 'mail-gateway-eu' });
    expect(heading.parentElement?.querySelector('[aria-label="Needs attention"]')).not.toBeNull();
    expect(screen.getByRole('tab', { name: 'Mail' })).toBeInTheDocument();
    expect(screen.getAllByRole('heading', { level: 2 })).toHaveLength(1);
  });

  it('shows a counted zero for spam and virus instead of not reported', () => {
    // The API leaves spamIn and virusIn out when they are 0; mailStats, sent
    // whenever PMG's statistics were read, still carries the zeros.
    const quiet = gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main');
    Object.assign(quiet.pmg!, { mailStats: { countIn: 7, spamIn: 0, virusIn: 0 } });
    render(() => (
      <ProxmoxMailGatewayTable
        resources={[quiet, gateway('pmg-unified-us', 'mail-gateway-us', 'pmg-edge')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));
    const heads = screen.getAllByRole('columnheader').map((head) => head.textContent);
    const cell = (name: string, column: string) =>
      screen.getByText(name).closest('tr')!.querySelectorAll('td')[heads.indexOf(column)];
    expect(cell('mail-gateway-eu', 'Virus')).toHaveTextContent('0');
    expect(cell('mail-gateway-eu', 'Spam')).toHaveTextContent('0');
    // Without statistics the counts stay unknown.
    expect(cell('mail-gateway-us', 'Virus')).toHaveTextContent('—');
  });

  it('ignores acknowledged alerts', () => {
    activeAlerts['pmg-main::oldest'] = {
      id: 'pmg-main::oldest',
      type: 'message-age',
      level: 'warning',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      node: 'https://pmg.example:8006',
      message: 'queued',
      acknowledged: true,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    expect(document.querySelector('[data-mail-gateway-alert-column]')).toBeNull();
    expect(document.querySelector('[data-mail-gateway-alert-summary]')).toBeNull();
  });

  it("does not pin another gateway's node alert on a row that shares its node name", () => {
    activeAlerts['pmg-edge::node'] = {
      id: 'pmg-edge::node',
      type: 'message-age',
      level: 'warning',
      resourceId: 'pmg-edge',
      resourceName: 'mail-gateway-us',
      node: 'mail-gateway-eu',
      message: 'queued on edge',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    expect(document.querySelector('[data-mail-gateway-alert-column]')).toBeNull();
  });

  it('reads red for a critical open alert', () => {
    activeAlerts['pmg-main::queue'] = {
      id: 'pmg-main::queue',
      type: 'queue-total',
      level: 'critical',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      node: 'https://pmg.example:8006',
      message: 'Queue above critical',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const queue = document.querySelector('[data-mail-gateway-alert-column="queue"]');
    expect(queue?.className).toContain('text-red-700');
    const row = queue?.closest('tr');
    expect(row?.querySelector('[class*="bg-red"]')).not.toBeNull();
  });

  it('puts a deferred-queue alert on the Deferred number', () => {
    activeAlerts['pmg-main::deferred'] = {
      id: 'pmg-main::deferred',
      type: 'queue-deferred',
      level: 'warning',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      node: 'https://pmg.example:8006',
      message: 'Deferred queue above warning',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const deferred = document.querySelector('[data-mail-gateway-alert-column="deferred"]');
    expect(deferred?.getAttribute('title')).toBe('Deferred queue above warning');
    expect(document.querySelector('[data-mail-gateway-alert-column="queue"]')).toBeNull();
  });

  it('marks inbound spam anomalies on Spam but leaves outbound ones to the dot and drawer', () => {
    activeAlerts['pmg-main-anomaly-spamIn'] = {
      id: 'pmg-main-anomaly-spamIn',
      type: 'anomaly-spamIn',
      level: 'warning',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      message: 'Inbound spam is 4x its usual rate',
      acknowledged: false,
    } as unknown as Alert;
    activeAlerts['pmg-main-anomaly-spamOut'] = {
      id: 'pmg-main-anomaly-spamOut',
      type: 'anomaly-spamOut',
      level: 'warning',
      resourceId: 'pmg-main',
      resourceName: 'mail-gateway-eu',
      message: 'Outbound spam is 6x its usual rate',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main')]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    // jsdom renders the compact layout, where Spam is hidden, so the column
    // mapping itself is asserted below and the row keeps the full summary.
    expect(document.querySelector('[data-mail-gateway-alert-summary]')?.textContent).toContain(
      'Outbound spam',
    );
  });

  it('maps every mail gateway alert type to the number it is about', () => {
    expect(mailGatewayAlertColumn('queue-total')).toBe('queue');
    expect(mailGatewayAlertColumn('queue-depth')).toBe('queue');
    expect(mailGatewayAlertColumn('queue')).toBe('queue');
    expect(mailGatewayAlertColumn('queue-hold')).toBe('queue');
    expect(mailGatewayAlertColumn('message-age')).toBe('queue');
    expect(mailGatewayAlertColumn('queue-deferred')).toBe('deferred');
    expect(mailGatewayAlertColumn('quarantine-spam')).toBe('quarantine');
    expect(mailGatewayAlertColumn('quarantine-virus')).toBe('quarantine');
    expect(mailGatewayAlertColumn('anomaly-spamIn')).toBe('spam');
    expect(mailGatewayAlertColumn('anomaly-virusIn')).toBe('virus');
    // Outbound anomalies and offline have no column of their own.
    expect(mailGatewayAlertColumn('anomaly-spamOut')).toBeNull();
    expect(mailGatewayAlertColumn('anomaly-virusOut')).toBeNull();
    expect(mailGatewayAlertColumn('offline')).toBeNull();
  });
});

describe('ProxmoxMailGatewayTable metrics reconciliation and degradation context', () => {
  afterEach(() => {
    cleanup();
    for (const key of Object.keys(activeAlerts)) delete activeAlerts[key];
  });

  it('does not let a passing check count as fresh mail readings and restores Healthy after a poll', async () => {
    const quiet = {
      ...gateway('pmg-eu', 'mail-east', 'pmg-main'),
      sourceStatus: { pmg: { status: 'stale' }, availability: { status: 'online' } },
    } satisfies Resource;
    const peer = {
      ...gateway('pmg-west', 'mail-west', 'pmg-peer'),
      sourceStatus: { pmg: { status: 'online' }, availability: { status: 'stale' } },
    } satisfies Resource;
    const [resources, setResources] = createSignal([quiet, peer] as Resource[]);

    render(() => (
      <ProxmoxMailGatewayTable
        resources={resources()}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const east = within(screen.getByRole('row', { name: /mail-east/ }));
    expect(east.getByText('Readings stale')).toBeVisible();
    expect(east.getByTitle('Readings stale')).toHaveClass('bg-amber-500');
    expect(east.getByText('3', { exact: true })).toBeVisible();
    expect(east.getAllByRole('cell').at(-1)).toHaveTextContent('1');
    const west = within(screen.getByRole('row', { name: /mail-west/ }));
    expect(west.queryByText('Readings stale')).toBeNull();
    expect(west.getByTitle('Online')).toHaveClass('bg-emerald-500');

    fireEvent.click(screen.getByRole('button', { name: /details for mail-east/ }));
    expect(await screen.findByText('Showing the last poll.', { exact: false })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: /details for mail-east/ }));

    fireEvent.click(screen.getByRole('button', { name: 'Healthy, 1' }));
    expect(screen.queryByText('mail-east')).toBeNull();
    expect(screen.getByText('mail-west')).toBeVisible();

    setResources([
      {
        ...quiet,
        sourceStatus: { ...quiet.sourceStatus, pmg: { status: 'online' } },
        pmg: { ...quiet.pmg!, queueTotal: 19 },
      },
      peer,
    ]);
    expect(screen.getByRole('button', { name: 'Healthy, 2' })).toBeVisible();
    const recovered = within(screen.getByRole('row', { name: /mail-east/ }));
    expect(recovered.getByText('19', { exact: true })).toBeVisible();
    expect(recovered.queryByText('Readings stale')).toBeNull();
  });

  it('keeps a critical queue alert and an explicit offline state alongside stale readings', () => {
    const stale = { pmg: { status: 'stale' } };
    activeAlerts['pmg-main::deferred'] = {
      id: 'pmg-main::deferred',
      type: 'queue-deferred',
      level: 'critical',
      resourceId: 'pmg-main',
      resourceName: 'mail-east',
      message: 'Deferred queue above critical',
      acknowledged: false,
    } as unknown as Alert;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[
          { ...gateway('pmg-eu', 'mail-east', 'pmg-main'), sourceStatus: stale },
          {
            ...gateway('pmg-west', 'mail-west', 'pmg-peer'),
            status: 'offline',
            sourceStatus: stale,
          },
        ]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const east = within(screen.getByRole('row', { name: /mail-east/ }));
    expect(east.getByText('Readings stale')).toBeVisible();
    expect(east.getByText('Needs attention')).toBeVisible();
    expect(east.getAllByTitle('Deferred queue above critical')[0]).toHaveClass('bg-red-500');
    expect(east.getAllByTitle('Deferred queue above critical')[1]).toHaveTextContent('1');
    const west = within(screen.getByRole('row', { name: /mail-west/ }));
    expect(west.getByText('Offline')).toBeVisible();
    expect(west.getByText('Readings stale')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Offline, 1' }));
    expect(screen.queryByText('mail-east')).toBeNull();
    expect(screen.getByText('mail-west')).toBeVisible();
    expect(screen.getByText('Readings stale')).toBeVisible();
  });

  it('reconciles object quarantine totals and mailStats.countIn with the Mail tab', () => {
    const gw = {
      ...gateway('pmg-eu', 'mail-gateway-eu', 'pmg-main'),
      pmg: {
        instanceId: 'pmg-main',
        nodeCount: 2,
        mailCountTotal: 2745,
        mailStats: { countIn: 1660, countOut: 858, countTotal: 2745 },
        quarantine: { spam: 52, virus: 6, attachment: 7, blacklisted: 2 },
        queueTotal: 121,
        queueDeferred: 7,
      },
    } as unknown as Resource;

    expect(resolveMailGatewayMailIn(gw)).toBe(1660);
    expect(resolveMailGatewayQuarantineTotal(gw)).toBe(67);

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[gw]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const row = screen.getByText('mail-gateway-eu').closest('tr');
    expect(row).toHaveTextContent('1,660');
    expect(row).toHaveTextContent('67');
  });

  it('qualifies queue subtotals and distinguishes unreported readings from observed zeroes', () => {
    const base = gateway('pmg-eu', 'mail-east', 'pmg-main');
    const primary = { name: 'primary', status: 'online' };
    const replica = { name: 'replica', status: 'online' };
    const report = { active: 4, deferred: 2, hold: 0, incoming: 0, total: 6 };
    const empty = { active: 0, deferred: 0, hold: 0, incoming: 0, total: 0 };
    const projection = (nodes: Array<typeof primary & { queueStatus?: typeof report }>) => ({
      ...base,
      pmg: {
        ...base.pmg,
        nodes,
        // The wire projection omits zero aggregate values even for measured zeroes.
        queueTotal: nodes[0]?.queueStatus?.total || undefined,
        queueDeferred: nodes[0]?.queueStatus?.deferred || undefined,
      },
    });
    const [resource, setResource] = createSignal<Resource>(
      projection([{ ...primary, queueStatus: report }, replica]),
    );
    render(() => (
      <ProxmoxMailGatewayTable
        resources={[resource()]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const row = () => within(screen.getByRole('row', { name: /mail-east/ }));
    const counts = () =>
      row()
        .getAllByRole('cell')
        .slice(-2)
        .map((cell) => cell.textContent);
    expect(row().getByText('Queue: 1 of 2 nodes reported')).toBeVisible();
    expect(row().getByTitle('Online')).toBeVisible();
    expect(counts()).toEqual(['≥6', '≥2']);

    setResource(projection([primary, replica]));
    expect(row().getByText('Queue not reported')).toBeVisible();
    expect(counts()).toEqual(['—', '—']);

    setResource(
      projection([
        { ...primary, queueStatus: empty },
        { ...replica, queueStatus: empty },
      ]),
    );
    expect(row().queryByText(/nodes reported|Queue not reported/)).toBeNull();
    expect(counts()).toEqual(['0', '0']);
  });

  it('surfaces concrete degradation reasons in the drawer when degraded without active alerts', async () => {
    const degraded = {
      ...gateway('pmg-us', 'mail-gateway-us', 'pmg-edge'),
      status: 'degraded',
      pmg: {
        instanceId: 'pmg-edge',
        nodeCount: 2,
        connectionHealth: 'degraded',
        mailCountTotal: 1200,
        queueTotal: 121,
        queueDeferred: 7,
        queueHold: 1,
      },
    } as unknown as Resource;

    render(() => (
      <ProxmoxMailGatewayTable
        resources={[degraded]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /mail-gateway-us/ }));
    const context = await screen.findByTestId('pmg-drawer-degradation-context');
    expect(context).toHaveTextContent('Why degraded:');
    expect(context).toHaveTextContent('7 deferred');
  });

  it('offers toolbar Clear filters and empty-state Reset filters recovery', async () => {
    render(() => (
      <ProxmoxMailGatewayTable
        resources={[
          gateway('pmg-unified-eu', 'mail-gateway-eu', 'pmg-main'),
          gateway('pmg-unified-us', 'mail-gateway-us', 'pmg-edge'),
        ]}
        emptyTitle="No gateways"
        emptyDescription="No gateways"
      />
    ));

    const search = screen.getByPlaceholderText('Search Mail Gateways');
    await fireEvent.input(search, { target: { value: 'missing-gateway' } });
    expect(screen.getByText('No instances match current filters')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(screen.getByText('mail-gateway-eu')).toBeVisible();
    expect(screen.getByText('mail-gateway-us')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });
});
