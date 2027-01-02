import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import type { Component, JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolRoundCheck, PatrolRounds } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolRounds: vi.fn(),
  getPatrolRoundChecks: vi.fn(),
  getPatrolLog: vi.fn(),
  changePatrolRounds: vi.fn(),
  getPatrolObjectives: vi.fn(),
}));
const found = vi.hoisted(() => ({
  resources: [] as unknown[],
  findings: [] as unknown[],
  error: null as string | null,
  approvalsLoading: false,
}));
const access = vi.hoisted(() => ({ canManage: true }));
const build = vi.hoisted(() => ({ summary: false, preview: false, shown: true }));

vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => feature !== 'summary' || build.summary,
  isFeatureInPreview: (feature: string) => feature === 'patrolWithoutAI' && build.preview,
  getFeatureAvailability: () => (build.shown ? 'on' : 'off'),
}));
vi.mock('@/api/patrol', () => api);
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get patrolFindings() {
      return found.findings;
    },
    get patrolFindingsError() {
      return found.error;
    },
    get approvalsLoading() {
      return found.approvalsLoading;
    },
    patrolPendingApprovals: [],
    approvalsReadState: 'ready',
  },
}));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources: () => found.resources }),
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanActOnPatrolActions: () => access.canManage,
  sessionCanManagePatrolObjectives: () => access.canManage,
  sessionCanOpenPatrolSettingsLinks: () => access.canManage,
}));

import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { describePatrolPresence } from '../patrolPresence';
import { PatrolHandledPanel, PatrolLogPanel } from '../PatrolLogPanel';
import { PatrolMorePanel } from '../PatrolMorePanel';
import { PatrolPageHeader } from '../PatrolPageHeader';
import { PatrolChecksPanel } from '../PatrolChecksPanel';
import { PatrolRoundsPanel } from '../PatrolRoundsPanel';
import { listPatrolNeeds, patrolCheckFound, patrolCheckTotals } from '../patrolNeeds';
import { ResourcePatrolChecks } from '../ResourcePatrolChecks';

const issue = (id: string, summary: string, accepted = false): PatrolRoundCheck => ({
  id,
  state: 'attention',
  summary,
  ...(accepted ? { accepted } : {}),
});

const round = (overrides: Partial<PatrolRounds> = {}): PatrolRounds => ({
  enabled: true,
  completed_at: '2026-12-23T10:00:00Z',
  interval_seconds: 300,
  total: 4,
  attention: 2,
  checks: [
    { id: 'backup', ok: 1, notes: 1, attention: 1, unknown: 0 },
    { id: 'running', ok: 4, notes: 0, attention: 0, unknown: 0 },
    {
      id: 'security_updates',
      ok: 0,
      notes: 0,
      attention: 2,
      unknown: 1,
      gaps: [{ summary: 'Update checks are off.', resource_ids: ['nas'] }],
    },
  ],
  resources: [
    {
      resource_id: 'pihole',
      name: 'Pi-hole',
      type: 'system-container',
      state: 'attention',
      issues: [
        issue('security_updates', '3 security updates have waited 9 days.'),
        issue('backup', 'The last backup is 40 days old.'),
      ],
    },
    {
      resource_id: 'plex',
      name: 'Plex',
      type: 'vm',
      state: 'attention',
      issues: [issue('security_updates', '1 security update has waited 8 days.')],
    },
    {
      resource_id: 'old',
      name: 'Old box',
      type: 'vm',
      state: 'ok',
      issues: [issue('os_support', 'Debian 10 is no longer supported.', true)],
    },
  ],
  ...overrides,
});

const finding = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  status: 'active',
  severity: 'warning',
  category: 'reliability',
  resourceId: id,
  resourceName: id,
  title: `Problem on ${id}`,
  description: `What is wrong with ${id}.`,
  ...overrides,
});

const show = async (ui: Component | (() => JSX.Element), rounds: PatrolRounds = round()) => {
  api.getPatrolRounds.mockResolvedValue(rounds);
  await patrolRoundsStore.refresh();
  return render(() => (
    <Router>
      <Route path="*" component={ui} />
    </Router>
  ));
};

beforeEach(() => {
  vi.clearAllMocks();
  access.canManage = true;
  build.summary = false;
  found.findings = [];
  found.resources = [];
  found.error = null;
  found.approvalsLoading = false;
  patrolRoundsStore.clear();
  api.getPatrolLog.mockResolvedValue([]);
  api.getPatrolRoundChecks.mockResolvedValue([]);
});
afterEach(cleanup);

const checkRow = (id: string) =>
  screen.getByTestId('patrol-checks').querySelector<HTMLElement>(`[data-check="${id}"]`)!;
const cells = (id: string) =>
  [...checkRow(id).querySelectorAll('td')].map((cell) => cell.textContent);

