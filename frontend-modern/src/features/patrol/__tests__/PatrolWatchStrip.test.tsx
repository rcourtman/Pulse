import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { createStore } from 'solid-js/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { updateRuntimeDisplayFromResponse } from '@/stores/systemSettings';
import { setKioskMode } from '@/utils/url';
import { PatrolWatchStrip } from '../PatrolWatchStrip';

const mocks = vi.hoisted(() => ({
  all: [] as PatrolObjective[],
  findings: [] as Pick<UnifiedFinding, 'resourceId' | 'title' | 'status'>[],
  rounds: {} as Record<string, { state: string; issues?: unknown[] }>,
  change: vi.fn(),
  mayChange: true,
}));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get patrolFindings() {
      return mocks.findings;
    },
  },
}));
vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: {
    use: () => {},
    all: () => mocks.all,
    forResource: (id: string) =>
      mocks.all.filter((objective) => objective.scope.resource_ids.includes(id)),
  },
}));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    use: () => {},
    rounds: () =>
      Object.keys(mocks.rounds).length ? { completed_at: new Date().toISOString() } : null,
    change: mocks.change,
    forResource: (id: string) => mocks.rounds[id],
  },
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolObjectives: () => mocks.mayChange,
}));

const watch = (id: string, resourceId: string, state: string) =>
  ({
    id,
    brief: id,
    status: 'active',
    scope: { resource_ids: [resourceId] },
    coverage: { state: 'covered', reason_code: '', summary: '' },
    watch: { kind: 'running', state, summary: '', checked_at: new Date().toISOString() },
  }) as unknown as PatrolObjective;

const renderStrip = (ids = () => ['vm-1', 'vm-2']) =>
  render(() => (
    <Router>
      <Route path="*" component={() => <PatrolWatchStrip resourceIds={ids()} />} />
    </Router>
  ));

