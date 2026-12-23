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
  if (coverage.reason_code === 'observer_missing') {
    return {
      variant: 'info',
      label: 'Setting up',
      detail: 'Your AI model is working out how to watch this.',
    };
  }
  return { variant: 'muted', label: 'Not watching yet', detail: coverage.summary };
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
