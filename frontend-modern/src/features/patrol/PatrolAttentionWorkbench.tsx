import { useLocation } from '@solidjs/router';
import {
  type Accessor,
  createEffect,
  createMemo,
  createSignal,
  For,
  onCleanup,
  onMount,
  Show,
  untrack,
} from 'solid-js';
import AlertTriangleIcon from 'lucide-solid/icons/triangle-alert';
import ArrowLeftIcon from 'lucide-solid/icons/arrow-left';
import CheckCircleIcon from 'lucide-solid/icons/circle-check';
import ChevronLeftIcon from 'lucide-solid/icons/chevron-left';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import ClipboardCheckIcon from 'lucide-solid/icons/clipboard-check';
import ClockIcon from 'lucide-solid/icons/clock';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';
import RefreshIcon from 'lucide-solid/icons/refresh-cw';
import RotateCwIcon from 'lucide-solid/icons/rotate-cw';
import RepeatIcon from 'lucide-solid/icons/repeat';
import ShieldOffIcon from 'lucide-solid/icons/shield-off';
import XIcon from 'lucide-solid/icons/x';
import type {
  AttentionActionOffer,
  AttentionItem,
  AttentionItemDetail,
} from '@/api/patrolAttention';
import {
  acknowledgePatrolAttention,
  getPatrolAttention,
  planPatrolAttentionAction,
  suppressPatrolAttention,
  unacknowledgePatrolAttention,
  unsuppressPatrolAttention,
} from '@/api/patrolAttention';
import { createSuppressionRuleFromFinding } from '@/api/patrol';
import { PATROL_SUPPRESSION_RULES_PATH } from './PatrolSuppressionRules';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button, ButtonLink, CopyValueButton } from '@/components/shared/Button';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { MetadataBadge, type MetadataBadgeTone } from '@/components/shared/MetadataBadge';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import {
  getPatrolAttentionEvidencePresentation,
  getPatrolAttentionProtectionPresentation,
  getPatrolInboxEmptyStatePresentation,
  getPatrolProtectionProviderLabels,
  type PatrolCheckReadinessState,
} from '@/features/patrol/patrolControlPresentation';
import { aiIntelligenceStore, type UnifiedFinding } from '@/stores/aiIntelligence';
import { patrolAttentionStore } from '@/stores/patrolAttention';
import {
  ALERT_THRESHOLDS_PATH,
  buildPatrolAttentionPath,
  parsePatrolAttentionItemId,
} from '@/routing/resourceLinks';
import {
  buildResourcePagePath,
  buildResourceThresholdsPath,
  type ResourcePageSubject,
} from '@/features/platformNavigation/resourcePagePath';
import { useResolvedResource } from '@/features/platformNavigation/useResolvedResource';
import type { EvidenceEnvelope } from '@/types/operationalTrust';
import type { ActionDetailResponse } from '@/types/actionAudit';
import { getAlertResourceIncidentAcknowledgedByLabel } from '@/utils/alertIncidentPresentation';
import { formatAbsoluteTime, formatRelativeTime, formatTimeUntil } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { copyToClipboard } from '@/utils/clipboard';
import type { PatrolAutonomyLevel } from '@/api/patrol';
import {
  getAttentionFlappingPresentation,
  getAttentionHandoverClose,
  getLinkedPatrolFindings,
  getPatrolAttentionFindingRead,
  getPatrolFindingsOnSubject,
  getPatrolRememberedDecisionPresentation,
  isDirectPatrolFindingItem,
  partitionPatrolAttention,
  PATROL_AUTONOMY_EXPERIENCE,
  PATROL_LASTING_DECISIONS,
  type PatrolAttentionDecision,
  type PatrolLastingDecision,
} from './patrolHomePresentation';

const PRIMARY_EVIDENCE_LIMIT = 3;
const PRIMARY_DECISION_LIMIT = 5;
const ATTENTION_PAGE_LIMIT = 50;
type PatrolAttentionView = 'inbox' | 'handled';

const normalizeComparableCopy = (value?: string | null) =>
  (value ?? '')
    .trim()
    .replace(/\s+/g, ' ')
    .replace(/[.!?]+$/g, '')
    .toLocaleLowerCase();

export function getPatrolDecisionDisplayTitle(item: AttentionItem): string {
  const title = item.title.trim();
  const resourceName = item.subjectResourceName.trim();
  if (!title || !resourceName) return title || resourceName || 'Current issue';

  const suffix = ` on ${resourceName}`;
  if (title.toLocaleLowerCase().endsWith(suffix.toLocaleLowerCase())) {
    const issue = title.slice(0, -suffix.length).trim();
    if (issue) return `${resourceName} · ${issue}`;
  }

  return title;
}

export function getDistinctPatrolImpact(item: AttentionItem): string {
  const impact = item.impact?.trim() ?? '';
  if (!impact) return '';
  return normalizeComparableCopy(impact) === normalizeComparableCopy(item.plainLanguageSummary)
    ? ''
    : impact;
}

const SEVERITY_PRIORITY: Record<AttentionItem['severity'], number> = {
  critical: 0,
  warning: 1,
  info: 2,
  unknown: 3,
};

export function sortPatrolAttentionDecisions(
  decisions: PatrolAttentionDecision[],
): PatrolAttentionDecision[] {
  return [...decisions].sort((left, right) => {
    const severityDelta =
      SEVERITY_PRIORITY[left.item.severity] - SEVERITY_PRIORITY[right.item.severity];
    if (severityDelta !== 0) return severityDelta;

    const leftActionable = left.item.availableActions.some(
      (action) => action.approval === 'required' || action.requiresApproval || action.actionId,
    );
    const rightActionable = right.item.availableActions.some(
      (action) => action.approval === 'required' || action.requiresApproval || action.actionId,
    );
    if (leftActionable !== rightActionable) return leftActionable ? -1 : 1;

    const recencyDelta =
      new Date(right.item.lastObservedAt).getTime() - new Date(left.item.lastObservedAt).getTime();
    if (recencyDelta !== 0) return recencyDelta;

    return left.item.id.localeCompare(right.item.id);
  });
}

// Ending a suppression, early or at its expiry, puts the alert in
// Acknowledged when it is acknowledged, which is not active attention, and
// otherwise in Open, back in the decision inbox.
function getAttentionSuppressionEndPresentation(reviewed: boolean) {
  return reviewed
    ? {
        durationLabel: 'End suppression after',
        actionLabel: 'End suppression',
        successLabel: 'Suppression ended. It stays reviewed',
        countdownLabel: (remaining: string) => `Suppression ends ${remaining}. It stays reviewed.`,
      }
    : {
        durationLabel: 'Return it to active attention after',
        actionLabel: 'Return to active attention',
        successLabel: 'Returned to decision inbox',
        countdownLabel: (remaining: string) => `Returns to active attention ${remaining}.`,
      };
}

// The suppression line counts down to the expiry in the same words as the
// early-end button, and says so once the expiry has passed.
export function getAttentionSuppressionExpiryLabel(
  expiresAt: string,
  reviewed: boolean,
  now: number,
): string {
  const expiry = Date.parse(expiresAt);
  if (!Number.isFinite(expiry)) return '';
  if (expiry <= now) return 'Suppression has ended.';
  return getAttentionSuppressionEndPresentation(reviewed).countdownLabel(
    formatTimeUntil(expiry, { compact: true, now }),
  );
}

