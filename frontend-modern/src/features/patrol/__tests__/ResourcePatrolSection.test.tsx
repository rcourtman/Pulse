import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { ActivationState } from '@/types/alerts';
import { setKioskMode } from '@/utils/url';

const api = vi.hoisted(() => ({
  getPatrolObjectives: vi.fn(),
  readPatrolInstruction: vi.fn(),
  createPatrolObjective: vi.fn(),
  updatePatrolObjective: vi.fn(),
  deletePatrolObjective: vi.fn(),
  getPatrolApp: vi.fn(),
  getPatrolUpdates: vi.fn(),
  getPatrolRounds: vi.fn(),
  getPatrolRoundChecks: vi.fn(),
  changePatrolRounds: vi.fn(),
}));
const access = vi.hoisted(() => ({ canManage: true }));

const delivery = vi.hoisted(() => ({ state: 'active' as ActivationState | null }));

vi.mock('@/api/patrol', () => api);
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    activationState: () => delivery.state,
    notificationDeliveryEnabled: () => delivery.state === 'active',
  }),
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolObjectives: () => access.canManage,
  sessionCanManagePatrolSettings: () => access.canManage,
  sessionCanActOnPatrolActions: () => access.canManage,
}));

import { ResourcePatrolSection } from '../ResourcePatrolSection';
import { presentPatrolWatch, summarizePatrolWatches } from '../patrolWatchPresentation';

const watch = (overrides: Partial<PatrolObjective> = {}): PatrolObjective => ({
  id: 'one',
  brief: 'Tell me if it stops',
  scope: { resource_ids: ['pihole'] },
  status: 'active',
  coverage: { state: 'covered', reason_code: 'observer_healthy', summary: '' },
  watch: { kind: 'running', state: 'ok', summary: 'Running.' },
  revision: 4,
  created_at: '',
  updated_at: '',
  ...overrides,
});

