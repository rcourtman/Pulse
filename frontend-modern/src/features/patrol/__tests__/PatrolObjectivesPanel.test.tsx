import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PatrolObjectivesPanel } from '../PatrolObjectivesPanel';

const api = vi.hoisted(() => ({
  get: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
}));

vi.mock('@/api/patrol', () => ({
  getPatrolObjectives: api.get,
  createPatrolObjective: api.create,
  updatePatrolObjective: api.update,
  deletePatrolObjective: api.remove,
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    resources: () =>
      ['a', 'b', 'c', 'd', 'e'].map((id) => ({
        id,
        name: `Camera ${id}`,
        displayName: `Camera ${id}`,
        type: 'network-endpoint',
      })),
  }),
}));

vi.mock('@/components/Settings/ResourcePicker', () => ({
  ResourcePicker: () => <div data-testid="resource-picker">Resource picker</div>,
}));

vi.mock('@/utils/toast', () => ({ showSuccess: vi.fn(), showError: vi.fn() }));

const objective = {
  id: 'objective-1',
  brief: 'Keep cameras available',
  optional_context: 'Use local evidence',
  scope: { resource_ids: ['camera-1'] },
  status: 'active' as const,
  coverage: {
    state: 'covered' as const,
    reason_code: 'observer_healthy',
    summary: 'Observer is installed and reporting healthy local evidence.',
  },
  revision: 3,
  created_at: '2026-08-14T00:00:00Z',
  updated_at: '2026-08-14T00:00:00Z',
};

const renderPanel = () =>
  render(() => (
    <Router>
      <Route path="*" component={PatrolObjectivesPanel} />
    </Router>
  ));

