import type { PatrolRoundCheck, PatrolRounds } from '@/api/patrol';

interface CheckWords {
  /** The check, in the list of what Patrol looks at. */
  label: string;
  /** What is wrong, when it is wrong in several places. */
  several: (count: number) => string;
  /** The same where it was tried and did not work. */
  severalFailed?: (count: number) => string;
  /** What to do about it, where the summary doesn't already say. */
  advice?: string;
}

// In the order they are shown: what is broken first, then security, then the
// things that can wait for a quiet evening.
const CHECKS: Record<string, CheckWords> = {
  running: { label: 'Running', several: (n) => `${n} things are not running properly` },
  health: { label: 'Disk and storage health', several: (n) => `${n} disks or pools have trouble` },
  disk: {
    label: 'Disk space',
    several: (n) => `${n} disks are full or filling up fast`,
    advice: 'Make room, or make the disk bigger, before it fills up.',
  },
  packages: {
    label: 'Installs finished',
    several: (n) => `${n} systems have an install that stopped halfway`,
  },
  security_updates: {
    label: 'Security updates',
    several: (n) => `${n} systems have had security updates waiting for over a week`,
  },
  os_support: {
    label: 'System still supported',
    several: (n) => `${n} systems no longer get free security fixes`,
  },
  restart: {
    label: 'Restart after updates',
    several: (n) => `${n} systems need a restart to finish updating`,
    advice: 'Until then they keep running the old, unfixed software.',
  },
  backup: {
    label: 'Backups',
    several: (n) => `${n} systems have a backup that is over a month old`,
    severalFailed: (n) => `The last backup of ${n} systems failed`,
    advice: 'Check the backup job on its Proxmox machine.',
  },
  image: { label: 'Container images', several: (n) => `${n} images have trouble` },
  automatic_updates: {
    label: 'Updates Patrol installs',
    several: (n) => `Patrol can't keep ${n} systems updated as you asked`,
  },
};

const ORDER = Object.keys(CHECKS);
const PRESSING = new Set(['running', 'health', 'disk']);

/** True for a check that finds something broken. The rest can wait for a quiet evening. */
export const isPressingPatrolCheck = (id: string): boolean => PRESSING.has(id);

/** The same for one problem. A backup that failed is broken, one that is old can wait. */
export const isPressingPatrolIssue = (issue: Pick<PatrolRoundCheck, 'id' | 'failed'>): boolean =>
  isPressingPatrolCheck(issue.id) || issue.failed === true;

const rank = (id: string) => (ORDER.includes(id) ? ORDER.indexOf(id) : ORDER.length);

/** Everything with security updates waiting, however long they have waited. */
export const patrolBehindOnSecurity = (rounds: PatrolRounds): Set<string> =>
  new Set([
    ...rounds.resources
      .filter((resource) => resource.issues?.some((issue) => issue.id === 'security_updates'))
      .map((resource) => resource.resource_id),
    ...rounds.checks
      .filter((check) => check.id === 'security_updates')
      .flatMap((check) => check.noted ?? [])
      .flatMap((note) => note.resource_ids),
  ]);

/** Names a few things, and counts the rest. */
export function namePatrolThings(names: readonly string[], shown = 4): string {
  const more = names.length - shown;
  const last = more > 0 ? `${more} more` : names.at(-1);
  const first = more > 0 ? names.slice(0, shown) : names.slice(0, -1);
  return first.length > 0 ? `${first.join(', ')} and ${last}` : (last ?? '');
}

export const patrolRoundName = (rounds: PatrolRounds | null | undefined, id: string): string =>
  rounds?.resources.find((resource) => resource.resource_id === id)?.name ?? id;

export const patrolRoundCheckLabel = (id: string): string => CHECKS[id]?.label ?? id;

export interface PatrolRoundIssue {
  resourceId: string;
  name: string;
  type: string;
  check: PatrolRoundCheck;
}

export interface PatrolRoundIssueGroup {
  /** One check has two groups where some of its problems can wait and some can't. */
  key: string;
  /** The check. */
  id: string;
  pressing: boolean;
  title: string;
  advice?: string;
  issues: PatrolRoundIssue[];
}

/**
 * The problems of a round, one entry per kind, so ten of the same read as one.
 * What failed is a kind of its own, before what can wait. A guest and the agent
 * inside it are one machine, and the guest speaks for both.
 */
export function groupPatrolRoundIssues(
  rounds: PatrolRounds | null,
  skip: (resourceId: string, checkId: string) => boolean = () => false,
): PatrolRoundIssueGroup[] {
  const groups = new Map<string, PatrolRoundIssue[]>();
  for (const resource of rounds?.resources ?? []) {
    if (resource.repeats) continue;
    for (const check of resource.issues ?? []) {
      if (check.accepted || skip(resource.resource_id, check.id)) continue;
      const key = check.failed ? `${check.id}-failed` : check.id;
      groups.set(key, [
        ...(groups.get(key) ?? []),
        { resourceId: resource.resource_id, name: resource.name, type: resource.type, check },
      ]);
    }
  }
  return [...groups]
    .map(([key, issues]) => {
      const { id, failed } = issues[0].check;
      const words = CHECKS[id];
      const several = (failed && words?.severalFailed) || words?.several;
      return {
        key,
        id,
        pressing: isPressingPatrolIssue(issues[0].check),
        title:
          issues.length === 1
            ? `${issues[0].name}: ${issues[0].check.summary}`
            : (several?.(issues.length) ?? `${issues.length} problems`),
        advice: words?.advice,
        issues,
      };
    })
    .sort((a, b) => Number(b.pressing) - Number(a.pressing) || rank(a.id) - rank(b.id));
}

export const acceptedPatrolRoundIssues = (rounds: PatrolRounds | null): PatrolRoundIssue[] =>
  (rounds?.resources ?? []).flatMap((resource) =>
    (resource.repeats ? [] : (resource.issues ?? []))
      .filter((check) => check.accepted)
      .map((check) => ({
        resourceId: resource.resource_id,
        name: resource.name,
        type: resource.type,
        check,
      })),
  );

export const sortPatrolRoundChecks = <T extends { id: string }>(checks: readonly T[]): T[] =>
  [...checks].sort((a, b) => rank(a.id) - rank(b.id));

export function describePatrolRoundInterval(seconds = 300): string {
  const minutes = Math.max(1, Math.round(seconds / 60));
  return minutes === 1 ? 'Every minute' : `Every ${minutes} minutes`;
}
