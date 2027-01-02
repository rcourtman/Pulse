import { Component, createSignal, createEffect, createMemo, onCleanup, Show, For } from 'solid-js';
import { t } from '@/i18n';
import { START_PATH } from '@/routing/resourceLinks';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { copyToClipboard } from '@/utils/clipboard';
import { logger } from '@/utils/logger';
import { apiFetchJSON } from '@/utils/apiClient';
import { getPulseBaseUrl } from '@/utils/url';
import { ActionIconButton } from '@/components/shared/Button';
import type { State } from '@/types/api';
import type { Resource } from '@/types/resource';
import type { LicenseRuntimeCapabilities, LicenseStatus } from '@/api/license';
import {
  buildInfrastructureOnboardingPath,
  buildInfrastructureWorkspacePath,
} from '@/components/Settings/infrastructureWorkspaceModel';
import { SELF_HOSTED_PRO_BILLING_PLAN_ROUTE } from '@/utils/pricingHandoff';
import type { WizardState } from '../SetupWizard';
import {
  buildSetupCompletionConnectedSystems,
  buildSetupCompletionViewModel,
  shouldShowSetupProActivationPointer,
} from './setupCompletionModel';

interface CompleteStepProps {
  state: WizardState;
  onComplete: (nextPath?: string) => void;
  connectedResourcesOverride?: readonly Resource[];
  proActivationOverride?: boolean;
}

const ADD_INFRASTRUCTURE_PATH = buildInfrastructureOnboardingPath('pick');
const AGENT_INSTALL_PATH = buildInfrastructureOnboardingPath('linux-host');
const INFRASTRUCTURE_WORKSPACE_PATH = buildInfrastructureWorkspacePath();

