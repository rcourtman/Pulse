import type { PatrolUpdatePlan, PatrolUpdateSubject } from '@/api/patrol';
import { getActionResourcePresentation } from '@/features/actions/actionPresentation';
import {
  PATROL_CHECKS_UPDATE,
  PATROL_STOPPED_UPDATES,
  patrolWaitsForAnother,
} from '@/features/patrol/patrolUpdateHold';
import type { ActionAuditRecord } from '@/types/actionAudit';
import { getActionAuditResultPresentation } from '@/utils/actionAuditPresentation';
import { formatRelativeTime } from '@/utils/format';
import type { StatusIndicatorVariant } from '@/utils/status';

export type UpdatePhase = 'now' | 'failed' | 'waiting' | 'done';

export interface UpdateProgressRow {
  /** One per container or machine, so its row stays while its state changes. */
  id: string;
  name: string;
  /** A container of any kind. Everything else is a machine. */
  container: boolean;
  phase: UpdatePhase;
  label: string;
  tone: StatusIndicatorVariant;
  /** When this state began, or when it ended. */
  at?: number;
  /** When it goes on, for something that waits. */
  next?: string;
  /** What Pulse knows about it, for whoever opens the row. */
  detail: string;
  /** Packages as "name version", or the image a container gets. */
  contents: readonly string[];
  actionId?: string;
  /** Pulse installed it, and has nothing left to check about it. */
  settled?: boolean;
}

const RECENT_MS = 7 * 24 * 60 * 60_000;
/** Longer than an update takes to prepare. One that never started was left by a restart. */
const PREPARING_MS = 10 * 60_000;

const time = (value?: string) => {
  const parsed = Date.parse(value ?? '');
  return parsed > 0 ? parsed : undefined;
};
const sentences = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(' ');
const clock = (minute: number) =>
  `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`;

const WEEKDAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'];

/** When the schedule's next window opens, as the clock on the wall there reads it. */
export function nextUpdateWindow(
  plan: Pick<PatrolUpdatePlan, 'days' | 'start_minute' | 'timezone'>,
  now: number,
): string {
  let parts: Intl.DateTimeFormatPart[];
  try {
    parts = new Intl.DateTimeFormat(undefined, {
      timeZone: plan.timezone,
      // Read as numbers below, whatever the viewer's language.
      calendar: 'gregory',
      numberingSystem: 'latn',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      hourCycle: 'h23',
    }).formatToParts(now);
  } catch {
    return clock(plan.start_minute);
  }
  const read = (type: string) => Number(parts.find((part) => part.type === type)?.value);
  const today = new Date(Date.UTC(read('year'), read('month') - 1, read('day'))).getUTCDay();
  const minute = read('hour') * 60 + read('minute');
  for (let ahead = 0; ahead <= 7; ahead++) {
    const day = WEEKDAYS[(today + ahead) % 7];
    if (plan.days.length && !plan.days.includes(day)) continue;
    if (ahead === 0 && plan.start_minute <= minute) continue;
    const name =
      ahead === 0 ? 'Today' : ahead === 1 ? 'Tomorrow' : day[0].toUpperCase() + day.slice(1);
    return `${name} ${clock(plan.start_minute)}`;
  }
  return clock(plan.start_minute);
}

const localClock = (at: number) => {
  const local = new Date(at);
  return clock(local.getHours() * 60 + local.getMinutes());
};

const waitingCount = (count: number) =>
  count > 0 ? `${count} ${count === 1 ? 'update' : 'updates'} waiting.` : '';

const zoneNote = (timezone: string) =>
  timezone && timezone !== Intl.DateTimeFormat().resolvedOptions().timeZone
    ? `Times are for ${timezone}.`
    : '';

type State = Omit<UpdateProgressRow, 'id' | 'name' | 'container'>;