export function PatrolAttentionWorkbench(
  props: {
    autonomyLevel?: PatrolAutonomyLevel;
    autonomyLocked?: boolean;
    pendingActionCount?: number;
    patrolCheckState?: PatrolCheckReadinessState;
    onOpenFindings?: (item: AttentionItem) => void;
    /**
     * Current Patrol findings, so the selected detail can show the finding
     * that mirrors this alert and offer Patrol's lasting decisions on it.
     */
    findings?: () => UnifiedFinding[];
  } = {},
) {
  const location = useLocation();
  const [selectedItemId, setSelectedItemId] = createSignal('');
  const [actionDetail, setActionDetail] = createSignal<ActionDetailResponse | null>(null);
  const [actionBusy, setActionBusy] = createSignal(false);
  const [actionError, setActionError] = createSignal('');
  const [lifecycleBusy, setLifecycleBusy] = createSignal(false);
  const [lifecycleError, setLifecycleError] = createSignal('');
  const [reviewNotice, setReviewNotice] = createSignal('');
  const [attentionView, setAttentionView] = createSignal<PatrolAttentionView>('inbox');
  const [reviewOrder, setReviewOrder] = createSignal<string[]>([]);
  const [showAllDecisions, setShowAllDecisions] = createSignal(false);
  const [extraItems, setExtraItems] = createSignal<AttentionItem[]>([]);
  const [loadedPage, setLoadedPage] = createSignal(1);
  const [loadingMore, setLoadingMore] = createSignal(false);
  const [loadMoreError, setLoadMoreError] = createSignal('');
  const [knownServerTotal, setKnownServerTotal] = createSignal<number | null>(null);
  let loadMoreGeneration = 0;
  const itemButtons = new Map<string, HTMLButtonElement>();
  let detailPanel: HTMLDivElement | undefined;
  let actionTrigger: HTMLButtonElement | undefined;

  const selectedDetail = () => patrolAttentionStore.selectedDetail();
  const summary = () => patrolAttentionStore.summary();
  const effectiveAutonomyLevel = createMemo<PatrolAutonomyLevel>(() =>
    props.autonomyLocked ? 'monitor' : (props.autonomyLevel ?? 'monitor'),
  );
  const autonomyExperience = createMemo(() => PATROL_AUTONOMY_EXPERIENCE[effectiveAutonomyLevel()]);
  const handledCount = createMemo(
    () => (summary()?.acknowledgedCount ?? 0) + (summary()?.suppressedCount ?? 0),
  );

  // Reset additional loaded pages whenever the base store list reloads or view switches.
  createEffect(() => {
    patrolAttentionStore.items();
    attentionView();
    loadMoreGeneration++;
    setExtraItems([]);
    setLoadedPage(1);
    setLoadingMore(false);
    setLoadMoreError('');
    setKnownServerTotal(null);
  });

  const combinedItems = createMemo<AttentionItem[]>(() => {
    const base = patrolAttentionStore.items();
    const baseList = Array.isArray(base) ? base : [];
    const appended = extraItems();
    if (appended.length === 0) return baseList;
    const seen = new Set(baseList.map((entry) => entry.id));
    const merged = [...baseList];
    for (const entry of appended) {
      if (!seen.has(entry.id)) {
        seen.add(entry.id);
        merged.push(entry);
      }
    }
    return merged;
  });

  const attention = createMemo(() => {
    const items = combinedItems();
    const visibleItems =
      attentionView() === 'handled'
        ? items.filter((item) => item.state === 'acknowledged' || item.state === 'suppressed')
        : items;
    return partitionPatrolAttention(
      visibleItems,
      attentionView() === 'handled' ? 'monitor' : (props.autonomyLevel ?? 'monitor'),
      attentionView() === 'handled' ? true : (props.autonomyLocked ?? false),
    );
  });
  const sortedDecisions = createMemo(() => sortPatrolAttentionDecisions(attention().needsUser));
  const orderedDecisions = createMemo(() => {
    const current = sortedDecisions();
    const order = reviewOrder();
    if (order.length === 0) return current;

    const byId = new Map(current.map((decision) => [decision.item.id, decision]));
    const knownIds = new Set(order);
    return [
      ...order.flatMap((itemId) => {
        const decision = byId.get(itemId);
        return decision ? [decision] : [];
      }),
      ...current.filter((decision) => !knownIds.has(decision.item.id)),
    ];
  });
  const visibleDecisions = createMemo(() =>
    showAllDecisions() ? orderedDecisions() : orderedDecisions().slice(0, PRIMARY_DECISION_LIMIT),
  );
  const highestPriorityDecision = createMemo(() => orderedDecisions()[0]);
  const selectedDecisionIndex = createMemo(() =>
    orderedDecisions().findIndex((decision) => decision.item.id === selectedItemId()),
  );
  const previousDecision = createMemo(() => {
    const index = selectedDecisionIndex();
    return index > 0 ? orderedDecisions()[index - 1] : undefined;
  });
  const nextDecision = createMemo(() => {
    const index = selectedDecisionIndex();
    return index >= 0 ? orderedDecisions()[index + 1] : undefined;
  });
  const isPassiveWatchOnly = createMemo(
    () => attentionView() === 'inbox' && effectiveAutonomyLevel() === 'monitor',
  );
  const serverInboxTotal = createMemo(() => {
    const loaded = combinedItems().length;
    const summaryActive = summary()?.activeCount ?? 0;
    const metaTotal = knownServerTotal() ?? 0;
    return Math.max(loaded, summaryActive, metaTotal);
  });
  const serverAllTotal = createMemo(() => {
    const loaded = combinedItems().length;
    const metaTotal = knownServerTotal();
    if (metaTotal !== null) return Math.max(loaded, metaTotal);
    return Math.max(loaded, (summary()?.activeCount ?? 0) + handledCount());
  });
  const hasMorePages = createMemo(() => {
    if (combinedItems().length === 0) return false;
    if (attentionView() === 'handled') {
      return (
        attention().needsUser.length < handledCount() && combinedItems().length < serverAllTotal()
      );
    }
    return combinedItems().length < serverInboxTotal();
  });
  const remainingServerCount = createMemo(() => {
    if (attentionView() === 'handled') {
      return Math.max(0, handledCount() - attention().needsUser.length);
    }
    return Math.max(0, serverInboxTotal() - combinedItems().length);
  });
  const headlineCount = createMemo(() => {
    const loaded = attention().needsUser.length;
    if (attentionView() === 'handled') {
      return Math.max(loaded, handledCount());
    }
    // Under Watch only and Ask first, every active item belongs in the user's queue,
    // so the headline reflects the true server total rather than stopping at the 50-item page cap.
    if (effectiveAutonomyLevel() === 'monitor' || effectiveAutonomyLevel() === 'approval') {
      return Math.max(loaded, serverInboxTotal());
    }
    return loaded;
  });
  const queueNounSingular = createMemo(() => (isPassiveWatchOnly() ? 'issue' : 'decision'));
  const queueNounPlural = createMemo(() => (isPassiveWatchOnly() ? 'issues' : 'decisions'));
  const briefingHeadline = createMemo(() => {
    if (patrolAttentionStore.loading() && !summary()) return 'Building your current briefing';
    const count = headlineCount();
    if (attentionView() === 'handled') {
      if (count === 0) return 'No reviewed or suppressed issues';
      return `${count} reviewed or suppressed ${count === 1 ? 'issue' : 'issues'}`;
    }
    if (count === 0) {
      return isPassiveWatchOnly() ? 'No issues to review' : 'No decisions are waiting';
    }
    if (isPassiveWatchOnly()) {
      return `${count} ${count === 1 ? 'issue' : 'issues'} to review`;
    }
    return `${count} ${count === 1 ? 'decision needs' : 'decisions need'} you`;
  });

  const loadMoreItems = async () => {
    if (loadingMore() || !hasMorePages()) return;
    const generation = loadMoreGeneration;
    const nextPage = loadedPage() + 1;
    const activeFilter = attentionView() === 'handled' ? 'all' : 'active';
    setLoadingMore(true);
    setLoadMoreError('');
    try {
      const response = await getPatrolAttention(activeFilter, nextPage, ATTENTION_PAGE_LIMIT);
      if (generation !== loadMoreGeneration) return;
      const incoming = Array.isArray(response.data) ? response.data : [];
      if (incoming.length > 0) {
        setExtraItems((prev) => [...prev, ...incoming]);
        setLoadedPage(response.meta?.page ?? nextPage);
        setShowAllDecisions(true);
      }
      if (typeof response.meta?.total === 'number') {
        setKnownServerTotal(response.meta.total);
      } else if (incoming.length < ATTENTION_PAGE_LIMIT) {
        setKnownServerTotal(combinedItems().length);
      }
    } catch (cause) {
      if (generation !== loadMoreGeneration) return;
      setLoadMoreError(
        cause instanceof Error ? cause.message : 'More attention items could not be loaded.',
      );
    } finally {
      if (generation === loadMoreGeneration) {
        setLoadingMore(false);
      }
    }
  };

  const loadCurrentFilter = () => patrolAttentionStore.load(patrolAttentionStore.filter());
  const scrollDetailIntoView = () => {
    queueMicrotask(() => {
      detailPanel?.scrollTo?.({ top: 0 });
      if (window.matchMedia?.('(max-width: 1023px)').matches) {
        detailPanel?.scrollIntoView?.({ block: 'start' });
        detailPanel?.focus?.({ preventScroll: true });
      }
    });
  };
  const selectItem = (itemId: string, preserveNotice = false) => {
    if (!preserveNotice) setReviewNotice('');
    if (reviewOrder().length === 0) {
      setReviewOrder(sortedDecisions().map((decision) => decision.item.id));
    }
    setSelectedItemId(itemId);
    replaceAttentionLocation(itemId);
    void patrolAttentionStore.select(itemId);
    scrollDetailIntoView();
  };
  const closeDetail = () => {
    const previous = selectedItemId();
    setReviewOrder([]);
    setSelectedItemId('');
    replaceAttentionLocation('');
    void patrolAttentionStore.select(null);
    queueMicrotask(() => itemButtons.get(previous)?.focus());
  };
  const switchAttentionView = (nextView: PatrolAttentionView) => {
    setAttentionView(nextView);
    setReviewNotice('');
    setReviewOrder([]);
    setShowAllDecisions(false);
    setSelectedItemId('');
    replaceAttentionLocation('');
    void patrolAttentionStore.select(null);
    void patrolAttentionStore.load(nextView === 'handled' ? 'all' : 'active');
  };
  const reviewAction = async (
    item: AttentionItem,
    offer: AttentionActionOffer,
    trigger: HTMLButtonElement,
  ) => {
    if (actionBusy()) return;
    actionTrigger = trigger;
    setActionBusy(true);
    setActionError('');
    try {
      const actionId =
        offer.actionId || (await planPatrolAttentionAction(item.id, offer.capability)).actionId;
      setActionDetail(await ResourceActionsAPI.getAction(actionId));
    } catch (cause) {
      setActionError(
        cause instanceof Error ? cause.message : 'The governed action could not be opened.',
      );
    } finally {
      setActionBusy(false);
    }
  };
  // Patrol's own finding on the selected item may hold a fix waiting on a
  // person. It opens in the same shared review as an item's safe action.
  const reviewFindingAction = async (actionId: string, trigger: HTMLButtonElement) => {
    if (actionBusy()) return;
    actionTrigger = trigger;
    setActionBusy(true);
    setActionError('');
    try {
      setActionDetail(await ResourceActionsAPI.getAction(actionId));
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : 'The action could not be opened.');
    } finally {
      setActionBusy(false);
    }
  };
  const closeActionReview = () => {
    setActionDetail(null);
    queueMicrotask(() => {
      const currentTrigger = detailPanel?.querySelector<HTMLButtonElement>(
        '[data-patrol-action-trigger]',
      );
      (currentTrigger ?? actionTrigger)?.focus();
    });
  };
  const actionChanged = async (next: ActionDetailResponse) => {
    setActionDetail(next);
    const selected = selectedItemId();
    await Promise.all([
      selected ? patrolAttentionStore.select(selected) : Promise.resolve(),
      patrolAttentionStore.load(patrolAttentionStore.filter()),
      // The finding that proposed the action moves with it.
      props.findings ? aiIntelligenceStore.loadPatrolFindings() : Promise.resolve(),
    ]);
  };
  const changeLifecycle = async (
    operation: () => Promise<unknown>,
    options: { advanceAfter?: boolean; successLabel?: string | (() => string) } = {},
  ) => {
    if (lifecycleBusy()) return;
    const selected = selectedItemId();
    const queueBefore = orderedDecisions();
    const selectedIndex = queueBefore.findIndex((decision) => decision.item.id === selected);
    const nextCandidateId =
      queueBefore[selectedIndex + 1]?.item.id ?? queueBefore[selectedIndex - 1]?.item.id ?? '';
    setLifecycleBusy(true);
    setLifecycleError('');
    try {
      await operation();
      await patrolAttentionStore.load(attentionView() === 'handled' ? 'all' : 'active');
      if (options.advanceAfter) {
        const remaining = orderedDecisions();
        const next =
          remaining.find((decision) => decision.item.id === nextCandidateId) ?? remaining[0];
        const successLabel =
          (typeof options.successLabel === 'function'
            ? options.successLabel()
            : options.successLabel) ?? 'Decision updated';
        setReviewNotice(
          attentionView() === 'handled'
            ? remaining.length > 0
              ? `${successLabel}. ${remaining.length} ${remaining.length === 1 ? 'handled issue remains' : 'handled issues remain'}.`
              : `${successLabel}. No other handled issues remain.`
            : remaining.length > 0
              ? `${successLabel}. ${remaining.length} ${remaining.length === 1 ? `${queueNounSingular()} remains` : `${queueNounPlural()} remain`}.`
              : `${successLabel}. ${isPassiveWatchOnly() ? 'Your review queue is clear.' : 'Your decision inbox is clear.'}`,
        );
        if (next) {
          selectItem(next.item.id, true);
        } else {
          closeDetail();
        }
      } else if (selected) {
        await patrolAttentionStore.select(selected);
      }
    } catch (cause) {
      setLifecycleError(
        cause instanceof Error ? cause.message : 'The lifecycle change could not be saved.',
      );
    } finally {
      setLifecycleBusy(false);
    }
  };

  const syncAfterFindingMutation = async (options: {
    advanceIfDirect: boolean;
    successLabel: string;
  }) => {
    const selected = selectedItemId();
    const queueBefore = orderedDecisions();
    const selectedIndex = queueBefore.findIndex((decision) => decision.item.id === selected);
    const nextCandidateId =
      queueBefore[selectedIndex + 1]?.item.id ?? queueBefore[selectedIndex - 1]?.item.id ?? '';
    await patrolAttentionStore.load(attentionView() === 'handled' ? 'all' : 'active');
    const remaining = orderedDecisions();
    const stillInQueue = Boolean(
      selected && remaining.some((decision) => decision.item.id === selected),
    );
    if (options.advanceIfDirect && selected && !stillInQueue) {
      const next =
        remaining.find((decision) => decision.item.id === nextCandidateId) ?? remaining[0];
      setReviewNotice(
        attentionView() === 'handled'
          ? remaining.length > 0
            ? `${options.successLabel}. ${remaining.length} ${remaining.length === 1 ? 'handled issue remains' : 'handled issues remain'}.`
            : `${options.successLabel}. No other handled issues remain.`
          : remaining.length > 0
            ? `${options.successLabel}. ${remaining.length} ${remaining.length === 1 ? `${queueNounSingular()} remains` : `${queueNounPlural()} remain`}.`
            : `${options.successLabel}. ${isPassiveWatchOnly() ? 'Your review queue is clear.' : 'Your decision inbox is clear.'}`,
      );
      if (next) {
        selectItem(next.item.id, true);
      } else {
        closeDetail();
      }
      return;
    }
    if (selected) {
      await patrolAttentionStore.select(selected);
    }
  };

  onMount(() => {
    void patrolAttentionStore.load('active');
    const interval = window.setInterval(loadCurrentFilter, 30000);
    onCleanup(() => window.clearInterval(interval));
  });

  createEffect(() => {
    const deepLinkedItem = parsePatrolAttentionItemId(location.search);
    const currentItem = untrack(selectedItemId);
    if (deepLinkedItem && deepLinkedItem !== currentItem) {
      setShowAllDecisions(true);
      setSelectedItemId(deepLinkedItem);
      void patrolAttentionStore.select(deepLinkedItem);
      scrollDetailIntoView();
    } else if (!deepLinkedItem && currentItem) {
      setReviewOrder([]);
      setSelectedItemId('');
      void patrolAttentionStore.select(null);
    }
  });

  createEffect(() => {
    if (selectedItemId() && sortedDecisions().length > 0 && reviewOrder().length === 0) {
      setReviewOrder(sortedDecisions().map((decision) => decision.item.id));
    }
  });

  return (
    <section
      aria-label="Patrol decision inbox"
      class="overflow-clip rounded-xl border border-border bg-surface shadow-xs"
    >
      <div class="border-b border-border px-4 py-4 sm:px-6">
        <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
          <div class="min-w-0 flex-1">
            <h2 class="text-xl font-semibold tracking-tight text-base-content sm:text-2xl">
              {briefingHeadline()}
            </h2>
            <Show when={hasMorePages() && attention().needsUser.length > 0}>
              <p class="mt-1 text-xs text-muted" data-testid="patrol-attention-pagination-summary">
                Showing {visibleDecisions().length} of {headlineCount()}{' '}
                {attentionView() === 'handled' ? 'handled issues' : queueNounPlural()} (
                {attention().needsUser.length} loaded)
              </p>
            </Show>
            <Show when={attention().needsUser.length === 0}>
              <p class="mt-1 text-sm leading-5 text-muted">
                {attentionView() === 'handled'
                  ? 'Issues stay here until they return to the inbox or resolve.'
                  : autonomyExperience().needsYouDescription}
              </p>
            </Show>
          </div>
          <div class="flex flex-wrap items-center gap-2 sm:justify-end">
            <Show
              when={attentionView() === 'inbox' && !selectedItemId() && highestPriorityDecision()}
            >
              {(decision) => (
                <Button
                  variant="primary"
                  size="sm"
                  class="gap-1.5"
                  onClick={() => selectItem(decision().item.id)}
                >
                  Start review
                  <ChevronRightIcon class="h-4 w-4" aria-hidden="true" />
                </Button>
              )}
            </Show>
            <Show
              when={attentionView() === 'inbox' && handledCount() > 0}
              fallback={
                <Show when={attentionView() === 'handled'}>
                  <Button
                    variant="secondary"
                    size="sm"
                    class="gap-1.5"
                    onClick={() => switchAttentionView('inbox')}
                  >
                    <ArrowLeftIcon class="h-4 w-4" aria-hidden="true" />
                    Back to decision inbox
                  </Button>
                </Show>
              }
            >
              <Button variant="secondary" size="sm" onClick={() => switchAttentionView('handled')}>
                Reviewed and suppressed ({handledCount()})
              </Button>
            </Show>
            <Show when={(props.pendingActionCount ?? 0) > 0}>
              <ButtonLink href="/actions" variant="secondary" size="sm" class="gap-1.5">
                <ClipboardCheckIcon class="h-4 w-4" aria-hidden="true" />
                Review {props.pendingActionCount}{' '}
                {props.pendingActionCount === 1 ? 'approval' : 'approvals'}
              </ButtonLink>
            </Show>
            <Button
              variant="ghost"
              size="sm"
              class="gap-1.5"
              onClick={() => void loadCurrentFilter()}
              disabled={patrolAttentionStore.loading()}
              aria-label="Refresh Patrol attention"
            >
              <RefreshIcon
                class={`h-4 w-4 ${patrolAttentionStore.loading() ? 'motion-safe:animate-spin' : ''}`}
                aria-hidden="true"
              />
              Refresh
            </Button>
          </div>
        </div>
        <Show when={attentionView() === 'inbox' && attention().quiet.length > 0}>
          <p class="mt-3 text-xs leading-5 text-muted">
            {attention().quiet.length} other current{' '}
            {attention().quiet.length === 1 ? 'issue is' : 'issues are'} continuing without a
            decision under {autonomyExperience().label}.
          </p>
        </Show>
      </div>

      <Show when={reviewNotice()}>
        {(notice) => (
          <div
            role="status"
            class="flex items-center gap-2 border-b border-emerald-200 bg-emerald-50 px-4 py-3 text-sm font-medium text-emerald-800 dark:border-emerald-900/25 dark:bg-emerald-950/30 dark:text-emerald-200 sm:px-6"
          >
            <CheckCircleIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
            <span>{notice()}</span>
            <Show when={attentionView() === 'inbox' && handledCount() > 0}>
              <button
                type="button"
                class="ml-auto shrink-0 underline underline-offset-2 hover:no-underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-emerald-600"
                onClick={() => switchAttentionView('handled')}
              >
                Review handled issues
              </button>
            </Show>
          </div>
        )}
      </Show>

      <div
        class={`grid min-w-0 ${selectedItemId() ? 'lg:grid-cols-[minmax(20rem,0.78fr)_minmax(0,1.22fr)]' : ''}`}
      >
        <div
          class={`min-w-0 ${selectedItemId() ? 'hidden lg:block lg:max-h-208 lg:overflow-y-auto lg:border-r lg:border-border' : ''}`}
        >
          <AttentionList
            decisions={visibleDecisions()}
            selectedItemId={selectedItemId()}
            itemButtons={itemButtons}
            onSelect={selectItem}
            view={attentionView()}
            patrolCheckState={props.patrolCheckState}
            findings={props.findings}
          />
          <Show when={attention().needsUser.length > PRIMARY_DECISION_LIMIT || hasMorePages()}>
            <div class="flex flex-wrap items-center justify-center gap-2 border-t border-border px-4 py-3 text-center sm:px-5">
              <Show when={attention().needsUser.length > PRIMARY_DECISION_LIMIT}>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => setShowAllDecisions((current) => !current)}
                >
                  {showAllDecisions()
                    ? `Show fewer ${queueNounPlural()}`
                    : hasMorePages()
                      ? `Show ${attention().needsUser.length} of ${headlineCount()} ${queueNounPlural()}`
                      : `Show all ${attention().needsUser.length} ${queueNounPlural()}`}
                </Button>
              </Show>
              <Show
                when={
                  hasMorePages() &&
                  (showAllDecisions() || attention().needsUser.length <= PRIMARY_DECISION_LIMIT)
                }
              >
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={loadingMore()}
                  onClick={() => void loadMoreItems()}
                >
                  {loadingMore()
                    ? 'Loading more...'
                    : `Load more (${remainingServerCount()} remaining)`}
                </Button>
              </Show>
            </div>
          </Show>
          <Show when={loadMoreError()}>
            {(message) => (
              <p
                role="alert"
                class="border-t border-border px-4 py-2 text-center text-xs text-red-600 dark:text-red-400"
              >
                {message()}
              </p>
            )}
          </Show>
        </div>
        <Show when={selectedItemId()}>
          <div ref={detailPanel} tabindex="-1" class="order-first min-w-0 scroll-mt-4 lg:order-0">
            <AttentionDetail
              detail={selectedDetail()}
              loading={patrolAttentionStore.detailLoading()}
              onClose={closeDetail}
              actionBusy={actionBusy()}
              actionError={actionError()}
              onReviewAction={reviewAction}
              onReviewFindingAction={reviewFindingAction}
              lifecycleBusy={lifecycleBusy()}
              lifecycleError={lifecycleError()}
              queuePosition={() =>
                selectedDecisionIndex() >= 0 ? selectedDecisionIndex() + 1 : undefined
              }
              queueCount={() => orderedDecisions().length}
              queueLabel={
                attentionView() === 'handled'
                  ? 'Handled issue'
                  : isPassiveWatchOnly()
                    ? 'Issue'
                    : 'Decision'
              }
              canPrevious={() => Boolean(previousDecision())}
              canNext={() => Boolean(nextDecision())}
              onPrevious={() => {
                const previous = previousDecision();
                if (previous) selectItem(previous.item.id);
              }}
              onNext={() => {
                const next = nextDecision();
                if (next) selectItem(next.item.id);
              }}
              onAcknowledge={(itemId) =>
                changeLifecycle(() => acknowledgePatrolAttention(itemId), {
                  advanceAfter: true,
                  successLabel: 'Marked reviewed',
                })
              }
              onUnacknowledge={(itemId) =>
                changeLifecycle(() => unacknowledgePatrolAttention(itemId), {
                  advanceAfter: attentionView() === 'handled',
                  successLabel: 'Returned to decision inbox',
                })
              }
              onSuppress={(itemId, reason, expiresAt) =>
                changeLifecycle(() => suppressPatrolAttention(itemId, reason, expiresAt), {
                  advanceAfter: true,
                  successLabel: 'Suppressed temporarily',
                })
              }
              onUnsuppress={(itemId, reviewed) =>
                changeLifecycle(() => unsuppressPatrolAttention(itemId), {
                  advanceAfter: attentionView() === 'handled',
                  // Announce the state the reload reports, so a detail read
                  // before the review changed elsewhere cannot misstate it.
                  successLabel: () => {
                    const after = patrolAttentionStore.items().find((entry) => entry.id === itemId);
                    return getAttentionSuppressionEndPresentation(
                      after ? after.state === 'acknowledged' : reviewed,
                    ).successLabel;
                  },
                })
              }
              onFindingMutated={syncAfterFindingMutation}
              onOpenFindings={props.onOpenFindings}
              findings={props.findings}
            />
          </div>
        </Show>
      </div>
      <ActionReviewDialog
        detail={actionDetail()}
        onClose={closeActionReview}
        onChanged={actionChanged}
      />
    </section>
  );
}

