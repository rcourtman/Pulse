import { createMemo, createSignal, For, lazy, Show, Suspense } from 'solid-js';
import HistoryIcon from 'lucide-solid/icons/history';
import SettingsIcon from 'lucide-solid/icons/settings';
import ShieldAlertIcon from 'lucide-solid/icons/shield-alert';
import ListChecksIcon from 'lucide-solid/icons/list-checks';
import { FindingsPanel } from '@/components/AI/FindingsPanel';
import { ApprovalBanner, RunHistoryPanel } from '@/components/patrol';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import {
  getFindingTitlePresentation,
  buildPatrolFindingDisplayGroups,
  getPatrolWorkTypeComposition,
  isPatrolRuntimeFinding,
} from '@/utils/aiFindingPresentation';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { formatTriggerReason } from '@/utils/patrolFormat';
import {
  getPatrolRunRecordSummaryPresentation,
  getPatrolRunStatusPresentation,
  PATROL_FINDING_RECORD_UNAVAILABLE_LABEL,
} from '@/utils/patrolRunPresentation';
import { Button, ButtonLink } from '@/components/shared/Button';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { StatusIndicatorBadge } from '@/components/shared/StatusIndicatorBadge';
import {
  getPatrolSetupAction,
  getPatrolSetupHint,
  isPatrolConnectCause,
} from '@/utils/patrolRuntimeActions';

import {
  getPatrolProInvestigationHandoff,
  getPatrolWatchOnlyInvestigationNudge,
  getPatrolQueueWorkspaceDescription,
  getPatrolWorkspaceWorkGroups,
  isPatrolCoverageStale,
  getPatrolSetupIssueReason,
  PATROL_WORKSPACE_HISTORY_DESCRIPTION,
  PATROL_WORKSPACE_QUEUE_TITLE,
  PATROL_WORKSPACE_RUN_RECORD_DESCRIPTION,
  PATROL_WORKSPACE_RUN_RECORD_TITLE,
  PATROL_WORKSPACE_SETUP_ACTIVE_DESCRIPTION,
  PATROL_WORKSPACE_SETUP_TITLE,
  getPatrolWorkspaceSetupDescription,
} from './patrolControlPresentation';
import {
  resolvePatrolBlockedActionCause,
  type PatrolIntelligenceState,
} from './usePatrolIntelligenceState';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import {
  presentationPolicyHidesCommercialSurfaces,
  presentationPolicyIsReadOnly,
} from '@/stores/sessionPresentationPolicy';
import {
  sessionCanManagePatrolSettings,
  sessionCanOpenPatrolSettingsLinks,
} from './patrolSessionAccess';

// Only an install that cannot run Patrol needs the setup panel and the AI
// settings, provider and cost code it brings, so it loads on demand and stays
// out of the Patrol page chunk.
const PatrolSetupPanel = lazy(() => import('./PatrolSetupPanel'));

