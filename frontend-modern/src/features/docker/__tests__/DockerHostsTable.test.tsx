import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';

import type { Alert, Disk } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { MetricDisplayThresholds } from '@/utils/metricThresholds';
import { markSystemSettingsLoadedWithDefaults } from '@/stores/systemSettings';
import { temperatureStore } from '@/utils/temperature';
import { DockerHostsTable } from '../DockerHostsTable';

const formatThresholds = (thresholds?: MetricDisplayThresholds | null): string =>
  thresholds ? `${thresholds.warning}/${thresholds.critical}` : '';

// Row bars must color from the alert-configured thresholds, not the
// hardcoded METRIC_THRESHOLDS display defaults (memory 75/85), so a host
// with a raised memory override stops showing red below its alert point.
const getMetricThresholdsMock = vi.hoisted(() =>
  vi.fn((_scope: string, metric: string) =>
    metric === 'memory' ? { warning: 90, critical: 95 } : { warning: 80, critical: 85 },
  ),
);
const updateDockerHostMetadataMock = vi.hoisted(() =>
  vi.fn(async (_runtimeId: string, metadata: { customUrl?: string }) => metadata),
);

vi.mock('@/components/shared/responsive', () => ({
  ResponsiveMetricCell: (props: {
    type: string;
    isRunning?: boolean;
    resourceId?: string;
    thresholds?: MetricDisplayThresholds | null;
  }) => (
    <div
      data-testid={`responsive-${props.type}-metric`}
      data-resource-id={props.resourceId ?? ''}
      data-running={String(props.isRunning)}
      data-thresholds={formatThresholds(props.thresholds)}
    />
  ),
}));

const activeAlertsMock = vi.hoisted(() => ({}) as Record<string, Alert>);

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ activeAlerts: activeAlertsMock }),
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: getMetricThresholdsMock,
  }),
}));
vi.mock('@/api/dockerHostMetadata', () => ({
  DockerHostMetadataAPI: {
    getMetadata: vi.fn(async () => ({})),
    updateMetadata: updateDockerHostMetadataMock,
  },
}));

vi.mock('@/components/Workloads/StackedMemoryBar', () => ({
  StackedMemoryBar: (props: {
    used: number;
    total: number;
    unavailable?: boolean;
    percentOnly?: number;
    thresholds?: MetricDisplayThresholds | null;
  }) => (
    <div
      data-testid="stacked-memory-bar"
      data-used={String(props.used)}
      data-total={String(props.total)}
      data-unavailable={String(props.unavailable === true)}
      data-percent-only={String(props.percentOnly ?? '')}
      data-thresholds={formatThresholds(props.thresholds)}
    />
  ),
}));

vi.mock('@/components/Workloads/StackedDiskBar', () => ({
  StackedDiskBar: (props: {
    disks?: Disk[];
    aggregateDisk?: Disk;
    mode?: string;
    thresholds?: MetricDisplayThresholds | null;
  }) => (
    <div
      data-testid="stacked-disk-bar"
      data-mode={props.mode ?? ''}
      data-disks={String(props.disks?.length ?? 0)}
      data-aggregate-usage={String(props.aggregateDisk?.usage ?? '')}
      data-thresholds={formatThresholds(props.thresholds)}
    />
  ),
}));

const makeDockerHost = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'agent:docker-01',
  name: 'docker-01',
  displayName: 'docker-01',
  platformId: 'homelab',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'degraded',
  type: 'agent',
  lastSeen: 1_700_000_000_000,
  cpu: { current: 42 },
  memory: { total: 8_000, used: 3_200, free: 4_800, current: 40 },
  disk: { total: 20_000, used: 12_500, free: 7_500, current: 62.5 },
  agent: {
    disks: [
      { device: '/dev/sda1', mountpoint: '/', total: 10_000, used: 6_000, free: 4_000 },
      {
        device: '/dev/sdb1',
        mountpoint: '/var/lib/docker',
        total: 10_000,
        used: 6_500,
        free: 3_500,
      },
    ],
  },
  docker: {
    runtimeVersion: '27.5.1',
    containerCount: 12,
  } as NonNullable<Resource['docker']> & { runtimeVersion?: string; containerCount?: number },
  ...overrides,
});

