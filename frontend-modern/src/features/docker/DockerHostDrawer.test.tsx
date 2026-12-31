import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { resetAIRuntimeState } from '@/stores/aiRuntimeState';
import type { Resource } from '@/types/resource';
import { DockerHostDrawer } from './DockerHostDrawer';

const wsActiveAlerts = vi.hoisted(() => ({}) as Record<string, unknown>);
const listActionAudits = vi.hoisted(() =>
  vi.fn(async (_options?: { resourceId?: string; limit?: number }) => ({
    audits: [] as unknown[],
    count: 0,
    available: false,
  })),
);

const temperatureThresholds = vi.hoisted(() => ({
  value: undefined as { warning: number; critical: number } | undefined,
}));

// The real alerts store, except that a test can pin the node temperature
// thresholds the way a user's alert settings would.
vi.mock('@/stores/alertsActivation', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/stores/alertsActivation')>();
  return {
    ...actual,
    useAlertsActivation: () => {
      const store = actual.useAlertsActivation();
      return {
        ...store,
        getMetricThresholds: (...args: Parameters<typeof store.getMetricThresholds>) =>
          args[1] === 'temperature' && temperatureThresholds.value
            ? temperatureThresholds.value
            : store.getMetricThresholds(...args),
      };
    },
  };
});

vi.mock('@/api/actionAudit', () => ({ ActionAuditAPI: { listActionAudits } }));
vi.mock('@/api/resourceOperatorState', () => ({
  getResourceOperatorState: vi.fn().mockResolvedValue(null),
  setResourceOperatorState: vi.fn(),
  clearResourceOperatorState: vi.fn(),
}));

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: wsActiveAlerts }),
}));

vi.mock('@/components/Workloads/GuestDrawerHistory', () => ({
  GuestDrawerHistory: (props: {
    target: { resourceType: string; resourceId: string };
    range: string;
    enabled?: boolean;
    liveReadingsAvailable?: boolean;
    onRangeChange?: (range: string) => void;
    alerts?: Record<string, unknown>;
    currentMetrics?: Record<string, number | undefined>;
  }) => (
    <div
      data-testid="docker-host-history"
      data-alert-metrics={Object.keys(props.alerts ?? {}).join(',')}
      data-live-metrics={props.currentMetrics ? 'shown' : 'withheld'}
      data-live-available={String(props.liveReadingsAvailable !== false)}
      data-target={props.target.resourceId}
      data-range={props.range}
      data-enabled={String(props.enabled)}
      data-range-picker={String(Boolean(props.onRangeChange))}
    />
  ),
  GuestDrawerHistoryRangeSelect: () => <select aria-label="History range" />,
}));

const host = (): Resource =>
  ({
    id: 'agent:docker-1',
    name: 'docker-1',
    displayName: 'Docker 1',
    type: 'agent',
    platformId: 'docker-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: Date.now(),
    discoveryTarget: {
      resourceType: 'agent',
      agentId: 'agent:docker-1',
      resourceId: 'agent:docker-1',
      hostname: 'docker-1',
    },
    docker: {
      hostSourceId: 'docker-source-1',
    },
  }) as Resource;

beforeEach(() => {
  resetAIRuntimeState();
});

afterEach(() => {
  cleanup();
  resetAIRuntimeState();
  vi.clearAllMocks();
  temperatureThresholds.value = undefined;
  for (const id of Object.keys(wsActiveAlerts)) delete wsActiveAlerts[id];
});

const openAlert = (id: string, resourceId: string, message: string, level = 'warning') => ({
  id,
  type: 'docker-service-health',
  level,
  resourceId,
  resourceName: resourceId,
  node: 'docker-1',
  instance: 'Docker',
  message,
  value: 0,
  threshold: 0,
  startTime: '2026-10-06T10:00:00Z',
  acknowledged: false,
});

