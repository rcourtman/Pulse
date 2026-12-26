import { createEffect, createSignal, For, Index, Show } from 'solid-js';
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

import { AlertDestinationTestResultBanner } from './AlertDestinationTestResultBanner';

interface WebhookConfigListProps {
  webhooks: Webhook[];
  templates: Accessor<WebhookTemplate[]>;
  testing?: string | null;
  testResults?: Record<string, AlertDestinationTestResult>;
  editingId?: string | null;
  onDismissTestResult?: (webhookId: string) => void;
  saving: boolean;
  canWrite?: boolean;
  toggleAllWebhooks: (enabled: boolean) => void;
  onToggleWebhook: (webhook: Webhook) => void;
  onTestWebhook: (webhook: Webhook) => void;
  onEditWebhook: (webhook: Webhook) => void;
  onDeleteWebhook: (webhook: Webhook) => void;
}

const BTN =
  'min-h-11 rounded-sm border px-3 py-1 text-xs transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-0';
const BTN_NEUTRAL = `${BTN} border-border text-base-content hover:bg-surface-hover`;
const BTN_GREEN = `${BTN} border-green-500 text-green-700 hover:bg-green-50 dark:border-green-600 dark:text-green-400 dark:hover:bg-green-900/25`;
const META_PILL = 'rounded-sm bg-surface-alt px-2 py-0.5 text-base-content';

