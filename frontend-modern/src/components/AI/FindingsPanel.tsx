/**
 * FindingsPanel
 *
 * Separated view showing:
 * - Patrol findings
 * - Threshold Alerts (user-configured rules)
 * Each section has severity-based sorting and quick actions
 *
 * Investigation and approval details are shown inline via
 * InvestigationSection and ApprovalSection components.
 */

import { Component, createSignal, createEffect, Show, For, createMemo, onCleanup } from 'solid-js';
import { useLocation } from '@solidjs/router';
import { Card } from '@/components/shared/Card';
import { Button, ButtonLink } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { PATROL_SUPPRESSION_RULES_PATH } from '@/features/patrol/PatrolSuppressionRules';
import { FormSelect } from '@/components/shared/FormSelect';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { aiIntelligenceStore, type UnifiedFinding } from '@/stores/aiIntelligence';
import { notificationStore } from '@/stores/notifications';
import { getFlappingPresentation } from '@/features/patrol/patrolHomePresentation';
import { getPatrolInvestigationVerdict } from '@/features/patrol/patrolInvestigationContextModel';
import {
  sessionCanInvestigatePatrolFindings,
  sessionCanManagePatrolSuppressionRules,
  sessionCanOpenPatrolSettingsLinks,
  sessionCanTriagePatrolFindings,
  sessionCanWritePatrolFindingNotes,
} from '@/features/patrol/patrolSessionAccess';
import { InvestigationSection, ApprovalSection } from '@/components/patrol';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import { ResourceActionsAPI } from '@/api/resourceActions';
import type { ActionDetailResponse } from '@/types/actionAudit';
import { createSuppressionRuleFromFinding, reinvestigateFinding } from '@/api/patrol';
import type { PatrolRunRecord, PatrolRuntimeState, PatrolAutonomyLevel } from '@/api/patrol';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow, useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  getFindingAlertIdentifier,
  hasTriggeringAlert,
  isAlertMirroredFinding,
} from '@/utils/findingAlertIdentity';
import {
  FilterSegmentedControl,
  type FilterSegmentOption,
} from '@/components/shared/FilterToolbar';
import { getSemanticTonePresentation } from '@/utils/semanticTonePresentation';
import { formatIdentifierLabel } from '@/utils/textPresentation';
import type { IntelligenceHealthScore } from '@/types/aiIntelligence';
import { getPatrolFindingsEmptyState } from '@/utils/patrolEmptyStatePresentation';
import { presentCapacityForecast } from '@/utils/patrolCapacityForecastPresentation';
import type { UpgradeDestination } from '@/utils/upgradeNavigation';
import CheckCircleIcon from 'lucide-solid/icons/check-circle';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import InfoIcon from 'lucide-solid/icons/info';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import XIcon from 'lucide-solid/icons/x';
import {
  buildFindingFilterOptions,
  formatFindingForClipboard,
  formatFindingLifecycleType,
  formatOperatorStateDismissCauseLabel,
  getOperatorStateDismissCause,
  formatFindingLoopState,
  getFindingActiveRuntimeSortOrder,
  getFindingSeverityPresentation,
  buildPatrolFindingDisplayGroups,
  getPatrolFindingIssueCountLabel,
  getFindingPatrolWorkflowPresentation,
  getFindingSeveritySortOrder,
  getFindingResolutionReason,
  getFindingLoopStateBadgeTone,
  getFindingStatusBadgeTone,
  getFindingStatusLabel,
  getFindingSourceBadgeTone,
  getFindingSourceLabel,
  getFindingManualControlsPresentation,
  getFindingPrimaryActionPresentation,
  getFindingSubjectPresentation,
  getFindingTitlePresentation,
  getFindingRecencyPresentation,
  getFindingReminderPresentation,
  getFindingSnoozePresentation,
  getFindingEvidencePresentation,
  hasFindingInvestigationDetails,
  getInvestigationConfidenceBadgeTone,
  getInvestigationOutcomeBadgeTone,
  getInvestigationOutcomeLabel,
  getInvestigationStatusLabel,
  getInvestigationOutcomeSortOrder,
  getInvestigationStatusBadgeTone,
  getPatrolFindingActionableState,
  getPatrolFindingQueueSummary,
  reuseIdenticalPatrolFindingDisplayGroups,
  type PatrolFindingDisplayGroup,
} from '@/utils/aiFindingPresentation';
import { copyToClipboard } from '@/utils/clipboard';

const FINDING_ROW_BADGE_PROPS = {
  appearance: 'outline',
  size: 'xs',
  shape: 'rounded',
} as const;

type FindingsPanelFilter = 'all' | 'active' | 'resolved' | 'approvals' | 'attention' | 'overdue';

function capacityForecastToneClass(tone: 'critical' | 'warning' | 'info'): string {
  switch (tone) {
    case 'critical':
      return 'text-red-700 dark:text-red-300';
    case 'warning':
      return 'text-amber-700 dark:text-amber-300';
    default:
      return 'text-sky-700 dark:text-sky-300';
  }
}

// Important, because the list's divider color would otherwise win on every row
// but the first.
function patrolSeverityAccentClass(severity: UnifiedFinding['severity']): string {
  switch (severity) {
    case 'critical':
      return 'border-l-red-500!';
    case 'warning':
      return 'border-l-amber-500!';
    case 'watch':
      return 'border-l-sky-500!';
    default:
      return 'border-l-slate-400!';
  }
}

interface FindingsPanelProps {
  resourceId?: string;
  showResolved?: boolean;
  maxItems?: number;
  onFindingClick?: (finding: UnifiedFinding) => void;
  filterOverride?: FindingsPanelFilter;
  filterFindingIds?: string[];
  showControls?: boolean;
  /** Only what the review of the one finding in `filterFindingIds` says, for a list that has its own rows. */
  reviewOnly?: boolean;
  scopeResourceIds?: string[];
  scopeResourceTypes?: string[];
  showScopeWarnings?: boolean;
  runtimeState?: PatrolRuntimeState;
  autonomyLevel?: PatrolAutonomyLevel;
  blockedReason?: string;
  overallHealth?: IntelligenceHealthScore;
  historicalRegressionCount?: number;
  coverageStale?: boolean;
  patrolRuns?: PatrolRunRecord[];
  findingsSource?: 'unified' | 'patrol';
  patrolProHandoff?: (
    finding: UnifiedFinding,
  ) => { detail: string; actionLabel?: string; destination?: UpgradeDestination } | undefined;
  patrolModeNudge?: (
    finding: UnifiedFinding,
  ) => { detail: string; actionLabel: string } | undefined;
  onPatrolModeNudgeAction?: () => void;
  patrolModeNudgeBusy?: boolean;
  runSnapshot?: Pick<
    PatrolRunRecord,
    | 'resources_checked'
    | 'scope_resource_ids'
    | 'effective_scope_resource_ids'
    | 'finding_ids'
    | 'status'
    | 'error_count'
  >;
}

function getFindingSuppressionRuleScope(finding: UnifiedFinding) {
  const resourceId = finding.resourceId.trim();
  const category = finding.category.trim();
  return {
    resourceId,
    resourceName: finding.resourceName.trim() || resourceId || 'this resource',
    category,
    canCreate: Boolean(resourceId && category),
  };
}