describe('PatrolObjectivesPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    api.get.mockResolvedValue([]);
    api.create.mockResolvedValue({ ...objective, id: 'created-objective', revision: 1 });
    api.update.mockResolvedValue({ ...objective, revision: 4 });
    api.remove.mockResolvedValue(undefined);
  });

  it('creates an abstract estate-wide objective from one simple statement', async () => {
    renderPanel();
    expect(await screen.findByText('Nothing yet')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Add instruction' }));
    const outcome = screen.getByLabelText('What should Patrol look after?');
    fireEvent.input(outcome, { target: { value: 'Keep Jellyfin playback from buffering' } });
    fireEvent.input(screen.getByLabelText('Useful context (optional)'), {
      target: { value: 'Prefer local event evidence' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Start watching' }));

    await waitFor(() =>
      expect(api.create).toHaveBeenCalledWith({
        brief: 'Keep Jellyfin playback from buffering',
        optional_context: 'Prefer local event evidence',
        resource_ids: [],
      }),
    );
  });

  it('turns a starter outcome into an editable objective draft', async () => {
    renderPanel();
    expect(await screen.findByText('Nothing yet')).toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', { name: 'Tell me 7 days before the disk fills up' }),
    );

    expect(
      screen.getByRole('dialog', { name: 'Tell Patrol what to look after' }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText('What should Patrol look after?')).toHaveValue(
      'Tell me 7 days before the disk fills up',
    );
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveAccessibleDescription(/Watching does not authorize changes/);
    expect(dialog).toHaveAccessibleDescription(/without AI/);
    expect(dialog).toHaveAccessibleDescription(/Other checks may need a model/);
    expect(screen.getByLabelText('Useful context (optional)')).toHaveAccessibleDescription(
      'Adding context requires an AI model.',
    );
    expect(screen.getByRole('button', { name: /Where.*Everything/ })).toBeVisible();
    expect(dialog).toHaveTextContent('No selection means everything.');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(api.create).not.toHaveBeenCalled();
  });

  it('keeps the full scope of a long watch available without editing', async () => {
    api.get.mockResolvedValue([
      { ...objective, scope: { resource_ids: ['a', 'b', 'c', 'd', 'e', 'f'] } },
    ]);
    renderPanel();
    const summary = await screen.findByText('2 more resources', { selector: 'summary' });
    const details = summary.closest('details')!;
    expect(details.open).toBe(false);
    expect(screen.getByRole('link', { name: 'Camera d' })).toBeVisible();
    expect(screen.getByText('Camera e')).not.toBeVisible();
    fireEvent.click(summary);
    expect(details.open).toBe(true);
    expect(screen.getByRole('link', { name: 'Camera e' })).toBeVisible();
    expect(details).toHaveTextContent('Something Pulse no longer sees');
    expect(details).not.toHaveTextContent('Camera d');
    fireEvent.click(summary);
    expect(details.open).toBe(false);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(api.update).not.toHaveBeenCalled();
  });

  it('shows truthful coverage and supports pause, edit, and inline delete confirmation controls', async () => {
    api.get.mockResolvedValue([objective]);
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true);
    renderPanel();

    expect(await screen.findByText('Keep cameras available')).toBeInTheDocument();
    expect(screen.getByText('Watching')).toBeInTheDocument();
    expect(screen.getByText(objective.coverage.summary)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    await waitFor(() =>
      expect(api.update).toHaveBeenCalledWith('objective-1', { revision: 3, status: 'paused' }),
    );
    await waitFor(() => expect(screen.getByRole('button', { name: 'Pause' })).toBeEnabled());

    const editButton = screen.getByRole('button', { name: 'Edit' });
    fireEvent.click(editButton);
    expect(screen.getByRole('dialog', { name: 'Edit instruction' })).toBeInTheDocument();
    expect(screen.getByDisplayValue('Keep cameras available')).toBeInTheDocument();
    // The two buttons share a row, which leaves a phone room for the form.
    expect(screen.getByRole('button', { name: 'Save' }).parentElement).not.toHaveClass(
      'flex-col-reverse',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Close instruction dialog' }));
    await waitFor(() => expect(editButton).toHaveFocus());

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(confirmSpy).not.toHaveBeenCalled();
    expect(screen.getByText('Stop watching this?')).toBeInTheDocument();
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    await waitFor(() => expect(cancel).toHaveFocus());
    expect(cancel).toHaveAccessibleDescription('Stop watching this?');
    fireEvent.click(cancel);
    expect(api.remove).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Delete' })).toHaveFocus());

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }));
    await waitFor(() => expect(api.remove).toHaveBeenCalledWith('objective-1', 3));
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  it('does not present a healthy proxy signal as full objective coverage', async () => {
    api.get.mockResolvedValue([
      {
        ...objective,
        brief: 'Keep Jellyfin playback smooth',
        coverage: {
          state: 'uncovered',
          reason_code: 'observer_proxy',
          summary:
            'A healthy local signal is installed, but it does not directly measure the full objective.',
        },
      },
    ]);
    renderPanel();

    expect(await screen.findByText('Keep Jellyfin playback smooth')).toBeInTheDocument();
    expect(screen.getByText('Partly watching')).toBeInTheDocument();
    expect(screen.queryByText('Watching')).not.toBeInTheDocument();
    expect(
      screen.getByText(
        'A healthy local signal is installed, but it does not directly measure the full objective.',
      ),
    ).toBeInTheDocument();
  });

  it('puts what needs attention first, with the reading behind it', async () => {
    const watch = (id: string, brief: string, state: string, summary: string) => ({
      ...objective,
      id,
      brief,
      watch: { kind: 'running', state, summary, checked_at: new Date().toISOString() },
    });
    api.get.mockResolvedValue([
      watch('a', 'Tell me if pihole stops', 'ok', 'Running.'),
      watch('b', 'Tell me if radarr stops', 'tripped', 'radarr has stopped.'),
    ]);
    renderPanel();

    expect(await screen.findByText('Patrol is watching 2 things.')).toBeInTheDocument();
    expect(screen.getByText('1 needs attention.')).toBeInTheDocument();
    const rows = screen.getAllByRole('article');
    expect(rows[0]).toHaveTextContent('Tell me if radarr stops');
    expect(rows[0]).toHaveTextContent('radarr has stopped.');
    expect(rows[1]).toHaveTextContent('Tell me if pihole stops');
  });

  it('keeps the list, its rows and the focus through refreshes that change or fail', async () => {
    const watched = (summary: string) => ({
      ...objective,
      watch: { kind: 'running', state: 'ok', summary, checked_at: new Date().toISOString() },
    });
    api.get.mockResolvedValueOnce([watched('Running.')]);
    renderPanel();
    const pause = await screen.findByRole('button', { name: 'Pause' });
    pause.focus();

    api.get.mockResolvedValueOnce([watched('Still running.')]);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await screen.findByText(/Still running\./)).toBeInTheDocument();
    expect(pause).toHaveFocus();

    api.get.mockRejectedValueOnce(new Error('offline'));
    document.dispatchEvent(new Event('visibilitychange'));
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(3));
    await Promise.resolve();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(pause).toHaveFocus();
  });

  it('does not convert a failed objectives read into a broken Patrol route', async () => {
    api.get.mockRejectedValue(new Error('offline'));
    renderPanel();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('What Patrol is watching could not be loaded.');
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });
});
