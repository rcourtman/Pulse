import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createOpenAlertRows, type AlertOverviewState } from '../useAlertOverviewState';
import type { AlertIncidentTimelineState } from '../useAlertIncidentTimelineState';
import { makeSystemAlert, SYSTEM_ALERT_TYPES } from '../__fixtures__/systemAlerts';
import { openAlertRows } from '../__fixtures__/openAlertRows';
import { eventBus } from '@/stores/events';
import { setOrgID } from '@/utils/apiClient';
import { temperatureStore } from '@/utils/temperature';

vi.mock('@solidjs/router', () => ({
  A: (props: any) => (
    <a href={props.href} title={props.title} class={props.class}>
      {props.children}
    </a>
  ),
}));
vi.mock('@/components/Alerts/InvestigateAlertButton', () => ({
  InvestigateAlertButton: () => <button>Investigate</button>,
}));
vi.mock('../ResourceMonitoringPolicyAction', () => ({
  ResourceMonitoringPolicyAction: (props: any) => (
    <button data-platform-type={props.platformType}>Resource monitoring policy</button>
  ),
}));
vi.mock('../AlertSnoozeAction', () => ({ AlertSnoozeAction: () => <button>Snooze</button> }));
import { AlertOverviewAlertCard } from '../AlertOverviewAlertCard';

const acknowledge = vi.fn();
const toggleTimeline = vi.fn();
const state = {
  ...createOpenAlertRows(),
  processingAlerts: () => new Set(),
  snoozeProcessingAlerts: () => new Set(),
  deliveryDiagnoses: () => ({}),
  handleAlertAcknowledgement: acknowledge,
} as unknown as AlertOverviewState;
const timelineState = {
  expandedIncidents: () => new Set(),
  toggleIncidentTimeline: toggleTimeline,
} as unknown as AlertIncidentTimelineState;
afterEach(() => {
  cleanup();
  Object.assign(state, createOpenAlertRows());
  vi.clearAllMocks();
});

