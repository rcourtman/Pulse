import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  CONNECTION_NOTICE_GRACE_MS,
  CONNECTION_NOTICE_HELP_URL,
  ConnectionStatusNotice,
} from '@/components/ConnectionStatusNotice';
import type { AppConnectionStatus } from '@/useAppRuntimeState';

const status = (kind: AppConnectionStatus['kind']): AppConnectionStatus => ({
  kind,
  label: kind,
  detail: kind,
  tone: kind === 'connected' ? 'healthy' : 'warning',
});

const renderNotice = (initial: AppConnectionStatus['kind'], lastUpdate = '14:02:07') => {
  const [connectionStatus, setConnectionStatus] = createSignal(status(initial));
  const [lastUpdateText, setLastUpdateText] = createSignal(lastUpdate);
  render(() => (
    <ConnectionStatusNotice connectionStatus={connectionStatus} lastUpdateText={lastUpdateText} />
  ));
  return {
    setKind: (kind: AppConnectionStatus['kind']) => setConnectionStatus(status(kind)),
    setLastUpdateText,
  };
};

const notice = () => screen.queryByTestId('connection-status-notice');

describe('ConnectionStatusNotice', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('stays empty while live updates are connected and have data', () => {
    renderNotice('connected');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS * 2);
    expect(notice()).toBeNull();
    // The live region stays mounted so the notice is announced when it appears.
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
  });

  it('explains a prolonged wait for the first snapshot without reporting a stall or stale readings', () => {
    const { setKind } = renderNotice('waiting-for-data', '');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS - 1);
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(1);

    const shown = notice();
    expect(screen.getByRole('status')).toContainElement(shown);
    expect(shown).toHaveTextContent('Pulse is still waiting for the first dashboard snapshot.');
    expect(shown).not.toHaveTextContent(/stalled|out of date|last refresh/);
    expect(screen.getByRole('link', { name: 'What to check' })).toHaveAttribute(
      'href',
      CONNECTION_NOTICE_HELP_URL,
    );

    setKind('connected');
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
  });

  it('explains a server-reported stall at once, with the refresh time and the guide', () => {
    renderNotice('state-stalled');
    const shown = notice();
    expect(shown).not.toBeNull();
    expect(screen.getByRole('status')).toContainElement(shown);
    expect(shown).toHaveTextContent('Live updates have stalled.');
    expect(shown).toHaveTextContent('Readings on this page are from the last refresh at 14:02:07.');
    const link = screen.getByRole('link', { name: 'What to check' });
    expect(link).toHaveAttribute('href', CONNECTION_NOTICE_HELP_URL);
    expect(CONNECTION_NOTICE_HELP_URL).toMatch(
      /TROUBLESHOOTING#health-is-green-but-the-dashboard-is-stalled$/,
    );
  });

  it('waits out the grace period before reporting a lost stream', () => {
    renderNotice('backend-healthy');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS - 1);
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(1);
    expect(notice()).toHaveTextContent('Live updates are disconnected.');
    expect(screen.getByRole('link', { name: 'What to check' })).toBeInTheDocument();
  });

  it('reports an unreachable server without linking a guide that server would serve', () => {
    renderNotice('disconnected');
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS);
    expect(notice()).toHaveTextContent('Pulse is not answering.');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('keeps the original start while moving between degraded states', () => {
    const { setKind } = renderNotice('reconnecting');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS - 5_000);
    setKind('backend-healthy');
    vi.advanceTimersByTime(4_000);
    setKind('waiting-for-data');
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(1_000);
    expect(notice()).toHaveTextContent('still waiting for the first dashboard snapshot');
    setKind('sync-reconnecting');
    expect(notice()).toHaveTextContent('Live updates are disconnected.');
    setKind('reconnecting');
    expect(notice()).toHaveTextContent('Pulse is not answering.');
  });

  it('keeps warning when a confirmed stall becomes a connection failure before the grace ends', () => {
    const { setKind } = renderNotice('waiting-for-data');
    vi.advanceTimersByTime(5_000);
    expect(notice()).toBeNull();
    setKind('state-stalled');
    expect(notice()).toHaveTextContent('Live updates have stalled.');
    setKind('reconnecting');
    expect(notice()).toHaveTextContent('Pulse is not answering.');
    expect(screen.queryByRole('link')).toBeNull();
    setKind('sync-reconnecting');
    expect(notice()).toHaveTextContent('Live updates are disconnected.');
    expect(screen.getByRole('link', { name: 'What to check' })).toBeInTheDocument();
    setKind('connected');
    expect(notice()).toBeNull();
    setKind('disconnected');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS - 1);
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(1);
    expect(notice()).toHaveTextContent('Pulse is not answering.');
  });

  it('clears on recovery and starts a fresh grace period after the next drop', () => {
    const { setKind } = renderNotice('reconnecting');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS);
    expect(notice()).not.toBeNull();
    setKind('connected');
    expect(notice()).toBeNull();
    setKind('reconnecting');
    vi.advanceTimersByTime(CONNECTION_NOTICE_GRACE_MS - 1);
    expect(notice()).toBeNull();
    vi.advanceTimersByTime(1);
    expect(notice()).not.toBeNull();
  });

  it('says the readings may be out of date when no refresh time is known', () => {
    const { setLastUpdateText } = renderNotice('state-stalled', '');
    expect(notice()).toHaveTextContent('Readings on this page may be out of date.');
    setLastUpdateText('09:15:00');
    expect(notice()).toHaveTextContent('from the last refresh at 09:15:00.');
  });
});