export const SetupCompletionPanel: Component<CompleteStepProps> = (props) => {
  const [copied, setCopied] = createSignal<'password' | 'admin-token' | null>(null);
  // A generated password is shown only here. Until it has been saved, leaving the
  // page would lose it, so the browser asks first.
  const [passwordAtRisk, setPasswordAtRisk] = createSignal(Boolean(props.state.passwordGenerated));
  createEffect(() => {
    if (!passwordAtRisk()) return;
    const askBeforeLeaving = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', askBeforeLeaving);
    onCleanup(() => window.removeEventListener('beforeunload', askBeforeLeaving));
  });
  const continueTo = (path: string) => {
    setPasswordAtRisk(false);
    props.onComplete(path);
  };
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  const [showCredentials, setShowCredentials] = createSignal(true);
  const [showProActivation, setShowProActivation] = createSignal(false);
  const [connectedSystems, setConnectedSystems] = createSignal<
    ReturnType<typeof buildSetupCompletionConnectedSystems>
  >([]);

  createEffect(() => {
    if (props.proActivationOverride !== undefined) {
      // Preview scenarios force the flag so browser proof stays deterministic
      // without touching live license endpoints.
      setShowProActivation(props.proActivationOverride);
      return;
    }

    void (async () => {
      try {
        const [capabilities, licenseStatus] = await Promise.all([
          apiFetchJSON<LicenseRuntimeCapabilities>('/api/license/runtime-capabilities', {
            headers: { 'X-API-Token': props.state.apiToken },
          }),
          apiFetchJSON<LicenseStatus>('/api/license/status', {
            headers: { 'X-API-Token': props.state.apiToken },
          }),
        ]);
        setShowProActivation(
          shouldShowSetupProActivationPointer({
            runtimeBuild: capabilities?.runtime?.build,
            licenseValid: licenseStatus?.valid,
          }),
        );
      } catch (error) {
        // A failed probe keeps the pointer hidden; community installs must
        // never see it because a license endpoint errored.
        logger.error('Failed to check Pro activation state:', error);
      }
    })();
  });

  createEffect(() => {
    if (props.connectedResourcesOverride !== undefined) {
      // Preview scenarios provide a static resource snapshot so browser proof
      // stays deterministic without depending on live runtime state.
      setConnectedSystems(buildSetupCompletionConnectedSystems(props.connectedResourcesOverride));
      return;
    }

    let pollInterval: number | undefined;
    let previousCount = 0;

    const checkForConnectedSystems = async () => {
      try {
        const state = await apiFetchJSON<State>('/api/state', {
          headers: {
            'X-API-Token': props.state.apiToken,
          },
        });
        const nextConnectedSystems = buildSetupCompletionConnectedSystems(state.resources || []);
        const totalConnectedSystems = nextConnectedSystems.length;
        const previousSystems = connectedSystems();
        const hasConnectionChanges =
          totalConnectedSystems !== previousSystems.length ||
          nextConnectedSystems.some((system, index) => {
            const previousSystem = previousSystems[index];
            return (
              !previousSystem ||
              previousSystem.id !== system.id ||
              previousSystem.name !== system.name ||
              previousSystem.typeLabel !== system.typeLabel ||
              previousSystem.host !== system.host ||
              previousSystem.connectionPath !== system.connectionPath
            );
          });

        if (hasConnectionChanges) {
          setConnectedSystems(nextConnectedSystems);
        }

        if (hasConnectionChanges || totalConnectedSystems !== previousCount) {
          previousCount = totalConnectedSystems;
        }
      } catch (error) {
        logger.error('Failed to check for connected systems:', error);
      }
    };

    pollInterval = window.setInterval(checkForConnectedSystems, 3000);
    void checkForConnectedSystems();

    onCleanup(() => {
      if (pollInterval) {
        window.clearInterval(pollInterval);
      }
    });
  });

  const handleCopy = async (type: 'password' | 'admin-token', value: string) => {
    const success = await copyToClipboard(value);
    if (success) {
      setCopied(type);
      if (type === 'password') setPasswordAtRisk(false);
      if (copiedTimer) clearTimeout(copiedTimer);
      copiedTimer = setTimeout(() => setCopied(null), 2000);
    }
  };

  onCleanup(() => {
    if (copiedTimer) clearTimeout(copiedTimer);
  });

  const downloadCredentials = () => {
    const baseUrl = getPulseBaseUrl();
    const infrastructureUrl = `${baseUrl.replace(/\/$/, '')}${ADD_INFRASTRUCTURE_PATH}`;
    const content = t('setup.completion.download.content', {
      generatedAt: new Date().toISOString(),
      baseUrl,
      username: props.state.username,
      password: props.state.password,
      apiToken: props.state.apiToken,
      infrastructureUrl,
    });

    const blob = new Blob([content], { type: 'text/plain' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `pulse-credentials-${Date.now()}.txt`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
    setPasswordAtRisk(false);
  };

  const handleOpenAddInfrastructure = () => {
    continueTo(ADD_INFRASTRUCTURE_PATH);
  };

  const handleOpenAgentInstall = () => {
    continueTo(AGENT_INSTALL_PATH);
  };

  const handleOpenInfrastructure = () => {
    continueTo(INFRASTRUCTURE_WORKSPACE_PATH);
  };

  // One thing to do next. The page it opens asks what to monitor.
  const simpleStart = () =>
    isFeatureAvailable('simpleStart') && !completionViewModel().hasConnectedSystems;

  const completionViewModel = createMemo(() => buildSetupCompletionViewModel(connectedSystems()));
  const sourceStrategyOptions = createMemo(() => [
    {
      title: t('setup.completion.sourceOptions.platformApi.title'),
      description: t('setup.completion.sourceOptions.platformApi.description'),
    },
    {
      title: t('setup.completion.sourceOptions.agent.title'),
      description: t('setup.completion.sourceOptions.agent.description'),
    },
    {
      title: t('setup.completion.sourceOptions.both.title'),
      description: t('setup.completion.sourceOptions.both.description'),
    },
  ]);

  return (
    <div class="max-w-2xl mx-auto bg-surface border border-border overflow-hidden relative rounded-md p-6 sm:p-8 text-center text-base-content">
      <div class="relative z-10">
        <div class="mb-8">
          <div class="inline-flex items-center justify-center w-16 h-16 rounded-full bg-emerald-100 dark:bg-emerald-900/25 text-emerald-600 dark:text-emerald-400 mb-6 border border-emerald-200 dark:border-emerald-800">
            <svg
              class="w-8 h-8"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              stroke-width="2"
            >
              <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
            </svg>
          </div>
          <h1 class="text-2xl sm:text-3xl font-bold tracking-tight text-base-content mb-2">
            {simpleStart() ? t('setup.completion.simple.title') : completionViewModel().heroTitle}
          </h1>
          <p class="text-slate-500 dark:text-emerald-300 font-light text-sm sm:text-base">
            {simpleStart()
              ? t('setup.completion.simple.description')
              : completionViewModel().heroDescription}
          </p>
        </div>

        <Show when={completionViewModel().hasConnectedSystems}>
          <div class="bg-emerald-50 dark:bg-emerald-900/25 rounded-md border border-emerald-200 dark:border-emerald-800 p-5 text-left mb-6">
            <h2 class="text-sm font-semibold text-emerald-800 dark:text-emerald-400 mb-3 flex items-center gap-2">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  stroke-width="2"
                  d="M5 13l4 4L19 7"
                />
              </svg>
              {completionViewModel().connectedSummaryLabel}
            </h2>
            <div class="space-y-2">
              <For each={connectedSystems()}>
                {(system) => (
                  <div class="flex items-center justify-between bg-surface rounded-md px-3 py-2.5 border border-border-subtle">
                    <div class="flex items-center gap-2.5">
                      <span class="w-2.5 h-2.5 bg-emerald-500 rounded-full"></span>
                      <span class="text-base-content text-sm font-medium">{system.name}</span>
                    </div>
                    <div class="flex items-center gap-2">
                      <span class="text-[10px] text-emerald-700 dark:text-emerald-300 bg-emerald-100 dark:bg-emerald-900/25 border border-emerald-200 dark:border-emerald-800 px-2 py-0.5 rounded-full font-medium">
                        {system.typeLabel}
                      </span>
                      <Show when={system.host}>
                        <span class="text-[10px] text-muted font-mono">{system.host}</span>
                      </Show>
                    </div>
                  </div>
                )}
              </For>
            </div>
          </div>
        </Show>

        <div class="bg-surface rounded-md border border-border mb-6 overflow-hidden">
          <button
            onClick={() => setShowCredentials(!showCredentials())}
            class="w-full p-4 sm:p-6 flex items-center justify-between gap-4 text-left hover:bg-surface-hover transition-colors group"
          >
            <div class="flex items-start gap-3">
              <div class="w-8 h-8 rounded-md bg-amber-50 dark:bg-amber-900/25 flex items-center justify-center border border-amber-100 dark:border-amber-800 shrink-0">
                <svg
                  class="w-4 h-4 text-amber-500"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z"
                  />
                </svg>
              </div>
              <div>
                <span class="text-base-content font-semibold text-sm flex items-center gap-2 flex-wrap">
                  {t('setup.completion.credentials.title')}
                  <span class="text-[10px] text-amber-700 dark:text-amber-400 bg-amber-100 dark:bg-amber-900/25 border border-amber-200 dark:border-amber-800 px-2 py-0.5 rounded-full">
                    {t('setup.completion.credentials.badge')}
                  </span>
                </span>
                <p class="mt-1 text-xs text-muted max-w-xl">
                  {simpleStart()
                    ? t('setup.completion.simple.credentials')
                    : t('setup.completion.credentials.description', {
                        destination: completionViewModel().credentialsContinuationText,
                      })}
                </p>
              </div>
            </div>
            <svg
              class={`w-5 h-5 text-muted transition-transform duration-200 group-hover:text-base-content ${showCredentials() ? 'rotate-180' : ''}`}
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M19 9l-7 7-7-7"
              />
            </svg>
          </button>

          <Show when={showCredentials()}>
            <div class="px-4 pb-4 pt-0 sm:px-6 sm:pb-6 space-y-3 border-t border-border-subtle text-left">
              <div class="bg-surface-hover dark:bg-black border border-border rounded-md p-3 mt-4">
                <div class="text-[11px] font-medium text-muted mb-1 uppercase tracking-wider">
                  {t('setup.completion.credentials.usernameLabel')}
                </div>
                <div class="text-base-content font-mono text-sm">{props.state.username}</div>
              </div>

              <div class="bg-surface-hover dark:bg-black border border-border rounded-md p-3">
                <div class="text-[11px] font-medium text-muted mb-1 uppercase tracking-wider">
                  {t('setup.completion.credentials.passwordLabel')}
                </div>
                <div class="flex items-center justify-between">
                  <code
                    class="text-base-content font-mono text-sm break-all"
                    onCopy={() => setPasswordAtRisk(false)}
                  >
                    {props.state.password}
                  </code>
                  <ActionIconButton
                    label={t('setup.completion.action.copyPassword')}
                    tone="outline"
                    size="lg"
                    onClick={() => handleCopy('password', props.state.password)}
                    class="ml-3 min-h-10 min-w-10 sm:min-h-9 sm:min-w-9"
                  >
                    {copied() === 'password' ? (
                      <svg
                        class="w-4 h-4 text-emerald-500"
                        fill="none"
                        viewBox="0 0 24 24"
                        stroke="currentColor"
                      >
                        <path
                          stroke-linecap="round"
                          stroke-linejoin="round"
                          stroke-width="2"
                          d="M5 13l4 4L19 7"
                        />
                      </svg>
                    ) : (
                      <svg
                        class="w-4 h-4 text-muted"
                        fill="none"
                        viewBox="0 0 24 24"
                        stroke="currentColor"
                      >
                        <path
                          stroke-linecap="round"
                          stroke-linejoin="round"
                          stroke-width="2"
                          d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z"
                        />
                      </svg>
                    )}
                  </ActionIconButton>
                </div>
              </div>

              <div class="bg-surface-hover dark:bg-black border border-border rounded-md p-3">
                <div class="text-[11px] font-medium text-muted mb-1 uppercase tracking-wider">
                  {t('setup.completion.credentials.apiTokenLabel')}
                </div>
                <div class="flex items-center justify-between">
                  <code class="text-base-content font-mono text-xs break-all pr-4">
                    {props.state.apiToken}
                  </code>
                  <ActionIconButton
                    label={t('setup.completion.action.copyAdminToken')}
                    tone="outline"
                    size="lg"
                    onClick={() => handleCopy('admin-token', props.state.apiToken)}
                    class="ml-2 min-h-10 min-w-10 sm:min-h-9 sm:min-w-9"
                  >
                    {copied() === 'admin-token' ? (
                      <svg
                        class="w-4 h-4 text-emerald-500"
                        fill="none"
                        viewBox="0 0 24 24"
                        stroke="currentColor"
                      >
                        <path
                          stroke-linecap="round"
                          stroke-linejoin="round"
                          stroke-width="2"
                          d="M5 13l4 4L19 7"
                        />
                      </svg>
                    ) : (
                      <svg
                        class="w-4 h-4 text-muted"
                        fill="none"
                        viewBox="0 0 24 24"
                        stroke="currentColor"
                      >
                        <path
                          stroke-linecap="round"
                          stroke-linejoin="round"
                          stroke-width="2"
                          d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z"
                        />
                      </svg>
                    )}
                  </ActionIconButton>
                </div>
              </div>

              <button
                onClick={downloadCredentials}
                class="w-full mt-2 py-2.5 text-sm font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 flex items-center justify-center gap-1.5 bg-blue-50 dark:bg-blue-900/25 hover:bg-blue-100 dark:hover:bg-blue-900/25 rounded-md transition-colors border border-blue-100 dark:border-blue-900/25"
              >
                <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M12 10v6m0 0l-3-3m3 3l3-3m2 8H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z"
                  />
                </svg>
                {t('setup.completion.action.downloadCredentials')}
              </button>
            </div>
          </Show>
        </div>

        <Show when={showProActivation()}>
          <div class="bg-surface rounded-md border border-border p-5 sm:p-6 text-left mb-6">
            <h2 class="text-sm font-semibold text-base-content">
              {t('setup.completion.proActivation.title')}
            </h2>
            <p class="mt-1 text-xs text-muted">{t('setup.completion.proActivation.description')}</p>
            <button
              onClick={() => continueTo(SELF_HOSTED_PRO_BILLING_PLAN_ROUTE)}
              class="mt-3 inline-flex items-center justify-center gap-2 rounded-md border border-border px-4 py-2.5 text-sm font-medium text-base-content transition-colors hover:bg-surface-hover"
            >
              {t('setup.completion.proActivation.action')}
            </button>
          </div>
        </Show>

        <Show when={simpleStart()}>
          <button
            type="button"
            onClick={() => continueTo(START_PATH)}
            class="inline-flex w-full items-center justify-center rounded-md bg-blue-600 px-4 py-3 text-sm font-semibold text-white transition-colors hover:bg-blue-700 sm:w-auto sm:px-8"
          >
            {t('setup.completion.simple.action')}
          </button>
        </Show>

        <Show when={!simpleStart()}>
          <div
            aria-label={t('setup.completion.nextStep.ariaLabel')}
            class="bg-surface rounded-md border border-border p-5 sm:p-6 text-left mb-6"
          >
            <div class="flex items-start justify-between gap-4">
              <div>
                <h2 class="text-sm font-semibold text-base-content flex items-center gap-2">
                  <svg
                    class="w-4 h-4 text-blue-500"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M8 9l3 3-3 3m5 0h3M5 20h14a2 2 0 002-2V6a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"
                    />
                  </svg>
                  {completionViewModel().nextStepTitle}
                </h2>
              </div>
              <div class="rounded-xs bg-blue-50 px-2 py-1 text-[10px] font-medium text-blue-700 dark:bg-blue-900/25 dark:text-blue-300">
                {t('setup.completion.nextStep.badge')}
              </div>
            </div>
            <div class="mt-4 rounded-md border border-border bg-surface-alt p-4">
              <div class="text-[11px] font-medium uppercase tracking-wider text-muted">
                {t('setup.completion.nextStep.label')}
              </div>
              <div class="mt-2 text-sm text-base-content">
                {completionViewModel().nextStepSummary}
              </div>
              <div class="mt-2 text-xs text-muted">{completionViewModel().nextStepDetail}</div>
              <div class="mt-4 flex flex-col gap-3 sm:flex-row">
                <button
                  onClick={() =>
                    completionViewModel().primaryAction === 'infrastructure'
                      ? handleOpenInfrastructure()
                      : handleOpenAddInfrastructure()
                  }
                  class="inline-flex items-center justify-center gap-2 rounded-md bg-blue-600 px-4 py-3 text-sm font-semibold text-white transition-colors hover:bg-blue-700"
                >
                  {completionViewModel().primaryAction === 'infrastructure'
                    ? t('setup.completion.action.openInfrastructure')
                    : t('setup.completion.action.addInfrastructure')}
                </button>
                <Show when={completionViewModel().showAddInfrastructureAction}>
                  <button
                    onClick={handleOpenAddInfrastructure}
                    class="inline-flex items-center justify-center gap-2 rounded-md border border-border px-4 py-3 text-sm font-medium text-base-content transition-colors hover:bg-surface-hover"
                  >
                    {t('setup.completion.action.addInfrastructure')}
                  </button>
                </Show>
                <Show when={completionViewModel().showAgentInstallAction}>
                  <button
                    onClick={handleOpenAgentInstall}
                    class="inline-flex items-center justify-center gap-2 rounded-md border border-border px-4 py-3 text-sm font-medium text-base-content transition-colors hover:bg-surface-hover"
                  >
                    {t('setup.completion.action.installAgent')}
                  </button>
                </Show>
              </div>
              <div class="mt-4 border-t border-border-subtle pt-3">
                <div class="text-[11px] font-medium uppercase tracking-wider text-muted">
                  {t('setup.completion.sourceOptions.title')}
                </div>
                <ul class="mt-2 space-y-1.5 text-left">
                  <For each={sourceStrategyOptions()}>
                    {(option) => (
                      <li class="text-xs leading-snug">
                        <span class="font-semibold text-base-content">{option.title}</span>
                        <span class="text-muted">{': '}</span>
                        <span class="text-muted">{option.description}</span>
                      </li>
                    )}
                  </For>
                </ul>
              </div>
            </div>
          </div>
        </Show>
      </div>
    </div>
  );
};
