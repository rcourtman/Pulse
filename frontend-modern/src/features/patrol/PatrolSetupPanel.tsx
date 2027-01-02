import { createEffect, createResource, createSignal, onCleanup, Show } from 'solid-js';
import CheckCircleIcon from 'lucide-solid/icons/check-circle-2';
import CircleAlertIcon from 'lucide-solid/icons/circle-alert';
import { AIAPI } from '@/api/ai';
import { getPatrolCostPreview, getPatrolModelGuidance } from '@/api/aiPatrolCost';
import { runPatrolModelReadiness } from '@/api/patrol';
import { settingsTabPath } from '@/components/Settings/settingsNavigationModel';
import { ChatGPTSignIn } from '@/components/Settings/ChatGPTSignIn';
import { getAIProviderConfig, isChatGPTSignInOffered } from '@/components/Settings/aiSettingsModel';
import { Button } from '@/components/shared/Button';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { formControl, formHelpText, formLabel } from '@/components/shared/Form';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SelectionCardGroup } from '@/components/shared/SelectionCardGroup';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { syncAIRuntimeSettings } from '@/stores/aiRuntimeState';
import { splitModelRoute } from '@/utils/aiPatrolCostPresentation';
import { logger } from '@/utils/logger';
import {
  buildPatrolSetupConnectRequest,
  buildPatrolSetupModelRequest,
  getPatrolSetupApiKeyIssue,
  getPatrolSetupCheckVerdict,
  getPatrolSetupCostLine,
  getPatrolSetupInitialProvider,
  getPatrolSetupIntervalAdjust,
  getPatrolSetupNoModelMessage,
  getPatrolSetupOllamaHint,
  getPatrolSetupOllamaUrlIssue,
  getPatrolSetupProviderFailure,
  getPatrolSetupSuggestedRoute,
  PATROL_SETUP_DEFAULT_OLLAMA_URL,
  PATROL_SETUP_PROVIDER_OPTIONS,
  pickPatrolSetupModel,
  type PatrolSetupApiKeyIssue,
  type PatrolSetupCheckVerdict,
  type PatrolSetupPhase,
  type PatrolSetupProvider,
} from './patrolSetupModel';

const errorText = (error: unknown, fallback: string) =>
  error instanceof Error && error.message.trim() ? error.message.trim() : fallback;

const describedBy = (...ids: Array<string | false | null | undefined>) =>
  ids.filter(Boolean).join(' ') || undefined;

function SetupFieldIssue(props: {
  id: string;
  message: string;
  actionLabel?: string;
  disabled?: boolean;
  onAction?: () => void;
}) {
  return (
    <div
      id={props.id}
      role="alert"
      class="mt-1.5 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100"
    >
      <span class="min-w-0 flex-1 break-words">{props.message}</span>
      <Show when={props.actionLabel && props.onAction}>
        <button
          type="button"
          disabled={props.disabled}
          onClick={props.onAction}
          class="min-h-11 shrink-0 rounded-sm border border-current/30 bg-surface px-2.5 py-1 text-xs font-medium hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0"
        >
          {props.actionLabel}
        </button>
      </Show>
    </div>
  );
}