function replaceAttentionLocation(itemId: string) {
  const nextPath = buildPatrolAttentionPath(itemId);
  if (typeof window !== 'undefined') {
    window.history.replaceState(window.history.state, '', nextPath);
  }
}

function AttentionList(props: {
  decisions: PatrolAttentionDecision[];
  selectedItemId: string;
  itemButtons: Map<string, HTMLButtonElement>;
  onSelect: (itemId: string) => void;
  view: PatrolAttentionView;
  patrolCheckState?: PatrolCheckReadinessState;
  findings?: () => UnifiedFinding[];
}) {
  const now = useRelativeTimeNow();
  const hasQuietWork = () => {
    const items = patrolAttentionStore.items();
    return Array.isArray(items) && items.length > 0;
  };

  return (
    <div>
      <Show when={patrolAttentionStore.error()}>
        {(message) => (
          <div
            role="alert"
            class="m-4 flex items-start gap-3 rounded-md border border-red-200 bg-red-50 p-4 text-red-800 dark:border-red-900/25 dark:bg-red-950/30 dark:text-red-200"
          >
            <AlertTriangleIcon class="mt-0.5 h-5 w-5 shrink-0" aria-hidden="true" />
            <div>
              <h3 class="text-sm font-semibold">Patrol attention is unavailable</h3>
              <p class="mt-1 text-xs leading-5">{message()}</p>
              <p class="mt-1 text-xs leading-5">
                Pulse has not inferred a calm or healthy state from this failure.
              </p>
            </div>
          </div>
        )}
      </Show>

      <Show
        when={!patrolAttentionStore.loading() || props.decisions.length > 0}
        fallback={
          <div class="flex min-h-40 items-center justify-center gap-2 text-sm text-muted">
            <LoadingSpinner size="sm" />
            Loading current attention
          </div>
        }
      >
        <Show
          when={props.decisions.length > 0}
          fallback={
            <AttentionEmptyState
              hasQuietWork={props.view === 'inbox' && hasQuietWork()}
              view={props.view}
              patrolCheckState={props.patrolCheckState}
            />
          }
        >
          <ul
            class="divide-y divide-border"
            aria-label={
              props.view === 'handled'
                ? 'Reviewed and suppressed Patrol items'
                : 'Patrol attention items'
            }
          >
            <For each={props.decisions}>
              {(decision) => {
                const item = decision.item;
                const displayTitle = () => getPatrolDecisionDisplayTitle(item);
                const titleLeadsWithResource = () =>
                  displayTitle()
                    .toLocaleLowerCase()
                    .startsWith(item.subjectResourceName.trim().toLocaleLowerCase());
                const decisionLabel = () => {
                  if (
                    item.availableActions.some(
                      (action) => action.approval === 'required' || action.requiresApproval,
                    )
                  ) {
                    return 'Approval needed';
                  }
                  if (item.verificationState === 'failed' || item.verificationState === 'unknown') {
                    return 'Verify result';
                  }
                  return undefined;
                };
                // Patrol's finding on this item, named on the row so a fix
                // waiting for approval is visible before the item is opened.
                const patrolRead = () => {
                  const findings = props.findings?.();
                  return findings ? getPatrolAttentionFindingRead(item, findings) : null;
                };
                return (
                  <li>
                    <button
                      ref={(element) => props.itemButtons.set(item.id, element)}
                      type="button"
                      class={`w-full px-4 py-3 text-left focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:px-5 ${
                        props.selectedItemId === item.id
                          ? 'bg-blue-50/80 dark:bg-blue-950/30'
                          : 'hover:bg-surface-hover'
                      }`}
                      aria-pressed={props.selectedItemId === item.id}
                      onClick={() => props.onSelect(item.id)}
                    >
                      <div class="flex min-w-0 items-start gap-3">
                        <div class="min-w-0 flex-1">
                          <div class="flex min-w-0 flex-wrap items-center gap-2">
                            <MetadataBadge tone={severityTone(item)} size="xs" shape="rounded">
                              {formatLabel(item.severity)}
                            </MetadataBadge>
                            <Show when={getAttentionFlappingPresentation(item.flapping)}>
                              {(flapping) => (
                                <MetadataBadge
                                  tone="warning"
                                  size="xs"
                                  shape="rounded"
                                  title={flapping().detail}
                                >
                                  {flapping().label}
                                </MetadataBadge>
                              )}
                            </Show>
                            <Show when={props.view === 'handled'}>
                              <MetadataBadge tone="neutral" size="xs" shape="rounded">
                                {item.state === 'acknowledged' ? 'Reviewed' : 'Suppressed'}
                              </MetadataBadge>
                            </Show>
                            <span class="min-w-0 flex-1 truncate text-sm font-semibold text-base-content">
                              {displayTitle()}
                            </span>
                          </div>
                          <p class="mt-1 line-clamp-2 text-xs leading-5 text-muted">
                            {item.plainLanguageSummary}
                          </p>
                          <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted">
                            <Show when={decisionLabel()}>
                              {(label) => (
                                <span
                                  class="font-semibold text-amber-700 dark:text-amber-300"
                                  title={decision.reason}
                                >
                                  {label()}
                                </span>
                              )}
                            </Show>
                            <Show when={patrolRead()}>
                              {(read) => (
                                <span
                                  class="font-semibold"
                                  classList={{
                                    'text-amber-700 dark:text-amber-300':
                                      read().state === 'action_waiting',
                                    'text-blue-700 dark:text-blue-300':
                                      read().state !== 'action_waiting',
                                  }}
                                  data-testid="patrol-attention-row-finding"
                                >
                                  {read().label}
                                </span>
                              )}
                            </Show>
                            <Show when={!titleLeadsWithResource()}>
                              <span class="truncate font-medium text-base-content">
                                {item.subjectResourceName}
                              </span>
                            </Show>
                            <span>
                              Last seen{' '}
                              {formatRelativeTime(item.lastObservedAt, {
                                compact: true,
                                now: now(),
                              })}
                            </span>
                          </div>
                        </div>
                        <ChevronRightIcon
                          class="mt-1 h-4 w-4 shrink-0 text-muted"
                          aria-hidden="true"
                        />
                      </div>
                    </button>
                  </li>
                );
              }}
            </For>
          </ul>
        </Show>
      </Show>
    </div>
  );
}

