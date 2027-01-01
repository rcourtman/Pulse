import { focusIfLost } from '@/utils/focusIfLost';
import { createMemo, createUniqueId, Index, Show, For, onMount, untrack } from 'solid-js';
import type { Accessor } from 'solid-js';

import type { WebhookTemplate } from '@/api/notifications';
import {
  ALERT_WEBHOOK_ADD_LABEL,
  ALERT_WEBHOOK_CANCEL_LABEL,
  ALERT_WEBHOOK_CUSTOM_FIELD_ADD_LABEL,
  ALERT_WEBHOOK_ENABLE_LABEL,
  ALERT_WEBHOOK_HEADER_ADD_LABEL,
  ALERT_WEBHOOK_MENTION_HELP_LABEL,
  ALERT_WEBHOOK_NAME_PLACEHOLDER,
  ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER,
  ALERT_WEBHOOK_PAYLOAD_VARIABLES,
  ALERT_WEBHOOK_TEMPLATE_LOAD_WARNING,
  ALERT_WEBHOOK_URL_PLACEHOLDER,
  getAlertWebhookCustomFieldsHelp,
  getAlertWebhookHeadersNotice,
  getAlertWebhookMentionHelpFromTemplates,
  getAlertWebhookMentionPlaceholderFromTemplates,
  getAlertWebhookMissingRequiredMessage,
  getAlertWebhookServiceLabelFromTemplates,
  getAlertWebhookServices,
  getAlertWebhookTestLabel,
  getAlertWebhookUrlNotice,
  hasAlertWebhookMaskedValues,
  hasAlertWebhookMentionSupportFromTemplates,
  shouldShowAlertWebhookCustomFields,
} from '@/utils/alertWebhookPresentation';
import {
  formCheckbox,
  formField,
  formHelpText,
  controlClass,
  labelClass,
} from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { TagInput } from '@/components/shared/TagInput';