describe('DockerHostDrawer open alerts', () => {
  it('lists the open alerts of the host and its containers under Needs attention', () => {
    // Docker alerts key on "docker:<host source id>" and nest containers and
    // services under it. Resources carry no embedded alert list.
    wsActiveAlerts.offline = openAlert(
      'offline',
      'docker:docker-source-1',
      "Docker host 'Docker 1' is offline",
      'critical',
    );
    wsActiveAlerts.service = openAlert(
      'service',
      'docker:docker-source-1/service/svc-1',
      'Service backend-sftp has 0/2 running tasks',
    );
    wsActiveAlerts.elsewhere = openAlert(
      'elsewhere',
      'docker:docker-source-10/service/svc-1',
      'Another host service is down',
    );

    render(() => <DockerHostDrawer host={host()} />);

    const section = screen.getByTestId('drawer-attention-section');
    expect(section).toHaveTextContent('2 active');
    expect(section).toHaveTextContent("Docker host 'Docker 1' is offline");
    expect(section).toHaveTextContent('Service backend-sftp has 0/2 running tasks');
    expect(section).not.toHaveTextContent('Another host service is down');
  });
});

describe('DockerHostDrawer history', () => {
  it("lists a container's memory alert but draws no trigger for it on the host's charts", async () => {
    wsActiveAlerts.container = {
      ...openAlert(
        'container',
        'docker:docker-source-1/abc123',
        'Container memory at 97%',
        'critical',
      ),
      type: 'memory',
      threshold: 85,
    };
    render(() => <DockerHostDrawer host={host()} />);
    expect(screen.getByTestId('drawer-attention-section')).toHaveTextContent(
      'Container memory at 97%',
    );
    expect(await screen.findByTestId('docker-host-history')).toHaveAttribute(
      'data-alert-metrics',
      '',
    );
  });

  it('charts history on Overview with its range picker, and pauses it behind Manage', async () => {
    render(() => <DockerHostDrawer host={host()} />);
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
    const history = await screen.findByTestId('docker-host-history');
    expect(history).toHaveAttribute('data-range', '24h');
    expect(history).toHaveAttribute('data-range-picker', 'false');
    expect(history).toHaveAttribute('data-enabled', 'true');
    const rangeSelect = screen.getByTestId('guest-history-range-control');
    expect(rangeSelect).toHaveValue('24h');
    fireEvent.change(rangeSelect, { target: { value: '7d' } });
    expect(history).toHaveAttribute('data-range', '7d');
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    expect(screen.getByTestId('docker-host-history')).toHaveAttribute('data-enabled', 'false');
    expect(screen.queryByTestId('guest-history-range-control')).toBeNull();
  });

  it('shows live readings for a reporting host', async () => {
    render(() => <DockerHostDrawer host={{ ...host(), temperature: 48 } as Resource} />);
    const history = await screen.findByTestId('docker-host-history');
    expect(history).toHaveAttribute('data-live-metrics', 'shown');
    expect(history).toHaveAttribute('data-live-available', 'true');
    expect(screen.queryByTestId('docker-host-drawer-readings-withheld')).toBeNull();
    expect(screen.queryByTestId('docker-stale-readings-notice')).toBeNull();
    expect(screen.getByTitle('Online')).toHaveClass('bg-emerald-500');
  });

  it("does not present an offline host's last readings as live", async () => {
    render(() => <DockerHostDrawer host={{ ...host(), status: 'offline' } as Resource} />);
    const history = await screen.findByTestId('docker-host-history');
    expect(history).toHaveAttribute('data-live-metrics', 'withheld');
    expect(history).toHaveAttribute('data-live-available', 'false');
    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'Docker host is offline. Showing its history only.',
    );
    expect(screen.getByTitle('Offline')).toHaveClass('bg-red-500');
  });

  it("does not present a stale host's last readings as live and qualifies the header", async () => {
    render(() => (
      <DockerHostDrawer
        host={
          {
            ...host(),
            health: {
              verdict: 'stale',
              reasons: [{ code: 'telemetry_stale', detail: '12m' }],
            },
          } as Resource
        }
      />
    ));
    const history = await screen.findByTestId('docker-host-history');
    expect(history).toHaveAttribute('data-live-metrics', 'withheld');
    expect(history).toHaveAttribute('data-live-available', 'false');
    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'No report for 12m. Showing its history only.',
    );
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'Stale data. No Docker report for 12m — showing the last values received.',
    );
    expect(screen.getByTitle('Stale data')).toHaveClass('bg-amber-500');
    expect(screen.queryByTitle('Online')).toBeNull();
  });

  it('qualifies Docker source collection errors and withholds live readings and stale usage', async () => {
    render(() => (
      <DockerHostDrawer
        host={
          {
            ...host(),
            memory: { current: 71, total: 8 * 1024 ** 3, used: 5.7 * 1024 ** 3 },
            disk: { current: 44, total: 100 * 1024 ** 3, used: 44 * 1024 ** 3 },
            temperature: 51,
            sourceStatus: {
              docker: {
                source: 'docker',
                status: 'error',
                error: 'dial unix /var/run/docker.sock: permission denied',
              },
            },
          } as Resource
        }
      />
    ));
    const history = await screen.findByTestId('docker-host-history');
    expect(history).toHaveAttribute('data-live-metrics', 'withheld');
    expect(history).toHaveAttribute('data-live-available', 'false');
    expect(screen.getByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'Docker collection error. Showing its history only.',
    );
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'Collection error. Docker collection error — showing the last report received. Last error: dial unix /var/run/docker.sock: permission denied',
    );
    expect(screen.getByTitle('Collection error')).toHaveClass('bg-amber-500');
    expect(screen.queryByTitle('Online')).toBeNull();
    const facts = screen.getByTestId('docker-host-drawer-facts');
    expect(facts).toHaveTextContent('8.00 GB RAM');
    expect(facts).not.toHaveTextContent('of 8.00 GB');
    expect(facts).toHaveTextContent('100 GB disk');
    expect(facts).not.toHaveTextContent('of 100 GB');
  });

  it('qualifies source-level agent staleness even when no history target is available', () => {
    render(() => (
      <DockerHostDrawer
        host={
          {
            ...host(),
            id: '',
            name: '',
            displayName: 'Unkeyed Host',
            sourceStatus: {
              agent: { source: 'agent', status: 'stale' },
            },
          } as Resource
        }
      />
    ));
    expect(screen.queryByTestId('docker-host-history')).toBeNull();
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'Stale data. Showing the last Docker report — no fresh update received recently.',
    );
    expect(screen.getByTitle('Stale data')).toHaveClass('bg-amber-500');
  });
});

