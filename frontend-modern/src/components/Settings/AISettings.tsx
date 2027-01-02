import { Component, For, createMemo, createUniqueId, Show } from 'solid-js';
import { useNavigate } from '@solidjs/router';
import {
  PATROL_SCHEDULE_MANUAL_ONLY,
  PATROL_SCHEDULE_OFF,
  formatPatrolSchedule,
  savedPatrolSchedule,
} from './patrolSchedule';
import { AISettingsDialogs } from '@/components/Settings/AISettingsDialogs';
import {
  AIModelOverrideField,
  AIModelSelectionSection,
} from '@/components/Settings/AIModelSelectionSection';
import { AIProviderRuntimeControlsSection } from '@/components/Settings/AIRuntimeControlsSection';
import { AISettingsStatusAndActions } from '@/components/Settings/AISettingsStatusAndActions';
import {
  normalizePatrolReasoningEffort,
  useAISettingsState,
} from '@/components/Settings/useAISettingsState';
import { FormSelect } from '@/components/shared/FormSelect';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import { UpgradeLink } from '@/components/shared/UpgradeLink';
import { PatrolRoundsSetting } from '@/features/patrol/PatrolRoundsSetting';
import { PATROL_PATH } from '@/routing/resourceLinks';
import {
  PATROL_ALERT_ANALYSIS_FEATURE_KEY,
  getPatrolAlertAnalysisAvailabilityPresentation,
  getPatrolAutonomyAvailabilityPresentation,
} from '@/features/patrol/patrolAutonomyAvailability';
import { getRuntimeCapabilityBlock, hasFeature, runtimeCapabilities } from '@/stores/license';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import {
  getPatrolCostPresentation,
  getPatrolIntervalCostHint,
} from '@/utils/aiPatrolCostPresentation';
import {
  AI_SETTINGS_PANEL_TITLE,
  getAISettingsLoadingState,
  getAISettingsLoadErrorMessage,
  getAISettingsRetryLabel,
} from '@/utils/aiSettingsPresentation';

type AISettingsPage = 'provider' | 'patrol';

const AI_SETTINGS_PAGE_META: Record<
  AISettingsPage,
  {
    saveErrorFallback: string;
    savedLabel: string;
    saveLabel: string;
    savingLabel: string;
    title: string;
  }
> = {
  provider: {
    saveErrorFallback: 'Unable to save Provider & Models settings.',
    savedLabel: 'Provider & Models settings saved',
    saveLabel: 'Save provider settings',
    savingLabel: 'Saving provider settings...',
    title: AI_SETTINGS_PANEL_TITLE,
  },
  patrol: {
    saveErrorFallback: 'Unable to save Patrol settings.',
    savedLabel: 'Patrol settings saved',
    saveLabel: 'Save Patrol settings',
    savingLabel: 'Saving Patrol settings...',
    title: 'Patrol',
  },
};

const PATROL_INTERVAL_CHOICES = [
  PATROL_SCHEDULE_OFF,
  PATROL_SCHEDULE_MANUAL_ONLY,
  60,
  180,
  360,
  720,
  1440,
];

const ProviderSettingsContent: Component<{ state: ReturnType<typeof useAISettingsState> }> = (
  props,
) => (
  <div class="space-y-6 p-4 sm:p-6">
    <AIModelSelectionSection state={props.state} />
    <AIProviderRuntimeControlsSection state={props.state} />
  </div>
);

