import { focusIfLost } from '@/utils/focusIfLost';
import { Show, createEffect, createMemo, createSignal } from 'solid-js';
import { useLocation, useNavigate, useSearchParams } from '@solidjs/router';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import EyeIcon from 'lucide-solid/icons/eye';
import RefreshCwIcon from 'lucide-solid/icons/refresh-cw';
import { getPatrolAutonomySettings } from '@/api/patrol';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button, ButtonLink } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { PATROL_AUTONOMY_FEATURE_KEY } from '@/features/patrol/patrolAutonomyAvailability';
import { PATROL_PATH } from '@/routing/resourceLinks';
import { actionInboxStore } from '@/stores/actionInbox';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { hasFeature } from '@/stores/license';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanApproveActions,
  sessionCanDiscoverNodes,
} from '@/stores/sessionSettingsCapabilities';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { Subtabs } from '@/components/shared/Subtabs';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import {
  ACTION_REVIEW_QUERY_PARAM,
  buildActionsViewPath,
  parseActionReviewId,
  parseActionsView,
} from '@/features/actions/actionRouting';
import {
  formatActionName,
  getActionOriginLabel,
  getActionAuditStatePresentation,
  getActionResourcePresentation,
  getActionsWatchOnlyEmptyState,
  sortOpenActionsForReview,
} from '@/features/actions/actionPresentation';
import type {
  ActionAuditRecord,
  ActionAuditState,
  ActionDetailResponse,
  ActionInboxView,
} from '@/types/actionAudit';
import { formatAbsoluteTime, formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

const formatActionAbsoluteTime = (value: string): string => {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed > 0 ? formatAbsoluteTime(parsed) : '';
};

const getInboxViewForState = (state: ActionAuditState): ActionInboxView =>
  state === 'rejected' || state === 'expired' || state === 'completed' || state === 'failed'
    ? 'settled'
    : 'pending';

// The Actions section of the Alerts page, which draws the heading and the
// sections beside it. `/actions` stays the address for every link to an action.
export function Actions() {
  const location = useLocation();
  const [, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const view = createMemo<ActionInboxView>(() => parseActionsView(location.pathname));
  const setView = (next: ActionInboxView, options: { replace?: boolean } = {}) => {
    if (view() === next) return;
    // The views switch in place, so navigation must not scroll to the top.
    navigate(`${buildActionsViewPath(next)}${location.search}`, { ...options, scroll: false });
  };
  const [selected, setSelected] = createSignal<ActionDetailResponse | null>(null);
  const [detailError, setDetailError] = createSignal('');
  const [actions, setActions] = createSignal<ActionAuditRecord[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [loadError, setLoadError] = createSignal('');
  const [readOnly, setReadOnly] = createSignal(false);
  const [patrolWatchOnly, setPatrolWatchOnly] = createSignal(false);
  const canReviewActions = createMemo(() => sessionCanApproveActions());
  const canReadPatrolAutonomy = createMemo(() => canReviewActions() && sessionCanDiscoverNodes());
  let listRequestGeneration = 0;
  let detailRequestGeneration = 0;
  let patrolAutonomyGeneration = 0;

  // The Open tab is where users land wondering why nothing is queued. When
  // Patrol runs Watch only it never proposes fixes, so the calm state must say
  // that instead of implying actions will eventually show up on their own.
  // Only query /api/ai/patrol/autonomy when the session carries admin
  // settings:write authority so viewer/scoped sessions do not trigger 403s.
  createEffect(() => {
    const generation = ++patrolAutonomyGeneration;
    if (!canReadPatrolAutonomy()) {
      setPatrolWatchOnly(false);
      return;
    }
    void getPatrolAutonomySettings()
      .then((settings) => {
        if (generation !== patrolAutonomyGeneration) return;
        setPatrolWatchOnly(settings.effective_autonomy_level === 'monitor');
      })
      .catch(() => {});
  });

  const watchOnlyGuidance = createMemo(() =>
    getActionsWatchOnlyEmptyState({
      aiEnabled: aiAvailabilityStore.enabled === true,
      patrolWatchOnly: patrolWatchOnly(),
      patrolModesUnlocked: hasFeature(PATROL_AUTONOMY_FEATURE_KEY),
      commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
      upgradePromptsHidden: presentationPolicyHidesCommercialSurfaces(),
      upgradeDestination: getUpgradeActionDestination('ai_autofix'),
    }),
  );

  let refreshButton: HTMLButtonElement | undefined;
  let reviewedActionId: string | undefined;
  // A settled action leaves the open list, so the review returns to the first
  // action still there, or to the list's own controls when none is.
  const reviewButton = (actionId?: string) => {
    const rows = [...document.querySelectorAll<HTMLElement>('[data-action-review]')];
    return rows.find((row) => row.dataset.actionReview === actionId) ?? rows[0] ?? refreshButton;
  };

  const loadActions = async () => {
    const generation = ++listRequestGeneration;
    if (!canReviewActions()) {
      setActions([]);
      setReadOnly(false);
      setLoadError('');
      setLoading(false);
      return;
    }
    const requestedView = view();
    setLoading(true);
    setLoadError('');
    try {
      const response = await ResourceActionsAPI.listActions(requestedView);
      if (generation !== listRequestGeneration) return;
      // A new list replaces every row, including the one in use.
      const focusedRow = (document.activeElement as HTMLElement | null)?.dataset.actionReview;
      setActions(response.actions);
      if (focusedRow) focusIfLost(() => reviewButton(focusedRow));
      setReadOnly(response.readOnly === true);
    } catch (cause) {
      if (generation !== listRequestGeneration) return;
      setActions([]);
      setReadOnly(false);
      setLoadError(cause instanceof Error ? cause.message : 'The action store is unavailable.');
    } finally {
      if (generation === listRequestGeneration) setLoading(false);
    }
  };

  const queueSummary = createMemo(() => {
    const count = actions().length;
    if (view() === 'settled') {
      return `${count} recorded ${count === 1 ? 'outcome' : 'outcomes'}`;
    }
    const approvals = actions().filter((action) => action.state === 'pending_approval').length;
    const base = `${count} open ${count === 1 ? 'action' : 'actions'}`;
    return approvals > 0
      ? `${base} · ${approvals} ${approvals === 1 ? 'awaits' : 'await'} approval`
      : base;
  });

  const displayedActions = createMemo(() =>
    view() === 'pending' ? sortOpenActionsForReview(actions()) : actions(),
  );
  // Only subscribe to the shared relative-time clock while action rows are
  // visible so calm/empty views hold no interval reader.
  const readNow = createMemo<() => number | undefined>(() =>
    actions().length > 0 ? useRelativeTimeNow() : () => undefined,
  );

  const openActionById = async (actionId: string, generation: number) => {
    try {
      const detail = await ResourceActionsAPI.getAction(actionId);
      if (
        generation !== detailRequestGeneration ||
        parseActionReviewId(location.search) !== actionId
      )
        return;
      if (detail.audit.id !== actionId) {
        setDetailError('Action details did not match the selected action. Open it again.');
        return;
      }
      setSelected(detail);
      reviewedActionId = actionId;
      setView(getInboxViewForState(detail.audit.state), { replace: true });
    } catch (cause) {
      if (
        generation !== detailRequestGeneration ||
        parseActionReviewId(location.search) !== actionId
      )
        return;
      setDetailError(cause instanceof Error ? cause.message : 'Action details are unavailable.');
    }
  };

  // The review has its own place in the browser history, so Back closes it and
  // leaves the list. A review opened from a link has no list behind it.
  let openedFromList = false;
  const openAction = (record: ActionAuditRecord) => {
    setSearchParams({ [ACTION_REVIEW_QUERY_PARAM]: record.id }, { replace: openedFromList });
    openedFromList = true;
  };

  const closeAction = () => {
    ++detailRequestGeneration;
    setSelected(null);
    setDetailError('');
    if (openedFromList) {
      openedFromList = false;
      navigate(-1);
      return;
    }
    setSearchParams({ [ACTION_REVIEW_QUERY_PARAM]: null }, { replace: true });
  };

  createEffect(() => {
    view();
    canReviewActions();
    void loadActions();
  });

  createEffect(() => {
    const actionId = parseActionReviewId(location.search);
    const generation = ++detailRequestGeneration;
    setSelected(null);
    setDetailError('');
    if (!actionId) openedFromList = false;
    if (!canReviewActions()) return;
    if (actionId) void openActionById(actionId, generation);
  });

  return (
    <div class="space-y-6">
      <Show when={canReviewActions()}>
        <Subtabs
          value={view()}
          onChange={(nextView) => setView(nextView as ActionInboxView)}
          tabs={[
            { value: 'pending', label: 'Open' },
            { value: 'settled', label: 'History' },
          ]}
          ariaLabel="Action views"
          trailing={
            <div class="flex items-center gap-2">
              {/* On a phone this line would push History out of view, and the
                  sections above already show how many await approval. */}
              <Show when={!loading() && actions().length > 0}>
                <span class="hidden text-xs text-muted sm:inline">{queueSummary()}</span>
              </Show>
              <Button
                variant="ghost"
                size="sm"
                aria-label="Refresh actions"
                ref={refreshButton}
                onClick={async () => {
                  await loadActions();
                  focusIfLost(() => refreshButton);
                }}
                disabled={loading()}
                aria-busy={loading()}
              >
                <RefreshCwIcon
                  class={`h-4 w-4 sm:mr-2 ${loading() ? 'motion-safe:animate-spin' : ''}`}
                  aria-hidden="true"
                />
                <span class="hidden sm:inline">Refresh</span>
              </Button>
            </div>
          }
        />
      </Show>

      <Show when={!canReviewActions()}>
        <div
          data-testid="actions-access-restricted"
          class="rounded-md border border-dashed border-border bg-surface p-6 text-center"
        >
          <h2 class="text-lg font-semibold text-base-content">
            Action review requires approval access
          </h2>
          <p class="mx-auto mt-2 max-w-xl text-sm text-muted">
            Your current session does not have permission to view or review governed actions. Sign
            in with an administrator account or a role or token granted action approval access.
          </p>
        </div>
      </Show>

      <Show when={readOnly()}>
        <div class="flex items-center gap-2 rounded-md border border-border-subtle px-3 py-2 text-xs text-muted">
          <EyeIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
          <span>
            <strong class="font-medium text-base-content">Read-only demo data.</strong> You can
            inspect plans, policy evidence, and recorded outcomes.
          </span>
        </div>
      </Show>

      <Show when={detailError()}>
        <div
          role="alert"
          class="rounded-sm border border-amber-300 bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
        >
          {detailError()}
        </div>
      </Show>
      <Show when={loadError()}>
        <div
          role="alert"
          class="rounded-lg border border-red-300 bg-red-50 p-4 text-sm text-red-800 dark:bg-red-950/40 dark:text-red-200"
        >
          <p class="font-medium">Actions could not be loaded.</p>
          <p class="mt-1">{loadError()}</p>
          <Button class="mt-3" onClick={() => void loadActions()}>
            Try again
          </Button>
        </div>
      </Show>
      <Show when={canReviewActions() && loading() && !loadError() && actions().length === 0}>
        <div
          role="status"
          data-testid="actions-loading-state"
          class="rounded-md border border-border bg-surface p-6 text-center text-sm text-muted"
        >
          {view() === 'pending' ? 'Loading open actions…' : 'Loading action history…'}
        </div>
      </Show>
      <Show when={canReviewActions() && !loading() && !loadError() && actions().length === 0}>
        <div
          data-testid="actions-calm-state"
          class="rounded-md border border-dashed border-border bg-surface p-6 text-center"
        >
          <h2 class="text-lg font-medium text-heading">
            {view() === 'pending' ? 'No actions need attention' : 'No action history yet'}
          </h2>
          <Show
            when={view() === 'pending' ? watchOnlyGuidance() : undefined}
            keyed
            fallback={
              <p class="mt-2 text-sm text-muted">
                {view() === 'pending'
                  ? 'Pulse will place proposed or in-progress changes here for review.'
                  : 'Completed, rejected, expired, and failed actions will appear here.'}
              </p>
            }
          >
            {(guidance) => (
              <>
                <p class="mx-auto mt-2 max-w-xl text-sm text-muted">{guidance.body}</p>
                <Show when={guidance.kind === 'switch'}>
                  <ButtonLink href={PATROL_PATH} variant="primary" size="sm" class="mt-4">
                    {guidance.actionLabel}
                  </ButtonLink>
                </Show>
                <Show when={guidance.kind === 'upgrade' ? guidance.destination : undefined} keyed>
                  {(destination) => (
                    <div class="mt-4 flex justify-center">
                      <UpgradeButtonLink
                        destination={destination}
                        size="sm"
                        mobileFullWidth={false}
                      >
                        {guidance.actionLabel}
                      </UpgradeButtonLink>
                    </div>
                  )}
                </Show>
              </>
            )}
          </Show>
        </div>
      </Show>
      <Show when={actions().length > 0}>
        <Card padding="none" class="overflow-hidden" data-testid="actions-queue">
          <div
            role="list"
            class="divide-y divide-border-subtle"
            aria-label={view() === 'pending' ? 'Open actions' : 'Action history'}
          >
            <PlatformWindowedList
              items={displayedActions}
              estimatedItemHeight={92}
              enableThreshold={36}
              windowSize={48}
            >
              {(action) => {
                const state = () => getActionAuditStatePresentation(action);
                const resource = () =>
                  getActionResourcePresentation(action.request.resourceId, action.resource);
                const title = () => formatActionName(action.request.capabilityName);
                const originLabel = () => getActionOriginLabel(action.origin);
                const updatedRelative = () =>
                  formatRelativeTime(action.updatedAt, { now: readNow()() });
                const updatedAbsolute = () => formatActionAbsoluteTime(action.updatedAt);
                return (
                  <div role="listitem">
                    <button
                      type="button"
                      data-action-review={action.id}
                      class={`group w-full border-l-2 px-3 py-3 text-left transition-colors hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:px-4 ${state().accentClass}`}
                      onClick={() => openAction(action)}
                    >
                      <div class="flex items-center gap-3">
                        <div class="min-w-0 flex-1">
                          <div class="flex flex-col gap-1 sm:flex-row sm:flex-wrap sm:items-center sm:gap-2">
                            <div class="flex flex-wrap items-center gap-1.5">
                              <MetadataBadge
                                tone={state().tone}
                                size="xs"
                                shape="rounded"
                                appearance="outline"
                              >
                                {state().label}
                              </MetadataBadge>
                              <Show when={originLabel()}>
                                {(label) => (
                                  <MetadataBadge tone="info" size="xs" shape="rounded">
                                    {label()}
                                  </MetadataBadge>
                                )}
                              </Show>
                            </div>
                            <span class="text-sm font-semibold text-base-content sm:truncate">
                              {title()}
                            </span>
                          </div>
                          <div
                            class="mt-1 flex min-w-0 items-center gap-1.5 text-xs text-muted"
                            title={action.request.resourceId}
                          >
                            {/* The name says what the action touches, so it keeps its
                                width and only the type, with its separator, gives way. */}
                            <span class="flex min-w-0 items-center gap-1.5">
                              <span class="max-w-full shrink-0 truncate">{resource().label}</span>
                              <Show when={resource().detail}>
                                <span class="hidden min-w-0 flex-1 truncate sm:inline">
                                  <span class="mr-1.5" aria-hidden="true">
                                    ·
                                  </span>
                                  <span class="font-mono text-[11px]">{resource().detail}</span>
                                </span>
                              </Show>
                            </span>
                            <Show when={updatedRelative()}>
                              {(relative) => (
                                <>
                                  <span aria-hidden="true">·</span>
                                  <time
                                    class="shrink-0"
                                    dateTime={action.updatedAt}
                                    title={updatedAbsolute() || undefined}
                                  >
                                    {relative()}
                                  </time>
                                </>
                              )}
                            </Show>
                          </div>
                          <p class="mt-1.5 line-clamp-3 text-sm text-muted sm:line-clamp-1">
                            {action.request.reason}
                          </p>
                        </div>
                        <span class="inline-flex shrink-0 items-center gap-1 rounded-sm border border-border px-2 py-1 text-xs font-medium text-muted transition-colors group-hover:bg-surface group-hover:text-base-content">
                          <span class="max-sm:sr-only">Review</span>
                          <ChevronRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
                        </span>
                      </div>
                    </button>
                  </div>
                );
              }}
            </PlatformWindowedList>
          </div>
        </Card>
      </Show>
      <ActionReviewDialog
        detail={selected()}
        showResourceLink
        onClose={closeAction}
        returnFocus={() => reviewButton(reviewedActionId)}
        onChanged={async (detail) => {
          // A read or mutation started in an earlier review must not replace
          // the action currently selected by the URL (or reopen a closed one).
          if (
            selected()?.audit.id !== detail.audit.id ||
            parseActionReviewId(location.search) !== detail.audit.id
          )
            return;
          setSelected(detail);
          // The waiting count sits beside this section, so a decision updates it now.
          void actionInboxStore.loadPendingActionCount();
          const nextView = getInboxViewForState(detail.audit.state);
          if (view() === nextView) await loadActions();
          else setView(nextView, { replace: true }); // the view effect loads the new list once
        }}
      />
    </div>
  );
}

export default Actions;
