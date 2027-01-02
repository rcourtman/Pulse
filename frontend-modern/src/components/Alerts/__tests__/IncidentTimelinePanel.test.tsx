import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { IncidentTimelinePanel } from '../IncidentTimelinePanel';
import { setActiveLocale } from '@/i18n';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import type { Incident } from '@/types/api';

function makeTimeline(overrides: Partial<Incident> = {}): Incident {
  return {
    id: 'incident-1',
    alertIdentifier: 'alert-1',
    alertType: 'cpu',
    level: 'warning',
    resourceId: 'vm-100',
    resourceName: 'test-vm',
    status: 'open',
    openedAt: '2026-03-20T10:00:00Z',
    acknowledged: false,
    events: [
      {
        id: 'event-1',
        type: 'command',
        timestamp: '2026-03-20T10:05:00Z',
        summary: 'Command executed',
        details: {
          command: 'systemctl status pulse',
          output_excerpt: 'Active: active (running)',
        },
      },
    ],
    ...overrides,
  };
}

describe('IncidentTimelinePanel', () => {
  afterEach(() => {
    aiAvailabilityStore.setEnabled(false);
    cleanup();
    vi.restoreAllMocks();
  });

  it('renders loading, error, and unavailable states through shared copy', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    const [state, setState] = createSignal<{
      loading: boolean;
      error: boolean;
      timeline?: Incident | null;
    }>({
      loading: true,
      error: false,
      timeline: undefined,
    });

    render(() => (
      <IncidentTimelinePanel
        loading={() => state().loading}
        error={() => state().error}
        timeline={() => state().timeline}
        filters={filters}
        setFilters={setFilters}
        filterVariant="panel"
        eventCardVariant="alt"
        noteDraft={() => ''}
        onNoteDraftChange={vi.fn()}
        noteSaving={() => false}
        onSaveNote={vi.fn()}
        onRetry={vi.fn()}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent('Loading timeline...');

    setState({ loading: false, error: true, timeline: undefined });

    const errorAlert = screen.getByRole('alert');
    expect(errorAlert).toHaveTextContent('Failed to load timeline.');
    expect(errorAlert).toHaveClass('text-red-700', 'dark:text-red-400');
    expect(errorAlert).not.toHaveClass('text-error');
    const retryButton = screen.getByRole('button', { name: 'Retry' });
    expect(retryButton).toHaveClass(
      'min-h-11',
      'focus:ring-2',
      'text-blue-700',
      'dark:text-blue-300',
    );
    expect(retryButton).not.toHaveClass('text-primary');

    retryButton.focus();
    setState({ loading: true, error: true, timeline: undefined });
    expect(retryButton).toHaveFocus();
    expect(retryButton).toHaveAttribute('aria-disabled', 'true');
    expect(screen.queryByRole('alert')).toBeNull();

    setState({ loading: false, error: false, timeline: makeTimeline() });
    expect(screen.getByRole('button', { name: 'Refresh timeline' })).toBe(retryButton);
    expect(retryButton).toHaveFocus();

    setState({ loading: false, error: false, timeline: undefined });

    expect(screen.getByRole('status')).toHaveTextContent('No incident timeline available.');
    expect(screen.getByRole('button', { name: 'Refresh timeline' })).toBeVisible();
  });

  it('offers an operable Refresh action when no incident timeline has been recorded yet', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    const [loading, setLoading] = createSignal(false);
    const [timeline, setTimeline] = createSignal<Incident | null>(null);
    const onRetry = vi.fn(() => setLoading(true));

    render(() => (
      <IncidentTimelinePanel
        loading={loading}
        error={() => false}
        timeline={timeline}
        filters={filters}
        setFilters={setFilters}
        filterVariant="panel"
        eventCardVariant="alt"
        noteDraft={() => ''}
        onNoteDraftChange={vi.fn()}
        noteSaving={() => false}
        onSaveNote={vi.fn()}
        onRetry={onRetry}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent('No incident timeline available.');
    const refresh = screen.getByRole('button', { name: 'Refresh timeline' });
    refresh.focus();
    fireEvent.click(refresh);
    expect(onRetry).toHaveBeenCalledOnce();
    expect(refresh).toHaveFocus();
    expect(refresh).toHaveAttribute('aria-disabled', 'true');
    expect(refresh).toHaveAttribute('aria-busy', 'true');

    setTimeline(makeTimeline());
    setLoading(false);
    expect(screen.getByText('Command executed')).toBeVisible();
  });

  it('keeps failure recovery operable and out of implicit form submission', () => {
    const [filters, setFilters] = createSignal(new Set<string>());
    const onRetry = vi.fn();

    render(() => (
      <IncidentTimelinePanel
        loading={() => false}
        error={() => true}
        timeline={() => undefined}
        filters={filters}
        setFilters={setFilters}
        filterVariant="panel"
        eventCardVariant="alt"
        noteDraft={() => ''}
        onNoteDraftChange={vi.fn()}
        noteSaving={() => false}
        onSaveNote={vi.fn()}
        onRetry={onRetry}
      />
    ));

    const retry = screen.getByRole('button', { name: 'Retry' });
    expect(retry).toHaveAttribute('type', 'button');
    fireEvent.click(retry);
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('renders shared timeline content and note handling', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    const handleNoteDraftChange = vi.fn();
    const handleSave = vi.fn();

    render(() => (
      <IncidentTimelinePanel
        loading={() => false}
        error={() => false}
        timeline={() => makeTimeline()}
        filters={filters}
        setFilters={setFilters}
        filterVariant="compact"
        eventCardVariant="surface"
        noteDraft={() => 'operator note'}
        onNoteDraftChange={handleNoteDraftChange}
        noteSaving={() => false}
        onSaveNote={handleSave}
        onRetry={vi.fn()}
      />
    ));

    expect(screen.getByText('Incident')).toBeInTheDocument();
    expect(screen.getByText('Command executed')).toBeInTheDocument();
    expect(screen.getByText('systemctl status pulse')).toBeInTheDocument();
    expect(screen.getByText('Active: active (running)')).toBeInTheDocument();
    expect(screen.getByText('All')).not.toBeVisible();
    expect(screen.getByText('None')).not.toBeVisible();

    fireEvent.input(screen.getByPlaceholderText('Add a note for this incident...'), {
      target: { value: 'updated note' },
      currentTarget: { value: 'updated note' },
    });
    expect(handleNoteDraftChange).toHaveBeenCalledWith('updated note');

    const saveNote = screen.getByRole('button', { name: 'Save Note' });
    expect(saveNote).toHaveAttribute('type', 'button');
    expect(saveNote).toHaveClass('min-h-11', 'focus:ring-2');
    fireEvent.click(saveNote);
    expect(handleSave).toHaveBeenCalledTimes(1);
  });
  it('discloses a capped history without inventing its opening time', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    render(() => (
      <IncidentTimelinePanel
        timeline={() =>
          makeTimeline({
            status: 'unknown',
            openedAt: '0001-01-01T00:00:00Z',
            history: {
              source: 'canonical_resource_history',
              observedSince: '2026-03-01T00:00:00Z',
              observedBefore: '2026-03-20T12:00:00Z',
              changeLimit: 1,
              hasMoreChanges: true,
              hasMoreIncidents: false,
            },
          })
        }
        loading={() => false}
        error={() => false}
        filters={filters}
        setFilters={setFilters}
        filterVariant="compact"
        eventCardVariant="surface"
        noteDraft={() => ''}
        onNoteDraftChange={() => undefined}
        noteSaving={() => false}
        onSaveNote={() => undefined}
        onRetry={() => undefined}
      />
    ));
    expect(screen.getByRole('status')).toHaveTextContent(
      'Earlier occurrences or events may be missing',
    );
    expect(screen.getByText('unknown')).toBeInTheDocument();
    expect(screen.queryByText(/^opened /)).not.toBeInTheDocument();
  });
  it('uses one focused action to retry a refresh while earlier events stay visible', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    const [loading, setLoading] = createSignal(false);
    const [error, setError] = createSignal(false);
    const read = vi.fn(() => setLoading(true));
    render(() => (
      <IncidentTimelinePanel
        timeline={() => makeTimeline()}
        loading={loading}
        error={error}
        filters={filters}
        setFilters={setFilters}
        filterVariant="compact"
        eventCardVariant="surface"
        noteDraft={() => ''}
        onNoteDraftChange={() => undefined}
        noteSaving={() => false}
        onSaveNote={() => undefined}
        onRetry={read}
      />
    ));

    const refresh = screen.getByRole('button', { name: 'Refresh timeline' });
    refresh.focus();
    fireEvent.click(refresh);
    setError(true);
    setLoading(false);
    expect(screen.getByRole('alert')).toHaveTextContent('Failed to load timeline.');
    expect(screen.queryByRole('button', { name: 'Refresh timeline' })).toBeNull();
    const retry = screen.getByRole('button', { name: 'Retry' });
    expect(retry).toBe(refresh);
    expect(retry).toHaveFocus();

    fireEvent.click(retry);
    fireEvent.click(retry);
    expect(read).toHaveBeenCalledTimes(2);
    expect(retry).toHaveFocus();
    expect(retry).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByText('Command executed')).toBeInTheDocument();

    setError(false);
    setLoading(false);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh timeline' })).toBe(refresh);
    expect(refresh).toHaveAttribute('aria-disabled', 'false');
    expect(refresh).toHaveFocus();
  });

  it('omits Go zero-time closedAt timestamps instead of rendering year 1', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    render(() => (
      <IncidentTimelinePanel
        timeline={() =>
          makeTimeline({
            status: 'resolved',
            closedAt: '0001-01-01T00:00:00Z',
          })
        }
        loading={() => false}
        error={() => false}
        filters={filters}
        setFilters={setFilters}
        filterVariant="compact"
        eventCardVariant="surface"
        noteDraft={() => ''}
        onNoteDraftChange={() => undefined}
        noteSaving={() => false}
        onSaveNote={() => undefined}
        onRetry={() => undefined}
      />
    ));

    expect(screen.queryByText(/^closed /i)).not.toBeInTheDocument();
    expect(screen.queryByText(/Invalid Date/)).not.toBeInTheDocument();
  });

  it('shows a single acknowledged status badge, semantic times, quick filters, and live Refresh without unmounting loaded evidence', () => {
    const [filters, setFilters] = createSignal(new Set(['command']));
    const [loading, setLoading] = createSignal(false);
    const onRetry = vi.fn();

    const { container } = render(() => (
      <IncidentTimelinePanel
        timeline={() =>
          makeTimeline({
            status: 'open',
            acknowledged: true,
            openedAt: '2026-03-20T10:00:00Z',
            closedAt: '2026-03-20T10:30:00Z',
          })
        }
        loading={loading}
        error={() => false}
        filters={filters}
        setFilters={setFilters}
        filterVariant="panel"
        eventCardVariant="alt"
        noteDraft={() => 'draft note'}
        onNoteDraftChange={() => undefined}
        noteSaving={() => false}
        onSaveNote={() => undefined}
        onRetry={onRetry}
      />
    ));

    expect(screen.getByText('acknowledged')).toBeInTheDocument();
    expect(screen.queryByText(/^open$/)).not.toBeInTheDocument();
    const filtersToggle = screen.getByText('Filter events:').closest('summary')!;
    expect(filtersToggle).toHaveTextContent('Command');
    fireEvent.click(filtersToggle);
    expect(screen.getByRole('button', { name: 'All' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'None' })).toBeInTheDocument();
    expect(container.querySelector('time[datetime="2026-03-20T10:00:00Z"]')).toBeInTheDocument();
    expect(container.querySelector('time[datetime="2026-03-20T10:30:00Z"]')).toBeInTheDocument();

    const refreshButton = screen.getByRole('button', { name: 'Refresh timeline' });
    expect(refreshButton).toHaveTextContent('Refresh');
    fireEvent.click(refreshButton);
    expect(onRetry).toHaveBeenCalledOnce();

    setLoading(true);
    expect(refreshButton).toHaveAttribute('aria-disabled', 'true');
    expect(refreshButton).toHaveAttribute('aria-busy', 'true');
    expect(refreshButton).toHaveTextContent('Refreshing...');
    expect(screen.getByText('Command executed')).toBeInTheDocument();
    expect(screen.getByDisplayValue('draft note')).toBeInTheDocument();
  });

  it('localizes the single acknowledged status badge in non-English locales', () => {
    setActiveLocale('de');
    try {
      const [filters, setFilters] = createSignal(new Set(['command']));
      render(() => (
        <IncidentTimelinePanel
          timeline={() =>
            makeTimeline({
              status: 'open',
              acknowledged: true,
            })
          }
          loading={() => false}
          error={() => false}
          filters={filters}
          setFilters={setFilters}
          filterVariant="panel"
          eventCardVariant="alt"
          noteDraft={() => ''}
          onNoteDraftChange={() => undefined}
          noteSaving={() => false}
          onSaveNote={() => undefined}
          onRetry={() => undefined}
        />
      ));

      expect(screen.getByText('bestätigt')).toBeInTheDocument();
      expect(screen.queryByText(/^acknowledged$/)).not.toBeInTheDocument();
      expect(screen.queryByText(/^open$/)).not.toBeInTheDocument();
    } finally {
      setActiveLocale('en');
    }
  });

  it('recovers filtered empty timeline state via inline Show all events and marks note saving busy', () => {
    const [filters, setFilters] = createSignal(new Set<string>());
    const [saving, setSaving] = createSignal(false);

    render(() => (
      <IncidentTimelinePanel
        timeline={() => makeTimeline()}
        loading={() => false}
        error={() => false}
        filters={filters}
        setFilters={setFilters}
        filterVariant="panel"
        eventCardVariant="alt"
        noteDraft={() => 'Investigating spike'}
        onNoteDraftChange={() => undefined}
        noteSaving={saving}
        onSaveNote={() => undefined}
        onRetry={() => undefined}
      />
    ));

    expect(screen.getByText('No matching events.')).toBeVisible();
    const showAllBtn = screen.getByRole('button', { name: 'Show all events' });
    expect(showAllBtn).toHaveClass('min-h-11', 'sm:min-h-0', 'text-blue-700', 'dark:text-blue-300');
    showAllBtn.focus();
    fireEvent.click(showAllBtn);

    expect(screen.getByText('Filter events:').closest('summary')).toHaveFocus();
    expect(screen.getByText('Command executed')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Show all events' })).toBeNull();

    const saveBtn = screen.getByRole('button', { name: 'Save Note' });
    expect(saveBtn).toHaveAttribute('aria-busy', 'false');
    setSaving(true);
    expect(screen.getByRole('button', { name: 'Saving...' })).toHaveAttribute('aria-busy', 'true');
  });

  it('returns to the note field once a note is saved', async () => {
    const [draft, setDraft] = createSignal('checked the host');
    const [saving, setSaving] = createSignal(false);
    render(() => (
      <IncidentTimelinePanel
        loading={() => false}
        error={() => false}
        timeline={() => makeTimeline()}
        filters={() => new Set(['command'])}
        setFilters={vi.fn()}
        filterVariant="compact"
        eventCardVariant="surface"
        noteDraft={draft}
        onNoteDraftChange={setDraft}
        noteSaving={saving}
        onSaveNote={() => setSaving(true)}
        onRetry={vi.fn()}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Save Note' }));
    setDraft('');
    setSaving(false);
    await vi.waitFor(() =>
      expect(screen.getByPlaceholderText('Add a note for this incident...')).toHaveFocus(),
    );
  });
});
