import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { batch, createMemo, createSignal, type JSX } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { Route, Router } from '@solidjs/router';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { VsphereActivityTable } from '@/features/vmware/VsphereActivityTable';
import {
  buildVmwareActivityRows,
  buildVmwarePageModel,
  filterVmwareActivity,
} from '@/features/vmware/vmwarePageModel';
import type { Resource } from '@/types/resource';

// Record drawers link to the object they are about, which needs a router.
const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));

const makeVm = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'vm-201',
    type: 'vm',
    name: 'warehouse-api-01',
    displayName: 'warehouse-api-01',
    status: 'online',
    platformType: 'vmware-vsphere',
    platformScopes: ['vmware-vsphere'],
    sourceType: 'api',
    vmware: {
      entityType: 'vm',
      managedObjectId: 'vm-201',
      connectionName: 'lab-vcenter',
      vcenterHost: 'vcsa.lab.local',
      datacenterName: 'Primary DC',
      clusterName: 'Production Cluster',
    },
    recentChanges: [
      {
        id: 'activity-task-reconfigure',
        observedAt: '2026-05-21T10:15:00Z',
        occurredAt: '2026-05-21T10:15:00Z',
        resourceId: 'vm-201',
        kind: 'activity',
        sourceType: 'platform_event',
        sourceAdapter: 'vmware_adapter',
        confidence: 'high',
        reason: 'Reconfigure virtual machine (error)',
        metadata: {
          activity_type: 'vmware_task',
          activity_native_id: 'task-901',
          activity_title: 'Reconfigure virtual machine',
          activity_state: 'error',
          activity_message: 'Permission denied while reconfiguring VM',
          vmwareTaskDescription: 'Reconfigure virtual machine CPU reservation',
          vmwareManagedObjectId: 'vm-201',
          vmwareEntityType: 'vm',
        },
      },
      {
        id: 'activity-event-powered-on',
        observedAt: '2026-05-21T10:05:00Z',
        occurredAt: '2026-05-21T10:05:00Z',
        resourceId: 'vm-201',
        kind: 'activity',
        sourceType: 'platform_event',
        sourceAdapter: 'vmware_adapter',
        confidence: 'high',
        actor: 'administrator@vsphere.local',
        reason: 'Virtual machine warehouse-api-01 was powered on',
        metadata: {
          activity_type: 'vmware_event',
          activity_native_id: 'event-501',
          // The provider titles an event with vCenter's message, keeping the
          // event class in vmwareEventType.
          activity_title: 'Virtual machine warehouse-api-01 was powered on',
          activity_message: 'Virtual machine warehouse-api-01 was powered on',
          vmwareEventType: 'VmPoweredOnEvent',
          vmwareEventMessage: 'Virtual machine warehouse-api-01 was powered on',
          vmwareEventUser: 'administrator@vsphere.local',
          vmwareManagedObjectId: 'vm-201',
          vmwareEntityType: 'vm',
        },
      },
    ],
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('VsphereActivityTable', () => {
  it('renders native vSphere activity rows with inline details', async () => {
    const activity = buildVmwareActivityRows([makeVm()]);

    renderInRouter(() => (
      <VsphereActivityTable
        activity={activity}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
        showToolbar={false}
      />
    ));

    const table = screen.getByRole('table');
    expect(within(table).getByText('Resource')).toBeInTheDocument();
    expect(within(table).getByText('Type')).toBeInTheDocument();
    expect(within(table).getByText('Activity')).toBeInTheDocument();
    expect(within(table).getByText('State')).toBeInTheDocument();
    expect(within(table).getByText('Actor')).toBeInTheDocument();
    expect(within(table).getByText('vCenter')).toBeInTheDocument();
    expect(screen.getAllByText('warehouse-api-01')).toHaveLength(2);
    expect(screen.getByText('Reconfigure virtual machine')).toBeInTheDocument();
    expect(
      screen.getByTitle('Reconfigure virtual machine · Permission denied while reconfiguring VM'),
    ).toBeInTheDocument();
    // The State column and the phone words beside the name both read "Error",
    // in the red its dot shows.
    const state = document.querySelector('[data-vsphere-activity-state="danger"]');
    expect(state).toHaveTextContent('Error');
    expect(state).toHaveClass('text-red-600');
    const phoneError = document.querySelector('[data-vsphere-activity-state-phone="danger"]');
    expect(phoneError).toHaveClass('platform-table-phone-only-inline', 'text-red-600');
    expect(phoneError).toHaveClass('min-w-0', 'truncate');
    expect(phoneError?.parentElement).toHaveClass('items-center');
    // A state that needs no attention reads in its dot alone on a phone.
    for (const phoneState of document.querySelectorAll(
      '[data-vsphere-activity-state-phone]:not([data-vsphere-activity-state-phone="danger"]):not([data-vsphere-activity-state-phone="warning"])',
    )) {
      expect(phoneState).toHaveClass('sr-only');
    }
    expect(screen.getByText('Virtual machine warehouse-api-01 was powered on')).toBeInTheDocument();
    expect(screen.queryByText('VmPoweredOnEvent')).not.toBeInTheDocument();
    expect(screen.getByText('administrator@vsphere.local')).toBeInTheDocument();

    const row = screen.getByText('Reconfigure virtual machine').closest('tr');
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await fireEvent.click(row!);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
    const detail = within(screen.getByTestId('vsphere-activity-detail'));
    expect(detail.getByRole('heading', { level: 2 })).toHaveTextContent('warehouse-api-01');
    expect(detail.getByText('Managed object')).toBeInTheDocument();
    expect(detail.getAllByText('vm-201').length).toBeGreaterThan(0);
    expect(detail.getByText('Native ID')).toBeInTheDocument();
    expect(detail.getByText('task-901')).toBeInTheDocument();
    expect(detail.getByText('Description')).toBeInTheDocument();
    expect(detail.getByText('Reconfigure virtual machine CPU reservation')).toBeInTheDocument();
    // The activity links to the VM it happened to, opening that VM's drawer.
    expect(detail.getByRole('link', { name: 'Open warehouse-api-01' })).toHaveAttribute(
      'href',
      '/vmware/overview?resource=vm-201',
    );

    await fireEvent.click(detail.getByRole('button', { name: /^Collapse .* details$/ }));

    expect(screen.queryByTestId('vsphere-activity-detail')).not.toBeInTheDocument();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });
  it("reads an event as vCenter's message and its time as an age", async () => {
    const vm = makeVm();
    const unset = {
      ...vm.recentChanges![1],
      id: 'activity-event-unset-time',
      observedAt: '1970-01-01T00:00:00Z',
      occurredAt: '1970-01-01T00:00:00Z',
      reason: 'Alarm status changed on warehouse-api-01',
      metadata: {
        ...vm.recentChanges![1].metadata,
        activity_native_id: 'event-502',
        // Stored before the provider titled events with vCenter's message.
        activity_title: 'AlarmStatusChangedEvent',
        activity_message: 'Alarm status changed on warehouse-api-01',
        vmwareEventType: 'AlarmStatusChangedEvent',
        vmwareEventMessage: 'Alarm status changed on warehouse-api-01',
      },
    };
    const activity = buildVmwareActivityRows([
      makeVm({ recentChanges: [...vm.recentChanges!, unset] }),
    ]);

    renderInRouter(() => (
      <VsphereActivityTable
        activity={activity}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
        showToolbar={false}
      />
    ));

    // Searching by the event class still finds the row it no longer titles.
    expect(
      filterVmwareActivity(activity, 'VmPoweredOnEvent', 'all').map((row) => row.nativeId),
    ).toEqual(['event-501']);

    const powered = screen.getByText('Virtual machine warehouse-api-01 was powered on');
    // The hover title does not repeat the message the row already shows.
    expect(powered).toHaveAttribute(
      'title',
      'Virtual machine warehouse-api-01 was powered on · event-501',
    );
    const poweredRow = powered.closest('tr')!;
    const when = poweredRow.querySelector('td:last-child span[title]');
    expect(when?.textContent).toMatch(/ago$/);
    expect(when?.getAttribute('title')).toMatch(/2026/);

    const unsetRow = screen.getByText('Alarm status changed on warehouse-api-01').closest('tr')!;
    expect(unsetRow.querySelector('td:last-child')?.textContent).toBe('—');

    await fireEvent.click(poweredRow);
    const detail = within(screen.getByTestId('vsphere-activity-detail'));
    expect(detail.getByText('Event type')).toBeInTheDocument();
    expect(detail.getByText('VmPoweredOnEvent')).toBeInTheDocument();
    expect(detail.queryByText('Message')).not.toBeInTheDocument();
  });
  it('drops the vCenter column when one vCenter is connected', () => {
    renderInRouter(() => (
      <VsphereActivityTable
        activity={buildVmwareActivityRows([makeVm()])}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
        showToolbar={false}
        singleVcenter
      />
    ));
    expect(
      within(screen.getByRole('table')).queryByRole('columnheader', { name: /vCenter/ }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('lab-vcenter')).not.toBeInTheDocument();
  });
  it('surfaces stale-reading cue, search match, and drawer notice on impaired vSphere activity and clears them on recovery', async () => {
    const staleVm = makeVm({
      sourceStatus: {
        vmware: { status: 'error', error: 'dial tcp 10.0.0.5:443: i/o timeout' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '18m' }],
      },
    });
    const freshVm = makeVm({
      id: 'vm-202',
      name: 'billing-worker-01',
      displayName: 'billing-worker-01',
      sourceStatus: { vmware: { status: 'online' } },
      recentChanges: [
        {
          id: 'activity-event-fresh',
          observedAt: '2026-05-21T10:20:00Z',
          occurredAt: '2026-05-21T10:20:00Z',
          resourceId: 'vm-202',
          kind: 'activity',
          sourceType: 'platform_event',
          sourceAdapter: 'vmware_adapter',
          confidence: 'high',
          reason: 'Virtual machine billing-worker-01 migrated',
          metadata: {
            activity_type: 'vmware_event',
            activity_native_id: 'event-601',
            activity_title: 'Virtual machine billing-worker-01 migrated',
            vmwareEventType: 'VmMigratedEvent',
            vmwareEventMessage: 'Virtual machine billing-worker-01 migrated',
            vmwareManagedObjectId: 'vm-202',
            vmwareEntityType: 'vm',
          },
        },
      ],
    });
    const [resources, setResources] = createSignal([staleVm, freshVm]);
    const rows = buildVmwareActivityRows(resources());
    expect(filterVmwareActivity(rows, 'i/o timeout', 'all')).toHaveLength(2);
    expect(filterVmwareActivity(rows, 'stale data', 'all')).toHaveLength(2);

    renderInRouter(() => (
      <VsphereActivityTable
        activity={buildVmwareActivityRows(resources())}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
        showToolbar={false}
      />
    ));

    const staleRow = screen.getByText('Reconfigure virtual machine').closest('tr')!;
    const freshRow = screen.getByText('Virtual machine billing-worker-01 migrated').closest('tr')!;
    expect(within(staleRow).getByText('Collection error · 18m')).toHaveAttribute(
      'data-vsphere-activity-stale',
      'true',
    );
    expect(within(freshRow).queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();

    await fireEvent.click(staleRow);
    const notice = screen.getByTestId('vsphere-activity-stale-readings-notice');
    expect(notice).toHaveTextContent('Collection error.');
    expect(notice).toHaveTextContent('dial tcp 10.0.0.5:443: i/o timeout');
    expect(notice).toHaveTextContent('last report 18m ago');
    expect(notice).toHaveTextContent(
      'Activity records reflect the last report received and newer vCenter tasks or events may be missing.',
    );

    setResources([
      makeVm({
        ...staleVm,
        sourceStatus: { vmware: { status: 'online' } },
        health: { verdict: 'ok', reasons: [] },
      }),
      freshVm,
    ]);

    await waitFor(() => {
      expect(screen.queryByText(/Collection error/)).not.toBeInTheDocument();
      expect(
        screen.queryByTestId('vsphere-activity-stale-readings-notice'),
      ).not.toBeInTheDocument();
    });
  });

  it('shows a filter-aware stale-readings banner above the activity table and hides it for current-only views and live recovery', async () => {
    const staleVm = makeVm({
      id: 'vm-201',
      name: 'warehouse-api-01',
      displayName: 'warehouse-api-01',
      sourceStatus: { vmware: { status: 'stale', error: 'vCenter poll timed out' } },
      recentChanges: [makeVm().recentChanges![0]],
    });
    const freshVm = makeVm({
      id: 'vm-202',
      name: 'billing-worker-01',
      displayName: 'billing-worker-01',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      recentChanges: [
        {
          id: 'activity-event-fresh',
          observedAt: '2026-05-21T10:20:00Z',
          occurredAt: '2026-05-21T10:20:00Z',
          resourceId: 'vm-202',
          kind: 'activity',
          sourceType: 'platform_event',
          sourceAdapter: 'vmware_adapter',
          confidence: 'high',
          reason: 'Virtual machine billing-worker-01 migrated',
          metadata: {
            activity_type: 'vmware_event',
            activity_native_id: 'event-601',
            activity_title: 'Virtual machine billing-worker-01 migrated',
            vmwareEventType: 'VmMigratedEvent',
            vmwareEventMessage: 'Virtual machine billing-worker-01 migrated',
            vmwareManagedObjectId: 'vm-202',
            vmwareEntityType: 'vm',
          },
        },
      ],
    });
    const [resources, setResources] = createSignal([staleVm, freshVm]);

    renderInRouter(() => (
      <VsphereActivityTable
        activity={buildVmwareActivityRows(resources())}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
      />
    ));

    const banner = () => screen.queryByTestId('vsphere-activity-stale-banner');
    expect(banner()).toBeInTheDocument();
    expect(banner()).toHaveAttribute('role', 'status');
    expect(banner()).toHaveTextContent('Some vSphere activity readings are stale.');

    // Narrow to Events (only the fresh VM has an event) — banner hides.
    await fireEvent.click(screen.getByRole('button', { name: 'Events, 1' }));
    expect(banner()).not.toBeInTheDocument();

    // Return to All — banner reappears.
    await fireEvent.click(screen.getByRole('button', { name: 'All, 2' }));
    expect(banner()).toBeInTheDocument();

    // Search to current-only row — banner hides.
    const search = screen.getByPlaceholderText('Search vSphere activity');
    await fireEvent.input(search, { target: { value: 'billing-worker-01' } });
    expect(banner()).not.toBeInTheDocument();

    // Zero matches — banner hides.
    await fireEvent.input(search, { target: { value: 'no-such-activity' } });
    expect(banner()).not.toBeInTheDocument();

    // Clear search — banner returns.
    await fireEvent.input(search, { target: { value: '' } });
    expect(banner()).toBeInTheDocument();

    // Live recovery clears the banner.
    setResources([
      makeVm({
        ...staleVm,
        sourceStatus: { vmware: { status: 'online' } },
        health: { verdict: 'ok', reasons: [] },
      }),
      freshVm,
    ]);
    await waitFor(() => {
      expect(banner()).not.toBeInTheDocument();
    });
  });

  it('does not show the stale-readings banner when all activity rows have current vCenter readings', () => {
    const currentVm = makeVm({
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
    });

    renderInRouter(() => (
      <VsphereActivityTable
        activity={buildVmwareActivityRows([currentVm])}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
      />
    ));

    expect(screen.queryByTestId('vsphere-activity-stale-banner')).not.toBeInTheDocument();
  });

  it('clears the stale-readings banner after filter toggles and fine-grained store recovery', async () => {
    const staleHost = makeVm({
      id: 'esxi-01',
      type: 'agent',
      name: 'esxi-01.lab.local',
      displayName: 'esxi-01.lab.local',
      sourceStatus: { vmware: { status: 'stale', error: 'vCenter poll timed out' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
      vmware: {
        entityType: 'host',
        managedObjectId: 'host-101',
        connectionId: 'vc-lab',
        connectionName: 'Lab vCenter',
      },
      recentChanges: [],
    });
    const freshHost = makeVm({
      id: 'esxi-02',
      type: 'agent',
      name: 'esxi-02.lab.local',
      displayName: 'esxi-02.lab.local',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      health: { verdict: 'ok', reasons: [] },
      vmware: {
        entityType: 'host',
        managedObjectId: 'host-102',
        connectionId: 'vc-prod',
        connectionName: 'Prod vCenter',
      },
      recentChanges: [],
    });
    const changes = [
      {
        ...makeVm().recentChanges![0],
        id: 'activity-task-host',
        resourceId: 'esxi-01',
        metadata: {
          ...makeVm().recentChanges![0].metadata,
          vmwareManagedObjectId: 'host-101',
          vmwareEntityType: 'host',
        },
      },
      {
        ...makeVm().recentChanges![1],
        id: 'activity-event-host',
        resourceId: 'esxi-02',
        metadata: {
          ...makeVm().recentChanges![1].metadata,
          vmwareManagedObjectId: 'host-102',
          vmwareEntityType: 'host',
        },
      },
    ];
    const [resources, setResources] = createStore<Resource[]>([staleHost, freshHost]);
    const model = createMemo(() => buildVmwarePageModel(resources, changes));

    renderInRouter(() => (
      <VsphereActivityTable
        activity={model().activity}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
      />
    ));

    expect(screen.getByTestId('vsphere-activity-stale-banner')).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'Events, 1' }));
    expect(screen.queryByTestId('vsphere-activity-stale-banner')).not.toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'All, 2' }));
    expect(screen.getByTestId('vsphere-activity-stale-banner')).toBeInTheDocument();

    batch(() => {
      setResources(0, 'sourceStatus', reconcile({ vmware: { status: 'online' } }));
      setResources(0, 'health', reconcile({ verdict: 'ok', reasons: [] }));
    });
    expect(document.querySelectorAll('[data-vsphere-activity-stale="true"]')).toHaveLength(0);
    expect(screen.queryByTestId('vsphere-activity-stale-banner')).not.toBeInTheDocument();
  });

  it('does not mark vSphere activity stale when vCenter is online or pending despite agent staleness', () => {
    const hybridVm = makeVm({
      id: 'vm-hybrid',
      name: 'warehouse-hybrid-01',
      displayName: 'warehouse-hybrid-01',
      sourceStatus: { vmware: { status: 'online' }, agent: { status: 'stale' } },
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '14m' }] },
    });
    const pendingVm = makeVm({
      id: 'vm-pending',
      name: 'warehouse-pending-01',
      displayName: 'warehouse-pending-01',
      sourceStatus: { vmware: { status: 'pending' } },
    });
    const model = buildVmwarePageModel([hybridVm, pendingVm], []);

    renderInRouter(() => (
      <VsphereActivityTable
        activity={model.activity}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
      />
    ));

    expect(model.activity.length).toBeGreaterThan(0);
    expect(document.querySelectorAll('[data-vsphere-activity-stale="true"]')).toHaveLength(0);
    expect(screen.queryByTestId('vsphere-activity-stale-banner')).not.toBeInTheDocument();
  });

  it('names stale vCenter connections longest silence first, deduplicates activity rows, ticks live, and reacts to filters', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 5, 12, 0, 0);
      vi.setSystemTime(now);
      const agoIso = (ms: number) => new Date(now - ms).toISOString();
      const MIN = 60_000;
      const HOUR = 3_600_000;
      const baseChanges = makeVm().recentChanges!;

      const makeScopedVm = (
        id: string,
        connectionId: string,
        connectionName: string,
        sourceStatus: Resource['sourceStatus'],
        extra: Partial<Resource> = {},
      ) =>
        makeVm({
          id,
          name: id,
          displayName: id,
          vmware: {
            entityType: 'vm',
            managedObjectId: id,
            connectionId,
            connectionName,
            vcenterHost: `${connectionId}.local`,
          },
          sourceStatus,
          recentChanges: [
            { ...baseChanges[0], id: `${id}-task`, resourceId: id },
            { ...baseChanges[1], id: `${id}-event`, resourceId: id },
          ],
          ...extra,
        });

      const resources = [
        makeScopedVm('vm-live', 'vc-live', 'Live vCenter', {
          vmware: { status: 'online', lastSeen: agoIso(5_000) },
        }),
        makeScopedVm(
          'vm-eu-1',
          'vc-eu',
          'EU vCenter',
          {
            vmware: { status: 'stale', lastSeen: agoIso(6 * HOUR) },
            agent: { status: 'online', lastSeen: agoIso(5_000) },
          },
          { lastSeen: now - 5_000 },
        ),
        makeScopedVm('vm-eu-2', 'vc-eu', 'EU vCenter', {
          vmware: { status: 'stale', lastSeen: agoIso(3 * HOUR) },
        }),
        makeScopedVm('vm-us', 'vc-us', 'US vCenter', {
          vmware: { status: 'stale', lastSeen: agoIso(2 * HOUR) },
        }),
        makeScopedVm('vm-ap', 'vc-ap', 'AP vCenter', {
          vmware: { status: 'error', lastSeen: agoIso(40 * MIN) },
        }),
        makeScopedVm(
          'vm-dr',
          'vc-dr',
          'DR vCenter',
          { vmware: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
          { health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '21m' }] } },
        ),
      ];

      renderInRouter(() => (
        <VsphereActivityTable
          activity={buildVmwareActivityRows(resources)}
          emptyIcon={<span />}
          emptyTitle="No activity"
          emptyDescription="No activity"
        />
      ));

      const detail = screen.getByTestId('vsphere-activity-stale-banner-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 6 hours ago, US vCenter 2 hours ago and DR vCenter (no report for 21m).',
      );
      // AP vCenter reports an explicit collection error, so it is named in the
      // separate collections-failed banner instead of the stale one.
      expect(detail).not.toHaveTextContent('AP vCenter');
      expect(screen.getByTestId('vsphere-activity-collection-banner')).toHaveTextContent(
        'Some vSphere activity collections failed.',
      );
      const collectionDetail = screen.getByTestId('vsphere-activity-collection-banner-detail');
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 40 mins ago.');
      expect(collectionDetail).not.toHaveTextContent('EU vCenter');
      expect(detail).not.toHaveTextContent('Live vCenter');
      // Each row names its own condition and keeps the reading age, matching the
      // banner that lists its vCenter.
      const rowCue = (vcenter: string) =>
        [...document.querySelectorAll('[data-vsphere-activity-stale]')].find((el) =>
          el.closest('tr')?.textContent?.includes(vcenter),
        );
      expect(rowCue('AP vCenter')).toHaveTextContent('Collection error · 40m');
      expect(rowCue('US vCenter')).toHaveTextContent('Stale data · 2h');

      vi.advanceTimersByTime(61 * MIN);
      expect(detail).toHaveTextContent(
        'Last vCenter reading: EU vCenter 7 hours ago, US vCenter 3 hours ago and DR vCenter (no report for 21m).',
      );
      expect(collectionDetail).toHaveTextContent('Last vCenter reading: AP vCenter 1 hour ago.');

      const search = screen.getByPlaceholderText('Search vSphere activity');
      await fireEvent.input(search, { target: { value: 'vm-dr' } });
      expect(screen.queryByTestId('vsphere-activity-collection-banner')).not.toBeInTheDocument();
      expect(screen.getByTestId('vsphere-activity-stale-banner-detail')).toHaveTextContent(
        'Last vCenter reading: DR vCenter (no report for 21m).',
      );
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('recovers from zero-match filters via inline Reset filters and toolbar Clear filters', async () => {
    renderInRouter(() => (
      <VsphereActivityTable
        activity={buildVmwareActivityRows([makeVm()])}
        emptyIcon={<span />}
        emptyTitle="No activity"
        emptyDescription="No activity"
      />
    ));

    const search = screen.getByPlaceholderText('Search vSphere activity');
    await fireEvent.input(search, { target: { value: 'no-such-activity-xyz' } });
    expect(screen.getByText('No activity matches current filters')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();

    await fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(document.querySelectorAll('[data-vsphere-activity-row]').length).toBeGreaterThan(0);
    expect((search as HTMLInputElement).value).toBe('');
  });
});
