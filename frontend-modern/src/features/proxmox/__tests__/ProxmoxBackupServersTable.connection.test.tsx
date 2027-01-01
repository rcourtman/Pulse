import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { LazyResourceDetailDrawer } from '@/components/Infrastructure/LazyResourceDetailDrawer';
import { StatusDot } from '@/components/shared/StatusDot';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { StatusIndicator, StatusIndicatorVariant } from '@/utils/status';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';
import { canonicalizeRealtimeResource } from '@/utils/resourceStateAdapters';
import { buildBackupServerRows, ProxmoxBackupServersTable } from '../ProxmoxBackupServersTable';

vi.mock('@/components/Infrastructure/ResourceDetailDrawer', () => ({
  ResourceDetailDrawer: (props: { statusIndicator?: StatusIndicator }) => (
    <section aria-label="Server details">
      <StatusDot
        variant={props.statusIndicator?.variant}
        ariaLabel={props.statusIndicator?.label}
      />
    </section>
  ),
}));

beforeAll(async () => {
  await LazyResourceDetailDrawer.preload();
});

afterEach(cleanup);

const server = (health?: string, status: Resource['status'] = 'online'): Resource => ({
  id: 'pbs-connection',
  type: 'pbs',
  name: 'pbs-connection',
  displayName: 'pbs-connection',
  status,
  platformId: 'pbs-connection',
  platformType: 'proxmox-pbs',
  sourceType: 'api',
  lastSeen: 1_794_614_400_000,
  pbs: {
    instanceId: 'pbs-connection',
    connectionHealth: health,
    datastores: [
      { name: 'production', total: 1000, used: 940, available: 60, status: 'available' },
    ],
  },
});

const transport = (resource: Resource, canonical: boolean) => {
  if (!canonical) return resource;
  const { pbs, ...base } = resource;
  return canonicalizeRealtimeResource({ ...base, platformData: { sources: ['pbs'], pbs } });
};

const usedCell = (container: HTMLElement) => {
  const table = container.querySelector('table')!;
  const index = Array.from(table.querySelectorAll('thead th')).findIndex(
    (head) => head.textContent === 'Used',
  );
  return table.querySelector('tbody tr:not([data-backup-server-group])')!.querySelectorAll('td')[
    index
  ] as HTMLElement;
};

const connection = (container: HTMLElement) =>
  within(container.querySelector('[data-backup-server-group]') as HTMLElement).getByRole('img');

const openServerStatus = () => {
  fireEvent.click(screen.getByRole('button', { name: 'Show server' }));
  return within(screen.getByRole('region', { name: 'Server details' })).getByRole('img');
};

const toneClass: Record<StatusIndicatorVariant, string> = {
  success: 'bg-emerald-500',
  danger: 'bg-red-500',
  warning: 'bg-amber-500',
  muted: 'bg-slate-400',
  info: 'bg-blue-500',
};

const withReadings = (resource: Resource, pbs: 'online' | 'stale', agent = 'online') =>
  transport(
    {
      ...resource,
      sourceStatus: {
        pbs: {
          status: pbs,
          lastSeen: pbs === 'stale' ? '2026-11-24T10:00:00Z' : '2026-11-24T12:00:00Z',
        },
        agent: { status: agent, lastSeen: '2026-11-24T12:00:00Z' },
      },
    },
    true,
  );

const forecastAlert: Alert = {
  id: 'fixture-forecast',
  type: 'usage',
  level: 'warning',
  resourceId: 'pbs-connection-production',
  resourceName: 'production',
  node: '',
  instance: 'pbs-connection',
  value: 40,
  threshold: 90,
  message: 'Storage projected to fill in 4 days',
  startTime: '2026-11-24T10:00:00Z',
  acknowledged: false,
  metadata: { forecastDaysToFull: 4.2, storagePolicyAliases: ['pbs-connection/production'] },
};

