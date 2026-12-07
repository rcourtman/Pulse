import { createSignal } from 'solid-js';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { PatrolRunRecord } from '@/api/patrol';
import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';
import { PatrolIntelligenceBanners } from '../PatrolIntelligenceBanners';
import { PatrolIntelligenceWorkspace } from '../PatrolIntelligenceWorkspace';
import type { PatrolIntelligenceState } from '../usePatrolIntelligenceState';

vi.mock('@/components/AI/FindingsPanel', () => ({
  FindingsPanel: () => <div data-testid="findings-panel" />,
}));

vi.mock('@/components/patrol/RunHistoryPanel', () => ({
  RunHistoryPanel: () => <div data-testid="run-history-panel" />,
}));

// Both surfaces read many accessors; the ones a test does not set answer
// with nothing, and list-valued ones with an empty list.
const LIST_ACCESSORS = new Set([
  'findingsTabBadgeFindings',
  'displayRunHistory',
  'selectedRunFindingIds',
  'selectedRunScopeResourceIds',
]);
const stubState = (overrides: Record<string, unknown>): PatrolIntelligenceState =>
  new Proxy(overrides, {
    get(target, key: string) {
      if (key in target) return target[key];
      if (key === 'patrolStream') {
        return new Proxy({}, { get: () => () => undefined });
      }
      if (key === 'patrolRunHistory') return { value: () => [], refetch: vi.fn() };
      return LIST_ACCESSORS.has(key) ? () => [] : () => undefined;
    },
  }) as unknown as PatrolIntelligenceState;

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('Patrol run and pause banners relative ages', () => {
  it('keeps the Patrol paused Blocked age moving while Patrol stays paused', () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-07-19T08:05:00Z'),
    });

    render(() => (
      <PatrolIntelligenceBanners
        state={stubState({
          showBlockedBanner: () => true,
          blockedReason: () => 'The monthly AI budget is used up.',
          blockedAt: () => '2026-07-19T08:00:00Z',
        })}
      />
    ));

    expect(screen.getByText('Blocked 5m ago')).toBeInTheDocument();

    // Each status re-read returns the same blocked time: only the clock moves.
    vi.advanceTimersByTime(3 * 60 * 2 * RELATIVE_TIME_TICK_MS);

    expect(screen.getByText('Blocked 3h ago')).toBeInTheDocument();
  });

  it('keeps the selected Patrol run start age moving while the run stays selected', () => {
    vi.useFakeTimers({
      toFake: ['Date', 'setInterval', 'clearInterval'],
      now: Date.parse('2026-07-19T08:05:00Z'),
    });
    const run = {
      id: 'run-1',
      started_at: '2026-07-19T08:00:00Z',
      trigger_reason: 'scheduled',
      status: 'healthy',
      finding_ids: [],
    } as unknown as PatrolRunRecord;

    render(() => (
      <PatrolIntelligenceWorkspace
        state={stubState({
          activeTab: () => 'findings',
          selectedRun: () => run,
        })}
      />
    ));

    expect(screen.getByText('Patrol run 5m ago')).toBeInTheDocument();

    vi.advanceTimersByTime(3 * 60 * 2 * RELATIVE_TIME_TICK_MS);

    expect(screen.getByText('Patrol run 3h ago')).toBeInTheDocument();
  });

  it('announces live streaming, refresh errors, readiness warnings, and blocked banners with accessible roles and contrast', () => {
    render(() => (
      <PatrolIntelligenceBanners
        state={stubState({
          patrolStream: {
            isStreaming: () => true,
            phase: () => 'Analyzing cluster',
            currentTool: () => 'get_metrics',
            tokens: () => 1250,
          },
          patrolLoadError: () => 'timeout',
          isManualRefreshRunning: () => true,
          showBlockedBanner: () => true,
          blockedReason: () => 'Monthly budget reached.',
          blockedAt: () => '2026-07-19T08:00:00Z',
        })}
      />
    ));

    const status = screen.getByRole('status');
    expect(status).toHaveTextContent('Patrol running');
    expect(status.querySelector('.text-blue-700')).not.toBeNull();
    expect(status.querySelector('.text-blue-500')).toBeNull();

    const alerts = screen.getAllByRole('alert');
    expect(alerts).toHaveLength(2);
    expect(alerts[0]).toHaveTextContent('Patrol could not refresh');
    expect(screen.getByRole('button', { name: 'Retry' })).toHaveAttribute('aria-busy', 'true');
    expect(alerts[1]).toHaveTextContent('Patrol paused');
  });

  it('uses role=alert for not_ready and role=status for degraded readiness banners', () => {
    const [statusValue, setStatusValue] = createSignal<'not_ready' | 'degraded'>('not_ready');

    render(() => (
      <PatrolIntelligenceBanners
        state={stubState({
          showReadinessBanner: () => true,
          showBlockedBanner: () => false,
          shouldShowPatrolSetupOnly: () => false,
          patrolReadiness: () => ({
            status: statusValue(),
            summary: 'Provider check needs attention',
            provider: 'openai',
            model: 'openai:gpt-5-mini',
          }),
        })}
      />
    ));

    expect(screen.getByRole('alert')).toHaveTextContent('Patrol model issue');
    expect(screen.queryByRole('status')).toBeNull();

    setStatusValue('degraded');
    expect(screen.getByRole('status')).toHaveTextContent('Patrol model warning');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps streaming token updates outside the live status region while still announcing phase and tool changes', () => {
    const [phase, setPhase] = createSignal('Analyzing cluster');
    const [currentTool, setCurrentTool] = createSignal('get_metrics');
    const [tokens, setTokens] = createSignal(120);

    render(() => (
      <PatrolIntelligenceBanners
        state={stubState({
          patrolStream: {
            isStreaming: () => true,
            phase,
            currentTool,
            tokens,
          },
        })}
      />
    ));

    const status = screen.getByRole('status');
    const initialStatusText = status.textContent;
    expect(status).toHaveAttribute('aria-live', 'polite');
    expect(initialStatusText).toContain('Patrol running');
    expect(initialStatusText).toContain('Analyzing cluster');
    expect(initialStatusText).toContain('get_metrics');
    expect(initialStatusText).not.toContain('tokens');
    expect(screen.getByText(/tokens/)).toBeInTheDocument();

    setTokens(1250);
    setTokens(4800);
    expect(status.textContent).toBe(initialStatusText);
    expect(status.textContent).not.toContain('tokens');

    setPhase('Inspecting storage');
    setCurrentTool('check_zfs_pool');
    expect(status.textContent).toContain('Inspecting storage');
    expect(status.textContent).toContain('check_zfs_pool');
    expect(status.textContent).not.toContain('tokens');
  });
});