export function PatrolSetupPanel(props: {
  /** Provider Patrol readiness names, such as the one whose key was refused. */
  readinessProvider?: string;
  /** Keep the panel mounted while setup runs, whatever polling reports. */
  onStart: () => void;
  /** Re-read Patrol state once setup is finished. */
  onDone: () => void;
  /** Re-read Patrol state, then start the first run. */
  onRunPatrol: () => void;
}) {
  const [provider, setProvider] = createSignal<PatrolSetupProvider>(
    getPatrolSetupInitialProvider(props.readinessProvider),
  );
  const [apiKey, setApiKey] = createSignal('');
  const [ollamaUrl, setOllamaUrl] = createSignal(PATROL_SETUP_DEFAULT_OLLAMA_URL);
  const [ollamaUrlEdited, setOllamaUrlEdited] = createSignal(false);
  const [phase, setPhase] = createSignal<PatrolSetupPhase>('idle');
  const [error, setError] = createSignal('');
  const [modelId, setModelId] = createSignal('');
  const [verdict, setVerdict] = createSignal<PatrolSetupCheckVerdict | null>(null);
  let checkAbort: AbortController | undefined;
  onCleanup(() => checkAbort?.abort());

  const [guidance] = createResource(() => getPatrolModelGuidance().catch(() => null));
  const suggestedRoute = () => getPatrolSetupSuggestedRoute(provider(), guidance());
  const [costPreview] = createResource(suggestedRoute, (model) =>
    model ? getPatrolCostPreview({ model }).catch(() => null) : null,
  );
  const costLine = () => getPatrolSetupCostLine(costPreview(), costPreview()?.interval_minutes);
  const [saved] = createResource(() => AIAPI.getSettings().catch(() => null));
  createEffect(() => {
    const savedUrl = saved()?.ollama_base_url?.trim();
    if (!ollamaUrlEdited() && savedUrl) setOllamaUrl(savedUrl);
  });
  const [signedIn, setSignedIn] = createSignal(false);
  const options = () =>
    isChatGPTSignInOffered(saved() ?? null)
      ? PATROL_SETUP_PROVIDER_OPTIONS
      : PATROL_SETUP_PROVIDER_OPTIONS.filter((option) => option.value !== 'chatgpt');
  const providerConfig = () => getAIProviderConfig(provider());
  const busy = () => phase() === 'connecting' || phase() === 'checking';
  const apiKeyIssue = () => getPatrolSetupApiKeyIssue(provider(), apiKey());
  const ollamaUrlIssue = () =>
    provider() === 'ollama' ? getPatrolSetupOllamaUrlIssue(ollamaUrl()) : null;
  const connectRequest = () =>
    buildPatrolSetupConnectRequest(provider(), {
      apiKey: apiKey(),
      ollamaUrl: ollamaUrl(),
      signedIn: signedIn() || Boolean(saved()?.chatgpt_connected),
    });

  const selectProvider = (next: PatrolSetupProvider) => {
    setProvider(next);
    setApiKey('');
    setError('');
    setModelId('');
    setVerdict(null);
    if (phase() === 'failed') setPhase('idle');
  };

  const applyApiKeyFix = (issue: PatrolSetupApiKeyIssue) => {
    if (issue.suggestedProvider) {
      const nextKey = issue.suggestedApiKey ?? apiKey().trim();
      selectProvider(issue.suggestedProvider);
      setApiKey(nextKey);
    } else if (issue.suggestedApiKey) {
      setApiKey(issue.suggestedApiKey);
    }
  };

  const runCheck = async (model: string) => {
    checkAbort?.abort();
    const controller = new AbortController();
    checkAbort = controller;
    setPhase('checking');
    setError('');
    try {
      const result = await runPatrolModelReadiness({ model }, controller.signal);
      if (controller.signal.aborted) return;
      const next = getPatrolSetupCheckVerdict(result);
      setVerdict(next);
      setPhase(next.ready ? 'ready' : 'failed');
    } catch (err) {
      if (controller.signal.aborted) return;
      setVerdict(getPatrolSetupCheckVerdict(null));
      setError(errorText(err, ''));
      setPhase('failed');
    }
  };

  const connect = async (event?: Event) => {
    event?.preventDefault();
    const request = connectRequest();
    if (!request || busy()) return;
    props.onStart();
    setPhase('connecting');
    setError('');
    setVerdict(null);
    try {
      const connected = await AIAPI.updateSettings(request);
      syncAIRuntimeSettings(connected);
      void aiAvailabilityStore.refreshEnabledFromServer();
      // The key is saved now; keep it out of the page.
      setApiKey('');

      // The model list hides a rejected key behind an empty list, so ask the
      // provider directly first, the same test Provider & Models runs.
      const refused = getPatrolSetupProviderFailure(
        providerConfig().title,
        await AIAPI.testProvider(provider()),
      );
      if (refused) {
        setError(refused);
        setPhase('failed');
        return;
      }

      const listed = await AIAPI.getModels();
      const picked = pickPatrolSetupModel(provider(), listed.models ?? [], guidance());
      if (!picked) {
        setError(
          listed.error?.trim()
            ? `${providerConfig().title} did not return its models: ${listed.error.trim()}`
            : getPatrolSetupNoModelMessage(provider(), suggestedRoute()),
        );
        setPhase('failed');
        return;
      }

      const savedInterval = connected.patrol_interval_minutes ?? 360;
      const projection = await getPatrolCostPreview({ model: picked }).catch(() => null);
      const updated = await AIAPI.updateSettings(
        buildPatrolSetupModelRequest(picked, {
          sharedModel: connected.model ?? '',
          intervalAdjust: getPatrolSetupIntervalAdjust(projection, savedInterval),
        }),
      );
      syncAIRuntimeSettings(updated);
      setModelId(picked);
      await runCheck(picked);
    } catch (err) {
      logger.debug('[PatrolSetup] Setup failed', err);
      setError(errorText(err, 'Pulse could not save the provider settings.'));
      setPhase('failed');
    }
  };

  const modelLabel = () => splitModelRoute(modelId()).model;

  return (
    <div class="space-y-4" data-testid="patrol-setup-panel">
      <Show
        when={phase() !== 'ready'}
        fallback={
          <div class="space-y-3" role="status" data-testid="patrol-setup-ready">
            <InlineNotice tone="success" icon={<CheckCircleIcon />}>
              <p class="font-medium">{verdict()?.headline}</p>
              <p class="text-xs">
                {modelLabel()}: {verdict()?.detail}
              </p>
            </InlineNotice>
            <div class="flex flex-wrap gap-2">
              <Button type="button" variant="primary" size="sm" onClick={() => props.onRunPatrol()}>
                Run Patrol now
              </Button>
              <Button type="button" variant="secondary" size="sm" onClick={() => props.onDone()}>
                Done
              </Button>
            </div>
          </div>
        }
      >
        <form class="space-y-4" onSubmit={(event) => void connect(event)}>
          <p class="text-sm leading-6 text-base-content">
            Choose where the model comes from. Pulse picks a suitable one and tests it before Patrol
            uses it.
          </p>
          <SelectionCardGroup
            options={options()}
            value={provider()}
            onChange={selectProvider}
            variant="compact"
            disabled={busy()}
          />
          <Show when={provider() === 'chatgpt'}>
            <ChatGPTSignIn
              connected={Boolean(saved()?.chatgpt_connected)}
              disabled={busy()}
              hideDismiss
              onSignedIn={() => {
                setSignedIn(true);
                void connect();
              }}
            />
          </Show>
          <Show
            when={provider() === 'ollama'}
            fallback={
              <div hidden={provider() === 'chatgpt'}>
                <label for="patrol-setup-api-key" class={formLabel}>
                  {providerConfig().title} API key
                </label>
                <input
                  id="patrol-setup-api-key"
                  type="password"
                  autocomplete="off"
                  class={formControl}
                  value={apiKey()}
                  placeholder={providerConfig().placeholder}
                  disabled={busy()}
                  aria-invalid={apiKeyIssue() ? 'true' : undefined}
                  aria-describedby={describedBy(
                    'patrol-setup-api-key-help',
                    apiKeyIssue() && 'patrol-setup-api-key-issue',
                  )}
                  onInput={(event) => setApiKey(event.currentTarget.value)}
                />
                <Show when={apiKeyIssue()}>
                  {(issue) => (
                    <SetupFieldIssue
                      id="patrol-setup-api-key-issue"
                      message={issue().message}
                      actionLabel={issue().actionLabel}
                      disabled={busy()}
                      onAction={
                        issue().suggestedProvider || issue().suggestedApiKey
                          ? () => applyApiKeyFix(issue())
                          : undefined
                      }
                    />
                  )}
                </Show>
                <p id="patrol-setup-api-key-help" class={formHelpText}>
                  <ExternalTextLink href={providerConfig().actionLinkHref}>
                    Get an API key from {providerConfig().title}
                  </ExternalTextLink>
                </p>
              </div>
            }
          >
            <div>
              <label for="patrol-setup-ollama-url" class={formLabel}>
                Ollama server URL
              </label>
              <input
                id="patrol-setup-ollama-url"
                type="text"
                inputMode="url"
                spellcheck={false}
                autocapitalize="off"
                class={`${formControl} font-mono`}
                value={ollamaUrl()}
                disabled={busy()}
                aria-invalid={ollamaUrlIssue() ? 'true' : undefined}
                aria-describedby={describedBy(
                  'patrol-setup-ollama-url-help',
                  ollamaUrlIssue() && 'patrol-setup-ollama-url-issue',
                )}
                onInput={(event) => {
                  setOllamaUrlEdited(true);
                  setOllamaUrl(event.currentTarget.value);
                }}
              />
              <Show when={ollamaUrlIssue()}>
                {(issue) => (
                  <SetupFieldIssue
                    id="patrol-setup-ollama-url-issue"
                    message={issue().message}
                    actionLabel={issue().actionLabel}
                    disabled={busy()}
                    onAction={
                      issue().suggestedUrl
                        ? () => {
                            setOllamaUrlEdited(true);
                            setOllamaUrl(issue().suggestedUrl!);
                          }
                        : undefined
                    }
                  />
                )}
              </Show>
              <p id="patrol-setup-ollama-url-help" class={formHelpText}>
                {getPatrolSetupOllamaHint(suggestedRoute())}
              </p>
            </div>
          </Show>
          <Show when={suggestedRoute()}>
            <div class="text-xs leading-5 text-muted" data-testid="patrol-setup-cost">
              <p>
                Model:{' '}
                <span class="font-medium text-base-content">
                  {splitModelRoute(suggestedRoute()).model}
                </span>
              </p>
              <Show when={costLine()}>
                <p>{costLine()}</p>
              </Show>
            </div>
          </Show>

          <Show when={phase() === 'failed'}>
            <InlineNotice
              tone="danger"
              role="alert"
              icon={<CircleAlertIcon />}
              data-testid="patrol-setup-error"
            >
              <Show when={verdict()}>
                <p class="font-medium">{verdict()?.headline}</p>
                <p class="text-xs">{verdict()?.detail}</p>
              </Show>
              <Show when={error()}>
                <p class="text-xs">{error()}</p>
              </Show>
            </InlineNotice>
          </Show>
          <Show when={phase() === 'checking'}>
            <p class="text-xs text-muted" role="status">
              Testing {modelLabel()} with a Patrol check on sample data. This can take up to two
              minutes.
            </p>
          </Show>

          <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
            {/* The ChatGPT sign-in has a button of its own and carries on from there. */}
            <Show when={provider() !== 'chatgpt' || connectRequest()}>
              <Button
                type="submit"
                variant="primary"
                size="sm"
                isLoading={phase() === 'connecting'}
                disabled={busy() || !connectRequest()}
              >
                {phase() === 'connecting' ? 'Connecting' : 'Connect and check'}
              </Button>
            </Show>
            <Show when={modelId() && phase() !== 'connecting'}>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                isLoading={phase() === 'checking'}
                disabled={busy()}
                onClick={() => void runCheck(modelId())}
              >
                Check {modelLabel()} again
              </Button>
            </Show>
            <a
              href={settingsTabPath('system-ai')}
              class="inline-flex min-h-11 items-center rounded-xs text-xs font-medium text-blue-700 hover:underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
            >
              Other providers and model choice
            </a>
          </div>
        </form>
      </Show>
    </div>
  );
}

export default PatrolSetupPanel;