describe('what needs you', () => {
  it('puts a backup that failed ahead of what can wait, apart from one that is old', () => {
    const backups = (id: string, failed: boolean) => ({
      ...{ resource_id: id, name: id, type: 'vm', state: 'attention' as const },
      issues: [
        issue('security_updates', 'Waiting.'),
        { ...issue('backup', failed ? 'Failed.' : 'Old.'), failed },
      ],
    });
    const needs = listPatrolNeeds(
      round({ resources: [backups('a', true), backups('b', true), backups('c', false)] }),
      [],
    );
    expect(needs.map((need) => need.key)).toEqual(['backup-failed', 'security_updates', 'backup']);
    expect(needs[0]).toMatchObject({
      group: { id: 'backup', title: 'The last backup of 2 systems failed' },
    });
  });

  it('groups the same problem and puts security ahead of backups', async () => {
    await show(PatrolRoundsPanel);
    const panel = screen.getByTestId('patrol-rounds');
    const found = [...panel.querySelectorAll('[data-check]')].map((item) =>
      item.getAttribute('data-check'),
    );
    expect(found).toEqual(['security_updates', 'backup']);
    expect(
      screen.getByText('2 systems have had security updates waiting for over a week'),
    ).toBeInTheDocument();
    expect(screen.getByText('1 you said is fine')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Let Patrol keep them updated' })).toHaveAttribute(
      'href',
      '/patrol/protection?keep-updated=security_updates',
    );
  });

  it('puts installs that stopped halfway first, and offers no updates for them', async () => {
    const half = issue('packages', 'An earlier install did not finish.');
    const [pihole, plex] = round().resources;
    await show(
      PatrolRoundsPanel,
      round({
        resources: [
          { ...pihole, issues: [issue('backup', 'The last backup is 40 days old.'), half] },
          { ...plex, issues: [half] },
        ],
      }),
    );
    const panel = screen.getByTestId('patrol-rounds');
    expect(panel.querySelector('[data-check]')).toHaveAttribute('data-check', 'packages');
    expect(panel).toHaveTextContent('2 systems have an install that stopped halfway');
    expect(screen.queryByRole('link', { name: 'Let Patrol keep them updated' })).toBeNull();
  });

  it('names a guest once, and not again for the agent inside it', async () => {
    const [guest] = round().resources;
    await show(
      PatrolRoundsPanel,
      round({ resources: [guest, { ...guest, resource_id: 'agent', repeats: true }] }),
    );
    const panel = within(screen.getByTestId('patrol-rounds'));
    expect(panel.getAllByText('Pi-hole', { selector: 'summary *' })).toHaveLength(2);
    expect(panel.queryByText(/2 systems/)).toBeNull();
  });

  it('lets someone say a problem is fine', async () => {
    api.changePatrolRounds.mockResolvedValue(round());
    await show(PatrolRoundsPanel);
    fireEvent.click(screen.getByRole('button', { name: 'This is fine: Pi-hole, Backups' }));
    await waitFor(() =>
      expect(api.changePatrolRounds).toHaveBeenCalledWith({
        resource_id: 'pihole',
        check: 'backup',
        accepted: true,
      }),
    );
  });

  it('says so when saving that fails', async () => {
    api.changePatrolRounds.mockRejectedValue(new Error('No connection'));
    await show(PatrolRoundsPanel);
    fireEvent.click(screen.getByRole('button', { name: 'This is fine: Pi-hole, Backups' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('No connection');
  });

  it('offers no change to someone who only watches', async () => {
    access.canManage = false;
    await show(PatrolRoundsPanel);
    expect(screen.queryByRole('button', { name: /This is fine/ })).toBeNull();
  });

  it('gives the healthy answer once without an empty Needs you section', async () => {
    await show(PatrolRoundsPanel, round({ attention: 0, checks: [], resources: [] }));
    expect(screen.getByText('Everything Patrol checked is in order.')).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Needs you' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
  });

  it('waits for a pending approval read before giving the healthy answer', async () => {
    found.approvalsLoading = true;
    await show(PatrolRoundsPanel, round({ attention: 0, checks: [], resources: [] }));
    expect(screen.queryByText('Everything Patrol checked is in order.')).toBeNull();
  });

  it.each([false, true])(
    'keeps a gap visible through recovery with Summary %s',
    async (summary) => {
      build.summary = summary;
      const backup = { id: 'backup', ok: 3, notes: 0, attention: 0, unknown: 1 };
      const gap = { summary: 'No backup information.', resource_ids: ['nas'] };
      const checked = round({ attention: 0, resources: [], checks: [{ ...backup, gaps: [gap] }] });
      await show(
        () => (
          <>
            <PatrolRoundsPanel />
            <PatrolChecksPanel />
          </>
        ),
        checked,
      );
      const answer = () => screen.queryByText('Everything Patrol checked is in order.');
      expect(answer()).toBeNull();
      expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
      expect(within(checkRow('backup')).getByText('1 not checked')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Backups' }));
      expect(screen.getByText(gap.summary)).toBeVisible();

      api.getPatrolRounds.mockResolvedValue({
        ...checked,
        checks: [{ ...backup, ok: 4, unknown: 0 }],
      });
      await patrolRoundsStore.refresh();
      expect(screen.queryByText(gap.summary)).toBeNull();
      expect(cells('backup')).toContain('All fine');
      if (summary) expect(answer()).toBeNull();
      else expect(answer()).toBeVisible();
    },
  );

  it.each([undefined, '2026-12-23T10:00:00Z'])(
    'does not reassure before checking anything (completed at %s)',
    async (completed_at) => {
      await show(
        PatrolRoundsPanel,
        round({ completed_at, total: 0, attention: 0, checks: [], resources: [] }),
      );
      expect(screen.queryByText('Everything Patrol checked is in order.')).toBeNull();
      expect(screen.queryByTestId('patrol-rounds')).toBeNull();
    },
  );

  it('keeps the way back to an accepted problem when it is the only item', async () => {
    const accepted = round().resources.filter((resource) => resource.resource_id === 'old');
    await show(PatrolRoundsPanel, round({ attention: 0, checks: [], resources: accepted }));
    expect(screen.queryByText('Everything Patrol checked is in order.')).toBeNull();
    fireEvent.click(screen.getByText('1 you said is fine'));
    expect(screen.getByRole('button', { name: /^Ask me again: Old box/ })).toBeVisible();
  });

  it('does not call things in order while updates wait or cannot be seen', async () => {
    const pihole = { resource_id: 'pihole', name: 'Pi-hole', type: 'vm', state: 'ok' as const };
    await show(
      PatrolRoundsPanel,
      round({
        attention: 0,
        checks: [
          {
            id: 'security_updates',
            ok: 1,
            notes: 1,
            attention: 0,
            unknown: 1,
            noted: [{ summary: '2 security updates are waiting.', resource_ids: ['pihole'] }],
            gaps: [{ summary: 'Update checks are off.', resource_ids: ['nas'] }],
          },
        ],
        resources: [pihole],
      }),
    );
    expect(screen.queryByText('Everything Patrol checked is in order.')).toBeNull();
    expect(screen.queryByText('Nothing needs you right now.')).toBeNull();
    expect(screen.getByText(/Security updates are waiting on Pi-hole\./)).toBeInTheDocument();
    expect(screen.getByText(/can't see security updates on 1 of 3 systems\./)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Let Patrol install them' })).toHaveAttribute(
      'href',
      '/patrol/protection?keep-updated=security_updates',
    );
    expect(screen.getByRole('link', { name: 'See what each one needs' })).toHaveAttribute(
      'href',
      '/patrol/protection#update-gaps',
    );
  });

  it('does not offer to install what a stuck schedule already covers', async () => {
    await show(
      PatrolRoundsPanel,
      round({
        checks: [
          {
            id: 'security_updates',
            ok: 0,
            notes: 1,
            attention: 0,
            unknown: 0,
            noted: [{ summary: '1 security update waiting.', resource_ids: ['pve'] }],
          },
        ],
        resources: [
          {
            resource_id: 'pve',
            name: 'pve',
            type: 'agent',
            state: 'attention',
            issues: [issue('automatic_updates', 'Commands are off.')],
          },
        ],
      }),
    );
    expect(screen.queryByText(/Security updates are waiting/)).toBeNull();
  });

  it('does not offer to update a Proxmox machine', async () => {
    const waiting = (...ids: string[]) =>
      round({
        checks: [
          {
            id: 'security_updates',
            ok: 0,
            notes: ids.length,
            attention: 0,
            unknown: 0,
            noted: [{ summary: '1 security update waiting.', resource_ids: ids }],
          },
        ],
        resources: ids.map((id) => ({
          resource_id: id,
          name: id,
          type: 'agent',
          state: 'note' as const,
        })),
      });
    const before = found.resources;
    found.resources = [{ id: 'pve', type: 'agent', name: 'pve', proxmox: {} }] as typeof before;
    await show(PatrolRoundsPanel, waiting('pve'));
    expect(screen.getByText(/Security updates are waiting on pve\./)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Let Patrol install them/ })).toBeNull();
    cleanup();
    await show(PatrolRoundsPanel, waiting('pve', 'nas'));
    expect(screen.getByRole('link', { name: /Let Patrol install them/ })).toBeInTheDocument();
    found.resources = before;
  });

  it('leads to the schedules that cannot run', async () => {
    const stuck = "Patrol can't keep it updated. Commands are off.";
    await show(
      PatrolRoundsPanel,
      round({
        resources: [
          {
            resource_id: 'pve',
            name: 'pve',
            type: 'agent',
            state: 'attention',
            issues: [issue('automatic_updates', stuck)],
          },
        ],
      }),
    );
    expect(screen.getByRole('link', { name: 'Open the update schedule' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
  });

  it('puts what a finding calls critical first, in the same list', async () => {
    found.findings = [
      finding('gateway'),
      finding('tank', { severity: 'critical', category: 'capacity' }),
      finding('old', { status: 'resolved' }),
    ];
    await show(() => <PatrolRoundsPanel review={(item) => <p>Review of {item.id}</p>} />);
    const rows = [...screen.getByTestId('patrol-rounds').querySelectorAll('ul:first-of-type > li')];
    expect(rows[0]).toHaveTextContent('Problem on tankUrgent');
    expect(screen.getByText('Problem on gateway')).toBeInTheDocument();
    expect(screen.queryByText('Problem on old')).toBeNull();
    // The review is only drawn for a row somebody opens.
    expect(screen.queryByText('Review of tank')).toBeNull();
    const row = rows[0].querySelector('details')!;
    row.open = true;
    fireEvent(row, new Event('toggle'));
    expect(screen.getByText('Review of tank')).toBeInTheDocument();
  });

  it('shows findings where the everyday checks are off', async () => {
    found.findings = [finding('tank')];
    await show(
      PatrolRoundsPanel,
      round({ enabled: false, completed_at: undefined, resources: [] }),
    );
    expect(screen.getByText('Problem on tank')).toBeInTheDocument();
  });

  it('does not call things fine when it could not load what it found', async () => {
    found.error = 'Failed to fetch';
    await show(PatrolRoundsPanel, round({ attention: 0, resources: [] }));
    expect(screen.queryByText('Everything Patrol checked is in order.')).toBeNull();
    expect(screen.getByText(/this list may be incomplete/)).toBeInTheDocument();
  });

  it('names one problem once, whoever noticed it', () => {
    const needs = listPatrolNeeds(round(), [finding('pihole', { category: 'backup' })] as never);
    expect(needs.map((need) => need.key)).toEqual(['pihole', 'security_updates']);
    // An open port is not a missing update.
    const other = listPatrolNeeds(round(), [finding('plex', { category: 'security' })] as never);
    expect(other).toHaveLength(3);
  });

  it('says so when it cannot see most of the updates', async () => {
    const blind = { id: 'security_updates', ok: 3, notes: 0, attention: 0, unknown: 60 };
    await show(PatrolRoundsPanel, round({ checks: [blind], resources: [] }));
    expect(screen.getByText(/can't see security updates on 60 of 63 systems/)).toBeInTheDocument();
  });
});

describe('what Patrol checks', () => {
  it('does not call something fine that a finding calls a problem', () => {
    const totals = patrolCheckTotals(round(), [finding('plex')] as never);
    expect(totals.find((check) => check.id === 'running')).toMatchObject({ ok: 3, attention: 1 });
    expect(totals.find((check) => check.id === 'backup')).toMatchObject({ ok: 1, attention: 1 });
  });

  it('removes a promoted resource from gaps and skips repeated inside-guest agents', async () => {
    const data = round({
      checks: [
        {
          id: 'disk',
          ok: 2,
          notes: 0,
          attention: 0,
          unknown: 2,
          gaps: [{ summary: 'Disk telemetry was unavailable.', resource_ids: ['nas', 'db'] }],
        },
        {
          id: 'backup',
          ok: 1,
          notes: 2,
          attention: 0,
          unknown: 0,
          noted: [{ summary: 'Backup is 14 days old.', resource_ids: ['nas', 'db'] }],
        },
      ],
      resources: [
        { resource_id: 'nas', name: 'nas', type: 'vm', state: 'ok' },
        { resource_id: 'db', name: 'db', type: 'vm', state: 'ok' },
        { resource_id: 'app', name: 'app', type: 'vm', state: 'ok' },
        { resource_id: 'app-agent', name: 'app', type: 'agent', state: 'ok', repeats: true },
      ],
    });
    found.findings = [
      finding('nas', { id: 'f-disk', category: 'capacity', title: '/data on nas is 98% full' }),
      finding('nas', { id: 'f-backup', category: 'backup', title: 'Backups stalled on nas' }),
      finding('app-agent', {
        id: 'f-repeat',
        category: 'capacity',
        title: 'Repeated agent /var is 96% full',
      }),
    ];

    const totals = patrolCheckTotals(data, found.findings as never);
    expect(totals.find((check) => check.id === 'disk')).toMatchObject({
      ok: 2,
      attention: 1,
      unknown: 1,
      gaps: [{ summary: 'Disk telemetry was unavailable.', resource_ids: ['db'] }],
    });
    expect(totals.find((check) => check.id === 'backup')).toMatchObject({
      ok: 1,
      notes: 1,
      attention: 1,
      noted: [{ summary: 'Backup is 14 days old.', resource_ids: ['db'] }],
    });

    await show(PatrolChecksPanel, data);
    expect(cells('disk')).toEqual(['Disk space', '1 needs you1 not checked', '1', '-', '1', '2']);
    fireEvent.click(within(checkRow('disk')).getByRole('button'));
    const detail = document.getElementById(
      within(checkRow('disk')).getByRole('button').getAttribute('aria-controls')!,
    )!;
    const section = (title: string) =>
      within(within(detail).getByRole('heading', { name: new RegExp(`^${title}`) }).parentElement!);
    expect(section('Needs you').getByText('/data on nas is 98% full')).toBeInTheDocument();
    expect(section('Needs you').getByText('nas')).toBeInTheDocument();
    expect(section('Not checked').getByText('db')).toBeInTheDocument();
    expect(section('Not checked').queryByText('nas')).toBeNull();
  });

  it('counts a host reliability finding once even when health has a note, gap, or issue', () => {
    const base = {
      checks: [
        { id: 'running', ok: 2, notes: 0, attention: 0, unknown: 0 },
        {
          id: 'health',
          ok: 0,
          notes: 1,
          attention: 0,
          unknown: 0,
          noted: [{ summary: 'RAID array md0 is rebuilding.', resource_ids: ['pve-host'] }],
        },
      ],
      resources: [
        { resource_id: 'pve-host', name: 'pve-host', type: 'agent', state: 'ok' as const },
        { resource_id: 'vm-1', name: 'vm-1', type: 'vm', state: 'ok' as const },
      ],
    };
    const reliability = [finding('pve-host', { category: 'reliability', title: 'Host restarted' })];

    const withNote = patrolCheckTotals(round(base), reliability as never);
    expect(withNote.find((check) => check.id === 'running')).toMatchObject({ ok: 1, attention: 1 });
    expect(withNote.find((check) => check.id === 'health')).toMatchObject({
      notes: 1,
      attention: 0,
      noted: [{ summary: 'RAID array md0 is rebuilding.', resource_ids: ['pve-host'] }],
    });
    expect(patrolCheckFound(round(base), reliability as never, 'health')).toEqual([]);

    const withHealthGap = round({
      ...base,
      checks: [
        base.checks[0],
        {
          id: 'health',
          ok: 0,
          notes: 0,
          attention: 0,
          unknown: 1,
          gaps: [{ summary: 'RAID status unavailable.', resource_ids: ['pve-host'] }],
        },
      ],
    });
    const gapTotals = patrolCheckTotals(withHealthGap, reliability as never);
    expect(gapTotals.find((check) => check.id === 'running')).toMatchObject({
      ok: 1,
      attention: 1,
    });
    expect(gapTotals.find((check) => check.id === 'health')).toMatchObject({
      unknown: 1,
      attention: 0,
      gaps: [{ summary: 'RAID status unavailable.', resource_ids: ['pve-host'] }],
    });

    const withHealthIssue = round({
      checks: [base.checks[0], { id: 'health', ok: 0, notes: 0, attention: 1, unknown: 0 }],
      resources: [
        {
          resource_id: 'pve-host',
          name: 'pve-host',
          type: 'agent',
          state: 'attention',
          issues: [issue('health', 'RAID array md0 is degraded.')],
        },
        base.resources[1],
      ],
    });
    const issueTotals = patrolCheckTotals(withHealthIssue, reliability as never);
    expect(issueTotals.find((check) => check.id === 'running')).toMatchObject({
      ok: 2,
      attention: 0,
    });
    expect(issueTotals.find((check) => check.id === 'health')).toMatchObject({ attention: 1 });
    expect(patrolCheckFound(withHealthIssue, reliability as never, 'running')).toEqual([]);
  });

  it('gives every check one line, with its numbers in columns', async () => {
    await show(PatrolChecksPanel);
    const headings = screen.getAllByRole('columnheader').map((cell) => cell.textContent);
    expect(headings).toEqual(['Check', 'Result', 'Needs you', 'To know', 'Not checked', 'Fine']);
    // The second cell stands for the numbers on a phone.
    expect(cells('running')).toEqual(['Running', 'All fine', '-', '-', '-', '4']);
    expect(cells('security_updates')).toEqual([
      'Security updates',
      '2 need you1 not checked',
      '2',
      '-',
      '1',
      '-',
    ]);
    expect(within(checkRow('running')).queryByRole('button')).toBeNull();
  });

  it('keeps a spoken result for a compact checkmark and spells out every exception', async () => {
    const running = { id: 'running', ok: 4, notes: 0, attention: 0, unknown: 0 };
    const update = async (counts: Partial<typeof running>) => {
      api.getPatrolRounds.mockResolvedValue(round({ checks: [{ ...running, ...counts }] }));
      await patrolRoundsStore.refresh();
    };
    await show(PatrolChecksPanel, round({ checks: [{ ...running }] }));
    const result = within(checkRow('running')).getByRole('cell', { name: 'All fine' });
    expect(within(result).getByText('All fine')).toHaveClass('sr-only');
    expect(result.querySelector('svg[aria-hidden="true"]')).toBeInTheDocument();

    // Both a note and a small gap can still have a green status dot.
    await update({ ok: 3, notes: 1 });
    expect(result).toHaveAccessibleName('1 to know');
    expect(result.querySelector('svg')).toBeNull();
    await update({ ok: 3, unknown: 1 });
    expect(result).toHaveAccessibleName('1 not checked');
    expect(result.querySelector('svg')).toBeNull();
    await update({ ok: 2, attention: 1, unknown: 1 });
    expect(result).toHaveTextContent('1 needs you1 not checked');
    expect(result.querySelector('svg')).toBeNull();
    await update({});
    expect(result).toHaveAccessibleName('All fine');
    expect(result.querySelector('svg')).toBeInTheDocument();
  });

  it('leads with what it cannot see where that is most of it', async () => {
    const blind = { id: 'security_updates', ok: 3, notes: 1, attention: 0, unknown: 60 };
    await show(PatrolChecksPanel, round({ checks: [blind] }));
    expect(cells('security_updates')[1]).toBe('60 not checked');
  });

  it('says on a phone too that something was not checked', async () => {
    const check = (id: string, rest: object) => ({
      ...{ id, ok: 9, notes: 0, attention: 0, unknown: 0 },
      ...rest,
    });
    await show(
      PatrolChecksPanel,
      round({
        checks: [
          check('disk', { attention: 1, unknown: 4 }),
          check('image', { notes: 2, unknown: 4 }),
          check('security_updates', { unknown: 4 }),
        ],
      }),
    );
    expect(cells('disk')[1]).toBe('1 needs you4 not checked');
    expect(cells('image')[1]).toBe('2 to know4 not checked');
    expect(cells('security_updates')[1]).toBe('4 not checked');
  });

  it('keeps the sentences inside the line, and says what was found and what it could not check', async () => {
    await show(PatrolChecksPanel);
    expect(screen.queryByText('Update checks are off.')).toBeNull();
    const opener = () => within(checkRow('security_updates')).getByRole('button');
    expect(opener()).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(opener());
    expect(opener()).toHaveAttribute('aria-expanded', 'true');
    const detail = document.getElementById(opener().getAttribute('aria-controls')!)!;
    const items = within(detail).getAllByRole('listitem');
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent('Pi-hole');
    expect(items[0]).toHaveTextContent('3 security updates have waited 9 days.');
    expect(items[1]).toHaveTextContent('Plex');
    expect(items[1]).toHaveTextContent('1 security update has waited 8 days.');
    expect(items[2]).toHaveTextContent('nas');
    expect(items[2]).toHaveTextContent('Update checks are off.');
    fireEvent.click(opener());
    expect(screen.queryByText('Update checks are off.')).toBeNull();
  });

  it('stays open when Patrol looks again', async () => {
    await show(PatrolChecksPanel);
    const opener = within(checkRow('security_updates')).getByRole('button');
    fireEvent.click(opener);
    api.getPatrolRounds.mockResolvedValue(round({ completed_at: '2026-12-23T10:05:00Z' }));
    await patrolRoundsStore.refresh();
    expect(within(checkRow('security_updates')).getByRole('button')).toBe(opener);
    expect(screen.getByText('Update checks are off.')).toBeInTheDocument();
  });

  it('names a few things, and the rest on request', async () => {
    const ids = Array.from({ length: 9 }, (_, index) => `vm-${index + 1}`);
    const blind = {
      id: 'security_updates',
      ok: 0,
      notes: 0,
      attention: 0,
      unknown: 9,
      gaps: [{ summary: 'Update checks are off.', resource_ids: ids }],
    };
    await show(PatrolChecksPanel, round({ checks: [blind], resources: [] }));
    fireEvent.click(screen.getByRole('button', { name: 'Security updates' }));
    expect(screen.queryByText(/vm-9/)).toBeNull();
    const more = screen.getByRole('button', { name: '+7 more' });
    expect(more).toHaveAccessibleDescription('Update checks are off.');
    expect(more).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(more);
    expect(more).toHaveAttribute('aria-expanded', 'true');
    const extra = document.getElementById(more.getAttribute('aria-controls')!)!;
    expect(within(extra).getByText('vm-9')).toBeInTheDocument();
    more.focus();
    api.getPatrolRounds.mockResolvedValue(
      round({
        checks: [
          {
            ...blind,
            unknown: 8,
            gaps: [{ summary: 'Update checks are off.', resource_ids: ids.slice(1) }],
          },
        ],
        resources: [],
      }),
    );
    await patrolRoundsStore.refresh();
    expect(more).toHaveFocus();
    const group = more.closest('li')!;
    expect(group).not.toHaveTextContent('vm-1');
    expect(group).toHaveTextContent(/vm-2,\s*vm-3/);
    expect(within(extra).getAllByRole('listitem')).toHaveLength(6);
    fireEvent.click(screen.getByRole('button', { name: 'Show fewer' }));
    expect(more).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText(/vm-9/)).toBeNull();
  });

  it('moves the affected names with the counts when findings replace gaps and notes', async () => {
    const running = {
      id: 'running',
      ok: 0,
      notes: 1,
      attention: 0,
      unknown: 2,
      gaps: [{ summary: 'No recent reading.', resource_ids: ['plex', 'old'] }],
      noted: [{ summary: 'Stopped on purpose.', resource_ids: ['pihole'] }],
    };
    const repeatedAgent = {
      resource_id: 'inside',
      name: 'Agent inside Plex',
      type: 'agent',
      state: 'ok' as const,
      repeats: true,
    };
    found.findings = [finding('plex'), finding('pihole'), finding('inside')];
    await show(
      PatrolChecksPanel,
      round({
        checks: [running],
        resources: [...round().resources, repeatedAgent],
      }),
    );
    expect(cells('running').slice(2)).toEqual(['2', '-', '1', '-']);
    fireEvent.click(within(checkRow('running')).getByRole('button'));
    expect(screen.getByText('Problem on plex')).toBeInTheDocument();
    expect(screen.queryByText('Problem on inside')).toBeNull();
    const gap = screen.getByText('No recent reading.').closest('li')!;
    expect(gap).toHaveTextContent('Old box');
    expect(gap).not.toHaveTextContent('Plex');
    expect(screen.queryByText('Stopped on purpose.')).toBeNull();
    expect(running.gaps[0].resource_ids).toEqual(['plex', 'old']);
  });

  it('says what a finding found where the check itself saw nothing', () => {
    const found = patrolCheckFound(round(), [finding('plex')] as never, 'running');
    expect(found).toMatchObject([{ summary: 'Problem on plex', resource_ids: ['plex'] }]);
    // The check's own words win where both noticed it, and what somebody called fine is left out.
    const updates = patrolCheckFound(round(), [], 'security_updates');
    expect(updates.map((reason) => reason.resource_ids)).toEqual([['pihole'], ['plex']]);
    expect(patrolCheckFound(round(), [], 'os_support')).toEqual([]);
  });
});

describe('where Summary lists what needs you', () => {
  beforeEach(() => {
    build.summary = true;
  });

  it('keeps no second list, and still says what somebody called fine', async () => {
    api.changePatrolRounds.mockResolvedValue(round());
    await show(() => (
      <>
        <PatrolRoundsPanel />
        <PatrolChecksPanel />
      </>
    ));
    expect(screen.queryByTestId('patrol-rounds')).toBeNull();
    expect(screen.queryByText('Needs you')).toBeNull();
    const checks = within(screen.getByTestId('patrol-checks'));
    fireEvent.click(checks.getByRole('button', { name: "You said it's fine" }));
    fireEvent.click(checks.getByRole('button', { name: /^Ask me again: Old box/ }));
    await waitFor(() =>
      expect(api.changePatrolRounds).toHaveBeenCalledWith({
        resource_id: 'old',
        check: 'os_support',
        accepted: false,
      }),
    );
  });

  it('keeps what the AI model found, because it is dealt with here', async () => {
    found.findings = [finding('nas')];
    await show(() => <PatrolRoundsPanel review={() => <button type="button">Solved</button>} />);
    const panel = within(screen.getByTestId('patrol-rounds'));
    expect(panel.getByRole('heading', { name: 'What Patrol found' })).toBeInTheDocument();
    expect(panel.getAllByRole('listitem')).toHaveLength(1);
    fireEvent.click(panel.getByText('Problem on nas'));
    expect(await panel.findByRole('button', { name: 'Solved' })).toBeInTheDocument();
  });

  it('says nothing else needs you, and calls what can wait what Summary calls it', async () => {
    const check = (id: string) => ({ id, ok: 5, notes: 0, attention: 3, unknown: 0 });
    await show(
      PatrolChecksPanel,
      round({
        checks: [check('running'), check('os_support')],
        resources: [
          {
            resource_id: 'plex',
            name: 'Plex',
            type: 'vm',
            state: 'attention',
            issues: [issue('running', 'Stopped.'), issue('os_support', 'No longer supported.')],
          },
        ],
      }),
    );
    const checks = within(screen.getByTestId('patrol-checks'));
    expect(checks.getByRole('columnheader', { name: 'To fix' })).toBeInTheDocument();
    expect(checks.getByRole('columnheader', { name: 'Can wait' })).toBeInTheDocument();
    // Something that can wait is never counted with what is broken.
    expect(cells('running').slice(1, 4)).toEqual(['3 to fix', '3', '-']);
    expect(cells('os_support').slice(1, 4)).toEqual(['3 can wait', '-', '3']);
    expect(checks.queryByText(/needs? you/i)).toBeNull();
    fireEvent.click(checks.getByRole('button', { name: 'Running' }));
    expect(checks.queryByRole('heading', { name: /^Can wait/ })).toBeNull();
    fireEvent.click(checks.getByRole('button', { name: 'System still supported' }));
    expect(checks.getByRole('heading', { name: 'Can wait 3' })).toBeInTheDocument();
  });

  it('counts a backup that failed as something to fix, and one that is old as able to wait', async () => {
    const failed = { ...issue('backup', 'Its last backup failed.'), failed: true };
    const guest = (id: string, problem: PatrolRoundCheck) => ({
      ...{ resource_id: id, name: id, type: 'vm', state: 'attention' as const },
      issues: [problem],
    });
    const old = issue('backup', 'Its last backup is 40 days old.');
    await show(
      PatrolChecksPanel,
      round({
        checks: [{ id: 'backup', ok: 5, notes: 0, attention: 3, unknown: 2 }],
        resources: [
          guest('mail', failed),
          guest('web', old),
          guest('db', old),
          guest('test', { ...failed, accepted: true }),
        ],
      }),
    );
    const checks = within(screen.getByTestId('patrol-checks'));
    const cellsOf = () => cells('backup').slice(1, 4);
    expect(cellsOf()).toEqual(['1 to fix2 can wait2 not checked', '1', '2']);
    fireEvent.click(checks.getByRole('button', { name: 'Backups' }));
    const section = (title: string) =>
      within(checks.getByRole('heading', { name: new RegExp(`^${title}`) }).parentElement!);
    expect(section('To fix').getByText('Its last backup failed.')).toBeInTheDocument();
    expect(section('To fix').queryByText(/40 days/)).toBeNull();
    expect(section('Can wait').getByText(/40 days/)).toBeInTheDocument();
  });

  it('leads to Summary instead of counting', async () => {
    await show(PatrolPageHeader);
    const status = screen.getByTestId('patrol-status');
    expect(status).toHaveTextContent('Patrol checked 4 things. What needs you is on Summary.');
    expect(within(status).getByRole('link', { name: 'Summary' })).toHaveAttribute(
      'href',
      '/summary',
    );
    // The age changes each minute, so it is not part of what is read out.
    expect(status).toHaveTextContent('Last look');
    expect(within(status).getByRole('status')).not.toHaveTextContent('Last look');
  });

  it('claims nothing about a round that never happened', async () => {
    await show(PatrolPageHeader, round({ enabled: false, completed_at: undefined, total: 0 }));
    expect(screen.getByTestId('patrol-status').textContent?.trim()).toBe(
      "Patrol's checks are turned off.",
    );
  });
});

describe('the Patrol page header', () => {
  afterEach(() => {
    build.preview = false;
    build.shown = true;
    aiAvailabilityStore.clear();
  });

  it('distinguishes unavailable checks from an empty round for a viewer', async () => {
    access.canManage = false;
    api.getPatrolRounds.mockRejectedValue({ status: 503 });
    render(() => (
      <Router>
        <Route path="*" component={PatrolPageHeader} />
      </Router>
    ));
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Pulse could not load the latest Patrol checks.',
      ),
    );
    expect(screen.queryByText(/last known|nothing to look after|Patrol checked/i)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Look now' })).toBeNull();
    api.getPatrolRounds.mockResolvedValue(
      round({ total: 0, attention: 0, resources: [], checks: [] }),
    );
    await patrolRoundsStore.refresh();
    expect(screen.getByRole('status')).toHaveTextContent('Patrol has nothing to look after yet.');
    expect(screen.queryByText(/could not load/)).toBeNull();
  });

  it('marks the last known checks until a refresh succeeds without closing their evidence', async () => {
    await show(() => (
      <>
        <PatrolPageHeader />
        <PatrolChecksPanel />
      </>
    ));
    const button = screen.getByRole('button', { name: 'Security updates' });
    fireEvent.click(button);
    api.getPatrolRounds.mockRejectedValueOnce({ status: 503 });
    await patrolRoundsStore.refresh();
    expect(screen.getByText(/Showing the last known/)).toBeVisible();
    expect(screen.getByTestId('patrol-status')).toHaveTextContent('Last look');
    expect(screen.getByText('Update checks are off.')).toBeVisible();
    expect(button).toHaveAttribute('aria-expanded', 'true');
    await patrolRoundsStore.refresh();
    expect(screen.queryByText(/Showing the last known/)).toBeNull();
    expect(button).toHaveAttribute('aria-expanded', 'true');
  });

  it.each([
    { ai: false, preview: true, shown: true, tagged: true },
    { ai: true, preview: true, shown: true, tagged: false },
    { ai: false, preview: true, shown: false, tagged: false },
    { ai: false, preview: false, shown: true, tagged: false },
  ])('AI $ai, in preview $preview, in this build $shown: tagged is $tagged', async (at) => {
    build.preview = at.preview;
    build.shown = at.shown;
    aiAvailabilityStore.setEnabled(at.ai);
    await show(PatrolPageHeader);
    expect(screen.getByRole('heading', { level: 1, name: 'Patrol' })).toBeInTheDocument();
    expect(screen.queryAllByText('Preview')).toHaveLength(at.tagged ? 1 : 0);
  });

  it('says how things are in one sentence, and looks again on request', async () => {
    api.changePatrolRounds.mockResolvedValue(round({ attention: 0, resources: [] }));
    await show(PatrolPageHeader);
    const status = screen.getByTestId('patrol-status');
    expect(status).toHaveTextContent('Patrol checked 4 things. 2 things need you.');
    fireEvent.click(screen.getByRole('button', { name: 'Look now' }));
    await waitFor(() => expect(status).toHaveTextContent('Patrol checked 4 things. Last look'));
    expect(api.changePatrolRounds).toHaveBeenCalledWith({ now: true });
  });

  it.each([undefined, 0, 1])(
    'reports only the completed round when accepted issues leave no count and instructions are %s',
    async (instructions) => {
      const accepted = round().resources.filter((resource) => resource.resource_id === 'old');
      await show(PatrolPageHeader, round({ attention: 0, resources: accepted, instructions }));
      const status = screen.getByTestId('patrol-status');
      expect(status).toHaveTextContent('Patrol checked 4 things. Last look');
      expect(status).not.toHaveTextContent(/needs? you/);
      expect(api.getPatrolObjectives).not.toHaveBeenCalled();
    },
  );

  it('offers to turn the checks back on', async () => {
    api.changePatrolRounds.mockResolvedValue(round());
    await show(PatrolPageHeader, round({ enabled: false }));
    expect(screen.getByTestId('patrol-status')).toHaveTextContent(
      "Patrol's checks are turned off.",
    );
    fireEvent.click(screen.getByRole('button', { name: 'Turn on' }));
    await waitFor(() => expect(api.changePatrolRounds).toHaveBeenCalledWith({ enabled: true }));
  });
});

describe('one machine', () => {
  it('lists every check with what it found', async () => {
    api.getPatrolRoundChecks.mockResolvedValue([
      { id: 'running', state: 'ok', summary: 'Running.' },
      issue('backup', 'The last backup is 40 days old.'),
    ]);
    await show(() => <ResourcePatrolChecks resourceId="pihole" />);
    const checks = await screen.findByTestId('resource-patrol-checks');
    expect(within(checks).getAllByRole('listitem')).toHaveLength(2);
    expect(within(checks).getAllByRole('button', { name: 'This is fine' })).toHaveLength(1);
  });

  it('does not wave a schedule through that cannot run', async () => {
    const stuck = issue('automatic_updates', 'Patrol could not update it. Commands are off.');
    api.getPatrolRoundChecks.mockResolvedValue([stuck]);
    await show(() => <ResourcePatrolChecks resourceId="pihole" />);
    expect(await screen.findByText(/Commands are off/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'This is fine' })).toBeNull();
  });

  it('is marked by the worst thing Patrol knows about it', () => {
    const [pihole, , old] = round().resources;
    expect(describePatrolPresence([], pihole)).toEqual({
      tone: 'attention',
      label: 'Patrol: 3 security updates have waited 9 days. And 1 more.',
    });
    // Someone said the only problem is fine.
    expect(describePatrolPresence([], old)?.tone).toBe('round');
    expect(describePatrolPresence([], undefined)).toBeNull();
    expect(describePatrolPresence([], old, 'The disk is full')?.tone).toBe('attention');
    expect(describePatrolPresence([], { ...old, state: 'unknown', issues: [] })).toBeNull();
  });
});

describe('what Patrol did', () => {
  it('names an unsuccessful attempt without calling it done', async () => {
    const at = new Date(Date.now() - 60_000).toISOString();
    api.getPatrolLog.mockResolvedValue([
      { at, kind: 'failed', name: 'Plex', summary: 'Could not install updates.' },
    ]);
    await show(PatrolHandledPanel);
    const card = within(await screen.findByTestId('patrol-handled'));
    expect(card.getByRole('heading')).toHaveTextContent('Update attempts in the last 7 days');
    expect(card.getByText('Update failed')).toBeVisible();
    expect(card.getByText('Plex')).toBeVisible();
    expect(card.getByRole('time')).toHaveAttribute('datetime', at);
    expect(card.queryByRole('alert')).toBeNull();
  });

  it('counts failures beyond the four newest attempts and links to the full activity log', async () => {
    const at = new Date(Date.now() - 60_000).toISOString();
    const names = ['Plex', 'Pi-hole', 'NAS', 'Proxy'];
    api.getPatrolLog.mockResolvedValue([
      { at, kind: 'skipped', name: 'Off' },
      ...names.map((name) => ({ at, kind: 'updated', name })),
      { at, kind: 'failed', name: 'Backup' },
      { at: new Date(Date.now() - 7 * 86_400_000).toISOString(), kind: 'failed', name: 'Old' },
    ]);
    await show(PatrolHandledPanel);
    const card = within(await screen.findByTestId('patrol-handled'));
    expect(card.getByRole('heading')).toHaveTextContent('7-day update log · 5 attempts, 1 failed');
    expect(card.getAllByRole('listitem').map((item) => item.textContent)).toEqual(
      names.map((name) => expect.stringContaining(name)),
    );
    expect(card.getByRole('link', { name: 'See all activity' })).toHaveAttribute(
      'href',
      '/patrol/activity',
    );
  });

  it('lists what it handled this week, and not what it only noticed', async () => {
    const at = new Date(Date.now() - 3_600_000).toISOString();
    api.getPatrolLog.mockResolvedValue([
      { at, kind: 'updated', name: 'Pi-hole', summary: 'Updated 3 packages.' },
      { at, kind: 'problem', name: 'Plex', summary: 'The disk is 95% full.' },
      { at: '2026-01-01T09:00:00Z', kind: 'updated', name: 'Old', summary: 'Long ago.' },
    ]);
    await show(PatrolHandledPanel);
    expect(await screen.findByText('Pi-hole')).toBeInTheDocument();
    expect(screen.queryByText('Plex')).toBeNull();
    expect(screen.queryByText('Old')).toBeNull();
  });

  it('takes no room while it has nothing to show', async () => {
    await show(PatrolHandledPanel);
    expect(screen.queryByTestId('patrol-handled')).toBeNull();
  });
});

describe('more Patrol can do', () => {
  const more =
    (offersAI: boolean, alerts = 0) =>
    () => (
      <PatrolMorePanel
        offersAI={offersAI}
        onConnectAI={() => undefined}
        alerts={alerts}
        onReviewAlerts={() => undefined}
      />
    );

  it('is one line each, with the explanation behind a question mark', async () => {
    await show(more(true, 1));
    const panel = within(screen.getByTestId('patrol-more'));
    expect(panel.getAllByRole('listitem')).toHaveLength(3);
    expect(panel.getByRole('link', { name: 'Schedule updates' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
    expect(panel.getByText('Look into 1 active alert')).toBeInTheDocument();
    expect(screen.queryByText(/recent backup/)).toBeNull();
    fireEvent.click(panel.getByRole('button', { name: 'Help: Install updates for you' }));
    expect(await screen.findByText(/recent backup/)).toBeInTheDocument();
  });

  it('makes AI visibly optional and keeps the connection choices in help', async () => {
    await show(more(true));
    const panel = within(screen.getByTestId('patrol-more'));
    expect(panel.getByText('AI explanations (optional)')).toBeVisible();
    expect(panel.getByRole('button', { name: 'Connect AI' })).toBeVisible();
    expect(screen.queryByText(/ChatGPT/)).toBeNull();
    fireEvent.click(panel.getByRole('button', { name: 'Help: AI explanations (optional)' }));
    const help = await screen.findByRole('dialog', { name: 'AI explanations (optional)' });
    expect(help).toHaveTextContent(
      /API key.*model on your own hardware.*ChatGPT plan if available/,
    );
  });

  it('keeps updates and alert review available without a connection offer', async () => {
    await show(more(false, 2));
    const panel = within(screen.getByTestId('patrol-more'));
    expect(panel.queryByRole('button', { name: 'Connect AI' })).toBeNull();
    expect(panel.getByRole('link', { name: 'Schedule updates' })).toBeVisible();
    expect(panel.getByText('Look into 2 active alerts')).toBeVisible();
    expect(panel.getByRole('button', { name: 'Review alerts with Patrol' })).toBeVisible();
  });

  it('offers nothing to someone who may not hand Patrol anything', async () => {
    access.canManage = false;
    await show(more(false));
    expect(screen.queryByTestId('patrol-more')).toBeNull();
  });
});

describe('a log that could not be read', () => {
  const at = new Date(Date.now() - 60_000).toISOString();
  const refreshLog = async () => {
    api.getPatrolRounds.mockResolvedValue(round({ completed_at: '2026-12-23T10:05:00Z' }));
    await patrolRoundsStore.refresh();
  };

  it.each([401, 402, 403, 404])(
    'withdraws earlier entries when the log returns %i',
    async (status) => {
      api.getPatrolLog.mockResolvedValue([{ at, kind: 'updated', name: 'Plex' }]);
      await show(PatrolHandledPanel);
      expect(await screen.findByText('Plex')).toBeVisible();
      api.getPatrolLog.mockRejectedValueOnce({ status });
      await refreshLog();
      await waitFor(() => expect(screen.queryByTestId('patrol-handled')).toBeNull());
      expect(screen.queryByRole('alert')).toBeNull();
    },
  );

  it('keeps the expanded Updates filter through a failed refresh and retry', async () => {
    const entries = [
      { at, kind: 'problem', name: 'Printer' },
      ...Array.from({ length: 12 }, (_, i) => ({ at, kind: 'updated', name: `Node ${i}` })),
    ];
    api.getPatrolLog.mockResolvedValue([...entries, { at, kind: 'failed', name: 'Plex' }]);
    await show(PatrolLogPanel);
    const log = within(await screen.findByTestId('patrol-log'));
    fireEvent.click(log.getByRole('button', { name: 'Updates' }));
    fireEvent.click(log.getByRole('button', { name: 'Show all 13' }));
    expect(log.getByText('Update failed')).toBeVisible();
    api.getPatrolLog.mockRejectedValueOnce({ status: 503 });
    await refreshLog();
    expect(await log.findByRole('alert')).toHaveTextContent('Showing the last known entries.');
    expect(log.getByText('Update failed')).toBeVisible();
    api.getPatrolLog.mockResolvedValue([...entries, { at, kind: 'skipped', name: 'Plex' }]);
    fireEvent.click(log.getByRole('button', { name: 'Try again' }));
    expect(await log.findByText('Update skipped')).toBeVisible();
    expect(log.queryByRole('alert')).toBeNull();
    expect(log.getByRole('button', { name: 'Updates' })).toHaveAttribute('aria-pressed', 'true');
    expect(log.queryByText('Printer')).toBeNull();
  });

  it('ignores a late success that would replace a more recent failure', async () => {
    let finish!: (entries: unknown[]) => void;
    api.getPatrolLog.mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)));
    await show(PatrolLogPanel);
    api.getPatrolLog.mockResolvedValue([{ at, kind: 'failed', name: 'Plex' }]);
    await refreshLog();
    expect(await screen.findByText('Update failed')).toBeVisible();
    finish([{ at, kind: 'updated', name: 'Plex' }]);
    await Promise.resolve();
    expect(screen.getByText('Update failed')).toBeVisible();
  });

  it('ignores a late read error after a newer log arrives', async () => {
    let fail!: (cause: unknown) => void;
    api.getPatrolLog.mockImplementationOnce(() => new Promise((_, reject) => (fail = reject)));
    await show(PatrolLogPanel);
    api.getPatrolLog.mockResolvedValue([{ at, kind: 'updated', name: 'Plex' }]);
    await refreshLog();
    expect(await screen.findByText('Updated')).toBeVisible();
    fail({ status: 503 });
    await Promise.resolve();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('is not called nothing, and can be read again', async () => {
    api.getPatrolLog.mockRejectedValueOnce(Object.assign(new Error('boom'), { status: 500 }));
    await show(PatrolHandledPanel);
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This does not mean it did nothing.',
    );
    api.getPatrolLog.mockResolvedValue([]);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    // An empty log takes no room, so the whole card goes with the notice.
    await waitFor(() => expect(screen.queryByTestId('patrol-handled')).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('the log', () => {
  it('tells what Patrol noticed, what cleared up and what it did', async () => {
    api.getPatrolLog.mockResolvedValue([
      {
        at: '2026-12-23T10:00:00Z',
        kind: 'updated',
        name: 'Pi-hole',
        summary: 'Updated 3 packages.',
      },
      {
        at: '2026-12-23T09:00:00Z',
        kind: 'cleared',
        name: 'Plex',
        check: 'disk',
        summary: '60% full.',
      },
      {
        at: '2026-12-23T08:00:00Z',
        kind: 'changed',
        name: 'nginx',
        check: 'running',
        summary: 'Not running.',
      },
      { at: '2026-12-22T09:00:00Z', kind: 'started' },
    ]);
    await show(PatrolLogPanel);
    const items = within(await screen.findByTestId('patrol-log')).getAllByRole('listitem');
    expect(items[0]).toHaveTextContent('Pi-hole: Updated 3 packages.');
    expect(items[1]).toHaveTextContent('Plex: Fine again. 60% full.');
    expect(items[2]).toHaveTextContent('nginx: Not running.');
    expect(items[2]).not.toHaveTextContent('Fine again');
    expect(items[3]).toHaveTextContent('Patrol made its first round.');
  });
});

describe('the updates in the log', () => {
  const entry = (kind: string, name: string) => ({
    at: '2026-12-23T10:00:00Z',
    kind,
    name,
    summary: `${kind}.`,
  });

  it('can be shown alone', async () => {
    api.getPatrolLog.mockResolvedValue([
      entry('updated', 'Pi-hole'),
      entry('problem', 'Plex'),
      entry('failed', 'Radarr'),
    ]);
    await show(PatrolLogPanel);
    const log = within(await screen.findByTestId('patrol-log'));
    expect(log.getAllByRole('listitem')).toHaveLength(3);
    fireEvent.click(log.getByRole('button', { name: 'Updates' }));
    expect(log.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      expect.stringContaining('Pi-hole'),
      expect.stringContaining('Radarr'),
    ]);
    fireEvent.click(log.getByRole('button', { name: 'Everything' }));
    expect(log.getAllByRole('listitem')).toHaveLength(3);
  });

  it('need no filter when there is nothing else', async () => {
    api.getPatrolLog.mockResolvedValue([entry('updated', 'Pi-hole')]);
    await show(PatrolLogPanel);
    await screen.findByTestId('patrol-log');
    expect(screen.queryByRole('button', { name: 'Updates' })).toBeNull();
  });

  it('shows the remaining activity when a refresh removes the Updates filter', async () => {
    api.getPatrolLog.mockResolvedValue([entry('skipped', 'Pi-hole'), entry('problem', 'Plex')]);
    await show(PatrolLogPanel);
    const log = within(await screen.findByTestId('patrol-log'));
    fireEvent.click(log.getByRole('button', { name: 'Updates' }));
    expect(log.getByText('Update skipped')).toBeVisible();
    expect(log.queryByText('Plex')).toBeNull();
    api.getPatrolLog.mockResolvedValue([entry('cleared', 'Plex')]);
    api.getPatrolRounds.mockResolvedValue(round({ completed_at: '2026-12-23T10:05:00Z' }));
    await patrolRoundsStore.refresh();
    await waitFor(() => expect(log.queryByRole('button', { name: 'Updates' })).toBeNull());
    expect(log.getByText('Fine again')).toBeVisible();
    expect(log.getByText('Plex')).toBeVisible();
  });
});

describe('names in the log', () => {
  it('lead to what is still there', async () => {
    found.resources = [{ id: 'plex', type: 'vm', name: 'Plex', platformType: 'proxmox-pve' }];
    api.getPatrolLog.mockResolvedValue(
      ['plex', 'gone'].map((id) => ({
        at: '2026-12-23T10:00:00Z',
        kind: 'problem',
        resource_id: id,
        name: id,
        summary: 'Stopped.',
      })),
    );
    await show(PatrolLogPanel);
    expect(await screen.findByRole('link', { name: 'plex' })).toHaveAttribute(
      'href',
      expect.stringContaining('resource=plex'),
    );
    expect(screen.queryByRole('link', { name: 'gone' })).toBeNull();
  });
});

describe('the shared round', () => {
  it('updates the page and the resource lookup when a new round clears a warning', async () => {
    await show(PatrolPageHeader);
    const status = screen.getByTestId('patrol-status');
    await patrolRoundsStore.refresh();
    expect(status).toHaveTextContent('2 things need you.');
    expect(patrolRoundsStore.forResource('plex')?.state).toBe('attention');
    api.getPatrolRounds.mockResolvedValue(
      round({ completed_at: '2026-12-23T10:05:00Z', attention: 0, resources: [] }),
    );
    await patrolRoundsStore.refresh();
    expect(status).toHaveTextContent('Patrol checked 4 things. Last look');
    expect(patrolRoundsStore.forResource('plex')).toBeUndefined();
  });

  it('forgets an answer that arrives after a switch of organization', async () => {
    let answer!: (value: PatrolRounds) => void;
    api.getPatrolRounds.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    const pending = patrolRoundsStore.refresh();
    patrolRoundsStore.clear();
    answer(round());
    await pending;
    expect(patrolRoundsStore.rounds()).toBeNull();
  });
});
