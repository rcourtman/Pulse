import { A, useLocation, useNavigate } from '@solidjs/router';
import { createEffect, createMemo, createSignal, onCleanup, Show } from 'solid-js';
import {
  buildPatrolWorkspacePath,
  parsePatrolWorkspaceView,
  PATROL_WORKSPACE_VIEWS,
  type PatrolWorkspaceView,
} from './patrolWorkspaceRouting';
import ArrowLeftIcon from 'lucide-solid/icons/arrow-left';
import ArrowRightIcon from 'lucide-solid/icons/arrow-right';
import { FindingsPanel } from '@/components/AI/FindingsPanel';
import { ApprovalBanner } from '@/components/patrol';
import { Button } from '@/components/shared/Button';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { actionInboxStore } from '@/stores/actionInbox';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import { patrolIsOffered } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { usePatrolIntelligenceState } from './usePatrolIntelligenceState';
import { PatrolIntelligenceHeader } from './PatrolIntelligenceHeader';
import { PatrolIntroduction } from './PatrolIntroduction';
import { PatrolCard } from './PatrolCard';
import { PatrolPageHeader } from './PatrolPageHeader';
import { PatrolHandledPanel, PatrolLogPanel } from './PatrolLogPanel';
import { patrolFindingHandoffs } from './patrolFindingHandoffs';
import { PatrolChecksPanel } from './PatrolChecksPanel';
import { PatrolMorePanel } from './PatrolMorePanel';
import { PatrolRoundsPanel } from './PatrolRoundsPanel';
import { sessionCanManagePatrolSettings } from './patrolSessionAccess';
import { PatrolIntelligenceBanners } from './PatrolIntelligenceBanners';
import { PatrolIntelligenceWorkspace } from './PatrolIntelligenceWorkspace';
import { PatrolAttentionWorkbench } from './PatrolAttentionWorkbench';
import { PatrolObjectivesPanel } from './PatrolObjectivesPanel';
import { PatrolRecentWorkPanel } from './PatrolRecentWorkPanel';
import { PatrolUpdatesPanel } from './PatrolUpdatesPanel';
import { PatrolWeeklyDigestCard } from './PatrolWeeklyDigestCard';
import { PatrolSuppressionRules } from './PatrolSuppressionRules';
import type { AttentionItem } from '@/api/patrolAttention';
import { rescueFocus } from '@/utils/focusRescue';
import { parsePatrolAttentionItemId } from '@/routing/resourceLinks';
import { patrolAttentionStore } from '@/stores/patrolAttention';
import { resolvePatrolCheckReadinessState } from './patrolControlPresentation';

const HISTORY_ROW =
  'flex min-h-11 w-full items-center gap-2 px-3 py-2 text-left text-sm font-medium text-base-content hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:px-4';

interface FindingResourceScope {
  id: string;
  name: string;
}