const PatrolSettingsContent: Component<{ state: ReturnType<typeof useAISettingsState> }> = (
  props,
) => {
  const navigate = useNavigate();
  const patrolModeAvailability = createMemo(() =>
    getPatrolAutonomyAvailabilityPresentation({
      autoFixLocked: !hasFeature('ai_autofix'),
      commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
      // Settings is where an operator goes looking: plan-locked lines here
      // always link to Plans & Billing. Demo and white-label runtimes hide
      // commercial surfaces, which wins inside the presentation.
      upgradePromptsHidden: false,
      runtimeCapabilityBlock: getRuntimeCapabilityBlock('ai_autofix'),
      runtime: runtimeCapabilities()?.runtime,
      planUpgradeDestination: getUpgradeActionDestination('ai_autofix'),
    }),
  );
  const isPlanLockedPatrol = createMemo(() => patrolModeAvailability().kind === 'plan_locked');
  // Under "Critical only" a warning still gets one Patrol look once it has
  // stayed active, in the modes that investigate. The delay and the hourly
  // limit are the server's (internal/ai/unified/bridge.go). Installs that can
  // only run Watch only never get these runs, so the line stays hidden there.
  const sustainedAlertHelp = createMemo(() =>
    patrolModeAvailability().kind === 'available' &&
    props.state.form.patrolAlertTriggerMinSeverity === 'critical'
      ? 'In Ask first and Autopilot, Patrol also looks at warnings that stay active for 10 minutes, at most 4 an hour.'
      : undefined,
  );
  const alertAnalysisAvailability = createMemo(() =>
    getPatrolAlertAnalysisAvailabilityPresentation({
      alertAnalysisLocked: props.state.alertAnalysisLocked(),
      commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
      upgradePromptsHidden: false,
      runtimeCapabilityBlock: getRuntimeCapabilityBlock(PATROL_ALERT_ANALYSIS_FEATURE_KEY),
      runtime: runtimeCapabilities()?.runtime,
      planUpgradeDestination: getUpgradeActionDestination(PATROL_ALERT_ANALYSIS_FEATURE_KEY),
    }),
  );
  const alertAnalysisLockId = createUniqueId();
  // Pulse accepts any schedule from 10 minutes up, so one saved outside this
  // list (through the API or an older version) keeps an entry of its own.
  const intervalChoices = createMemo(() => {
    const extra = [
      props.state.form.patrolIntervalMinutes,
      savedPatrolSchedule(props.state.settings()),
    ];
    return [...new Set([...PATROL_INTERVAL_CHOICES, ...extra])].sort((a, b) => a - b);
  });

  const startsNothingByItself = () =>
    props.state.form.patrolIntervalMinutes <= PATROL_SCHEDULE_MANUAL_ONLY;

  return (
    <div class="space-y-6 p-4 sm:p-6">
      <PatrolRoundsSetting />
      <h3 class="text-sm font-semibold text-base-content">AI checks</h3>
      <div class="rounded-md border border-border bg-surface-alt p-4">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h4 class="text-sm font-semibold text-base-content">Patrol mode</h4>
            <p class="mt-1 text-xs text-muted">
              <Show
                when={isPlanLockedPatrol()}
                fallback="Choose on the Patrol page how much Patrol's AI may do by itself."
              >
                Patrol's AI runs in Watch only here. It looks and tells you what it found, and
                changes nothing.
              </Show>
            </p>
          </div>
          <button
            type="button"
            class="inline-flex min-h-10 items-center justify-center rounded-md border border-blue-300 px-3 py-2 text-sm font-medium text-blue-700 hover:bg-blue-50 dark:border-blue-700 dark:text-blue-300 dark:hover:bg-blue-900/25 sm:min-h-9"
            onClick={() => navigate(PATROL_PATH)}
          >
            Open Patrol
          </button>
        </div>
      </div>

      <div class="grid gap-4 lg:grid-cols-2">
        <FormSelect
          id="ai-patrol-schedule"
          label="How often"
          value={String(props.state.form.patrolIntervalMinutes)}
          onChange={(event) =>
            props.state.setForm('patrolIntervalMinutes', parseInt(event.currentTarget.value, 10))
          }
          disabled={props.state.saving()}
          fieldClass="gap-2"
          labelClass="text-xs font-medium text-muted"
          selectBaseClass="w-full min-h-10 rounded-md border border-border bg-surface px-3 py-2 text-sm"
        >
          <For each={intervalChoices()}>
            {(minutes) => {
              const hint = () =>
                getPatrolIntervalCostHint(props.state.patrolCostPreview(), minutes);
              return (
                <option
                  value={minutes}
                  selected={minutes === props.state.form.patrolIntervalMinutes}
                >
                  {formatPatrolSchedule(minutes)}
                  {hint() ? ` (${hint()})` : ''}
                </option>
              );
            }}
          </For>
        </FormSelect>

        <div class="rounded-md border border-border bg-surface-alt p-3">
          <p class="text-xs font-medium text-base-content">Current setting</p>
          <p class="mt-1 text-sm text-muted">
            {formatPatrolSchedule(props.state.form.patrolIntervalMinutes)}
          </p>
          <Show
            when={
              props.state.form.patrolIntervalMinutes !== PATROL_SCHEDULE_OFF &&
              getPatrolCostPresentation(props.state.patrolCostPreview())
            }
          >
            {(cost) => (
              <p class="mt-1 text-xs text-muted" data-testid="patrol-schedule-cost">
                {cost().headline}
                {props.state.patrolCostPreview()?.pricing_known
                  ? ` with ${props.state.effectivePatrolModel()}`
                  : ''}
                .
                <Show when={props.state.patrolCostPreview()?.billed_per_token}>
                  {' '}
                  Estimate. The Patrol model section below shows the assumptions.
                </Show>
              </p>
            )}
          </Show>
          <Show when={props.state.patrolIntervalAutoAdjust()}>
            {(adjust) => (
              <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">
                Changed from {formatPatrolSchedule(adjust().from).toLowerCase()} to keep the
                per-token bill down. Pick another option above to override it.
              </p>
            )}
          </Show>
        </div>
      </div>

      <div class="space-y-3">
        <h4 class="text-sm font-semibold text-base-content">Also look when</h4>
        <Show when={startsNothingByItself()}>
          <p class="text-xs text-muted" data-testid="patrol-triggers-paused">
            {props.state.form.patrolIntervalMinutes === PATROL_SCHEDULE_OFF
              ? 'AI checks are off, so Patrol does not look at alerts or unusual readings.'
              : 'With Manual only, Patrol looks when you select Run AI check. It does not look at alerts or unusual readings by itself.'}
          </p>
        </Show>

        <div class="grid gap-3 lg:grid-cols-2">
          <div class="rounded-md border border-border bg-surface-alt p-3">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium text-base-content">An alert starts or clears</p>
                <p class="mt-1 text-xs text-muted">Patrol looks at what the alert is about.</p>
              </div>
              <Toggle
                checked={props.state.form.patrolAlertTriggers && !startsNothingByItself()}
                onChange={(event) =>
                  props.state.setForm('patrolAlertTriggers', event.currentTarget.checked)
                }
                disabled={props.state.saving() || startsNothingByItself()}
                ariaLabel="Look when an alert starts or clears"
              />
            </div>

            <Show when={props.state.form.patrolAlertTriggers && !startsNothingByItself()}>
              <FormSelect
                id="ai-patrol-alert-min-severity"
                label="Look right away for"
                value={props.state.form.patrolAlertTriggerMinSeverity}
                onChange={(event) =>
                  props.state.setForm(
                    'patrolAlertTriggerMinSeverity',
                    event.currentTarget.value === 'warning' ? 'warning' : 'critical',
                  )
                }
                disabled={props.state.saving()}
                fieldClass="mt-3 gap-2"
                labelClass="text-xs font-medium text-muted"
                selectBaseClass="w-full min-h-10 rounded-md border border-border bg-surface px-3 py-2 text-sm"
                help={sustainedAlertHelp()}
              >
                <option value="critical">Critical only</option>
                <option value="warning">Warning and critical</option>
              </FormSelect>
            </Show>
          </div>

          <div class="rounded-md border border-border bg-surface-alt p-3">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium text-base-content">Something behaves unlike before</p>
                <p class="mt-1 text-xs text-muted">Pulse learns what is normal for each reading.</p>
              </div>
              <Toggle
                checked={props.state.form.patrolAnomalyTriggers && !startsNothingByItself()}
                onChange={(event) =>
                  props.state.setForm('patrolAnomalyTriggers', event.currentTarget.checked)
                }
                disabled={props.state.saving() || startsNothingByItself()}
                ariaLabel="Look when something behaves unlike before"
              />
            </div>
          </div>

          <div class="rounded-md border border-border bg-surface-alt p-3 lg:col-span-2">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium text-base-content">Container update risk</p>
                <p class="mt-1 text-xs text-muted">
                  When a container update waits, say how risky it is to install.
                </p>
                <Show when={alertAnalysisAvailability().locked}>
                  <p id={alertAnalysisLockId} class="mt-1 text-xs text-muted">
                    <span class="font-medium text-base-content">
                      {alertAnalysisAvailability().title}.
                    </span>{' '}
                    {alertAnalysisAvailability().body}
                    <Show when={alertAnalysisAvailability().destination}>
                      {(destination) => (
                        <>
                          {' '}
                          <UpgradeLink
                            class="font-medium text-blue-600 hover:underline dark:text-blue-400"
                            destination={destination()}
                          >
                            {alertAnalysisAvailability().actionLabel}
                          </UpgradeLink>
                        </>
                      )}
                    </Show>
                  </p>
                </Show>
              </div>
              <Toggle
                checked={props.state.form.alertTriggeredAnalysis}
                onChange={(event) =>
                  props.state.setForm('alertTriggeredAnalysis', event.currentTarget.checked)
                }
                disabled={props.state.saving() || alertAnalysisAvailability().locked}
                ariaLabel="Enable container update risk analysis"
                ariaDescribedBy={
                  alertAnalysisAvailability().locked ? alertAnalysisLockId : undefined
                }
              />
            </div>
          </div>
        </div>
      </div>

      <div class="space-y-3">
        <h4 class="text-sm font-semibold text-base-content">Notifications</h4>
        <div class="rounded-md border border-border bg-surface-alt p-3">
          <div class="flex items-center justify-between gap-3">
            <div>
              <p class="text-sm font-medium text-base-content">Tell me about new problems</p>
              <p class="mt-1 text-xs text-muted">
                Through your alert channels, such as email and webhooks.
              </p>
            </div>
            <Toggle
              checked={props.state.form.patrolFindingNotifications}
              onChange={(event) =>
                props.state.setForm('patrolFindingNotifications', event.currentTarget.checked)
              }
              disabled={props.state.saving()}
              ariaLabel="Tell me about new problems"
            />
          </div>

          <Show when={props.state.form.patrolFindingNotifications}>
            <FormSelect
              id="ai-patrol-finding-notify-min-severity"
              label="How serious"
              value={props.state.form.patrolFindingNotifyMinSeverity}
              onChange={(event) =>
                props.state.setForm(
                  'patrolFindingNotifyMinSeverity',
                  event.currentTarget.value === 'critical' ? 'critical' : 'warning',
                )
              }
              disabled={props.state.saving()}
              fieldClass="mt-3 gap-2"
              labelClass="text-xs font-medium text-muted"
              selectBaseClass="w-full min-h-10 rounded-md border border-border bg-surface px-3 py-2 text-sm"
            >
              <option value="warning">Warning and critical</option>
              <option value="critical">Critical only</option>
            </FormSelect>
          </Show>
        </div>
      </div>

      <div class="space-y-3">
        <h4 class="text-sm font-semibold text-base-content">AI model</h4>
        <AIModelOverrideField state={props.state} kind="patrol" includePatrolReadiness>
          <div class="mt-3">
            <FormSelect
              id="ai-patrol-reasoning-effort"
              label="How much the model thinks"
              value={props.state.form.patrolReasoningEffort}
              onChange={(event) =>
                props.state.setForm(
                  'patrolReasoningEffort',
                  normalizePatrolReasoningEffort(event.currentTarget.value),
                )
              }
              disabled={props.state.saving()}
              fieldClass="gap-1.5"
              labelClass="text-xs font-medium text-muted"
              selectBaseClass="w-full min-h-10 rounded-md border border-border bg-surface px-3 py-2 text-sm text-base-content"
              help="More thinking can find more, and costs more. Choose None if the model's answers break off."
              helpClass="text-[11px] text-muted"
            >
              <option value="">Automatic</option>
              <option value="none">None</option>
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
            </FormSelect>
            <Show when={props.state.patrolReasoningEffortUnsaved()}>
              <p class="mt-1 text-[11px] text-amber-600 dark:text-amber-400" role="status">
                Save Patrol settings before running Check Patrol model so the check uses this
                reasoning effort.
              </p>
            </Show>
          </div>
        </AIModelOverrideField>
      </div>
    </div>
  );
};

