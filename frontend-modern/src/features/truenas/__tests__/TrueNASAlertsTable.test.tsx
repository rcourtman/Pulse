import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TrueNASAlertsTable } from '@/features/truenas/TrueNASAlertsTable';
import {
  buildTrueNASIncidentRows,
  filterTrueNASIncidents,
} from '@/features/truenas/truenasPageModel';
import type { Resource } from '@/types/resource';

// Record drawers link to the object they are about, which needs a router.
const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));

const makeDisk = (overrides: Partial<Resource> = {}): Resource =>
  ({
    id: 'disk-sdc',
    type: 'physical_disk',
    name: 'sdc',
    displayName: 'sdc',
    parentId: 'pool-archive',
    parentName: 'archive',
    status: 'degraded',
    platformType: 'truenas',
    platformScopes: ['truenas'],
    truenas: { hostname: 'nas-primary' },
    physicalDisk: {
      devPath: '/dev/sdc',
      serial: 'WD-WX12A3456',
      health: 'DEGRADED',
      storageGroup: 'archive',
    },
    incidents: [
      {
        code: 'smart',
        severity: 'warning',
        source: 'SMART',
        summary: 'Device /dev/sdc has SMART test failures.',
        startedAt: '2026-05-21T16:03:00Z',
      },
    ],
    incidentAction: 'Investigate disk health and schedule replacement if degradation continues',
    ...overrides,
  }) as Resource;

afterEach(() => {
  cleanup();
});