describe('PatrolWatchStrip', () => {
  beforeEach(() => {
    mocks.all = [];
    mocks.findings = [];
    mocks.rounds = {};
    mocks.mayChange = true;
    mocks.change.mockReset().mockResolvedValue(undefined);
    localStorage.clear();
  });
  afterEach(() => {
    cleanup();
    setKioskMode(false);
    syncSessionPresentationPolicy(null);
    updateRuntimeDisplayFromResponse({});
  });

  it('waits to introduce quiet checks until Patrol is added and remembers dismissal', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false } });
    const { container } = renderStrip();
    expect(container).toBeEmptyDOMElement();

    updateRuntimeDisplayFromResponse({ addedPages: { patrol: true } });
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(container).toBeEmptyDOMElement();
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false } });
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: true } });
    expect(container).toBeEmptyDOMElement();
    expect(mocks.change).not.toHaveBeenCalled();
  });

  it('keeps a missing reading quiet before Patrol is added but still shows a tripped watch', () => {
    const [watches, setWatches] = createStore([watch('a', 'vm-1', 'unknown')]);
    mocks.all = watches;
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false } });
    const { container } = renderStrip();
    expect(container).toBeEmptyDOMElement();

    setWatches(0, watch('a', 'vm-1', 'tripped'));
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
    setWatches(0, watch('a', 'vm-1', 'unknown'));
    expect(container).toBeEmptyDOMElement();

    updateRuntimeDisplayFromResponse({ addedPages: { patrol: true } });
    expect(screen.getByRole('status')).toHaveTextContent('Patrol has no readings here yet.');
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false } });
    expect(container).toBeEmptyDOMElement();
    updateRuntimeDisplayFromResponse({});
    expect(screen.getByRole('status')).toHaveTextContent('Patrol has no readings here yet.');
  });

  it('keeps the introduction alongside a round warning even before Patrol is added', () => {
    updateRuntimeDisplayFromResponse({ addedPages: { patrol: false } });
    mocks.rounds = {
      'vm-1': { state: 'attention', issues: [{ summary: 'The disk is 95% full.' }] },
    };
    renderStrip();
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });

  it('counts affected resources once and follows the current page without remounting', () => {
    const [ids, setIds] = createSignal(['vm-1', 'vm-2', 'vm-2']);
    mocks.all = [
      watch('a', 'vm-1', 'ok'),
      watch('b', 'vm-2', 'tripped'),
      watch('c', 'vm-2', 'tripped'),
      watch('d', 'elsewhere', 'tripped'),
    ];
    renderStrip(ids);
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.getByTestId('patrol-notice')).toHaveClass('bg-amber-50');
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
    setIds(['vm-2', 'elsewhere']);
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 2 resources.');
    setIds(['vm-1']);
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('links to instructions only while watches are the sole warning on this page', () => {
    mocks.all = [watch('a', 'vm-1', 'tripped')];
    const [rounds, setRounds] = createStore<typeof mocks.rounds>({
      elsewhere: { state: 'attention', issues: [{ summary: 'Slow disk.' }] },
    });
    const [findings, setFindings] = createStore<typeof mocks.findings>([
      { resourceId: 'elsewhere', status: 'active', title: 'A backup failed.' },
    ]);
    mocks.rounds = rounds;
    mocks.findings = findings;
    renderStrip();
    const link = screen.getByRole('link', { name: 'Open Patrol' });
    link.focus();
    expect(link).toHaveAttribute('href', '/patrol/protection');

    setRounds('vm-1', { state: 'attention', issues: [{ summary: 'Slow disk.' }] });
    expect(link).toHaveAttribute('href', '/patrol');
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    setRounds('vm-1', { state: 'ok', issues: [{ summary: 'Slow disk.', accepted: true }] });
    expect(link).toHaveAttribute('href', '/patrol/protection');
    setFindings(1, { resourceId: 'vm-2', status: 'active', title: 'A backup failed.' });
    expect(link).toHaveAttribute('href', '/patrol');
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 2 resources.');
    setFindings(1, 'status', 'resolved');
    expect(link).toHaveAttribute('href', '/patrol/protection');
    expect(link).toHaveFocus();
  });

  it('shows an active finding on this page until resolved, even without rounds or watches', () => {
    const [findings, setFindings] = createStore<typeof mocks.findings>([
      { resourceId: 'elsewhere', status: 'active', title: 'A backup failed.' },
    ]);
    mocks.findings = findings;
    const { container } = renderStrip();
    expect(container).toBeEmptyDOMElement();

    setFindings(1, { resourceId: 'vm-1', status: 'active', title: 'The disk is full.' });
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();

    setFindings(1, 'status', 'resolved');
    expect(container).toBeEmptyDOMElement();
  });

  it('has no link on a view-only screen, which cannot open Patrol', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.all = [watch('a', 'vm-1', 'tripped')];
    setKioskMode(true);
    renderStrip();
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.queryByRole('link', { name: 'Open Patrol' })).toBeNull();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });

  it('keeps the warning without a link when the session lacks settings access', () => {
    syncSessionPresentationPolicy({ tokenScopes: ['ai:execute'] });
    mocks.all = [watch('a', 'vm-1', 'tripped')];
    renderStrip();
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('distinguishes a missing reading from a tripped or paused instruction', () => {
    const [watches, setWatches] = createStore([watch('a', 'vm-1', 'unknown')]);
    mocks.all = watches;
    const { container } = renderStrip();
    expect(screen.getByText('Patrol has no readings here yet.')).toBeInTheDocument();
    expect(screen.getByTestId('patrol-notice')).not.toHaveClass('bg-amber-50');
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
    setWatches(0, watch('a', 'vm-1', 'tripped'));
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(screen.getByTestId('patrol-notice')).toHaveClass('bg-amber-50');
    setWatches(0, 'status', 'paused');
    expect(container).toBeEmptyDOMElement();
  });

  it('shows new round issues until they are accepted or clear, independently of the introduction', () => {
    const problem = (accepted = false) => ({
      state: 'attention',
      issues: [{ check: 'disk', state: 'attention', summary: 'The disk is 95% full.', accepted }],
    });
    const [rounds, setRounds] = createStore<typeof mocks.rounds>({
      'vm-1': { state: 'ok' },
      elsewhere: problem(),
    });
    mocks.rounds = rounds;
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    setRounds('vm-2', problem());
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
    expect(screen.getByText('Patrol flagged 1 resource.')).not.toHaveClass('max-sm:hidden');
    expect(screen.queryByText(/Last look|looking after|is watching/)).toBeNull();
    setRounds('vm-2', problem(true));
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    setRounds('vm-1', problem());
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    setRounds('vm-1', { state: 'ok', issues: [] });
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });

  it('is not there when Patrol looks after nothing here', () => {
    mocks.rounds = { 'vm-1': { state: 'unknown' } };
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull();
  });

  it('keeps the introduction and status separate in one notice as warnings change', () => {
    const [watches, setWatches] = createStore([watch('a', 'vm-1', 'ok')]);
    mocks.all = watches;
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    const { container } = renderStrip();
    const notice = screen.getByTestId('patrol-notice');
    const introduction = screen.getByRole('group', { name: 'Everyday checks' });
    const turnOff = screen.getByRole('button', { name: 'Turn off' });
    expect(notice).toContainElement(introduction);
    expect(turnOff).toHaveAccessibleDescription(/Patrol checks for problems/);
    turnOff.focus();
    setWatches(0, watch('a', 'vm-1', 'tripped'));
    const strip = screen.getByTestId('patrol-watch-strip');
    expect(notice).toContainElement(strip);
    expect(strip).not.toContainElement(introduction);
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 1 resource.');
    expect(turnOff).toHaveFocus();

    const link = screen.getByRole('link', { name: 'Open Patrol' });
    link.focus();
    setWatches(1, watch('b', 'vm-2', 'tripped'));
    expect(screen.getByRole('status')).toHaveTextContent('Patrol flagged 2 resources.');
    expect(link).toHaveFocus();
    const dismiss = screen.getByRole('button', { name: 'Got it' });
    dismiss.focus();
    setWatches(0, { status: 'paused' });
    setWatches(1, { status: 'paused' });
    expect(screen.queryByRole('status')).toBeNull();
    expect(dismiss).toHaveFocus();
    fireEvent.click(dismiss);
    expect(container).toBeEmptyDOMElement();
    expect(mocks.change).not.toHaveBeenCalled();
  });

  it('introduces the everyday checks once', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    const { container } = renderStrip();
    expect(screen.getByTestId('patrol-checks-introduction')).toHaveTextContent(
      'Patrol checks for problems every few minutes. These checks use no AI, change nothing and send no notifications.',
    );
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(container).toBeEmptyDOMElement();
    expect(mocks.change).not.toHaveBeenCalled();

    cleanup();
    expect(renderStrip().container).toBeEmptyDOMElement();
  });

  it('does not introduce them again to someone who met Patrol on its page', () => {
    localStorage.setItem('pulse-introduced-patrolWithoutAI', 'true');
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    expect(renderStrip().container).toBeEmptyDOMElement();
  });

  it('stays quiet on a healthy read-only screen', () => {
    syncSessionPresentationPolicy({ sessionCapabilities: { demoMode: true } });
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    expect(renderStrip().container).toBeEmptyDOMElement();
  });

  it('returns focus to Turn off for a retry after the disabled button loses focus', async () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.change.mockRejectedValueOnce(new Error('offline'));
    renderStrip();
    const turnOff = screen.getByRole('button', { name: 'Turn off' });
    const dismiss = screen.getByRole('button', { name: 'Got it' });
    // jsdom needs an explicit tab index to simulate blur on a disabled button.
    turnOff.tabIndex = 0;
    turnOff.focus();
    fireEvent.click(turnOff);
    expect(turnOff).toBeDisabled();
    expect(dismiss).toBeDisabled();
    turnOff.blur();
    expect(document.body).toHaveFocus();
    await waitFor(() => expect(turnOff).toBeEnabled());
    expect(turnOff).toHaveFocus();
    expect(dismiss).toBeEnabled();
    expect(screen.getByTestId('patrol-checks-introduction')).toBeInTheDocument();

    fireEvent.click(turnOff);
    await waitFor(() => expect(screen.queryByTestId('patrol-checks-introduction')).toBeNull());
    expect(mocks.change).toHaveBeenCalledTimes(2);
    expect(mocks.change).toHaveBeenLastCalledWith({ enabled: false });
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });

  it.each([false, true])(
    'does not reclaim focus after a user moves to Open Patrol while saving (blurred: %s)',
    async (blurLink) => {
      mocks.rounds = { 'vm-1': { state: 'ok' } };
      mocks.all = [watch('a', 'vm-1', 'tripped')];
      let fail!: (error: Error) => void;
      mocks.change.mockReturnValueOnce(
        new Promise<void>((_, reject) => {
          fail = reject;
        }),
      );
      renderStrip();
      const turnOff = screen.getByRole('button', { name: 'Turn off' });
      const link = screen.getByRole('link', { name: 'Open Patrol' });
      turnOff.focus();
      fireEvent.click(turnOff);
      expect(turnOff).toBeDisabled();
      link.focus();
      expect(link).toHaveFocus();
      if (blurLink) link.blur();
      fail(new Error('offline'));
      await waitFor(() => expect(turnOff).toBeEnabled());
      expect(blurLink ? document.body : link).toHaveFocus();
    },
  );

  it('does not focus Turn off after a failed save that started without focus', async () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.change.mockRejectedValueOnce(new Error('offline'));
    renderStrip();
    const turnOff = screen.getByRole('button', { name: 'Turn off' });
    fireEvent.click(turnOff);
    await waitFor(() => expect(turnOff).toBeEnabled());
    expect(turnOff).not.toHaveFocus();
  });

  it('offers the switch only to those who may use it', () => {
    mocks.rounds = { 'vm-1': { state: 'ok' } };
    mocks.mayChange = false;
    renderStrip();
    expect(screen.queryByRole('button', { name: 'Turn off' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Got it' })).toBeInTheDocument();
  });

  it('stays quiet for routine instructions without a round', () => {
    mocks.all = [watch('a', 'vm-1', 'ok'), watch('b', 'vm-2', 'checking')];
    expect(renderStrip().container).toBeEmptyDOMElement();
  });
});