describe.each([false, true])('PBS connection presentation (canonical=%s)', (canonical) => {
  it.each(['healthy', 'ok', 'online', 'running', 'connected', ' ONLINE '])(
    'admits the successful %s state without calling its datastore unreachable',
    (health) => {
      const [row] = buildBackupServerRows([transport(server(health), canonical)]);
      expect(row.online).toBe(true);
      expect(row.connectionVariant).toBe('success');
      expect(row.connectionLabel).toBe(
        health.trim().charAt(0).toUpperCase() + health.trim().slice(1),
      );
    },
  );

  it.each([
    ['error', 'danger'],
    ['unhealthy', 'danger'],
    ['offline', 'danger'],
    ['down', 'danger'],
    ['stopped', 'danger'],
    ['disconnected', 'danger'],
    ['failed', 'danger'],
    ['unreachable', 'danger'],
    ['timeout', 'danger'],
    ['warning', 'warning'],
    ['degraded', 'warning'],
    ['unknown', 'muted'],
    ['future-provider-state', 'muted'],
  ] as const)('keeps explicit %s distinct from a retained online status', (health, variant) => {
    const [row] = buildBackupServerRows([transport(server(health), canonical)]);
    expect(row.online).toBe(false);
    expect(row.connectionVariant).toBe(variant);
  });

  it.each([
    ['online', 'success'],
    ['running', 'success'],
    ['offline', 'danger'],
    ['stopped', 'danger'],
    ['degraded', 'warning'],
    ['warning', 'warning'],
    ['unknown', 'muted'],
  ] as const)('uses %s only when specific connection evidence is absent', (status, variant) => {
    const [row] = buildBackupServerRows([transport(server(undefined, status), canonical)]);
    expect(row.connectionVariant).toBe(variant);
    expect(row.online).toBe(variant === 'success');
    expect(row.connectionLabel).toBe(status.charAt(0).toUpperCase() + status.slice(1));
  });
});

