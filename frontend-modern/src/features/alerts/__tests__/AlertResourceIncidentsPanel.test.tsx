import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { MobileAlertHistoryInvestigationDialog } from '../MobileAlertHistoryInvestigationDialog';
import { AlertResourceIncidentsPanel } from '../AlertResourceIncidentsPanel';
import { AlertsAPI } from '@/api/alerts';
import type { Incident } from '@/types/api';
import type { AlertHistoryState } from '../useAlertHistoryState';
import { useAlertResourceIncidentsState } from '../useAlertResourceIncidentsState';
import { aiAvailabilityStore } from '@/stores/aiAvailability';

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; children?: JSX.Element; [key: string]: unknown }) => (
    <a href={props.href} aria-label={props['aria-label'] as string}>
      {props.children}
    </a>
  ),
}));

describe('AlertResourceIncidentsPanel', () => {
  afterEach(() => {
    aiAvailabilityStore.setEnabled(false);
    cleanup();
    vi.restoreAllMocks();
  });

  it.each(['inline', 'mobile drawer'] as const)(
    'retries through the real hook in the %s and retains cached history after a refresh failure',
    async (surface) => {
      let state!: ReturnType<typeof useAlertResourceIncidentsState>;
      const read = vi.spyOn(AlertsAPI, 'getIncidentsForResource');
      read.mockRejectedValueOnce(new Error('history unavailable'));
      render(() => {
        state = useAlertResourceIncidentsState();
        return surface === 'inline' ? (
          <AlertResourceIncidentsPanel state={state as unknown as AlertHistoryState} />
        ) : (
          <MobileAlertHistoryInvestigationDialog
            investigation={{
              kind: 'resource',
              rowKey: 'row-1',
              alert: { resourceName: 'Resource' } as Parameters<
                typeof MobileAlertHistoryInvestigationDialog
              >[0]['investigation']['alert'],
            }}
            state={state as unknown as AlertHistoryState}
            onClose={() => state.setResourceIncidentPanel(null)}
          />
        );
      });

      await state.openResourceIncidentPanel('resource-1', 'Resource', 'row-1');
      expect(screen.getByRole('alert')).toHaveTextContent(/^Failed to load resource incidents\.$/);
      expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
      expect(screen.getAllByText('Resource')).toHaveLength(1);
      expect(screen.queryByText('No incidents recorded for this resource yet.')).toBeNull();

      let resolve!: (incidents: Incident[]) => void;
      read.mockImplementationOnce(
        () =>
          new Promise((done) => {
            resolve = done;
          }),
      );
      const retry = screen.getByRole('button', { name: 'Retry' });
      retry.focus();
      fireEvent.click(retry);
      expect(screen.queryByRole('alert')).toBeNull();
      expect(retry).toHaveAttribute('aria-disabled', 'true');
      expect(retry).toHaveFocus();
      fireEvent.click(retry);
      expect(read).toHaveBeenCalledTimes(2);
      resolve([
        {
          id: 'retained',
          alertIdentifier: 'resource-1::connectivity',
          alertType: 'connectivity',
          level: 'critical',
          resourceId: 'resource-1',
          resourceName: 'Resource',
          status: 'resolved',
          acknowledged: false,
          events: [],
          openedAt: '2026-09-08T00:00:00Z',
          message: 'Retained connection incident',
        },
      ]);
      await waitFor(() => expect(screen.getByText('Retained connection incident')).toBeVisible());
      expect(read).toHaveBeenLastCalledWith('resource-1', 10, { expectedOrgID: 'default' });
      expect(screen.getByRole('button', { name: 'Refresh' })).toBe(retry);
      expect(retry).toHaveFocus();
      expect(retry).toHaveAttribute('aria-disabled', 'false');

      read.mockRejectedValueOnce(new Error('refresh unavailable'));
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await waitFor(() =>
        expect(screen.getByRole('alert')).toHaveTextContent('Failed to load resource incidents'),
      );
      expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull();
      expect(screen.getByText('Retained connection incident')).toBeVisible();
      expect(screen.queryByText('No incidents recorded for this resource yet.')).toBeNull();

      read.mockResolvedValueOnce([]);
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await waitFor(() =>
        expect(screen.getByText('No incidents recorded for this resource yet.')).toBeVisible(),
      );
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.queryByText('Retained connection incident')).toBeNull();
    },
  );

  it('shows persistent read failure without claiming an empty history', () => {
    const [failed, setFailed] = createSignal(true);
    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({ resourceId: 'resource-1', resourceName: 'Resource' }),
            resourceIncidents: () => ({}),
            resourceIncidentLoading: () => ({}),
            resourceIncidentError: () => ({ 'resource-1': failed() }),
            refreshResourceIncidentPanel: vi.fn(),
          } as any
        }
      />
    ));
    const errorAlert = screen.getByRole('alert');
    expect(errorAlert.textContent).toBe('Failed to load resource incidents.');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(errorAlert).toHaveClass('text-red-700', 'dark:text-red-400');
    expect(errorAlert).not.toHaveClass('text-error');
    expect(screen.queryByText('No incidents recorded for this resource yet.')).toBeNull();
    setFailed(false);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('does not surface broad cross-jump links from incident details', () => {
    // Surface link chips into /infrastructure and broad aggregate workspaces
    // were retired with the platform-first migration.
    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({
              resourceId: 'truenas-main',
              resourceName: 'TrueNAS Main',
            }),
            resourceIncidents: () => ({
              'truenas-main': [
                {
                  id: 'incident-1',
                  alertType: 'Storage Health',
                  level: 'critical',
                  status: 'open',
                  acknowledged: false,
                  openedAt: '2026-03-30T09:00:00Z',
                  message: 'Pool tank is DEGRADED',
                  events: [],
                },
              ],
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({ 'truenas-main': false }),
            expandedResourceIncidentIds: () => new Set<string>(),
            resourceIncidentEventFilters: () => new Set<string>(['opened']),
            setResourceIncidentEventFilters: vi.fn(),
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: vi.fn(),
          } as any
        }
        getResource={(resourceId) =>
          resourceId === 'truenas-main'
            ? ({
                id: 'truenas-main',
                type: 'agent',
                name: 'truenas-main',
                displayName: 'TrueNAS Main',
                platformId: 'truenas-main',
                platformType: 'truenas',
                sourceType: 'hybrid',
                status: 'online',
                lastSeen: Date.now(),
                platformData: { sources: ['truenas'] },
              } as any)
            : undefined
        }
      />
    ));

    expect(
      screen.queryByRole('link', { name: 'Open related infrastructure for TrueNAS Main' }),
    ).toBeNull();
    expect(
      screen.queryByRole('link', { name: 'Open related workloads for TrueNAS Main' }),
    ).toBeNull();
    expect(
      screen.queryByRole('link', { name: 'Open related storage for TrueNAS Main' }),
    ).toBeNull();
    expect(
      screen.queryByRole('link', { name: 'Open related recovery for TrueNAS Main' }),
    ).toBeNull();
  });

  it('describes only the open occurrence from its live alert', () => {
    // The recorded message is the breach that opened the occurrence; a
    // threshold alert held below its trigger reads lower now.
    const alertId = 'homelab-minipc::metric-threshold:temperature';
    const occurrence = (overrides: Partial<Incident>): Incident => ({
      id: 'occurrence',
      alertIdentifier: alertId,
      alertType: 'temperature',
      level: 'warning',
      resourceId: 'homelab-minipc',
      resourceName: 'minipc',
      status: 'open',
      acknowledged: false,
      openedAt: '2026-10-06T07:57:44Z',
      message: 'Node temperature at 80.0°C',
      events: [],
      ...overrides,
    });
    const now = Date.now();
    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({ resourceId: 'homelab-minipc', resourceName: 'minipc' }),
            resourceIncidents: () => ({
              'homelab-minipc': [
                occurrence({
                  id: 'open',
                  events: [
                    {
                      id: 'first',
                      type: 'alert_fired',
                      timestamp: '2026-10-06T07:57:44Z',
                      summary: 'Node temperature at 80.0°C',
                    },
                  ],
                }),
                // A cached row still marked open from an earlier start is a
                // different occurrence and must not take this alert's reading.
                occurrence({
                  id: 'cached-earlier',
                  openedAt: '2026-10-04T09:00:00Z',
                  message: 'Node temperature at 81.0°C',
                }),
                occurrence({
                  id: 'closed',
                  status: 'resolved',
                  openedAt: '2026-10-05T07:00:00Z',
                  closedAt: '2026-10-05T08:00:00Z',
                  message: 'Node temperature at 83.0°C',
                }),
              ],
            }),
            activeAlerts: () => ({
              [alertId]: {
                id: alertId,
                type: 'temperature',
                level: 'warning',
                resourceId: 'homelab-minipc',
                resourceName: 'minipc',
                node: 'minipc',
                instance: 'homelab',
                message: 'Node temperature at 80.0°C',
                value: 80,
                threshold: 80,
                startTime: '2026-10-06T07:57:44Z',
                lastSeen: new Date(now - 5 * 60_000).toISOString(),
                acknowledged: false,
                metricStatus: {
                  phase: 'latched',
                  value: 76,
                  unit: '°C',
                  observedAt: new Date(now).toISOString(),
                  trigger: 80,
                  recovery: 75,
                  recoveryDelaySeconds: 300,
                },
              },
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({ 'homelab-minipc': false }),
            expandedResourceIncidentIds: () => new Set<string>(),
            resourceIncidentEventFilters: () => new Set<string>(['alert_fired']),
            setResourceIncidentEventFilters: vi.fn(),
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: vi.fn(),
          } as any
        }
      />
    ));

    const live = screen.getByText(
      'Temperature 76°C now, back under the 80°C alert level. Stays open until it reaches 75°C or lower and stays there for 5 minutes.',
    );
    expect(live).toHaveAttribute(
      'title',
      expect.stringMatching(/^Last reading at or above 80°C: 80°C, /),
    );
    expect(screen.getByRole('button', { name: 'Events (1)' })).toBeVisible();
    expect(screen.queryByText(/Node temperature at 80.0°C/)).toBeNull();
    expect(screen.queryByText('1 event')).toBeNull();
    expect(screen.queryByText('Fired 1')).toBeNull();
    expect(screen.getByText('Node temperature at 83.0°C')).toBeInTheDocument();
    expect(screen.getByText('Node temperature at 81.0°C')).toBeInTheDocument();
    expect(screen.getAllByText(/now, back under the 80°C alert level/)).toHaveLength(1);
  });

  it('reactively reveals and hides the selected resource incident timeline', async () => {
    const [expandedIncidentIds, setExpandedIncidentIds] = createSignal(new Set<string>());
    const [eventFilters, setEventFilters] = createSignal(new Set<string>(['opened', 'resolved']));
    const toggleResourceIncidentDetails = vi.fn((incidentId: string) => {
      setExpandedIncidentIds((current) => {
        const next = new Set(current);
        if (next.has(incidentId)) next.delete(incidentId);
        else next.add(incidentId);
        return next;
      });
    });

    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({
              resourceId: 'node-1',
              resourceName: 'Production node',
              rowKey: 'alert-1-row',
            }),
            resourceIncidents: () => ({
              'node-1': [
                {
                  id: 'incident-1',
                  alertType: 'connectivity',
                  level: 'critical',
                  status: 'resolved',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  closedAt: '2026-08-21T09:05:00Z',
                  message: 'Connection lost',
                  events: [
                    {
                      id: 'event-1',
                      type: 'opened',
                      timestamp: '2026-08-21T09:00:00Z',
                      summary: 'Connectivity incident opened',
                    },
                    {
                      id: 'event-2',
                      type: 'resolved',
                      timestamp: '2026-08-21T09:05:00Z',
                      summary: 'Connectivity restored',
                    },
                  ],
                },
              ],
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({ 'node-1': false }),
            expandedResourceIncidentIds: expandedIncidentIds,
            resourceIncidentEventFilters: eventFilters,
            setResourceIncidentEventFilters: setEventFilters,
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails,
          } as any
        }
        getResource={() => undefined}
      />
    ));

    expect(screen.queryByText('Connectivity incident opened')).not.toBeInTheDocument();

    expect(screen.getByText('Latest: Connectivity restored')).toBeVisible();
    expect(screen.queryByText('2 events')).toBeNull();
    const eventsToggle = screen.getByRole('button', { name: 'Events (2)' });
    expect(eventsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(eventsToggle).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(screen.getByRole('button', { name: 'Refresh' })).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(screen.getByRole('button', { name: 'Close' })).toHaveClass('min-h-11', 'sm:min-h-0');

    await fireEvent.click(eventsToggle);

    expect(toggleResourceIncidentDetails).toHaveBeenCalledWith('incident-1');
    const hideToggle = screen.getByRole('button', { name: 'Hide events' });
    expect(hideToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Connectivity incident opened')).toBeVisible();
    expect(screen.queryByText(/^Latest:/)).toBeNull();
    expect(screen.queryByText('Showing 2 events')).toBeNull();

    setEventFilters(new Set<string>(['resolved']));
    expect(screen.queryByText('Connectivity incident opened')).not.toBeInTheDocument();
    expect(screen.getByText('Connectivity restored')).toBeVisible();

    await fireEvent.click(hideToggle);
    expect(screen.getByRole('button', { name: 'Events (1/2)' })).toBeVisible();
    expect(screen.getByText('Latest: Connectivity restored')).toBeVisible();
    expect(screen.queryByText('Connectivity incident opened')).not.toBeInTheDocument();
  });

  it('omits Go zero-time and invalid closedAt timestamps instead of rendering year 1 or Invalid Date', () => {
    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({ resourceId: 'node-1', resourceName: 'Node 1' }),
            resourceIncidents: () => ({
              'node-1': [
                {
                  id: 'incident-zero',
                  alertType: 'cpu',
                  level: 'warning',
                  status: 'resolved',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  closedAt: '0001-01-01T00:00:00Z',
                  message: 'Zero close timestamp',
                  events: [],
                },
                {
                  id: 'incident-invalid',
                  alertType: 'memory',
                  level: 'warning',
                  status: 'resolved',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  closedAt: 'not-a-date',
                  message: 'Invalid close timestamp',
                  events: [],
                },
              ],
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({ 'node-1': false }),
            expandedResourceIncidentIds: () => new Set<string>(),
            resourceIncidentEventFilters: () => new Set<string>(),
            setResourceIncidentEventFilters: vi.fn(),
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: vi.fn(),
          } as any
        }
      />
    ));

    expect(screen.getByText('Zero close timestamp')).toBeVisible();
    expect(screen.getByText('Invalid close timestamp')).toBeVisible();
    expect(screen.queryByText(/^closed /)).toBeNull();
    expect(screen.queryByText(/Invalid Date/)).toBeNull();
  });

  it('formats alert types and severities, links aria-controls, provides inline Retry, and expands beyond 6 events', async () => {
    const [expandedIncidentIds, setExpandedIncidentIds] = createSignal(new Set<string>(['inc-8']));
    const refreshResourceIncidentPanel = vi.fn();
    const events = Array.from({ length: 8 }, (_, idx) => ({
      id: `ev-${idx + 1}`,
      type: 'note',
      timestamp: `2026-08-21T09:0${idx}:00Z`,
      summary: `Incident event #${idx + 1}`,
    }));

    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({
              resourceId: 'node-1',
              resourceName: 'Node 1',
              rowKey: 'row-1',
            }),
            resourceIncidents: () => ({
              'node-1': [
                {
                  id: 'inc-8',
                  alertIdentifier: 'node-1::disk_temperature',
                  alertType: 'disk_temperature',
                  level: 'critical',
                  status: 'open',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  message: 'Disk hot',
                  events,
                },
              ],
            }),
            resourceIncidentError: () => ({ 'node-1': true }),
            resourceIncidentLoading: () => ({ 'node-1': false }),
            expandedResourceIncidentIds: expandedIncidentIds,
            resourceIncidentEventFilters: () => new Set<string>(['note']),
            setResourceIncidentEventFilters: vi.fn(),
            refreshResourceIncidentPanel,
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: (id: string) =>
              setExpandedIncidentIds((prev) => {
                const next = new Set(prev);
                if (next.has(id)) next.delete(id);
                else next.add(id);
                return next;
              }),
          } as any
        }
      />
    ));

    expect(screen.getByText('Temperature')).toBeVisible();
    expect(screen.getByText('Critical')).toBeVisible();

    const retryBtn = screen.getByRole('button', { name: 'Retry' });
    fireEvent.click(retryBtn);
    expect(refreshResourceIncidentPanel).toHaveBeenCalledOnce();

    const toggleBtn = screen.getByRole('button', { name: 'Hide events' });
    const controlsId = toggleBtn.getAttribute('aria-controls');
    expect(controlsId).toBeTruthy();
    expect(document.getElementById(controlsId!)).toBeInTheDocument();

    expect(screen.queryByText('Incident event #1')).not.toBeInTheDocument();
    expect(screen.getByText('Incident event #8')).toBeVisible();

    const showAllBtn = screen.getByRole('button', { name: 'Show all 8 events' });
    expect(showAllBtn).toHaveClass('text-blue-700', 'dark:text-blue-300');
    fireEvent.click(showAllBtn);
    expect(screen.getByText('Incident event #1')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Show last 6 events' })).toBeVisible();

    fireEvent.click(screen.getByRole('button', { name: 'Show last 6 events' }));
    expect(screen.queryByText('Incident event #1')).not.toBeInTheDocument();
  });

  it('shows a single filtered empty state with inline Show all events recovery and marks Refresh aria-busy', async () => {
    const [expandedIncidentIds, setExpandedIncidentIds] = createSignal(new Set<string>());
    const [eventFilters, setEventFilters] = createSignal(new Set<string>());
    const [loading, setLoading] = createSignal(false);

    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: () => ({
              resourceId: 'node-1',
              resourceName: 'Node 1',
              rowKey: 'row-1',
            }),
            resourceIncidents: () => ({
              'node-1': [
                {
                  id: 'inc-empty-filter',
                  alertIdentifier: 'node-1::cpu',
                  alertType: 'cpu',
                  level: 'critical',
                  status: 'open',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  message: 'CPU high',
                  events: [
                    {
                      id: 'ev-1',
                      type: 'opened',
                      timestamp: '2026-08-21T09:00:00Z',
                      summary: 'CPU threshold exceeded',
                    },
                  ],
                },
              ],
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({ 'node-1': loading() }),
            expandedResourceIncidentIds: expandedIncidentIds,
            resourceIncidentEventFilters: eventFilters,
            setResourceIncidentEventFilters: setEventFilters,
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: (id: string) =>
              setExpandedIncidentIds((prev) => {
                const next = new Set(prev);
                if (next.has(id)) next.delete(id);
                else next.add(id);
                return next;
              }),
          } as any
        }
      />
    ));

    expect(screen.getByRole('button', { name: 'Refresh' })).toHaveAttribute('aria-busy', 'false');
    expect(screen.getAllByText('No matching events.')).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Show all events' })).toBeVisible();

    expect(screen.queryByRole('button', { name: 'Events (0/1)' })).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Show all events' }));
    expect(screen.getByText('CPU threshold exceeded')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Hide events' })).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'Show all events' })).toBeNull();

    setEventFilters(new Set<string>());
    expect(screen.queryByRole('button', { name: 'Hide events' })).toBeNull();
    expect(screen.getAllByText('No matching events.')).toHaveLength(1);
    await fireEvent.click(screen.getByRole('button', { name: 'Show all events' }));
    expect(screen.getByText('CPU threshold exceeded')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Hide events' })).toHaveFocus();

    setLoading(true);
    expect(screen.getByRole('button', { name: 'Refreshing...' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
  });

  it('resets expanded show-all-events state when switching to another resource', () => {
    const [panel, setPanel] = createSignal({ resourceId: 'res-a', resourceName: 'Host A' });
    const [expandedIncidentIds] = createSignal(new Set(['shared-inc-id']));
    const [eventFilters, setEventFilters] = createSignal(new Set(['note']));
    const makeEvents = (prefix: string) =>
      Array.from({ length: 8 }, (_, idx) => ({
        id: `${prefix}-e${idx}`,
        type: 'note',
        timestamp: `2026-08-21T09:0${idx}:00Z`,
        summary: `${prefix} event ${idx}`,
      }));

    render(() => (
      <AlertResourceIncidentsPanel
        state={
          {
            resourceIncidentPanel: panel,
            resourceIncidents: () => ({
              'res-a': [
                {
                  id: 'shared-inc-id',
                  alertType: 'cpu',
                  level: 'warning',
                  status: 'open',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  events: makeEvents('res-a'),
                },
              ],
              'res-b': [
                {
                  id: 'shared-inc-id',
                  alertType: 'cpu',
                  level: 'warning',
                  status: 'open',
                  acknowledged: false,
                  openedAt: '2026-08-21T09:00:00Z',
                  events: makeEvents('res-b'),
                },
              ],
            }),
            resourceIncidentError: () => ({}),
            resourceIncidentLoading: () => ({}),
            expandedResourceIncidentIds: expandedIncidentIds,
            resourceIncidentEventFilters: eventFilters,
            setResourceIncidentEventFilters: setEventFilters,
            refreshResourceIncidentPanel: vi.fn(),
            setResourceIncidentPanel: vi.fn(),
            toggleResourceIncidentDetails: vi.fn(),
          } as any
        }
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Show all 8 events' }));
    expect(screen.getByRole('button', { name: 'Show last 6 events' })).toBeVisible();

    setPanel({ resourceId: 'res-b', resourceName: 'Host B' });
    expect(screen.getByRole('button', { name: 'Show all 8 events' })).toBeVisible();
  });
});