const AISettingsPageContent: Component<{
  page: AISettingsPage;
  state: ReturnType<typeof useAISettingsState>;
}> = (props) => (
  <Show when={props.page === 'provider'} fallback={<PatrolSettingsContent state={props.state} />}>
    <ProviderSettingsContent state={props.state} />
  </Show>
);

export const AISettings: Component<{ page?: AISettingsPage }> = (props) => {
  const page = () => props.page ?? 'provider';
  const pageMeta = () => AI_SETTINGS_PAGE_META[page()];
  const state = useAISettingsState({
    get saveErrorFallback() {
      return pageMeta().saveErrorFallback;
    },
    get savedLabel() {
      return pageMeta().savedLabel;
    },
  });
  const isProviderPage = () => page() === 'provider';

  return (
    <>
      <div class="space-y-6">
        <SettingsPanel
          title={pageMeta().title}
          action={
            isProviderPage() ? (
              <Toggle
                checked={state.form.enabled}
                onChange={async (event) => {
                  const newValue = event.currentTarget.checked;
                  await state.handleEnableRequest(newValue);
                }}
                disabled={state.loading() || state.saving() || state.loadError()}
                containerClass="items-center gap-2"
                ariaLabel="Enable Pulse Intelligence"
                label={
                  <span class="text-xs font-medium text-muted">
                    {state.form.enabled ? 'Enabled' : 'Disabled'}
                  </span>
                }
              />
            ) : undefined
          }
          noPadding
        >
          <form class="divide-y divide-border" autocomplete="off" onSubmit={state.handleSave}>
            <Show when={state.loading()}>
              <div class="flex items-center gap-3 text-sm text-muted p-4 sm:p-6">
                <LoadingSpinner size="md" tone="current" />
                {getAISettingsLoadingState().text}
              </div>
            </Show>

            <Show when={!state.loading() && state.loadError()}>
              <div
                role="alert"
                aria-live="assertive"
                class="flex items-center justify-between gap-3 p-4 sm:p-6 bg-red-50 dark:bg-red-900/30 border-b border-red-200 dark:border-red-800"
              >
                <div class="flex items-center gap-2 text-sm text-red-700 dark:text-red-300">
                  <svg
                    class="h-4 w-4 shrink-0"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="2"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-2.5L13.732 4c-.77-.833-1.964-.833-2.732 0L4.082 16.5c-.77.833.192 2.5 1.732 2.5z"
                    />
                  </svg>
                  <span>{getAISettingsLoadErrorMessage()}</span>
                </div>
                <button
                  type="button"
                  class="shrink-0 px-3 py-1.5 text-sm font-medium text-red-700 dark:text-red-300 border border-red-300 dark:border-red-700 rounded-md hover:bg-red-100 dark:hover:bg-red-900/50"
                  onClick={() => state.loadSettings()}
                >
                  {getAISettingsRetryLabel()}
                </button>
              </div>
            </Show>

            <Show when={!state.loading() && !state.loadError()}>
              <AISettingsPageContent page={page()} state={state} />

              <AISettingsStatusAndActions
                saveLabel={pageMeta().saveLabel}
                savingLabel={pageMeta().savingLabel}
                state={state}
                showConnectionControls={isProviderPage()}
              />
            </Show>
          </form>
        </SettingsPanel>
      </div>

      <AISettingsDialogs
        settings={state.settings}
        showSetupModal={state.showSetupModal}
        setupProvider={state.setupProvider}
        setSetupProvider={state.setSetupProvider}
        setupApiKey={state.setupApiKey}
        setSetupApiKey={state.setSetupApiKey}
        setupOllamaUrl={state.setupOllamaUrl}
        setSetupOllamaUrl={state.setSetupOllamaUrl}
        setupSaving={state.setupSaving}
        handleChatGPTSignedIn={state.handleChatGPTSignedIn}
        handleCloseSetupModal={state.handleCloseSetupModal}
        handleSetupSubmit={state.handleSetupSubmit}
      />
    </>
  );
};

export const AIPatrolSettings: Component = () => <AISettings page="patrol" />;

export default AISettings;