describe.each([390, 1200])('PBS connection rendering at %ipx', (width) => {
  it('qualifies retained PBS readings and forecasts without closing the drawer', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-24T12:00:00Z'));
    try {
      const resource = server('healthy', 'warning');
      resource.pbs!.datastores![0].used = 400;
      resource.pbs!.datastores![0].available = 600;
      const [snapshot, setSnapshot] = createSignal(withReadings(resource, 'online', 'stale'));
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[snapshot()]}
          layoutWidth={() => width}
          datastoreAlerts={() => [forecastAlert]}
        />
      ));
      const label = () => connection(container);
      expect(label()).toHaveAccessibleName('Healthy');
      const toggle = screen.getByRole('button', { name: /Expand details.*production/ });
      fireEvent.click(toggle);
      toggle.focus();
      const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
      const cell = usedCell(container);
      const forecast = () => container.querySelector('[data-backup-server-forecast]')!;

      setSnapshot(withReadings(resource, 'stale'));
      await vi.advanceTimersByTimeAsync(0);
      expect(screen.getByText('PBS data stale · 2h')).toBeVisible();
      expect(label()).toHaveAccessibleName('PBS data stale · 2h · Last status: Healthy');
      expect(label()).toHaveClass(toneClass.warning);
      expect(cell).toHaveTextContent('40.0%');
      expect(cell).toHaveTextContent('Last reading');
      expect(cell.querySelector('.bg-emerald-500')).toBeNull();
      expect(forecast()).toHaveTextContent('Full in ~4d');
      expect(forecast().closest('td')).toHaveTextContent(
        width < 520 ? 'Last forecast' : 'Last reading & forecast',
      );
      const staleSummary = 'Stale (2h). Capacity, forecasts and jobs are last reported values.';
      expect(selected).toHaveTextContent(staleSummary);
      expect(selected).toHaveTextContent('40.0% used');
      expect(selected).toHaveTextContent('Full in ~4 days');

      setSnapshot(withReadings(server('healthy'), 'online'));
      await vi.advanceTimersByTimeAsync(0);
      expect(screen.queryByText('PBS data stale · 2h')).toBeNull();
      expect(label()).toHaveAccessibleName('Healthy');
      expect(usedCell(container)).toBe(cell);
      expect(cell).toHaveTextContent('94.0%');
      expect(cell).not.toHaveTextContent('Last reading');
      expect(screen.getByRole('region', { name: 'Selected PBS datastore' })).toBe(selected);
      expect(selected).not.toHaveTextContent(staleSummary);
      expect(toggle).toHaveFocus();
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps a recorded failure separate from silence without promoting unread capacity', () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-24T12:00:00Z'));
    try {
      const resource = server('error', 'offline');
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[withReadings(resource, 'stale')]}
          layoutWidth={() => width}
          datastoreAlerts={() => [forecastAlert]}
        />
      ));
      expect(screen.getByText('PBS data stale · 2h')).toBeVisible();
      expect(screen.getByText('Error', { exact: true })).toBeVisible();
      expect(connection(container)).toHaveClass(toneClass.danger);
      expect(usedCell(container).textContent).toBe('Unavailable');
      expect(container.querySelector('[data-backup-server-forecast]')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('marks only retained job evidence as last reported and clears the cue when PBS resumes', async () => {
    const resource = server('healthy');
    resource.pbs!.datastores!.push({
      name: 'no-jobs',
      total: 1000,
      used: 400,
      available: 600,
      status: 'available',
    });
    resource.pbs!.jobHealthEvidence = [
      {
        id: 'verify-production',
        family: 'verify',
        store: 'production',
        enabled: true,
        confidence: 'config-last-run',
        posture: 'healthy',
      },
    ];
    const [snapshot, setSnapshot] = createSignal(withReadings(resource, 'online', 'stale'));
    render(() => <ProxmoxBackupServersTable servers={[snapshot()]} layoutWidth={() => width} />);
    const job = () => screen.getByText('OK', { exact: true });
    expect(job()).toBeVisible();
    expect(screen.queryByText('Last report')).toBeNull();

    setSnapshot(withReadings(resource, 'stale'));
    await waitFor(() => expect(screen.getByText('Last report')).toBeVisible());
    expect(job().closest('td')).toContainElement(screen.getByText('Last report'));
    const noJobs = screen.getByText('no-jobs').closest('tr')!;
    expect(within(noJobs).queryByText('Last report')).toBeNull();

    setSnapshot(withReadings(resource, 'online', 'stale'));
    await waitFor(() => expect(screen.queryByText('Last report')).toBeNull());
    expect(job()).toBeVisible();
  });

  it('keeps a known failed verify job and a separate datastore read failure visible', () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-24T12:00:00Z'));
    try {
      const resource = server('healthy', 'warning');
      resource.pbs!.datastores![0].status = 'unavailable';
      resource.pbs!.jobHealthEvidence = [
        {
          id: 'verify-production',
          family: 'verify',
          store: 'production',
          enabled: true,
          confidence: 'config-last-run',
          posture: 'critical',
        },
      ];
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[withReadings(resource, 'stale')]}
          layoutWidth={() => width}
        />
      ));
      expect(screen.getByText('PBS data stale · 2h')).toBeVisible();
      const failure = screen.getByText('Verify failed', { exact: true });
      expect(failure).toBeVisible();
      expect(failure.closest('td')).toContainElement(screen.getByText('Last report'));
      expect(connection(container)).toHaveClass(toneClass.danger);
      expect(usedCell(container).textContent).toBe('Unavailable');
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    ['online', 'success', '94.0%'],
    ['connected', 'success', '94.0%'],
    ['unknown', 'muted', 'Unknown'],
    ['future-provider-state', 'muted', 'Unknown'],
    ['degraded', 'warning', 'Unknown'],
    ['error', 'danger', 'Unavailable'],
  ] as const)(
    'shows %s consistently in the header, capacity and selected datastore',
    (health, variant, capacity) => {
      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[transport(server(health), true)]}
          layoutWidth={() => width}
        />
      ));
      expect(connection(container)).toHaveClass(toneClass[variant]);
      expect(usedCell(container)).toHaveTextContent(capacity);
      if (variant !== 'success') {
        expect(usedCell(container)).not.toHaveTextContent('%');
        expect(container.textContent).not.toContain('940 B');
      }
      if (variant !== 'danger') expect(container.textContent).not.toContain('Unreachable');
      fireEvent.click(screen.getByRole('button', { name: /Expand details.*production/ }));
      const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
      expect(within(selected).getByRole('img')).toHaveClass(toneClass[variant]);
      expect(selected).toHaveTextContent('on pbs-connection');
      expect(selected).toHaveTextContent(capacity);
      if (variant !== 'success') {
        expect(selected).toHaveTextContent('This does not mean the datastore is empty.');
      }
    },
  );

  it('updates the same open datastore through unknown, recovery, warning and failure', async () => {
    const [servers, setServers] = createSignal([transport(server('unknown'), true)]);
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={servers()} layoutWidth={() => width} />
    ));
    const toggle = screen.getByRole('button', { name: /Expand details.*production/ });
    fireEvent.click(toggle);
    toggle.focus();
    const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
    const cell = usedCell(container);
    for (const [health, variant, capacity] of [
      ['unknown', 'muted', 'Unknown'],
      ['connected', 'success', '94.0%'],
      ['degraded', 'warning', 'Unknown'],
      ['error', 'danger', 'Unavailable'],
      ['healthy', 'success', '94.0%'],
    ] as const) {
      setServers([transport(server(health), true)]);
      await waitFor(() => expect(connection(container)).toHaveClass(toneClass[variant]));
      expect(usedCell(container)).toBe(cell);
      expect(cell).toHaveTextContent(capacity);
      expect(screen.getByRole('region', { name: 'Selected PBS datastore' })).toBe(selected);
      expect(within(selected).getByRole('img')).toHaveClass(toneClass[variant]);
      expect(selected).toHaveTextContent(capacity);
      expect(toggle).toHaveFocus();
    }
  });

  it('does not turn explicit datastore failure into capacity when a connection alias succeeds', () => {
    const resource = server('connected');
    resource.pbs!.datastores![0].status = 'unavailable';
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[resource]} layoutWidth={() => width} />
    ));
    expect(connection(container)).toHaveClass(toneClass.warning);
    expect(connection(container)).toHaveAccessibleName(
      'PBS reachable · Capacity unavailable for 1 datastore',
    );
    expect(screen.getByText('Reachable', { exact: true })).toBeVisible();
    expect(usedCell(container)).toHaveTextContent('Unavailable');
    expect(usedCell(container)).not.toHaveTextContent('94.0%');
  });

  it('qualifies collection-errored PBS sources with age and error instead of rendering false green', async () => {
    const base = server('healthy', 'online');
    base.pbs!.datastores![0].used = 400;
    base.pbs!.datastores![0].available = 600;
    base.pbs!.jobHealthEvidence = [
      {
        id: 'verify-production',
        family: 'verify',
        store: 'production',
        enabled: true,
        confidence: 'config-last-run',
        posture: 'healthy',
      },
    ];
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-24T10:14:00Z'));
    try {
      const errored = transport(
        {
          ...base,
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
          sourceStatus: {
            pbs: {
              status: 'error',
              lastSeen: '2026-11-24T10:00:00Z',
              error: 'HTTP 503 Service Unavailable',
            },
            agent: { status: 'online', lastSeen: '2026-11-24T10:14:00Z' },
          },
        },
        true,
      );
      const [snapshot, setSnapshot] = createSignal(errored);
      const { container } = render(() => (
        <ProxmoxBackupServersTable servers={[snapshot()]} layoutWidth={() => width} />
      ));

      expect(screen.getByText('PBS collection failed · 14m')).toBeVisible();
      expect(connection(container)).toHaveClass(toneClass.warning);
      expect(connection(container)).toHaveAccessibleName(
        'PBS collection failed · 14m · Last status: Healthy',
      );
      expect(usedCell(container)).toHaveTextContent('40.0%');
      expect(usedCell(container)).toHaveTextContent('Last reading');
      expect(usedCell(container).querySelector('.bg-emerald-500')).toBeNull();
      expect(screen.getByText('Last report')).toBeVisible();

      fireEvent.click(screen.getByRole('button', { name: /Expand details.*production/ }));
      const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
      expect(within(selected).getByRole('img')).toHaveClass(toneClass.warning);
      expect(selected).toHaveTextContent(
        'The last PBS collection failed. Last PBS reading: 14m ago. Capacity, forecasts and jobs are last reported values. Last error: HTTP 503 Service Unavailable.',
      );
      const serverStatus = openServerStatus();
      expect(serverStatus).toHaveAccessibleName(
        'PBS collection failed · 14m · Last status: Healthy',
      );

      await vi.advanceTimersByTimeAsync(RELATIVE_TIME_TICK_MS * 2);
      expect(screen.getByText('PBS collection failed · 15m')).toBeVisible();
      expect(selected).toHaveTextContent('Last PBS reading: 15m ago.');
      expect(serverStatus).toHaveAccessibleName(
        'PBS collection failed · 15m · Last status: Healthy',
      );

      setSnapshot(
        transport(
          { ...base, sourceStatus: { pbs: { status: 'error', lastSeen: '0001-01-01T00:00:00Z' } } },
          true,
        ),
      );
      await vi.advanceTimersByTimeAsync(RELATIVE_TIME_TICK_MS * 2);
      expect(serverStatus).toHaveAccessibleName('PBS collection failed · Last status: Healthy');
      expect(selected).not.toHaveTextContent('Last PBS reading');

      setSnapshot(withReadings(base, 'online'));
      await vi.advanceTimersByTimeAsync(0);
      expect(serverStatus).toBeInTheDocument();
      expect(serverStatus).toHaveAccessibleName('Healthy');
      expect(serverStatus).toHaveClass(toneClass.success);
      expect(screen.queryByText(/PBS collection failed/)).toBeNull();
      expect(connection(container)).toHaveClass(toneClass.success);
      expect(screen.queryByText('Last report')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('preserves last-reported capacity, forecast, dedup and jobs when connectionHealth is stale', () => {
    const base = server('stale', 'degraded');
    base.pbs!.datastores![0].used = 400;
    base.pbs!.datastores![0].available = 600;
    base.pbs!.datastores![0].deduplicationFactor = 2.4;
    base.pbs!.jobHealthEvidence = [
      {
        id: 'verify-production',
        family: 'verify',
        store: 'production',
        enabled: true,
        confidence: 'config-last-run',
        posture: 'healthy',
      },
    ];
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse('2026-11-24T10:22:00Z'));
    try {
      const staleResource = transport(
        {
          ...base,
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '22m' }] },
          sourceStatus: {
            pbs: {
              status: 'stale',
              lastSeen: '2026-11-24T10:00:00Z',
              error: 'dial tcp 10.0.0.20:8007: i/o timeout',
            },
          },
        },
        true,
      );

      const { container } = render(() => (
        <ProxmoxBackupServersTable
          servers={[staleResource]}
          layoutWidth={() => width}
          datastoreAlerts={() => [forecastAlert]}
        />
      ));

      expect(screen.getByText('PBS data stale · 22m')).toBeVisible();
      expect(container.querySelector('[data-backup-server-connection]')).toBeNull();
      expect(connection(container)).toHaveClass(toneClass.warning);
      expect(connection(container)).toHaveAccessibleName('PBS data stale · 22m');
      expect(usedCell(container)).toHaveTextContent('40.0%');
      expect(usedCell(container)).not.toHaveTextContent('Unknown');
      expect(usedCell(container).querySelector('.bg-emerald-500')).toBeNull();
      expect(container.querySelector('[data-backup-server-forecast]')).toHaveTextContent(
        'Full in ~4d',
      );
      if (width >= 1200) {
        expect(container.textContent).toContain('2.4×');
        expect(screen.getByText('Last report')).toBeVisible();
      } else {
        expect(
          container.querySelector('[data-backup-server-forecast]')?.closest('td'),
        ).toHaveTextContent('Last forecast');
      }

      fireEvent.click(screen.getByRole('button', { name: /Expand details.*production/ }));
      const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
      expect(within(selected).getByRole('img')).toHaveClass(toneClass.warning);
      expect(within(selected).getByRole('img')).toHaveAccessibleName('PBS data stale · 22m');
      expect(selected).toHaveTextContent('40.0% used');
      expect(selected).toHaveTextContent(
        'Stale (22m). Capacity, forecasts and jobs are last reported values. Last error: dial tcp 10.0.0.20:8007: i/o timeout.',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps explicit datastore read failure unavailable even when connectionHealth is stale', () => {
    const resource = server('stale', 'degraded');
    resource.pbs!.datastores![0].status = 'unavailable';
    const { container } = render(() => (
      <ProxmoxBackupServersTable servers={[transport(resource, true)]} layoutWidth={() => width} />
    ));

    expect(screen.getByText('PBS data stale')).toBeVisible();
    expect(usedCell(container).textContent).toBe('Unavailable');
  });

  it('keeps the open server, datastore and group labels on the same live PBS reading', async () => {
    vi.useFakeTimers();
    const start = Date.parse('2026-12-05T12:00:00.000Z');
    vi.setSystemTime(start);
    try {
      const resource: Resource = {
        ...server('healthy', 'online'),
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '9m' }] },
        sourceStatus: {
          pbs: {
            status: 'stale',
            lastSeen: new Date(start - 42 * 60_000).toISOString(),
            error: 'HTTP 503 Service Unavailable',
          },
        },
      };
      const { container } = render(() => (
        <ProxmoxBackupServersTable servers={[resource]} layoutWidth={() => width} />
      ));

      expect(screen.getByText('PBS data stale · 42m')).toBeVisible();
      expect(connection(container)).toHaveAccessibleName(
        'PBS data stale · 42m · Last status: Healthy',
      );

      fireEvent.click(screen.getByRole('button', { name: /Expand details.*production/ }));
      const selected = screen.getByRole('region', { name: 'Selected PBS datastore' });
      expect(selected).toHaveTextContent(
        'Stale (42m). Capacity, forecasts and jobs are last reported values. Last error: HTTP 503 Service Unavailable.',
      );
      const serverStatus = openServerStatus();
      const datastoreStatus = within(selected).getByRole('img');
      expect(datastoreStatus).toHaveAccessibleName('PBS data stale · 42m · Last status: Healthy');
      expect(serverStatus).toHaveAccessibleName('PBS data stale · 42m · Last status: Healthy');

      await vi.advanceTimersByTimeAsync(RELATIVE_TIME_TICK_MS * 2);

      expect(screen.getByText('PBS data stale · 43m')).toBeVisible();
      expect(connection(container)).toHaveAccessibleName(
        'PBS data stale · 43m · Last status: Healthy',
      );
      expect(selected).toHaveTextContent(
        'Stale (43m). Capacity, forecasts and jobs are last reported values. Last error: HTTP 503 Service Unavailable.',
      );
      expect(datastoreStatus).toHaveAccessibleName('PBS data stale · 43m · Last status: Healthy');
      expect(serverStatus).toHaveAccessibleName('PBS data stale · 43m · Last status: Healthy');
    } finally {
      vi.useRealTimers();
    }
  });

  it('dims retained datastore metrics while PBS poll is stale and restores crisp rendering on recovery', async () => {
    const resource = server('healthy', 'online');
    resource.pbs!.datastores![0].deduplicationFactor = 2.4;
    resource.pbs!.jobHealthEvidence = [
      {
        id: 'verify-production',
        family: 'verify',
        store: 'production',
        enabled: true,
        confidence: 'config-last-run',
        posture: 'healthy',
      },
    ];
    const [snapshot, setSnapshot] = createSignal(withReadings(resource, 'stale'));
    render(() => <ProxmoxBackupServersTable servers={[snapshot()]} layoutWidth={() => width} />);

    const datastoreRow = screen.getByText('production').closest('tr')!;
    const pctElement = within(datastoreRow).getByText('94.0%');
    expect(pctElement.closest('.last-known-reading')).not.toBeNull();
    expect(
      within(datastoreRow).getByText('Last reading').closest('.last-known-reading'),
    ).toBeNull();
    expect(
      within(datastoreRow).getByText('OK', { exact: true }).closest('.last-known-reading'),
    ).not.toBeNull();
    expect(within(datastoreRow).getByText('Last report').closest('.last-known-reading')).toBeNull();
    if (width >= 1200) {
      expect(
        within(datastoreRow).getByText('0 listed').closest('.last-known-reading'),
      ).not.toBeNull();
      expect(within(datastoreRow).getByText('2.4×').closest('.last-known-reading')).not.toBeNull();
    }

    setSnapshot(withReadings(resource, 'online'));
    await waitFor(() => expect(within(datastoreRow).queryByText('Last reading')).toBeNull());
    expect(within(datastoreRow).queryByText('Last report')).toBeNull();
    expect(within(datastoreRow).getByText('94.0%').closest('.last-known-reading')).toBeNull();
    expect(
      within(datastoreRow).getByText('OK', { exact: true }).closest('.last-known-reading'),
    ).toBeNull();
  });
});
