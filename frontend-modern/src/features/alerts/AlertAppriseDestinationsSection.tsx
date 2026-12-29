import { Show, createEffect, createSignal, createUniqueId, on } from 'solid-js';

import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { TlsVerificationWarningBanner } from '@/components/shared/TlsVerificationWarningBanner';
import { Toggle } from '@/components/shared/Toggle';
import { formControl, formField, formHelpText, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import {
  AlertDestinationTestResultBanner,
  createDestinationTestFocus,
} from '@/components/Alerts/AlertDestinationTestResultBanner';
import { DestinationSeveritySelect } from '@/components/Alerts/DestinationSeveritySelect';
import { parseAppriseTargets } from './helpers';
import type { UIAppriseConfig } from './types';
import { AlertDestinationOffSummary } from './AlertDestinationOffSummary';
import {
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_LABEL,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HELP,
  ALERT_DESTINATIONS_APPRISE_API_KEY_LABEL,
  ALERT_DESTINATIONS_APPRISE_API_KEY_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_HELP,
  ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_CLI_RUNTIME_HELP,
  ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_HELP,
  ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_LABEL,
  ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_MODE_CLI_LABEL,
  ALERT_DESTINATIONS_APPRISE_MODE_HTTP_LABEL,
  ALERT_DESTINATIONS_APPRISE_MODE_LABEL,
  ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE,
  ALERT_DESTINATIONS_APPRISE_PANEL_TITLE,
  ALERT_DESTINATIONS_APPRISE_SERVER_URL_HELP,
  ALERT_DESTINATIONS_APPRISE_SERVER_URL_LABEL,
  ALERT_DESTINATIONS_APPRISE_SERVER_URL_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_TARGETS_LABEL,
  ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER,
  ALERT_DESTINATIONS_APPRISE_TIMEOUT_HELP,
  ALERT_DESTINATIONS_APPRISE_TIMEOUT_LABEL,
  ALERT_DESTINATIONS_APPRISE_TLS_CHECKBOX_LABEL,
  ALERT_DESTINATIONS_APPRISE_TLS_HELP,
  ALERT_DESTINATIONS_APPRISE_TLS_LABEL,
  APPRISE_TIMEOUT_MAX_SECONDS,
  APPRISE_TIMEOUT_MIN_SECONDS,
  clampAppriseTimeoutSeconds,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseServerUrlIssue,
  getAlertDestinationsAppriseServerUrlNotice,
  getAlertDestinationsAppriseTargetsHelp,
  getAlertDestinationsAppriseTargetsNotice,
  getAlertDestinationsAppriseTestLabel,
  getAlertDestinationsStatusLabel,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

const APPRISE_INLINE_ERROR_CLASS =
  'mt-1.5 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100';
const APPRISE_INLINE_NOTICE_CLASS =
  'mt-1.5 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100';
const APPRISE_INLINE_ACTION_CLASS =
  'min-h-11 shrink-0 rounded-sm border border-current/30 bg-surface px-2.5 py-1 text-xs font-medium hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0';

interface AlertAppriseDestinationsSectionProps {
  config: UIAppriseConfig;
  updateApprise: (partial: Partial<UIAppriseConfig>) => void;
  setHasUnsavedChanges: (value: boolean) => void;
  onTest: () => void;
  testing: boolean;
  testResult?: AlertDestinationTestResult | null;
  onDismissTestResult?: () => void;
  canWrite?: boolean;
  revealRequest?: number;
}

export function AlertAppriseDestinationsSection(props: AlertAppriseDestinationsSectionProps) {
  const canWrite = () => props.canWrite !== false;
  const fieldIdPrefix = `alert-apprise-${createUniqueId()}`;
  const fieldIds = {
    title: `${fieldIdPrefix}-title`,
    targets: `${fieldIdPrefix}-targets`,
    targetsNotice: `${fieldIdPrefix}-targets-notice`,
    serverUrl: `${fieldIdPrefix}-server-url`,
    serverUrlHelp: `${fieldIdPrefix}-server-url-help`,
    serverUrlIssue: `${fieldIdPrefix}-server-url-issue`,
    serverUrlNotice: `${fieldIdPrefix}-server-url-notice`,
    configKey: `${fieldIdPrefix}-config-key`,
    apiKey: `${fieldIdPrefix}-api-key`,
    apiKeyHelp: `${fieldIdPrefix}-api-key-help`,
    apiKeyIssue: `${fieldIdPrefix}-api-key-issue`,
    apiKeyHeader: `${fieldIdPrefix}-api-key-header`,
    skipTlsVerify: `${fieldIdPrefix}-skip-tls-verify`,
    timeout: `${fieldIdPrefix}-timeout`,
    minimumSeverity: `${fieldIdPrefix}-minimum-severity`,
  };
  const [showSettings, setShowSettings] = createSignal(false);
  const [timeoutText, setTimeoutText] = createSignal(String(props.config.timeoutSeconds));
  const testFocus = createDestinationTestFocus(() => props.testing);
  let settingsRegion: HTMLDivElement | undefined;
  let timeoutInputRef: HTMLInputElement | undefined;

  createEffect(
    on(
      () => props.revealRequest,
      (request) => {
        if (request) setShowSettings(true);
      },
      { defer: true },
    ),
  );

  createEffect(() => {
    const next = String(props.config.timeoutSeconds);
    if (document.activeElement !== timeoutInputRef) {
      setTimeoutText(next);
    }
  });

  // The summary's button unmounts as the form renders, so hand keyboard focus
  // to the first revealed control instead of dropping it on the document.
  const revealSettings = () => {
    setShowSettings(true);
    settingsRegion?.querySelector<HTMLElement>('input, select, textarea, button')?.focus();
  };
  const parsedTargets = () => parseAppriseTargets(props.config.targetsText);
  const targetsNotice = () =>
    getAlertDestinationsAppriseTargetsNotice({
      enabled: props.config.enabled,
      mode: props.config.mode,
      targets: parsedTargets(),
    });
  const serverUrlIssue = () =>
    props.config.mode === 'http'
      ? getAlertDestinationsAppriseServerUrlIssue(props.config.serverUrl, {
          required: props.config.enabled,
        })
      : null;
  const serverUrlNotice = () =>
    props.config.mode === 'http'
      ? getAlertDestinationsAppriseServerUrlNotice(
          props.config.serverUrl,
          props.config.skipTlsVerify,
        )
      : null;
  const apiKeyIssue = () => getAlertDestinationsAppriseApiKeyIssue(props.config);
  const serverUrlInvalid = () => Boolean(serverUrlIssue());
  const targetsInvalid = () =>
    props.config.enabled &&
    props.config.mode === 'cli' &&
    parsedTargets().filter((target) => !target.startsWith('-')).length === 0;
  const hasBlockingIssue = () =>
    props.config.enabled &&
    (targetsInvalid() ||
      (props.config.mode === 'http' && Boolean(serverUrlIssue() || apiKeyIssue())));
  const serverUrlDescribedBy = () =>
    [
      fieldIds.serverUrlHelp,
      serverUrlIssue() ? fieldIds.serverUrlIssue : null,
      serverUrlNotice() ? fieldIds.serverUrlNotice : null,
    ]
      .filter(Boolean)
      .join(' ');
  const apiKeyDescribedBy = () =>
    [fieldIds.apiKeyHelp, apiKeyIssue() ? fieldIds.apiKeyIssue : null].filter(Boolean).join(' ');

  return (
    <SettingsPanel
      id="apprise-notifications"
      titleId={fieldIds.title}
      title={ALERT_DESTINATIONS_APPRISE_PANEL_TITLE}
      action={
        <div class="flex items-center gap-3 sm:self-start">
          <Toggle
            checked={props.config.enabled}
            disabled={!canWrite()}
            onChange={(event) => {
              if (!canWrite()) return;
              props.updateApprise({ enabled: event.currentTarget.checked });
              props.setHasUnsavedChanges(true);
            }}
            ariaLabelledBy={fieldIds.title}
            label={
              <span class="text-xs font-medium text-muted">
                {getAlertDestinationsStatusLabel(props.config.enabled)}
              </span>
            }
          />
          <Show when={canWrite() && (props.config.enabled || showSettings())}>
            <button
              type="button"
              class="min-h-11 rounded-sm border border-blue-500 px-3 py-1.5 text-xs font-medium text-blue-700 transition-colors hover:bg-blue-50 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0 dark:border-blue-400 dark:text-blue-300 dark:hover:bg-blue-900/25 dark:focus-visible:ring-offset-surface"
              disabled={!props.config.enabled || props.testing || hasBlockingIssue()}
              aria-busy={props.testing}
              ref={testFocus.setButton}
              onClick={props.onTest}
            >
              {getAlertDestinationsAppriseTestLabel(props.testing)}
            </button>
          </Show>
        </div>
      }
      class="min-w-0 scroll-mt-24"
      bodyClass="space-y-4"
    >
      <Show
        when={props.config.enabled || showSettings()}
        fallback={
          <AlertDestinationOffSummary
            message={ALERT_DESTINATIONS_APPRISE_OFF_MESSAGE}
            onShowSettings={revealSettings}
          />
        }
      >
        <div ref={settingsRegion} class="space-y-4">
          <Show when={props.testResult}>
            {(result) => (
              <AlertDestinationTestResultBanner
                destinationType="apprise"
                focus={testFocus}
                result={result()}
                destinationLabel="Apprise"
                onDismiss={props.onDismissTestResult}
              />
            )}
          </Show>
          <Show when={canWrite() && !props.config.enabled}>
            <p class="text-xs text-muted">Enable Apprise notifications to send a test.</p>
          </Show>
          <FormSelect
            id="alert-apprise-delivery-mode"
            label={ALERT_DESTINATIONS_APPRISE_MODE_LABEL}
            labelClass="text-xs uppercase tracking-[0.08em]"
            value={props.config.mode}
            disabled={!canWrite()}
            onInput={(event) => {
              if (!canWrite()) return;
              props.updateApprise({ mode: event.currentTarget.value as 'cli' | 'http' });
              props.setHasUnsavedChanges(true);
            }}
            selectBaseClass={formControl}
          >
            <option value="cli">{ALERT_DESTINATIONS_APPRISE_MODE_CLI_LABEL}</option>
            <option value="http">{ALERT_DESTINATIONS_APPRISE_MODE_HTTP_LABEL}</option>
          </FormSelect>

          <div>
            <FormTextarea
              id={fieldIds.targets}
              label={ALERT_DESTINATIONS_APPRISE_TARGETS_LABEL}
              labelClass="text-xs uppercase tracking-[0.08em]"
              rows={4}
              textareaBaseClass={`${formControl} min-h-[120px] font-mono`}
              value={props.config.targetsText}
              disabled={!canWrite()}
              placeholder={ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER}
              aria-invalid={targetsInvalid() ? 'true' : undefined}
              aria-describedby={targetsNotice() ? fieldIds.targetsNotice : undefined}
              onInput={(event) => {
                if (!canWrite()) return;
                props.updateApprise({ targetsText: event.currentTarget.value });
                props.setHasUnsavedChanges(true);
              }}
              help={getAlertDestinationsAppriseTargetsHelp(props.config.mode)}
            />
            <Show when={targetsNotice()}>
              {(notice) => (
                <p id={fieldIds.targetsNotice} role="status" class={APPRISE_INLINE_NOTICE_CLASS}>
                  {notice()}
                </p>
              )}
            </Show>
          </div>

          <DestinationSeveritySelect
            id={fieldIds.minimumSeverity}
            value={props.config.minimumSeverity ?? 'all'}
            disabled={!canWrite()}
            onChange={(minimumSeverity) => {
              if (!canWrite()) return;
              props.updateApprise({ minimumSeverity });
              props.setHasUnsavedChanges(true);
            }}
          />

          <Show when={props.config.mode === 'cli'}>
            <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_CLI_RUNTIME_HELP}</p>
          </Show>

          <Show when={props.config.mode === 'http'}>
            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div class={`${formField} sm:col-span-2`}>
                <label
                  for={fieldIds.serverUrl}
                  class={labelClass('text-xs uppercase tracking-[0.08em]')}
                >
                  {ALERT_DESTINATIONS_APPRISE_SERVER_URL_LABEL}
                </label>
                <input
                  id={fieldIds.serverUrl}
                  type="url"
                  value={props.config.serverUrl}
                  disabled={!canWrite()}
                  aria-invalid={serverUrlInvalid() ? 'true' : undefined}
                  aria-describedby={serverUrlDescribedBy()}
                  class={`${formControl} font-mono`}
                  placeholder={ALERT_DESTINATIONS_APPRISE_SERVER_URL_PLACEHOLDER}
                  onInput={(event) => {
                    if (!canWrite()) return;
                    props.updateApprise({ serverUrl: event.currentTarget.value });
                    props.setHasUnsavedChanges(true);
                  }}
                />
                <Show when={serverUrlIssue()}>
                  {(issue) => (
                    <div
                      id={fieldIds.serverUrlIssue}
                      role="alert"
                      class={APPRISE_INLINE_ERROR_CLASS}
                    >
                      <span class="min-w-0 flex-1 break-words">{issue().message}</span>
                      <Show when={canWrite() && issue().actionLabel && issue().suggestedUrl}>
                        <button
                          type="button"
                          onClick={() => {
                            if (!canWrite() || !issue().suggestedUrl) return;
                            props.updateApprise({ serverUrl: issue().suggestedUrl });
                            props.setHasUnsavedChanges(true);
                          }}
                          class={APPRISE_INLINE_ACTION_CLASS}
                        >
                          {issue().actionLabel}
                        </button>
                      </Show>
                    </div>
                  )}
                </Show>
                <Show when={serverUrlNotice()}>
                  {(notice) => (
                    <div
                      id={fieldIds.serverUrlNotice}
                      role="status"
                      class={APPRISE_INLINE_NOTICE_CLASS}
                    >
                      <span class="min-w-0 flex-1 break-words">{notice().message}</span>
                      <Show when={canWrite() && notice().actionLabel && notice().suggestedUrl}>
                        <button
                          type="button"
                          onClick={() => {
                            if (!canWrite() || !notice().suggestedUrl) return;
                            props.updateApprise({ serverUrl: notice().suggestedUrl });
                            props.setHasUnsavedChanges(true);
                          }}
                          class={APPRISE_INLINE_ACTION_CLASS}
                        >
                          {notice().actionLabel}
                        </button>
                      </Show>
                    </div>
                  )}
                </Show>
                <p id={fieldIds.serverUrlHelp} class={formHelpText}>
                  {ALERT_DESTINATIONS_APPRISE_SERVER_URL_HELP}
                </p>
              </div>
              <div class={formField}>
                <label
                  for={fieldIds.configKey}
                  class={labelClass('text-xs uppercase tracking-[0.08em]')}
                >
                  {ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_LABEL}
                </label>
                <input
                  id={fieldIds.configKey}
                  type="text"
                  value={props.config.configKey}
                  disabled={!canWrite()}
                  class={formControl}
                  placeholder={ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_PLACEHOLDER}
                  onInput={(event) => {
                    if (!canWrite()) return;
                    props.updateApprise({ configKey: event.currentTarget.value });
                    props.setHasUnsavedChanges(true);
                  }}
                />
                <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_HELP}</p>
              </div>
              <div class={formField}>
                <label
                  for={fieldIds.apiKey}
                  class={labelClass('text-xs uppercase tracking-[0.08em]')}
                >
                  {ALERT_DESTINATIONS_APPRISE_API_KEY_LABEL}
                </label>
                <input
                  id={fieldIds.apiKey}
                  type="password"
                  value={props.config.apiKey}
                  disabled={!canWrite()}
                  aria-invalid={apiKeyIssue() ? 'true' : undefined}
                  aria-describedby={apiKeyDescribedBy()}
                  class={formControl}
                  placeholder={
                    props.config.hasApiKey
                      ? ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_PLACEHOLDER
                      : ALERT_DESTINATIONS_APPRISE_API_KEY_PLACEHOLDER
                  }
                  autocomplete="new-password"
                  onInput={(event) => {
                    if (!canWrite()) return;
                    props.updateApprise({ apiKey: event.currentTarget.value });
                    props.setHasUnsavedChanges(true);
                  }}
                />
                <Show when={apiKeyIssue()}>
                  {(issue) => (
                    <div id={fieldIds.apiKeyIssue} role="alert" class={APPRISE_INLINE_ERROR_CLASS}>
                      <span class="min-w-0 flex-1 break-words">{issue()}</span>
                    </div>
                  )}
                </Show>
                <p id={fieldIds.apiKeyHelp} class={formHelpText}>
                  {props.config.hasApiKey
                    ? ALERT_DESTINATIONS_APPRISE_API_KEY_SAVED_HELP
                    : ALERT_DESTINATIONS_APPRISE_API_KEY_HELP}
                </p>
              </div>
              <div class={formField}>
                <label
                  for={fieldIds.apiKeyHeader}
                  class={labelClass('text-xs uppercase tracking-[0.08em]')}
                >
                  {ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_LABEL}
                </label>
                <input
                  id={fieldIds.apiKeyHeader}
                  type="text"
                  value={props.config.apiKeyHeader}
                  disabled={!canWrite()}
                  class={formControl}
                  placeholder={ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_PLACEHOLDER}
                  onInput={(event) => {
                    if (!canWrite()) return;
                    props.updateApprise({ apiKeyHeader: event.currentTarget.value });
                    props.setHasUnsavedChanges(true);
                  }}
                />
                <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP}</p>
              </div>
              <div class={`${formField} sm:col-span-2`}>
                <span class={labelClass('text-xs uppercase tracking-[0.08em]')}>
                  {ALERT_DESTINATIONS_APPRISE_TLS_LABEL}
                </span>
                <Show when={props.config.skipTlsVerify}>
                  <TlsVerificationWarningBanner
                    class="mb-3"
                    subject="this Apprise API endpoint"
                    remediation="Install a trusted certificate on the Apprise server before using this in production."
                  />
                </Show>
                <label class="inline-flex min-h-11 cursor-pointer items-center gap-2 sm:min-h-0">
                  <input
                    id={fieldIds.skipTlsVerify}
                    type="checkbox"
                    class="h-4 w-4 rounded-sm border border-border focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 dark:focus-visible:ring-offset-surface"
                    checked={props.config.skipTlsVerify}
                    disabled={!canWrite()}
                    onChange={(event) => {
                      if (!canWrite()) return;
                      props.updateApprise({ skipTlsVerify: event.currentTarget.checked });
                      props.setHasUnsavedChanges(true);
                    }}
                  />
                  <span class="text-sm text-muted">
                    {ALERT_DESTINATIONS_APPRISE_TLS_CHECKBOX_LABEL}
                  </span>
                </label>
                <Show when={!props.config.skipTlsVerify}>
                  <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_TLS_HELP}</p>
                </Show>
              </div>
            </div>
          </Show>

          <div class={formField}>
            <label for={fieldIds.timeout} class={labelClass('text-xs uppercase tracking-[0.08em]')}>
              {ALERT_DESTINATIONS_APPRISE_TIMEOUT_LABEL}
            </label>
            <input
              ref={timeoutInputRef}
              id={fieldIds.timeout}
              type="number"
              min={APPRISE_TIMEOUT_MIN_SECONDS}
              max={APPRISE_TIMEOUT_MAX_SECONDS}
              value={timeoutText()}
              disabled={!canWrite()}
              class={formControl}
              onInput={(event) => {
                if (!canWrite()) return;
                const text = event.currentTarget.value;
                setTimeoutText(text);
                const parsed = Number.parseInt(text, 10);
                if (
                  /^\d+$/.test(text.trim()) &&
                  parsed >= APPRISE_TIMEOUT_MIN_SECONDS &&
                  parsed <= APPRISE_TIMEOUT_MAX_SECONDS
                ) {
                  props.updateApprise({ timeoutSeconds: parsed });
                  props.setHasUnsavedChanges(true);
                }
              }}
              onBlur={(event) => {
                if (!canWrite()) return;
                const raw = event.currentTarget.value.trim();
                const parsed = raw === '' ? Number.NaN : Number.parseInt(raw, 10);
                const clamped = clampAppriseTimeoutSeconds(parsed);
                setTimeoutText(String(clamped));
                if (clamped !== props.config.timeoutSeconds) {
                  props.updateApprise({ timeoutSeconds: clamped });
                  props.setHasUnsavedChanges(true);
                }
              }}
            />
            <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_TIMEOUT_HELP}</p>
          </div>
        </div>
      </Show>
    </SettingsPanel>
  );
}