describe('DockerHostDrawer header', () => {
  it('opens the saved web interface from the header without collapsing the drawer', () => {
    const onClose = vi.fn();
    render(() => (
      <DockerHostDrawer
        host={host()}
        onClose={onClose}
        customUrl="https://portainer.example:9443"
      />
    ));
    const open = screen.getByRole('link', { name: 'Open web interface for docker-1' });
    expect(open).toHaveAttribute('href', 'https://portainer.example:9443');
    expect(open).toHaveTextContent('Open');
    fireEvent.click(open);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows no Open action without a saved web interface', () => {
    render(() => <DockerHostDrawer host={host()} onClose={vi.fn()} />);
    expect(screen.queryByRole('link', { name: /Open web interface/ })).toBeNull();
  });
});

describe('DockerHostDrawer Manage', () => {
  it('orders operator state, container updates, name, web interface URL, then action history', async () => {
    listActionAudits.mockResolvedValueOnce({
      audits: [
        {
          id: 'audit-1',
          createdAt: '2026-10-20T10:00:00Z',
          updatedAt: '2026-10-20T10:01:00Z',
          state: 'completed',
          request: { capabilityName: 'docker.container.update', requestedBy: 'admin' },
          plan: { approvalPolicy: 'admin' },
        },
      ],
      count: 1,
      available: true,
    });
    render(() => <DockerHostDrawer host={host()} />);
    expect(listActionAudits).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));

    const manage = screen.getByTestId('docker-host-manage-tab');
    const operator = within(manage).getByRole('region', { name: 'Operator overrides' });
    const updates = within(manage).getByTestId('docker-host-management-actions');
    const name = within(manage).getByTestId('docker-host-name-field');
    const url = within(manage).getByText('Web Interface URL');
    const history = await within(manage).findByTestId('resource-action-history-section');
    expect(listActionAudits).toHaveBeenCalledWith({ resourceId: 'agent:docker-1', limit: 5 });
    const follows = (first: Element, second: Element) =>
      Boolean(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(operator, updates)).toBe(true);
    expect(follows(updates, name)).toBe(true);
    expect(follows(name, url)).toBe(true);
    expect(follows(url, history)).toBe(true);
  });

  it('leaves action history out where the server does not offer it', async () => {
    render(() => <DockerHostDrawer host={host()} />);
    fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    await vi.waitFor(() => expect(listActionAudits).toHaveBeenCalled());
    expect(screen.queryByTestId('resource-action-history-section')).toBeNull();
  });
});