function AttentionEmptyState(props: {
  hasQuietWork: boolean;
  view: PatrolAttentionView;
  patrolCheckState?: PatrolCheckReadinessState;
}) {
  const now = useRelativeTimeNow();
  const summary = () => patrolAttentionStore.summary();
  const activeFilter = () => patrolAttentionStore.filter() === 'active';
  const patrolPresentation = () =>
    getPatrolInboxEmptyStatePresentation(props.patrolCheckState ?? 'pending_first_check');
  const trustworthyCalm = () =>
    patrolPresentation().trustworthyCalm &&
    activeFilter() &&
    summary()?.calm === true &&
    summary()?.coverageState === 'current' &&
    !patrolAttentionStore.error();

  return (
    <div
      aria-live="polite"
      class="flex min-h-52 flex-col items-center justify-center px-6 py-10 text-center"
    >
      <Show
        when={props.view === 'inbox'}
        fallback={
          <>
            <CheckCircleIcon class="h-9 w-9 text-emerald-500" aria-hidden="true" />
            <h3 class="mt-3 text-sm font-semibold text-base-content">Handled issues appear here</h3>
            <p class="mt-1 max-w-md text-xs leading-5 text-muted">
              Issues you handle from the decision inbox will remain available here until they return
              to the inbox or resolve.
            </p>
          </>
        }
      >
        <Show
          when={trustworthyCalm() || (patrolPresentation().trustworthyCalm && props.hasQuietWork)}
          fallback={
            <>
              <ClockIcon class="h-8 w-8 text-muted" aria-hidden="true" />
              <h3 class="mt-3 text-sm font-semibold text-base-content">
                {!patrolPresentation().trustworthyCalm
                  ? patrolPresentation().heading
                  : 'No items in this view'}
              </h3>
              <p class="mt-1 max-w-md text-xs leading-5 text-muted">
                {!patrolPresentation().trustworthyCalm
                  ? patrolPresentation().detail
                  : summary()?.coverageState === 'partial'
                    ? 'The Inbox is empty, but protection context is incomplete. Pulse is not treating that gap as proof of health.'
                    : 'Refresh the Inbox to check for current issues.'}
              </p>
            </>
          }
        >
          <CheckCircleIcon class="h-9 w-9 text-emerald-500" aria-hidden="true" />
          <h3 class="mt-3 text-sm font-semibold text-base-content">Nothing needs you right now</h3>
          <p class="mt-1 max-w-md text-xs leading-5 text-muted">
            {props.hasQuietWork
              ? 'Patrol can continue with the current issues under this mode.'
              : patrolPresentation().detail}
            <Show when={summary()?.evaluatedAt}>
              {' Checked '}
              {formatRelativeTime(summary()!.evaluatedAt, { compact: true, now: now() })}.
            </Show>
          </p>
        </Show>
      </Show>
    </div>
  );
}

