import { focusIfLost } from '@/utils/focusIfLost';
import { Show, createEffect, createSignal, createUniqueId } from 'solid-js';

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
import { getAlertNumericClampNotice } from '@/utils/alertConfigPresentation';
import {
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_LABEL,
  ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_DEFAULT,
  ALERT_DESTINATIONS_APPRISE_API_KEY_LABEL,
  ALERT_DESTINATIONS_APPRISE_API_KEY_PLACEHOLDER,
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
  getAlertDestinationsAppriseApiKeyHeaderIssue,
  getAlertDestinationsAppriseApiKeyHint,
  getAlertDestinationsAppriseApiKeyIssue,
  getAlertDestinationsAppriseBlockingIssue,
  getAlertDestinationsAppriseConfigKeyIssue,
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
const FIELD_LABEL_CLASS = labelClass('text-xs uppercase tracking-[0.08em]');

const describedBy = (...ids: Array<string | false | null | undefined>) =>
  ids.filter(Boolean).join(' ') || undefined;

function AppriseFieldFeedback(props: {
  id: string;
  tone: 'error' | 'notice';
  message: string;
  actionLabel?: string;
  onAction?: () => void;
  /** The field the action corrects. It takes focus when the button goes away. */
  fieldId?: string;
}) {
  return (
    <div
      id={props.id}
      role={props.tone === 'error' ? 'alert' : 'status'}
      class={props.tone === 'error' ? APPRISE_INLINE_ERROR_CLASS : APPRISE_INLINE_NOTICE_CLASS}
    >
      <span class="min-w-0 flex-1 break-words">{props.message}</span>
      <Show when={props.actionLabel && props.onAction}>
        <button
          type="button"
          onClick={() => {
            const { fieldId } = props;
            props.onAction?.();
            focusIfLost(() => (fieldId ? document.getElementById(fieldId) : null));
          }}
          class={APPRISE_INLINE_ACTION_CLASS}
        >
          {props.actionLabel}
        </button>
      </Show>
    </div>
  );
}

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
  const fieldId = (name: string) => `${fieldIdPrefix}-${name}`;
  const [showSettings, setShowSettings] = createSignal(false);
  const [timeoutText, setTimeoutText] = createSignal(String(props.config.timeoutSeconds));
  const [timeoutNotice, setTimeoutNotice] = createSignal<string | null>(null);
  const testFocus = createDestinationTestFocus(() => props.testing);
  let settingsRegion: HTMLDivElement | undefined;
  let timeoutInputRef: HTMLInputElement | undefined;
  let tlsField: HTMLDivElement | undefined;
  let applyingLocalTimeout = false;

  const commit = (partial: Partial<UIAppriseConfig>) => {
    if (!canWrite()) return;
    props.updateApprise(partial);
    props.setHasUnsavedChanges(true);
  };

  createEffect(() => {
    if (props.revealRequest) setShowSettings(true);
  });

  createEffect(() => {
    const next = String(props.config.timeoutSeconds);
    if (document.activeElement !== timeoutInputRef) {
      setTimeoutText(next);
    }
    if (!applyingLocalTimeout) setTimeoutNotice(null);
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
  const configKeyIssue = () =>
    props.config.mode === 'http'
      ? getAlertDestinationsAppriseConfigKeyIssue(props.config.configKey)
      : null;
  const apiKeyIssue = () => getAlertDestinationsAppriseApiKeyIssue(props.config);
  const apiKeyHint = () => getAlertDestinationsAppriseApiKeyHint(props.config);
  const apiKeyHeaderIssue = () =>
    props.config.mode === 'http'
      ? getAlertDestinationsAppriseApiKeyHeaderIssue(props.config.apiKeyHeader)
      : null;
  const showApiKeyHeaderHelp = () =>
    !apiKeyHeaderIssue() &&
    props.config.apiKeyHeader.trim().toUpperCase() !==
      ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_DEFAULT;
  const targetsInvalid = () =>
    props.config.enabled &&
    props.config.mode === 'cli' &&
    parsedTargets().filter((target) => !target.startsWith('-')).length === 0;
  const hasBlockingIssue = () =>
    Boolean(
      getAlertDestinationsAppriseBlockingIssue({
        ...props.config,
        targets: parsedTargets(),
      }),
    );

  return (
    <SettingsPanel
      id="apprise-notifications"
      titleId={fieldId('title')}
      title={ALERT_DESTINATIONS_APPRISE_PANEL_TITLE}
      action={
        <div class="flex items-center gap-3 sm:self-start">
          <Toggle
            checked={props.config.enabled}
            disabled={!canWrite()}
            onChange={(event) => commit({ enabled: event.currentTarget.checked })}
            ariaLabelledBy={fieldId('title')}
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
            onInput={(event) => commit({ mode: event.currentTarget.value as 'cli' | 'http' })}
            selectBaseClass={formControl}
          >
            <option value="cli">{ALERT_DESTINATIONS_APPRISE_MODE_CLI_LABEL}</option>
            <option value="http">{ALERT_DESTINATIONS_APPRISE_MODE_HTTP_LABEL}</option>
          </FormSelect>

          <div>
            <FormTextarea
              id={fieldId('targets')}
              label={ALERT_DESTINATIONS_APPRISE_TARGETS_LABEL}
              labelClass="text-xs uppercase tracking-[0.08em]"
              rows={4}
              textareaBaseClass={`${formControl} min-h-[120px] font-mono`}
              value={props.config.targetsText}
              disabled={!canWrite()}
              placeholder={ALERT_DESTINATIONS_APPRISE_TARGETS_PLACEHOLDER}
              aria-invalid={targetsInvalid() ? 'true' : undefined}
              aria-describedby={targetsNotice() ? fieldId('targets-notice') : undefined}
              onInput={(event) => commit({ targetsText: event.currentTarget.value })}
              help={getAlertDestinationsAppriseTargetsHelp(props.config.mode)}
            />
            <Show when={targetsNotice()}>
              {(notice) => (
                <p id={fieldId('targets-notice')} role="status" class={APPRISE_INLINE_NOTICE_CLASS}>
                  {notice()}
                </p>
              )}
            </Show>
          </div>

          <DestinationSeveritySelect
            id={fieldId('minimum-severity')}
            value={props.config.minimumSeverity ?? 'all'}
            disabled={!canWrite()}
            onChange={(minimumSeverity) => commit({ minimumSeverity })}
          />

          <Show when={props.config.mode === 'cli'}>
            <p class={formHelpText}>{ALERT_DESTINATIONS_APPRISE_CLI_RUNTIME_HELP}</p>
          </Show>

          <Show when={props.config.mode === 'http'}>
            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div class={`${formField} sm:col-span-2`}>
                <label for={fieldId('server-url')} class={FIELD_LABEL_CLASS}>
                  {ALERT_DESTINATIONS_APPRISE_SERVER_URL_LABEL}
                </label>
                <input
                  id={fieldId('server-url')}
                  type="url"
                  value={props.config.serverUrl}
                  disabled={!canWrite()}
                  aria-invalid={serverUrlIssue() ? 'true' : undefined}
                  aria-describedby={describedBy(
                    fieldId('server-url-help'),
                    serverUrlIssue() && fieldId('server-url-issue'),
                    serverUrlNotice() && fieldId('server-url-notice'),
                  )}
                  class={`${formControl} font-mono`}
                  placeholder={ALERT_DESTINATIONS_APPRISE_SERVER_URL_PLACEHOLDER}
                  onInput={(event) => commit({ serverUrl: event.currentTarget.value })}
                />
                <Show when={serverUrlIssue()}>
                  {(issue) => (
                    <AppriseFieldFeedback
                      id={fieldId('server-url-issue')}
                      fieldId={fieldId('server-url')}
                      tone="error"
                      message={issue().message}
                      actionLabel={
                        canWrite() && issue().suggestedUrl ? issue().actionLabel : undefined
                      }
                      onAction={
                        canWrite() && issue().suggestedUrl
                          ? () => commit({ serverUrl: issue().suggestedUrl })
                          : undefined
                      }
                    />
                  )}
                </Show>
                <Show when={serverUrlNotice()}>
                  {(notice) => {
                    const moveConfigKey = () => {
                      const suggestedKey = notice().suggestedConfigKey;
                      const currentKey = props.config.configKey.trim();
                      return Boolean(suggestedKey && (!currentKey || currentKey === suggestedKey));
                    };
                    const actionLabel = () => {
                      if (!canWrite() || !notice().suggestedUrl) return undefined;
                      return notice().suggestedConfigKey && !moveConfigKey()
                        ? 'Use base URL'
                        : notice().actionLabel;
                    };
                    return (
                      <AppriseFieldFeedback
                        id={fieldId('server-url-notice')}
                        fieldId={fieldId('server-url')}
                        tone="notice"
                        message={notice().message}
                        actionLabel={actionLabel()}
                        onAction={
                          actionLabel()
                            ? () =>
                                commit({
                                  serverUrl: notice().suggestedUrl,
                                  ...(moveConfigKey()
                                    ? { configKey: notice().suggestedConfigKey }
                                    : {}),
                                })
                            : undefined
                        }
                      />
                    );
                  }}
                </Show>
                <p id={fieldId('server-url-help')} class={formHelpText}>
                  {ALERT_DESTINATIONS_APPRISE_SERVER_URL_HELP}
                </p>
              </div>
              <div class={formField}>
                <label for={fieldId('config-key')} class={FIELD_LABEL_CLASS}>
                  {ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_LABEL}
                </label>
                <input
                  id={fieldId('config-key')}
                  type="text"
                  value={props.config.configKey}
                  disabled={!canWrite()}
                  aria-invalid={configKeyIssue() ? 'true' : undefined}
                  aria-describedby={describedBy(
                    fieldId('config-key-help'),
                    configKeyIssue() && fieldId('config-key-issue'),
                  )}
                  class={formControl}
                  placeholder={ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_PLACEHOLDER}
                  onInput={(event) => commit({ configKey: event.currentTarget.value })}
                />
                <Show when={configKeyIssue()}>
                  {(issue) => (
                    <AppriseFieldFeedback
                      id={fieldId('config-key-issue')}
                      fieldId={fieldId('config-key')}
                      tone="error"
                      message={issue().message}
                      actionLabel={
                        canWrite() && issue().suggestedValue ? issue().actionLabel : undefined
                      }
                      onAction={
                        canWrite() && issue().suggestedValue
                          ? () => commit({ configKey: issue().suggestedValue })
                          : undefined
                      }
                    />
                  )}
                </Show>
                <p id={fieldId('config-key-help')} class={formHelpText}>
                  {ALERT_DESTINATIONS_APPRISE_CONFIG_KEY_HELP}
                </p>
              </div>
              <div class={formField}>
                <label for={fieldId('api-key')} class={FIELD_LABEL_CLASS}>
                  {ALERT_DESTINATIONS_APPRISE_API_KEY_LABEL}
                </label>
                <input
                  id={fieldId('api-key')}
                  type="password"
                  value={props.config.apiKey}
                  disabled={!canWrite()}
                  aria-invalid={apiKeyIssue() ? 'true' : undefined}
                  aria-describedby={describedBy(
                    apiKeyHint() && fieldId('api-key-help'),
                    apiKeyIssue() && fieldId('api-key-issue'),
                  )}
                  class={formControl}
                  placeholder={
                    props.config.hasApiKey || apiKeyIssue()
                      ? undefined
                      : ALERT_DESTINATIONS_APPRISE_API_KEY_PLACEHOLDER
                  }
                  autocomplete="new-password"
                  onInput={(event) => commit({ apiKey: event.currentTarget.value })}
                />
                <Show when={apiKeyIssue()}>
                  {(issue) => (
                    <AppriseFieldFeedback
                      id={fieldId('api-key-issue')}
                      tone="error"
                      message={issue()}
                    />
                  )}
                </Show>
                <Show when={apiKeyHint()}>
                  <p id={fieldId('api-key-help')} class={formHelpText}>
                    {apiKeyHint()}
                  </p>
                </Show>
              </div>
              <div class={formField}>
                <label for={fieldId('api-key-header')} class={FIELD_LABEL_CLASS}>
                  {ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_LABEL}
                </label>
                <input
                  id={fieldId('api-key-header')}
                  type="text"
                  value={props.config.apiKeyHeader}
                  disabled={!canWrite()}
                  aria-invalid={apiKeyHeaderIssue() ? 'true' : undefined}
                  aria-describedby={describedBy(
                    showApiKeyHeaderHelp() && fieldId('api-key-header-help'),
                    apiKeyHeaderIssue() && fieldId('api-key-header-issue'),
                  )}
                  class={formControl}
                  onInput={(event) => commit({ apiKeyHeader: event.currentTarget.value })}
                />
                <Show when={apiKeyHeaderIssue()}>
                  {(issue) => (
                    <AppriseFieldFeedback
                      id={fieldId('api-key-header-issue')}
                      tone="error"
                      message={issue()}
                    />
                  )}
                </Show>
                <Show when={showApiKeyHeaderHelp()}>
                  <p id={fieldId('api-key-header-help')} class={formHelpText}>
                    {ALERT_DESTINATIONS_APPRISE_API_KEY_HEADER_HELP}
                  </p>
                </Show>
              </div>
              <div ref={tlsField} class={`${formField} scroll-my-2 sm:col-span-2`}>
                <span class={FIELD_LABEL_CLASS}>{ALERT_DESTINATIONS_APPRISE_TLS_LABEL}</span>
                <label class="inline-flex min-h-11 cursor-pointer items-center gap-2 sm:min-h-0">
                  <input
                    id={fieldId('skip-tls-verify')}
                    type="checkbox"
                    class="h-4 w-4 rounded-sm border border-border focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 dark:focus-visible:ring-offset-surface"
                    checked={props.config.skipTlsVerify}
                    aria-describedby={fieldId('tls-help')}
                    disabled={!canWrite()}
                    onChange={(event) => {
                      const skipTlsVerify = event.currentTarget.checked;
                      commit({ skipTlsVerify });
                      // The save bar reserves scroll padding once the change is applied.
                      if (skipTlsVerify) {
                        queueMicrotask(() => tlsField?.scrollIntoView?.({ block: 'nearest' }));
                      }
                    }}
                  />
                  <span class="text-sm text-muted">
                    {ALERT_DESTINATIONS_APPRISE_TLS_CHECKBOX_LABEL}
                  </span>
                </label>
                <Show
                  when={props.config.skipTlsVerify}
                  fallback={
                    <p id={fieldId('tls-help')} class={formHelpText}>
                      {ALERT_DESTINATIONS_APPRISE_TLS_HELP}
                    </p>
                  }
                >
                  <TlsVerificationWarningBanner
                    id={fieldId('tls-help')}
                    subject="this Apprise API endpoint"
                    remediation="Install a trusted certificate on the Apprise server before using this in production."
                  />
                </Show>
              </div>
            </div>
          </Show>

          <div class={formField}>
            <label for={fieldId('timeout')} class={FIELD_LABEL_CLASS}>
              {ALERT_DESTINATIONS_APPRISE_TIMEOUT_LABEL}
            </label>
            <input
              ref={timeoutInputRef}
              id={fieldId('timeout')}
              type="number"
              min={APPRISE_TIMEOUT_MIN_SECONDS}
              max={APPRISE_TIMEOUT_MAX_SECONDS}
              value={timeoutText()}
              disabled={!canWrite()}
              aria-describedby={describedBy(
                fieldId('timeout-help'),
                timeoutNotice() && fieldId('timeout-notice'),
              )}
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
                  setTimeoutNotice(null);
                  commit({ timeoutSeconds: parsed });
                }
              }}
              onBlur={(event) => {
                if (!canWrite()) return;
                const raw = event.currentTarget.value.trim();
                const parsed = raw === '' ? Number.NaN : Number.parseInt(raw, 10);
                const clamped = Number.isNaN(parsed)
                  ? clampAppriseTimeoutSeconds(props.config.timeoutSeconds)
                  : clampAppriseTimeoutSeconds(parsed);
                setTimeoutText(String(clamped));
                applyingLocalTimeout = true;
                try {
                  if (clamped !== props.config.timeoutSeconds) {
                    commit({ timeoutSeconds: clamped });
                  }
                } finally {
                  applyingLocalTimeout = false;
                }
                setTimeoutNotice(
                  getAlertNumericClampNotice(
                    'Timeout',
                    raw,
                    clamped,
                    APPRISE_TIMEOUT_MIN_SECONDS,
                    APPRISE_TIMEOUT_MAX_SECONDS,
                    'seconds',
                  ),
                );
              }}
            />
            <Show when={timeoutNotice()}>
              {(notice) => (
                <AppriseFieldFeedback
                  id={fieldId('timeout-notice')}
                  tone="notice"
                  message={notice()}
                />
              )}
            </Show>
            <p id={fieldId('timeout-help')} class={formHelpText}>
              {ALERT_DESTINATIONS_APPRISE_TIMEOUT_HELP}
            </p>
          </div>
        </div>
      </Show>
    </SettingsPanel>
  );
}