describe('DockerHostDrawer typed-helper summary mode', () => {
  it('warns about reduced coverage and hides container update controls', async () => {
    const summaryHost = host();
    if (summaryHost.docker) {
      summaryHost.docker.collectionMode = 'typed-helper-summary';
    }

    render(() => <DockerHostDrawer host={summaryHost} />);

    expect(screen.getByText('Reduced container coverage')).toBeInTheDocument();
    expect(screen.getByText(/typed helper reports container summaries only/i)).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('tab', { name: 'Manage' }));
    expect(screen.queryByTestId('docker-host-management-actions')).toBeNull();
  });
});

describe('DockerHostDrawer inventory', () => {
  const inventoryHost = (overrides: Partial<Resource> = {}): Resource =>
    ({
      ...host(),
      memory: { current: 50, total: 8 * 1024 ** 3, used: 4 * 1024 ** 3 },
      disk: { current: 25, total: 100 * 1024 ** 3, used: 25 * 1024 ** 3 },
      docker: {
        hostSourceId: 'docker-source-1',
        runtime: 'docker',
        dockerVersion: '27.3.1',
        os: 'Debian GNU/Linux 12',
        kernelVersion: '6.1.0',
        updatesAvailableCount: 2,
      },
      ...overrides,
    }) as Resource;

  it('lifts what needs checking, states one facts line and keeps the rest under Details', () => {
    render(() => <DockerHostDrawer host={inventoryHost()} />);
    expect(screen.queryByTestId('drawer-attention-section')).toBeNull();
    expect(screen.queryByTestId('drawer-no-attention')).toBeNull();
    const lifted = screen.getByTestId('docker-host-drawer-exceptions');
    expect(within(lifted).getByText('Updates')).toBeInTheDocument();
    expect(within(lifted).getByText('2 available')).toBeInTheDocument();
    const facts = screen.getByTestId('docker-host-drawer-facts');
    // The row already states the engine version.
    expect(facts).not.toHaveTextContent('Docker 27.3.1');
    expect(facts).toHaveTextContent('Debian GNU/Linux 12');
    expect(facts).toHaveTextContent('4.00 GB of 8.00 GB RAM');
    expect(facts).toHaveTextContent('25.0 GB of 100 GB disk');
    const details = screen.getByTestId('docker-host-technical-details') as HTMLDetailsElement;
    expect(details.tagName).toBe('DETAILS');
    expect(details.open).toBe(false);
    expect(within(details).getByText('Kernel')).toBeInTheDocument();
    expect(within(details).queryByText('Updates')).toBeNull();
    // Values a reader copies or compares wrap instead of hiding behind an ellipsis.
    for (const value of ['6.1.0', 'Docker 27.3.1', 'Debian GNU/Linux 12', 'Direct API']) {
      const cell = within(details).getByText(value);
      expect(cell).toHaveClass('whitespace-normal');
      expect(cell).not.toHaveClass('truncate');
    }
  });

  it('colors the CPU temperature from the alert thresholds that apply to the host', () => {
    const reading = { ...inventoryHost(), temperature: 55 } as Resource;

    render(() => <DockerHostDrawer host={reading} />);
    const details = screen.getByTestId('docker-host-technical-details');
    expect(
      within(details)
        .getByText(/^55\s*°C$/)
        .closest('td')?.className ?? '',
    ).not.toContain('text-rose-700');
    cleanup();

    // Above the host's critical threshold the reading is lifted out of Details.
    temperatureThresholds.value = { warning: 40, critical: 50 };
    render(() => <DockerHostDrawer host={reading} />);
    expect(
      within(screen.getByTestId('docker-host-drawer-exceptions')).getByText(/^55\s*°C$/),
    ).toHaveClass('text-rose-700');
    cleanup();

    // A cooling reading holds the tone of an open unacknowledged host
    // temperature alert instead of showing green beside the alert banner.
    temperatureThresholds.value = { warning: 75, critical: 80 };
    wsActiveAlerts.temp = {
      ...openAlert(
        'temp',
        'docker:docker-source-1',
        'CPU temperature is 72°C (recovering)',
        'warning',
      ),
      type: 'temperature',
      value: 72,
      threshold: 80,
    };
    render(() => (
      <DockerHostDrawer
        host={inventoryHost({
          temperature: 72,
          docker: { ...inventoryHost().docker, updatesAvailableCount: 0 },
        })}
      />
    ));
    expect(
      within(screen.getByTestId('docker-host-drawer-exceptions')).getByText(/^72\s*°C$/),
    ).toHaveClass('text-amber-700');
    cleanup();

    // Once acknowledged, the cooling reading drops back to normal inside Details.
    wsActiveAlerts.temp = {
      ...(wsActiveAlerts.temp as Record<string, unknown>),
      acknowledged: true,
    };
    render(() => (
      <DockerHostDrawer
        host={inventoryHost({
          temperature: 72,
          docker: { ...inventoryHost().docker, updatesAvailableCount: 0 },
        })}
      />
    ));
    expect(screen.queryByTestId('docker-host-drawer-exceptions')).toBeNull();
  });

  it('lifts an offline host and states sizes, not used amounts that would read as live', () => {
    render(() => (
      <DockerHostDrawer
        host={inventoryHost({ status: 'offline', lastSeen: Date.now() - 600_000 })}
      />
    ));
    const lifted = screen.getByTestId('docker-host-drawer-exceptions');
    expect(within(lifted).getByText(/^Offline · last seen/)).toBeInTheDocument();
    const facts = screen.getByTestId('docker-host-drawer-facts');
    expect(facts).toHaveTextContent('8.00 GB RAM');
    expect(facts).not.toHaveTextContent('of 8.00 GB');
  });

  it('lifts non-offline danger states and renders unreported network directions as a dash', async () => {
    render(() => (
      <DockerHostDrawer
        host={inventoryHost({
          status: 'stopped',
          lastSeen: Date.now() - 600_000,
          network: { rxBytes: 125_000 } as Resource['network'],
        })}
      />
    ));
    const lifted = screen.getByTestId('docker-host-drawer-exceptions');
    expect(within(lifted).getByText(/^Stopped · last seen/)).toBeInTheDocument();
    expect(await screen.findByTestId('docker-host-drawer-readings-withheld')).toHaveTextContent(
      'Docker host is stopped. Showing its history only.',
    );
    const details = screen.getByTestId('docker-host-technical-details');
    expect(within(details).getByText('Network I/O')).toBeInTheDocument();
    expect(within(details).getByText(/\/ -$/)).toBeInTheDocument();
    expect(within(details).queryByText(/\/ 0 B\/s/)).toBeNull();
  });
});