export const FindingsPanel: Component<FindingsPanelProps> = (props) => {
  const location = useLocation();
  const [filter, setFilter] = createSignal<FindingsPanelFilter>(props.filterOverride ?? 'active');
  // A reminder or snooze end never changes while its row stays on screen, so
  // the countdown to it, and whether a reminder is overdue, read the shared
  // clock.
  const now = useRelativeTimeNow();
  const [sortBy, setSortBy] = createSignal<'severity' | 'time'>('severity');
  const [expandedId, setExpandedId] = createSignal<string | null>(null);
  let panelRoot: HTMLDivElement | undefined;
  let reviewPanel: HTMLElement | undefined;
  let reviewBody: HTMLDivElement | undefined;
  const closeReviewPanel = () => {
    const findingId = expandedId();
    setExpandedId(null);
    setManageOpenId(null);
    if (findingId) {
      queueMicrotask(() => {
        panelRoot
          ?.querySelector<HTMLButtonElement>(
            `button[aria-controls="${CSS.escape(`finding-${findingId}-details`)}"]`,
          )
          ?.focus();
      });
    }
  };
  const [manageOpenId, setManageOpenId] = createSignal<string | null>(null);
  const [actionLoading, setActionLoading] = createSignal<string | null>(null);
  const [lastHashScrolled, setLastHashScrolled] = createSignal<string | null>(null);
  const [editingNoteId, setEditingNoteId] = createSignal<string | null>(null);
  const [noteText, setNoteText] = createSignal('');
  const [dismissingId, setDismissingId] = createSignal<string | null>(null);
  const [dismissReason, setDismissReason] = createSignal<
    'not_an_issue' | 'expected_behavior' | 'will_fix_later'
  >('will_fix_later');
  const [dismissNote, setDismissNote] = createSignal('');
  // A form opens below the button that asked for it, often off screen.
  let formOpener: HTMLElement | undefined;
  const focusForm = (e: Event, form: 'note' | 'dismiss' | 'rule') => {
    if (e.currentTarget instanceof HTMLElement) formOpener = e.currentTarget;
    queueMicrotask(() =>
      panelRoot?.querySelector<HTMLElement>(`[data-finding-form="${form}"]`)?.focus(),
    );
  };
  const leaveForm = (findingId: string) => {
    queueMicrotask(() => {
      const active = document.activeElement;
      if (active && active !== document.body && active.isConnected) return;
      const target = formOpener?.isConnected
        ? formOpener
        : panelRoot?.querySelector<HTMLElement>(
            `#${CSS.escape(`finding-${findingId}-manage`)} > summary`,
          );
      target?.focus();
    });
  };

  const isPatrolFindingsSource = createMemo(() => props.findingsSource === 'patrol');
  const hasActionToReview = (finding: UnifiedFinding) =>
    isPatrolFindingsSource() &&
    !!finding.investigationRecord?.action &&
    getFindingPatrolWorkflowPresentation(finding)?.stage === 'approval';
  const canTriageFindings = createMemo(() => sessionCanTriagePatrolFindings());
  const canWriteFindingNotes = createMemo(() => sessionCanWritePatrolFindingNotes());
  const canCreateSuppressionRules = createMemo(() => sessionCanManagePatrolSuppressionRules());
  const canInvestigateFindings = createMemo(() => sessionCanInvestigatePatrolFindings());
  const canOpenSettingsLinks = createMemo(() => sessionCanOpenPatrolSettingsLinks());
  const hasUnknownRunSnapshot = createMemo(
    () => props.runSnapshot !== undefined && props.filterFindingIds === undefined,
  );
  const hasEmptyRunSnapshot = createMemo(
    () =>
      props.runSnapshot !== undefined &&
      Array.isArray(props.filterFindingIds) &&
      props.filterFindingIds.length === 0,
  );
  const canRenderRunSnapshotWithoutSourceFindings = createMemo(
    () => hasUnknownRunSnapshot() || hasEmptyRunSnapshot(),
  );
  const shouldShowFindingLifecycle = (finding: UnifiedFinding) =>
    Boolean(finding.lifecycle && finding.lifecycle.length > 0) &&
    (!isPatrolFindingsSource() ||
      finding.status !== 'active' ||
      props.runSnapshot !== undefined ||
      filter() === 'all' ||
      filter() === 'resolved');
  const shouldShowCollapsedPrimaryAction = (finding: UnifiedFinding) =>
    isPatrolFindingsSource() &&
    finding.status === 'active' &&
    props.runSnapshot === undefined &&
    expandedId() !== finding.id &&
    canOpenSettingsLinks() &&
    Boolean(getFindingPrimaryActionPresentation(finding));
  const shouldShowInlineManualControls = (finding: UnifiedFinding) =>
    finding.status === 'active' && !isPatrolFindingsSource() && canTriageFindings();
  const sourceFindings = createMemo(() =>
    isPatrolFindingsSource() ? aiIntelligenceStore.patrolFindings : aiIntelligenceStore.findings,
  );
  const sourceFindingsLoading = createMemo(() =>
    isPatrolFindingsSource()
      ? aiIntelligenceStore.patrolFindingsLoading
      : aiIntelligenceStore.findingsLoading,
  );
  const sourceFindingsError = createMemo(() =>
    isPatrolFindingsSource()
      ? aiIntelligenceStore.patrolFindingsError
      : aiIntelligenceStore.findingsError,
  );
  const sourceFindingsNeedingAttention = createMemo(() =>
    isPatrolFindingsSource()
      ? aiIntelligenceStore.patrolFindingsNeedingAttention
      : aiIntelligenceStore.findingsNeedingAttention,
  );
  const sourceFindingsWithPendingApprovals = createMemo(() =>
    isPatrolFindingsSource()
      ? aiIntelligenceStore.patrolFindingsWithPendingApprovals
      : aiIntelligenceStore.findingsWithPendingApprovals,
  );
  // A resource scope narrows the rows to one resource, so the filter counts
  // read only its findings: a chip never counts rows it cannot show.
  const isInResourceScope = (finding: UnifiedFinding) =>
    !props.resourceId || finding.resourceId === props.resourceId;

  // Load findings on mount
  createEffect(() => {
    if (isPatrolFindingsSource()) {
      aiIntelligenceStore.loadPatrolFindings();
    } else {
      aiIntelligenceStore.loadFindings();
    }
  });

  createEffect(() => {
    if (props.filterOverride) {
      setFilter(props.filterOverride);
    }
  });

  // The Patrol findings endpoint defaults to active-only. When the
  // operator switches to a tab that needs history (Resolved, or All —
  // both surfaces are meaningless if they only show what the Active
  // tab already shows), fetch the full
  // active+resolved+dismissed+snoozed set so the audit-trail filter has
  // data to show. The trust strip credits "N auto-resolved" without
  // this load and those tabs are otherwise empty.
  createEffect(() => {
    const f = filter();
    if ((f === 'resolved' || f === 'all') && isPatrolFindingsSource()) {
      void aiIntelligenceStore.loadPatrolFindings({ includeResolved: true });
    }
  });

  // Will_fix_later commitments whose RemindAt deadline has passed. The Go
  // store's proactive sweep (SweepWillFixLaterReminders) wakes these on a 1h
  // timer; until then the Overdue commitments chip and filter surface them on
  // demand. The list is sampled on the shared clock and notifies only when its
  // ids change, so a tick that moves no deadline past now does not rebuild the
  // filtered rows. Each row's "Reminder overdue" label reads the same list, so
  // a row that mounts between ticks agrees with the chip and filter.
  const overdueFindingIds = createMemo(
    () => {
      const nowMs = now();
      return sourceFindings()
        .filter((f) => {
          if (!isInResourceScope(f)) return false;
          if (f.dismissedReason !== 'will_fix_later' || !f.remindAt) return false;
          const due = Date.parse(f.remindAt);
          return Number.isFinite(due) && due <= nowMs;
        })
        .map((f) => f.id);
    },
    [],
    {
      equals: (prev, next) =>
        prev.length === next.length && prev.every((id, index) => id === next[index]),
    },
  );
  const overdueFindingIdSet = createMemo(() => new Set(overdueFindingIds()));

  // Filter and sort findings
  const filteredFindings = createMemo(() => {
    if (hasUnknownRunSnapshot()) {
      return [];
    }

    let findings = [...sourceFindings()];

    // Filter by resource if specified
    if (props.resourceId) {
      findings = findings.filter((f) => f.resourceId === props.resourceId);
    }

    // Filter by status
    if (filter() === 'active') {
      findings = findings.filter((f) => f.status === 'active');
    } else if (filter() === 'resolved') {
      findings = findings.filter(
        (f) => f.status === 'resolved' || f.status === 'dismissed' || f.status === 'snoozed',
      );
    } else if (filter() === 'attention') {
      const attentionIds = new Set(sourceFindingsNeedingAttention().map((f) => f.id));
      findings = findings.filter((f) => attentionIds.has(f.id));
    } else if (filter() === 'approvals') {
      const approvalFindingIds = new Set(sourceFindingsWithPendingApprovals().map((f) => f.id));
      findings = findings.filter((f) => approvalFindingIds.has(f.id));
    } else if (filter() === 'overdue') {
      const overdueIds = overdueFindingIdSet();
      findings = findings.filter((f) => overdueIds.has(f.id));
    }

    // Filter by specific finding IDs if provided
    if (props.filterFindingIds !== undefined) {
      const idSet = new Set(props.filterFindingIds);
      findings = findings.filter((f) => idSet.has(f.id));
    }

    // Sort
    findings.sort((a, b) => {
      // Active findings with actionable outcomes sort above others
      const aOutcome =
        a.status === 'active' && a.investigationOutcome
          ? getInvestigationOutcomeSortOrder(a.investigationOutcome)
          : 3;
      const bOutcome =
        b.status === 'active' && b.investigationOutcome
          ? getInvestigationOutcomeSortOrder(b.investigationOutcome)
          : 3;
      if (aOutcome !== bOutcome) return aOutcome - bOutcome;

      if (sortBy() === 'severity') {
        const aPriority = getFindingSeveritySortOrder(a.severity);
        const bPriority = getFindingSeveritySortOrder(b.severity);
        if (aPriority !== bPriority) return aPriority - bPriority;

        const aRuntimePriority = getFindingActiveRuntimeSortOrder(a);
        const bRuntimePriority = getFindingActiveRuntimeSortOrder(b);
        if (aRuntimePriority !== bRuntimePriority) return aRuntimePriority - bRuntimePriority;

        // Within same severity, sort acknowledged findings below unacknowledged
        const aAcked = a.acknowledgedAt ? 1 : 0;
        const bAcked = b.acknowledgedAt ? 1 : 0;
        if (aAcked !== bAcked) return aAcked - bAcked;
      }

      const aRecency = getFindingRecencyPresentation(a);
      const bRecency = getFindingRecencyPresentation(b);
      const recencyOrder =
        new Date(bRecency.timestamp).getTime() - new Date(aRecency.timestamp).getTime();
      if (recencyOrder) return recencyOrder;

      // The API returns tied findings in no fixed order (a Patrol run stamps
      // the same time on every finding it sees), so the id settles ties and
      // rows hold their places from one refresh to the next.
      return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
    });

    // Limit items
    if (props.maxItems && props.maxItems > 0) {
      findings = findings.slice(0, props.maxItems);
    }

    return findings;
  });

  // Filter to only show Patrol findings (exclude threshold alerts)
  const allPatrolFindings = createMemo(() => {
    if (isPatrolFindingsSource()) {
      return sourceFindings();
    }
    return sourceFindings().filter(
      (f) => f.source !== 'threshold' && !f.isThreshold && !hasTriggeringAlert(f),
    );
  });
  const runSnapshotScopedPatrolFindings = createMemo(() => {
    if (hasUnknownRunSnapshot()) {
      return [];
    }
    if (props.filterFindingIds === undefined) {
      return allPatrolFindings();
    }
    const snapshotFindingIds = new Set(props.filterFindingIds);
    return allPatrolFindings().filter((finding) => snapshotFindingIds.has(finding.id));
  });
  const useRunSnapshotScopedControls = createMemo(() => props.runSnapshot !== undefined);
  const scopedNeedsAttentionCount = createMemo(() => {
    const attentionIds = new Set(sourceFindingsNeedingAttention().map((f) => f.id));
    return runSnapshotScopedPatrolFindings().filter(
      (finding) => isInResourceScope(finding) && attentionIds.has(finding.id),
    ).length;
  });
  const scopedPendingApprovalCount = createMemo(() => {
    const approvalIds = new Set(sourceFindingsWithPendingApprovals().map((finding) => finding.id));
    return runSnapshotScopedPatrolFindings().filter(
      (finding) => isInResourceScope(finding) && approvalIds.has(finding.id),
    ).length;
  });
  const filterCounts = createMemo(() => ({
    needsAttentionCount: useRunSnapshotScopedControls()
      ? scopedNeedsAttentionCount()
      : sourceFindingsNeedingAttention().filter(isInResourceScope).length,
    pendingApprovalCount: useRunSnapshotScopedControls()
      ? scopedPendingApprovalCount()
      : sourceFindingsWithPendingApprovals().filter(isInResourceScope).length,
  }));
  // Drives the Overdue commitments chip below.
  const overdueCount = createMemo(() => overdueFindingIds().length);
  // Active findings that restate an active alert (backend-stamped mirror).
  // They are demoted into a collapsed group below the list rather than shown
  // as separate items: the alert already owns that condition on the Patrol
  // inbox and the Alerts page.
  const alertMirroredFindings = createMemo(() =>
    isPatrolFindingsSource() ? filteredFindings().filter(isAlertMirroredFinding) : [],
  );
  const patrolFindings = createMemo(() => {
    if (isPatrolFindingsSource()) {
      return filteredFindings().filter((finding) => !isAlertMirroredFinding(finding));
    }
    return filteredFindings().filter(
      (f) => f.source !== 'threshold' && !f.isThreshold && !hasTriggeringAlert(f),
    );
  });
  const shouldGroupActivePatrolFindings = createMemo(
    () =>
      isPatrolFindingsSource() &&
      filter() === 'active' &&
      props.runSnapshot === undefined &&
      props.resourceId === undefined,
  );
  // Rows and the open review are keyed by group, so a group whose findings did
  // not change is kept: a refresh that touches other findings leaves its row,
  // and the review open beside it, in place.
  const patrolFindingDisplayGroups = createMemo<PatrolFindingDisplayGroup<UnifiedFinding>[]>(
    (previous) => {
      const findings = patrolFindings();
      const groups: PatrolFindingDisplayGroup<UnifiedFinding>[] = shouldGroupActivePatrolFindings()
        ? buildPatrolFindingDisplayGroups(findings)
        : findings.map((finding) => ({
            id: `finding:${finding.id}`,
            affectedResourceCount: 1,
            kind: 'finding' as const,
            label: getFindingSubjectPresentation(finding).label,
            primaryFinding: finding,
            relatedFindings: [],
            findings: [finding],
          }));
      return reuseIdenticalPatrolFindingDisplayGroups(previous, groups);
    },
    [],
  );
  const hasVisibleFindings = createMemo(
    () => patrolFindingDisplayGroups().length > 0 || alertMirroredFindings().length > 0,
  );
  // Retained rows and a run's own snapshot remain readable. An empty view
  // otherwise needs a successful read, even when another filter has rows.
  const needsFindingsRead = createMemo(
    () => !hasVisibleFindings() && !canRenderRunSnapshotWithoutSourceFindings(),
  );
  const selectedPatrolGroup = createMemo(() => {
    if (!isPatrolFindingsSource() || !expandedId()) return undefined;
    return patrolFindingDisplayGroups().find((group) =>
      group.findings.some((finding) => finding.id === expandedId()),
    );
  });
  const selectedPatrolFinding = createMemo(() => {
    if (!isPatrolFindingsSource()) return undefined;
    const selectedId = expandedId();
    if (!selectedId) return undefined;
    // Alert mirrors have their own disclosure instead of a display group, but
    // share the same review surface and selection as every visible finding.
    return filteredFindings().find((finding) => finding.id === selectedId);
  });
  createEffect(() => {
    if (isPatrolFindingsSource() && expandedId() && !selectedPatrolFinding()) {
      setExpandedId(null);
      setManageOpenId(null);
    }
  });
  const filterOptions = createMemo(() => buildFindingFilterOptions(filterCounts()));
  const filterSegments = createMemo<FilterSegmentOption[]>(() => {
    const segments: FilterSegmentOption[] = filterOptions().map((option) => ({
      value: option.value,
      tone: option.tone,
      label: (
        <>
          {option.label}
          <Show when={option.value === 'approvals' && aiIntelligenceStore.approvalsError}>
            {' · last known'}
          </Show>
          <Show when={typeof option.count === 'number'}>{` (${option.count})`}</Show>
        </>
      ),
    }));
    if (overdueCount() > 0) {
      segments.push({
        value: 'overdue',
        tone: 'warning',
        label: <>Overdue commitments ({overdueCount()})</>,
      });
    }
    return segments;
  });
  const emptyStateCopy = createMemo(() => {
    // 'overdue' is a FindingsPanel-local extension to the shared
    // FindingsFilter union. The empty state for that case is rendered
    // inline below (the <Show when={filter() === 'overdue'}> branch),
    // so the value passed here is intentionally a no-op fallback that
    // keeps the helper inside its FindingsFilter contract.
    const currentFilter = filter();
    const emptyFilter = currentFilter === 'overdue' ? 'all' : currentFilter;
    return getPatrolFindingsEmptyState({
      filter: emptyFilter,
      overallHealth: props.overallHealth,
      runtimeState: props.runtimeState,
      blockedReason: props.blockedReason,
      historicalRegressionCount: props.historicalRegressionCount,
      coverageStale: props.coverageStale,
      runs: props.patrolRuns,
      runSnapshot: props.runSnapshot,
    });
  });
  const emptyStateTone = createMemo(() => getSemanticTonePresentation(emptyStateCopy().tone));
  const shouldShowRichEmptyState = createMemo(
    () => filter() === 'active' || props.runSnapshot !== undefined,
  );
  // Auto-reset filter when the conditional filter buttons disappear
  createEffect(() => {
    if (filter() === 'attention' && filterCounts().needsAttentionCount === 0) {
      setFilter('active');
    }
    if (filter() === 'approvals' && filterCounts().pendingApprovalCount === 0) {
      setFilter('active');
    }
    if (filter() === 'overdue' && overdueCount() === 0) {
      setFilter('active');
    }
  });
  const showFilterControls = createMemo(
    () =>
      props.showControls !== false &&
      (useRunSnapshotScopedControls()
        ? runSnapshotScopedPatrolFindings().length > 0 ||
          filterCounts().needsAttentionCount > 0 ||
          filterCounts().pendingApprovalCount > 0 ||
          overdueCount() > 0
        : allPatrolFindings().length > 0 ||
          filterCounts().needsAttentionCount > 0 ||
          filterCounts().pendingApprovalCount > 0 ||
          overdueCount() > 0),
  );

  const isOutOfScope = (finding: UnifiedFinding): boolean => {
    if (!props.showScopeWarnings) {
      return false;
    }
    const scopeIds = props.scopeResourceIds ?? [];
    const scopeTypes = props.scopeResourceTypes ?? [];
    if (scopeIds.length === 0 && scopeTypes.length === 0) {
      return false;
    }
    const idMatch = scopeIds.length > 0 ? scopeIds.includes(finding.resourceId) : false;
    const typeMatch = scopeTypes.length > 0 ? scopeTypes.includes(finding.resourceType) : false;
    return !(idMatch || typeMatch);
  };

  const scrollToFindingHash = () => {
    const hash = location.hash;
    if (!hash || !hash.startsWith('#finding-')) {
      setLastHashScrolled(null);
      return;
    }
    if (hash === lastHashScrolled()) {
      return;
    }
    const targetId = hash.slice(1);
    const target = document.getElementById(targetId);
    if (!target) {
      return;
    }
    const prefersReducedMotion =
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    target.scrollIntoView({ behavior: prefersReducedMotion ? 'auto' : 'smooth', block: 'start' });
    setExpandedId(targetId.replace('finding-', ''));
    setLastHashScrolled(hash);
  };

  createEffect(() => {
    location.hash;
    if (isPatrolFindingsSource()) {
      aiIntelligenceStore.patrolFindingsSignal();
    } else {
      aiIntelligenceStore.findingsSignal();
    }
    requestAnimationFrame(scrollToFindingHash);
  });

  const [actionReviewDetail, setActionReviewDetail] = createSignal<ActionDetailResponse | null>(
    null,
  );
  const actionReviewChanged = async (next: ActionDetailResponse) => {
    setActionReviewDetail(next);
    // The finding that proposed the action moves with it.
    await (isPatrolFindingsSource()
      ? aiIntelligenceStore.loadPatrolFindings()
      : aiIntelligenceStore.loadFindings());
  };

  const handleAcknowledge = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setActionLoading(finding.id);
    const ok = await aiIntelligenceStore.acknowledgeFinding(finding.id);
    setActionLoading(null);
    if (ok) {
      notificationStore.success('Finding acknowledged');
    } else {
      notificationStore.error('Failed to acknowledge finding');
    }
  };

  // Operator-driven manual resolve. Use case: the operator fixed the
  // underlying issue out-of-band and wants to close the loop without
  // waiting for Pulse's auto-detection to clear it. The server records
  // auto=false so analytics can distinguish operator vs Pulse resolution;
  // re-detection still flows through the regression path.
  const handleResolve = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setActionLoading(finding.id);
    const ok = await aiIntelligenceStore.resolveFinding(finding.id);
    setActionLoading(null);
    if (ok) {
      notificationStore.success('Finding marked resolved');
    } else {
      notificationStore.error('Failed to mark finding resolved');
    }
  };

  const handleStartDismiss = (
    finding: UnifiedFinding,
    reason: 'not_an_issue' | 'expected_behavior' | 'will_fix_later',
    e: Event,
  ) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setDismissReason(reason);
    setDismissNote('');
    setDismissingId(finding.id);
    setExpandedId(finding.id);
    focusForm(e, 'dismiss');
  };

  const handleConfirmDismiss = async (findingId: string, e: Event) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setActionLoading(findingId);
    const ok = await aiIntelligenceStore.dismissFinding(
      findingId,
      dismissReason(),
      canWriteFindingNotes() ? dismissNote() : '',
    );
    setActionLoading(null);
    if (ok) {
      // A failed save keeps the panel open, and with it the reason and note.
      setDismissingId(null);
      leaveForm(findingId);
      notificationStore.success('Finding dismissed');
    } else {
      notificationStore.error('Failed to dismiss finding');
    }
  };

  const handleCancelDismiss = (findingId: string, e: Event) => {
    e.stopPropagation();
    setDismissingId(null);
    leaveForm(findingId);
  };

  const handleReopen = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setActionLoading(finding.id);
    const ok = await aiIntelligenceStore.reopenFinding(finding.id);
    setActionLoading(null);
    if (ok) {
      notificationStore.success('Finding reopened');
    } else {
      notificationStore.error('Failed to reopen finding');
    }
  };

  const handleSnooze = async (finding: UnifiedFinding, durationHours: number, e: Event) => {
    e.stopPropagation();
    if (!canTriageFindings()) return;
    setActionLoading(finding.id);
    const ok = await aiIntelligenceStore.snoozeFinding(finding.id, durationHours);
    setActionLoading(null);
    if (ok) {
      const days = durationHours / 24;
      notificationStore.success(
        `Finding snoozed for ${days > 1 ? `${days} days` : durationHours === 1 ? '1 hour' : `${durationHours} hours`}`,
      );
    } else {
      notificationStore.error('Failed to snooze finding');
    }
  };

  // Start (or re-start) Patrol's investigation of a finding. This is the
  // forward path for an un-investigated finding on the Patrol surface: it
  // moves the row from a triage dead-end into the detect → investigate →
  // propose → approve → verify loop, reusing the existing reinvestigate
  // endpoint.
  const handleInvestigate = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canInvestigateFindings()) return;
    setActionLoading(finding.id);
    try {
      const result = await reinvestigateFinding(finding.id);
      setActionLoading(null);
      if (result.success) {
        notificationStore.success('Patrol is investigating this finding');
        void Promise.all([
          aiIntelligenceStore.loadFindings(),
          aiIntelligenceStore.loadPatrolFindings(),
        ]);
      } else {
        notificationStore.warning(result.message || 'Failed to start investigation');
      }
    } catch (err) {
      setActionLoading(null);
      notificationStore.error(err instanceof Error ? err.message : 'Failed to start investigation');
    }
  };

  const handleStartEditNote = (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canWriteFindingNotes()) return;
    setEditingNoteId(finding.id);
    setNoteText(finding.userNote || '');
    focusForm(e, 'note');
  };

  const handleSaveNote = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canWriteFindingNotes()) return;
    setActionLoading(finding.id);
    const ok = await aiIntelligenceStore.setFindingNote(finding.id, noteText());
    setActionLoading(null);
    if (ok) {
      setEditingNoteId(null);
      leaveForm(finding.id);
      notificationStore.success('Note saved');
    } else {
      notificationStore.error('Failed to save note');
    }
  };

  const handleCancelNote = (findingId: string, e: Event) => {
    e.stopPropagation();
    setEditingNoteId(null);
    leaveForm(findingId);
  };

  // Create rule from this is the promotion path: take the operator's
  // implicit pattern (silencing the same {resource, category} pair
  // repeatedly) and turn it into a durable suppression rule the backend
  // remembers. After creation, future findings matching the rule
  // auto-dismiss inside FindingsStore.isSuppressedInternal rather than
  // re-surfacing every Patrol run. The button confirms the scope and
  // requires a reason so the rule has audit context.
  const [creatingRuleForId, setCreatingRuleForId] = createSignal<string | null>(null);
  const [createRuleDescription, setCreateRuleDescription] = createSignal('');

  const handleStartCreateRule = (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canCreateSuppressionRules()) return;
    const scope = getFindingSuppressionRuleScope(finding);
    if (!scope.canCreate) {
      notificationStore.error(
        'This finding is missing the resource or category needed for a scoped rule',
      );
      return;
    }
    setCreatingRuleForId(finding.id);
    setCreateRuleDescription(finding.userNote || '');
    setExpandedId(finding.id);
    focusForm(e, 'rule');
  };

  const handleCancelCreateRule = (findingId: string, e: Event) => {
    e.stopPropagation();
    setCreatingRuleForId(null);
    leaveForm(findingId);
  };

  const handleConfirmCreateRule = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    if (!canCreateSuppressionRules()) return;
    const description = createRuleDescription().trim();
    if (!description) {
      notificationStore.error('A reason for the rule is required');
      return;
    }
    const scope = getFindingSuppressionRuleScope(finding);
    if (!scope.canCreate) {
      notificationStore.error(
        'This finding is missing the resource or category needed for a scoped rule',
      );
      return;
    }
    setActionLoading(finding.id);
    try {
      await createSuppressionRuleFromFinding({
        resourceId: scope.resourceId,
        resourceName: scope.resourceName,
        category: scope.category,
        description,
      });
      notificationStore.success(
        `Rule created: future ${scope.category} findings on ${scope.resourceName} will auto-dismiss`,
      );
      setCreatingRuleForId(null);
      leaveForm(finding.id);
      // Refresh so the operator sees the finding update (typically the
      // rule takes effect on next Patrol cycle, but the local view
      // should reflect the audit-trail-of-record).
      void aiIntelligenceStore.loadDashboardData();
    } catch (err) {
      console.error('Failed to create suppression rule:', err);
      notificationStore.error('Failed to create suppression rule');
    } finally {
      setActionLoading(null);
    }
  };

  // Copy a Markdown summary of the finding to the clipboard so the operator
  // can paste it into a chat, ticket, or incident channel. The shape mirrors
  // the seven-question schema (title + impact + recommendation + trust
  // signals) so a teammate seeing the finding cold has the operator-facing
  // context they need without opening Pulse. Investigation evidence and
  // rollback plans stay out: they are not "share this finding" context.
  const handleCopyFindingSummary = async (finding: UnifiedFinding, e: Event) => {
    e.stopPropagation();
    const text = formatFindingForClipboard(finding);
    const ok = await copyToClipboard(text);
    if (ok) {
      notificationStore.success('Finding summary copied');
    } else {
      notificationStore.error('Could not copy finding summary');
    }
  };

  // Rows and the open review stay mounted across refreshes, so their ages read
  // the shared clock to keep moving.
  const formatTime = (isoString: string) =>
    formatRelativeTime(isoString, { compact: true, now: now() });

  // Mirror the backend's DefaultWillFixLaterRemindAfter (7 days) so the dismiss
  // confirmation panel can preview the remind-at date before the operator
  // confirms. Kept as a helper instead of a constant so the date stays current
  // each time the panel re-renders.
  const formatWillFixLaterRemindDate = (): string => {
    const remindAt = new Date(getServerNow() + 7 * 24 * 60 * 60 * 1000);
    try {
      return remindAt.toLocaleDateString(undefined, {
        weekday: 'short',
        month: 'short',
        day: 'numeric',
      });
    } catch {
      return remindAt.toISOString().slice(0, 10);
    }
  };

  // Get meaningful resolution reason based on finding type
  const getResolutionReason = (finding: UnifiedFinding): string => {
    const resolvedTime = finding.resolvedAt ? formatTime(finding.resolvedAt) : '';
    return getFindingResolutionReason(finding, resolvedTime);
  };

  // Render a single finding item
  const renderFindingItem = (
    finding: UnifiedFinding,
    showSourceBadge: boolean = false,
    options: { hideSubject?: boolean; relatedFindings?: readonly UnifiedFinding[] } = {},
  ) => {
    const recency = getFindingRecencyPresentation(finding);
    const subject = getFindingSubjectPresentation(finding);
    const title = getFindingTitlePresentation(finding);
    const manualControls = getFindingManualControlsPresentation(finding);
    const severityPresentation = getFindingSeverityPresentation(finding);
    const rowPrimaryAction = getFindingPrimaryActionPresentation(finding);
    const patrolWorkflow = () =>
      getFindingPatrolWorkflowPresentation(
        finding,
        aiIntelligenceStore.patrolPendingApprovals,
        now(),
        aiIntelligenceStore.approvalsReadState,
      );
    const patrolActionableState = () =>
      getPatrolFindingActionableState(
        finding,
        aiIntelligenceStore.patrolPendingApprovals,
        now(),
        aiIntelligenceStore.approvalsReadState,
      );
    const patrolQueueSummary = () => getPatrolFindingQueueSummary(finding);
    const collapsedApprovalAction = () => {
      const workflow = patrolWorkflow();
      return workflow?.stage === 'approval' ? workflow : undefined;
    };
    const shouldShowLoopStateBadge = () =>
      !isPatrolFindingsSource() &&
      finding.status === 'active' &&
      finding.source !== 'ai-patrol' &&
      Boolean(finding.loopState) &&
      finding.loopState !== 'detected' &&
      !finding.investigationStatus &&
      !finding.investigationOutcome;
    const shouldShowInvestigationStatusBadge = () =>
      !isPatrolFindingsSource() &&
      Boolean(finding.investigationStatus) &&
      !(
        finding.investigationOutcome &&
        finding.investigationStatus !== 'running' &&
        finding.investigationStatus !== 'pending'
      );
    const shouldShowInvestigationOutcomeBadge = () =>
      !isPatrolFindingsSource() &&
      Boolean(finding.investigationOutcome) &&
      finding.investigationStatus !== 'running' &&
      finding.investigationStatus !== 'pending';
    const shouldShowInvestigationConfidenceBadge = () =>
      !isPatrolFindingsSource() && Boolean(finding.investigationRecord?.confidence);

    const toggleExpanded = () => {
      if (expandedId() === finding.id) {
        setExpandedId(null);
        setManageOpenId(null);
      } else {
        setExpandedId(finding.id);
        setManageOpenId(null);
        // Activity can place the review below the entire list. Follow an
        // explicit selection, never a background refresh or a delayed read.
        if (hasActionToReview(finding)) {
          queueMicrotask(() => {
            if (expandedId() !== finding.id) return;
            if (reviewBody) reviewBody.scrollTop = 0;
            reviewPanel?.focus();
          });
        }
      }
      props.onFindingClick?.(finding);
    };

    const toggleFindingOptions = (event: MouseEvent) => {
      event.stopPropagation();
      if (expandedId() === finding.id && manageOpenId() === finding.id) {
        setExpandedId(null);
        setManageOpenId(null);
        return;
      }
      setExpandedId(finding.id);
      setManageOpenId(finding.id);
      props.onFindingClick?.(finding);
    };

    return (
      <div
        id={`finding-${finding.id}`}
        class={`p-3 transition-colors ${
          isPatrolFindingsSource()
            ? `border-l-2 ${patrolSeverityAccentClass(finding.severity)} ${
                expandedId() === finding.id ? '' : 'hover:bg-surface-hover'
              }`
            : ''
        } ${
          finding.status === 'active'
            ? finding.acknowledgedAt
              ? 'opacity-95 hover:opacity-100 bg-surface-alt'
              : isPatrolFindingsSource()
                ? ''
                : 'hover:bg-surface-hover'
            : 'opacity-95 bg-surface-alt hover:opacity-100'
        }`}
      >
        {/* Finding header */}
        <div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div
            role="button"
            tabIndex={0}
            aria-expanded={expandedId() === finding.id}
            aria-controls={`finding-${finding.id}-details`}
            onClick={toggleExpanded}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                toggleExpanded();
              }
            }}
            class="min-w-0 flex-1 cursor-pointer rounded-sm text-left focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
          >
            <div class="flex items-center gap-2 flex-wrap">
              {/* Status badge for non-active findings */}
              <Show when={finding.status !== 'active'}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getFindingStatusBadgeTone(finding.status)}
                >
                  {getFindingStatusLabel(finding.status)}
                </MetadataBadge>
              </Show>
              {/* Source badge - only show when requested */}
              <Show when={showSourceBadge}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getFindingSourceBadgeTone(finding.source)}
                >
                  {getFindingSourceLabel(finding.source)}
                </MetadataBadge>
              </Show>
              {/* Severity badge */}
              <MetadataBadge
                {...FINDING_ROW_BADGE_PROPS}
                tone={severityPresentation.badgeTone}
                uppercase={severityPresentation.uppercase}
              >
                {severityPresentation.label}
              </MetadataBadge>
              {/* Flapping: the store collapsed repeated open/resolved
                  transitions into one row; say so instead of letting the
                  regression counter climb silently. */}
              <Show when={finding.flapping}>
                {(flapping) => (
                  <MetadataBadge
                    {...FINDING_ROW_BADGE_PROPS}
                    tone="warning"
                    title={
                      getFlappingPresentation(flapping().transition_count, flapping().window_hours)
                        .detail
                    }
                  >
                    {
                      getFlappingPresentation(flapping().transition_count, flapping().window_hours)
                        .label
                    }
                  </MetadataBadge>
                )}
              </Show>
              {/* Patrol actionable state — plain-language translation of
                  investigation state that the contract allows on the
                  collapsed Patrol row (approval required, investigating,
                  verifying fix, fix failed). Raw investigation-status and
                  investigation-outcome badges stay hidden for Patrol
                  findings; this badge surfaces the operator-facing meaning. */}
              <Show when={isPatrolFindingsSource()}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={patrolActionableState()?.tone ?? 'muted'}
                >
                  {patrolActionableState()?.label ?? 'Needs review'}
                </MetadataBadge>
              </Show>
              {/* Alert-triggered badge */}
              <Show when={!isPatrolFindingsSource() && hasTriggeringAlert(finding)}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone="warning"
                  title={
                    finding.alertType
                      ? `Alert: ${finding.alertType}`
                      : `Alert Identifier: ${getFindingAlertIdentifier(finding)}`
                  }
                >
                  Alert-triggered
                </MetadataBadge>
              </Show>
              <Show when={finding.acknowledgedAt && finding.status === 'active'}>
                <MetadataBadge {...FINDING_ROW_BADGE_PROPS} tone="muted">
                  Acknowledged
                </MetadataBadge>
              </Show>
              <Show when={shouldShowLoopStateBadge()}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getFindingLoopStateBadgeTone(finding.loopState!)}
                  title={`Patrol status: ${formatFindingLoopState(finding.loopState!)}`}
                >
                  {formatFindingLoopState(finding.loopState!)}
                </MetadataBadge>
              </Show>
              <Show when={isOutOfScope(finding)}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone="warning"
                  title="This finding references a resource outside the selected run scope."
                >
                  Out of scope
                </MetadataBadge>
              </Show>
              {/* Non-Patrol investigation status badge — only when no outcome badge will show. */}
              <Show when={shouldShowInvestigationStatusBadge()}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getInvestigationStatusBadgeTone(finding.investigationStatus!)}
                  title={`Investigation: ${getInvestigationStatusLabel(finding.investigationStatus!)}`}
                >
                  <Show
                    when={
                      finding.investigationStatus === 'running' ||
                      finding.investigationStatus === 'pending'
                    }
                  >
                    <Show
                      when={finding.investigationStatus === 'running'}
                      fallback={
                        <span
                          class="h-2 w-2 rounded-full bg-current motion-safe:animate-pulse"
                          aria-hidden="true"
                        />
                      }
                    >
                      <LoadingSpinner size="xs" />
                    </Show>
                  </Show>
                  {getInvestigationStatusLabel(finding.investigationStatus!)}
                </MetadataBadge>
              </Show>
              {/* Non-Patrol investigation outcome badge — replaces status badge when known. */}
              <Show when={shouldShowInvestigationOutcomeBadge()}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getInvestigationOutcomeBadgeTone(finding.investigationOutcome!)}
                >
                  {getInvestigationOutcomeLabel(finding.investigationOutcome!)}
                </MetadataBadge>
              </Show>
              {/* Non-Patrol confidence badge. Patrol keeps investigation detail
                  in the expanded issue so the default row stays simple. */}
              <Show when={shouldShowInvestigationConfidenceBadge()}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone={getInvestigationConfidenceBadgeTone(
                    finding.investigationRecord!.confidence!,
                  )}
                  title={`Investigation confidence: ${finding.investigationRecord!.confidence!}`}
                >
                  {finding.investigationRecord!.confidence!} confidence
                </MetadataBadge>
              </Show>
              {/* Regression pill — Pulse's "Learn" signal on the collapsed row.
                  A finding that has regressed before is not a one-off; it
                  needs to be triaged differently from a fresh detection.
                  Sits next to the confidence badge so trust + recurrence
                  can be scanned together without expanding the card. */}
              <Show when={!isPatrolFindingsSource() && (finding.regressionCount || 0) > 0}>
                <MetadataBadge
                  {...FINDING_ROW_BADGE_PROPS}
                  tone="warning"
                  title={`This finding has regressed ${finding.regressionCount} time${finding.regressionCount === 1 ? '' : 's'} after being resolved before.`}
                >
                  regressed {finding.regressionCount}×
                </MetadataBadge>
              </Show>
              {/* Title */}
              <span
                class={`font-medium text-sm max-sm:w-full sm:truncate ${
                  finding.status === 'active' ? 'text-base-content' : 'text-muted'
                }`}
              >
                {title.label}
              </span>
            </div>
            {/* Resource info */}
            <div class="mt-1 text-xs text-muted">
              <Show
                when={options.hideSubject}
                fallback={
                  <>
                    {subject.label} {' · '} {recency.label} {formatTime(recency.timestamp)}
                  </>
                }
              >
                {recency.label} {formatTime(recency.timestamp)}
              </Show>
              <Show when={finding.status === 'resolved' && finding.resolvedAt}>
                <span class="ml-2 text-emerald-700 dark:text-emerald-300">
                  {' · '}
                  {getResolutionReason(finding)}
                </span>
              </Show>
              <Show when={finding.dismissedReason}>
                <span class="ml-2 text-muted">
                  {' · '}({formatIdentifierLabel(finding.dismissedReason)})
                </span>
              </Show>
              {/* Distinguish Pulse-auto-suppressed dismissals from operator
                  decisions — both serialize as DismissedReason=
                  'expected_behavior' on the wire, but the auto-dismiss
                  carries `operator_state_cause` lifecycle metadata. The
                  badge attributes the suppression so the operator sees
                  "Pulse stayed quiet because of my maintenance window"
                  vs "I decided this was expected." */}
              <Show
                when={(() => {
                  const cause = getOperatorStateDismissCause(finding);
                  return cause && formatOperatorStateDismissCauseLabel(cause);
                })()}
              >
                <span
                  class="ml-2 text-blue-700 dark:text-blue-300"
                  title="Auto-suppressed by Pulse based on operator-set state for this resource."
                >
                  {' · '}auto:{' '}
                  {formatOperatorStateDismissCauseLabel(getOperatorStateDismissCause(finding))}
                </span>
              </Show>
              <Show
                when={getFindingReminderPresentation(
                  finding,
                  now(),
                  overdueFindingIdSet().has(finding.id),
                )}
              >
                {(reminder) => (
                  <span class="ml-2 text-amber-700 dark:text-amber-300" title={reminder().title}>
                    {' · '}
                    {reminder().label}
                  </span>
                )}
              </Show>
              <Show when={getFindingSnoozePresentation(finding, now())}>
                {(snooze) => (
                  <span class="ml-2 text-blue-700 dark:text-blue-300" title={snooze().title}>
                    {' · '}
                    {snooze().label}
                  </span>
                )}
              </Show>
              <Show when={finding.acknowledgedAt && finding.status === 'active'}>
                <span class="ml-2 text-muted">
                  {' · '}acknowledged {formatTime(finding.acknowledgedAt!)}
                </span>
              </Show>
              <Show when={finding.status === 'active' && finding.lastInvestigatedAt}>
                <span class="ml-2 text-muted">
                  {' · '}last investigated {formatTime(finding.lastInvestigatedAt!)}
                </span>
              </Show>
            </div>
            <Show when={isPatrolFindingsSource()}>
              <p class="mt-1.5 line-clamp-3 text-xs leading-5 text-muted sm:line-clamp-1">
                {patrolQueueSummary()}
              </p>
            </Show>
          </div>
          {/* Actions */}
          <div class="flex shrink-0 items-center justify-end gap-1">
            <Show
              when={
                !isPatrolFindingsSource() && expandedId() !== finding.id
                  ? collapsedApprovalAction()
                  : undefined
              }
            >
              {(action) => (
                <button
                  type="button"
                  onClick={toggleExpanded}
                  class="inline-flex min-h-11 items-center rounded-sm bg-amber-700 px-2.5 py-1 text-xs font-semibold text-white transition-colors hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
                  classList={{
                    'max-w-28': aiIntelligenceStore.approvalsReadState !== 'ready',
                    'whitespace-normal': aiIntelligenceStore.approvalsReadState !== 'ready',
                  }}
                  title={action().detail}
                >
                  {action().label}
                </button>
              )}
            </Show>
            <Show when={shouldShowCollapsedPrimaryAction(finding) && rowPrimaryAction}>
              {(action) => (
                <a
                  href={action().href}
                  onClick={(e) => e.stopPropagation()}
                  class="inline-flex min-h-11 items-center rounded-sm bg-blue-600 px-2 py-1 text-xs font-semibold text-white transition-colors hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
                >
                  {action().label}
                </a>
              )}
            </Show>
            <Show when={shouldShowInlineManualControls(finding)}>
              <Show when={manualControls.acknowledge && !finding.acknowledgedAt}>
                <button
                  type="button"
                  onClick={(e) => handleAcknowledge(finding, e)}
                  class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-sm p-1.5 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 sm:min-w-0"
                  aria-label={`Acknowledge ${title.label}`}
                  title="Acknowledge"
                  disabled={actionLoading() === finding.id}
                >
                  <svg
                    class="w-4 h-4"
                    fill="none"
                    stroke="currentColor"
                    viewBox="0 0 24 24"
                    aria-hidden="true"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M9 12l2 2 4-4"
                    />
                  </svg>
                </button>
              </Show>
              <Show when={manualControls.snooze}>
                <button
                  type="button"
                  onClick={(e) => handleSnooze(finding, 24, e)}
                  class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-sm p-1.5 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 sm:min-w-0"
                  aria-label={`Snooze ${title.label} for 24 hours`}
                  title="Snooze 24h"
                  disabled={actionLoading() === finding.id}
                >
                  <svg
                    class="w-4 h-4"
                    fill="none"
                    stroke="currentColor"
                    viewBox="0 0 24 24"
                    aria-hidden="true"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z"
                    />
                  </svg>
                </button>
              </Show>
              <Show when={manualControls.dismiss}>
                <button
                  type="button"
                  onClick={(e) => handleStartDismiss(finding, 'will_fix_later', e)}
                  class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-sm p-1.5 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 sm:min-w-0"
                  aria-label={`Dismiss ${title.label}`}
                  title="Dismiss"
                  disabled={actionLoading() === finding.id}
                >
                  <svg
                    class="w-4 h-4"
                    fill="none"
                    stroke="currentColor"
                    viewBox="0 0 24 24"
                    aria-hidden="true"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M6 18L18 6M6 6l12 12"
                    />
                  </svg>
                </button>
              </Show>
            </Show>
            <Show
              when={
                isPatrolFindingsSource() &&
                props.showControls !== false &&
                finding.status === 'active' &&
                manualControls.dismiss &&
                canTriageFindings()
              }
            >
              <button
                type="button"
                aria-label={`Finding options for ${title.label}`}
                aria-expanded={manageOpenId() === finding.id}
                aria-controls={`finding-${finding.id}-manage`}
                onClick={toggleFindingOptions}
                class="inline-flex min-h-11 items-center rounded-sm border border-border bg-surface px-2 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                title="Resolve, dismiss, remember as expected, or create a rule"
              >
                Finding options
              </button>
            </Show>
            <button
              type="button"
              aria-label={
                isPatrolFindingsSource()
                  ? `${expandedId() === finding.id ? 'Close review' : 'Review issue'} for ${title.label}`
                  : `${expandedId() === finding.id ? 'Hide' : 'View'} details for ${title.label}`
              }
              aria-expanded={expandedId() === finding.id}
              aria-controls={`finding-${finding.id}-details`}
              onClick={toggleExpanded}
              class="inline-flex min-h-11 items-center gap-1 rounded-sm border border-border bg-surface px-2 py-1 text-xs font-medium text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
              title={
                isPatrolFindingsSource()
                  ? expandedId() === finding.id
                    ? 'Close review'
                    : 'Review issue'
                  : expandedId() === finding.id
                    ? 'Hide details'
                    : 'View details'
              }
            >
              <span>
                {isPatrolFindingsSource()
                  ? expandedId() === finding.id
                    ? 'Close'
                    : 'Review'
                  : expandedId() === finding.id
                    ? 'Hide'
                    : 'Details'}
              </span>
              <ChevronDownIcon
                class={`h-3.5 w-3.5 transition-transform ${
                  isPatrolFindingsSource()
                    ? '-rotate-90'
                    : expandedId() === finding.id
                      ? 'rotate-180'
                      : ''
                }`}
              />
            </button>
          </div>
        </div>

        {/* Expanded content */}
        <Show when={!isPatrolFindingsSource() && expandedId() === finding.id}>
          {renderExpandedContent(finding, options)}
        </Show>
      </div>
    );
  };

  // Render expanded content for a finding
  const renderExpandedContent = (
    finding: UnifiedFinding,
    options: { relatedFindings?: readonly UnifiedFinding[] } = {},
  ) => {
    const rawPrimaryAction = getFindingPrimaryActionPresentation(finding);
    const primaryAction = () => (canOpenSettingsLinks() ? rawPrimaryAction : undefined);
    const manualControls = getFindingManualControlsPresentation(finding);
    // Read where it renders: the review passes a getter, so a change to a
    // related finding updates this list without redrawing the review.
    const relatedFindings = () => options.relatedFindings ?? [];
    const proHandoff = !rawPrimaryAction ? props.patrolProHandoff?.(finding) : undefined;
    const modeNudge = !rawPrimaryAction ? props.patrolModeNudge?.(finding) : undefined;
    const shouldShowExpandedManageMenu =
      !rawPrimaryAction ||
      manualControls.acknowledge ||
      manualControls.snooze ||
      manualControls.dismiss;

    const verdict = getPatrolInvestigationVerdict(finding.investigationRecord?.conclusion);
    const showActionWithProblem = verdict || hasActionToReview(finding);
    const firstLook = () => (
      <>
        <p class="text-sm text-muted">{finding.description}</p>
        <Show when={presentCapacityForecast(finding.capacityForecast)}>
          {(fc) => (
            <p
              class={`mt-2 text-sm ${capacityForecastToneClass(fc().tone)}`}
              title="Patrol computed this trend from recent utilization history."
            >
              <span class="font-medium">{fc().direction}</span>
              <span class="text-muted font-normal">
                {' '}
                · {fc().detail} · {fc().current}
              </span>
            </p>
          )}
        </Show>
        <Show when={finding.impact}>
          <p class="text-sm text-base-content mt-2">
            <span class="font-medium">Impact:</span> {finding.impact}
          </p>
        </Show>
        <Show when={finding.evidence}>
          <p class="text-sm text-base-content mt-2">
            <span class="font-medium">What Pulse checked:</span>{' '}
            {getFindingEvidencePresentation(finding)}
          </p>
        </Show>
        <Show when={finding.recommendation}>
          <p class="text-sm text-base-content mt-2">
            <span class="font-medium">Recommended next step:</span> {finding.recommendation}
          </p>
        </Show>
        <Show when={finding.aiConfidence && finding.aiConfidence > 0}>
          <p class="text-xs text-muted mt-1">
            <span class="font-medium">Pulse confidence:</span>{' '}
            {finding.aiConfidence! >= 0.8
              ? 'High'
              : finding.aiConfidence! >= 0.5
                ? 'Moderate'
                : 'Low'}
            {' ('}
            {Math.round(finding.aiConfidence! * 100)}%)
          </p>
        </Show>
      </>
    );
    // A pending read belongs to this review. Once open, the shared dialog
    // belongs to the panel so it survives approval and finding refreshes.
    let current = true;
    onCleanup(() => {
      current = false;
    });
    const openActionReview = async (actionId: string) => {
      const detail = await ResourceActionsAPI.getAction(actionId);
      if (current) setActionReviewDetail(detail);
    };
    const approvalSection = () => (
      <Show
        when={
          finding.investigationRecord?.action ||
          finding.investigationOutcome === 'fix_queued' ||
          finding.investigationOutcome === 'fix_executed' ||
          finding.investigationOutcome === 'fix_failed' ||
          finding.investigationOutcome === 'fix_rejected' ||
          finding.investigationOutcome === 'fix_verified' ||
          finding.investigationOutcome === 'fix_verification_failed' ||
          finding.investigationOutcome === 'fix_verification_unknown'
        }
      >
        <ApprovalSection
          findingId={finding.id}
          hasAction={Boolean(finding.investigationRecord?.action)}
          investigationOutcome={finding.investigationOutcome}
          resourceId={finding.resourceId}
          resourceName={finding.resourceName}
          onReviewAction={openActionReview}
        />
      </Show>
    );

    return (
      <div
        id={isPatrolFindingsSource() ? undefined : `finding-${finding.id}-details`}
        class={props.reviewOnly ? undefined : 'mt-3 pt-3 border-t border-border-subtle'}
      >
        <Show when={hasTriggeringAlert(finding)}>
          <div class="text-xs text-amber-700 dark:text-amber-300 mb-2">
            Triggered by alert{finding.alertType ? ` (${finding.alertType})` : ''} • Identifier{' '}
            {getFindingAlertIdentifier(finding)}
          </div>
        </Show>
        <Show when={verdict} fallback={firstLook()}>
          {(found) => (
            <div data-testid="patrol-finding-verdict">
              <Show when={!props.reviewOnly}>
                <p class="mb-1 text-[11px] font-semibold uppercase tracking-wider text-muted">
                  What Patrol found
                </p>
              </Show>
              <p class="text-sm leading-6 text-base-content">{found().text}</p>
            </div>
          )}
        </Show>
        <Show when={showActionWithProblem}>{approvalSection()}</Show>
        {/* The first look predates the evidence and can disagree with the conclusion. */}
        <Show when={verdict}>
          <details
            class="mt-3 rounded-sm border border-border-subtle"
            data-testid="patrol-finding-first-look"
          >
            <summary class="flex min-h-11 cursor-pointer items-center rounded-sm px-2 py-1.5 text-xs font-medium text-muted focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-0">
              First look, before the investigation
            </summary>
            <div class="border-t border-border-subtle px-2 py-2">{firstLook()}</div>
          </details>
        </Show>
        <Show when={finding.previousResolvedFixSummary}>
          <p class="text-sm text-base-content mt-2 px-2 py-1 rounded-sm border border-emerald-200 bg-emerald-50/40 dark:border-emerald-800 dark:bg-emerald-950/30">
            <span class="font-medium text-emerald-800 dark:text-emerald-300">
              Last time this resolved:
            </span>{' '}
            {finding.previousResolvedFixSummary}
          </p>
        </Show>
        <Show when={(finding.regressionCount || 0) > 0}>
          <p class="text-xs text-amber-700 dark:text-amber-300 mt-2">
            Regressions: {finding.regressionCount}
            <Show when={finding.lastRegressionAt}>
              {' '}
              (last {formatRelativeTime(finding.lastRegressionAt, { now: now() })})
            </Show>
          </p>
        </Show>

        <Show when={relatedFindings().length > 0}>
          <div class="mt-3 rounded-sm border border-border bg-surface-alt p-2">
            <div class="text-xs font-medium text-base-content">Related issues</div>
            <div class="mt-2 space-y-1">
              <For each={relatedFindings()}>
                {(relatedFinding) => {
                  const relatedSeverity = getFindingSeverityPresentation(relatedFinding);
                  const relatedTitle = getFindingTitlePresentation(relatedFinding);
                  const relatedRecency = getFindingRecencyPresentation(relatedFinding);
                  return (
                    <div class="flex flex-wrap items-center gap-2 text-xs text-muted">
                      <MetadataBadge
                        {...FINDING_ROW_BADGE_PROPS}
                        tone={relatedSeverity.badgeTone}
                        uppercase={relatedSeverity.uppercase}
                      >
                        {relatedSeverity.label}
                      </MetadataBadge>
                      <span class="font-medium text-base-content">{relatedTitle.label}</span>
                      <span>
                        {relatedRecency.label} {formatTime(relatedRecency.timestamp)}
                      </span>
                    </div>
                  );
                }}
              </For>
            </div>
          </div>
        </Show>

        <Show when={shouldShowFindingLifecycle(finding)}>
          <div class="mt-3 p-2 rounded-sm border border-border bg-surface-alt">
            <div class="text-xs font-medium text-base-content mb-2">Lifecycle</div>
            <div class="space-y-1">
              <For each={[...(finding.lifecycle || [])].slice(-6).reverse()}>
                {(event) => {
                  const typeLabel = formatFindingLifecycleType(event.type);
                  // Some historical events have a message that just restates
                  // the type label ("Detected" / "Detected by Pulse Patrol").
                  // Drop the message in that case so the row reads cleanly.
                  const showMessage = () => {
                    const msg = event.message?.trim();
                    if (!msg) return false;
                    return !msg.toLowerCase().startsWith(typeLabel.toLowerCase());
                  };
                  // A from->to span where from === to is a no-op transition
                  // (a heartbeat that pre-dates the lifecycle dedupe fix).
                  // Hide it; only render real transitions.
                  const showTransition = () =>
                    Boolean(event.from) && Boolean(event.to) && event.from !== event.to;
                  return (
                    <div class="text-xs text-muted flex items-start justify-between gap-2">
                      <span class="truncate">
                        <span class="font-medium text-base-content">{typeLabel}</span>
                        <Show when={showMessage()}>
                          {' '}
                          <span>{event.message}</span>
                        </Show>
                        <Show when={showTransition()}>
                          {' '}
                          <span class="text-muted">
                            ({event.from} {'->'} {event.to})
                          </span>
                        </Show>
                      </span>
                      <span class="shrink-0">{formatRelativeTime(event.at, { now: now() })}</span>
                    </div>
                  );
                }}
              </For>
            </div>
          </div>
        </Show>

        {/* User note display / editor */}
        <Show when={canWriteFindingNotes() && editingNoteId() === finding.id}>
          <div
            class="mt-3 p-2 rounded-sm border border-blue-200 dark:border-blue-800 bg-blue-50 dark:bg-blue-900/25"
            onClick={(e) => e.stopPropagation()}
          >
            <textarea
              class="w-full text-sm rounded-sm border border-border bg-surface text-base-content px-2 py-1.5 resize-none focus:outline-hidden focus:ring-1 focus:ring-blue-500"
              rows={3}
              data-finding-form="note"
              aria-label="Context note for Patrol"
              value={noteText()}
              onInput={(e) => setNoteText(e.currentTarget.value)}
              placeholder="Add context for Patrol (e.g., 'PBS server was decommissioned last week')"
            />
            <div class="flex gap-2 mt-2">
              <button
                type="button"
                onClick={(e) => handleSaveNote(finding, e)}
                class="inline-flex min-h-11 items-center rounded-sm bg-blue-600 px-3 py-1 text-xs font-medium text-white hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                disabled={actionLoading() === finding.id}
              >
                Save
              </button>
              <button
                type="button"
                onClick={(e) => handleCancelNote(finding.id, e)}
                class="inline-flex min-h-11 items-center rounded-sm border border-border px-3 py-1 text-xs font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
              >
                Cancel
              </button>
            </div>
          </div>
        </Show>
        <Show
          when={(!canWriteFindingNotes() || editingNoteId() !== finding.id) && finding.userNote}
        >
          <div class="mt-3 p-2 rounded-sm border border-border bg-surface-alt flex items-start gap-2">
            <svg
              class="w-4 h-4 text-muted mt-0.5 shrink-0"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
              aria-hidden="true"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M7 8h10M7 12h4m1 8l-4-4H5a2 2 0 01-2-2V6a2 2 0 012-2h14a2 2 0 012 2v8a2 2 0 01-2 2h-3l-4 4z"
              />
            </svg>
            <p class="text-sm text-muted flex-1">{finding.userNote}</p>
            <Show when={canWriteFindingNotes()}>
              <button
                type="button"
                onClick={(e) => handleStartEditNote(finding, e)}
                class="inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-sm p-1.5 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:min-w-0"
                aria-label={`Edit note for ${getFindingTitlePresentation(finding).label}`}
                title="Edit note"
              >
                <svg
                  class="w-3.5 h-3.5"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                  aria-hidden="true"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"
                  />
                </svg>
              </button>
            </Show>
          </div>
        </Show>

        <div
          class="mt-3 flex flex-wrap items-start gap-2 text-xs"
          onClick={(e) => e.stopPropagation()}
        >
          <Show when={primaryAction()}>
            {(action) => (
              <a
                href={action().href}
                onClick={(e) => e.stopPropagation()}
                class="inline-flex min-h-11 items-center gap-1 rounded-sm bg-blue-600 px-3 py-1.5 font-semibold text-white transition-colors hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
              >
                {action().label}
              </a>
            )}
          </Show>
          <Show
            when={
              !rawPrimaryAction &&
              canInvestigateFindings() &&
              isPatrolFindingsSource() &&
              finding.status === 'active' &&
              !finding.investigationStatus &&
              !finding.investigationOutcome &&
              !finding.lastInvestigatedAt &&
              !!props.autonomyLevel &&
              props.autonomyLevel !== 'monitor'
            }
          >
            <button
              type="button"
              onClick={(e) => handleInvestigate(finding, e)}
              disabled={actionLoading() === finding.id}
              class="inline-flex min-h-11 items-center gap-1 rounded-sm bg-blue-600 px-3 py-1.5 font-semibold text-white transition-colors hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 disabled:opacity-50 sm:min-h-0 dark:focus-visible:ring-offset-surface"
              title="Have Patrol investigate this finding"
            >
              {actionLoading() === finding.id ? 'Investigating…' : 'Investigate'}
            </button>
          </Show>
          <Show when={proHandoff}>
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-muted">{proHandoff!.detail}</span>
              <Show when={proHandoff!.destination} keyed>
                {(destination) => (
                  <UpgradeButtonLink destination={destination} size="sm" mobileFullWidth={false}>
                    {proHandoff!.actionLabel}
                  </UpgradeButtonLink>
                )}
              </Show>
            </div>
          </Show>
          <Show when={modeNudge}>
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-muted">{modeNudge!.detail}</span>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  props.onPatrolModeNudgeAction?.();
                }}
                disabled={props.patrolModeNudgeBusy}
                class="inline-flex min-h-11 items-center gap-1 rounded-sm bg-blue-600 px-3 py-1.5 font-semibold text-white transition-colors hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 disabled:opacity-50 sm:min-h-0 dark:focus-visible:ring-offset-surface"
                title="Switch Patrol to Ask first so it can investigate and prepare fixes for your approval"
              >
                {props.patrolModeNudgeBusy ? 'Switching…' : modeNudge!.actionLabel}
              </button>
            </div>
          </Show>

          <Show when={shouldShowExpandedManageMenu}>
            <Show
              when={canTriageFindings()}
              fallback={
                <button
                  type="button"
                  onClick={(e) => handleCopyFindingSummary(finding, e)}
                  class="inline-flex min-h-11 items-center rounded-sm border border-border bg-surface px-3 py-1.5 font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                >
                  Copy summary
                </button>
              }
            >
              <details
                id={`finding-${finding.id}-manage`}
                open={manageOpenId() === finding.id}
                onClick={(e) => e.stopPropagation()}
                onToggle={(event) => setManageOpenId(event.currentTarget.open ? finding.id : null)}
              >
                <summary class="inline-flex min-h-11 list-none cursor-pointer items-center rounded-sm border border-border bg-surface px-3 py-1.5 font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0">
                  Resolve or dismiss
                </summary>
                <div class="mt-1 flex min-w-48 flex-col gap-1 rounded-sm border border-border bg-surface p-1 shadow-xs">
                  <Show
                    when={
                      canWriteFindingNotes() && editingNoteId() !== finding.id && !finding.userNote
                    }
                  >
                    <button
                      type="button"
                      onClick={(e) => handleStartEditNote(finding, e)}
                      class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                    >
                      Add Note
                    </button>
                  </Show>
                  <button
                    type="button"
                    onClick={(e) => handleCopyFindingSummary(finding, e)}
                    class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                  >
                    Copy summary
                  </button>
                  <Show when={finding.status === 'active'}>
                    <Show when={manualControls.acknowledge && !finding.acknowledgedAt}>
                      <button
                        type="button"
                        onClick={(e) => handleAcknowledge(finding, e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Acknowledge
                      </button>
                    </Show>
                    <Show when={manualControls.acknowledge}>
                      <button
                        type="button"
                        onClick={(e) => handleResolve(finding, e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left text-emerald-700 hover:bg-emerald-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 dark:text-emerald-300 dark:hover:bg-emerald-900/25"
                        disabled={actionLoading() === finding.id}
                      >
                        Mark resolved
                      </button>
                    </Show>
                    <Show when={manualControls.snooze}>
                      <button
                        type="button"
                        onClick={(e) => handleSnooze(finding, 1, e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Snooze 1h
                      </button>
                      <button
                        type="button"
                        onClick={(e) => handleSnooze(finding, 24, e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Snooze 24h
                      </button>
                      <button
                        type="button"
                        onClick={(e) => handleSnooze(finding, 168, e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Snooze 7d
                      </button>
                    </Show>
                    <Show when={manualControls.dismiss}>
                      <button
                        type="button"
                        onClick={(e) => handleStartDismiss(finding, 'not_an_issue', e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left text-red-700 hover:bg-red-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 dark:text-red-300 dark:hover:bg-red-900/25"
                        disabled={actionLoading() === finding.id}
                      >
                        Dismiss: Not an issue
                      </button>
                      <button
                        type="button"
                        onClick={(e) => handleStartDismiss(finding, 'expected_behavior', e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Remember as expected
                      </button>
                      <button
                        type="button"
                        onClick={(e) => handleStartDismiss(finding, 'will_fix_later', e)}
                        class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                        disabled={actionLoading() === finding.id}
                      >
                        Dismiss: Later
                      </button>
                      <Show when={canCreateSuppressionRules()}>
                        <button
                          type="button"
                          onClick={(e) => handleStartCreateRule(finding, e)}
                          class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                          disabled={
                            actionLoading() === finding.id ||
                            !getFindingSuppressionRuleScope(finding).canCreate
                          }
                          title={
                            getFindingSuppressionRuleScope(finding).canCreate
                              ? 'Promote this dismissal into a permanent rule for this resource and category'
                              : 'This finding is missing the resource or category needed for a scoped rule'
                          }
                        >
                          Create rule from this
                        </button>
                      </Show>
                    </Show>
                  </Show>
                  <Show when={finding.status === 'dismissed'}>
                    <button
                      type="button"
                      onClick={(e) => handleReopen(finding, e)}
                      class="flex min-h-11 items-center rounded-sm px-2 py-1 text-left text-blue-700 hover:bg-blue-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0 dark:text-blue-300 dark:hover:bg-blue-900/25"
                      disabled={actionLoading() === finding.id}
                    >
                      Reopen finding
                    </button>
                  </Show>
                </div>
              </details>
            </Show>
          </Show>
        </div>
        {/* Inline create-rule confirmation. Confirms scope (resource +
            category) and requires a reason so the persisted rule has
            audit context. Mirrors the dismiss-confirmation panel
            visually but uses neutral surface styling — this isn't a
            dismissal, it's a permanent commitment. */}
        <Show when={canCreateSuppressionRules() && creatingRuleForId() === finding.id}>
          <div
            role="group"
            tabindex="-1"
            data-finding-form="rule"
            aria-labelledby={`finding-${finding.id}-rule-title`}
            class="mt-2 p-2 rounded-sm border border-border bg-surface-alt focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
          >
            <div class="flex items-center gap-2 mb-1.5">
              <span
                id={`finding-${finding.id}-rule-title`}
                class="text-xs font-medium text-base-content"
              >
                Create suppression rule for{' '}
                <span class="font-semibold">
                  {getFindingSuppressionRuleScope(finding).resourceName}
                </span>{' '}
                ({getFindingSuppressionRuleScope(finding).category})
              </span>
            </div>
            <p class="text-[11px] text-muted mb-1.5">
              Future findings matching this resource and category will be auto-dismissed by Patrol
              without surfacing as new findings. Remove this permanent rule under Activity → What
              Patrol ignores for good. Reopen finding only undoes an individual dismissal.
            </p>
            <ButtonLink
              href={PATROL_SUPPRESSION_RULES_PATH}
              variant="ghost"
              size="sm"
              class="min-h-11"
            >
              Manage suppression rules
            </ButtonLink>
            <textarea
              class="w-full text-xs px-2 py-1.5 rounded-sm border border-border bg-surface text-base-content resize-none focus:outline-hidden focus:ring-1 focus:ring-blue-400"
              rows={2}
              aria-label="Reason for suppression rule"
              value={createRuleDescription()}
              onInput={(e) => setCreateRuleDescription(e.currentTarget.value)}
              placeholder="Why this rule? (required — e.g. 'delly backups are intentionally off-site, ignore failures')"
              onClick={(e) => e.stopPropagation()}
            />
            <div class="flex gap-2 mt-1.5">
              <button
                type="button"
                onClick={(e) => handleConfirmCreateRule(finding, e)}
                class="inline-flex min-h-11 items-center rounded-sm bg-blue-600 px-3 py-1 text-xs font-medium text-white hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 sm:min-h-0"
                disabled={actionLoading() === finding.id || !createRuleDescription().trim()}
              >
                Create rule
              </button>
              <button
                type="button"
                onClick={(e) => handleCancelCreateRule(finding.id, e)}
                class="inline-flex min-h-11 items-center rounded-sm border border-border px-3 py-1 text-xs font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
              >
                Cancel
              </button>
            </div>
          </div>
        </Show>
        {/* Inline dismiss confirmation. The header verb tracks the
            intent: "Remembering as" for expected_behavior (future-looking,
            "Pulse should know this is expected"), "Dismiss as" for the
            other reasons (past-looking, "make this go away"). */}
        <Show when={canTriageFindings() && dismissingId() === finding.id}>
          <div
            role="group"
            tabindex="-1"
            data-finding-form="dismiss"
            aria-labelledby={`finding-${finding.id}-dismiss-title`}
            class="mt-2 p-2 rounded-sm border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/25 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
          >
            <div class="flex items-center gap-2 mb-1.5">
              <span
                id={`finding-${finding.id}-dismiss-title`}
                class="text-xs font-medium text-red-700 dark:text-red-300"
              >
                {dismissReason() === 'expected_behavior'
                  ? 'Remembering as expected'
                  : `Dismiss as: ${formatIdentifierLabel(dismissReason())}`}
              </span>
            </div>
            <Show when={dismissReason() === 'will_fix_later'}>
              <p class="text-[11px] text-amber-700 dark:text-amber-300 mb-1.5">
                Pulse will stay quiet on this for 7 days, then surface it again on{' '}
                <span class="font-semibold">{formatWillFixLaterRemindDate()}</span> if it is still
                happening.
              </p>
            </Show>
            <Show when={dismissReason() === 'expected_behavior'}>
              <p class="text-[11px] text-muted mb-1.5">
                Pulse will keep this finding visible as acknowledged and remember that this state is
                expected on this resource. It won't re-notify you for it, but severity escalation
                will still wake it.
              </p>
            </Show>
            <Show when={dismissReason() === 'not_an_issue'}>
              <p class="text-[11px] text-muted mb-1.5">
                Pulse will permanently suppress this and similar findings on this resource. Use
                "Expected" or "Later" if the detection itself is correct.
              </p>
            </Show>
            {/* Recurrence hint: if a finding has regressed multiple times, the
                operator may be silently dismissing something that keeps coming
                back. Surface that fact for not_an_issue and expected_behavior
                (the two "stay quiet forever" paths) so they can reconsider
                'will_fix_later' as a reminder-bearing alternative. */}
            <Show
              when={
                (finding.regressionCount || 0) > 1 &&
                (dismissReason() === 'not_an_issue' || dismissReason() === 'expected_behavior')
              }
            >
              <p class="text-[11px] text-amber-700 dark:text-amber-300 mb-1.5 italic">
                Heads up: this finding has regressed {finding.regressionCount} times before. If you
                intend to fix it eventually, "Later" sets a 7-day reminder instead of going silent
                permanently.
              </p>
            </Show>
            <Show when={canWriteFindingNotes()}>
              <textarea
                class="w-full text-xs px-2 py-1.5 rounded-sm border border-border bg-surface text-base-content resize-none focus:outline-hidden focus:ring-1 focus:ring-red-400"
                rows={2}
                aria-label="Optional dismissal note"
                placeholder="Optional note (for learning context)..."
                value={dismissNote()}
                onInput={(e) => setDismissNote(e.currentTarget.value)}
                onClick={(e) => e.stopPropagation()}
              />
            </Show>
            <div class="flex items-center gap-2 mt-1.5">
              <button
                type="button"
                onClick={(e) => handleConfirmDismiss(finding.id, e)}
                disabled={actionLoading() === finding.id}
                class="inline-flex min-h-11 items-center rounded-sm bg-red-600 px-2.5 py-1 text-xs font-medium text-white transition-colors hover:bg-red-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:bg-red-400 sm:min-h-0"
              >
                Confirm Dismiss
              </button>
              <button
                type="button"
                onClick={(e) => handleCancelDismiss(finding.id, e)}
                class="inline-flex min-h-11 items-center rounded-sm border border-border px-2.5 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
              >
                Cancel
              </button>
            </div>
          </div>
        </Show>
        <Show when={finding.correlatedFindingIds && finding.correlatedFindingIds.length > 0}>
          <div class="mt-2 text-xs text-muted">
            Related findings: {finding.correlatedFindingIds?.length}
          </div>
        </Show>

        {/* Inline Investigation Section (replaces drawer) */}
        <Show when={hasFindingInvestigationDetails(finding)}>
          <InvestigationSection
            findingId={finding.id}
            investigationStatus={finding.investigationStatus}
            investigationOutcome={finding.investigationOutcome}
            investigationAttempts={finding.investigationAttempts}
            investigationRecord={finding.investigationRecord}
          />
        </Show>

        <Show when={!showActionWithProblem}>{approvalSection()}</Show>
      </div>
    );
  };

  return (
    <div ref={panelRoot} class="space-y-4">
      {/* The shared review for a finding's proposed action. It lives here,
          not in the finding's own review, which redraws when the finding
          changes: approving changes it, and the dialog must outlast that. */}
      <ActionReviewDialog
        detail={actionReviewDetail()}
        onClose={() => setActionReviewDetail(null)}
        onChanged={actionReviewChanged}
      />
      <Show when={props.reviewOnly && filteredFindings()[0]}>
        {(finding) => renderExpandedContent(finding())}
      </Show>
      <Show when={!props.reviewOnly}>
        {/* Controls */}
        <Show when={showFilterControls()}>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <FilterSegmentedControl
              aria-label="Filter findings"
              value={filter()}
              onChange={(value) => setFilter(value as FindingsPanelFilter)}
              options={filterSegments()}
            />
            <Show when={patrolFindingDisplayGroups().length > 1}>
              <FormSelect
                label="Sort findings"
                labelClass="sr-only"
                fieldBaseClass="contents"
                value={sortBy()}
                onChange={(e) => setSortBy(e.currentTarget.value as 'severity' | 'time')}
                selectBaseClass="min-h-11 rounded-sm border border-border bg-surface px-2 py-1 text-xs sm:min-h-0"
              >
                <option value="severity">By Severity</option>
                <option value="time">By Time</option>
              </FormSelect>
            </Show>
          </div>
        </Show>

        {/* Loading/Error states */}
        <Show when={needsFindingsRead() && sourceFindingsLoading()}>
          <div role="status" class="p-4 text-sm text-muted flex items-center gap-2">
            <LoadingSpinner size="md" />
            Loading findings...
          </div>
        </Show>

        <Show when={sourceFindingsError() && !sourceFindingsLoading()}>
          <InlineNotice tone="danger" role="alert" data-testid="findings-load-error">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <span class="min-w-0 flex-1">{sourceFindingsError()}</span>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                class="min-h-11 shrink-0 sm:min-h-0"
                onClick={() => {
                  if (isPatrolFindingsSource()) {
                    const f = filter();
                    void aiIntelligenceStore.loadPatrolFindings(
                      f === 'resolved' || f === 'all' ? { includeResolved: true } : undefined,
                    );
                  } else {
                    void aiIntelligenceStore.loadFindings();
                  }
                }}
              >
                Retry
              </Button>
            </div>
          </InlineNotice>
        </Show>

        <Show when={!needsFindingsRead() || (!sourceFindingsLoading() && !sourceFindingsError())}>
          <div
            class={
              selectedPatrolFinding()
                ? 'grid items-start gap-4 xl:grid-cols-[minmax(0,0.9fr)_minmax(24rem,1.1fr)]'
                : ''
            }
          >
            <Card padding="none" class="overflow-hidden">
              {/* Content */}
              <div class="divide-y divide-border-subtle">
                <Show when={!hasVisibleFindings()}>
                  <div class="p-6 text-sm text-muted text-center">
                    <Show when={shouldShowRichEmptyState()}>
                      <div class="flex flex-col items-center gap-3">
                        <Show
                          when={emptyStateCopy().tone === 'success'}
                          fallback={
                            <Show
                              when={emptyStateCopy().tone === 'error'}
                              fallback={
                                <Show
                                  when={emptyStateCopy().tone === 'warning'}
                                  fallback={
                                    <InfoIcon class={`w-10 h-10 ${emptyStateTone().iconClass}`} />
                                  }
                                >
                                  <AlertTriangleIcon
                                    class={`w-10 h-10 ${emptyStateTone().iconClass}`}
                                  />
                                </Show>
                              }
                            >
                              <AlertTriangleIcon
                                class={`w-10 h-10 ${emptyStateTone().iconClass}`}
                              />
                            </Show>
                          }
                        >
                          <CheckCircleIcon class={`w-10 h-10 ${emptyStateTone().iconClass}`} />
                        </Show>
                        <div>
                          <p class="font-medium text-base-content">{emptyStateCopy().title}</p>
                          <Show when={emptyStateCopy().body}>
                            <p class="text-xs mt-1">{emptyStateCopy().body}</p>
                          </Show>
                        </div>
                      </div>
                    </Show>
                    <Show when={filter() === 'attention'}>{emptyStateCopy().title}</Show>
                    <Show when={filter() === 'approvals'}>{emptyStateCopy().title}</Show>
                    <Show when={filter() === 'overdue'}>
                      No overdue will-fix-later commitments.
                    </Show>
                    <Show
                      when={
                        filter() !== 'active' &&
                        filter() !== 'attention' &&
                        filter() !== 'approvals' &&
                        filter() !== 'overdue' &&
                        props.runSnapshot === undefined
                      }
                    >
                      {emptyStateCopy().title}
                    </Show>
                    <Show
                      when={
                        filter() !== 'active' &&
                        props.runSnapshot === undefined &&
                        props.showControls !== false
                      }
                    >
                      <div class="mt-3 flex justify-center">
                        <Button
                          type="button"
                          variant="secondary"
                          size="sm"
                          class="min-h-11 sm:min-h-0"
                          onClick={() => setFilter('active')}
                        >
                          Show active findings
                        </Button>
                      </div>
                    </Show>
                  </div>
                </Show>
                <For each={patrolFindingDisplayGroups()}>
                  {(group) => (
                    <Show
                      when={group.findings.length > 1}
                      fallback={renderFindingItem(group.primaryFinding, false)}
                    >
                      <section
                        class="divide-y divide-border-subtle"
                        aria-label={`${group.label}: ${getPatrolFindingIssueCountLabel(group.findings.length)}`}
                      >
                        <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
                          <span class="font-semibold text-base-content">{group.label}</span>
                          <span class="text-muted">
                            {getPatrolFindingIssueCountLabel(group.findings.length)}
                            <Show when={group.affectedResourceCount > 1}>
                              {` · ${group.affectedResourceCount} resources`}
                            </Show>
                          </span>
                        </div>
                        {renderFindingItem(group.primaryFinding, false, {
                          hideSubject: true,
                          relatedFindings: group.relatedFindings,
                        })}
                      </section>
                    </Show>
                  )}
                </For>
                <Show when={alertMirroredFindings().length > 0}>
                  <details class="">
                    <summary class="flex min-h-11 cursor-pointer flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500">
                      <span class="font-semibold text-base-content">
                        {alertMirroredFindings().length}{' '}
                        {alertMirroredFindings().length === 1
                          ? 'finding mirrors'
                          : 'findings mirror'}{' '}
                        an active alert
                      </span>
                      <span class="text-muted">
                        Already shown as alerts. Expand to manage the Patrol findings.
                      </span>
                    </summary>
                    <div class="divide-y divide-border-subtle border-t border-border-subtle">
                      <For each={alertMirroredFindings()}>
                        {(finding) => renderFindingItem(finding, false)}
                      </For>
                    </div>
                  </details>
                </Show>
              </div>
            </Card>

            <Show when={selectedPatrolFinding()}>
              {(finding) => {
                const group = () => selectedPatrolGroup();
                const title = () => getFindingTitlePresentation(finding());
                const subject = () => getFindingSubjectPresentation(finding());
                const recency = () => getFindingRecencyPresentation(finding());
                const severity = () => getFindingSeverityPresentation(finding());
                return (
                  <aside
                    ref={reviewPanel}
                    tabIndex={-1}
                    id={`finding-${finding().id}-details`}
                    aria-label={`Review ${title().label}`}
                    class="overflow-hidden rounded-md border border-border bg-surface shadow-xs xl:sticky xl:top-4"
                  >
                    <div class="flex items-start justify-between gap-3 border-b border-border-subtle px-4 py-3">
                      <div class="min-w-0">
                        <div class="flex flex-wrap items-center gap-2">
                          <MetadataBadge
                            {...FINDING_ROW_BADGE_PROPS}
                            tone={severity().badgeTone}
                            uppercase={severity().uppercase}
                          >
                            {severity().label}
                          </MetadataBadge>
                          <span class="text-xs font-medium text-muted">Review issue</span>
                        </div>
                        <h3 class="mt-2 text-sm font-semibold leading-5 text-base-content">
                          {title().label}
                        </h3>
                        <p class="mt-1 text-xs text-muted">
                          {subject().label} {' · '} {recency().label}{' '}
                          {formatTime(recency().timestamp)}
                        </p>
                      </div>
                      <button
                        type="button"
                        aria-label={`Close review panel for ${title().label}`}
                        onClick={closeReviewPanel}
                        class="inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-sm p-1.5 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:min-w-0"
                      >
                        <XIcon class="h-4 w-4" aria-hidden="true" />
                      </button>
                    </div>
                    <div
                      ref={reviewBody}
                      class="max-h-[calc(100vh-12rem)] overflow-y-auto px-4 pb-4"
                    >
                      {renderExpandedContent(finding(), {
                        // A getter, so the review is redrawn only when its own
                        // finding changes, not when a related one does.
                        get relatedFindings() {
                          return group()?.relatedFindings ?? [];
                        },
                      })}
                    </div>
                  </aside>
                );
              }}
            </Show>
          </div>
        </Show>
      </Show>
    </div>
  );
};

export default FindingsPanel;
