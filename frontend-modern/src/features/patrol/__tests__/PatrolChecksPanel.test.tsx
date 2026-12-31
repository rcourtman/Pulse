import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, expect, it, vi } from 'vitest';
import type { PatrolRoundCheckTotals, PatrolRounds } from '@/api/patrol';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { PatrolChecksPanel } from '../PatrolChecksPanel';

const api = vi.hoisted(() => ({ getPatrolRounds: vi.fn(), summary: false }));
vi.mock('@/api/patrol', () => api);
vi.mock('@/stores/patrolAvailability', () => ({
  patrolIsOffered: () => true,
  summaryListsNeeds: () => api.summary,
}));
vi.mock('@/hooks/useResources', () => ({ useResources: () => ({ resources: () => [] }) }));
const [reading, setReading] = createSignal(false);
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    patrolFindings: [],
    get patrolFindingsLoading() {
      return reading();
    },
  },
}));

const fine = (id: string, ok = 3): PatrolRoundCheckTotals => ({
  id,
  ok,
  attention: 0,
  notes: 0,
  unknown: 0,
});

async function read(checks: PatrolRoundCheckTotals[], extra: Partial<PatrolRounds> = {}) {
  api.getPatrolRounds.mockResolvedValueOnce({
    enabled: true,
    completed_at: '2026-12-30T06:00:00Z',
    total: 3,
    attention: 0,
    resources: [],
    checks,
    ...extra,
  } satisfies PatrolRounds);
  await patrolRoundsStore.refresh();
}

afterEach(() => {
  cleanup();
  patrolRoundsStore.clear();
  api.summary = false;
  setReading(false);
});

const routine = () => screen.getByRole('button', { name: /\d+ checks with no issues/ });

it.each([false, true])(
  'opens the original checks and counts together with Summary %s',
  async (summary) => {
    api.summary = summary;
    await read([fine('running'), fine('disk', 2)]);
    render(() => <PatrolChecksPanel />);
    const button = routine();
    expect(button).toHaveAccessibleName('2 checks with no issues');
    expect(button).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('columnheader')).toBeNull();
    expect(screen.queryByRole('row', { name: /Running/ })).toBeNull();

    button.focus();
    fireEvent.click(button);
    expect(button).toHaveAttribute('aria-expanded', 'true');
    const rows = within(document.getElementById(button.getAttribute('aria-controls')!)!);
    expect(rows.getByRole('row', { name: /Running.*3/ })).toBeVisible();
    expect(rows.getByRole('row', { name: /Disk space.*2/ })).toBeVisible();
    expect(rows.getAllByRole('cell', { name: 'All fine' })).toHaveLength(2);
    expect(
      screen.getByRole('columnheader', { name: summary ? 'To fix' : 'Needs you' }),
    ).toBeVisible();
    setReading(true);
    expect(button).toHaveFocus();
    await read([fine('running'), fine('disk', 1)]);
    setReading(false);
    expect(button).toHaveFocus();
    expect(rows.getByRole('row', { name: /Disk space.*1/ })).toBeVisible();
    fireEvent.click(button);
    expect(screen.queryByRole('row', { name: /Disk space/ })).toBeNull();
    expect(button).toHaveFocus();
  },
);

it('leaves exceptions and missing coverage in view as a routine check changes', async () => {
  const exceptions = [
    {
      ...fine('backup', 2),
      unknown: 1,
      gaps: [{ summary: 'No backup data.', resource_ids: ['mail'] }],
    },
    { ...fine('restart', 2), notes: 1 },
    { ...fine('packages', 2), attention: 1 },
    fine('image', 0),
  ];
  await read([fine('running'), fine('disk'), ...exceptions]);
  render(() => <PatrolChecksPanel />);
  const backup = screen.getByRole('button', { name: 'Backups' });
  expect(screen.getByText('1 not checked')).toBeVisible();
  expect(screen.getByText('1 to know')).toBeVisible();
  expect(screen.getByText('1 needs you')).toBeVisible();
  expect(screen.getByText('Container images')).toBeVisible();
  expect(routine()).toHaveAccessibleName('2 checks with no issues');
  fireEvent.click(backup);
  backup.focus();
  await read([{ ...fine('running', 1), attention: 2 }, fine('disk'), ...exceptions]);
  expect(screen.getByText('2 need you')).toBeVisible();
  expect(screen.getByText('Disk space')).toBeVisible();
  expect(screen.queryByRole('button', { name: /checks with no issues/ })).toBeNull();
  expect(backup).toHaveFocus();
  expect(screen.getByText('No backup data.')).toBeVisible();
  expect(screen.getByText('mail')).toBeVisible();

  await read([fine('running'), fine('disk'), fine('backup')]);
  expect(screen.queryByText('No backup data.')).toBeNull();
  expect(routine()).toHaveFocus();
});

it('releases an open detail when the next round no longer includes the check', async () => {
  await read([
    fine('running'),
    fine('disk'),
    {
      ...fine('backup', 2),
      unknown: 1,
      gaps: [{ summary: 'No backup data.', resource_ids: ['mail'] }],
    },
  ]);
  render(() => <PatrolChecksPanel />);
  fireEvent.click(screen.getByRole('button', { name: 'Backups' }));
  expect(screen.getByText('No backup data.')).toBeVisible();
  await read([], { enabled: false, total: 0, completed_at: undefined });
  expect(patrolRoundsStore.unavailable()).toBe(false);
  expect(screen.queryByTestId('patrol-checks')).toBeNull();
  await read([fine('running'), fine('disk')]);
  expect(routine()).toBeVisible();
});

it('shows individual rows on an incomplete read and removes them on denial', async () => {
  setReading(true);
  await read([fine('running'), fine('disk')]);
  render(() => <PatrolChecksPanel />);
  expect(screen.getByText('Running')).toBeVisible();
  setReading(false);
  routine().focus();
  api.getPatrolRounds.mockRejectedValueOnce({ status: 503 });
  await patrolRoundsStore.refresh();
  expect(screen.queryByRole('button', { name: /checks with no issues/ })).toBeNull();
  expect(screen.getByText('Running')).toBeVisible();
  expect(screen.getByText('Disk space')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Help: What Patrol checks' })).toHaveFocus();
  api.getPatrolRounds.mockRejectedValueOnce({ status: 403 });
  await patrolRoundsStore.refresh();
  expect(screen.queryByTestId('patrol-checks')).toBeNull();
});