function patrolState(
  { plan, status }: PatrolUpdateSubject,
  allStopped: boolean,
  now: number,
): State | undefined {
  if (!plan) return;
  const { progress, last_run: last } = plan;
  const started = time(progress?.started_at);
  const underWay = { phase: 'now', tone: 'info', at: started, contents: [] } as const;
  if (status.installing) {
    return {
      ...underWay,
      label: 'Updating',
      detail: 'Patrol is installing updates now.',
      contents: progress?.packages ?? [],
      actionId: progress?.action_id,
    };
  }
  if (progress?.request_id && (progress.action_id || (started && now - started < PREPARING_MS))) {
    return progress.looking
      ? { ...underWay, label: 'Looking for updates', detail: 'Patrol is looking for new updates.' }
      : {
          ...underWay,
          label: 'Getting ready',
          detail: 'Patrol is preparing the update.',
          contents: progress.packages ?? [],
        };
  }
  const ended = { at: time(last?.at), contents: last?.packages ?? [], actionId: last?.action_id };
  if (plan.stopped) {
    return {
      ...ended,
      phase: 'failed',
      label: 'Failed',
      tone: 'danger',
      detail: sentences(last?.summary, PATROL_STOPPED_UPDATES),
    };
  }
  if (plan.watch) {
    return {
      ...ended,
      phase: 'now',
      label: 'Updated, checking',
      tone: 'info',
      at: time(plan.watch.from) ?? ended.at,
      detail: sentences(last?.summary, PATROL_CHECKS_UPDATE),
    };
  }

  const wait = (label: string, detail: string, more: Partial<State> = {}): State => ({
    phase: 'waiting',
    tone: 'muted',
    label,
    detail,
    contents: [],
    ...more,
  });
  const blocked = { tone: 'warning' } as const;
  if (status.changed) return wait('Can’t update', status.blocked ?? '', blocked);
  if (status.gap && !status.passing) return wait('Can’t update', status.gap, blocked);
  if (status.waiting > 0) {
    const count = waitingCount(status.waiting);
    if (allStopped)
      return wait('Changes stopped', `${count} Somebody stopped all changes.`, blocked);
    if (status.needs_pro) {
      return wait('Can’t update', 'Installing updates on a schedule needs Pulse Pro.', blocked);
    }
    const next = nextUpdateWindow(plan, now);
    if (patrolWaitsForAnother({ plan, status })) {
      return wait(
        'Waiting for another',
        `${count} Something else gets the same updates first. Patrol waits until it knows how that went.`,
      );
    }
    const reason = plan.held?.summary ?? (last?.state === 'skipped' ? last.summary : undefined);
    if (reason) {
      const again = status.due ? time(progress?.next_try) : undefined;
      return wait('Held back', sentences(count, reason, zoneNote(plan.timezone)), {
        ...blocked,
        next: status.due ? (again && again > now ? `At ${localClock(again)}` : undefined) : next,
      });
    }
    return status.due
      ? wait('Waiting its turn', `${count} Patrol updates one thing at a time.`)
      : wait(
          'Scheduled',
          sentences(count, 'Patrol installs them in the next window.', zoneNote(plan.timezone)),
          { next },
        );
  }
  if (last?.state !== 'installed' || !ended.at || now - ended.at > RECENT_MS) return;
  return {
    ...ended,
    phase: 'done',
    label: 'Updated',
    tone: 'success',
    detail: last.summary,
    settled: true,
  };
}

function actionState(action: ActionAuditRecord, now: number): State | undefined {
  const at = time(action.updatedAt);
  const base = { at, contents: [], actionId: action.id };
  if (action.state === 'executing') {
    return {
      ...base,
      phase: 'now',
      label: 'Updating',
      tone: 'info',
      detail: 'Someone started this update in Pulse.',
    };
  }
  if ((action.state !== 'completed' && action.state !== 'failed') || !at || now - at > RECENT_MS) {
    return;
  }
  const truth = action.result?.actionResultV2;
  const result = getActionAuditResultPresentation(action);
  const ended = (label: string, tone: StatusIndicatorVariant, detail?: string): State => ({
    ...base,
    phase: tone === 'danger' ? 'failed' : 'done',
    label,
    tone,
    detail: detail || 'Open the record to see what happened.',
  });
  if (result?.kind === 'refusal') return ended('Not installed', 'muted', result.detail);
  if (truth?.execution.status === 'inconclusive' || (!truth && !action.result)) {
    return ended('Not confirmed', 'warning', result?.detail);
  }
  if (result?.kind !== 'success' || action.state === 'failed') {
    return ended('Failed', 'danger', result?.detail);
  }
  if (truth?.verification.status === 'contradicted') {
    return ended(
      'Failed',
      'danger',
      sentences('The check afterwards failed.', truth.verification.summary),
    );
  }
  if (truth?.verification.status !== 'confirmed' || truth.verification.evidenceClass === 'none') {
    const verification = truth?.verification.summary?.trim();
    const note = verification && verification !== result.detail ? verification : undefined;
    return ended('Not confirmed', 'warning', sentences(result.detail, note));
  }
  return { ...ended('Updated', 'success', result.detail), settled: true };
}