function AttentionDetail(props: {
  detail: AttentionItemDetail | null;
  loading: boolean;
  onClose: () => void;
  actionBusy: boolean;
  actionError: string;
  onReviewAction: (
    item: AttentionItem,
    offer: AttentionActionOffer,
    trigger: HTMLButtonElement,
  ) => void;
  onReviewFindingAction?: (actionId: string, trigger: HTMLButtonElement) => void;
  lifecycleBusy: boolean;
  lifecycleError: string;
  queuePosition: Accessor<number | undefined>;
  queueCount: Accessor<number>;
  queueLabel: 'Decision' | 'Issue' | 'Handled issue';
  canPrevious: Accessor<boolean>;
  canNext: Accessor<boolean>;
  onPrevious: () => void;
  onNext: () => void;
  onAcknowledge: (itemId: string) => Promise<void>;
  onUnacknowledge: (itemId: string) => Promise<void>;
  onSuppress: (itemId: string, reason: string, expiresAt: string) => Promise<void>;
  onUnsuppress: (itemId: string, reviewed: boolean) => Promise<void>;
  onFindingMutated?: (options: { advanceIfDirect: boolean; successLabel: string }) => Promise<void>;
  onOpenFindings?: (item: AttentionItem) => void;
  findings?: () => UnifiedFinding[];
}) {
  const [copiedResourceId, setCopiedResourceId] = createSignal('');
  const [lastingNotice, setLastingNotice] = createSignal('');
  let lastNoticeItemId = '';
  const now = useRelativeTimeNow();
  const detail = () => props.detail;
  const item = () => detail()?.item;
  createEffect(() => {
    const nextId = item()?.id ?? '';
    if (nextId && nextId !== lastNoticeItemId) {
      lastNoticeItemId = nextId;
      setLastingNotice('');
    } else if (!nextId && !props.loading) {
      lastNoticeItemId = '';
      setLastingNotice('');
    }
  });
  const linkedFindings = createMemo(() => {
    const current = detail();
    const findings = props.findings?.();
    if (!current || !findings) return [];
    return getLinkedPatrolFindings(current.item, findings);
  });
  const subjectFindings = createMemo(() => {
    const current = detail();
    const findings = props.findings?.();
    if (!current || !findings) return [];
    const linkedIds = new Set(linkedFindings().map((finding) => finding.id));
    return getPatrolFindingsOnSubject(current.item, findings).filter(
      (finding) => !linkedIds.has(finding.id),
    );
  });
  const patrolRead = createMemo(() => {
    const current = detail();
    const findings = props.findings?.();
    if (!current || !findings) return null;
    return getPatrolAttentionFindingRead(current.item, findings);
  });
  const orderedEvidence = createMemo(() =>
    [...(detail()?.evidence ?? [])].sort(
      (left, right) => new Date(right.observedAt).getTime() - new Date(left.observedAt).getTime(),
    ),
  );
  const primaryEvidence = createMemo(() => orderedEvidence().slice(0, PRIMARY_EVIDENCE_LIMIT));
  const olderEvidence = createMemo(() => orderedEvidence().slice(PRIMARY_EVIDENCE_LIMIT));
  // The registry knows which platform shows the subject; until it answers,
  // or when it cannot resolve the record's id, the item's own type decides.
  const resolvedSubject = useResolvedResource(() => item()?.subjectResourceId);
  const pageSubject = (): ResourcePageSubject | null => {
    const value = item();
    if (!value) return null;
    return {
      id: value.subjectResourceId,
      name: value.subjectResourceName,
      type: value.subjectResourceType,
      resource: resolvedSubject(),
    };
  };
  const resourceHref = () => {
    const subject = pageSubject();
    return subject ? buildResourcePagePath(subject) : null;
  };
  // A bare alert's lasting control is its thresholds: open the subject's
  // platform tab already searched to it, not the top of every threshold.
  const thresholdsHref = () => {
    const subject = pageSubject();
    return subject ? buildResourceThresholdsPath(subject) : ALERT_THRESHOLDS_PATH;
  };
  const copyResourceId = async (value: string) => {
    if (await copyToClipboard(value)) setCopiedResourceId(value);
  };

  return (
    <aside
      class="min-w-0 bg-surface"
      aria-labelledby="attention-detail-title"
      aria-busy={props.loading}
    >
      <div class="sticky top-0 z-20 border-b border-border bg-surface/95 px-4 py-3 backdrop-blur-sm sm:px-5">
        <div class="flex items-center justify-between gap-3">
          <button
            type="button"
            class="inline-flex min-h-11 shrink-0 items-center justify-center gap-2 rounded-sm px-2 text-sm font-medium text-muted hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 lg:hidden"
            aria-label={
              props.queueLabel === 'Handled issue'
                ? 'Back to list of handled issues'
                : 'Back to list of Patrol attention'
            }
            onClick={props.onClose}
          >
            <ArrowLeftIcon class="h-4 w-4" aria-hidden="true" />
            Back to list
          </button>
          <p class="text-[11px] font-semibold uppercase tracking-wider text-muted">
            <Show when={props.queuePosition()} fallback={`${props.queueLabel} context`}>
              {props.queueLabel} {props.queuePosition()} of {props.queueCount()}
            </Show>
          </p>
          <div class="hidden items-center gap-1 lg:flex">
            <button
              type="button"
              class="inline-flex h-8 w-8 items-center justify-center rounded-sm text-muted hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-35"
              aria-label={`Previous ${props.queueLabel.toLocaleLowerCase()}`}
              title={`Previous ${props.queueLabel.toLocaleLowerCase()}`}
              disabled={!props.canPrevious()}
              onClick={props.onPrevious}
            >
              <ChevronLeftIcon class="h-4 w-4" aria-hidden="true" />
            </button>
            <button
              type="button"
              class="inline-flex h-8 w-8 items-center justify-center rounded-sm text-muted hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-35"
              aria-label={`Next ${props.queueLabel.toLocaleLowerCase()}`}
              title={`Next ${props.queueLabel.toLocaleLowerCase()}`}
              disabled={!props.canNext()}
              onClick={props.onNext}
            >
              <ChevronRightIcon class="h-4 w-4" aria-hidden="true" />
            </button>
            <span class="mx-1 h-4 w-px bg-border" aria-hidden="true" />
            <button
              type="button"
              class="inline-flex h-8 w-8 items-center justify-center rounded-sm text-muted hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
              aria-label="Close attention detail"
              onClick={props.onClose}
            >
              <XIcon class="h-4 w-4" aria-hidden="true" />
            </button>
          </div>
        </div>
        <h3 id="attention-detail-title" class="mt-1 text-sm font-semibold text-base-content">
          {item() ? getPatrolDecisionDisplayTitle(item()!) : 'Loading attention item'}
        </h3>
        <Show when={props.queuePosition() && props.queueCount() > 1}>
          <div class="mt-3 grid grid-cols-2 gap-2 lg:hidden" aria-label="Review queue navigation">
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 gap-1.5"
              disabled={!props.canPrevious()}
              onClick={props.onPrevious}
            >
              <ChevronLeftIcon class="h-4 w-4" aria-hidden="true" />
              Previous
            </Button>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 gap-1.5"
              disabled={!props.canNext()}
              onClick={props.onNext}
            >
              Next issue
              <ChevronRightIcon class="h-4 w-4" aria-hidden="true" />
            </Button>
          </div>
        </Show>
      </div>

      <Show
        when={!props.loading && detail()}
        fallback={
          <div class="flex min-h-48 items-center justify-center gap-2 text-sm text-muted">
            <LoadingSpinner size="sm" />
            Loading evidence
          </div>
        }
      >
        {(loaded) => (
          <div class="space-y-5 px-4 py-4 sm:px-5">
            <section>
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
                <StateBadge
                  item={loaded().item}
                  movedClose={Boolean(getAttentionHandoverClose(loaded()))}
                />
                <span aria-hidden="true">·</span>
                <EvidenceLabel item={loaded().item} detail />
                <Show when={loaded().item.protectionPosture}>
                  <span aria-hidden="true">·</span>
                  <ProtectionLabel item={loaded().item} detail />
                </Show>
                <span aria-hidden="true">·</span>
                <span>
                  Last seen{' '}
                  {formatRelativeTime(loaded().item.lastObservedAt, { compact: true, now: now() })}
                </span>
              </div>
              <p class="mt-3 text-sm leading-6 text-base-content">
                {loaded().item.plainLanguageSummary}
              </p>
              <Show when={getAttentionHandoverClose(loaded())}>
                {(handover) => <p class="mt-1 text-xs leading-5 text-muted">{handover()}</p>}
              </Show>
              <Show when={getAttentionFlappingPresentation(loaded().item.flapping)}>
                {(flapping) => (
                  <p class="mt-2 flex items-start gap-2 rounded-md border border-amber-200 bg-amber-50/70 px-3 py-2 text-xs leading-5 text-amber-900 dark:border-amber-900/25 dark:bg-amber-950/30 dark:text-amber-200">
                    <RepeatIcon class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                    <span>{flapping().detail}</span>
                  </p>
                )}
              </Show>
            </section>

            {/* Patrol's answer leads: what it found, and the fix waiting on
                the reader if there is one. Without this the item only restated
                its alert and sent the reader to another tab for the answer. */}
            <Show when={patrolRead()}>
              {(read) => (
                <DetailSection title="What Patrol found">
                  <div
                    class="rounded-md border p-3"
                    classList={{
                      'border-amber-200 bg-amber-50/70 dark:border-amber-900/25 dark:bg-amber-950/30':
                        read().state === 'action_waiting',
                      'border-border-subtle': read().state !== 'action_waiting',
                    }}
                    data-testid="patrol-attention-finding"
                  >
                    <div class="flex flex-wrap items-center gap-2">
                      <MetadataBadge
                        tone={read().state === 'action_waiting' ? 'warning' : 'info'}
                        size="xs"
                        shape="rounded"
                      >
                        {read().label}
                      </MetadataBadge>
                      <p class="min-w-0 text-sm font-semibold text-base-content">
                        {read().finding.title}
                      </p>
                    </div>
                    <p class="mt-2 text-sm leading-6 text-base-content">{read().text}</p>
                    <Show when={props.actionError && !loaded().item.availableActions[0]}>
                      <p role="alert" class="mt-2 text-xs leading-5 text-red-700 dark:text-red-300">
                        {props.actionError}
                      </p>
                    </Show>
                    <div class="mt-3 flex flex-wrap items-center gap-2">
                      <Show when={read().action}>
                        {(action) => (
                          <Button
                            variant="primary"
                            size="sm"
                            class="min-h-11 sm:min-h-0"
                            data-patrol-action-trigger
                            isLoading={props.actionBusy}
                            onClick={(event) =>
                              props.onReviewFindingAction?.(action().action_id, event.currentTarget)
                            }
                          >
                            {action().state === 'pending_approval'
                              ? 'Review and approve'
                              : 'Review and run'}
                          </Button>
                        )}
                      </Show>
                      <Show when={props.onOpenFindings}>
                        <Button
                          variant="ghost"
                          size="sm"
                          class="min-h-11 sm:min-h-0"
                          onClick={() => props.onOpenFindings?.(loaded().item)}
                        >
                          Open the full finding
                        </Button>
                      </Show>
                    </div>
                  </div>
                </DetailSection>
              )}
            </Show>

            <DetailSection title="Affected resource">
              <div class="flex flex-wrap items-center gap-2">
                <p class="text-sm font-medium text-base-content">
                  {loaded().item.subjectResourceName}
                </p>
                <CopyValueButton
                  value={loaded().item.subjectResourceId}
                  copied={copiedResourceId() === loaded().item.subjectResourceId}
                  onCopyValue={copyResourceId}
                  label="Copy ID"
                  title="Copy resource identifier"
                  variant="ghost"
                  size="xs"
                  class="min-h-11 sm:min-h-0"
                >
                  <span class="text-xs">Copy ID</span>
                </CopyValueButton>
                <Show when={resourceHref()}>
                  {(href) => (
                    <ButtonLink
                      href={href()}
                      variant="ghost"
                      size="xs"
                      class="min-h-11 gap-1.5 sm:min-h-0"
                    >
                      <ExternalLinkIcon class="h-4 w-4" aria-hidden="true" />
                      Open resource
                    </ButtonLink>
                  )}
                </Show>
              </div>
              <Show when={loaded().item.relatedResources.length > 0}>
                <p class="mt-2 text-xs text-muted">
                  {loaded().item.relatedResources.length} related{' '}
                  {loaded().item.relatedResources.length === 1 ? 'resource' : 'resources'}
                </p>
              </Show>
            </DetailSection>

            <Show when={getDistinctPatrolImpact(loaded().item)}>
              {(impact) => (
                <DetailSection title="Why it matters">
                  <p class="text-xs leading-5 text-muted">{impact()}</p>
                </DetailSection>
              )}
            </Show>

            <Show when={!patrolRead() && loaded().item.recommendedNextStep}>
              {(nextStep) => (
                <DetailSection title="Next step">
                  <p class="text-sm font-medium leading-5 text-base-content">{nextStep()}</p>
                </DetailSection>
              )}
            </Show>

            <Show when={loaded().item.availableActions[0]}>
              {(offer) => (
                <DetailSection title="Safe action">
                  <div class="rounded-md border border-blue-200 bg-blue-50/70 p-3 dark:border-blue-900/25 dark:bg-blue-950/30">
                    <div class="flex items-start gap-2">
                      <RotateCwIcon
                        class="mt-0.5 h-4 w-4 shrink-0 text-blue-600 dark:text-blue-300"
                        aria-hidden="true"
                      />
                      <div class="min-w-0">
                        <p class="text-sm font-semibold text-base-content">{offer().label}</p>
                        <p class="mt-1 text-xs leading-5 text-muted">
                          {offer().expectedPostcondition}{' '}
                          {attentionActionGuidance(loaded().item, offer())}
                        </p>
                        <ActionVerificationMessage state={loaded().item.verificationState} />
                        <Show when={props.actionError}>
                          <p
                            role="alert"
                            class="mt-2 text-xs leading-5 text-red-700 dark:text-red-300"
                          >
                            {props.actionError}
                          </p>
                        </Show>
                        <Button
                          variant="primary"
                          size="sm"
                          class="mt-3 min-h-11 gap-1.5 sm:min-h-0"
                          data-patrol-action-trigger
                          isLoading={props.actionBusy}
                          onClick={(event) =>
                            props.onReviewAction(loaded().item, offer(), event.currentTarget)
                          }
                        >
                          <RotateCwIcon class="h-4 w-4" aria-hidden="true" />
                          {offer().actionId ? 'Review action' : 'Review and approve'}
                        </Button>
                      </div>
                    </div>
                  </div>
                </DetailSection>
              )}
            </Show>

            <AttentionLifecycleControls
              detail={loaded()}
              busy={props.lifecycleBusy}
              error={props.lifecycleError}
              onAcknowledge={props.onAcknowledge}
              onUnacknowledge={props.onUnacknowledge}
              onSuppress={props.onSuppress}
              onUnsuppress={props.onUnsuppress}
            />

            <AttentionLastingDecisions
              item={loaded().item}
              linkedFindings={linkedFindings()}
              subjectFindings={subjectFindings()}
              notice={lastingNotice()}
              onNotice={setLastingNotice}
              onFindingMutated={props.onFindingMutated}
              onOpenFindings={props.onOpenFindings}
              thresholdsHref={thresholdsHref()}
            />

            <details class="rounded-lg border border-border-subtle">
              <summary class="flex min-h-11 cursor-pointer items-center justify-between gap-3 px-3 py-2 text-sm font-medium text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500">
                <span>Evidence and history</span>
                <span class="text-xs font-normal text-muted">
                  {orderedEvidence().length}{' '}
                  {orderedEvidence().length === 1 ? 'observation' : 'observations'}
                </span>
              </summary>
              <div class="space-y-5 border-t border-border-subtle px-3 py-4">
                <DetailSection title="Evidence">
                  <Show
                    when={orderedEvidence().length > 0}
                    fallback={
                      <p class="text-xs leading-5 text-amber-700 dark:text-amber-300">
                        Evidence detail is unavailable. Pulse has not presented this as confirmed.
                      </p>
                    }
                  >
                    <ul class="space-y-2">
                      <For each={primaryEvidence()}>
                        {(evidence) => <EvidenceObservation evidence={evidence} />}
                      </For>
                    </ul>
                    <Show when={olderEvidence().length > 0}>
                      <details class="mt-2 rounded-md border border-border-subtle">
                        <summary class="flex min-h-11 cursor-pointer items-center px-3 py-2 text-xs font-medium text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-0">
                          Show {olderEvidence().length} older{' '}
                          {olderEvidence().length === 1 ? 'observation' : 'observations'}
                        </summary>
                        <ul class="space-y-2 border-t border-border-subtle p-2">
                          <For each={olderEvidence()}>
                            {(evidence) => <EvidenceObservation evidence={evidence} />}
                          </For>
                        </ul>
                      </details>
                    </Show>
                  </Show>
                </DetailSection>

                <DetailSection title="Protection">
                  <Show
                    when={loaded().item.protectionPosture}
                    fallback={
                      <p class="text-xs leading-5 text-muted">
                        No current protection posture is attached to this resource. This means
                        unknown, not unprotected.
                      </p>
                    }
                  >
                    {(posture) => (
                      <>
                        <p class="text-xs leading-5 text-muted">{posture().explanation}</p>
                        <Show when={posture().providerStates.length > 0}>
                          <ul class="mt-2 space-y-2">
                            <For each={posture().providerStates}>
                              {(provider) => (
                                <li class="rounded-md border border-border-subtle px-3 py-2 text-xs">
                                  <span class="font-medium text-base-content">
                                    {formatProvider(provider.provider)}
                                  </span>
                                  <ProtectionProviderMetadata provider={provider} />
                                </li>
                              )}
                            </For>
                          </ul>
                        </Show>
                      </>
                    )}
                  </Show>
                </DetailSection>

                <DetailSection title="Timeline">
                  <Show
                    when={loaded().timeline.length > 0}
                    fallback={
                      <p class="text-xs leading-5 text-muted">
                        No earlier lifecycle transitions are recorded. This is the first observed
                        state.
                      </p>
                    }
                  >
                    <Show
                      when={loaded().item.flapping}
                      fallback={<AttentionTimelineList timeline={loaded().timeline} />}
                    >
                      {(flapping) => (
                        <>
                          <p class="text-xs leading-5 text-base-content">
                            <span class="font-semibold">Flapping.</span>{' '}
                            {flapping().transitionCount} open/resolved changes in the last{' '}
                            {flapping().windowHours} hours, first{' '}
                            {formatRelativeTime(flapping().firstTransitionAt, {
                              compact: true,
                              now: now(),
                            })}{' '}
                            and latest{' '}
                            {formatRelativeTime(flapping().lastTransitionAt, {
                              compact: true,
                              now: now(),
                            })}
                            . The transitions are collapsed here so one noisy issue reads as one
                            issue.
                          </p>
                          <details class="mt-2 rounded-md border border-border-subtle">
                            <summary class="flex min-h-11 cursor-pointer items-center px-3 py-2 text-xs font-medium text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-0">
                              Show all {loaded().timeline.length} transitions
                            </summary>
                            <div class="border-t border-border-subtle p-3">
                              <AttentionTimelineList timeline={loaded().timeline} />
                            </div>
                          </details>
                        </>
                      )}
                    </Show>
                  </Show>
                </DetailSection>
              </div>
            </details>
          </div>
        )}
      </Show>
    </aside>
  );
}

