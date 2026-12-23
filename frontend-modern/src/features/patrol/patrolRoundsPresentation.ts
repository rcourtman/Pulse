import type { PatrolRoundCheck, PatrolRounds } from '@/api/patrol';

interface CheckWords {
  /** The check, in the list of what Patrol looks at. */
  label: string;
  /** What is wrong, when it is wrong in several places. */
  several: (count: number) => string;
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
    several: (n) => `${n} backups are more than a month old`,
    advice: 'Check the backup job on its Proxmox machine.',
  },
  image: { label: 'Container images', several: (n) => `${n} images have trouble` },
};

const ORDER = Object.keys(CHECKS);
const rank = (id: string) => (ORDER.includes(id) ? ORDER.indexOf(id) : ORDER.length);

export const patrolRoundCheckLabel = (id: string): string => CHECKS[id]?.label ?? id;

export interface PatrolRoundIssue {
  resourceId: string;
  name: string;
  type: string;
  check: PatrolRoundCheck;
}

export interface PatrolRoundIssueGroup {
  id: string;
  title: string;
  advice?: string;
  issues: PatrolRoundIssue[];
}

/** The problems of a round, one entry per kind, so ten of the same read as one. */
export function groupPatrolRoundIssues(
  rounds: PatrolRounds | null,
  skip: (resourceId: string, checkId: string) => boolean = () => false,
): PatrolRoundIssueGroup[] {
  const groups = new Map<string, PatrolRoundIssue[]>();
  for (const resource of rounds?.resources ?? []) {
    for (const check of resource.issues ?? []) {
      if (check.accepted || skip(resource.resource_id, check.id)) continue;
      groups.set(check.id, [
        ...(groups.get(check.id) ?? []),
        { resourceId: resource.resource_id, name: resource.name, type: resource.type, check },
      ]);
    }
  }
  return [...groups]
    .sort(([a], [b]) => rank(a) - rank(b))
    .map(([id, issues]) => ({
      id,
      title:
        issues.length === 1
          ? `${issues[0].name}: ${issues[0].check.summary}`
          : (CHECKS[id]?.several(issues.length) ?? `${issues.length} problems`),
      advice: CHECKS[id]?.advice,
      issues,
    }));
}

export const acceptedPatrolRoundIssues = (rounds: PatrolRounds | null): PatrolRoundIssue[] =>
  (rounds?.resources ?? []).flatMap((resource) =>
    (resource.issues ?? [])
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
