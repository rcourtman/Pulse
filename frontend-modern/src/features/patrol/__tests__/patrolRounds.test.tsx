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
const access = vi.hoisted(() => ({ canManage: true }));

vi.mock('@/api/patrol', () => api);
vi.mock('@/hooks/useResources', () => ({ useResources: () => ({ resources: () => [] }) }));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanActOnPatrolActions: () => access.canManage,
  sessionCanManagePatrolObjectives: () => access.canManage,
  sessionCanOpenPatrolSettingsLinks: () => access.canManage,
}));

import { patrolRoundsStore } from '@/stores/patrolRounds';
import { describePatrolPresence } from '../patrolPresence';
import { PatrolLogPanel } from '../PatrolLogPanel';
import { PatrolPageHeader } from '../PatrolPageHeader';
import { PatrolChecksPanel, PatrolRoundsPanel } from '../PatrolRoundsPanel';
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
  patrolRoundsStore.clear();
  api.getPatrolLog.mockResolvedValue([]);
  api.getPatrolRoundChecks.mockResolvedValue([]);
});
afterEach(cleanup);

describe('what needs you', () => {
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

  it('says when nothing needs anybody', async () => {
    await show(PatrolRoundsPanel, round({ attention: 0, resources: [] }));
    expect(screen.getByText('Everything Patrol checked is in order.')).toBeInTheDocument();
  });
});

describe('what Patrol checks', () => {
  it('says how many it could not check, and why', async () => {
    await show(PatrolChecksPanel);
    expect(screen.getByText("2 need you · 1 can't be checked")).toBeInTheDocument();
    expect(screen.getByText('1: Update checks are off.')).toBeInTheDocument();
    expect(screen.getByText(/^Every 5 minutes, using/)).toBeInTheDocument();
  });

  it('can be turned off', async () => {
    api.changePatrolRounds.mockResolvedValue(round({ enabled: false }));
    await show(PatrolChecksPanel);
    fireEvent.click(screen.getByRole('button', { name: 'Turn off these checks' }));
    await waitFor(() => expect(screen.queryByTestId('patrol-checks')).toBeNull());
    expect(api.changePatrolRounds).toHaveBeenCalledWith({ enabled: false });
  });
});

describe('the Patrol page header', () => {
  it('says how things are in one sentence, and looks again on request', async () => {
    api.changePatrolRounds.mockResolvedValue(round({ attention: 0, resources: [] }));
    await show(PatrolPageHeader);
    const status = screen.getByTestId('patrol-status');
    expect(status).toHaveTextContent('Patrol checked 4 things. 2 need you.');
    fireEvent.click(screen.getByRole('button', { name: 'Look now' }));
    await waitFor(() =>
      expect(status).toHaveTextContent('Patrol checked 4 things. Nothing needs you.'),
    );
    expect(api.changePatrolRounds).toHaveBeenCalledWith({ now: true });
  });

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

  it('is marked by the worst thing Patrol knows about it', () => {
    const [pihole, , old] = round().resources;
    expect(describePatrolPresence([], pihole)).toEqual({
      tone: 'attention',
      label: 'Patrol: 3 security updates have waited 9 days. And 1 more.',
    });
    // Someone said the only problem is fine.
    expect(describePatrolPresence([], old)?.tone).toBe('round');
    expect(describePatrolPresence([], undefined)).toBeNull();
    expect(describePatrolPresence([], { ...old, state: 'unknown', issues: [] })).toBeNull();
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
      { at: '2026-12-22T09:00:00Z', kind: 'started' },
    ]);
    await show(PatrolLogPanel);
    const items = within(await screen.findByTestId('patrol-log')).getAllByRole('listitem');
    expect(items[0]).toHaveTextContent('Pi-hole: Updated 3 packages.');
    expect(items[1]).toHaveTextContent('Plex: Fine again. 60% full.');
    expect(items[2]).toHaveTextContent('Patrol made its first round.');
  });
});

describe('the shared round', () => {
  it('reports a finished round only once somebody had seen the one before', async () => {
    const before = patrolRoundsStore.finished();
    api.getPatrolRounds.mockResolvedValue(round());
    await patrolRoundsStore.refresh();
    await patrolRoundsStore.refresh();
    expect(patrolRoundsStore.finished()).toBe(before);
    api.getPatrolRounds.mockResolvedValue(round({ completed_at: '2026-12-23T10:05:00Z' }));
    await patrolRoundsStore.refresh();
    expect(patrolRoundsStore.finished()).toBe(before + 1);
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