import type {
  CustomFieldInput,
  HeaderInput,
  WebhookConfigFormData,
  WebhookFormValidation,
} from './useWebhookConfigState';
import {
  ALERT_DESTINATION_RESOURCE_TAG_HELP,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';
import {
  AlertDestinationTestResultBanner,
  createDestinationTestFocus,
} from './AlertDestinationTestResultBanner';
import { DestinationSeveritySelect } from './DestinationSeveritySelect';

type SetterLike<T> = (value: T | ((prev: T) => T)) => T;

interface WebhookConfigFormProps {
  editingId: Accessor<string | null>;
  formData: Accessor<WebhookConfigFormData>;
  formValidation: Accessor<WebhookFormValidation>;
  setFormData: SetterLike<WebhookConfigFormData>;
  templates: Accessor<WebhookTemplate[]>;
  currentTemplate: Accessor<WebhookTemplate | undefined>;
  showServiceDropdown: Accessor<boolean>;
  setShowServiceDropdown: SetterLike<boolean>;
  headerInputs: Accessor<HeaderInput[]>;
  customFieldInputs: Accessor<CustomFieldInput[]>;
  selectService: (service: string) => void;
  updateHeaderInput: (index: number, patch: Partial<HeaderInput>) => void;
  removeHeaderInput: (index: number) => void;
  addHeaderInput: () => void;
  updateCustomFieldInput: (index: number, patch: Partial<CustomFieldInput>) => void;
  removeCustomFieldInput: (index: number) => void;
  addCustomFieldInput: () => void;
  clearMaskedSecrets?: () => void;
  cancelForm: () => void;
  testWebhookForm: () => void;
  saveWebhook: (submit: HTMLButtonElement) => void;
  testing?: string | null;
  testResult?: Accessor<AlertDestinationTestResult | null>;
  onDismissTestResult?: () => void;
  saving: Accessor<boolean>;
  saveError: Accessor<string | null>;
  templateLoadError?: Accessor<boolean>;
  retryingTemplates?: Accessor<boolean>;
  retryLoadTemplates?: () => void | Promise<void>;
}

const WEBHOOK_LABEL_CLASS = labelClass();
const WEBHOOK_INPUT_CLASS = controlClass('px-2 py-1.5');
const WEBHOOK_PAIR_INPUT_CLASS = controlClass('w-full flex-1 px-2 py-1.5 text-xs font-mono');
const WEBHOOK_SECONDARY_BUTTON_CLASS =
  'min-h-11 rounded-sm border border-border px-3 py-1.5 text-xs hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0';
const WEBHOOK_INLINE_ERROR_CLASS =
  'mt-1.5 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100';
const WEBHOOK_INLINE_NOTICE_CLASS =
  'mt-1.5 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100';
const WEBHOOK_INLINE_ACTION_CLASS =
  'min-h-11 shrink-0 rounded-sm border border-current/30 bg-surface px-2.5 py-1 text-xs font-medium hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0';

export function WebhookConfigForm(props: WebhookConfigFormProps) {
  const receiverHelpId = createUniqueId();
  const saveErrorId = createUniqueId();
  const services = createMemo(() => getAlertWebhookServices(props.templates()));
  const choicesOpen = () => services().length > 0 && props.showServiceDropdown();
  const selectedService = createMemo(() => props.formData().service);
  const originalService = untrack(selectedService);
  let editor!: HTMLFieldSetElement;
  let serviceButton!: HTMLButtonElement;
  let urlInput!: HTMLInputElement;
  let addHeaderButton!: HTMLButtonElement;
  let addCustomFieldButton: HTMLButtonElement | undefined;

  // The form follows every saved webhook, regardless of which row opened it.
  const focusService = () => {
    serviceButton.focus({ preventScroll: true });
    editor.scrollIntoView?.({ block: 'start' });
  };
  onMount(focusService);
  const retryTemplates = async () => {
    await props.retryLoadTemplates?.();
    if (serviceButton.isConnected && document.activeElement === document.body) focusService();
  };
  const chooseService = (service: string) => {
    props.selectService(service);
    focusService();
  };
  const closeServiceChoices = (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || !choicesOpen()) return;
    event.preventDefault();
    event.stopPropagation();
    props.setShowServiceDropdown(false);
    focusService();
  };

  const isTestingForm = () => props.testing === (props.editingId() || 'temp-new-webhook');
  const testFocus = createDestinationTestFocus(isTestingForm);
  const validation = createMemo(() => props.formValidation());
  const urlIssue = () => validation().urlIssue;
  const urlNotice = () =>
    getAlertWebhookUrlNotice(
      props.formData().url,
      props.formData().service,
      props.headerInputs(),
      props.formData().payloadTemplate || '',
    );
  const maskedSecretOriginIssue = () => validation().maskedSecretOriginIssue;
  const hasMaskedSecrets = () =>
    Boolean(props.editingId()) &&
    hasAlertWebhookMaskedValues(props.headerInputs(), props.customFieldInputs());
  const payloadTemplateIssue = () => validation().payloadTemplateIssue;
  const customFieldsIssue = () => validation().customFieldsIssue;
  const headersIssue = () => validation().headersIssue;
  const headersNotice = () =>
    getAlertWebhookHeadersNotice(props.headerInputs(), props.formData().service);
  const hasValidationIssues = () => validation().hasValidationIssues;
  const usesURLTemplate = () => props.formData().url.includes('{{');
  const urlDescribedBy = () =>
    [
      usesURLTemplate() ? 'alert-webhook-url-help' : null,
      urlIssue() ? 'alert-webhook-url-issue' : null,
      urlNotice() ? 'alert-webhook-url-notice' : null,
      maskedSecretOriginIssue() ? 'alert-webhook-origin-issue' : null,
    ]
      .filter(Boolean)
      .join(' ');
  const missingRequiredLabels = () => validation().missingRequiredLabels;
  const missingRequiredMessage = () =>
    getAlertWebhookMissingRequiredMessage(missingRequiredLabels());
  const canSubmitOrTest = () => validation().canSubmitOrTest;

  return (
    <fieldset
      ref={editor}
      class="min-w-0 scroll-mt-24 space-y-4 border-0 p-0 text-sm"
      disabled={props.saving()}
      aria-busy={props.saving()}
    >
      <legend class="sr-only">Webhook configuration</legend>
      <Show when={props.editingId()}>
        <p id={receiverHelpId} class={formHelpText}>
          Changing the URL, headers, custom fields, HTTP method, service or template stops recovery
          messages for alerts already sent.
        </p>
      </Show>
      <div>
        <div class="flex items-center justify-between mb-4">
          <span class="text-sm font-medium text-base-content">Service Type</span>
          <button
            type="button"
            ref={serviceButton}
            aria-describedby={props.editingId() ? receiverHelpId : undefined}
            aria-expanded={choicesOpen()}
            aria-disabled={services().length === 0}
            onKeyDown={closeServiceChoices}
            onClick={() => {
              if (services().length) props.setShowServiceDropdown((open) => !open);
            }}
            class="min-h-11 rounded-xs text-sm text-blue-700 hover:text-blue-800 aria-disabled:cursor-default aria-disabled:text-muted focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300 dark:hover:text-blue-200"
          >
            {getAlertWebhookServiceLabelFromTemplates(props.formData().service, props.templates())}
            {services().length > 0 ? ' →' : ''}
          </button>
        </div>

        <Show when={props.templateLoadError?.()}>
          <div
            role="status"
            class="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-sm border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/30 dark:text-amber-100"
          >
            <span>{ALERT_WEBHOOK_TEMPLATE_LOAD_WARNING}</span>
            <Show when={props.retryLoadTemplates}>
              <button
                type="button"
                onClick={retryTemplates}
                disabled={props.saving() || Boolean(props.retryingTemplates?.())}
                aria-busy={Boolean(props.retryingTemplates?.())}
                class={WEBHOOK_INLINE_ACTION_CLASS}
              >
                {props.retryingTemplates?.() ? 'Retrying…' : 'Retry'}
              </button>
            </Show>
          </div>
        </Show>

        <Show when={choicesOpen()}>
          <div class="grid grid-cols-1 md:grid-cols-2 gap-2 border border-border px-3 py-2 mb-3 text-xs">
            <For each={services()}>
              {(service) => (
                <button
                  type="button"
                  aria-pressed={props.formData().service === service.id}
                  onKeyDown={closeServiceChoices}
                  onClick={() => chooseService(service.id)}
                  class={`min-h-11 rounded-sm px-2 py-1.5 text-left border transition-colors text-xs focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 ${
                    props.formData().service === service.id
                      ? 'border-blue-500 bg-blue-50 dark:bg-blue-900/25'
                      : 'border-border hover:bg-surface-hover'
                  }`}
                >
                  <div class="font-medium text-xs text-base-content">{service.label}</div>
                  <div class="text-[11px] text-muted mt-1">{service.description}</div>
                </button>
              )}
            </For>
          </div>
        </Show>

        <Show when={props.currentTemplate()?.instructions}>
          {(instructions) => (
            <details
              open={!props.editingId() || selectedService() !== originalService}
              class="text-xs leading-relaxed text-base-content"
            >
              <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 font-medium text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-1 dark:text-blue-300">
                Setup Instructions
              </summary>
              <p class="mt-2 whitespace-pre-line break-words border-l-2 border-border pl-3">
                {instructions()}
              </p>
            </details>
          )}
        </Show>
      </div>

      <div class="grid w-full grid-cols-1 gap-3 md:grid-cols-2">
        <div class={formField}>
          <label for="alert-webhook-name" class={WEBHOOK_LABEL_CLASS}>
            Name
          </label>
          <input
            id="alert-webhook-name"
            type="text"
            value={props.formData().name}
            onInput={(e) => props.setFormData((prev) => ({ ...prev, name: e.currentTarget.value }))}
            placeholder={props.currentTemplate()?.name || ALERT_WEBHOOK_NAME_PLACEHOLDER}
            class={WEBHOOK_INPUT_CLASS}
          />
        </div>

        <FormSelect
          id="alert-webhook-http-method"
          label="HTTP method"
          value={props.formData().method}
          onChange={(e) =>
            props.setFormData((prev) => ({ ...prev, method: e.currentTarget.value }))
          }
          selectBaseClass={controlClass('px-2 py-1.5 pr-8 appearance-none')}
        >
          <option value="POST">POST</option>
          <option value="PUT">PUT</option>
          <option value="PATCH">PATCH</option>
        </FormSelect>
      </div>

      <div class={formField}>
        <label for="alert-webhook-url" class={WEBHOOK_LABEL_CLASS}>
          Webhook URL
        </label>
        <input
          ref={urlInput}
          id="alert-webhook-url"
          type="url"
          value={props.formData().url}
          onInput={(e) => props.setFormData((prev) => ({ ...prev, url: e.currentTarget.value }))}
          placeholder={props.currentTemplate()?.urlPattern || ALERT_WEBHOOK_URL_PLACEHOLDER}
          aria-invalid={Boolean(urlIssue() || maskedSecretOriginIssue()) || undefined}
          aria-describedby={urlDescribedBy()}
          class={controlClass('px-2 py-1.5 font-mono')}
        />
        <Show when={urlIssue()}>
          {(issue) => (
            <div id="alert-webhook-url-issue" role="alert" class={WEBHOOK_INLINE_ERROR_CLASS}>
              <span class="min-w-0 flex-1 break-words">{issue().message}</span>
              <Show when={issue().actionLabel && issue().suggestedUrl}>
                <button
                  type="button"
                  onClick={() => {
                    props.setFormData((prev) => ({
                      ...prev,
                      url: issue().suggestedUrl ?? prev.url,
                    }));
                    focusIfLost(() => urlInput);
                  }}
                  class={WEBHOOK_INLINE_ACTION_CLASS}
                >
                  {issue().actionLabel}
                </button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={urlNotice()}>
          {(notice) => (
            <div id="alert-webhook-url-notice" class={WEBHOOK_INLINE_NOTICE_CLASS}>
              <span class="min-w-0 flex-1 break-words">{notice().message}</span>
              <Show
                when={notice().actionLabel && (notice().suggestedUrl || notice().suggestedService)}
              >
                <button
                  type="button"
                  onClick={() => {
                    const suggestedService = notice().suggestedService;
                    if (suggestedService) {
                      chooseService(suggestedService);
                      return;
                    }
                    props.setFormData((prev) => ({
                      ...prev,
                      url: notice().suggestedUrl ?? prev.url,
                    }));
                    focusIfLost(() => urlInput);
                  }}
                  class={WEBHOOK_INLINE_ACTION_CLASS}
                >
                  {notice().actionLabel}
                </button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={maskedSecretOriginIssue()}>
          {(originIssue) => (
            <div id="alert-webhook-origin-issue" role="alert" class={WEBHOOK_INLINE_ERROR_CLASS}>
              <span class="min-w-0 flex-1 break-words">{originIssue().message}</span>
              <Show when={props.clearMaskedSecrets}>
                <button
                  type="button"
                  onClick={() => {
                    props.clearMaskedSecrets?.();
                    focusIfLost(() => urlInput);
                  }}
                  class={WEBHOOK_INLINE_ACTION_CLASS}
                >
                  Clear saved values
                </button>
              </Show>
            </div>
          )}
        </Show>
        <Show when={usesURLTemplate()}>
          <p id="alert-webhook-url-help" class={formHelpText + ' mt-1'}>
            Use <code class="font-mono text-[11px] text-muted">{'{{urlpath .Message}}'}</code> in
            the path or{' '}
            <code class="font-mono text-[11px] text-muted">{'{{urlquery .Message}}'}</code> in the
            query.
          </p>
        </Show>
      </div>

      <div class="space-y-2 border-t border-border pt-3">
        <DestinationSeveritySelect
          id="alert-webhook-minimum-severity"
          value={props.formData().minimumSeverity ?? 'all'}
          compact
          onChange={(minimumSeverity) =>
            props.setFormData((prev) => ({ ...prev, minimumSeverity }))
          }
        />
      </div>

      <div class="space-y-2 border-t border-border pt-3">
        <div>
          <div class={WEBHOOK_LABEL_CLASS}>Resource tag routing</div>
          <p class={formHelpText + ' mt-1'}>{ALERT_DESTINATION_RESOURCE_TAG_HELP}</p>
        </div>
        <TagInput
          tags={props.formData().tagFilter ?? []}
          label="Resource tag routing"
          onChange={(tagFilter) => props.setFormData((prev) => ({ ...prev, tagFilter }))}
          placeholder="Add a resource tag"
        />
        <Show when={(props.formData().tagFilter?.length ?? 0) > 1}>
          <FormSelect
            id="alert-webhook-tag-mode"
            label="Tag matching"
            value={props.formData().tagFilterMode === 'any' ? 'any' : 'all'}
            onChange={(event) =>
              props.setFormData((prev) => ({
                ...prev,
                tagFilterMode: event.currentTarget.value === 'any' ? 'any' : 'all',
              }))
            }
            selectBaseClass={WEBHOOK_INPUT_CLASS}
          >
            <option value="all">Match all tags</option>
            <option value="any">Match any tag</option>
          </FormSelect>
        </Show>
      </div>

      <Show
        when={hasAlertWebhookMentionSupportFromTemplates(
          props.formData().service,
          props.templates(),
        )}
      >
        <div class={formField}>
          <label for="alert-webhook-mention" class={labelClass('flex items-center gap-2')}>
            Mention
            <span class="text-xs text-muted">{ALERT_WEBHOOK_MENTION_HELP_LABEL}</span>
          </label>
          <input
            id="alert-webhook-mention"
            type="text"
            value={props.formData().mention || ''}
            onInput={(e) =>
              props.setFormData((prev) => ({ ...prev, mention: e.currentTarget.value }))
            }
            placeholder={getAlertWebhookMentionPlaceholderFromTemplates(
              props.formData().service,
              props.templates(),
            )}
            class={WEBHOOK_INPUT_CLASS}
          />
          <Show
            when={getAlertWebhookMentionHelpFromTemplates(
              props.formData().service,
              props.templates(),
            )}
          >
            <p class={formHelpText + ' mt-1'}>
              {getAlertWebhookMentionHelpFromTemplates(props.formData().service, props.templates())}
            </p>
          </Show>
        </div>
      </Show>

      <Show when={props.formData().service === 'generic'}>
        <div>
          <details open={untrack(() => Boolean(props.formData().payloadTemplate))}>
            <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 font-medium text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-1 dark:text-blue-300">
              Message format
              <span class="ml-2 text-xs font-normal text-muted">
                {props.formData().payloadTemplate ? 'Custom JSON' : 'Default JSON'}
              </span>
            </summary>
            <FormTextarea
              id="alert-webhook-payload-template"
              label="Custom payload template (JSON)"
              value={props.formData().payloadTemplate || ''}
              onInput={(e) =>
                props.setFormData((prev) => ({
                  ...prev,
                  payloadTemplate: e.currentTarget.value,
                }))
              }
              placeholder={ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER}
              rows={8}
              aria-invalid={Boolean(payloadTemplateIssue()) || undefined}
              aria-describedby={
                payloadTemplateIssue() ? 'alert-webhook-payload-template-issue' : undefined
              }
              textareaBaseClass={controlClass('px-2 py-1.5 text-xs font-mono min-h-[160px]')}
              help={
                <>
                  Put | jsonString after every text variable, because alert text can contain quotes.
                  Available variables: {ALERT_WEBHOOK_PAYLOAD_VARIABLES}
                </>
              }
              helpClass="mt-1"
            />
          </details>
          <Show when={payloadTemplateIssue()}>
            {(issue) => (
              <div
                id="alert-webhook-payload-template-issue"
                role="alert"
                class={WEBHOOK_INLINE_ERROR_CLASS}
              >
                <span>{issue()}</span>
              </div>
            )}
          </Show>
        </div>
      </Show>

      <Show
        when={shouldShowAlertWebhookCustomFields(
          props.formData().service,
          props.customFieldInputs().length,
        )}
      >
        <div class={formField}>
          <Show when={props.customFieldInputs().length > 0}>
            <span class={labelClass('flex flex-wrap items-center gap-x-2')}>
              Custom fields
              <code class="font-mono text-[11px] text-muted">{'{{.CustomFields.<name>}}'}</code>
            </span>
          </Show>
          <div class="space-y-2 text-xs">
            <Index each={props.customFieldInputs()}>
              {(field, index) => (
                <div class="flex flex-col gap-2 text-xs sm:flex-row sm:items-end">
                  <div class="flex flex-1 flex-col gap-1">
                    <Show when={field().label}>
                      <span class="flex items-center gap-1.5 text-[11px] text-muted">
                        <span>{field().label}</span>
                        <Show when={field().required}>
                          <span class="text-amber-700 dark:text-amber-300">(required)</span>
                        </Show>
                      </span>
                    </Show>
                    <input
                      type="text"
                      value={field().key}
                      disabled={field().required}
                      onInput={(e) =>
                        props.updateCustomFieldInput(index, { key: e.currentTarget.value })
                      }
                      placeholder="Field name"
                      aria-label={`Custom field ${index + 1} key`}
                      aria-invalid={Boolean(customFieldsIssue()) || undefined}
                      aria-describedby={
                        customFieldsIssue() ? 'alert-webhook-custom-fields-issue' : undefined
                      }
                      class={WEBHOOK_PAIR_INPUT_CLASS}
                    />
                  </div>
                  <input
                    type="text"
                    value={field().value}
                    required={Boolean(field().required)}
                    onInput={(e) =>
                      props.updateCustomFieldInput(index, { value: e.currentTarget.value })
                    }
                    placeholder={field().placeholder || 'Value'}
                    aria-label={
                      field().label ? `${field().label} value` : `Custom field ${index + 1} value`
                    }
                    aria-invalid={Boolean(customFieldsIssue()) || undefined}
                    aria-describedby={
                      customFieldsIssue() ? 'alert-webhook-custom-fields-issue' : undefined
                    }
                    class={WEBHOOK_PAIR_INPUT_CLASS}
                  />
                  <Show when={!field().required}>
                    <button
                      type="button"
                      aria-label={`Remove custom field ${index + 1}`}
                      onClick={() => {
                        props.removeCustomFieldInput(index);
                        focusIfLost(() => addCustomFieldButton);
                      }}
                      class="min-h-11 self-end rounded-sm px-2 py-1 text-xs text-red-600 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-red-400"
                    >
                      Remove
                    </button>
                  </Show>
                </div>
              )}
            </Index>
            <button
              ref={addCustomFieldButton}
              type="button"
              onClick={props.addCustomFieldInput}
              class="min-h-11 w-full rounded-sm border border-dashed border-border px-2 py-1 text-xs hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
            >
              {ALERT_WEBHOOK_CUSTOM_FIELD_ADD_LABEL}
            </button>
          </div>
          <Show when={customFieldsIssue()}>
            {(issue) => (
              <div
                id="alert-webhook-custom-fields-issue"
                role="alert"
                class={WEBHOOK_INLINE_ERROR_CLASS}
              >
                <span>{issue()}</span>
              </div>
            )}
          </Show>
          <Show when={getAlertWebhookCustomFieldsHelp(props.formData().service)}>
            {(helpText) => <p class="mt-2 text-xs text-muted">{helpText()}</p>}
          </Show>
        </div>
      </Show>

      <div class={formField}>
        <span class={labelClass('flex flex-wrap items-center gap-x-2')}>
          Custom headers
          <span class="text-xs text-muted">For tokens and API keys</span>
        </span>
        <div class="space-y-2 text-xs">
          <Index each={props.headerInputs()}>
            {(header, index) => (
              <div class="flex flex-col gap-2 text-xs sm:flex-row">
                <input
                  type="text"
                  value={header().key}
                  onInput={(e) => props.updateHeaderInput(index, { key: e.currentTarget.value })}
                  placeholder="Header name"
                  aria-label={`Custom header ${index + 1} name`}
                  aria-invalid={Boolean(headersIssue()) || undefined}
                  aria-describedby={headersIssue() ? 'alert-webhook-headers-issue' : undefined}
                  class={WEBHOOK_PAIR_INPUT_CLASS}
                />
                <input
                  type="text"
                  value={header().value}
                  onInput={(e) => props.updateHeaderInput(index, { value: e.currentTarget.value })}
                  placeholder="Header value"
                  aria-label={`Custom header ${index + 1} value`}
                  aria-invalid={Boolean(headersIssue()) || undefined}
                  aria-describedby={headersIssue() ? 'alert-webhook-headers-issue' : undefined}
                  class={WEBHOOK_PAIR_INPUT_CLASS}
                />
                <button
                  type="button"
                  aria-label={`Remove custom header ${index + 1}`}
                  onClick={() => {
                    props.removeHeaderInput(index);
                    focusIfLost(() => addHeaderButton);
                  }}
                  class="min-h-11 self-end rounded-sm px-2 py-1 text-xs text-red-600 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-red-400"
                >
                  Remove
                </button>
              </div>
            )}
          </Index>
          <button
            ref={addHeaderButton}
            type="button"
            onClick={props.addHeaderInput}
            class="min-h-11 w-full rounded-sm border border-dashed border-border px-2 py-1 text-xs hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
          >
            {ALERT_WEBHOOK_HEADER_ADD_LABEL}
          </button>
        </div>
        <Show when={headersIssue()}>
          {(issue) => (
            <div id="alert-webhook-headers-issue" role="alert" class={WEBHOOK_INLINE_ERROR_CLASS}>
              <span>{issue()}</span>
            </div>
          )}
        </Show>
        <Show when={headersNotice()}>
          {(notice) => (
            <div class={WEBHOOK_INLINE_NOTICE_CLASS}>
              <span>{notice()}</span>
            </div>
          )}
        </Show>
        <Show when={props.headerInputs().some(({ key }) => key.toLowerCase() !== 'content-type')}>
          <p class="mt-2 text-xs text-muted">
            Authorization (Bearer token), X-API-Key, X-Auth-Token
          </p>
        </Show>
        <Show when={hasMaskedSecrets()}>
          <p class="mt-1 text-xs text-muted">
            Saved values shown as ***REDACTED*** stay unchanged for the same host and port. Changing
            the webhook scheme, host, or port requires entering them again.
          </p>
        </Show>
      </div>

      <div>
        <label class="flex items-center gap-2 text-sm text-base-content">
          <input
            type="checkbox"
            checked={props.formData().enabled}
            onChange={(e) =>
              props.setFormData((prev) => ({ ...prev, enabled: e.currentTarget.checked }))
            }
            class={formCheckbox}
          />
          <span>{ALERT_WEBHOOK_ENABLE_LABEL}</span>
        </label>
      </div>

      <Show when={props.saveError()}>
        <p id={saveErrorId} role="alert" class="text-sm text-red-700 dark:text-red-300">
          {props.saveError()}
        </p>
      </Show>

      <Show
        when={missingRequiredMessage()}
        fallback={
          <Show when={hasValidationIssues()}>
            <p class="text-xs text-muted">
              Fix the highlighted webhook fields above to save or test.
            </p>
          </Show>
        }
      >
        {(message) => <p class="text-xs text-muted">{message()}</p>}
      </Show>

      <Show when={props.testResult?.()}>
        {(result) => (
          <AlertDestinationTestResultBanner
            destinationType="webhook"
            focus={testFocus}
            result={result()}
            destinationLabel={props.formData().name.trim() || 'webhook'}
            onDismiss={props.onDismissTestResult}
          />
        )}
      </Show>

      <div class="flex flex-wrap justify-end gap-2 text-xs">
        <button type="button" onClick={props.cancelForm} class={WEBHOOK_SECONDARY_BUTTON_CLASS}>
          {ALERT_WEBHOOK_CANCEL_LABEL}
        </button>
        <Show when={props.formData().url.trim() && props.formData().name.trim()}>
          <button
            type="button"
            ref={testFocus.setButton}
            onClick={props.testWebhookForm}
            disabled={Boolean(props.testing) || !canSubmitOrTest()}
            aria-busy={isTestingForm()}
            class={`${WEBHOOK_SECONDARY_BUTTON_CLASS} disabled:cursor-not-allowed disabled:opacity-50`}
          >
            {getAlertWebhookTestLabel(isTestingForm(), true)}
          </button>
        </Show>
        <button
          type="button"
          onClick={(event) => props.saveWebhook(event.currentTarget)}
          aria-describedby={props.saveError() ? saveErrorId : undefined}
          disabled={props.saving() || !canSubmitOrTest()}
          class="min-h-11 rounded-sm bg-blue-600 px-3 py-1.5 text-xs text-white hover:bg-blue-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0"
        >
          {props.saving()
            ? 'Saving…'
            : props.editingId()
              ? 'Update Webhook'
              : ALERT_WEBHOOK_ADD_LABEL}
        </button>
      </div>
    </fieldset>
  );
}
