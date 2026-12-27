import { useLocation, useNavigate } from '@solidjs/router';
import { createEffect, createMemo, createSignal, onCleanup, Show } from 'solid-js';
import {
  buildPatrolWorkspacePath,
  parsePatrolWorkspaceView,
  PATROL_WORKSPACE_VIEWS,
  type PatrolWorkspaceView,
} from './patrolWorkspaceRouting';
import ArrowLeftIcon from 'lucide-solid/icons/arrow-left';
import ArrowRightIcon from 'lucide-solid/icons/arrow-right';
import ClipboardCheckIcon from 'lucide-solid/icons/clipboard-check';
import HistoryIcon from 'lucide-solid/icons/history';
import { FindingsPanel } from '@/components/AI/FindingsPanel';
import { ApprovalBanner } from '@/components/patrol';
import { Button, ButtonLink } from '@/components/shared/Button';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { actionInboxStore } from '@/stores/actionInbox';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import { patrolIsOffered } from '@/stores/patrolAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { usePatrolIntelligenceState } from './usePatrolIntelligenceState';
import { PatrolIntelligenceHeader } from './PatrolIntelligenceHeader';
import { PatrolIntroduction } from './PatrolIntroduction';
import { PatrolPageHeader } from './PatrolPageHeader';
import { PatrolHandledPanel, PatrolLogPanel } from './PatrolLogPanel';
import { patrolFindingHandoffs } from './patrolFindingHandoffs';
import { PatrolChecksPanel, PatrolRoundsPanel } from './PatrolRoundsPanel';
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
import { parsePatrolAttentionItemId } from '@/routing/resourceLinks';
import { patrolAttentionStore } from '@/stores/patrolAttention';
import { resolvePatrolCheckReadinessState } from './patrolControlPresentation';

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
  let findingsPanel: HTMLDetailsElement | undefined;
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
  const [pendingFindingsFocus, setPendingFindingsFocus] = createSignal(false);
  const [digestLoaded, setDigestLoaded] = createSignal(false);
  const [recentWorkLoaded, setRecentWorkLoaded] = createSignal(false);
  createEffect(() => {
    if (activeView() === 'activity') return;
    setPendingFindingsFocus(false);
    setDigestLoaded(false);
    setRecentWorkLoaded(false);
  });
  createEffect(() => {
    if (activeView() !== 'activity' || !pendingFindingsFocus()) return;
    queueMicrotask(() => {
      if (!pendingFindingsFocus()) return;
      findingsPanel?.scrollIntoView?.({ block: 'start' });
      findingsPanel?.focus?.({ preventScroll: true });
    });
    const cancel = () => setPendingFindingsFocus(false);
    const events = ['pointerdown', 'touchstart', 'wheel', 'keydown'] as const;
    for (const event of events)
      document.addEventListener(event, cancel, { capture: true, passive: true });
    onCleanup(() => {
      for (const event of events) document.removeEventListener(event, cancel, true);
    });
  });
  createEffect(() => {
    const digestReady = digestLoaded();
    const recentWorkReady = recentWorkLoaded();
    if (
      activeView() !== 'activity' ||
      !pendingFindingsFocus() ||
      (!digestReady && !recentWorkReady)
    )
      return;
    const frame = requestAnimationFrame(() => {
      findingsPanel?.scrollIntoView?.({ block: 'start' });
      if (digestReady && recentWorkReady) setPendingFindingsFocus(false);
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
    setPendingFindingsFocus(true);
    activateView('activity');
  };

  return (
    <div class="space-y-3">
      <PatrolPageHeader />
      <PatrolIntroduction />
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
                <PatrolHandledPanel />
                <Show when={showsSetup()}>
                  <section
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
                <Show
                  when={showsAI()}
                  fallback={
                    <Show when={canOfferAI()}>
                      <div
                        class="flex flex-col gap-3 rounded-lg border border-border bg-surface px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:px-5"
                        data-testid="patrol-ai-offer"
                      >
                        <div class="min-w-0">
                          <h2 class="text-sm font-semibold text-base-content">
                            Let an AI model help Patrol
                          </h2>
                          <p class="mt-0.5 text-sm text-muted">
                            Optional. It works out why something broke, and can follow instructions
                            in any words. Use a ChatGPT plan, an API key, or a model on your own
                            hardware.
                          </p>
                        </div>
                        <Button
                          variant="secondary"
                          size="sm"
                          class="min-h-11 shrink-0 sm:min-h-0"
                          onClick={() => setConnectingAI(true)}
                        >
                          Connect AI
                        </Button>
                      </div>
                    </Show>
                  }
                >
                  <Show when={hasAI()}>
                    <PatrolIntelligenceHeader state={state} />
                    <PatrolIntelligenceBanners state={state} />
                  </Show>
                </Show>
                <PatrolChecksPanel />
                <Show when={showsAI() && (activeAlertCount() ?? 0) > 0}>
                  <p class="flex flex-wrap items-center gap-x-1 px-1 text-sm text-muted">
                    {activeAlertCount()} active{' '}
                    {activeAlertCount() === 1 ? 'alert is' : 'alerts are'} in Alerts.
                    <Button
                      variant="ghost"
                      size="sm"
                      class="min-h-11 sm:min-h-0"
                      onClick={() => setAlertReviewOpen(true)}
                    >
                      Review alerts with Patrol
                    </Button>
                  </p>
                </Show>
              </>
            }
          >
            <Button variant="ghost" size="sm" class="gap-1.5" onClick={closeAlertReview}>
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
          <PatrolLogPanel />

          <Show when={showsAI()}>
            <PatrolWeeklyDigestCard
              effectiveAutonomyMode={state.autoFixLocked?.() ? 'monitor' : state.autonomyLevel?.()}
              onInitialLoad={() => setDigestLoaded(true)}
            />
          </Show>

          <PatrolRecentWorkPanel onInitialLoad={() => setRecentWorkLoaded(true)} />

          <section
            aria-labelledby="patrol-continuity-title"
            class="rounded-lg border border-border bg-surface"
          >
            <div class="border-b border-border px-4 py-4 sm:px-5">
              <h2 id="patrol-continuity-title" class="text-base font-semibold text-base-content">
                Review and history
              </h2>
              <p class="mt-1 max-w-3xl text-sm leading-5 text-muted">
                Every change Pulse made or wants to make, and everything Patrol has found.
              </p>
            </div>
            <div class="grid divide-y divide-border sm:grid-cols-2 sm:divide-x sm:divide-y-0">
              <ButtonLink
                href="/actions"
                variant="ghost"
                size="md"
                class="group h-auto min-h-20 w-full justify-between! rounded-none px-4 py-3 text-left sm:px-5"
              >
                <span class="flex min-w-0 items-start gap-3">
                  <span class="mt-0.5 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-surface-alt text-muted">
                    <ClipboardCheckIcon class="h-5 w-5" aria-hidden="true" />
                  </span>
                  <span class="min-w-0">
                    <span class="flex flex-wrap items-center gap-2 text-sm font-semibold text-base-content">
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
                    </span>
                    <span class="mt-1 block text-xs font-normal leading-5 text-muted">
                      Changes that wait for your yes, and a record of every change made.
                    </span>
                  </span>
                </span>
                <ArrowRightIcon
                  class="h-4 w-4 shrink-0 text-muted transition-transform group-hover:translate-x-0.5"
                  aria-hidden="true"
                />
              </ButtonLink>

              <button
                type="button"
                class="group flex min-h-20 w-full items-center justify-between gap-3 px-4 py-3 text-left hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:px-5"
                aria-expanded={findingsOpen()}
                aria-controls="patrol-operational-records"
                onClick={() => {
                  setFindingResourceScope(undefined);
                  setFindingsOpen((open) => !open);
                }}
              >
                <span class="flex min-w-0 items-start gap-3">
                  <span class="mt-0.5 inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-surface-alt text-muted">
                    <HistoryIcon class="h-5 w-5" aria-hidden="true" />
                  </span>
                  <span class="min-w-0">
                    <span class="text-sm font-semibold text-base-content">
                      Everything Patrol found
                    </span>
                    <span class="mt-1 block text-xs font-normal leading-5 text-muted">
                      Mark a problem as solved or expected, stop hearing about it, and look back at
                      every AI check.
                    </span>
                  </span>
                </span>
                <ArrowRightIcon
                  class={`h-4 w-4 shrink-0 text-muted transition-transform ${findingsOpen() ? 'rotate-90' : ''}`}
                  aria-hidden="true"
                />
              </button>
            </div>
          </section>

          <PatrolSuppressionRules openForLink={location.hash === '#patrol-suppression-rules'} />

          <details
            ref={findingsPanel}
            id="patrol-operational-records"
            tabindex="-1"
            class={`rounded-lg bg-surface ${findingsOpen() ? 'border border-border' : 'border-0'}`}
            open={findingsOpen()}
            onToggle={(event) => setFindingsOpen(event.currentTarget.open)}
          >
            <summary class="sr-only">Everything Patrol found</summary>
            <div class="space-y-3 border-t border-border p-4 sm:space-y-4 sm:p-5">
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
            </div>
          </details>
        </div>
      </Show>
    </div>
  );
}

export default PatrolIntelligenceSurface;