afterEach(() => {
  cleanup();
  temperatureStore.setUnit('celsius');
  vi.clearAllMocks();
  for (const key of Object.keys(activeAlertsMock)) delete activeAlertsMock[key];
});

describe('DockerHostsTable', () => {
  it('updates the host temperature when the display preference changes without changing readings', async () => {
    temperatureStore.setUnit('celsius');
    const host = makeDockerHost({ temperature: 40 });
    render(() => (
      <DockerHostsTable
        resources={[host]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('40.0°C')).toBeInTheDocument();
    temperatureStore.setUnit('fahrenheit');
    expect(await screen.findByText('104.0°F')).toBeInTheDocument();
    expect(screen.queryByText('40.0°C')).not.toBeInTheDocument();
    expect(host.temperature).toBe(40);
    expect(localStorage.getItem('temperatureUnit')).toBe('fahrenheit');
    temperatureStore.setUnit('celsius');
    expect(await screen.findByText('40.0°C')).toBeInTheDocument();
  });

  it('keeps phone host columns within 100 percent width without overflowing or wrapping metadata', () => {
    const { container, unmount } = render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const hostHtml = container.innerHTML;
    expect(hostHtml).toContain('platform-table-mobile-w-30');
    expect(hostHtml).toContain('platform-table-narrow-hidden');
    expect(hostHtml).not.toContain('min-[360px]:w-[16%]');
    expect(hostHtml).not.toContain('max-[359px]:hidden');
    unmount();

    const { container: containerScopeDom } = render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        containerScope={{
          sectionId: 'containers',
          isSelected: () => false,
          onShow: () => undefined,
        }}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));
    expect(containerScopeDom.innerHTML).toContain('platform-table-mobile-w-38');
  });

  it('renders Docker hosts with a single-line Version column and shared metric bars', () => {
    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Docker hosts')).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Version' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'System' })).toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: 'Swarm role' })).not.toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: 'Runtime' })).not.toBeInTheDocument();
    expect(screen.getByText('27.5.1')).toBeInTheDocument();
    expect(screen.queryByText('Docker')).not.toBeInTheDocument();
    expect(screen.getByTestId('responsive-cpu-metric')).toHaveAttribute('data-running', 'true');
    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-used', '3200');
    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-total', '8000');
    expect(screen.getByTestId('stacked-disk-bar')).toHaveAttribute('data-mode', 'vertical-bars');
    expect(screen.getByTestId('stacked-disk-bar')).toHaveAttribute('data-disks', '2');
  });

  it('marks a host that stopped reporting instead of showing its last metrics as live', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '1h' }] },
          }),
          makeDockerHost({ id: 'agent:docker-02', name: 'docker-02', displayName: 'docker-02' }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const stale = document.querySelectorAll('[data-docker-host-stale]');
    expect(stale).toHaveLength(1);
    expect(stale[0].querySelector('.sr-only')).toHaveTextContent('No report for 1h');
    expect(stale[0]).toHaveTextContent('1h');
    const staleRow = document.querySelector('[data-docker-host-row="agent:docker-01"]')!;
    const liveRow = document.querySelector('[data-docker-host-row="agent:docker-02"]')!;
    expect(staleRow.querySelectorAll('td.opacity-50')).toHaveLength(3);
    expect(liveRow.querySelectorAll('td.opacity-50')).toHaveLength(0);
  });

  it('still says a host is silent when an alert outranks the stale verdict', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            health: {
              verdict: 'critical',
              reasons: [
                { code: 'critical_alert', detail: 'docker-host-offline' },
                { code: 'telemetry_stale', detail: '1h' },
              ],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(document.querySelector('[data-docker-host-stale] .sr-only')).toHaveTextContent(
      'No report for 1h',
    );
  });

  it("drops an offline host's retained temperature with its other readings", () => {
    // A Docker host past its reporting lease is offline, and its last
    // temperature is no more current than its last CPU, memory and disk.
    const { container } = render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            status: 'offline',
            temperature: 51,
            health: {
              verdict: 'critical',
              reasons: [
                { code: 'offline', detail: '' },
                { code: 'telemetry_stale', detail: '9m' },
              ],
            },
          }),
          makeDockerHost({
            id: 'agent:docker-02',
            name: 'docker-02',
            displayName: 'docker-02',
            temperature: 51,
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const headers = Array.from(container.querySelectorAll('thead th')).map((th) =>
      (th.textContent ?? '').trim(),
    );
    const tempIndex = headers.findIndex((header) => header.startsWith('Temp'));
    expect(tempIndex).toBeGreaterThan(-1);
    const temp = (id: string) =>
      (
        container.querySelectorAll(`[data-docker-host-row="${id}"] td`)[tempIndex]?.textContent ??
        ''
      ).trim();
    expect(temp('agent:docker-01')).toBe('—');
    expect(temp('agent:docker-02')).toBe('51.0°C');
    const offlineRow = container.querySelector('[data-docker-host-row="agent:docker-01"]')!;
    expect(within(offlineRow as HTMLElement).queryAllByTestId('stacked-memory-bar')).toHaveLength(
      0,
    );
    expect(offlineRow.querySelector('[data-docker-host-stale] .sr-only')).toHaveTextContent(
      'No report for 9m',
    );
  });

  it('tints a host row for the Docker alerts its drawer lists, not by display name', () => {
    // Docker alerts are keyed on the Docker host id and carry the hostname
    // as their node; neither is the row's id or its display name.
    const dockerAlert = (id: string, resourceId: string, level: Alert['level']): Alert => ({
      id,
      type: 'docker-service-health',
      level,
      resourceId,
      resourceName: id,
      node: 'ops-services-01',
      instance: '',
      message: id,
      value: 0,
      threshold: 0,
      startTime: '2026-10-06T10:00:00Z',
      acknowledged: false,
    });
    Object.assign(activeAlertsMock, {
      service: dockerAlert('service', 'docker:orion-2-mock/service/svc-backend-1', 'warning'),
      offline: dockerAlert('offline', 'docker:orion-20-mock', 'critical'),
    });
    const hostWithSource = (id: string, name: string, hostSourceId: string) =>
      makeDockerHost({
        id,
        name,
        displayName: name,
        docker: { hostSourceId, hostname: name.toLowerCase().replaceAll(' ', '-') },
      });

    render(() => (
      <DockerHostsTable
        resources={[
          hostWithSource('agent-aa22ff2b2bc3257d', 'Ops Services 01', 'orion-2-mock'),
          hostWithSource('agent-bb33', 'Ops Services 20', 'orion-20-mock'),
          hostWithSource('agent-cc44', 'Quiet Host', 'quiet-mock'),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const row = (id: string) => document.querySelector(`[data-docker-host-row="${id}"]`)!;
    expect(row('agent-aa22ff2b2bc3257d')).toHaveClass('bg-yellow-50');
    expect(row('agent-bb33')).toHaveClass('bg-red-50');
    expect(row('agent-bb33')).toHaveAttribute('data-workload-alert-accent', 'critical');
    expect(row('agent-cc44')).not.toHaveAttribute('data-workload-alert-accent');
    expect(row('agent-cc44')).not.toHaveClass('bg-yellow-50');
    expect(row('agent-cc44')).not.toHaveClass('bg-red-50');

    // The tinted row's drawer lists the same alert; the quiet host's lists none.
    fireEvent.click(row('agent-aa22ff2b2bc3257d').querySelector('button[aria-controls]')!);
    const attention = screen.getByTestId('drawer-attention-section');
    expect(within(attention).getAllByRole('listitem')).toHaveLength(1);
    expect(attention).toHaveTextContent('service');
    fireEvent.click(row('agent-cc44').querySelector('button[aria-controls]')!);
    expect(screen.queryByTestId('drawer-attention-section')).toBeNull();
  });

  it('counts a Swarm host with an unacknowledged alert under Attention, not Healthy', async () => {
    const hostAlert = (hostSourceId: string, acknowledged: boolean): Alert => ({
      id: hostSourceId,
      type: 'docker-service-health',
      level: 'warning',
      resourceId: `docker:${hostSourceId}/service/web`,
      resourceName: 'web',
      node: hostSourceId,
      instance: '',
      message: 'web has 1 of 2 replicas',
      value: 0,
      threshold: 0,
      startTime: '2026-10-06T10:00:00Z',
      acknowledged,
    });
    Object.assign(activeAlertsMock, {
      open: hostAlert('swarm-alerting', false),
      acknowledged: hostAlert('swarm-acknowledged', true),
    });
    const host = (name: string, status: Resource['status'] = 'online') =>
      makeDockerHost({ id: name, name, status, docker: { hostSourceId: name, hostname: name } });

    render(() => (
      <DockerHostsTable
        resources={[
          host('swarm-alerting'),
          host('swarm-acknowledged'),
          host('swarm-quiet'),
          host('swarm-down', 'offline'),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Swarm hosts"
        emptyDescription="No hosts"
        title="Swarm hosts"
      />
    ));

    const rowIds = () =>
      [...document.querySelectorAll('[data-docker-host-row]')].map((row) =>
        row.getAttribute('data-docker-host-row'),
      );
    const chip = (name: string) =>
      within(screen.getByRole('group', { name: 'Status' })).getByRole('button', { name });

    await fireEvent.click(chip('Healthy, 2'));
    expect(rowIds()).toEqual(['swarm-acknowledged', 'swarm-quiet']);
    await fireEvent.click(chip('Attention, 1'));
    expect(rowIds()).toEqual(['swarm-alerting']);
    await fireEvent.click(chip('Offline, 1'));
    expect(rowIds()).toEqual(['swarm-down']);
  });

  it('colors row metric bars from alert-configured thresholds, not display defaults', () => {
    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByTestId('responsive-cpu-metric')).toHaveAttribute('data-thresholds', '80/85');
    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-thresholds', '90/95');
    expect(screen.getByTestId('stacked-disk-bar')).toHaveAttribute('data-thresholds', '80/85');
    expect(getMetricThresholdsMock).toHaveBeenCalledWith(
      'agent',
      'memory',
      expect.arrayContaining(['agent:docker-01']),
    );
  });

  it('opens host details inline without route navigation or submit-style drawer controls', () => {
    window.history.pushState({}, '', '/docker/overview');

    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const hostRow = screen.getByText('docker-01').closest('tr');
    expect(hostRow).not.toBeNull();

    fireEvent.click(hostRow!);

    expect(hostRow).not.toHaveAttribute('aria-expanded');
    expect(hostRow?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByTestId('docker-host-drawer')).toBeInTheDocument();
    expect(window.location.pathname).toBe('/docker/overview');
    expect(window.location.search).toBe('');
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('type', 'button');
    expect(screen.getByRole('tab', { name: 'Manage' })).toHaveAttribute('type', 'button');
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
  });

  it('narrows the containers from a row click and keeps the drawer on the chevron', () => {
    window.history.pushState({}, '', '/docker/overview');
    const onShow = vi.fn();
    const [selectedId, setSelectedId] = createSignal<string | null>(null);

    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
        containerScope={{
          sectionId: 'docker-containers-section',
          isSelected: (host) => selectedId() === host.id,
          onShow,
        }}
      />
    ));

    const hostRow = screen.getByText('docker-01').closest('tr')!;
    const chevron = hostRow.querySelector('[data-row-action="true"]')!;
    // The row no longer opens the drawer, so phones keep the chevron.
    expect(chevron).not.toHaveClass('sr-only');

    fireEvent.click(hostRow);
    expect(onShow).toHaveBeenCalledWith(expect.objectContaining({ id: 'agent:docker-01' }));
    expect(screen.queryByTestId('docker-host-drawer')).toBeNull();

    const nameButton = screen.getByRole('button', { name: 'Show containers on docker-01' });
    expect(nameButton).toHaveAttribute('aria-controls', 'docker-containers-section');
    expect(nameButton).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(nameButton);
    expect(onShow).toHaveBeenCalledTimes(2);

    setSelectedId('agent:docker-01');
    expect(hostRow).toHaveAttribute('data-summary-row-active', 'true');
    expect(nameButton).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(chevron);
    expect(screen.getByTestId('docker-host-drawer')).toBeInTheDocument();
    expect(onShow).toHaveBeenCalledTimes(2);
  });

  it('keeps the plain host name and row-click drawer where nothing is scoped', () => {
    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost()]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        title="Swarm hosts"
      />
    ));

    expect(screen.queryByRole('button', { name: /^Show containers on/ })).toBeNull();
    const hostRow = screen.getByText('docker-01').closest('tr')!;
    expect(hostRow.querySelector('[data-row-action="true"]')).toHaveClass('sr-only');
    fireEvent.click(hostRow);
    expect(screen.getByTestId('docker-host-drawer')).toBeInTheDocument();
  });

  it('opens a saved Docker host web interface without toggling the row', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            customUrl: 'https://docker-01.example:9443',
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    const row = screen.getByText('docker-01').closest('tr')!;
    const link = screen.getByRole('link', { name: 'Open web interface for docker-01' });
    expect(link).toHaveAttribute('href', 'https://docker-01.example:9443');

    fireEvent.click(link);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByTestId('docker-host-drawer')).not.toBeInTheDocument();
  });

  it('edits the Docker host access URL in the drawer and updates the row link', async () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            docker: {
              runtimeVersion: '27.5.1',
              containerCount: 12,
              hostSourceId: 'runtime-stable-id',
            } as NonNullable<Resource['docker']>,
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    fireEvent.click(screen.getByText('docker-01').closest('tr')!);

    const drawer = screen.getByTestId('docker-host-drawer');
    fireEvent.click(within(drawer).getByRole('tab', { name: 'Manage' }));
    expect(within(drawer).getByText('Web Interface URL')).toBeInTheDocument();
    const input = within(drawer).getByPlaceholderText('https://198.51.100.100:8080');
    fireEvent.input(input, { target: { value: 'https://portainer.example:9443' } });
    fireEvent.click(within(drawer).getByRole('button', { name: 'Save' }));

    await vi.waitFor(() => {
      expect(updateDockerHostMetadataMock).toHaveBeenCalledWith('runtime-stable-id', {
        customUrl: 'https://portainer.example:9443',
      });
      // The row link and the drawer header's Open action follow the saved URL.
      const links = screen.getAllByRole('link', { name: 'Open web interface for docker-01' });
      expect(links).toHaveLength(2);
      for (const link of links) {
        expect(link).toHaveAttribute('href', 'https://portainer.example:9443');
      }
    });
  });

  it('keeps an attached availability check visible in the host detail', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            availability: {
              targetId: 'tower-api',
              address: '192.168.0.8',
              port: 8007,
              protocol: 'tcp',
              enabled: true,
              pollIntervalSeconds: 60,
              available: true,
              latencyMillis: 9,
              lastChecked: new Date().toISOString(),
              correlationState: 'attached',
            },
            availabilityChecks: [
              {
                targetId: 'tower-api',
                address: '192.168.0.8',
                port: 8007,
                protocol: 'tcp',
                enabled: true,
                pollIntervalSeconds: 60,
                available: true,
                latencyMillis: 9,
                lastChecked: new Date().toISOString(),
                correlationState: 'attached',
              },
              {
                targetId: 'tower-web',
                address: 'tower.example.test',
                protocol: 'https',
                path: '/health',
                enabled: true,
                pollIntervalSeconds: 60,
                available: true,
                latencyMillis: 14,
                lastChecked: new Date().toISOString(),
                correlationState: 'attached',
              },
            ],
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    fireEvent.click(screen.getByText('docker-01').closest('tr')!);

    const drawer = screen.getByTestId('docker-host-drawer');
    expect(within(drawer).getAllByTestId('availability-probe-status')).toHaveLength(2);
    expect(within(drawer).getByText('192.168.0.8:8007')).toBeInTheDocument();
    expect(within(drawer).getByText('tower.example.test/health')).toBeInTheDocument();
    expect(within(drawer).getAllByText('fresh')).toHaveLength(2);
  });

  it('colors drawer host temperatures from configured thresholds', () => {
    render(() => (
      <DockerHostsTable
        resources={[makeDockerHost({ temperature: 76 })]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    fireEvent.click(screen.getByText('docker-01').closest('tr')!);

    // The History strip repeats the reading when no chart can be drawn; the
    // threshold colour belongs to the Details row.
    const details = screen.getByTestId('docker-host-technical-details');
    expect(within(details).getByText('76°C').closest('td')).toHaveClass(
      'text-emerald-700',
      'dark:text-emerald-300',
    );
  });

  it('surfaces container update actions in the host drawer', () => {
    markSystemSettingsLoadedWithDefaults();
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            docker: {
              runtimeVersion: '27.5.1',
              containerCount: 12,
              hostSourceId: 'docker-01',
              updatesAvailableCount: 3,
            } as NonNullable<Resource['docker']>,
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    fireEvent.click(screen.getByText('docker-01').closest('tr')!);
    const drawer = screen.getByTestId('docker-host-drawer');
    fireEvent.click(within(drawer).getByRole('tab', { name: 'Manage' }));

    expect(within(drawer).getByRole('button', { name: 'Check updates' })).toBeInTheDocument();
    // Pulse has no bulk update to run, so the drawer points at the row's own.
    expect(within(drawer).queryByRole('button', { name: /Update all/ })).not.toBeInTheDocument();
    expect(within(drawer).getByTestId('docker-host-update-hint')).toHaveTextContent(
      'To update a container, select Update on its row in the Containers table.',
    );
  });

  it('identifies the host system separately from the container runtime', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            name: 'tower',
            agent: {
              hostProfile: 'unraid',
              osName: 'Unraid OS',
              osVersion: '6.12.10',
            },
          }),
          makeDockerHost({
            id: 'agent:qnap-01',
            name: 'qnap-01',
            agent: {
              platform: 'linux',
              osName: 'QuTS hero',
              osVersion: '5.2',
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getAllByText('Unraid 6.12.10').length).toBeGreaterThan(0);
    expect(screen.getAllByText('QNAP 5.2').length).toBeGreaterThan(0);
    expect(screen.queryByText('Docker / Podman')).not.toBeInTheDocument();
  });

  it('shows Swarm role only for hosts with active Swarm evidence', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            docker: {
              runtimeVersion: '27.5.1',
              containerCount: 12,
              swarm: {
                nodeId: 'node-1',
                nodeRole: 'manager',
                localState: 'active',
              },
            } as NonNullable<Resource['docker']> & {
              runtimeVersion?: string;
              containerCount?: number;
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByRole('columnheader', { name: 'Swarm role' })).toBeInTheDocument();
    expect(screen.getByText('Manager')).toBeInTheDocument();
  });

  it('does not show inactive standalone Swarm metadata as a host role', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            docker: {
              runtimeVersion: '27.5.1',
              containerCount: 12,
              swarm: {
                nodeRole: 'worker',
                localState: 'inactive',
                scope: 'node',
              },
            } as NonNullable<Resource['docker']> & {
              runtimeVersion?: string;
              containerCount?: number;
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.queryByRole('columnheader', { name: 'Swarm role' })).not.toBeInTheDocument();
    expect(screen.queryByText('Worker')).not.toBeInTheDocument();
  });

  it('uses percent-only memory and aggregate disk bars when capacity details are missing', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            status: 'online',
            memory: { current: 55 },
            disk: { current: 71 },
            agent: undefined,
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-total', '0');
    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-percent-only', '55');
    expect(screen.getByTestId('stacked-disk-bar')).toHaveAttribute('data-disks', '0');
    expect(screen.getByTestId('stacked-disk-bar')).toHaveAttribute('data-aggregate-usage', '71');
  });

  it('renders unavailable Docker memory honestly while retaining known capacity', () => {
    render(() => (
      <DockerHostsTable
        resources={[
          makeDockerHost({
            status: 'online',
            memory: undefined,
            agent: undefined,
            docker: {
              runtimeVersion: '27.5.1',
              containerCount: 12,
              memory: { total: 8_000, usageUnavailable: true },
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No Docker hosts"
        emptyDescription="No hosts"
        showToolbar={false}
      />
    ));

    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-total', '8000');
    expect(screen.getByTestId('stacked-memory-bar')).toHaveAttribute('data-unavailable', 'true');

    fireEvent.click(screen.getByText('docker-01').closest('tr')!);
    const drawer = screen.getByTestId('docker-host-drawer');
    expect(within(drawer).getByText('Unavailable')).toBeInTheDocument();
    expect(within(drawer).getByText('7.81 KB')).toBeInTheDocument();
  });

  it('colors live Docker host temperatures against node thresholds, holds open alert tone, and leaves stale readings uncolored', () => {
    getMetricThresholdsMock.mockImplementation((_scope: string, metric: string, ids?: unknown) => {
      if (metric === 'temperature' && Array.isArray(ids) && ids.includes('agent:docker-override')) {
        return { warning: 88, critical: 92 };
      }
      return metric === 'memory' ? { warning: 90, critical: 95 } : { warning: 80, critical: 85 };
    });
    activeAlertsMock['docker-cooling-temp'] = {
      id: 'docker-cooling-temp',
      type: 'temperature',
      level: 'critical',
      resourceId: 'agent:docker-cooling',
      resourceName: 'docker-cooling',
      node: 'docker-cooling',
      instance: 'docker',
      message: 'CPU temperature critical',
      value: 86,
      threshold: 85,
      startTime: new Date().toISOString(),
      acknowledged: false,
    };

    try {
      render(() => (
        <DockerHostsTable
          resources={[
            makeDockerHost({ id: 'agent:docker-hot', name: 'docker-hot', temperature: 86 }),
            makeDockerHost({
              id: 'agent:docker-override',
              name: 'docker-override',
              temperature: 86,
            }),
            makeDockerHost({ id: 'agent:docker-cooling', name: 'docker-cooling', temperature: 74 }),
            makeDockerHost({
              id: 'agent:docker-stale',
              name: 'docker-stale',
              temperature: 89,
              health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
              sourceStatus: {
                docker: {
                  status: 'stale',
                  lastSeen: new Date(Date.now() - 20 * 60_000).toISOString(),
                },
              },
            }),
          ]}
          emptyIcon={<span />}
          emptyTitle="No Docker hosts"
          emptyDescription="No hosts"
          showToolbar={false}
        />
      ));

      const rowTemp = (hostName: string, text: string) =>
        within(screen.getByText(hostName).closest('tr')!).getByText(text);

      expect(rowTemp('docker-hot', '86.0°C')).toHaveClass('text-red-700');
      expect(rowTemp('docker-override', '86.0°C')).toHaveClass('text-green-700');
      expect(rowTemp('docker-cooling', '74.0°C')).toHaveClass('text-red-700');
      expect(rowTemp('docker-stale', '89.0°C')).not.toHaveClass('text-red-700');
      expect(rowTemp('docker-stale', '89.0°C')).not.toHaveClass('text-green-700');
    } finally {
      delete activeAlertsMock['docker-cooling-temp'];
      getMetricThresholdsMock.mockReset();
      getMetricThresholdsMock.mockImplementation((_scope: string, metric: string) =>
        metric === 'memory' ? { warning: 90, critical: 95 } : { warning: 80, critical: 85 },
      );
    }
  });
});