const SUPPRESSION_DURATIONS = [
  { value: 60 * 60 * 1000, label: '1 hour' },
  { value: 24 * 60 * 60 * 1000, label: '24 hours' },
  { value: 7 * 24 * 60 * 60 * 1000, label: '7 days' },
] as const;

function AttentionLifecycleControls(props: {
  detail: AttentionItemDetail;
  busy: boolean;
  error: string;
  onAcknowledge: (itemId: string) => Promise<void>;
  onUnacknowledge: (itemId: string) => Promise<void>;
  onSuppress: (itemId: string, reason: string, expiresAt: string) => Promise<void>;
  onUnsuppress: (itemId: string, reviewed: boolean) => Promise<void>;
}) {
  // The acknowledgement and suppression expiry times never change while the
  // detail stays open, so the acknowledgement age and the countdown to the
  // expiry read the shared clock.
  const now = useRelativeTimeNow();
  const [showSuppression, setShowSuppression] = createSignal(false);
  const [reason, setReason] = createSignal('');
  const [durationMs, setDurationMs] = createSignal<number>(SUPPRESSION_DURATIONS[1].value);
  const state = () => props.detail.item.state;
  const reviewed = () => Boolean(props.detail.operationalRecord.acknowledgement);
  const suppressionEnd = () => getAttentionSuppressionEndPresentation(reviewed());
  const canAcknowledge = () => ['open', 'stale', 'unknown', 'resolving'].includes(state());
  const canSuppress = () =>
    ['open', 'acknowledged', 'stale', 'unknown', 'resolving'].includes(state());
  const submitSuppression = async (event: SubmitEvent) => {
    event.preventDefault();
    const value = reason().trim();
    if (!value) return;
    await props.onSuppress(
      props.detail.item.id,
      value,
      new Date(Date.now() + durationMs()).toISOString(),
    );
    setShowSuppression(false);
    setReason('');
  };

  return (
    <DetailSection title="Lifecycle">
      <div class="rounded-md border border-border-subtle p-3">
        <Show when={props.detail.operationalRecord.acknowledgement}>
          {(acknowledgement) => (
            <p class="mb-2 text-xs leading-5 text-muted">
              {getAlertResourceIncidentAcknowledgedByLabel(acknowledgement().by)}{' '}
              {formatRelativeTime(acknowledgement().at, { compact: true, now: now() })}.
            </p>
          )}
        </Show>
        <Show when={props.detail.operationalRecord.suppression}>
          {(suppression) => (
            <div class="mb-3 text-xs leading-5 text-muted">
              <p>
                Suppressed by {suppression().by}: {suppression().reason}
              </p>
              <Show when={suppression().expiresAt}>
                {(expiresAt) => (
                  <Show when={getAttentionSuppressionExpiryLabel(expiresAt(), reviewed(), now())}>
                    {(label) => (
                      <p title={`Suppressed until ${formatAbsoluteTime(Date.parse(expiresAt()))}`}>
                        {label()}
                      </p>
                    )}
                  </Show>
                )}
              </Show>
            </div>
          )}
        </Show>
        <div class="flex flex-wrap gap-2">
          <Show when={canAcknowledge()}>
            <Button
              variant="primary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={props.busy}
              onClick={() => void props.onAcknowledge(props.detail.item.id)}
            >
              Mark reviewed
            </Button>
          </Show>
          <Show when={state() === 'acknowledged'}>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={props.busy}
              onClick={() => void props.onUnacknowledge(props.detail.item.id)}
            >
              Return to decision inbox
            </Button>
          </Show>
          <Show when={state() === 'suppressed'}>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 sm:min-h-0"
              isLoading={props.busy}
              onClick={() => void props.onUnsuppress(props.detail.item.id, reviewed())}
            >
              {suppressionEnd().actionLabel}
            </Button>
          </Show>
          <Show when={canSuppress() && !showSuppression()}>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 gap-1.5 sm:min-h-0"
              disabled={props.busy}
              onClick={() => setShowSuppression(true)}
            >
              <ShieldOffIcon class="h-4 w-4" aria-hidden="true" />
              Suppress temporarily
            </Button>
          </Show>
        </div>
        <p class="mt-3 text-xs leading-5 text-muted">
          Both of these are short-term. Mark reviewed hides this occurrence until it resolves or you
          return it to the inbox. Suppression hides it only until the time you pick. Lasting
          decisions are below.
        </p>
        <Show when={showSuppression()}>
          <form
            class="mt-3 space-y-3 border-t border-border-subtle pt-3"
            onSubmit={submitSuppression}
          >
            <FormTextarea
              id={`attention-suppression-reason-${props.detail.item.id}`}
              label="Why is this safe to hide from active attention?"
              density="compact"
              fieldBaseClass="block"
              labelClass="text-xs"
              textareaClass="mt-1 min-h-20"
              value={reason()}
              maxlength={240}
              required
              disabled={props.busy}
              onInput={(event) => setReason(event.currentTarget.value)}
            />
            <FormSelect
              id={`attention-suppression-duration-${props.detail.item.id}`}
              label={suppressionEnd().durationLabel}
              fieldBaseClass="block"
              labelClass="text-xs"
              selectClass="mt-1 w-auto"
              value={String(durationMs())}
              disabled={props.busy}
              onChange={(event) => setDurationMs(Number(event.currentTarget.value))}
            >
              <For each={SUPPRESSION_DURATIONS}>
                {(duration) => <option value={duration.value}>{duration.label}</option>}
              </For>
            </FormSelect>
            <div class="flex flex-wrap gap-2">
              <Button
                variant="warning"
                size="sm"
                class="min-h-11 sm:min-h-0"
                isLoading={props.busy}
                disabled={!reason().trim()}
                type="submit"
              >
                Suppress temporarily
              </Button>
              <Button
                variant="ghost"
                size="sm"
                class="min-h-11 sm:min-h-0"
                disabled={props.busy}
                onClick={() => setShowSuppression(false)}
              >
                Cancel
              </Button>
            </div>
          </form>
        </Show>
        <Show when={props.error}>
          <p role="alert" class="mt-3 text-xs leading-5 text-red-700 dark:text-red-300">
            {props.error}
          </p>
        </Show>
      </div>
    </DetailSection>
  );
}

