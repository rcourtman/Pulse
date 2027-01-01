import { focusIfLost } from '@/utils/focusIfLost';
import { Show, For, createUniqueId } from 'solid-js';
import type { UIEmailConfig } from '@/features/alerts/types';
import {
  ALERT_EMAIL_BRAND_NAME_LABEL,
  ALERT_EMAIL_BRAND_NAME_MAX_LENGTH,
  ALERT_EMAIL_BRAND_NAME_PLACEHOLDER,
  ALERT_EMAIL_BRANDING_HEADING,
  ALERT_EMAIL_BRANDING_HELP,
  ALERT_EMAIL_FOOTER_NOTE_LABEL,
  ALERT_EMAIL_FOOTER_NOTE_MAX_LENGTH,
  ALERT_EMAIL_FOOTER_NOTE_PLACEHOLDER,
  ALERT_EMAIL_FROM_ADDRESS_LABEL,
  ALERT_EMAIL_FROM_ADDRESS_PLACEHOLDER,
  ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL,
  ALERT_EMAIL_PASSWORD_LABEL,
  ALERT_EMAIL_PROVIDER_LABEL,
  ALERT_EMAIL_PROVIDER_LOAD_ERROR,
  ALERT_EMAIL_PROVIDER_RETRY_LABEL,
  ALERT_EMAIL_RATE_LIMIT_LABEL,
  ALERT_EMAIL_RATE_LIMIT_SUFFIX,
  ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL,
  ALERT_EMAIL_RECIPIENTS_LABEL,
  ALERT_EMAIL_RETRY_POLICY_HELP,
  ALERT_EMAIL_SECURITY_LABEL,
  ALERT_EMAIL_SECURITY_NONE_LABEL,
  ALERT_EMAIL_SECURITY_STARTTLS_LABEL,
  ALERT_EMAIL_SECURITY_TLS_LABEL,
  ALERT_EMAIL_SMTP_PORT_LABEL,
  ALERT_EMAIL_SMTP_PORT_PLACEHOLDER,
  ALERT_EMAIL_SMTP_SERVER_LABEL,
  ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER,
  ALERT_EMAIL_SUBJECT_PREFIX_LABEL,
  ALERT_EMAIL_SUBJECT_PREFIX_MAX_LENGTH,
  ALERT_EMAIL_SUBJECT_PREFIX_PLACEHOLDER,
  ALERT_EMAIL_TEST_DISABLED_HINT,
  ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT,
  ALERT_EMAIL_USERNAME_LABEL,
  getAlertEmailAdvancedToggleLabel,
  getAlertEmailFromIssue,
  getAlertEmailPasswordHint,
  getAlertEmailPasswordIssue,
  getAlertEmailPortIssue,
  getAlertEmailProviderOptionLabel,
  getAlertEmailRecipientsIssue,
  getAlertEmailRecipientsPlaceholder,
  getAlertEmailServerIssue,
  getAlertEmailSetupInstructionsToggleLabel,
  getAlertEmailTestButtonLabel,
  getAlertEmailTransportNotice,
  getAlertEmailUsernameIssue,
  getAlertEmailUsernamePlaceholder,
} from '@/utils/alertEmailPresentation';
import { formField, labelClass, controlClass, formHelpText } from '@/components/shared/Form';
import {
  useEmailProviderSelectState,
  type EmailProviderSelectStateProps,
} from './useEmailProviderSelectState';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { TagInput } from '@/components/shared/TagInput';
import { DestinationSeveritySelect } from './DestinationSeveritySelect';
import {
  AlertDestinationTestResultBanner,
  createDestinationTestFocus,
} from './AlertDestinationTestResultBanner';
import {
  ALERT_DESTINATION_RESOURCE_TAG_HELP,
  getAlertEmailTestGuidance,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

interface EmailProviderSelectProps extends EmailProviderSelectStateProps {
  config: UIEmailConfig;
  onTest: () => void;
  testing?: boolean;
  testResult?: AlertDestinationTestResult | null;
  onDismissTestResult?: () => void;
  canWrite?: boolean;
}

const EMAIL_LABEL_CLASS = labelClass();
const EMAIL_CONTROL_CLASS = controlClass('px-2 py-1.5');
const EMAIL_INSTRUCTION_BOX_CLASS =
  'mt-2 whitespace-pre-line rounded-sm border border-blue-200 bg-blue-50 px-3 py-2 text-xs leading-relaxed text-blue-900 dark:border-blue-700 dark:bg-blue-900/25 dark:text-blue-200';
const EMAIL_ERROR_BOX_CLASS =
  'flex flex-col gap-2 rounded-sm border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900 sm:flex-row sm:items-center sm:justify-between dark:border-red-800 dark:bg-red-950/30 dark:text-red-100';
const EMAIL_ERROR_ACTION_CLASS =
  'min-h-11 shrink-0 rounded-sm border border-current/30 bg-surface px-2.5 py-1 text-xs font-medium hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0';
const EMAIL_WARNING_ACTION_CLASS =
  'min-h-11 shrink-0 rounded-sm border border-amber-400 bg-white/70 px-2.5 py-1 text-xs font-medium text-amber-900 transition-colors hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:border-amber-600 dark:bg-amber-900/40 dark:text-amber-100 dark:hover:bg-amber-900/60';

function EmailFieldIssue(props: {
  id: string;
  message: string;
  class?: string;
  actionLabel?: string;
  onAction?: () => void;
  /** The field the action corrects. It takes focus when the button goes away. */
  fieldId: string;
}) {
  return (
    <div
      id={props.id}
      role="alert"
      class={`${props.class ? `${props.class} ` : ''}${EMAIL_ERROR_BOX_CLASS}`}
    >
      <span class="min-w-0 flex-1 break-words">{props.message}</span>
      <Show when={props.actionLabel && props.onAction}>
        <button
          type="button"
          onClick={() => {
            props.onAction?.();
            focusIfLost(() => document.getElementById(props.fieldId));
          }}
          class={EMAIL_ERROR_ACTION_CLASS}
        >
          {props.actionLabel}
        </button>
      </Show>
    </div>
  );
}

export function EmailProviderSelect(props: EmailProviderSelectProps) {
  const canWrite = () => props.canWrite !== false;
  const testFocus = createDestinationTestFocus(() => Boolean(props.testing));
  const state = useEmailProviderSelectState(props);
  const serverIssue = () =>
    getAlertEmailServerIssue(props.config.server, { required: props.config.enabled });
  const portIssue = () => getAlertEmailPortIssue(props.config.port);
  const fromIssue = () =>
    getAlertEmailFromIssue(props.config.from, { required: props.config.enabled });
  const usernameIssue = () =>
    getAlertEmailUsernameIssue(props.config, { required: props.config.enabled });
  const passwordIssue = () =>
    getAlertEmailPasswordIssue(props.config, { required: props.config.enabled });
  const recipientsIssue = () => getAlertEmailRecipientsIssue(props.config.to);
  const transportNotice = () => getAlertEmailTransportNotice(props.config);
  const hasBlockingIssue = () =>
    Boolean(
      serverIssue() ||
      portIssue() ||
      fromIssue() ||
      usernameIssue() ||
      passwordIssue() ||
      recipientsIssue(),
    );
  const fieldIdPrefix = `alert-email-${createUniqueId()}`;
  const fieldIds = {
    smtpServer: `${fieldIdPrefix}-smtp-server`,
    smtpServerIssue: `${fieldIdPrefix}-smtp-server-issue`,
    smtpPort: `${fieldIdPrefix}-smtp-port`,
    smtpPortIssue: `${fieldIdPrefix}-smtp-port-issue`,
    fromAddress: `${fieldIdPrefix}-from-address`,
    fromAddressIssue: `${fieldIdPrefix}-from-address-issue`,
    username: `${fieldIdPrefix}-username`,
    usernameIssue: `${fieldIdPrefix}-username-issue`,
    password: `${fieldIdPrefix}-password`,
    passwordHelp: `${fieldIdPrefix}-password-help`,
    passwordIssue: `${fieldIdPrefix}-password-issue`,
    recipients: `${fieldIdPrefix}-recipients`,
    recipientsIssue: `${fieldIdPrefix}-recipients-issue`,
    rateLimit: `${fieldIdPrefix}-rate-limit`,
    tagMode: `${fieldIdPrefix}-tag-mode`,
    minimumSeverity: `${fieldIdPrefix}-minimum-severity`,
    subjectPrefix: `${fieldIdPrefix}-subject-prefix`,
    brandName: `${fieldIdPrefix}-brand-name`,
    footerNote: `${fieldIdPrefix}-footer-note`,
  };
  const passwordHint = () => getAlertEmailPasswordHint(props.config);
  const passwordDescribedBy = () => {
    const ids = [
      passwordIssue() ? fieldIds.passwordIssue : '',
      passwordHint() ? fieldIds.passwordHelp : '',
    ].filter(Boolean);
    return ids.length > 0 ? ids.join(' ') : undefined;
  };

  return (
    <div class="space-y-4 text-sm min-w-0">
      <div class={formField}>
        <div class="flex w-full flex-wrap items-end gap-2 sm:flex-nowrap">
          <FormSelect
            id="alert-email-provider-select"
            label={ALERT_EMAIL_PROVIDER_LABEL}
            value={props.config.provider}
            disabled={!canWrite()}
            onChange={(e) => state.handleProviderChange(e.currentTarget.value)}
            selectBaseClass={EMAIL_CONTROL_CLASS}
            selectClass="sm:w-auto sm:min-w-[180px]"
          >
            <option value="">{ALERT_EMAIL_MANUAL_CONFIGURATION_LABEL}</option>
            <Show when={props.config.provider && !state.currentProvider()}>
              <option value={props.config.provider}>{props.config.provider}</option>
            </Show>
            <For each={state.providers()}>
              {(provider) => (
                <option value={provider.name}>{getAlertEmailProviderOptionLabel(provider)}</option>
              )}
            </For>
          </FormSelect>
          <Show when={canWrite() ? state.currentProvider() : undefined}>
            {(provider) => (
              <button
                type="button"
                onClick={() => state.applyProviderDefaults(provider())}
                class="min-h-11 rounded-xs text-xs font-medium text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
              >
                {ALERT_EMAIL_REAPPLY_DEFAULTS_LABEL}
              </button>
            )}
          </Show>
        </div>
        <Show when={state.providerLoadError()}>
          <div
            role="status"
            class="mt-2 flex flex-col gap-2 rounded-sm border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 sm:flex-row sm:items-center sm:justify-between dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100"
          >
            <span>{ALERT_EMAIL_PROVIDER_LOAD_ERROR}</span>
            <button
              type="button"
              disabled={state.loadingProviders()}
              onClick={state.retryLoadEmailProviders}
              class={EMAIL_WARNING_ACTION_CLASS}
            >
              {ALERT_EMAIL_PROVIDER_RETRY_LABEL}
            </button>
          </div>
        </Show>
      </div>

      <Show when={state.currentProvider()}>
        <div class="sm:hidden w-full">
          <button
            type="button"
            aria-expanded={state.showInstructions()}
            onClick={state.toggleShowInstructions}
            class="min-h-11 rounded-xs text-xs font-medium text-blue-700 hover:underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
          >
            {getAlertEmailSetupInstructionsToggleLabel(state.showInstructions())}
          </button>
          <Show when={state.showInstructions()}>
            <div class={EMAIL_INSTRUCTION_BOX_CLASS}>{state.currentProvider()!.instructions}</div>
          </Show>
        </div>
        <div class="hidden w-full sm:block">
          <div class={EMAIL_INSTRUCTION_BOX_CLASS}>{state.currentProvider()!.instructions}</div>
        </div>
      </Show>

      <div class="grid w-full gap-3 sm:grid-cols-2">
        <div class={formField}>
          <label for={fieldIds.smtpServer} class={EMAIL_LABEL_CLASS}>
            {ALERT_EMAIL_SMTP_SERVER_LABEL}
          </label>
          <input
            id={fieldIds.smtpServer}
            type="text"
            value={props.config.server}
            disabled={!canWrite()}
            aria-invalid={Boolean(serverIssue())}
            aria-describedby={serverIssue() ? fieldIds.smtpServerIssue : undefined}
            onInput={(e) => props.onChange({ ...props.config, server: e.currentTarget.value })}
            placeholder={ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER}
            class={EMAIL_CONTROL_CLASS}
          />
        </div>

        <div class={formField}>
          <label for={fieldIds.smtpPort} class={EMAIL_LABEL_CLASS}>
            {ALERT_EMAIL_SMTP_PORT_LABEL}
          </label>
          <input
            id={fieldIds.smtpPort}
            type="number"
            min="1"
            max="65535"
            value={props.config.port || ''}
            disabled={!canWrite()}
            aria-invalid={Boolean(portIssue())}
            aria-describedby={portIssue() ? fieldIds.smtpPortIssue : undefined}
            onInput={(e) => {
              const value = e.currentTarget.value;
              // Allow empty field while typing, parse as number when valid
              const port = value === '' ? 0 : parseInt(value, 10);
              props.onChange({ ...props.config, port: isNaN(port) ? 0 : port });
            }}
            onBlur={(e) => {
              // Apply default on blur if empty or out of range (matching normalizeEmailConfig)
              const value = parseInt(e.currentTarget.value, 10);
              if (isNaN(value) || value < 1 || value > 65535) {
                e.currentTarget.value = '587';
                props.onChange({ ...props.config, port: 587 });
              }
            }}
            placeholder={ALERT_EMAIL_SMTP_PORT_PLACEHOLDER}
            class={EMAIL_CONTROL_CLASS}
          />
        </div>

        <Show when={serverIssue()}>
          {(issue) => (
            <EmailFieldIssue
              fieldId={fieldIds.smtpServer}
              id={fieldIds.smtpServerIssue}
              class="sm:col-span-2"
              message={issue().message}
              actionLabel={canWrite() && issue().patch ? issue().actionLabel : undefined}
              onAction={
                canWrite() && issue().patch
                  ? () => props.onChange({ ...props.config, ...issue().patch })
                  : undefined
              }
            />
          )}
        </Show>

        <Show when={portIssue()}>
          {(message) => (
            <EmailFieldIssue
              fieldId={fieldIds.smtpPort}
              id={fieldIds.smtpPortIssue}
              class="sm:col-span-2"
              message={message()}
            />
          )}
        </Show>

        <Show when={transportNotice()}>
          {(notice) => (
            <div
              role={notice().tone === 'warning' ? 'alert' : 'status'}
              class={`sm:col-span-2 flex flex-col gap-2 rounded-sm border px-3 py-2 text-xs sm:flex-row sm:items-center sm:justify-between ${
                notice().tone === 'warning'
                  ? 'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100'
                  : 'border-blue-200 bg-blue-50 text-blue-900 dark:border-blue-700 dark:bg-blue-900/25 dark:text-blue-200'
              }`}
            >
              <span>{notice().message}</span>
              <Show when={canWrite()}>
                <button
                  type="button"
                  onClick={() => {
                    props.onChange({ ...props.config, ...notice().patch });
                    focusIfLost(() => document.getElementById(fieldIds.smtpServer));
                  }}
                  class={
                    notice().tone === 'warning'
                      ? EMAIL_WARNING_ACTION_CLASS
                      : 'min-h-11 shrink-0 rounded-sm border border-blue-300 bg-white/70 px-2.5 py-1 text-xs font-medium text-blue-900 transition-colors hover:bg-blue-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:border-blue-600 dark:bg-blue-900/40 dark:text-blue-100 dark:hover:bg-blue-900/60'
                  }
                >
                  {notice().actionLabel}
                </button>
              </Show>
            </div>
          )}
        </Show>

        <div class={`${formField} sm:col-span-2`}>
          <label for={fieldIds.fromAddress} class={EMAIL_LABEL_CLASS}>
            {ALERT_EMAIL_FROM_ADDRESS_LABEL}
          </label>
          <input
            id={fieldIds.fromAddress}
            type="text"
            inputMode="email"
            value={props.config.from}
            disabled={!canWrite()}
            aria-invalid={Boolean(fromIssue())}
            aria-describedby={fromIssue() ? fieldIds.fromAddressIssue : undefined}
            onInput={(e) => props.onChange({ ...props.config, from: e.currentTarget.value })}
            placeholder={ALERT_EMAIL_FROM_ADDRESS_PLACEHOLDER}
            class={EMAIL_CONTROL_CLASS}
          />
          <Show when={fromIssue()}>
            {(message) => (
              <EmailFieldIssue
                fieldId={fieldIds.fromAddress}
                id={fieldIds.fromAddressIssue}
                class="mt-1.5"
                message={message()}
              />
            )}
          </Show>
        </div>

        <div class={formField}>
          <label for={fieldIds.username} class={EMAIL_LABEL_CLASS}>
            {ALERT_EMAIL_USERNAME_LABEL}
          </label>
          <input
            id={fieldIds.username}
            type="text"
            value={props.config.username}
            disabled={!canWrite()}
            aria-invalid={Boolean(usernameIssue())}
            aria-describedby={usernameIssue() ? fieldIds.usernameIssue : undefined}
            onInput={(e) => props.onChange({ ...props.config, username: e.currentTarget.value })}
            placeholder={getAlertEmailUsernamePlaceholder(props.config.provider)}
            class={EMAIL_CONTROL_CLASS}
            autocomplete="off"
          />
          <Show when={usernameIssue()}>
            {(message) => (
              <EmailFieldIssue
                fieldId={fieldIds.username}
                id={fieldIds.usernameIssue}
                class="mt-1.5"
                message={message()}
              />
            )}
          </Show>
        </div>

        <div class={formField}>
          <label for={fieldIds.password} class={EMAIL_LABEL_CLASS}>
            {ALERT_EMAIL_PASSWORD_LABEL}
          </label>
          <input
            id={fieldIds.password}
            type="password"
            value={props.config.password}
            disabled={!canWrite()}
            aria-invalid={Boolean(passwordIssue())}
            aria-describedby={passwordDescribedBy()}
            onInput={(e) => props.onChange({ ...props.config, password: e.currentTarget.value })}
            class={EMAIL_CONTROL_CLASS}
            autocomplete="new-password"
          />
          <Show when={passwordIssue()}>
            {(message) => (
              <EmailFieldIssue
                fieldId={fieldIds.password}
                id={fieldIds.passwordIssue}
                class="mt-1.5"
                message={message()}
              />
            )}
          </Show>
          <Show when={passwordHint()}>
            <p id={fieldIds.passwordHelp} class={formHelpText + ' mt-1'}>
              {passwordHint()}
            </p>
          </Show>
        </div>
      </div>

      <div class="space-y-2">
        <FormTextarea
          id={fieldIds.recipients}
          label={ALERT_EMAIL_RECIPIENTS_LABEL}
          value={props.config.to.join('\n')}
          disabled={!canWrite()}
          aria-invalid={Boolean(recipientsIssue())}
          aria-describedby={recipientsIssue() ? fieldIds.recipientsIssue : undefined}
          onInput={(e) => {
            // Keep raw lines while editing; trimming/filtering on every keystroke
            // eats empty trailing lines and typed whitespace.
            props.onChange({ ...props.config, to: e.currentTarget.value.split('\n') });
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.stopPropagation();
            }
          }}
          rows={3}
          textareaBaseClass={controlClass('px-2 py-1.5 font-mono leading-snug')}
          placeholder={getAlertEmailRecipientsPlaceholder(props.config.from)}
        />
        <Show when={recipientsIssue()}>
          {(issue) => (
            <EmailFieldIssue
              fieldId={fieldIds.recipients}
              id={fieldIds.recipientsIssue}
              message={issue().message}
              actionLabel={canWrite() && issue().splitRecipients ? issue().actionLabel : undefined}
              onAction={
                canWrite() && issue().splitRecipients
                  ? () => props.onChange({ ...props.config, to: issue().splitRecipients! })
                  : undefined
              }
            />
          )}
        </Show>
      </div>

      <div class="space-y-2 border-t border-border pt-3">
        <DestinationSeveritySelect
          id={fieldIds.minimumSeverity}
          value={props.config.minimumSeverity ?? 'all'}
          compact
          disabled={!canWrite()}
          onChange={(minimumSeverity) => props.onChange({ ...props.config, minimumSeverity })}
        />
      </div>

      <div class="space-y-2 border-t border-border pt-3">
        <div>
          <div class={EMAIL_LABEL_CLASS}>Resource tag routing</div>
          <p class={formHelpText + ' mt-1'}>{ALERT_DESTINATION_RESOURCE_TAG_HELP}</p>
        </div>
        <Show
          when={canWrite()}
          fallback={
            <div class="flex flex-wrap gap-1.5 text-xs text-muted">
              <Show
                when={(props.config.tagFilter?.length ?? 0) > 0}
                fallback={<span>All resources (no tag filter)</span>}
              >
                <For each={props.config.tagFilter ?? []}>
                  {(tag) => (
                    <span class="max-w-full wrap-anywhere rounded-sm bg-sky-50 px-2 py-0.5 text-sky-700 dark:bg-sky-900/25 dark:text-sky-300">
                      {tag}
                    </span>
                  )}
                </For>
              </Show>
            </div>
          }
        >
          <TagInput
            tags={props.config.tagFilter ?? []}
            label="Resource tag routing"
            onChange={(tagFilter) => props.onChange({ ...props.config, tagFilter })}
            placeholder="Add a resource tag"
          />
        </Show>
        <Show when={(props.config.tagFilter?.length ?? 0) > 1}>
          <FormSelect
            id={fieldIds.tagMode}
            label="Tag matching"
            value={props.config.tagFilterMode === 'any' ? 'any' : 'all'}
            disabled={!canWrite()}
            onChange={(event) =>
              props.onChange({
                ...props.config,
                tagFilterMode: event.currentTarget.value === 'any' ? 'any' : 'all',
              })
            }
            selectBaseClass={EMAIL_CONTROL_CLASS}
          >
            <option value="all">Match all tags</option>
            <option value="any">Match any tag</option>
          </FormSelect>
        </Show>
      </div>

      <div class="border-t border-border pt-3">
        <button
          type="button"
          aria-expanded={state.showAdvanced()}
          onClick={state.toggleShowAdvanced}
          class="min-h-11 rounded-xs text-xs font-semibold uppercase tracking-wide transition-colors hover:text-muted focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
        >
          {getAlertEmailAdvancedToggleLabel(state.showAdvanced())}
        </button>

        <Show when={state.showAdvanced()}>
          <div class="mt-3 space-y-3 text-xs text-base-content">
            <div class="grid gap-3 sm:grid-cols-2">
              <FormSelect
                id="alert-email-security-select"
                label={ALERT_EMAIL_SECURITY_LABEL}
                value={props.config.tls ? 'tls' : props.config.startTLS ? 'starttls' : 'none'}
                disabled={!canWrite()}
                onChange={(e) => {
                  const value = e.currentTarget.value;
                  props.onChange({
                    ...props.config,
                    tls: value === 'tls',
                    startTLS: value === 'starttls',
                  });
                }}
                fieldBaseClass="flex"
                fieldClass="flex-row items-center gap-2"
                labelClass="text-xs uppercase tracking-[0.08em]"
                selectBaseClass={controlClass('px-2 py-1 text-sm')}
                selectClass="min-w-[120px]"
              >
                <option value="none">{ALERT_EMAIL_SECURITY_NONE_LABEL}</option>
                <option value="starttls">{ALERT_EMAIL_SECURITY_STARTTLS_LABEL}</option>
                <option value="tls">{ALERT_EMAIL_SECURITY_TLS_LABEL}</option>
              </FormSelect>
              <div class="flex w-full flex-wrap items-center gap-2 sm:flex-nowrap">
                <label
                  for={fieldIds.rateLimit}
                  class={labelClass('text-xs uppercase tracking-[0.08em]')}
                >
                  {ALERT_EMAIL_RATE_LIMIT_LABEL}
                </label>
                <input
                  id={fieldIds.rateLimit}
                  type="number"
                  min="1"
                  value={props.config.rateLimit || 60}
                  disabled={!canWrite()}
                  onInput={(e) => {
                    const n = parseInt(e.currentTarget.value, 10);
                    if (n >= 1) props.onChange({ ...props.config, rateLimit: n });
                  }}
                  onBlur={(e) => {
                    if (!(parseInt(e.currentTarget.value, 10) >= 1)) {
                      e.currentTarget.value = String(props.config.rateLimit || 60);
                    }
                  }}
                  class={`${controlClass('px-2 py-1 text-sm')} w-20`}
                />
                <span class={formHelpText}>{ALERT_EMAIL_RATE_LIMIT_SUFFIX}</span>
              </div>
            </div>

            <p class={formHelpText}>{ALERT_EMAIL_RETRY_POLICY_HELP}</p>

            <div class="space-y-3 border-t border-border pt-3">
              <div>
                <div class={EMAIL_LABEL_CLASS}>{ALERT_EMAIL_BRANDING_HEADING}</div>
                <p class={formHelpText + ' mt-1'}>{ALERT_EMAIL_BRANDING_HELP}</p>
              </div>
              <div class="grid w-full gap-3 sm:grid-cols-2">
                <For
                  each={
                    [
                      {
                        id: fieldIds.subjectPrefix,
                        key: 'subjectPrefix',
                        label: ALERT_EMAIL_SUBJECT_PREFIX_LABEL,
                        maxLength: ALERT_EMAIL_SUBJECT_PREFIX_MAX_LENGTH,
                        placeholder: ALERT_EMAIL_SUBJECT_PREFIX_PLACEHOLDER,
                        class: formField,
                      },
                      {
                        id: fieldIds.brandName,
                        key: 'brandName',
                        label: ALERT_EMAIL_BRAND_NAME_LABEL,
                        maxLength: ALERT_EMAIL_BRAND_NAME_MAX_LENGTH,
                        placeholder: ALERT_EMAIL_BRAND_NAME_PLACEHOLDER,
                        class: formField,
                      },
                      {
                        id: fieldIds.footerNote,
                        key: 'footerNote',
                        label: ALERT_EMAIL_FOOTER_NOTE_LABEL,
                        maxLength: ALERT_EMAIL_FOOTER_NOTE_MAX_LENGTH,
                        placeholder: ALERT_EMAIL_FOOTER_NOTE_PLACEHOLDER,
                        class: `${formField} sm:col-span-2`,
                      },
                    ] as const
                  }
                >
                  {(field) => (
                    <div class={field.class}>
                      <label for={field.id} class={EMAIL_LABEL_CLASS}>
                        {field.label}
                      </label>
                      <input
                        id={field.id}
                        type="text"
                        maxLength={field.maxLength}
                        value={props.config[field.key] ?? ''}
                        disabled={!canWrite()}
                        onInput={(e) =>
                          props.onChange({ ...props.config, [field.key]: e.currentTarget.value })
                        }
                        placeholder={field.placeholder}
                        class={EMAIL_CONTROL_CLASS}
                      />
                    </div>
                  )}
                </For>
              </div>
            </div>
          </div>
        </Show>
      </div>

      <Show when={props.testResult}>
        {(result) => (
          <AlertDestinationTestResultBanner
            destinationType="email"
            focus={testFocus}
            result={result()}
            destinationLabel="Email"
            guidance={getAlertEmailTestGuidance(result())}
            onDismiss={props.onDismissTestResult}
          />
        )}
      </Show>

      <Show when={canWrite()}>
        <div class="flex flex-wrap items-center justify-end gap-3 pt-2">
          <Show
            when={!props.config.enabled}
            fallback={
              <Show when={hasBlockingIssue()}>
                <span class="text-xs text-muted">{ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT}</span>
              </Show>
            }
          >
            <span class="text-xs text-muted">{ALERT_EMAIL_TEST_DISABLED_HINT}</span>
          </Show>
          <button
            type="button"
            ref={testFocus.setButton}
            onClick={props.onTest}
            disabled={props.testing || !props.config.enabled || hasBlockingIssue()}
            aria-busy={Boolean(props.testing)}
            class="min-h-11 rounded-sm border border-blue-500 px-3 py-1.5 text-xs font-medium text-blue-700 transition-colors hover:bg-blue-50 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 disabled:opacity-50 disabled:cursor-not-allowed sm:min-h-0 dark:border-blue-400 dark:text-blue-300 dark:hover:bg-blue-900/25 dark:focus-visible:ring-offset-surface"
          >
            {getAlertEmailTestButtonLabel(Boolean(props.testing))}
          </button>
        </div>
      </Show>
    </div>
  );
}
