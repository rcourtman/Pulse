import type { PatrolRoundReason, PatrolRoundResource, PatrolRounds } from '@/api/patrol';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import {
  groupPatrolRoundIssues,
  isPressingPatrolCheck,
  isPressingPatrolIssue,
  type PatrolRoundIssueGroup,
} from './patrolRoundsPresentation';

type Finding = Pick<UnifiedFinding, 'id' | 'resourceId' | 'category' | 'severity'>;

/** Something that needs somebody, whoever noticed it. */
export type PatrolNeed<F extends Finding = UnifiedFinding> =
  | { kind: 'group'; key: string; urgent: false; group: PatrolRoundIssueGroup }
  | { kind: 'finding'; key: string; urgent: boolean; finding: F };

// What a finding of this category is about, in the words of the everyday
// checks. Security is left out: an open port and a missing update are not the
// same problem.
const CHECKS_OF: Record<string, readonly string[]> = {
  reliability: ['running', 'health'],
  capacity: ['disk'],
  backup: ['backup'],
};

/** The everyday checks that a finding of this category already speaks for. */
export const patrolChecksOfFinding = (category: string): readonly string[] =>
  CHECKS_OF[category] ?? [];

const covers = (finding: Finding, resourceId: string, checkId: string) =>
  finding.resourceId === resourceId && patrolChecksOfFinding(finding.category).includes(checkId);

// Broken things first, then what can wait for a quiet evening.
function order(need: PatrolNeed<Finding>): number {
  if (need.kind === 'group') return need.group.pressing ? 1 : 3;
  switch (need.finding.severity) {
    case 'critical':
      return 0;
    case 'warning':
      return 2;
    default:
      return 4;
  }
}

/**
 * One list of what needs somebody, worst first. A finding says more than the
 * everyday check that noticed the same thing, so it takes that check's place.
 */
export function listPatrolNeeds<F extends Finding>(
  rounds: PatrolRounds | null,
  findings: readonly F[],
): PatrolNeed<F>[] {
  const groups = groupPatrolRoundIssues(rounds, (resourceId, checkId) =>
    findings.some((finding) => covers(finding, resourceId, checkId)),
  );
  const needs: PatrolNeed<F>[] = [
    ...groups.map(
      (group) => ({ kind: 'group', key: group.key, urgent: false, group }) as PatrolNeed<F>,
    ),
    ...findings.map(
      (finding) =>
        ({
          kind: 'finding',
          key: finding.id,
          urgent: finding.severity === 'critical',
          finding,
        }) as PatrolNeed<F>,
    ),
  ];
  return needs.sort((a, b) => order(a) - order(b));
}

type CheckTotals = PatrolRounds['checks'][number];

const listed = (reasons: readonly PatrolRoundReason[] | undefined, resourceId: string) =>
  reasons?.some((reason) => reason.resource_ids.includes(resourceId)) ?? false;

/** What Patrol found on this resource that the everyday check itself did not. */
function foundBesides<F extends Finding>(
  check: CheckTotals,
  resource: PatrolRoundResource,
  findings: readonly F[],
): F | undefined {
  const finding = findings.find((item) => covers(item, resource.resource_id, check.id));
  if (!finding) return undefined;
  if (resource.issues?.some((issue) => issue.id === check.id && !issue.accepted)) return undefined;
  if (listed(check.gaps, resource.resource_id) || listed(check.noted, resource.resource_id)) {
    return finding;
  }
  if (check.id === 'health' || check.id === 'running') {
    // One category, two checks. Each thing is looked at by one of them.
    const storage = resource.type === 'storage' || resource.type === 'physical_disk';
    if (storage !== (check.id === 'health')) return undefined;
  }
  return finding;
}

export interface PatrolFoundReason extends PatrolRoundReason {
  /** It is broken. Anything else a check finds can wait. */
  pressing: boolean;
}

/** What a check found, with the things it found it on. The same words are said once. */
export function patrolCheckFound(
  rounds: PatrolRounds | null,
  findings: readonly (Finding & Pick<UnifiedFinding, 'title'>)[],
  checkId: string,
): PatrolFoundReason[] {
  const check = rounds?.checks.find((item) => item.id === checkId);
  const found = new Map<string, PatrolFoundReason>();
  const add = (summary: string, resourceId: string, pressing = isPressingPatrolCheck(checkId)) => {
    const key = `${pressing} ${summary}`;
    const reason = found.get(key) ?? { summary, resource_ids: [], pressing };
    found.set(key, { ...reason, resource_ids: [...reason.resource_ids, resourceId] });
  };
  for (const resource of rounds?.resources ?? []) {
    if (resource.repeats) continue;
    const issue = resource.issues?.find((item) => item.id === checkId && !item.accepted);
    if (issue) add(issue.summary ?? '', resource.resource_id, isPressingPatrolIssue(issue));
    else {
      const finding = check && foundBesides(check, resource, findings);
      if (finding) add(finding.title, resource.resource_id);
    }
  }
  return [...found.values()];
}

/**
 * The totals of the everyday checks, corrected by what Patrol found besides
 * them. A disk that a finding calls too full is not one of those that are fine.
 */
export function patrolCheckTotals(rounds: PatrolRounds | null, findings: readonly Finding[]) {
  return (rounds?.checks ?? []).map((check) => {
    let { ok, notes, attention, unknown } = check;
    const reclassified = new Set<string>();
    const failed = (rounds?.resources ?? []).filter(
      (resource) =>
        !resource.repeats &&
        resource.issues?.some((issue) => issue.id === check.id && issue.failed && !issue.accepted),
    ).length;
    for (const resource of rounds?.resources ?? []) {
      if (resource.repeats || !foundBesides(check, resource, findings)) continue;
      if (listed(check.gaps, resource.resource_id)) {
        unknown = Math.max(0, unknown - 1);
        reclassified.add(resource.resource_id);
      } else if (listed(check.noted, resource.resource_id)) {
        notes = Math.max(0, notes - 1);
        reclassified.add(resource.resource_id);
      } else {
        ok = Math.max(0, ok - 1);
      }
      attention += 1;
    }
    /** How many of those that need somebody are broken. The rest can wait. */
    const pressing = isPressingPatrolCheck(check.id) ? attention : Math.min(failed, attention);
    // A finding moves the resource and its count together. Keep the original
    // round intact so the next refresh can show it again if the finding clears.
    const remaining = (reasons: PatrolRoundReason[] | undefined) =>
      reclassified.size === 0
        ? reasons
        : reasons
            ?.map((reason) => ({
              ...reason,
              resource_ids: reason.resource_ids.filter((id) => !reclassified.has(id)),
            }))
            .filter((reason) => reason.resource_ids.length > 0);
    return {
      ...check,
      ok,
      notes,
      attention,
      pressing,
      unknown,
      gaps: remaining(check.gaps),
      noted: remaining(check.noted),
    };
  });
}