function AttentionTimelineList(props: { timeline: AttentionItemDetail['timeline'] }) {
  // The open detail is read once per selection and its transitions never
  // change, so their ages read the shared clock.
  const now = useRelativeTimeNow();
  return (
    <ol class="space-y-3">
      <For each={props.timeline}>
        {(transition) => (
          <li class="border-l-2 border-border pl-3">
            <p class="text-xs font-medium text-base-content">
              {formatLabel(transition.from)} to {formatLabel(transition.to)}
            </p>
            <p class="mt-0.5 text-[11px] text-muted">
              {formatRelativeTime(transition.at, { compact: true, now: now() })} ·{' '}
              {formatLabel(transition.cause)}
            </p>
            <Show when={transition.reason}>
              {(reason) => <p class="mt-1 text-xs leading-5 text-muted">{reason()}</p>}
            </Show>
          </li>
        )}
      </For>
    </ol>
  );
}

/**
 * Patrol's durable decisions, offered where the operator already is. They act
 * on the Patrol finding that mirrors this alert: the alert lifecycle above is
 * reversible bookkeeping, while these teach Patrol what is normal here. An
 * alert with no Patrol finding attached has nothing for Patrol to remember,
 * so the section says that and points at alert thresholds instead of
 * offering buttons that would do nothing.
 */
function AttentionLastingDecisions(props: {
  item: AttentionItem;
  linkedFindings: UnifiedFinding[];
  subjectFindings: UnifiedFinding[];
  notice?: string;
  onNotice?: (message: string) => void;
  onFindingMutated?: (options: { advanceIfDirect: boolean; successLabel: string }) => Promise<void>;
  onOpenFindings?: (item: AttentionItem) => void;
  thresholdsHref: string;
}) {
  const [pending, setPending] = createSignal<PatrolLastingDecision | null>(null);
  const [note, setNote] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [localNotice, setLocalNotice] = createSignal('');
  const notice = () => (props.onNotice ? (props.notice ?? '') : localNotice());
  const setNotice = (message: string) => {
    if (props.onNotice) {
      props.onNotice(message);
    } else {
      setLocalNotice(message);
    }
  };
  const activeFinding = createMemo(() =>
    props.linkedFindings.find((finding) => finding.status === 'active' && !finding.dismissedReason),
  );
  const rememberedFinding = createMemo(() =>
    props.linkedFindings.find((finding) => Boolean(finding.dismissedReason)),
  );
  const cancel = () => {
    setPending(null);
    setNote('');
    setError('');
  };
  const choose = (decision: PatrolLastingDecision) => {
    setPending(decision);
    setNote('');
    setError('');
    setNotice('');
  };
  const confirm = async (event: SubmitEvent) => {
    event.preventDefault();
    const decision = pending();
    const finding = activeFinding();
    if (!decision || !finding || busy()) return;
    const reason = note().trim();
    if (decision.requiresReason && !reason) return;
    setBusy(true);
    setError('');
    try {
      const advanceIfDirect = isDirectPatrolFindingItem(props.item);
      if (decision.kind === 'resolve') {
        const resolved = await aiIntelligenceStore.resolveFinding(finding.id, reason || undefined);
        if (!resolved) throw new Error('Patrol could not resolve this finding.');
        await props.onFindingMutated?.({ advanceIfDirect, successLabel: 'Marked resolved' });
        setNotice(`${decision.label} saved. ${decision.explanation}`);
      } else if (decision.kind === 'create_rule') {
        await createSuppressionRuleFromFinding({
          resourceId: finding.resourceId,
          resourceName: finding.resourceName,
          category: finding.category,
          description: reason,
        });
        await aiIntelligenceStore.loadPatrolFindings();
        await props.onFindingMutated?.({ advanceIfDirect, successLabel: 'Rule created' });
        setNotice(
          `Rule created. Future ${finding.category} findings on ${finding.resourceName} are dismissed automatically.`,
        );
      } else {
        const saved = await aiIntelligenceStore.dismissFinding(
          finding.id,
          decision.kind,
          reason || undefined,
        );
        if (!saved) throw new Error('Patrol could not save this decision.');
        await props.onFindingMutated?.({
          advanceIfDirect,
          successLabel: `${decision.label} saved`,
        });
        setNotice(`${decision.label} saved. ${decision.explanation}`);
      }
      cancel();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'The decision could not be saved.');
    } finally {
      setBusy(false);
    }
  };
  const reopen = async (finding: UnifiedFinding) => {
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      const reopened = await aiIntelligenceStore.reopenFinding(finding.id);
      if (!reopened) throw new Error('Patrol could not reopen this finding.');
      await props.onFindingMutated?.({ advanceIfDirect: false, successLabel: 'Finding reopened' });
      setNotice('Finding reopened. Patrol will raise it again.');
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'The finding could not be reopened.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <DetailSection title="Lasting decisions">
      <div class="rounded-md border border-border-subtle p-3">
        <Show when={notice()}>
          {(message) => (
            <p
              role="status"
              class="mb-3 flex items-start gap-2 text-xs leading-5 text-emerald-800 dark:text-emerald-200"
            >
              <CheckCircleIcon class="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
              <span>{message()}</span>
            </p>
          )}
        </Show>
        <Show
          when={activeFinding()}
          fallback={
            <Show
              when={rememberedFinding()}
              fallback={
                <AttentionAlertOnlyGuidance
                  item={props.item}
                  subjectFindings={props.subjectFindings}
                  onOpenFindings={props.onOpenFindings}
                  thresholdsHref={props.thresholdsHref}
                />
              }
            >
              {(finding) => {
                const remembered = () => getPatrolRememberedDecisionPresentation(finding());
                return (
                  <div>
                    <p class="text-xs leading-5 text-base-content">
                      <span class="font-semibold">{remembered()?.headline}.</span>{' '}
                      {remembered()?.detail}
                    </p>
                    <p class="mt-1 text-xs leading-5 text-muted">
                      Patrol finding: {finding().title}
                      <Show when={finding().userNote}>{(value) => <> · Note: {value()}</>}</Show>
                    </p>
                    <Button
                      variant="secondary"
                      size="sm"
                      class="mt-2 min-h-11 sm:min-h-0"
                      isLoading={busy()}
                      onClick={() => void reopen(finding())}
                    >
                      Reopen finding
                    </Button>
                  </div>
                );
              }}
            </Show>
          }
        >
          {(finding) => (
            <>
              <p class="text-xs leading-5 text-muted">
                <Show
                  when={!isDirectPatrolFindingItem(props.item)}
                  fallback={
                    <>
                      Decide how Patrol should handle this finding going forward. Marking it
                      reviewed above only hides it temporarily.
                    </>
                  }
                >
                  Patrol also raised{' '}
                  <span class="font-medium text-base-content">{finding().title}</span> for this
                  resource. Decide once here and Patrol remembers it. The alert above keeps its own
                  lifecycle.
                </Show>
              </p>
              <ul class="mt-2 divide-y divide-border-subtle" aria-label="Lasting decisions">
                <For each={PATROL_LASTING_DECISIONS}>
                  {(decision) => (
                    <li class="flex flex-col gap-1 py-2 sm:flex-row sm:items-start sm:gap-3">
                      <Button
                        variant={decision.kind === 'expected_behavior' ? 'primary' : 'secondary'}
                        size="sm"
                        class="min-h-11 shrink-0 sm:min-h-0 sm:w-48"
                        disabled={busy()}
                        aria-pressed={pending()?.kind === decision.kind}
                        onClick={() => choose(decision)}
                      >
                        {decision.label}
                      </Button>
                      <p class="text-xs leading-5 text-muted sm:pt-1">{decision.explanation}</p>
                    </li>
                  )}
                </For>
              </ul>
              <Show when={pending()}>
                {(decision) => (
                  <form
                    class="mt-3 space-y-3 border-t border-border-subtle pt-3"
                    onSubmit={confirm}
                    aria-label={`Confirm ${decision().label}`}
                  >
                    <FormTextarea
                      id={`attention-lasting-note-${props.item.id}`}
                      label={
                        decision().requiresReason
                          ? 'Why this rule? Patrol shows the reason wherever the rule is listed.'
                          : 'Note for Patrol (optional). Patrol reads it on future checks.'
                      }
                      density="compact"
                      fieldBaseClass="block"
                      labelClass="text-xs"
                      textareaClass="mt-1 min-h-20"
                      value={note()}
                      maxlength={240}
                      required={decision().requiresReason}
                      disabled={busy()}
                      onInput={(event) => setNote(event.currentTarget.value)}
                    />
                    <div class="flex flex-wrap gap-2">
                      <Button
                        variant="primary"
                        size="sm"
                        class="min-h-11 sm:min-h-0"
                        type="submit"
                        isLoading={busy()}
                        disabled={decision().requiresReason && !note().trim()}
                      >
                        Confirm: {decision().label}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        class="min-h-11 sm:min-h-0"
                        disabled={busy()}
                        onClick={cancel}
                      >
                        Cancel
                      </Button>
                    </div>
                  </form>
                )}
              </Show>
            </>
          )}
        </Show>
        <Show when={error()}>
          <p role="alert" class="mt-3 text-xs leading-5 text-red-700 dark:text-red-300">
            {error()}
          </p>
        </Show>
        <ButtonLink
          href={PATROL_SUPPRESSION_RULES_PATH}
          variant="ghost"
          size="sm"
          class="mt-3 min-h-11"
        >
          Manage suppression rules
        </ButtonLink>
      </div>
    </DetailSection>
  );
}

