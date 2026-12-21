import { createEffect, createMemo, createSignal, Show } from 'solid-js';
import { A, useLocation } from '@solidjs/router';
import PlayIcon from 'lucide-solid/icons/play';
import SettingsIcon from 'lucide-solid/icons/settings';
import ArrowRightIcon from 'lucide-solid/icons/arrow-right';
import { PulsePatrolLogo } from '@/components/Brand/PulsePatrolLogo';
import { PageHeader } from '@/components/shared/PageHeader';
import { TogglePrimitive } from '@/components/shared/Toggle';
import { CountdownTimer } from '@/components/patrol';
import { FilterButtonGroup, type FilterOption } from '@/components/shared/FilterButtonGroup';
import { Button } from '@/components/shared/Button';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import type { PatrolAutonomyLevel } from '@/api/patrol';
import { settingsTabPath } from '@/components/Settings/settingsNavigationModel';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import {
  presentationPolicyHidesCommercialSurfaces,
  presentationPolicyHidesUpgradePrompts,
} from '@/stores/sessionPresentationPolicy';
import {
  sessionCanManagePatrolSettings,
  sessionCanOpenInfrastructureFromPatrol,
  sessionCanOpenPatrolSettingsLinks,
  sessionCanReadPatrolAutonomy,
  sessionCanTriggerPatrolRun,
} from './patrolSessionAccess';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getPatrolPageHeaderMeta } from '@/utils/patrolPagePresentation';
import { getPatrolTriggerStatusSummary } from '@/utils/patrolRunPresentation';
import { getPatrolSetupAction } from '@/utils/patrolRuntimeActions';
import { getPatrolRecencyPresentation } from '@/utils/patrolSummaryPresentation';
import { PATROL_CONTROL_ANCHOR, PATROL_OPERATIONS_LOOP_ANCHOR } from '@/routing/resourceLinks';
import { getPatrolAutonomyAvailabilityPresentation } from './patrolAutonomyAvailability';
import { PATROL_AUTONOMY_POLICY_PRESENTATION } from './patrolControlPresentation';
import { PATROL_AUTONOMY_EXPERIENCE } from './patrolHomePresentation';
import {
  resolvePatrolBlockedActionCause,
  type PatrolIntelligenceState,
} from './usePatrolIntelligenceState';
import { PatrolAutopilotAcknowledgementDialog } from './PatrolAutopilotAcknowledgementDialog';
import { PatrolCommandAccessStrip } from './PatrolCommandAccessStrip';

export { PATROL_AUTONOMY_POLICY_PRESENTATION } from './patrolControlPresentation';

const PATROL_MODE_ANCHOR_HASHES = new Set([
  `#${PATROL_CONTROL_ANCHOR}`,
  `#${PATROL_OPERATIONS_LOOP_ANCHOR}`,
]);

export function getPatrolAutopilotExpiry(expiresAt?: string | null): Date | null {
  if (!expiresAt?.trim()) return null;
  const expiry = new Date(expiresAt);
  if (!Number.isFinite(expiry.getTime()) || expiry.getUTCFullYear() <= 1) return null;
  return expiry;
}