describe('TrueNASAlertsTable', () => {
  it('refreshes an expanded incident through critical escalation and recovery', async () => {
    const disk = makeDisk();
    const [resources, setResources] = createSignal([disk]);
    renderInRouter(() => (
      <TrueNASAlertsTable
        incidents={buildTrueNASIncidentRows(resources())}
        scope={resources()}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No active provider incidents"
        showToolbar={false}
      />
    ));

    await fireEvent.click(screen.getByText('Device /dev/sdc has SMART test failures.'));
    expect(
      within(screen.getByTestId('truenas-alert-detail')).getAllByText('Warning').length,
    ).toBeGreaterThan(0);

    setResources([
      makeDisk({
        incidents: [
          {
            ...disk.incidents![0],
            severity: 'critical',
            summary: 'Device /dev/sdc has failed.',
          },
        ],
      }),
    ]);

    const detail = within(await screen.findByTestId('truenas-alert-detail'));
    expect(detail.getAllByText('Critical').length).toBeGreaterThan(0);
    expect(detail.queryByText('Warning')).not.toBeInTheDocument();
    expect(detail.getByText('Device /dev/sdc has failed.')).toBeInTheDocument();
    expect(detail.getByText('disk-sdc')).toBeInTheDocument();
    expect(detail.getByText('SMART')).toBeInTheDocument();

    setResources([makeDisk({ status: 'online', incidents: [] })]);
    expect(await screen.findByText('No active provider incidents')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-alert-detail')).not.toBeInTheDocument();
    expect(screen.queryByText('Device /dev/sdc has failed.')).not.toBeInTheDocument();
  });

  it('removes recovered details without hiding another active incident', async () => {
    const disk = makeDisk();
    const otherDisk = makeDisk({
      id: 'disk-sdd',
      name: 'sdd',
      displayName: 'sdd',
      incidents: [
        {
          ...disk.incidents![0],
          summary: 'Device /dev/sdd has SMART test failures.',
        },
      ],
    });
    const [resources, setResources] = createSignal([disk, otherDisk]);
    renderInRouter(() => (
      <TrueNASAlertsTable
        incidents={buildTrueNASIncidentRows(resources())}
        scope={resources()}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No active provider incidents"
        showToolbar={false}
      />
    ));

    await fireEvent.click(screen.getByText('Device /dev/sdc has SMART test failures.'));
    expect(
      within(screen.getByTestId('truenas-alert-detail')).getByText('disk-sdc'),
    ).toBeInTheDocument();

    setResources([makeDisk({ status: 'online', incidents: [] }), otherDisk]);
    expect(await screen.findByText('Device /dev/sdd has SMART test failures.')).toBeInTheDocument();
    expect(screen.queryByTestId('truenas-alert-detail')).not.toBeInTheDocument();
    expect(screen.queryByText('Device /dev/sdc has SMART test failures.')).not.toBeInTheDocument();
    expect(screen.queryByText('No active provider incidents')).not.toBeInTheDocument();

    await fireEvent.click(screen.getByText('Device /dev/sdd has SMART test failures.'));
    const detail = within(screen.getByTestId('truenas-alert-detail'));
    expect(detail.getByText('disk-sdd')).toBeInTheDocument();
    expect(detail.queryByText('disk-sdc')).not.toBeInTheDocument();
  });

  it('opens inline native alert details for TrueNAS incident rows', async () => {
    const disk = makeDisk();
    const incidents = buildTrueNASIncidentRows([disk]);

    renderInRouter(() => (
      <TrueNASAlertsTable
        incidents={incidents}
        scope={[disk]}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No alerts"
        showToolbar={false}
      />
    ));

    const row = screen.getByText('Device /dev/sdc has SMART test failures.').closest('tr');
    expect(row).toBeTruthy();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await fireEvent.click(row!);

    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.queryByTestId('resource-detail-drawer')).not.toBeInTheDocument();
    const detail = within(screen.getByTestId('truenas-alert-detail'));
    expect(detail.getByRole('heading', { level: 2 })).toHaveTextContent('sdc');
    // The drawer opens the Storage tab narrowed to the disk the alert is about.
    expect(detail.getByRole('link', { name: /^Open / })).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/truenas\/storage\?q=/),
    );
    expect(detail.getByText('Alert')).toBeInTheDocument();
    expect(detail.getByText('Source')).toBeInTheDocument();
    expect(detail.getByText('Affected resource')).toBeInTheDocument();
    expect(detail.getByText('Action')).toBeInTheDocument();
    expect(detail.getByText('Severity')).toBeInTheDocument();
    expect(detail.getAllByText('Warning').length).toBeGreaterThan(0);
    expect(detail.getByText('Provider')).toBeInTheDocument();
    expect(detail.getByText('SMART')).toBeInTheDocument();
    expect(detail.getByText('Resource ID')).toBeInTheDocument();
    expect(detail.getByText('disk-sdc')).toBeInTheDocument();
    expect(
      detail.getByText('Investigate disk health and schedule replacement if degradation continues'),
    ).toBeInTheDocument();

    await fireEvent.click(detail.getByRole('button', { name: /^Collapse .* details$/ }));

    expect(screen.queryByTestId('truenas-alert-detail')).not.toBeInTheDocument();
    expect(row).not.toHaveAttribute('aria-expanded');
    expect(row?.querySelector('[data-row-action="true"]')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });

  it('surfaces collection-error cue, search matches, and drawer notice on failing TrueNAS alerts and clears them on recovery', async () => {
    const failedDisk = makeDisk({
      sourceStatus: {
        truenas: { status: 'error', error: 'websocket handshake timed out' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
    });
    const unauthorizedDisk = makeDisk({
      id: 'disk-sde',
      name: 'sde',
      displayName: 'sde',
      sourceStatus: {
        truenas: { status: 'unauthorized', lastSeen: '0001-01-01T00:00:00Z' },
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
      incidents: [
        {
          code: 'smart',
          severity: 'warning',
          source: 'SMART',
          summary: 'Device /dev/sde pending sectors.',
          startedAt: '2026-05-21T16:08:00Z',
        },
      ],
    });
    const freshDisk = makeDisk({
      id: 'disk-sdd',
      name: 'sdd',
      displayName: 'sdd',
      sourceStatus: { truenas: { status: 'online' } },
      incidents: [
        {
          code: 'smart',
          severity: 'warning',
          source: 'SMART',
          summary: 'Device /dev/sdd temperature warning.',
          startedAt: '2026-05-21T16:10:00Z',
        },
      ],
    });
    const [resources, setResources] = createSignal([failedDisk, unauthorizedDisk, freshDisk]);
    const rows = buildTrueNASIncidentRows(resources());
    expect(filterTrueNASIncidents(rows, 'websocket handshake timed out', 'all')).toHaveLength(1);
    expect(filterTrueNASIncidents(rows, 'collection error', 'all')).toHaveLength(2);
    expect(filterTrueNASIncidents(rows, 'stale data', 'all')).toHaveLength(2);

    renderInRouter(() => (
      <TrueNASAlertsTable
        incidents={buildTrueNASIncidentRows(resources())}
        scope={resources()}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No alerts"
        showToolbar={false}
      />
    ));

    const failedRow = screen.getByText('Device /dev/sdc has SMART test failures.').closest('tr')!;
    const unauthorizedRow = screen.getByText('Device /dev/sde pending sectors.').closest('tr')!;
    const freshRow = screen.getByText('Device /dev/sdd temperature warning.').closest('tr')!;
    const failedCue = within(failedRow).getByText('Collection error · 22m');
    expect(failedCue).toHaveAttribute('data-platform-alert-stale', 'truenas');
    expect(failedCue).toHaveClass('whitespace-normal');
    expect(within(unauthorizedRow).getByText('Collection error')).toHaveAttribute(
      'data-platform-alert-stale',
      'truenas',
    );
    expect(within(unauthorizedRow).queryByText(/43m/)).not.toBeInTheDocument();
    expect(within(freshRow).queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();

    await fireEvent.click(failedRow);
    const notice = screen.getByTestId('truenas-alert-stale-readings-notice');
    expect(notice).toHaveTextContent('Collection error.');
    expect(notice).toHaveTextContent('TrueNAS collection error: websocket handshake timed out');
    expect(notice).toHaveTextContent('last report 22m ago');

    setResources([
      makeDisk({
        ...failedDisk,
        sourceStatus: { truenas: { status: 'online' } },
        health: { verdict: 'attention', reasons: [] },
      }),
      makeDisk({
        ...unauthorizedDisk,
        sourceStatus: { truenas: { status: 'online' } },
        health: { verdict: 'attention', reasons: [] },
      }),
      freshDisk,
    ]);

    await waitFor(() => {
      expect(screen.queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();
      expect(screen.queryByTestId('truenas-alert-stale-readings-notice')).not.toBeInTheDocument();
    });
  });

  it('keeps Stale data fallback for single-source health staleness while ignoring unrelated stale agents', async () => {
    const onlineHealthStaleDisk = makeDisk({
      sourceStatus: {
        truenas: { status: 'online' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const hybridAgentStaleDisk = makeDisk({
      id: 'truenas-disk-sdd',
      name: 'sdd',
      displayName: 'sdd',
      incidents: [
        {
          provider: 'truenas',
          nativeId: 'alert-hybrid-disk',
          code: 'truenas_disk_smart',
          severity: 'warning',
          source: 'SMART',
          summary: 'Device /dev/sdd reallocated sector warning.',
          startedAt: '2026-05-20T12:15:00Z',
        },
      ],
      sourceStatus: {
        truenas: { status: 'online' },
        agent: { status: 'stale' },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '19m' }],
      },
    });
    const rows = buildTrueNASIncidentRows([onlineHealthStaleDisk, hybridAgentStaleDisk]);
    expect(filterTrueNASIncidents(rows, 'stale data', 'all')).toHaveLength(1);
    expect(filterTrueNASIncidents(rows, 'no truenas report for 19m', 'all')).toHaveLength(1);

    renderInRouter(() => (
      <TrueNASAlertsTable
        incidents={rows}
        scope={[onlineHealthStaleDisk, hybridAgentStaleDisk]}
        emptyIcon={<span />}
        emptyTitle="No alerts"
        emptyDescription="No alerts"
        showToolbar={false}
      />
    ));

    const staleRow = screen.getByText('Device /dev/sdc has SMART test failures.').closest('tr')!;
    expect(within(staleRow).getByText('Stale data · 19m')).toHaveAttribute(
      'data-platform-alert-stale',
      'truenas',
    );
    const hybridRow = screen
      .getByText('Device /dev/sdd reallocated sector warning.')
      .closest('tr')!;
    expect(within(hybridRow).queryByText(/Stale data|Collection error/)).not.toBeInTheDocument();

    await fireEvent.click(staleRow);
    const notice = screen.getByTestId('truenas-alert-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent(
      'No TrueNAS report for 19m — showing the last values received.',
    );
  });

  it('ticks TrueNAS alert stale cues and open drawer notices live from sourceStatus.truenas.lastSeen', async () => {
    vi.useFakeTimers();
    try {
      const now = Date.UTC(2026, 11, 6, 12, 0, 0);
      vi.setSystemTime(now);
      const liveStaleDisk = makeDisk({
        sourceStatus: {
          truenas: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
        },
      });

      renderInRouter(() => (
        <TrueNASAlertsTable
          incidents={buildTrueNASIncidentRows([liveStaleDisk])}
          scope={[liveStaleDisk]}
          emptyIcon={<span />}
          emptyTitle="No alerts"
          emptyDescription="No alerts"
          showToolbar={false}
        />
      ));

      const staleRow = screen.getByText('Device /dev/sdc has SMART test failures.').closest('tr')!;
      expect(within(staleRow).getByText('Stale data · 25m')).toHaveAttribute(
        'data-platform-alert-stale',
        'truenas',
      );

      await fireEvent.click(staleRow);
      const notice = screen.getByTestId('truenas-alert-stale-readings-notice');
      expect(notice).toHaveTextContent('last report 25m ago');

      vi.advanceTimersByTime(60_000);
      expect(within(staleRow).getByText('Stale data · 26m')).toBeInTheDocument();
      expect(notice).toHaveTextContent('last report 26m ago');
    } finally {
      vi.useRealTimers();
    }
  });
});