// Findings on the same resource that do not restate this alert keep their own
// lasting decisions, so the guidance names them and opens them instead of
// saying Patrol has raised nothing.
function AttentionAlertOnlyGuidance(props: {
  item: AttentionItem;
  subjectFindings: UnifiedFinding[];
  onOpenFindings?: (item: AttentionItem) => void;
  thresholdsHref: string;
}) {
  const isPatrolFinding = () => isDirectPatrolFindingItem(props.item);
  return (
    <div>
      <Show
        when={!isPatrolFinding()}
        fallback={
          <>
            <p class="text-xs leading-5 text-muted">
              This Patrol finding is no longer active in Patrol&apos;s finding list.
              <Show when={props.subjectFindings.length > 0}>
                {' '}
                Patrol still has{' '}
                <span class="font-medium text-base-content">
                  {props.subjectFindings.length === 1
                    ? props.subjectFindings[0]?.title
                    : `${props.subjectFindings.length} other findings`}
                </span>{' '}
                open for this resource.
              </Show>
            </p>
            <Show when={props.onOpenFindings && props.subjectFindings.length > 0}>
              <div class="mt-2 flex flex-wrap gap-2">
                <Button
                  variant="ghost"
                  size="sm"
                  class="min-h-11 sm:min-h-0"
                  onClick={() => props.onOpenFindings?.(props.item)}
                >
                  Browse Patrol findings
                </Button>
              </div>
            </Show>
          </>
        }
      >
        <Show
          when={props.subjectFindings.length > 0}
          fallback={
            <p class="text-xs leading-5 text-muted">
              This is an alert and Patrol has not raised a finding about it, so there is nothing for
              Patrol to remember here. To change it for good, adjust when this alert fires or turn
              it off for {props.item.subjectResourceName} under alert thresholds.
            </p>
          }
        >
          <p class="text-xs leading-5 text-muted">
            <Show
              when={props.subjectFindings.length === 1}
              fallback={
                <>
                  Patrol also raised{' '}
                  <span class="font-medium text-base-content">
                    {props.subjectFindings.length} findings
                  </span>{' '}
                  for this resource and keeps them separate from this alert, so decide on them from
                  the findings.
                </>
              }
            >
              Patrol also raised{' '}
              <span class="font-medium text-base-content">{props.subjectFindings[0]?.title}</span>{' '}
              for this resource and keeps it separate from this alert, so decide on it from the
              finding.
            </Show>{' '}
            To change this alert for good, adjust when it fires or turn it off for{' '}
            {props.item.subjectResourceName} under alert thresholds.
          </p>
        </Show>
        <div class="mt-2 flex flex-wrap gap-2">
          <ButtonLink
            href={props.thresholdsHref}
            variant="secondary"
            size="sm"
            class="min-h-11 sm:min-h-0"
          >
            Adjust alert thresholds
          </ButtonLink>
          <Show when={props.onOpenFindings && props.subjectFindings.length > 0}>
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 sm:min-h-0"
              onClick={() => props.onOpenFindings?.(props.item)}
            >
              Browse Patrol findings for this resource
            </Button>
          </Show>
        </div>
      </Show>
    </div>
  );
}

function ActionVerificationMessage(props: { state: AttentionItem['verificationState'] }) {
  const message = () => {
    switch (props.state) {
      case 'pending':
        return 'The action is awaiting a decision, execution, or verification.';
      case 'succeeded':
        return 'The action postcondition was confirmed. This issue stays open until fresh health evidence confirms recovery.';
      case 'failed':
        return 'The action did not satisfy its postcondition. The issue remains open.';
      case 'unknown':
        return 'Pulse could not conclusively verify the action. The issue remains open.';
      default:
        return '';
    }
  };
  return (
    <Show when={message()}>
      {(value) => <p class="mt-2 text-xs font-medium leading-5 text-base-content">{value()}</p>}
    </Show>
  );
}

function attentionActionGuidance(item: AttentionItem, offer: AttentionActionOffer): string {
  if (!offer.actionId) {
    return 'This requires an explicit review and approval before Pulse sends anything.';
  }
  switch (item.verificationState) {
    case 'pending':
      return 'Open the existing review to continue the governed action.';
    case 'succeeded':
    case 'failed':
    case 'unknown':
      return 'Pulse recorded the action result below. Open the review for the full audit.';
    default:
      return 'Open the existing review to inspect the recorded decision.';
  }
}

function DetailSection(props: { title: string; children: import('solid-js').JSX.Element }) {
  return (
    <section>
      <h4 class="text-[11px] font-semibold uppercase tracking-wider text-muted">{props.title}</h4>
      <div class="mt-2">{props.children}</div>
    </section>
  );
}

function EvidenceObservation(props: { evidence: EvidenceEnvelope }) {
  // An evidence record's observation time is fixed, so its age reads the
  // shared clock while the detail stays open.
  const now = useRelativeTimeNow();
  return (
    <li class="rounded-md border border-border-subtle p-3">
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-xs font-semibold text-base-content">
          {formatProvider(props.evidence.source.provider)}
        </span>
        <MetadataBadge
          tone={props.evidence.completeness === 'complete' ? 'success' : 'warning'}
          size="xs"
          shape="rounded"
        >
          {formatLabel(props.evidence.completeness)}
        </MetadataBadge>
        <MetadataBadge
          tone={props.evidence.confidence === 'confirmed' ? 'info' : 'muted'}
          size="xs"
          shape="rounded"
        >
          {formatLabel(props.evidence.confidence)}
        </MetadataBadge>
      </div>
      <p class="mt-1 text-xs text-muted">
        {props.evidence.source.collector} · observed{' '}
        {formatRelativeTime(props.evidence.observedAt, { compact: true, now: now() })}
      </p>
      <Show when={props.evidence.reason?.message}>
        {(reason) => <p class="mt-1 text-xs leading-5 text-muted">{reason()}</p>}
      </Show>
    </li>
  );
}

function severityTone(item: AttentionItem): MetadataBadgeTone {
  switch (item.severity) {
    case 'critical':
      return 'danger';
    case 'warning':
      return 'warning';
    case 'info':
      return 'info';
    default:
      return 'muted';
  }
}

// movedClose marks a resolved item whose condition moved to another owner: it
// did not recover, so it must not wear the green "Resolved" badge.
function StateBadge(props: { item: AttentionItem; movedClose?: boolean }) {
  return (
    <MetadataBadge
      tone={props.movedClose ? 'info' : stateTone(props.item)}
      size="xs"
      shape="rounded"
      appearance="outline"
    >
      {props.movedClose ? 'Moved' : formatLabel(props.item.state)}
    </MetadataBadge>
  );
}

function EvidenceLabel(props: { item: AttentionItem; badge?: boolean; detail?: boolean }) {
  const presentation = () =>
    getPatrolAttentionEvidencePresentation(
      props.item.evidenceFreshness,
      props.item.evidenceCompleteness,
    );
  if (props.badge) {
    return (
      <MetadataBadge tone={presentation().tone} size="xs" shape="rounded">
        {presentation().detailLabel}
      </MetadataBadge>
    );
  }
  if (props.detail) return <span>{presentation().detailLabel}</span>;
  return <Show when={presentation().rowLabel}>{(label) => <span>{label()}</span>}</Show>;
}

function ProtectionLabel(props: { item: AttentionItem; badge?: boolean; detail?: boolean }) {
  const presentation = () =>
    getPatrolAttentionProtectionPresentation(props.item.protectionPosture?.state);
  if (props.badge) {
    return (
      <MetadataBadge tone={presentation().tone} size="xs" shape="rounded">
        {presentation().detailLabel}
      </MetadataBadge>
    );
  }
  if (props.detail) return <span>{presentation().detailLabel}</span>;
  return <Show when={presentation().rowLabel}>{(label) => <span>{label()}</span>}</Show>;
}

function ProtectionProviderMetadata(props: {
  provider: NonNullable<AttentionItem['protectionPosture']>['providerStates'][number];
}) {
  const labels = () => getPatrolProtectionProviderLabels(props.provider);
  return (
    <span class="text-muted">
      {' · '}
      <span>{labels().job}</span>
      {' · '}
      <span>{labels().history}</span>
    </span>
  );
}

function stateTone(item: AttentionItem): MetadataBadgeTone {
  switch (item.state) {
    case 'resolved':
      return 'success';
    case 'acknowledged':
      return 'info';
    case 'suppressed':
      return 'muted';
    case 'stale':
    case 'unknown':
      return 'warning';
    default:
      return item.severity === 'critical' ? 'danger' : 'warning';
  }
}

function formatLabel(value: string): string {
  const normalized = value.trim().replace(/[_-]+/g, ' ');
  return normalized ? normalized.charAt(0).toUpperCase() + normalized.slice(1) : 'Unknown';
}

function formatProvider(value: string): string {
  switch (value.trim().toLowerCase()) {
    case 'pbs':
      return 'Proxmox Backup Server';
    case 'pve':
      return 'Proxmox VE';
    default:
      return formatLabel(value);
  }
}