export function PatrolIntelligenceHeader(props: { state: PatrolIntelligenceState }) {
  const state = props.state;
  const now = useRelativeTimeNow();
  const autopilotExpiry = createMemo(() =>
    getPatrolAutopilotExpiry(state.autopilotStatus()?.expiresAt),
  );
  const headerMeta = createMemo(() =>
    getPatrolPageHeaderMeta({
      autonomyLevel: state.autonomyLevel(),
      autonomyLocked: state.autoFixLocked(),
    }),
  );
  const recency = createMemo(() =>
    getPatrolRecencyPresentation({
      runs: state.patrolRunHistory.value() ?? [],
      lastPatrolAt: state.patrolStatus()?.last_patrol_at,
      lastActivityAt: state.patrolStatus()?.last_activity_at,
    }),
  );
  const triggerStatusSummary = createMemo(() =>
    getPatrolTriggerStatusSummary(state.patrolStatus()?.trigger_status, {
      manualRunAvailable: state.canTriggerPatrol(),
      manualRunBlockedReason: state.triggerPatrolDisabledReason(),
    }),
  );
  const providerSetupAction = () =>
    getPatrolSetupAction(
      resolvePatrolBlockedActionCause(state.blockedCause(), state.patrolReadiness()?.cause),
    );
  const runControlBusy = createMemo(
    () =>
      state.isTriggeringPatrol() || state.manualRunRequested() || state.patrolStream.isStreaming(),
  );
  const runBlockedByProviderSetup = createMemo(
    () =>
      !runControlBusy() &&
      state.patrolEnabledLocal() &&
      state.runtimeState() === 'active' &&
      state.patrolReadiness()?.status === 'not_ready',
  );
  const canReadAutonomy = createMemo(() => sessionCanReadPatrolAutonomy());
  const canManagePatrolSettings = createMemo(() => sessionCanManagePatrolSettings());
  const canOpenPatrolSettings = createMemo(() => sessionCanOpenPatrolSettingsLinks());
  const canTriggerRun = createMemo(() => sessionCanTriggerPatrolRun());
  const canOpenInfrastructure = createMemo(() => sessionCanOpenInfrastructureFromPatrol());
  const showRunControl = createMemo(() =>
    runBlockedByProviderSetup() ? canOpenPatrolSettings() : canTriggerRun(),
  );
  const showSettingsLink = createMemo(
    () => !runBlockedByProviderSetup() && canOpenPatrolSettings(),
  );
  const showHeaderActions = createMemo(
    () => !state.shouldShowPatrolSetupOnly() && (showRunControl() || showSettingsLink()),
  );
  const runButtonDisabled = createMemo(() => runControlBusy() || !state.canTriggerPatrol());
  const runButtonLabel = createMemo(() =>
    state.isTriggeringPatrol()
      ? 'Starting…'
      : state.manualRunRequested() || state.patrolStream.isStreaming()
        ? 'Running…'
        : 'Check now',
  );
  const renderRunControl = (className: string) => (
    <Show when={showRunControl()}>
      <Show
        when={!runBlockedByProviderSetup()}
        fallback={
          <A
            href={providerSetupAction().href}
            aria-label={`${providerSetupAction().label}: ${state.triggerPatrolDisabledReason() || 'Patrol setup needs attention'}`}
            title={state.triggerPatrolDisabledReason() || providerSetupAction().label}
            class={className}
          >
            <SettingsIcon class="h-4 w-4" aria-hidden="true" />
            Fix setup
          </A>
        }
      >
        <button
          type="button"
          onClick={() => state.handleRunPatrol()}
          disabled={runButtonDisabled()}
          title={state.triggerPatrolDisabledReason()}
          class={className}
        >
          <PlayIcon
            class={`h-4 w-4 ${runControlBusy() ? 'motion-safe:animate-pulse' : ''}`}
            aria-hidden="true"
          />
          {runButtonLabel()}
        </button>
      </Show>
    </Show>
  );
  const effectiveAutonomyLevel = createMemo<PatrolAutonomyLevel>(() =>
    state.autoFixLocked() ? 'monitor' : state.autonomyLevel(),
  );
  const selectedAutonomyPolicy = createMemo(
    () => PATROL_AUTONOMY_POLICY_PRESENTATION[effectiveAutonomyLevel()],
  );
  const selectedAutonomyExperience = createMemo(
    () => PATROL_AUTONOMY_EXPERIENCE[effectiveAutonomyLevel()],
  );
  const upgradePromptsHidden = createMemo(() => presentationPolicyHidesUpgradePrompts());
  const canChooseAutonomyLevel = createMemo(() => !state.autoFixLocked());
  const autonomyAvailability = createMemo(() =>
    getPatrolAutonomyAvailabilityPresentation({
      autoFixLocked: state.autoFixLocked(),
      upgradePromptsHidden: upgradePromptsHidden(),
      commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
      runtimeCapabilityBlock: state.autoFixCapabilityBlock(),
      runtime: state.licenseRuntimeIdentity(),
      planUpgradeDestination: getUpgradeActionDestination('ai_autofix'),
    }),
  );
  const shouldShowAutonomyOptions = createMemo(
    () => canChooseAutonomyLevel() || autonomyAvailability().kind === 'runtime_locked',
  );
  const showAutonomyUpgradeAction = createMemo(
    () =>
      !presentationPolicyHidesUpgradePrompts() &&
      state.autoFixLocked() &&
      autonomyAvailability().kind === 'runtime_locked',
  );
  const shouldShowAutonomyActionColumn = createMemo(
    () => canManagePatrolSettings() && shouldShowAutonomyOptions(),
  );
  const showAutonomyAvailabilityPrompt = createMemo(
    () =>
      state.autoFixLocked() &&
      autonomyAvailability().kind === 'runtime_locked' &&
      Boolean(autonomyAvailability().actionLabel),
  );
  const showAutonomyAvailabilityNote = createMemo(
    () =>
      state.autoFixLocked() &&
      autonomyAvailability().kind === 'runtime_locked' &&
      !autonomyAvailability().actionLabel,
  );
  const autonomyLevelOptions = createMemo<FilterOption<PatrolAutonomyLevel>[]>(() =>
    (['monitor', 'approval', 'assisted', 'full'] as const).map((level) => {
      const presentation = PATROL_AUTONOMY_POLICY_PRESENTATION[level];
      const lockedPaidMode = state.autoFixLocked() && level !== 'monitor';
      return {
        value: level,
        label: presentation.label,
        compactLabel: presentation.compactLabel,
        title: presentation.detail,
        disabled: lockedPaidMode,
      };
    }),
  );
  const renderAutonomyPolicyControl = (options: {
    ariaLabel: string;
    layoutClass: string;
    controlClass: string;
    variant?: 'segmented' | 'prominent';
  }) => (
    <>
      <div class={options.layoutClass}>
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-xs font-semibold uppercase tracking-wider text-muted">
              Patrol mode
            </span>
            <span class="rounded-sm border border-border-subtle bg-surface px-2 py-0.5 text-xs font-medium text-base-content">
              {selectedAutonomyPolicy().label}
            </span>
          </div>
          <p class="mt-1 text-sm leading-5 text-muted">{selectedAutonomyPolicy().detail}</p>
        </div>

        <Show when={shouldShowAutonomyActionColumn()}>
          <div class="flex w-full flex-col gap-2 lg:w-auto">
            <Show when={shouldShowAutonomyOptions()}>
              <FilterButtonGroup
                ariaLabel={options.ariaLabel}
                class={options.controlClass}
                disabled={!state.patrolEnabledLocal()}
                options={autonomyLevelOptions()}
                value={effectiveAutonomyLevel()}
                onChange={(level) => state.handleAutonomyChange(level)}
                variant={options.variant ?? 'segmented'}
              />
            </Show>
          </div>
        </Show>
      </div>

      <Show when={showAutonomyAvailabilityNote()}>
        <p class="mt-2 text-xs leading-5 text-muted">{autonomyAvailability().body}</p>
      </Show>
      <Show when={state.isUpdatingAutonomy()}>
        <div role="status" class="sr-only">
          Saving Patrol mode
        </div>
      </Show>
      <Show when={state.requestedAutonomyLevel() !== state.autonomyLevel()}>
        <div
          role="status"
          class="mt-3 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
        >
          Requested {PATROL_AUTONOMY_POLICY_PRESENTATION[state.requestedAutonomyLevel()].label}.
          Effective mode is {selectedAutonomyPolicy().label}. Server status:{' '}
          {state.autopilotStatus()?.code.replace(/_/g, ' ') || 'unavailable'}.
        </div>
      </Show>
      <Show when={state.autopilotStatus()?.active && state.autopilotStatus()?.acknowledgementId}>
        <div class="mt-3 flex flex-col gap-2 rounded-md border border-border bg-surface px-3 py-3 text-xs sm:flex-row sm:items-center sm:justify-between">
          <div>
            <span class="font-semibold">
              Autopilot acknowledgement v{state.autopilotStatus()?.acknowledgementVersion}
            </span>
            <span class="ml-2 text-muted">
              Active for this identity
              <Show when={autopilotExpiry()}>
                {(expiry) => <> until {expiry().toLocaleString()}</>}
              </Show>
              .
            </span>
          </div>
          <Button
            size="sm"
            variant="dangerOutline"
            disabled={state.isUpdatingAutonomy()}
            onClick={() => void state.revokeAutopilot()}
          >
            Revoke Autopilot
          </Button>
        </div>
      </Show>
    </>
  );

  // Patrol mode entry points link to these anchors, so arriving on one opens the
  // collapsed disclosure and brings the selector into view. This re-runs only
  // when the hash or the disclosure element changes, so a manual collapse holds.
  const location = useLocation();
  const [modeDisclosure, setModeDisclosure] = createSignal<HTMLDetailsElement>();
  createEffect(() => {
    const disclosure = modeDisclosure();
    if (!disclosure || !PATROL_MODE_ANCHOR_HASHES.has(location.hash)) return;
    disclosure.open = true;
    requestAnimationFrame(() => disclosure.scrollIntoView({ block: 'center' }));
  });

  return (
    <div class="space-y-2.5">
      <PatrolAutopilotAcknowledgementDialog state={state} />
      <PageHeader
        id="patrol-title"
        description={
          canReadAutonomy()
            ? headerMeta().description
            : 'Patrol monitors your infrastructure and brings current issues to you.'
        }
        title={
          <span class="inline-flex items-center gap-2.5" title={headerMeta().titleTooltip}>
            <PulsePatrolLogo class="w-5 h-5 text-base-content" decorative />
            <span>{headerMeta().title}</span>
          </span>
        }
        class="relative z-200 mb-1"
      />

      <section id={PATROL_CONTROL_ANCHOR} class="border-y border-border">
        <div class="flex flex-col gap-2 px-1 py-1.5 sm:px-2 lg:flex-row lg:items-center lg:justify-between">
          <div class="flex min-w-0 items-start gap-2.5">
            <Show when={canManagePatrolSettings()}>
              <div class="pt-0.5">
                <TogglePrimitive
                  checked={state.patrolEnabledLocal()}
                  disabled={state.isTogglingPatrol()}
                  onToggle={state.handleTogglePatrol}
                  size="sm"
                  ariaLabel="Toggle Patrol"
                />
              </div>
            </Show>
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="text-[13px] font-semibold text-base-content">
                  {state.patrolEnabledLocal()
                    ? state.shouldShowPatrolSetupOnly()
                      ? 'Patrol is not running yet'
                      : 'Watching your infrastructure'
                    : 'Patrol is off'}
                </h2>
                <Show when={canReadAutonomy()}>
                  <span class="rounded-sm border border-blue-200 bg-blue-50 px-1.5 py-0.5 text-[11px] font-medium text-blue-800 dark:border-blue-800 dark:bg-blue-950/50 dark:text-blue-200">
                    {selectedAutonomyExperience().label}
                  </span>
                </Show>
              </div>
              <Show when={!state.patrolEnabledLocal()}>
                <p class="mt-0.5 max-w-3xl text-xs leading-snug text-muted">
                  Turn Patrol on when you want it to watch your estate in the background.
                </p>
              </Show>
              <Show when={!state.shouldShowPatrolSetupOnly() && triggerStatusSummary()}>
                <p class="mt-0.5 text-xs leading-snug text-muted">{triggerStatusSummary()}</p>
              </Show>
              <Show when={canReadAutonomy() && !shouldShowAutonomyActionColumn()}>
                <div class="mt-0.5 flex flex-wrap items-baseline gap-x-2 text-xs leading-snug text-muted">
                  <span class="font-semibold text-base-content">Patrol mode</span>
                  <span>{selectedAutonomyPolicy().detail}</span>
                </div>
              </Show>
              <Show when={!state.shouldShowPatrolSetupOnly() && recency().timestamp}>
                <div class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] leading-snug text-muted">
                  <span>
                    {recency().label}:{' '}
                    {formatRelativeTime(recency().timestamp, {
                      compact: true,
                      emptyText: 'Never',
                      now: now(),
                    })}
                  </span>
                  <Show when={recency().resourcesCheckedLabel}>
                    <span aria-hidden="true">·</span>
                    <span>{recency().resourcesCheckedLabel}</span>
                  </Show>
                  <Show when={state.patrolStatus()?.next_patrol_at}>
                    <span aria-hidden="true">·</span>
                    <CountdownTimer
                      targetDate={state.patrolStatus()!.next_patrol_at!}
                      prefix="Next check "
                      class="font-variant-numeric tabular-nums"
                    />
                  </Show>
                </div>
              </Show>
            </div>
          </div>

          <Show when={showHeaderActions()}>
            <div class="grid w-full shrink-0 grid-cols-2 gap-2 lg:flex lg:w-auto lg:flex-wrap lg:items-center">
              {renderRunControl(
                'flex min-h-11 items-center justify-center gap-2 rounded-md border border-border bg-surface px-3 py-1.5 text-sm font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:bg-surface-alt disabled:text-muted sm:min-h-0',
              )}
              <Show when={showSettingsLink()}>
                <A
                  href={settingsTabPath('system-ai-patrol')}
                  aria-label="Open Patrol settings"
                  title="Open Patrol settings"
                  class="flex min-h-11 items-center justify-center gap-2 rounded-md border border-transparent px-3 py-1.5 text-sm font-medium text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
                >
                  <SettingsIcon class="h-4 w-4" aria-hidden="true" />
                  Settings
                </A>
              </Show>
            </div>
          </Show>
        </div>

        <span id={PATROL_OPERATIONS_LOOP_ANCHOR} class="sr-only" aria-hidden="true" />
        {/* A licensed install on the community build reads "Watch only" above.
            The reason and the way out stay on the page, not inside the
            collapsed mode section, where nobody who just paid would look. */}
        <Show when={showAutonomyAvailabilityPrompt()}>
          <div
            data-testid="patrol-runtime-required-notice"
            class="border-t border-border-subtle px-1 py-3 sm:px-2"
          >
            <div class="flex flex-col gap-3 rounded-md border border-blue-200 bg-blue-50 px-3 py-3 dark:border-blue-800 dark:bg-blue-950/40 sm:flex-row sm:items-center sm:justify-between">
              <div class="min-w-0">
                <p class="text-sm font-semibold text-blue-950 dark:text-blue-100">
                  {autonomyAvailability().title}
                </p>
                <p class="mt-1 text-xs leading-5 text-blue-800 dark:text-blue-200">
                  {autonomyAvailability().body}
                </p>
              </div>
              <Show when={showAutonomyUpgradeAction() && autonomyAvailability().destination?.href}>
                <UpgradeButtonLink
                  destination={autonomyAvailability().destination!}
                  size="sm"
                  mobileFullWidth={false}
                  class="shrink-0"
                >
                  {autonomyAvailability().actionLabel}
                  <ArrowRightIcon class="h-4 w-4" aria-hidden="true" />
                </UpgradeButtonLink>
              </Show>
            </div>
          </div>
        </Show>
        <Show when={shouldShowAutonomyActionColumn()}>
          <details ref={setModeDisclosure} class="border-t border-border-subtle px-1 py-1 sm:px-2">
            <summary class="min-h-11 cursor-pointer text-xs font-medium text-muted focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0">
              Mode and automation
            </summary>
            <div class="pt-3">
              {renderAutonomyPolicyControl({
                ariaLabel: 'Patrol mode',
                layoutClass: 'flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between',
                controlClass: 'w-full lg:w-136',
              })}
            </div>
          </details>
        </Show>
        <Show when={state.patrolEnabledLocal() && !state.shouldShowPatrolSetupOnly()}>
          <PatrolCommandAccessStrip
            autonomyLevel={effectiveAutonomyLevel()}
            readOnly={!canOpenInfrastructure()}
          />
        </Show>
        <Show
          when={canManagePatrolSettings() && state.defaultModeApplied() && !state.autoFixLocked()}
        >
          <div
            role="status"
            data-testid="patrol-default-mode-notice"
            class="flex flex-col gap-3 border-t border-border-subtle px-1 py-3 sm:flex-row sm:items-center sm:justify-between sm:px-2"
          >
            <div class="min-w-0">
              <p class="text-sm font-medium text-base-content">
                Pro investigates new warning and critical findings by default.
              </p>
              <p class="mt-1 max-w-3xl text-xs leading-5 text-muted">
                Patrol works out the cause and proposes a fix. Nothing changes without your
                approval. Investigations use your AI provider and count toward your 30-day budget.
              </p>
            </div>
            <div class="flex shrink-0 flex-wrap gap-2">
              <Button
                size="sm"
                variant="secondary"
                disabled={state.isUpdatingAutonomy()}
                onClick={() => void state.handleAutonomyChange('approval')}
              >
                Keep Ask first
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={state.isUpdatingAutonomy()}
                onClick={() => void state.handleAutonomyChange('monitor')}
              >
                Switch to Watch only
              </Button>
            </div>
          </div>
        </Show>
      </section>
    </div>
  );
}
