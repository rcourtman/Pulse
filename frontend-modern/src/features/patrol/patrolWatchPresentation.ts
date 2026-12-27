import type { PatrolObjective } from '@/api/patrol';
import type { StatusIndicatorVariant } from '@/utils/status';

interface PatrolWatchPresentation {
  variant: StatusIndicatorVariant;
  label: string;
  detail: string;
}

/** How one saved instruction is doing, in words. */
export function presentPatrolWatch(objective: PatrolObjective): PatrolWatchPresentation {
  if (objective.status !== 'active') {
    return { variant: 'muted', label: 'Paused', detail: 'Patrol is not checking this.' };
  }
  const { watch, coverage } = objective;
  if (watch) {
    switch (watch.state) {
      case 'ok':
        return { variant: 'success', label: 'OK', detail: watch.summary };
      case 'tripped':
        return { variant: 'warning', label: 'Needs attention', detail: watch.summary };
      case 'checking':
        return { variant: 'info', label: 'Checking', detail: watch.summary };
      default:
        return { variant: 'muted', label: 'No data', detail: watch.summary };
    }
  }
  if (coverage.state === 'covered') {
    return { variant: 'success', label: 'Watching', detail: coverage.summary };
  }
  if (objective.needs_model) {
    return {
      variant: 'muted',
      label: 'Not watching',
      detail: objective.scope.resource_ids.length
        ? "Patrol can't watch this by itself. Word it more simply, or connect an AI model to work out how."
        : "Patrol can't watch this everywhere by itself. Word it more simply, choose the machines it is about, or connect an AI model to work out how.",
    };
  }
  if (coverage.reason_code === 'observer_missing') {
    return {
      variant: 'info',
      label: 'Setting up',
      detail: 'Your AI model is working out how to watch this.',
    };
  }
  if (coverage.reason_code === 'observer_proxy') {
    return { variant: 'muted', label: 'Partly watching', detail: coverage.summary };
  }
  if (coverage.state === 'degraded') {
    return { variant: 'muted', label: "Can't check", detail: coverage.summary };
  }
  return { variant: 'muted', label: 'Not watching yet', detail: coverage.summary };
}

interface PatrolWatchCount {
  /** Instructions Patrol has a current reading for. */
  watching: number;
  attention: number;
  /** Everything that is not paused, whether or not Patrol can read it yet. */
  active: number;
  lastCheckedAt: string | null;
}

/** What Patrol is doing across a set of instructions. */
export function countPatrolWatches(objectives: readonly PatrolObjective[]): PatrolWatchCount {
  const count: PatrolWatchCount = { watching: 0, attention: 0, active: 0, lastCheckedAt: null };
  for (const objective of objectives) {
    if (objective.status !== 'active') continue;
    count.active += 1;
    const { variant } = presentPatrolWatch(objective);
    if (variant === 'warning') count.attention += 1;
    if (variant === 'warning' || variant === 'success' || objective.watch?.state === 'checking') {
      count.watching += 1;
    }
    const checkedAt = objective.watch?.checked_at;
    if (
      checkedAt &&
      (!count.lastCheckedAt || Date.parse(checkedAt) > Date.parse(count.lastCheckedAt))
    ) {
      count.lastCheckedAt = checkedAt;
    }
  }
  return count;
}

/** "Patrol is watching 3 things here", or that it can't read any of them yet. */
export function describePatrolWatchCount(count: PatrolWatchCount, where = ''): string {
  const place = where ? ` ${where}` : '';
  if (count.watching === 0) return `Patrol has no readings${place} yet`;
  const things = `${count.watching} ${count.watching === 1 ? 'thing' : 'things'}`;
  return `Patrol is watching ${things}${place}`;
}

/** The one-line state of everything Patrol watches on a resource. */
export function summarizePatrolWatches(
  objectives: readonly PatrolObjective[],
): { tone: 'ok' | 'attention' | 'idle'; label: string } | null {
  const active = objectives.filter((objective) => objective.status === 'active');
  if (active.length === 0) return null;
  const states = active.map((objective) => presentPatrolWatch(objective).variant);
  const attention = states.filter((variant) => variant === 'warning').length;
  if (attention > 0) {
    return {
      tone: 'attention',
      label: `Patrol: ${attention} of ${active.length} ${active.length === 1 ? 'watch' : 'watches'} ${attention === 1 ? 'needs' : 'need'} attention`,
    };
  }
  const watching = states.filter((variant) => variant === 'success').length;
  if (watching === 0) return { tone: 'idle', label: 'Patrol has no reading here yet' };
  return {
    tone: 'ok',
    label: `Patrol is watching ${watching} ${watching === 1 ? 'thing' : 'things'} here`,
  };
}