export function PatrolIntelligenceWorkspace(props: {
  state: PatrolIntelligenceState;
  findingResourceId?: string;
  findingResourceName?: string;
}) {
  const state = props.state;
  const canManagePatrol = createMemo(() => sessionCanManagePatrolSettings());
  const canOpenSettings = createMemo(() => sessionCanOpenPatrolSettingsLinks());
  // The selected run stays as picked when run history is re-read, so its start
  // age reads the shared clock instead of freezing at selection.
  const now = useRelativeTimeNow();
  // An Inbox item's "Browse Patrol findings for this resource" narrows the
  // findings list to that resource, so the summary and work groups above it
  // count the same findings.
  const queueFindings = createMemo(() => {
    const findings = state.findingsTabBadgeFindings();
    const resourceId = props.findingResourceId;
    return resourceId ? findings.filter((finding) => finding.resourceId === resourceId) : findings;
  });
  const queueDisplayGroups = createMemo(() => buildPatrolFindingDisplayGroups(queueFindings()));
  const queueIssueCount = createMemo(() =>
    props.findingResourceId
      ? queueFindings().length
      : (state.findingsTabBadgeCount() ?? queueFindings().length),
  );
  const queueAffectedResourceCount = createMemo(() =>
    queueDisplayGroups().reduce((count, group) => count + group.affectedResourceCount, 0),
  );
  const workTypeComposition = createMemo(() =>
    getPatrolWorkTypeComposition(
      queueFindings(),
      aiIntelligenceStore.approvalsReadState,
      aiIntelligenceStore.patrolPendingApprovals,
      now(),
    ),
  );
  // The scoped resource's findings: its work group and the approval banner
  // count and show only the approvals waiting on them.
  const scopedFindingIds = createMemo(() => {
    const resourceId = props.findingResourceId;
    if (!resourceId) return undefined;
    return new Set(
      aiIntelligenceStore.patrolFindings
        .filter((finding) => finding.resourceId === resourceId)
        .map((finding) => finding.id),
    );
  });
  const isHistoryOpen = () => state.activeTab() === 'history';
  // Once the operator starts the setup panel it stays until they finish:
  // polling flips the readiness cause mid-setup (no provider, then model
  // check failed or passed) and would otherwise unmount the panel along
  // with its verdict.
  const [setupPanelActive, setSetupPanelActive] = createSignal(false);
  const isSetupOnly = () =>
    !isHistoryOpen() &&
    !state.selectedRun() &&
    (state.shouldShowPatrolSetupOnly() || setupPanelActive());
  const setupFinding = () => state.findingsTabBadgeFindings().find(isPatrolRuntimeFinding);
  // A runtime block (a used-up cost budget) outranks the readiness cause,
  // which reads "none" while Patrol is configured but paused. The block state
  // is in memory, so after a restart the persisted runtime finding's own
  // failure cause carries the same answer until the next run (#1789).
  const setupFindingCause = () => setupFinding()?.failureCause;
  const setupCause = () =>
    resolvePatrolBlockedActionCause(
      state.blockedCause() || setupFindingCause(),
      state.patrolReadiness()?.cause,
    );
  const setupAction = () => getPatrolSetupAction(setupCause());
  const setupHint = () => getPatrolSetupHint(setupCause());
  const setupReason = () => {
    const finding = setupFinding();
    return getPatrolSetupIssueReason({
      setupFindingTitle: finding ? getFindingTitlePresentation(finding).label : undefined,
      readinessSummary: state.patrolReadiness()?.summary,
      triggerDisabledReason: state.triggerPatrolDisabledReason(),
      blockedReason: state.blockedReason(),
    });
  };
  const workspaceTitle = () =>
    isHistoryOpen()
      ? 'Patrol history'
      : isSetupOnly()
        ? PATROL_WORKSPACE_SETUP_TITLE
        : state.selectedRun()
          ? PATROL_WORKSPACE_RUN_RECORD_TITLE
          : PATROL_WORKSPACE_QUEUE_TITLE;
  const workspaceDescription = () =>
    isHistoryOpen()
      ? PATROL_WORKSPACE_HISTORY_DESCRIPTION
      : isSetupOnly()
        ? setupPanelActive()
          ? PATROL_WORKSPACE_SETUP_ACTIVE_DESCRIPTION
          : getPatrolWorkspaceSetupDescription(setupCause())
        : state.selectedRun()
          ? PATROL_WORKSPACE_RUN_RECORD_DESCRIPTION
          : getPatrolQueueWorkspaceDescription({
              autonomyLevel: state.autonomyLevel(),
              autonomyLocked: state.autoFixLocked(),
              affectedResourceCount: queueAffectedResourceCount(),
              findingCount: queueIssueCount(),
              resourceName: props.findingResourceId ? props.findingResourceName : undefined,
              workTypeComposition: workTypeComposition(),
            });
  const openHistory = () => {
    state.setActiveTab('history');
    state.setFindingsFilterOverride(undefined);
  };
  const closeHistory = () => {
    state.setActiveTab('findings');
  };
  const selectHistoryRun = (run: ReturnType<typeof state.selectedRun>) => {
    state.setSelectedRun(run);
    if (run) {
      state.setActiveTab('findings');
    }
  };
  const selectedRunStatus = () => {
    const run = state.selectedRun();
    if (!run) return null;
    return getPatrolRunStatusPresentation(run.status ?? 'unknown', run.error_count ?? 0);
  };
  const selectedRunSummary = () => {
    const run = state.selectedRun();
    return run ? getPatrolRunRecordSummaryPresentation(run) : null;
  };
  const latestCompletedRun = createMemo(() => state.patrolRunHistory.value()?.[0] ?? null);
  const workGroupSummaries = createMemo(() =>
    getPatrolWorkspaceWorkGroups({
      latestRun: latestCompletedRun(),
      nowMs: now(),
      patrolStatus: state.patrolStatus(),
      // ApprovalBanner already shows this exact scoped list, count and review
      // destination. Do not repeat it as a second card above the actual findings.
      resourceScoped: Boolean(props.findingResourceId),
      workTypeComposition: workTypeComposition(),
    }),
  );
  const coverageStale = createMemo(() =>
    isPatrolCoverageStale({
      latestRun: latestCompletedRun(),
      nowMs: now(),
      patrolStatus: state.patrolStatus(),
    }),
  );
  const hasVisibleWorkGroups = () =>
    queueIssueCount() > 0 || workGroupSummaries().some((group) => group.id !== 'stale-protection');
  const shouldShowWorkGroups = () =>
    !isHistoryOpen() && !isSetupOnly() && !state.selectedRun() && hasVisibleWorkGroups();

  return (
    <>
      <ApprovalBanner targetIds={scopedFindingIds()} />

      <div class="border-b border-border pb-3">
        <div class="flex items-center justify-between gap-3">
          <div class="min-w-0">
            <h2 class="text-sm font-semibold text-base-content">{workspaceTitle()}</h2>
          </div>
          <Show when={!isSetupOnly() || (state.patrolRunHistory.value()?.length ?? 0) > 0}>
            <div class="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                size="sm"
                class="gap-1.5"
                onClick={() => (isHistoryOpen() ? closeHistory() : openHistory())}
              >
                <HistoryIcon class="h-4 w-4" aria-hidden="true" />
                {isHistoryOpen() ? PATROL_WORKSPACE_QUEUE_TITLE : 'History'}
              </Button>
            </div>
          </Show>
        </div>
        <p class="mt-1 text-xs text-muted">{workspaceDescription()}</p>
      </div>

      <Show when={shouldShowWorkGroups()}>
        <div
          role="list"
          aria-label="Patrol work groups"
          class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3"
        >
          <For each={workGroupSummaries()}>
            {(group) => (
              <div role="listitem" class="rounded-md border border-border-subtle px-3 py-2">
                <div class="flex min-w-0 flex-wrap items-center gap-2">
                  <MetadataBadge tone={group.tone} size="xs" shape="rounded">
                    {group.label}
                  </MetadataBadge>
                </div>
                <p class="mt-1 text-xs leading-5 text-muted">{group.detail}</p>
              </div>
            )}
          </For>
        </div>
      </Show>

      <Show when={state.activeTab() === 'findings'}>
        <Show when={state.selectedRun()}>
          {(run) => (
            <div class="flex flex-col gap-3 rounded-md border border-blue-200 bg-blue-50 px-3 py-3 text-blue-800 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-200 sm:flex-row sm:items-start sm:justify-between">
              <div class="min-w-0 space-y-1">
                <div class="flex flex-wrap items-center gap-2 text-xs">
                  <span class="font-semibold text-blue-950 dark:text-blue-100">
                    Patrol run {formatRelativeTime(run().started_at, { compact: true, now: now() })}
                  </span>
                  <span>{formatTriggerReason(run().trigger_reason)}</span>
                  <Show when={selectedRunStatus()}>
                    {(status) => (
                      <StatusIndicatorBadge
                        label={status().label}
                        variant={status().variant}
                        size="xs"
                        shape="rounded"
                      />
                    )}
                  </Show>
                  <Show when={state.selectedRunHasFindingsSnapshot() === false}>
                    <MetadataBadge tone="info" size="xs" shape="rounded">
                      {PATROL_FINDING_RECORD_UNAVAILABLE_LABEL}
                    </MetadataBadge>
                  </Show>
                </div>
                <Show when={selectedRunSummary()}>
                  {(summary) => (
                    <p class="text-xs leading-5 text-blue-800 dark:text-blue-200">
                      {summary().summary} {summary().outcome}
                    </p>
                  )}
                </Show>
                <Show when={canOpenSettings() ? selectedRunSummary()?.action : undefined}>
                  {(action) => (
                    <ButtonLink
                      href={action().href}
                      variant="secondary"
                      size="sm"
                      class="mt-1 gap-1.5"
                    >
                      <SettingsIcon class="h-4 w-4" aria-hidden="true" />
                      {action().label}
                    </ButtonLink>
                  )}
                </Show>
              </div>
              <button
                type="button"
                onClick={() => state.setSelectedRun(null)}
                class="inline-flex min-h-11 w-fit shrink-0 items-center rounded-xs text-xs font-medium text-blue-700 hover:underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
              >
                Show open work
              </button>
            </div>
          )}
        </Show>

        <Show
          when={isSetupOnly()}
          fallback={
            <FindingsPanel
              resourceId={props.findingResourceId}
              filterOverride={state.selectedRun() ? 'all' : state.findingsFilterOverride()}
              filterFindingIds={state.selectedRunFindingIds()}
              scopeResourceIds={state.selectedRunScopeResourceIds()}
              scopeResourceTypes={state.selectedRun()?.scope_resource_types}
              showScopeWarnings={Boolean(state.selectedRun())}
              runtimeState={state.runtimeState()}
              autonomyLevel={state.autonomyLevel()}
              blockedReason={state.blockedReason()}
              overallHealth={state.intelligenceSummary()?.overall_health}
              historicalRegressionCount={state.historicalRegressionCount()}
              coverageStale={coverageStale()}
              patrolRuns={state.patrolRunHistory.value() ?? []}
              findingsSource="patrol"
              runSnapshot={state.selectedRun() ?? undefined}
              showControls={!state.selectedRun()}
              patrolProHandoff={(finding) =>
                getPatrolProInvestigationHandoff({
                  autoFixLocked: state.autoFixLocked(),
                  commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
                  upgradePromptsHidden: presentationPolicyHidesCommercialSurfaces(),
                  upgradeDestination: getUpgradeActionDestination('ai_autofix'),
                  severity: finding.severity,
                  status: finding.status,
                })
              }
              patrolModeNudge={(finding) =>
                canManagePatrol()
                  ? getPatrolWatchOnlyInvestigationNudge({
                      autoFixLocked: state.autoFixLocked(),
                      autonomyLevel: state.autonomyLevel(),
                      severity: finding.severity,
                      status: finding.status,
                    })
                  : undefined
              }
              onPatrolModeNudgeAction={() => void state.handleAutonomyChange('approval')}
              patrolModeNudgeBusy={state.isUpdatingAutonomy()}
            />
          }
        >
          <div class="overflow-hidden rounded-md border border-amber-300 bg-amber-50/70 dark:border-amber-800 dark:bg-amber-950/20">
            <div class="grid gap-4 p-4 lg:grid-cols-[minmax(0,1fr)_minmax(16rem,0.7fr)] lg:p-5">
              <div class="min-w-0">
                <div class="flex items-center gap-2 text-amber-800 dark:text-amber-200">
                  <ShieldAlertIcon class="h-5 w-5 shrink-0" aria-hidden="true" />
                  <h3 class="text-sm font-semibold">
                    {setupPanelActive() ? 'Set up Patrol' : 'Patrol cannot run yet'}
                  </h3>
                </div>
                <Show when={!setupPanelActive()}>
                  <p class="mt-2 text-sm leading-6 text-base-content">{setupReason()}</p>
                </Show>
                <Show
                  when={
                    canManagePatrol() && (setupPanelActive() || isPatrolConnectCause(setupCause()))
                  }
                  fallback={
                    <>
                      <Show when={setupHint()}>
                        <p class="mt-1 text-xs leading-5 text-muted">{setupHint()}</p>
                      </Show>
                      <Show
                        when={canOpenSettings()}
                        fallback={
                          <p class="mt-2 text-xs leading-5 text-muted">
                            {presentationPolicyIsReadOnly()
                              ? 'Patrol setup cannot be changed in a read-only session.'
                              : 'An administrator can connect a model and finish Patrol setup in Settings.'}
                          </p>
                        }
                      >
                        <ButtonLink
                          href={setupAction().href}
                          variant="primary"
                          size="sm"
                          class="mt-4 gap-1.5"
                        >
                          <SettingsIcon class="h-4 w-4" aria-hidden="true" />
                          {setupAction().label}
                        </ButtonLink>
                      </Show>
                    </>
                  }
                >
                  <div class="mt-4">
                    <Suspense fallback={null}>
                      <PatrolSetupPanel
                        readinessProvider={state.patrolReadiness()?.provider}
                        onStart={() => setSetupPanelActive(true)}
                        onDone={() => {
                          setSetupPanelActive(false);
                          void state.handleRefreshPatrol();
                        }}
                        onRunPatrol={() => {
                          setSetupPanelActive(false);
                          // Readiness must be re-read before the run gate opens.
                          void state.handleRefreshPatrol().then(() => state.handleRunPatrol());
                        }}
                      />
                    </Suspense>
                  </div>
                </Show>
              </div>
              <div class="rounded-md border border-amber-200 p-3 dark:border-amber-900/25">
                <div class="flex items-center gap-2">
                  <ListChecksIcon class="h-4 w-4 text-muted" aria-hidden="true" />
                  <p class="text-xs font-semibold uppercase tracking-wider text-muted">
                    Once ready
                  </p>
                </div>
                <ul class="mt-2 space-y-2 text-xs leading-5 text-muted">
                  <li>Patrol checks monitored infrastructure for current issues.</li>
                  <li>Findings, approvals, and next steps stay together in Inbox.</li>
                  <li>Weekly summaries, verified outcomes, and past checks stay in Activity.</li>
                </ul>
              </div>
            </div>
          </div>
        </Show>
      </Show>

      <Show when={state.activeTab() === 'history'}>
        <RunHistoryPanel
          runs={state.displayRunHistory()}
          loading={state.patrolRunHistory.loading()}
          selectedRun={state.selectedRun()}
          onSelectRun={selectHistoryRun}
          patrolStream={state.patrolStream}
        />
      </Show>
    </>
  );
}