describe('ResourcePatrolSection', () => {
  let saved: PatrolObjective[];

  beforeEach(() => {
    saved = [];
    access.canManage = true;
    delivery.state = 'active';
    vi.clearAllMocks();
    api.getPatrolObjectives.mockImplementation(async () => [...saved]);
    api.getPatrolApp.mockResolvedValue({ apps: [] });
    api.getPatrolUpdates.mockResolvedValue({ apps: [] });
    api.getPatrolRounds.mockRejectedValue(new Error('Not here'));
    api.getPatrolRoundChecks.mockResolvedValue([]);
    api.createPatrolObjective.mockImplementation(async (input) => {
      saved.push(watch({ id: input.brief, brief: input.brief }));
    });
  });
  afterEach(() => {
    cleanup();
    setKioskMode(false);
    syncSessionPresentationPolicy(null);
  });

  const show = () =>
    render(() => <ResourcePatrolSection resourceId="pihole" resourceName="Pi-hole" />);

  it('shows how an instruction was understood before it starts anything', async () => {
    api.readPatrolInstruction.mockResolvedValue([
      {
        kind: 'watch',
        text: 'tell me if it stops',
        brief: 'Tell me if it stops',
        detail: 'Checked every 30 seconds.',
        ready: true,
      },
      { kind: 'do', text: 'keep it updated', detail: "It won't change anything.", ready: false },
    ]);
    show();
    fireEvent.input(screen.getByLabelText('What else should Patrol look after in Pi-hole?'), {
      target: { value: 'tell me if it stops and keep it updated' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));

    const understood = await screen.findByRole('region', { name: 'How Patrol understood you' });
    expect(within(understood).getByText('Keep it updated')).toBeInTheDocument();
    await waitFor(() => expect(understood).toHaveFocus());
    expect(api.createPatrolObjective).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Start watching' }));
    const watching = await screen.findByRole('region', { name: 'What Patrol is watching here' });
    expect(await within(watching).findByText('Tell me if it stops')).toBeInTheDocument();
    expect(api.createPatrolObjective.mock.calls).toEqual([
      [{ brief: 'Tell me if it stops', resource_ids: ['pihole'] }],
    ]);
  });

  it('does not start the same watch twice', async () => {
    saved = [watch()];
    api.readPatrolInstruction.mockResolvedValue([
      { kind: 'watch', text: 'x', brief: 'Tell me if it stops', detail: '', ready: true },
    ]);
    show();
    await screen.findByText('Tell me if it stops');
    fireEvent.input(screen.getByRole('textbox'), { target: { value: 'x' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(await screen.findByText('Tell me if it stops (already watching)')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start watching' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Change it' }));
    await waitFor(() => expect(screen.getByRole('textbox')).toHaveFocus());
  });

  it('asks before it removes a watch', async () => {
    saved = [watch()];
    api.deletePatrolObjective.mockImplementation(async () => {
      saved = [];
    });
    show();
    fireEvent.click(await screen.findByRole('button', { name: 'Remove: Tell me if it stops' }));
    expect(api.deletePatrolObjective).not.toHaveBeenCalled();
    const keep = screen.getByRole('button', { name: 'Keep watching: Tell me if it stops' });
    await waitFor(() => expect(keep).toHaveFocus());
    fireEvent.click(keep);
    const remove = screen.getByRole('button', { name: 'Remove: Tell me if it stops' });
    await waitFor(() => expect(remove).toHaveFocus());
    fireEvent.click(remove);
    fireEvent.click(screen.getByRole('button', { name: 'Stop watching' }));
    await waitFor(() => expect(api.deletePatrolObjective).toHaveBeenCalledWith('one', 4));
    expect(
      await screen.findByText('You have not given Patrol any instructions here yet.'),
    ).toBeInTheDocument();
  });

  it('keeps the text and says what went wrong when reading fails', async () => {
    api.readPatrolInstruction.mockRejectedValue(new Error('Resource not found'));
    show();
    fireEvent.input(screen.getByRole('textbox'), { target: { value: 'something' } });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Resource not found');
    expect(screen.getByRole('textbox')).toHaveValue('something');
  });

  it.each(['active', 'pending_review', null] as const)(
    'keeps the notification explanation and only links while reachable (state %s)',
    async (state) => {
      delivery.state = state;
      access.canManage = false;
      saved = [watch()];
      syncSessionPresentationPolicy({ tokenScopes: ['ai:execute', 'settings:read'] });
      show();
      const off = state === 'pending_review';
      const name = off ? 'View notification settings' : 'your other alerts';
      const link = await screen.findByRole('link', { name });
      expect(link).toHaveAttribute('href', '/alerts/notifications');
      expect(link).toHaveClass('underline', 'underline-offset-2');

      syncSessionPresentationPolicy({ tokenScopes: ['ai:execute'] });
      const section = screen.getByRole('region', { name: 'What Patrol is watching here' });
      expect(within(section).queryByRole('link')).not.toBeInTheDocument();
      expect(section).not.toHaveTextContent('View notification settings');
      expect(section).toHaveTextContent(
        off
          ? 'Notifications are off, so Patrol only shows problems here.'
          : 'Patrol tells you the same way as your other alerts.',
      );

      syncSessionPresentationPolicy({ tokenScopes: ['*'] });
      expect(within(section).getByRole('link', { name })).toHaveAttribute(
        'href',
        '/alerts/notifications',
      );
    },
  );

  it('keeps notification settings out of kiosk and read-only modes', async () => {
    delivery.state = 'pending_review';
    saved = [watch()];
    setKioskMode(true);
    show();
    expect(await screen.findByText(/Notifications are off/)).toBeInTheDocument();
    expect(screen.queryByText('View notification settings')).not.toBeInTheDocument();
    setKioskMode(false);
    expect(screen.getByRole('link', { name: 'View notification settings' })).toBeInTheDocument();
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
    });
    expect(screen.queryByText('View notification settings')).not.toBeInTheDocument();
    expect(screen.getByText(/Notifications are off/)).toBeInTheDocument();
  });

  it('only shows the watches to someone who cannot change them', async () => {
    access.canManage = false;
    saved = [watch()];
    show();
    expect(await screen.findByText('Tell me if it stops')).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});

describe('patrol watch presentation', () => {
  it('never shows missing data as healthy', () => {
    const blind = watch({ watch: { kind: 'running', state: 'unknown', summary: 'No data.' } });
    expect(presentPatrolWatch(blind)).toMatchObject({ variant: 'muted', label: 'No data' });
    expect(summarizePatrolWatches([blind])?.tone).toBe('idle');
  });

  it('never says a model is at work when there is none', () => {
    const waiting = watch({
      watch: undefined,
      needs_model: true,
      scope: { resource_ids: [] },
      coverage: { ...watch().coverage, state: 'uncovered', reason_code: 'observer_missing' },
    });
    const { label, detail } = presentPatrolWatch(waiting);
    expect(label).toBe('Not watching');
    expect(detail).toContain('connect an AI model');
    expect(detail).not.toContain('working on it');
  });

  it('puts a problem ahead of everything that is fine', () => {
    const tripped = watch({ watch: { kind: 'running', state: 'tripped', summary: 'Stopped.' } });
    expect(summarizePatrolWatches([watch(), tripped])).toEqual({
      tone: 'attention',
      label: 'Patrol: 1 of 2 watches needs attention',
    });
    expect(summarizePatrolWatches([watch({ status: 'paused' })])).toBeNull();
  });
});