describe('Pulse system-alert overview scope', () => {
  it.each(SYSTEM_ALERT_TYPES)('does not link %s to a fictional Proxmox resource', (type) => {
    const alert = makeSystemAlert(type);
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByText('Pulse').closest('a')).toBeNull();
    expect(screen.getByText(alert.message)).toBeInTheDocument();
    expect(screen.queryByText('Resource monitoring policy')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Acknowledge' }));
    expect(acknowledge).toHaveBeenCalledWith(alert);
    fireEvent.click(screen.getByRole('button', { name: 'Timeline' }));
    expect(toggleTimeline).toHaveBeenCalledWith(alert.id, alert.id, alert.startTime);
  });

  it.each([
    { status: 'would_send', reason: '' },
    { status: 'suppressed', reason: 'cooldown' },
  ])(
    'keeps the original warning and its $status dispatch in the open row with the live banner',
    (diagnosis) => {
      const alert = makeSystemAlert('notification-delivery');
      const deliveryState = {
        ...state,
        deliveryDiagnoses: () => ({
          [alert.id]: { ...diagnosis, lastNotified: new Date().toISOString() },
        }),
      } as unknown as AlertOverviewState;
      render(() => (
        <AlertOverviewAlertCard
          alert={alert}
          state={deliveryState}
          timelineState={timelineState}
          deliveryWarningVisible
        />
      ));
      // The row keeps a short reason and leaves the rest for when it is opened.
      expect(screen.queryByText(alert.message)).toBeNull();
      expect(screen.queryByText(/Notification queued/)).toBeNull();
      expect(screen.queryByRole('link', { name: 'Review delivery activity' })).toBeNull();
      openAlertRows();
      expect(screen.getByText(alert.message)).toBeVisible();
      expect(screen.getByText(/Notification queued/)).toBeVisible();
      expect(screen.getByRole('link', { name: 'Review delivery activity' })).toHaveAttribute(
        'href',
        '/alerts/notifications#notification-delivery-activity',
      );
      fireEvent.click(screen.getByRole('button', { name: /^Less/ }));
      expect(screen.queryByText(/Notification queued/)).toBeNull();
    },
  );

  it('puts the saved warning behind the action when the banner explains it', () => {
    const alert = makeSystemAlert('notification-delivery', {
      message: 'Pulse stopped trying to send 1 notification. Check Recent delivery activity.',
      metadata: { systemAlert: true, deliveryStatus: 'degraded' },
    });
    const deliveryState = {
      ...state,
      deliveryDiagnoses: () => ({
        [alert.id]: { status: 'would_send', lastNotified: new Date().toISOString() },
      }),
    } as unknown as AlertOverviewState;
    const [visible, setVisible] = createSignal(true);
    render(() => (
      <AlertOverviewAlertCard
        alert={alert}
        state={deliveryState}
        timelineState={timelineState}
        deliveryWarningVisible={visible()}
      />
    ));

    openAlertRows();
    expect(screen.getByRole('link', { name: 'Review delivery activity' })).toBeVisible();
    const toggle = screen.getByText('Warning details');
    expect(screen.getByText(alert.message)).not.toBeVisible();
    expect(screen.getByText(/Notification queued/)).not.toBeVisible();
    fireEvent.click(toggle);
    expect(screen.getByText(alert.message)).toBeVisible();
    expect(screen.getByText(/Notification queued/)).toBeVisible();
    fireEvent.click(toggle);
    setVisible(false);
    expect(screen.queryByText('Warning details')).toBeNull();
    expect(screen.getByText(alert.message)).toBeVisible();
    expect(screen.getByText(/Notification queued/)).toBeVisible();
  });

  it('keeps storage instructions visible while the delivery banner catches up', () => {
    const alert = makeSystemAlert('notification-delivery', {
      message: 'Check server storage and logs, then restart Pulse.',
      metadata: { systemAlert: true, deliveryStatus: 'unavailable' },
    });
    render(() => (
      <AlertOverviewAlertCard
        alert={alert}
        state={state}
        timelineState={timelineState}
        deliveryWarningVisible
      />
    ));
    openAlertRows();
    expect(screen.getByText(alert.message)).toBeVisible();
    expect(screen.queryByText('Warning details')).toBeNull();
  });

  it('ignores conflicting metric and resource hints on a marked system alert', () => {
    const alert = makeSystemAlert('future-system-condition', {
      id: 'legacy-id',
      resourceId: 'vm-wrong',
      threshold: 80,
      metadata: { systemAlert: true, resourceType: 'vm' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByText('Pulse').closest('a')).toBeNull();
    expect(screen.queryByText(/Alert level/)).toBeNull();
    expect(screen.queryByText('Resource monitoring policy')).toBeNull();
  });

  it('offers recovery checks for the monitoring stall without implying watchdog receipt', () => {
    const alert = makeSystemAlert('deadman-monitoring-stalled', {
      level: 'critical',
      message:
        'The external watchdog is still running. Pulse monitoring has stopped making progress.',
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();

    expect(screen.getByText('Monitoring stalled')).toBeVisible();
    expect(screen.getByText(alert.message)).toBeVisible();
    const help = screen.getByRole('link', { name: 'Check monitoring progress' });
    expect(help).toHaveAttribute('href', '/docs/ALERTING#detect-an-outage-of-pulse-itself');
    expect(help.parentElement).toHaveTextContent('does not confirm it received');
  });

  it('removes stall guidance when a different system alert or a resource alert is rendered', () => {
    const stall = makeSystemAlert('deadman-monitoring-stalled');
    const alerts = [
      makeSystemAlert('deadman-delivery'),
      { ...stall, id: 'ordinary-alert', resourceId: 'vm-pulse', metadata: undefined },
    ];
    for (const alert of alerts) {
      const { unmount } = render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.queryByRole('link', { name: 'Check monitoring progress' })).toBeNull();
      unmount();
    }
  });

  it.each([
    {
      type: 'notification-delivery',
      typeLabel: 'Notification Delivery',
      linkName: 'Review delivery activity',
      href: '/alerts/notifications#notification-delivery-activity',
    },
    {
      type: 'deadman-delivery',
      typeLabel: 'Watchdog Delivery',
      linkName: 'Open external watchdog',
      href: '/alerts/notifications#external-watchdog',
    },
    {
      type: 'deadman-interruption',
      typeLabel: 'Monitoring Interruption',
      linkName: 'Open external watchdog',
      href: '/alerts/notifications#external-watchdog',
    },
    {
      type: 'deadman-state',
      typeLabel: 'Watchdog State',
      linkName: 'Open external watchdog',
      href: '/alerts/notifications#external-watchdog',
    },
    {
      type: 'backup-evaluation',
      typeLabel: 'Backup Evaluation',
      linkName: 'Open Proxmox Backups',
      href: '/proxmox/backups',
    },
    {
      type: 'metrics-persistence',
      typeLabel: 'Metrics Persistence',
      linkName: 'Check metrics storage health',
      href: '/docs/METRICS_HISTORY#persistence-health-and-stall-detection',
    },
  ])(
    'shows plain-language label and recovery link for system alert $type',
    ({ type, typeLabel, linkName, href }) => {
      const alert = makeSystemAlert(type);
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.getByText(typeLabel)).toBeVisible();
      expect(screen.getByRole('link', { name: linkName })).toHaveAttribute('href', href);
    },
  );

  it('does not render system recovery links for ordinary resource alerts', () => {
    const alert = makeSystemAlert('notification-delivery', {
      id: 'ordinary-resource-alert',
      resourceId: 'vm-pulse',
      resourceName: 'vm-pulse',
      metadata: { resourceType: 'vm' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.queryByRole('link', { name: 'Review delivery activity' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open external watchdog' })).toBeNull();
  });

  it('preserves the actual link and metric limit for a monitored resource called Pulse', () => {
    const alert = makeSystemAlert('cpu', {
      id: 'resource-cpu',
      resourceId: 'vm-pulse',
      value: 92,
      threshold: 80,
      metadata: undefined,
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByRole('link', { name: 'Pulse' })).toHaveAttribute(
      'href',
      '/proxmox/overview',
    );
    expect(screen.getByText('Alert level 80%')).toBeInTheDocument();
    expect(screen.getByText('Resource monitoring policy')).toBeInTheDocument();
  });

  it('leads a threshold alert held under its trigger with the reading now', () => {
    // minipc on 2026-10-06: the card said "Node temperature at 80.0°C" while
    // the node read 72°C, because the message keeps the last breach.
    const now = Date.now();
    const alert = makeSystemAlert('temperature', {
      id: 'homelab-minipc::metric-threshold:temperature',
      resourceId: 'homelab-minipc',
      resourceName: 'minipc',
      node: 'minipc',
      message: 'Node temperature at 80.0°C',
      value: 80,
      threshold: 80,
      lastSeen: new Date(now - 5 * 60_000).toISOString(),
      metadata: { resourceType: 'node' },
      metricStatus: {
        phase: 'recovering',
        value: 72,
        unit: '°C',
        observedAt: new Date(now).toISOString(),
        trigger: 80,
        recovery: 75,
        recoveryDelaySeconds: 300,
        recoveryElapsedSeconds: 120,
      },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByText('Temperature 72°C now, recovering')).toBeVisible();
    expect(screen.getByTestId('alert-overview-last-breach')).toHaveTextContent(
      /^Last reading at or above 80°C: 80°C, /,
    );
    expect(
      screen.getByText('Clears after 5 minutes at 75°C or lower, 2 minutes so far.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Node temperature at 80.0°C')).toBeNull();
    expect(screen.queryByText(/Alert level|Clear level/)).toBeNull();
    expect(screen.queryByText('on minipc')).toBeNull();
    expect(screen.queryByText('(Temperature)')).toBeNull();
  });

  it('retains the trigger and a distinct parent node when a stale reading omits the trigger', () => {
    const alert = makeSystemAlert('cpu', {
      id: 'vm-101::metric-threshold:cpu',
      resourceId: 'vm-101',
      resourceName: 'files',
      node: 'pve1',
      metadata: { resourceType: 'vm' },
      metricStatus: {
        phase: 'breaching',
        value: 95,
        unit: '%',
        trigger: 90,
        recovery: 80,
        observedAt: new Date(Date.now() - 86_400_000).toISOString(),
      },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    expect(screen.getByText(/Last reading/)).toBeVisible();
    expect(screen.getByText('on pve1')).toBeVisible();
    openAlertRows();
    expect(screen.getByText('Alert level 90%')).toBeVisible();
    expect(screen.getByText(/Clears once it drops to 80%/)).toBeVisible();
  });

  it('labels a rate alert level in its own unit, not a guessed percent', () => {
    const alert = makeSystemAlert('diskWrite', {
      id: 'vm-101::metric-threshold:diskWrite',
      resourceId: 'vm-101',
      resourceName: 'db-01',
      message: 'VM diskWrite at 240.0 MB/s',
      value: 240,
      threshold: 200,
      metadata: { resourceType: 'vm' },
      metricStatus: {
        phase: 'breaching',
        value: 240,
        unit: 'MB/s',
        observedAt: new Date().toISOString(),
        trigger: 200,
        recovery: 200,
      },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    expect(screen.getByText('Disk Write 240 MB/s')).toHaveClass('@3xs/reading:hidden');
    expect(screen.getByText('Disk Write 240 MB/s · Above 200 MB/s')).toHaveClass(
      '@3xs/reading:inline',
    );
    openAlertRows();
    expect(screen.getByText('Disk Write 240 MB/s, above the 200 MB/s alert level')).toBeVisible();
    expect(screen.queryByText('Disk Write')).toBeNull();
    expect(screen.queryByText('Alert level 200 MB/s')).toBeNull();
    // Clearing at the trigger itself needs no second level.
    expect(screen.queryByText(/Clear level/)).toBeNull();
  });

  it('does not guess a percent for a threshold stated in its own message', () => {
    const alert = makeSystemAlert('queue-age', {
      id: 'pmg-eu::queue-age',
      resourceId: 'pmg-eu',
      resourceName: 'mail-gateway-eu',
      message: 'PMG mail-gateway-eu has messages queued for 57 minutes (threshold: 30 minutes)',
      value: 57,
      threshold: 30,
      metadata: { resourceType: 'pmg' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByText(alert.message)).toBeInTheDocument();
    expect(screen.queryByText(/Alert level/)).toBeNull();
  });

  it('keeps the level label for a percent threshold that has no live status', () => {
    const alert = makeSystemAlert('disk-wearout', {
      id: 'disk-wearout-nvme0',
      resourceId: 'host-1/disk:nvme0n1',
      resourceName: 'nvme0n1',
      message: 'SSD nvme0n1 has less than 10% life remaining',
      value: 7,
      threshold: 10,
      metadata: { resourceType: 'physical_disk' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByText('Alert level 10%')).toBeInTheDocument();
  });

  it('shows a temperature level without a live status in the viewer unit', () => {
    // Right after a restart an alert has no live status until it is evaluated.
    temperatureStore.setUnit('fahrenheit');
    try {
      const alert = makeSystemAlert('temperature', {
        id: 'homelab-minipc::metric-threshold:temperature',
        resourceId: 'homelab-minipc',
        resourceName: 'minipc',
        message: 'Node temperature at 80.0°C',
        value: 80,
        threshold: 80,
        metadata: { resourceType: 'node' },
      });
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.getByText('Alert level 176°F')).toBeInTheDocument();
    } finally {
      temperatureStore.setUnit('celsius');
    }
  });

  it('links a vCenter alarm on a network to vSphere by its incident provider', () => {
    // The summary is the alarm's own name, so the message no longer says VMware.
    const alert = makeSystemAlert('resource-incident', {
      id: 'vmware-network-alarm',
      resourceId: 'network:vc-1:network-302',
      resourceName: 'Edge Stateful',
      message: 'Network packet loss above threshold',
      metadata: {
        resourceType: 'network',
        incidentProvider: 'vmware',
        incidentCode: 'vmware_alarm_state',
      },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByRole('link', { name: 'Edge Stateful' })).toHaveAttribute(
      'href',
      '/vmware/networks',
    );
  });

  it('links a vCenter health signal on an ESXi host to vSphere, not Machines', () => {
    // ESXi hosts are canonical agent resources the Machines page does not list.
    const alert = makeSystemAlert('resource-incident', {
      id: 'vmware-host-health',
      resourceId: 'agent:vc-1:host-107',
      resourceName: 'esxi-07.lab.local',
      message: 'vCenter health is yellow',
      metadata: {
        resourceType: 'agent',
        incidentProvider: 'vmware',
        incidentCode: 'vmware_health_state',
      },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByRole('link', { name: 'esxi-07.lab.local' })).toHaveAttribute(
      'href',
      '/vmware/overview',
    );
  });

  it.each([
    {
      name: 'a vCenter alarm on a VM whose message does not say VMware',
      resourceId: 'vm:vc-1:vm-2041',
      resourceName: 'sql-prod-01',
      message: 'Virtual machine memory usage on sql-prod-01 (red)',
      metadata: {
        resourceType: 'vm',
        incidentProvider: 'vmware',
        incidentCode: 'vmware_alarm_state',
        resourceSources: ['vmware'],
      },
      // A guest alert also names the guest for the workloads table to open.
      href: '/vmware/overview?resource=vm%3Avc-1%3Avm-2041',
      platformType: 'vmware-vsphere',
    },
    {
      name: 'a TrueNAS pool incident',
      resourceId: 'storage:truenas-1:tank',
      resourceName: 'tank',
      message: 'Pool tank is degraded',
      metadata: {
        resourceType: 'storage',
        incidentProvider: 'truenas',
        incidentCode: 'pool_degraded',
        resourceSources: ['truenas'],
      },
      href: '/truenas/storage',
      platformType: 'truenas',
    },
    {
      name: 'a PBS datastore incident whose provider is Pulse itself',
      resourceId: 'storage:pbs-1:main',
      resourceName: 'main',
      message: 'Datastore main is nearly full',
      metadata: {
        resourceType: 'storage',
        incidentProvider: 'pulse',
        incidentCode: 'capacity_runway_low',
        resourceSources: ['pbs'],
      },
      // Storage resolves the datastore's id through the registry and opens it.
      href: '/proxmox/storage?resource=storage%3Apbs-1%3Amain',
      platformType: 'proxmox-pbs',
    },
    {
      // Metric alerts carry a display label in resourceType; the backend
      // stamps the canonical platform beside it.
      name: 'a Kubernetes pod metric alert',
      resourceId: 'k8s:prod/ns:default/pod:api-7d9f',
      resourceName: 'api-7d9f',
      message: 'Kubernetes Pod api-7d9f disk at 93%',
      metadata: { resourceType: 'Kubernetes Pod', platformType: 'kubernetes' },
      href: '/kubernetes/workloads',
      platformType: 'kubernetes',
    },
    {
      name: 'a vSphere VM metric alert',
      resourceId: 'vm:vc-1:vm-2041',
      resourceName: 'sql-prod-01',
      message: 'vSphere VM sql-prod-01 CPU at 95%',
      metadata: { resourceType: 'vSphere VM', platformType: 'vmware-vsphere' },
      href: '/vmware/overview?resource=vm%3Avc-1%3Avm-2041',
      platformType: 'vmware-vsphere',
    },
    {
      name: 'a vSphere datastore alert',
      resourceId: 'datastore:vc-1:ds-10',
      resourceName: 'nvme-shared',
      message: 'vSphere datastore nvme-shared usage at 92%',
      metadata: { resourceType: 'vmware-datastore', platformType: 'vmware-vsphere' },
      href: '/vmware/storage?resource=datastore%3Avc-1%3Ads-10',
      platformType: 'vmware-vsphere',
    },
    {
      name: 'a TrueNAS connection alert',
      resourceId: 'truenas:nas',
      resourceName: 'NAS',
      message: "Connection 'NAS' is unreachable",
      metadata: { resourceType: 'connection', connectionType: 'truenas', platformType: 'truenas' },
      href: '/truenas/overview',
      platformType: 'truenas',
    },
  ])(
    'links $name to its platform page and policy owner',
    ({ resourceId, resourceName, message, metadata, href, platformType }) => {
      const alert = makeSystemAlert('resource-incident', {
        id: resourceId,
        resourceId,
        resourceName,
        message,
        metadata,
      });
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.getByRole('link', { name: resourceName })).toHaveAttribute('href', href);
      expect(screen.getByText('Resource monitoring policy')).toHaveAttribute(
        'data-platform-type',
        platformType,
      );
    },
  );

  it.each([
    {
      name: 'an agent host metric alert to Machines',
      resourceId: 'agent:host-12',
      resourceType: 'agent',
      message: 'Usage at 92%',
      href: '/standalone/machines',
      platformType: 'agent',
    },
    {
      name: 'an agent disk alert to Machines instead of falling through to Proxmox',
      resourceId: 'agent:host-12/disk:/var',
      resourceType: 'agent-disk',
      message: 'Disk usage at 93%',
      href: '/standalone/machines',
      platformType: 'agent',
    },
    {
      name: 'an agent RAID/Unraid storage alert to Machines',
      resourceId: 'agent:host-12/raid:md0',
      resourceType: 'agent-storage',
      message: 'RAID array degraded',
      href: '/standalone/machines',
      platformType: 'agent',
    },
    {
      name: 'an agent custom sensor alert to Machines',
      resourceId: 'agent:host-12/sensor:temp1',
      resourceType: 'agent-sensor',
      message: 'Sensor temperature high',
      href: '/standalone/machines',
      platformType: 'agent',
    },
    {
      name: 'a TrueNAS pool metric alert to TrueNAS Storage',
      resourceId: 'truenas-1:pool:tank',
      resourceType: 'truenas-pool',
      message: 'Usage at 92%',
      href: '/truenas/storage',
      platformType: 'truenas',
    },
    {
      name: 'a PBS server alert to Proxmox Backups',
      resourceId: 'pbs-main',
      resourceType: 'pbs',
      message: 'PBS server pbs-main is offline',
      href: '/proxmox/backups',
      platformType: 'proxmox',
    },
    {
      name: 'a PMG gateway alert to Proxmox Mail',
      resourceId: 'pmg-eu',
      resourceType: 'pmg',
      message: 'PMG queue age exceeded',
      href: '/proxmox/mail',
      platformType: 'proxmox',
    },
    {
      name: 'a Ceph cluster alert to Proxmox Ceph',
      resourceId: 'ceph-cluster-1',
      resourceType: 'ceph',
      message: 'Ceph cluster degraded',
      href: '/proxmox/ceph',
      platformType: 'proxmox',
    },
    {
      name: 'a Proxmox physical disk alert to Proxmox Storage Disks',
      resourceId: 'pve1/disk:nvme0n1',
      resourceType: 'proxmox-disk',
      message: 'SSD wearout below 10%',
      href: '/proxmox/storage?tab=disks',
      platformType: 'proxmox',
    },
    {
      name: 'a Docker Swarm service alert to Docker Swarm',
      resourceId: 'docker:swarm-1/service:api',
      resourceType: 'docker-service',
      message: 'Docker service unhealthy',
      href: '/docker/swarm',
      platformType: 'docker',
    },
    {
      // Guest ids embed the cluster and node names the user chose.
      name: 'a Proxmox VM alert on a node named docker-01 to Proxmox',
      resourceId: 'docker-01:docker-01:100',
      resourceType: 'vm',
      message: "VM 'billing-db-01' is powered off",
      href: '/proxmox/overview?resource=docker-01%3Adocker-01%3A100',
      platformType: 'proxmox',
    },
    {
      name: 'a Proxmox VM alert in a cluster named agent to Proxmox',
      resourceId: 'agent:pve1:100',
      resourceType: 'VM',
      message: 'VM CPU at 95%',
      href: '/proxmox/overview?resource=agent%3Apve1%3A100',
      platformType: 'proxmox',
    },
    {
      name: 'a Proxmox VM alert for a guest named vmware-test to Proxmox',
      resourceId: 'lab:pve1:101',
      resourceType: 'vm',
      message: "VM 'vmware-test' is powered off",
      href: '/proxmox/overview?resource=lab%3Apve1%3A101',
      platformType: 'proxmox',
    },
    {
      name: 'a Docker container alert to Docker by its type alone',
      resourceId: 'app-container-7c1e',
      resourceType: 'app-container',
      message: "Docker container 'nginx' is Paused",
      href: '/docker/overview',
      platformType: 'docker',
    },
  ])('links $name when metadata names no platform', (example) => {
    const alert = makeSystemAlert('usage', {
      id: example.resourceId,
      resourceId: example.resourceId,
      resourceName: 'monitored-resource',
      message: example.message,
      metadata: { resourceType: example.resourceType },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    openAlertRows();
    expect(screen.getByRole('link', { name: 'monitored-resource' })).toHaveAttribute(
      'href',
      example.href,
    );
    expect(screen.getByText('Resource monitoring policy')).toHaveAttribute(
      'data-platform-type',
      example.platformType,
    );
  });

  it('shows the full reason in place of the short condition when opened', () => {
    const summary = 'Image update available for 26 hours';
    const alert = makeSystemAlert('docker-container-update', {
      id: 'image-update',
      resourceId: 'container-web',
      resourceName: 'web',
      node: 'image-host',
      summary,
      message: "Docker container 'web' has an image update available for 26 hours",
      metadata: { resourceType: 'docker-container' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));

    const toggle = screen.getByRole('button', { name: /^More: web, Update Available$/ });
    expect(screen.getByText(summary)).toBeVisible();
    expect(screen.queryByText(alert.message)).toBeNull();
    fireEvent.click(toggle);
    expect(screen.getByText(alert.message)).toBeVisible();
    expect(screen.queryByText(summary)).toBeNull();
    expect(screen.queryByText('Update Available')).toBeNull();
    expect(screen.getByText('web')).toBeVisible();
    expect(screen.getByText(/image-host/)).toBeVisible();
    expect(toggle).toHaveAccessibleName('Less: web, Update Available');
    expect(screen.getByRole('button', { name: 'Timeline' })).toBeVisible();

    fireEvent.click(toggle);
    expect(screen.getByText(summary)).toBeVisible();
    expect(screen.queryByText(alert.message)).toBeNull();
  });

  it('keeps the type and message when the alert has no separate condition', () => {
    const alert = makeSystemAlert('docker-container-update', {
      id: 'older-update',
      resourceId: 'container-web',
      resourceName: 'web',
      summary: '  ',
      message: 'A newer image is ready',
      metadata: { resourceType: 'docker-container' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));

    expect(screen.getByText(alert.message)).toBeVisible();
    openAlertRows();
    expect(screen.getByText(alert.message)).toBeVisible();
    expect(screen.getByText('Update Available')).toBeVisible();
  });

  it('keeps the acknowledgement readable when the phone row has a restore action', () => {
    const alert = makeSystemAlert('cpu', { acknowledged: true });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    const status = screen.getByText('Acknowledged');
    expect(status).toHaveClass('max-sm:sr-only');
    expect(screen.getByRole('button', { name: 'Unacknowledge' })).toBeVisible();

    openAlertRows();
    expect(status).not.toHaveClass('max-sm:sr-only');
  });

  it('closes the open timeline when the disclosure is collapsed', () => {
    const alert = makeSystemAlert('cpu', { id: 'open-timeline', resourceId: 'vm-pulse' });
    const openTimeline = {
      expandedIncidents: () => new Set(['open-timeline']),
      toggleIncidentTimeline: toggleTimeline,
      incidentLoading: () => ({}),
      incidentErrors: () => ({}),
      incidentTimelines: () => ({}),
      eventFilters: () => new Set(),
      setEventFilters: vi.fn(),
      incidentNoteDrafts: () => ({}),
      incidentNoteSaving: () => new Set(),
    } as unknown as AlertIncidentTimelineState;
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={openTimeline} />
    ));
    // An open timeline keeps the disclosure open, so the control reads Less
    // and must close the timeline rather than do nothing.
    const less = screen.getByRole('button', { name: /^Less: / });
    expect(less).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(less);
    expect(toggleTimeline).toHaveBeenCalledWith('open-timeline', 'open-timeline', alert.startTime);
  });

  it('keeps Acknowledge on the row and the other actions inside it', () => {
    const alert = makeSystemAlert('cpu', {
      id: 'closed-row',
      resourceId: 'vm-pulse',
      metadata: { resourceType: 'vm' },
    });
    render(() => (
      <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
    ));
    const inside = ['Snooze', 'Investigate', 'Timeline', 'Resource monitoring policy'];
    expect(screen.getByRole('button', { name: 'Acknowledge' })).toBeInTheDocument();
    for (const name of inside) expect(screen.queryByRole('button', { name })).toBeNull();
    const more = screen.getByRole('button', { name: /^More: / });
    expect(more).toHaveAttribute('aria-expanded', 'false');
    // A closed row renders no region, so it names none.
    expect(more).not.toHaveAttribute('aria-controls');
    fireEvent.click(more);
    expect(more).toHaveAttribute('aria-expanded', 'true');
    const panel = document.getElementById(more.getAttribute('aria-controls') ?? '');
    expect(panel).not.toBeNull();
    for (const name of inside) {
      expect(panel).toContainElement(screen.getByRole('button', { name }));
    }
    fireEvent.click(more);
    expect(screen.queryByRole('button', { name: 'Snooze' })).toBeNull();
  });

  describe('resource links', () => {
    const linkFor = (overrides: Parameters<typeof makeSystemAlert>[1]) => {
      const alert = makeSystemAlert('powered-off', {
        id: `${overrides?.resourceId}::powered-state`,
        ...overrides,
      });
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      return screen.getByRole('link', { name: alert.resourceName }).getAttribute('href');
    };

    it('opens the Proxmox guest a VM or container alert is about', () => {
      // The workloads table resolves the alert's source id through the
      // resource registry, opens that guest and scrolls to it.
      expect(
        linkFor({
          resourceId: 'mock-cluster-1-pve1-105',
          resourceName: 'postgres-replica-01',
          metadata: { resourceType: 'vm' },
        }),
      ).toBe('/proxmox/overview?resource=mock-cluster-1-pve1-105');
      cleanup();
      expect(
        linkFor({
          resourceId: 'mock-cluster-1-pve2-121',
          resourceName: 'dev-portal-01',
          metadata: { resourceType: 'container' },
        }),
      ).toBe('/proxmox/overview?resource=mock-cluster-1-pve2-121');
    });

    it('opens a vSphere VM on the vSphere page', () => {
      expect(
        linkFor({
          resourceId: 'vm-vsphere-42',
          resourceName: 'web-01',
          metadata: { resourceType: 'vm', platformType: 'vmware-vsphere' },
        }),
      ).toBe('/vmware/overview?resource=vm-vsphere-42');
    });

    it('opens the guest a filesystem alert carries', () => {
      // The alert's own `<guest>-disk-<key>` id names no row; the backend
      // stamps the guest it belongs to.
      expect(
        linkFor({
          resourceId: 'mock-cluster-1-pve1-105-disk-root',
          resourceName: 'postgres-replica-01',
          metadata: {
            resourceType: 'vm',
            mountpoint: '/',
            diskIndex: 0,
            guestResourceId: 'mock-cluster-1-pve1-105',
          },
        }),
      ).toBe('/proxmox/overview?resource=mock-cluster-1-pve1-105');
    });

    it('keeps the platform page for a guest filesystem or an orphaned backup', () => {
      // Per-filesystem alerts raised before the backend stamped the owning
      // guest name only `<guest>-disk-<key>`, which no row answers to.
      expect(
        linkFor({
          resourceId: 'mock-cluster-1-pve1-105-disk-root',
          resourceName: 'postgres-replica-01 (/)',
          metadata: { resourceType: 'vm', mountpoint: '/', diskIndex: 0 },
        }),
      ).toBe('/proxmox/overview');
      cleanup();
      expect(
        linkFor({
          resourceId: 'backup-subject:pve:ct:404',
          resourceName: 'retired-ct',
          metadata: { resourceType: 'system-container' },
        }),
      ).toBe('/proxmox/overview');
    });

    it('opens the storage a ZFS pool or device alert names', () => {
      // "<storage>/zfs-pool:..." ids name nothing the registry can open.
      expect(
        linkFor({
          resourceId: 'pve5-local-zfs/zfs-pool:local-zfs/device:sdb2',
          resourceName: 'west-e-service-pool (local-zfs, sdb2)',
          metadata: { resourceType: 'storage', storageResourceId: 'pve5-local-zfs' },
        }),
      ).toBe('/proxmox/storage?resource=pve5-local-zfs');
      cleanup();
      // Raised before the stamp: the Storage page, without naming a pool.
      expect(
        linkFor({
          resourceId: 'pve5-local-zfs/zfs-pool:local-zfs',
          resourceName: 'west-e-service-pool (local-zfs)',
          metadata: { resourceType: 'storage' },
        }),
      ).toBe('/proxmox/storage');
    });

    it('opens a storage pool on Storage and keeps Docker on its platform page', () => {
      expect(
        linkFor({
          resourceId: 'docker:nebula-1-mock/nebula-1-c94124aef15b',
          resourceName: 'grafana-agent',
          metadata: { resourceType: 'app-container' },
        }),
      ).toBe('/docker/overview');
      cleanup();
      expect(
        linkFor({
          resourceId: 'mock-cluster-1-pve1-local',
          resourceName: 'west-a-iso-library',
          metadata: { resourceType: 'storage' },
        }),
      ).toBe('/proxmox/storage?resource=mock-cluster-1-pve1-local');
    });

    it('gives alert card actions explicit button types, touch targets, and focus-visible rings', () => {
      const alert = makeSystemAlert('cpu', {
        id: 'resource-cpu-a11y',
        resourceId: 'vm-101',
        resourceName: 'web-edge-01',
        metadata: { resourceType: 'vm' },
      });
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={state} timelineState={timelineState} />
      ));
      const link = screen.getByRole('link', { name: 'web-edge-01' });
      expect(link.className).toContain('focus-visible:ring-2');

      const ack = screen.getByRole('button', { name: 'Acknowledge' });
      const more = screen.getByRole('button', { name: /^More: / });
      expect(ack).toHaveAttribute('type', 'button');
      expect(ack.className).toContain('min-h-11');
      expect(ack.className).toContain('focus-visible:ring-2');
      // The whole row is its target.
      expect(more.className).toContain('after:inset-0');
      expect(more.className).toContain('focus-visible:ring-2');

      fireEvent.click(more);
      const timeline = screen.getByRole('button', { name: 'Timeline' });
      expect(timeline).toHaveAttribute('type', 'button');
      expect(timeline.className).toContain('min-h-11');
      expect(timeline.className).toContain('focus-visible:ring-2');
    });

    it('renders semantic <time> for start/snooze timestamps and omits Go zero-time metadata', () => {
      const zeroStartAlert = makeSystemAlert('cpu', {
        id: 'resource-cpu-zero-start',
        resourceId: 'vm-101',
        resourceName: 'web-edge-01',
        startTime: '0001-01-01T00:00:00Z',
        metadata: { resourceType: 'vm' },
      });
      const { container } = render(() => (
        <AlertOverviewAlertCard
          alert={zeroStartAlert}
          state={state}
          timelineState={timelineState}
        />
      ));
      const zeroTimeEl = container.querySelector('time');
      expect(zeroTimeEl).not.toBeNull();
      expect(zeroTimeEl).not.toHaveAttribute('datetime');
      expect(zeroTimeEl).not.toHaveAttribute('title');
      expect(container.textContent).not.toMatch(/1\/1\/1|0001/);

      cleanup();

      const futureExpiry = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
      const validSnoozeAlert = makeSystemAlert('cpu', {
        id: 'resource-cpu-valid-snooze',
        resourceId: 'vm-101',
        resourceName: 'web-edge-01',
        startTime: '2026-12-06T12:00:00Z',
        metadata: { resourceType: 'vm' },
        operationalRecord: {
          id: 'op-cpu-valid-snooze',
          canonicalSpecId: 'spec-cpu',
          subjectResourceId: 'vm-101',
          state: 'suppressed',
          severity: 'warning',
          firstObservedAt: '2026-12-06T12:00:00Z',
          lastObservedAt: '2026-12-06T12:05:00Z',
          stateChangedAt: '2026-12-06T12:05:00Z',
          evidenceIds: [],
          causeKey: 'cpu',
          relatedResourceIds: [],
          suppression: {
            at: '2026-12-06T12:05:00Z',
            by: 'admin',
            reason: 'maintenance',
            expiresAt: futureExpiry,
          },
        },
      });
      const validResult = render(() => (
        <AlertOverviewAlertCard
          alert={validSnoozeAlert}
          state={state}
          timelineState={timelineState}
        />
      ));
      openAlertRows();
      expect(
        validResult.container.querySelector('time[datetime="2026-12-06T12:00:00Z"]'),
      ).not.toBeNull();
      expect(
        validResult.container.querySelector(`time[datetime="${futureExpiry}"]`),
      ).toHaveTextContent(/Snoozed until/);
    });

    it('skips post-acknowledge timeline reload if the organization switches while ack is in flight', async () => {
      let finishAck!: () => void;
      const loadIncidentTimeline = vi.fn();
      const ackPromise = new Promise<void>((resolve) => {
        finishAck = resolve;
      });
      const alert = makeSystemAlert('cpu', {
        id: 'vm-101-cpu',
        resourceId: 'vm-101',
        resourceName: 'web-edge-01',
        startTime: '2026-12-06T12:00:00Z',
        metadata: { resourceType: 'vm' },
      });
      const scopedState = {
        ...state,
        handleAlertAcknowledgement: vi.fn(() => ackPromise),
      } as unknown as AlertOverviewState;
      const scopedTimeline = {
        ...timelineState,
        expandedIncidents: () => new Set([alert.id]),
        incidentLoading: () => ({}),
        incidentErrors: () => ({}),
        incidentTimelines: () => ({}),
        eventFilters: () => new Set<string>(),
        setEventFilters: vi.fn(),
        incidentNoteDrafts: () => ({}),
        setIncidentNoteDraft: vi.fn(),
        incidentNoteSaving: () => new Set<string>(),
        saveIncidentNote: vi.fn(),
        loadIncidentTimeline,
      } as unknown as AlertIncidentTimelineState;

      setOrgID('org-a');
      render(() => (
        <AlertOverviewAlertCard alert={alert} state={scopedState} timelineState={scopedTimeline} />
      ));
      fireEvent.click(screen.getByRole('button', { name: 'Acknowledge' }));
      setOrgID('org-b');
      eventBus.emit('org_switched', 'org-b');
      finishAck();
      await Promise.resolve();
      await Promise.resolve();

      expect(loadIncidentTimeline).not.toHaveBeenCalled();
      setOrgID('default');
    });

    it('shows the fallback Alert level for docker-container-memory-limit and disk-temperature alerts without metricStatus', () => {
      const memoryLimit = makeSystemAlert('docker-container-memory-limit', {
        id: 'docker-mem-limit-1',
        resourceId: 'docker:host-1/redis',
        resourceName: 'redis',
        threshold: 85,
        value: 94,
        message: 'Container redis memory usage reached 94% of limit',
        metadata: { resourceType: 'app-container', platformType: 'docker' },
      });
      render(() => (
        <AlertOverviewAlertCard alert={memoryLimit} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.getByText('Alert level 85%')).toBeVisible();
    });

    it('links expanded Proxmox replication alerts to Proxmox Replication and names the job id', () => {
      const replicationAlert = makeSystemAlert('replication-failed', {
        id: 'site-a:node1:100-replication:100-0',
        resourceId: 'site-a:node1:100',
        resourceName: 'web',
        node: 'node1',
        summary: 'Replication to node2 failed 3 times in a row.',
        message: "VM 'web': Replication to node2 failed 3 times in a row.",
        metadata: {
          resourceType: 'vm',
          replicationJobId: '100-0',
          targetNode: 'node2',
        },
      });
      render(() => (
        <AlertOverviewAlertCard
          alert={replicationAlert}
          state={state}
          timelineState={timelineState}
        />
      ));
      expect(screen.queryByRole('link', { name: 'Open Proxmox Replication' })).toBeNull();
      openAlertRows();
      const link = screen.getByRole('link', { name: 'Open Proxmox Replication' });
      expect(link).toHaveAttribute('href', '/proxmox/replication');
      expect(link.className).toContain('min-h-11');
      expect(
        screen.getByText('to inspect job 100-0, its schedule, and sync history.'),
      ).toBeVisible();
    });

    it('omits the Proxmox Replication link for non-Proxmox alerts and falls back cleanly without replicationJobId', () => {
      const withoutJobId = makeSystemAlert('replication-late', {
        id: 'site-a:node1:102-replication-late:102-0',
        resourceId: 'site-a:node1:102',
        resourceName: 'db',
        metadata: { resourceType: 'vm' },
      });
      render(() => (
        <AlertOverviewAlertCard alert={withoutJobId} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.getByRole('link', { name: 'Open Proxmox Replication' })).toHaveAttribute(
        'href',
        '/proxmox/replication',
      );
      expect(
        screen.getByText('to inspect replication schedules, routes, and sync history.'),
      ).toBeVisible();

      cleanup();

      const nonProxmox = makeSystemAlert('replication-failed', {
        id: 'truenas-repl-1',
        resourceId: 'truenas:nas-1',
        resourceName: 'nas-1',
        metadata: { resourceType: 'truenas-system', platformType: 'truenas' },
      });
      render(() => (
        <AlertOverviewAlertCard alert={nonProxmox} state={state} timelineState={timelineState} />
      ));
      openAlertRows();
      expect(screen.queryByRole('link', { name: 'Open Proxmox Replication' })).toBeNull();
    });
  });
});