const PHASES: UpdatePhase[] = ['now', 'failed', 'waiting', 'done'];

/** What Pulse is updating, will update and has updated, one row for each thing. */
export function updateProgressRows(input: {
  subjects: readonly PatrolUpdateSubject[];
  stopped: boolean;
  actions: readonly ActionAuditRecord[];
  now: number;
}): UpdateProgressRow[] {
  const rows = new Map<string, UpdateProgressRow>();
  for (const subject of input.subjects) {
    const state = patrolState(subject, input.stopped, input.now);
    if (!state) continue;
    rows.set(subject.resource_id, {
      ...state,
      id: subject.resource_id,
      name: subject.name || 'Something Pulse no longer sees',
      container: ['app-container', 'system-container'].includes(subject.type),
    });
  }
  const byHand = new Map<string, UpdateProgressRow>();
  for (const action of input.actions) {
    const state = actionState(action, input.now);
    const id = action.request.resourceId;
    const known = byHand.get(id);
    // Only the latest attempt says how it is now.
    if (!state || (known && (known.phase === 'now' || (known.at ?? 0) >= (state.at ?? 0))))
      continue;
    byHand.set(id, {
      ...state,
      id,
      name: getActionResourcePresentation(id, action.resource).label,
      container:
        action.request.capabilityName === 'update' || /container/.test(action.resource?.type ?? ''),
    });
  }
  for (const [id, row] of byHand) {
    const planned = rows.get(id);
    const newer = (row.at ?? 0) > (planned?.at ?? 0);
    if (
      !planned ||
      row.phase === 'now' ||
      (planned.phase === 'done' && newer) ||
      // A failure says more than that Patrol will try later.
      (planned.phase === 'waiting' && row.phase === 'failed')
    ) {
      rows.set(id, row);
    }
  }
  return [...rows.values()].sort(
    (a, b) =>
      PHASES.indexOf(a.phase) - PHASES.indexOf(b.phase) ||
      (a.phase === 'waiting' ? 0 : (b.at ?? 0) - (a.at ?? 0)) ||
      a.name.localeCompare(b.name) ||
      a.id.localeCompare(b.id),
  );
}

const phaseWords: [UpdatePhase, string][] = [
  ['now', 'running'],
  ['failed', 'failed'],
  ['waiting', 'waiting'],
  ['done', 'done'],
];

/** "1 running · 3 waiting · 5 done" */
export const updateProgressCounts = (rows: readonly UpdateProgressRow[]) =>
  phaseWords
    .map(([phase, words]) => [rows.filter((row) => row.phase === phase).length, words] as const)
    .filter(([count]) => count)
    .map(([count, words]) => `${count} ${words}`)
    .join(' · ');

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`;

/**
 * What Pulse updated since yesterday morning, for a line on Summary. It counts
 * only what Pulse installed and has finished checking. Failures stay apart.
 */
export function recentlyUpdated(rows: readonly UpdateProgressRow[], now: number) {
  const today = new Date(now).setHours(0, 0, 0, 0);
  // The date, and not 24 hours, because a day with a clock change is not that long.
  const yesterday = new Date(today).setDate(new Date(today).getDate() - 1);
  const recent = (row: UpdateProgressRow) => (row.at ?? 0) >= yesterday;
  const updated = rows.filter((row) => row.settled && recent(row));
  const failed = rows.filter((row) => row.phase === 'failed' && recent(row));
  if (!updated.length && !failed.length) return;
  const when = (group: UpdateProgressRow[]) =>
    group.every((row) => row.at! >= today) ? 'today' : 'since yesterday';
  const containers = updated.filter((row) => row.container).length;
  const machines = updated.length - containers;
  const what =
    updated.length <= 2
      ? updated.map((row) => row.name).join(' and ')
      : [containers && plural(containers, 'container'), machines && plural(machines, 'machine')]
          .filter(Boolean)
          .join(' and ');
  return {
    text: [
      failed.length && `${plural(failed.length, 'update')} failed ${when(failed)}`,
      updated.length && `Pulse updated ${what} ${when(updated)}`,
    ]
      .filter(Boolean)
      .join('. '),
    failed: failed.length,
  };
}

/** The last column: when it goes on, or how long ago it was. */
export const updateProgressWhen = (row: UpdateProgressRow, now: number) =>
  row.next ?? (row.at ? formatRelativeTime(row.at, { compact: true, now }) : '');