export function PatrolIntelligenceSurface() {
  const state = usePatrolIntelligenceState();
  const location = useLocation();
  const navigate = useNavigate();
  const activeView = createMemo(() => parsePatrolWorkspaceView(location.pathname));
  const [findingsOpen, setFindingsOpen] = createSignal(false);
  const [findingResourceScope, setFindingResourceScope] = createSignal<FindingResourceScope>();
  const workspaceTabs: Partial<Record<PatrolWorkspaceView, HTMLButtonElement>> = {};
  let findingsPanel: HTMLElement | undefined;
  let setupPanel: HTMLElement | undefined;
  let backButton: HTMLButtonElement | undefined;
  let reviewStart: HTMLAnchorElement | undefined;
  const [longActivity, setLongActivity] = createSignal(true);
  // Measure only the records above Review. Opening findings or scrolling the
  // page must not cause the shortcut to appear or disappear.
  const observeActivity = (records: HTMLDivElement) => {
    if (typeof ResizeObserver === 'undefined') return;
    const measure = () => setLongActivity(records.clientHeight > window.innerHeight / 2);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(records);
    observer.observe(document.documentElement);
    onCleanup(() => observer.disconnect());
  };
  // The Inbox holds Patrol's own findings. Alerts keep their page, and their
  // Patrol review opens here on request or from an `?attention=` link.
  const [alertReviewOpen, setAlertReviewOpen] = createSignal(false);
  const activeAlertCount = createMemo(() => patrolAttentionStore.summary()?.activeCount);
  createEffect(() => {
    if (parsePatrolAttentionItemId(location.search)) setAlertReviewOpen(true);
  });
  createEffect(() => {
    if (activeView() !== 'inbox') return;
    // A check picked from history in Activity must not replace the open findings.
    state.setSelectedRun(null);
    state.setActiveTab('findings');
    state.setFindingsFilterOverride(undefined);
  });
  // Patrol's rounds and instructions work without AI. Everything about AI stays
  // out of the way until there is one, or somebody asks for it.
  const [connectingAI, setConnectingAI] = createSignal(location.hash === '#connect-ai');
  const hasAI = createMemo(() => aiAvailabilityStore.enabled === true);
  // Where Patrol needs AI, setting that up is what its page is for.
  const needsAI = createMemo(
    () =>
      aiAvailabilityStore.enabled === false && !patrolIsOffered() && !patrolRoundsStore.rounds(),
  );
  const showsAI = createMemo(() => hasAI() || connectingAI() || needsAI());
  const canOfferAI = createMemo(
    () => aiAvailabilityStore.enabled === false && sessionCanManagePatrolSettings(),
  );
  const findingHandoffs = patrolFindingHandoffs(state);
  // Setup in progress stays on screen until it is finished, though the answer
  // to whether it is still needed changes on the way.
  const [settingUp, setSettingUp] = createSignal(false);
  const showsSetup = createMemo(
    () => showsAI() && (!hasAI() || state.shouldShowPatrolSetupOnly() || settingUp()),
  );
  const closeAlertReview = () => {
    setAlertReviewOpen(false);
    void patrolAttentionStore.select(null);
    window.history.replaceState(window.history.state, '', buildPatrolWorkspacePath('inbox'));
    // The router's copy of a link's query outlives the direct write above.
    if (location.search) {
      navigate(buildPatrolWorkspacePath('inbox'), { replace: true, scroll: false });
    }
  };
  // Views switch in place, so navigation must not scroll to the top.
  // `?attention=` is Inbox-only state that the attention workbench writes
  // straight to history, so the router's copy of the query can be stale. The
  // Inbox query is taken from the real address when leaving the Inbox and
  // restored on return: a selection survives a look at Activity, and a closed
  // one cannot come back.
  let inboxSearch = '';
  const activateView = (view: PatrolWorkspaceView, focus = false) => {
    if (activeView() !== view) {
      if (activeView() === 'inbox') inboxSearch = window.location.search;
      const search = view === 'inbox' ? inboxSearch : '';
      navigate(`${buildPatrolWorkspacePath(view)}${search}`, { scroll: false });
    }
    if (focus) queueMicrotask(() => workspaceTabs[view]?.focus());
  };
  // Give the handoff an immediate target, then align it after the two panels
  // above it finish each initial read (including errors). Their loading
  // placeholders are much shorter than their contents, especially on phones.
  // This is one navigation, not scroll-following: subsequent user input or a
  // view change cancels it, and background refreshes cannot restart it.
  const [pendingActivityFocus, setPendingActivityFocus] = createSignal<'review' | 'findings'>();
  const activityFocusTarget = () =>
    pendingActivityFocus() === 'review' ? reviewStart : findingsPanel;
  const [digestLoaded, setDigestLoaded] = createSignal(false);
  const [recentWorkLoaded, setRecentWorkLoaded] = createSignal(false);
  createEffect(() => {
    if (activeView() === 'activity') return;
    setPendingActivityFocus(undefined);
    setDigestLoaded(false);
    setRecentWorkLoaded(false);
  });
  createEffect(() => {
    if (activeView() !== 'activity' || !pendingActivityFocus()) return;
    queueMicrotask(() => {
      if (!pendingActivityFocus()) return;
      const target = activityFocusTarget();
      target?.scrollIntoView?.({ block: 'start' });
      target?.focus({ preventScroll: true });
    });
    const cancel = () => setPendingActivityFocus(undefined);
    const events = ['pointerdown', 'touchstart', 'wheel', 'keydown'] as const;
    for (const event of events)
      document.addEventListener(event, cancel, { capture: true, passive: true });
    onCleanup(() => {
      for (const event of events) document.removeEventListener(event, cancel, true);
    });
  });
  createEffect(() => {
    const digestReady = !showsAI() || digestLoaded();
    const recentWorkReady = recentWorkLoaded();
    if (
      activeView() !== 'activity' ||
      !pendingActivityFocus() ||
      (!digestReady && !recentWorkReady)
    )
      return;
    const frame = requestAnimationFrame(() => {
      activityFocusTarget()?.scrollIntoView?.({ block: 'start' });
      if (digestReady && recentWorkReady) setPendingActivityFocus(undefined);
    });
    onCleanup(() => cancelAnimationFrame(frame));
  });
  const handleWorkspaceKeyDown = (event: KeyboardEvent, currentView: PatrolWorkspaceView) => {
    const currentIndex = PATROL_WORKSPACE_VIEWS.indexOf(currentView);
    const requestedIndex =
      event.key === 'ArrowRight'
        ? (currentIndex + 1) % PATROL_WORKSPACE_VIEWS.length
        : event.key === 'ArrowLeft'
          ? (currentIndex - 1 + PATROL_WORKSPACE_VIEWS.length) % PATROL_WORKSPACE_VIEWS.length
          : event.key === 'Home'
            ? 0
            : event.key === 'End'
              ? PATROL_WORKSPACE_VIEWS.length - 1
              : -1;
    if (requestedIndex < 0) return;
    event.preventDefault();
    activateView(PATROL_WORKSPACE_VIEWS[requestedIndex], true);
  };
  const patrolCheckState = createMemo(() => {
    const status = state.patrolStatus?.();
    const latestRun = state.patrolRunHistory?.value?.()?.[0] ?? null;
    return resolvePatrolCheckReadinessState({
      patrolEnabled: state.patrolEnabledLocal(),
      setupRequired: state.shouldShowPatrolSetupOnly(),
      checking:
        Boolean(state.isTriggeringPatrol?.()) ||
        Boolean(state.manualRunRequested?.()) ||
        Boolean(state.patrolStream?.isStreaming?.()) ||
        Boolean(status?.running),
      latestRun,
      patrolStatus: status,
    });
  });

  const openFindings = (item: AttentionItem) => {
    state.setActiveTab('findings');
    state.setSelectedRun(null);
    state.setFindingsFilterOverride('active');
    setFindingResourceScope({
      id: item.subjectResourceId,
      name: item.subjectResourceName || item.subjectResourceId,
    });
    setFindingsOpen(true);
    setPendingActivityFocus('findings');
    activateView('activity');
  };

  return (
    <div ref={rescueFocus} class="space-y-3">
      <PatrolPageHeader />
      <div role="tablist" aria-label="Patrol workspace" class="flex gap-1 border-b border-border">
        {PATROL_WORKSPACE_VIEWS.map((view) => (
          <button
            ref={(element) => {
              workspaceTabs[view] = element;
            }}
            type="button"
            id={`patrol-${view}-tab`}
            role="tab"
            aria-selected={activeView() === view}
            aria-controls={`patrol-${view}-panel`}
            tabindex={activeView() === view ? 0 : -1}
            class={`relative min-h-11 rounded-t-md px-4 py-2 text-sm font-medium focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 ${
              activeView() === view
                ? 'bg-surface text-base-content after:absolute after:inset-x-2 after:-bottom-px after:h-0.5 after:bg-blue-600'
                : 'text-muted hover:bg-surface-hover hover:text-base-content'
            }`}
            onClick={() => activateView(view)}
            onKeyDown={(event) => handleWorkspaceKeyDown(event, view)}
          >
            {view === 'inbox'
              ? 'Overview'
              : view === 'protection'
                ? 'Your instructions'
                : 'Activity'}
          </button>
        ))}
      </div>

      <Show when={activeView() === 'inbox'}>
        <div
          id="patrol-inbox-panel"
          role="tabpanel"
          aria-labelledby="patrol-inbox-tab"
          class="space-y-3"
        >
          <Show
            when={alertReviewOpen()}
            fallback={
              <>
                <PatrolIntroduction onOpenInstructions={() => activateView('protection', true)} />
                <ApprovalBanner />
                <PatrolRoundsPanel
                  showsSetup={showsSetup()}
                  review={(finding) => (
                    <FindingsPanel
                      reviewOnly
                      findingsSource="patrol"
                      filterFindingIds={[finding.id]}
                      autonomyLevel={state.autonomyLevel()}
                      {...findingHandoffs}
                    />
                  )}
                />
                <Show when={showsSetup()}>
                  <section
                    ref={setupPanel}
                    tabindex="-1"
                    aria-label="Patrol setup"
                    class="space-y-3 rounded-lg border border-border bg-surface p-4 sm:space-y-4 sm:p-5"
                  >
                    <PatrolIntelligenceWorkspace
                      setupOnly
                      state={state}
                      onSetupActive={setSettingUp}
                    />
                  </section>
                </Show>
                <Show when={showsAI() && hasAI()}>
                  <PatrolIntelligenceHeader state={state} />
                  <PatrolIntelligenceBanners state={state} />
                </Show>
                <PatrolChecksPanel />
                <PatrolHandledPanel />
                <PatrolMorePanel
                  offersAI={!showsAI() && canOfferAI()}
                  onConnectAI={() => {
                    setConnectingAI(true);
                    queueMicrotask(() => setupPanel?.focus());
                  }}
                  alerts={showsAI() ? (activeAlertCount() ?? 0) : 0}
                  onReviewAlerts={() => {
                    setAlertReviewOpen(true);
                    queueMicrotask(() => backButton?.focus());
                  }}
                />
              </>
            }
          >
            <Button
              ref={backButton}
              variant="ghost"
              size="sm"
              class="gap-1.5"
              onClick={closeAlertReview}
            >
              <ArrowLeftIcon class="h-4 w-4" aria-hidden="true" />
              Back to Patrol findings
            </Button>
            <PatrolAttentionWorkbench
              autonomyLevel={state.autonomyLevel()}
              autonomyLocked={state.autoFixLocked()}
              pendingActionCount={actionInboxStore.pendingActionCount}
              patrolCheckState={patrolCheckState()}
              onOpenFindings={openFindings}
              findings={() => aiIntelligenceStore.patrolFindings}
            />
          </Show>
        </div>
      </Show>

      <Show when={activeView() === 'protection'}>
        <div
          id="patrol-protection-panel"
          role="tabpanel"
          aria-labelledby="patrol-protection-tab"
          class="space-y-4"
        >
          <PatrolUpdatesPanel />
          <PatrolObjectivesPanel />
        </div>
      </Show>

      <Show when={activeView() === 'activity'}>
        <div
          id="patrol-activity-panel"
          role="tabpanel"
          aria-labelledby="patrol-activity-tab"
          class="space-y-4 lg:space-y-5"
        >
          <Show when={longActivity()}>
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 gap-1.5 sm:min-h-0"
              onClick={() => setPendingActivityFocus('review')}
            >
              <ArrowRightIcon class="h-4 w-4 rotate-90" aria-hidden="true" />
              <span class="sr-only">Jump to </span>Approvals, findings, history and rules
            </Button>
          </Show>

          <div ref={observeActivity} class="space-y-4 empty:hidden lg:space-y-5">
            <PatrolLogPanel />

            <Show when={showsAI()}>
              <PatrolWeeklyDigestCard
                effectiveAutonomyMode={
                  state.autoFixLocked?.() ? 'monitor' : state.autonomyLevel?.()
                }
                onInitialLoad={() => setDigestLoaded(true)}
              />
            </Show>

            <PatrolRecentWorkPanel onInitialLoad={() => setRecentWorkLoaded(true)} />
          </div>

          <PatrolCard id="patrol-continuity-title" title="Review and history">
            <div class="divide-y divide-border">
              <A ref={reviewStart} href="/actions" class={`${HISTORY_ROW} scroll-mt-14`}>
                Actions and approvals
                <Show when={actionInboxStore.pendingActionCount > 0}>
                  <MetadataBadge
                    tone="warning"
                    size="xs"
                    shape="rounded"
                    aria-label={`${actionInboxStore.pendingActionCount} ${actionInboxStore.pendingActionCount === 1 ? 'operation needs' : 'operations need'} review`}
                  >
                    {actionInboxStore.pendingActionCount} waiting
                  </MetadataBadge>
                </Show>
                <ArrowRightIcon class="ml-auto h-4 w-4 shrink-0 text-muted" aria-hidden="true" />
              </A>
              <button
                type="button"
                id="patrol-findings-toggle"
                class={HISTORY_ROW}
                aria-expanded={findingsOpen()}
                aria-controls="patrol-operational-records"
                onClick={() => {
                  setFindingResourceScope(undefined);
                  setFindingsOpen((open) => !open);
                  setPendingActivityFocus(findingsOpen() ? 'findings' : undefined);
                }}
              >
                Everything Patrol found
                <ArrowRightIcon
                  class={`ml-auto h-4 w-4 shrink-0 text-muted transition-transform ${findingsOpen() ? 'rotate-90' : ''}`}
                  aria-hidden="true"
                />
              </button>
            </div>
          </PatrolCard>

          <PatrolSuppressionRules openForLink={location.hash === '#patrol-suppression-rules'} />

          <details
            class={`rounded-lg bg-surface ${findingsOpen() ? 'border border-border' : 'border-0'}`}
            open={findingsOpen()}
            onToggle={(event) => setFindingsOpen(event.currentTarget.open)}
          >
            {/* A negative tabindex on details skips its contents in keyboard navigation. */}
            <summary hidden>Everything Patrol found</summary>
            <section
              ref={findingsPanel}
              id="patrol-operational-records"
              aria-labelledby="patrol-findings-toggle"
              tabindex="-1"
              class="space-y-3 p-4 sm:space-y-4 sm:p-5"
            >
              {/* The concrete approval handoff replaces repeated generic help. The
                  same outcome/history guidance stays in the opener above. Scoped
                  guidance has a distinct alert-lifecycle boundary and always stays. */}
              <Show
                when={
                  findingResourceScope() || aiIntelligenceStore.patrolPendingApprovals.length === 0
                }
              >
                <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <p class="text-xs leading-5 text-muted">
                    <Show
                      when={findingResourceScope()}
                      fallback={
                        <>
                          Finding options on an open problem marks it as solved or expected, or
                          stops Patrol from mentioning it again. History lists every AI check.
                        </>
                      }
                    >
                      {(scope) => (
                        <>
                          Showing Patrol findings for {scope().name}. Choose Finding options for a
                          lasting outcome. Alert lifecycle controls remain separate from finding
                          outcomes.
                        </>
                      )}
                    </Show>
                  </p>
                  <Show when={findingResourceScope()}>
                    <button
                      type="button"
                      class="min-h-11 shrink-0 self-start text-xs font-medium text-blue-700 hover:underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 dark:text-blue-300 sm:min-h-0 sm:self-auto"
                      onClick={() => setFindingResourceScope(undefined)}
                    >
                      Show all finding options
                    </button>
                  </Show>
                </div>
              </Show>
              <PatrolIntelligenceWorkspace
                state={state}
                findingResourceId={findingResourceScope()?.id}
                findingResourceName={findingResourceScope()?.name}
              />
            </section>
          </details>
        </div>
      </Show>
    </div>
  );
}

export default PatrolIntelligenceSurface;
