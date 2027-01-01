import { focusIfLost } from '@/utils/focusIfLost';
import { createEffect, createSignal, createUniqueId, For, Show } from 'solid-js';
import type { Accessor } from 'solid-js';

import type { Webhook, WebhookTemplate } from '@/api/notifications';
import { toNotificationMinimumSeverity } from '@/utils/notificationMinimumSeverity';
import {
  ALERT_WEBHOOK_CANCEL_LABEL,
  ALERT_WEBHOOK_DELETE_CONFIRM_LABEL,
  ALERT_WEBHOOK_DELETE_LABEL,
  ALERT_WEBHOOK_EDIT_LABEL,
  ALERT_WEBHOOK_TEST_DISABLED_HINT,
  getAlertWebhookDeleteConfirmPrompt,
  getAlertWebhookServiceLabelFromTemplates,
  getAlertWebhookSummaryLabel,
  getAlertWebhookTestLabel,
  getAlertWebhookToggleAllLabel,
  getAlertWebhookToggleLabel,
} from '@/utils/alertWebhookPresentation';
import {
  getAlertDestinationSeverityLabel,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

import {
  AlertDestinationTestResultBanner,
  createDestinationTestFocus,
} from './AlertDestinationTestResultBanner';
import type { WebhookListError } from './useWebhookConfigState';

interface WebhookConfigListProps {
  webhooks: Webhook[];
  templates: Accessor<WebhookTemplate[]>;
  testing?: string | null;
  testResults?: Record<string, AlertDestinationTestResult>;
  editingId?: string | null;
  onDismissTestResult?: (webhookId: string) => void;
  saving: boolean;
  mutationError?: WebhookListError | null;
  canWrite?: boolean;
  allEnabled: Accessor<boolean>;
  someEnabled: Accessor<boolean>;
  toggleAllWebhooks: (enabled: boolean) => void | Promise<void>;
  onToggleWebhook: (webhook: Webhook) => void | Promise<void>;
  onTestWebhook: (webhook: Webhook) => void;
  onEditWebhook: (webhook: Webhook) => void;
  onDeleteWebhook: (webhook: Webhook) => void;
}

const WEBHOOK_LIST_BTN_BASE =
  'min-h-11 rounded-sm border px-3 py-1 text-xs transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0';
const WEBHOOK_GREEN_TONE =
  'border-green-500 text-green-700 hover:bg-green-50 dark:border-green-600 dark:text-green-400 dark:hover:bg-green-900/25';

export function WebhookConfigList(props: WebhookConfigListProps) {
  const [confirmDeleteId, setConfirmDeleteId] = createSignal<string | null>(null);
  const canWrite = () => props.canWrite !== false;
  const disabledHintId = createUniqueId();
  let disableAllButton: HTMLButtonElement | undefined;
  let enableAllButton: HTMLButtonElement | undefined;
  // The button just used has nothing left to do, so the other one takes focus.
  const toggleAll = async (enabled: boolean) => {
    await props.toggleAllWebhooks(enabled);
    focusIfLost(() => (enableAllButton?.disabled ? disableAllButton : enableAllButton));
  };
  const failureFor = (id?: string) => (
    <Show when={props.mutationError && props.mutationError.webhookId === id}>
      <p role="alert" class="mt-2 break-words text-xs text-red-700 dark:text-red-300">
        {props.mutationError?.message}
      </p>
    </Show>
  );

  createEffect(() => {
    const pendingId = confirmDeleteId();
    if (!pendingId) return;
    if (
      !canWrite() ||
      props.saving ||
      !props.webhooks.some((webhook) => webhook.id === pendingId)
    ) {
      setConfirmDeleteId(null);
    }
  });

  return (
    <div class="space-y-3 w-full">
      <div class="flex flex-col gap-2 rounded-sm border border-border px-3 py-3 text-xs sm:flex-row sm:items-center sm:justify-between">
        <div
          class="text-muted sm:text-sm"
          aria-live="polite"
          aria-atomic="true"
          aria-busy={props.saving}
        >
          {getAlertWebhookSummaryLabel(
            props.webhooks.filter((webhook) => webhook.enabled).length,
            props.webhooks.length,
          )}
        </div>
        <Show when={canWrite()}>
          <div class="flex flex-wrap gap-2 sm:flex-nowrap">
            <button
              type="button"
              ref={disableAllButton}
              onClick={() => void toggleAll(false)}
              disabled={props.saving || !props.someEnabled()}
              class={`${WEBHOOK_LIST_BTN_BASE} w-full border-border hover:bg-surface-hover sm:w-auto`}
            >
              {getAlertWebhookToggleAllLabel(false)}
            </button>
            <button
              type="button"
              ref={enableAllButton}
              onClick={() => void toggleAll(true)}
              disabled={props.saving || props.allEnabled()}
              class={`${WEBHOOK_LIST_BTN_BASE} w-full sm:w-auto ${WEBHOOK_GREEN_TONE}`}
            >
              {getAlertWebhookToggleAllLabel(true)}
            </button>
          </div>
        </Show>
      </div>
      {failureFor()}
      <Show when={canWrite() && !props.allEnabled()}>
        <p id={disabledHintId} class="text-xs text-muted">
          {ALERT_WEBHOOK_TEST_DISABLED_HINT}
        </p>
      </Show>

      <For each={props.webhooks.map((hook) => hook.id)}>
        {(_, index) => {
          const webhook = () => props.webhooks[index()];
          const testFocus = createDestinationTestFocus(() => props.testing === webhook().id);
          let deleteButton: HTMLButtonElement | undefined;
          let cancelButton: HTMLButtonElement | undefined;
          const cancel = () => {
            setConfirmDeleteId(null);
            queueMicrotask(() => deleteButton?.focus());
          };
          return (
            <div
              data-webhook-id={webhook().id}
              class="w-full scroll-mt-24 border border-border px-3 py-3 text-xs sm:text-sm"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="min-w-0 [overflow-wrap:anywhere] font-medium text-base-content">
                  {webhook().name}
                </span>
                <Show
                  when={canWrite()}
                  fallback={
                    <span
                      class={`inline-flex items-center rounded-sm border px-2.5 py-0.5 text-xs font-medium ${webhook().enabled ? 'border-green-500/60 text-green-700 dark:border-green-600/70 dark:text-green-400' : 'border-border text-muted'}`}
                    >
                      {getAlertWebhookToggleLabel(webhook().enabled)}
                    </span>
                  }
                >
                  <button
                    type="button"
                    aria-pressed={webhook().enabled}
                    aria-label={`${getAlertWebhookToggleLabel(webhook().enabled)}: ${webhook().name}`}
                    onClick={async (event) => {
                      const button = event.currentTarget;
                      await props.onToggleWebhook(webhook());
                      if (document.activeElement === document.body) button.focus();
                    }}
                    disabled={props.saving}
                    class={`${WEBHOOK_LIST_BTN_BASE} font-medium ${webhook().enabled ? WEBHOOK_GREEN_TONE : 'border-border text-muted hover:bg-surface-hover'}`}
                  >
                    {getAlertWebhookToggleLabel(webhook().enabled)}
                  </button>
                </Show>
              </div>
              {failureFor(webhook().id)}
              <div class="mt-2 flex flex-wrap gap-2 text-[11px] text-muted sm:text-xs">
                <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                  {getAlertWebhookServiceLabelFromTemplates(
                    webhook().service || 'generic',
                    props.templates(),
                  )}
                </span>
                <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                  {webhook().method}
                </span>
                <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                  {getAlertDestinationSeverityLabel(
                    toNotificationMinimumSeverity(webhook().minimumSeverity),
                  )}
                </span>
                <For each={webhook().tagFilter ?? []}>
                  {(tag) => (
                    <span class="max-w-full [overflow-wrap:anywhere] rounded-sm bg-sky-50 px-2 py-0.5 text-sky-700 dark:bg-sky-900/25 dark:text-sky-300">
                      {tag}
                    </span>
                  )}
                </For>
                <Show when={(webhook().tagFilter?.length ?? 0) > 1}>
                  <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-muted">
                    Match {webhook().tagFilterMode === 'any' ? 'any' : 'all'}
                  </span>
                </Show>
              </div>
              <p class="mt-2 break-all text-[11px] font-mono text-muted sm:text-xs">
                {webhook().url}
              </p>
              <Show
                when={
                  webhook().id && props.editingId !== webhook().id
                    ? props.testResults?.[webhook().id]
                    : undefined
                }
              >
                {(result) => (
                  <AlertDestinationTestResultBanner
                    destinationType="webhook"
                    focus={testFocus}
                    class="mt-3"
                    result={result()}
                    destinationLabel={webhook().name}
                    onDismiss={
                      props.onDismissTestResult
                        ? () => props.onDismissTestResult?.(webhook().id)
                        : undefined
                    }
                  />
                )}
              </Show>
              <Show when={canWrite()}>
                <div class="mt-3 flex flex-wrap items-center gap-2 border-t border-border-subtle pt-2 sm:justify-end w-full">
                  <Show
                    when={Boolean(webhook().id) && confirmDeleteId() === webhook().id}
                    fallback={
                      <>
                        <button
                          type="button"
                          ref={testFocus.setButton}
                          aria-label={`${getAlertWebhookTestLabel(props.testing === webhook().id)} ${webhook().name}`}
                          aria-busy={props.testing === webhook().id}
                          aria-describedby={webhook().enabled ? undefined : disabledHintId}
                          onClick={() => props.onTestWebhook(webhook())}
                          // Tests run one at a time; a second click would be ignored.
                          disabled={props.saving || Boolean(props.testing) || !webhook().enabled}
                          class={`${WEBHOOK_LIST_BTN_BASE} border-border text-base-content hover:bg-surface-hover`}
                        >
                          {getAlertWebhookTestLabel(props.testing === webhook().id)}
                        </button>
                        <button
                          type="button"
                          data-webhook-edit={webhook().id}
                          aria-label={`${ALERT_WEBHOOK_EDIT_LABEL} ${webhook().name}`}
                          onClick={() => props.onEditWebhook(webhook())}
                          disabled={props.saving}
                          class={`${WEBHOOK_LIST_BTN_BASE} border-blue-300 text-blue-700 hover:bg-blue-50 dark:border-blue-500 dark:text-blue-300 dark:hover:bg-blue-900/25`}
                        >
                          {ALERT_WEBHOOK_EDIT_LABEL}
                        </button>
                        <button
                          type="button"
                          ref={(el) => {
                            deleteButton = el;
                          }}
                          aria-label={`${ALERT_WEBHOOK_DELETE_LABEL} ${webhook().name}`}
                          onClick={() => {
                            if (!webhook().id) return;
                            setConfirmDeleteId(webhook().id);
                            queueMicrotask(() => cancelButton?.focus());
                          }}
                          disabled={props.saving}
                          class={`${WEBHOOK_LIST_BTN_BASE} border-red-300 text-red-600 hover:bg-red-50 focus-visible:ring-red-500 dark:border-red-500 dark:text-red-300 dark:hover:bg-red-900/25`}
                        >
                          {ALERT_WEBHOOK_DELETE_LABEL}
                        </button>
                      </>
                    }
                  >
                    <div
                      role="group"
                      onKeyDown={(event) => {
                        if (event.key !== 'Escape') return;
                        event.stopPropagation();
                        cancel();
                      }}
                      aria-label={getAlertWebhookDeleteConfirmPrompt(webhook().name)}
                      class="flex flex-wrap items-center gap-2 sm:ml-auto"
                    >
                      <span class="min-w-0 [overflow-wrap:anywhere] text-xs font-medium text-red-700 dark:text-red-300">
                        {getAlertWebhookDeleteConfirmPrompt(webhook().name)}
                      </span>
                      <button
                        type="button"
                        aria-label={`Cancel delete ${webhook().name}`}
                        ref={(el) => {
                          cancelButton = el;
                        }}
                        onClick={cancel}
                        disabled={props.saving}
                        class={`${WEBHOOK_LIST_BTN_BASE} border-border text-base-content hover:bg-surface-hover`}
                      >
                        {ALERT_WEBHOOK_CANCEL_LABEL}
                      </button>
                      <button
                        type="button"
                        aria-label={`Confirm delete ${webhook().name}`}
                        onClick={() => {
                          setConfirmDeleteId(null);
                          props.onDeleteWebhook(webhook());
                        }}
                        disabled={props.saving}
                        class={`${WEBHOOK_LIST_BTN_BASE} border-red-600 bg-red-600 font-medium text-white hover:bg-red-700 focus-visible:ring-red-500 dark:border-red-500 dark:bg-red-600 dark:hover:bg-red-500`}
                      >
                        {ALERT_WEBHOOK_DELETE_CONFIRM_LABEL}
                      </button>
                    </div>
                  </Show>
                </div>
              </Show>
            </div>
          );
        }}
      </For>
    </div>
  );
}