export function WebhookConfigList(props: WebhookConfigListProps) {
  const [confirmDeleteId, setConfirmDeleteId] = createSignal<string | null>(null);
  const canWrite = () => props.canWrite !== false;
  const enabledCount = () => props.webhooks.filter((w) => w.enabled).length;
  let listRef: HTMLDivElement | undefined;
  let pendingToggleId: string | null = null;
  let wasSaving = false;

  const focusControl = (webhookId: string, control: 'toggle' | 'delete' | 'cancel') =>
    queueMicrotask(() => {
      const card = Array.from(
        listRef?.querySelectorAll<HTMLElement>('[data-webhook-id]') ?? [],
      ).find((el) => el.dataset.webhookId === webhookId);
      const btn = card?.querySelector<HTMLButtonElement>(`[data-webhook-control="${control}"]`);
      if (btn?.isConnected && !btn.disabled) btn.focus();
    });

  const cancelDelete = (id: string) => {
    setConfirmDeleteId(null);
    focusControl(id, 'delete');
  };

  createEffect(() => {
    const isSaving = props.saving;
    if (wasSaving && !isSaving && pendingToggleId) {
      focusControl(pendingToggleId, 'toggle');
      pendingToggleId = null;
    }
    wasSaving = isSaving;
    const pendingId = confirmDeleteId();
    if (pendingId && (!canWrite() || isSaving || !props.webhooks.some((w) => w.id === pendingId))) {
      setConfirmDeleteId(null);
    }
  });

  return (
    <div ref={listRef} class="space-y-3 w-full">
      <div class="flex flex-col gap-2 rounded-sm border border-border px-3 py-3 text-xs sm:flex-row sm:items-center sm:justify-between">
        <div class="text-muted sm:text-sm">
          {getAlertWebhookSummaryLabel(enabledCount(), props.webhooks.length)}
        </div>
        <Show when={canWrite()}>
          <div class="flex flex-wrap gap-2 sm:flex-nowrap">
            <button
              type="button"
              onClick={() => props.toggleAllWebhooks(false)}
              disabled={props.saving || enabledCount() === 0}
              class={`${BTN} w-full border-border hover:bg-surface-hover sm:w-auto`}
            >
              {getAlertWebhookToggleAllLabel(false)}
            </button>
            <button
              type="button"
              onClick={() => props.toggleAllWebhooks(true)}
              disabled={props.saving || enabledCount() === props.webhooks.length}
              class={`${BTN_GREEN} w-full sm:w-auto`}
            >
              {getAlertWebhookToggleAllLabel(true)}
            </button>
          </div>
        </Show>
      </div>

      <Index each={props.webhooks}>
        {(webhook) => {
          const toggleLabel = () => getAlertWebhookToggleLabel(webhook().enabled);
          const deletePrompt = () => getAlertWebhookDeleteConfirmPrompt(webhook().name);
          const isTesting = () => props.testing === webhook().id;
          return (
            <div
              data-webhook-id={webhook().id}
              class="min-w-0 w-full scroll-mt-24 border border-border px-3 py-3 text-xs sm:text-sm"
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
                      {toggleLabel()}
                    </span>
                  }
                >
                  <button
                    type="button"
                    data-webhook-control="toggle"
                    aria-pressed={webhook().enabled}
                    aria-label={`${toggleLabel()}: ${webhook().name}`}
                    onClick={() => {
                      pendingToggleId = webhook().id || null;
                      props.onToggleWebhook(webhook());
                    }}
                    disabled={props.saving}
                    class={`${webhook().enabled ? BTN_GREEN : `${BTN} border-border text-muted hover:bg-surface-hover`} font-medium`}
                  >
                    {toggleLabel()}
                  </button>
                </Show>
              </div>
              <div class="mt-2 flex flex-wrap gap-2 text-[11px] text-muted sm:text-xs">
                <span class={META_PILL}>
                  {getAlertWebhookServiceLabelFromTemplates(
                    webhook().service || 'generic',
                    props.templates(),
                  )}
                </span>
                <span class={META_PILL}>{webhook().method}</span>
                <span class={META_PILL}>
                  {getAlertDestinationSeverityLabel(
                    toNotificationMinimumSeverity(webhook().minimumSeverity),
                  )}
                </span>
                <For each={webhook().tagFilter ?? []}>
                  {(tag) => (
                    <span class="max-w-full rounded-sm bg-sky-50 px-2 py-0.5 [overflow-wrap:anywhere] text-sky-700 dark:bg-sky-900/25 dark:text-sky-300">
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
                  <Show when={!webhook().enabled}>
                    <span class="w-full text-xs text-muted sm:mr-auto sm:w-auto">
                      {ALERT_WEBHOOK_TEST_DISABLED_HINT}
                    </span>
                  </Show>
                  <Show
                    when={Boolean(webhook().id) && confirmDeleteId() === webhook().id}
                    fallback={
                      <>
                        <button
                          type="button"
                          aria-label={`${getAlertWebhookTestLabel(isTesting())} ${webhook().name}`}
                          aria-busy={isTesting()}
                          onClick={() => props.onTestWebhook(webhook())}
                          disabled={props.saving || isTesting() || !webhook().enabled}
                          class={BTN_NEUTRAL}
                        >
                          {getAlertWebhookTestLabel(isTesting())}
                        </button>
                        <button
                          type="button"
                          aria-label={`${ALERT_WEBHOOK_EDIT_LABEL} ${webhook().name}`}
                          onClick={() => props.onEditWebhook(webhook())}
                          disabled={props.saving}
                          class={`${BTN} border-blue-300 text-blue-700 hover:bg-blue-50 dark:border-blue-500 dark:text-blue-300 dark:hover:bg-blue-900/25`}
                        >
                          {ALERT_WEBHOOK_EDIT_LABEL}
                        </button>
                        <button
                          type="button"
                          data-webhook-control="delete"
                          aria-label={`${ALERT_WEBHOOK_DELETE_LABEL} ${webhook().name}`}
                          onClick={() => {
                            if (!webhook().id) return;
                            setConfirmDeleteId(webhook().id);
                            focusControl(webhook().id, 'cancel');
                          }}
                          disabled={props.saving}
                          class={`${BTN} border-red-300 text-red-600 hover:bg-red-50 focus-visible:ring-red-500 dark:border-red-500 dark:text-red-300 dark:hover:bg-red-900/25`}
                        >
                          {ALERT_WEBHOOK_DELETE_LABEL}
                        </button>
                      </>
                    }
                  >
                    <div
                      role="group"
                      aria-label={deletePrompt()}
                      onKeyDown={(event) => {
                        if (event.key === 'Escape') {
                          event.preventDefault();
                          cancelDelete(webhook().id);
                        }
                      }}
                      class="flex min-w-0 max-w-full flex-wrap items-center gap-2 sm:ml-auto"
                    >
                      <span class="min-w-0 [overflow-wrap:anywhere] text-xs font-medium text-red-700 dark:text-red-300">
                        {deletePrompt()}
                      </span>
                      <button
                        type="button"
                        data-webhook-control="cancel"
                        aria-label={`Cancel delete ${webhook().name}`}
                        onClick={() => cancelDelete(webhook().id)}
                        disabled={props.saving}
                        class={BTN_NEUTRAL}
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
                        class={`${BTN} border-red-600 bg-red-600 font-medium text-white hover:bg-red-700 focus-visible:ring-red-500 dark:border-red-500 dark:bg-red-600 dark:hover:bg-red-500`}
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
      </Index>
    </div>
  );
}
