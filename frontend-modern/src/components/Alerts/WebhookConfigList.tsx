import { For, Show } from 'solid-js';
import type { Accessor } from 'solid-js';

import type { Webhook, WebhookTemplate } from '@/api/notifications';
import {
  ALERT_WEBHOOK_DELETE_LABEL,
  ALERT_WEBHOOK_EDIT_LABEL,
  getAlertWebhookServiceLabelFromTemplates,
  getAlertWebhookSummaryLabel,
  getAlertWebhookTestLabel,
  getAlertWebhookToggleAllLabel,
  getAlertWebhookToggleLabel,
} from '@/utils/alertWebhookPresentation';
import { getAlertDestinationSeverityLabel } from '@/utils/alertDestinationsPresentation';

interface WebhookConfigListProps {
  webhooks: Webhook[];
  templates: Accessor<WebhookTemplate[]>;
  testing?: string | null;
  saving: boolean;
  allEnabled: Accessor<boolean>;
  someEnabled: Accessor<boolean>;
  toggleAllWebhooks: (enabled: boolean) => void;
  onToggleWebhook: (webhook: Webhook) => void;
  onTestWebhook: (webhook: Webhook) => void;
  onEditWebhook: (webhook: Webhook) => void;
  onDeleteWebhook: (webhook: Webhook) => void;
}

const WEBHOOK_LIST_BTN_BASE =
  'min-h-11 rounded-sm border px-3 py-1 text-xs transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0';
const WEBHOOK_GREEN_TONE =
  'border-green-500 text-green-700 hover:bg-green-50 dark:border-green-600 dark:text-green-400 dark:hover:bg-green-900/25';

export function WebhookConfigList(props: WebhookConfigListProps) {
  return (
    <div class="space-y-3 w-full">
      <div class="flex flex-col gap-2 rounded-sm border border-border px-3 py-3 text-xs sm:flex-row sm:items-center sm:justify-between">
        <div class="text-muted sm:text-sm">
          {getAlertWebhookSummaryLabel(
            props.webhooks.filter((webhook) => webhook.enabled).length,
            props.webhooks.length,
          )}
        </div>
        <div class="flex flex-wrap gap-2 sm:flex-nowrap">
          <button
            type="button"
            onClick={() => props.toggleAllWebhooks(false)}
            disabled={props.saving || !props.someEnabled()}
            class={`${WEBHOOK_LIST_BTN_BASE} w-full border-border hover:bg-surface-hover sm:w-auto`}
          >
            {getAlertWebhookToggleAllLabel(false)}
          </button>
          <button
            type="button"
            onClick={() => props.toggleAllWebhooks(true)}
            disabled={props.saving || props.allEnabled()}
            class={`${WEBHOOK_LIST_BTN_BASE} w-full sm:w-auto ${WEBHOOK_GREEN_TONE}`}
          >
            {getAlertWebhookToggleAllLabel(true)}
          </button>
        </div>
      </div>

      <For each={props.webhooks}>
        {(webhook) => (
          <div class="w-full px-3 py-3 border border-border text-xs sm:text-sm">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="font-medium text-base-content">{webhook.name}</span>
              <button
                type="button"
                aria-pressed={webhook.enabled}
                onClick={() => props.onToggleWebhook(webhook)}
                disabled={props.saving}
                class={`${WEBHOOK_LIST_BTN_BASE} font-medium ${webhook.enabled ? WEBHOOK_GREEN_TONE : 'border-border text-muted hover:bg-surface-hover'}`}
              >
                {getAlertWebhookToggleLabel(webhook.enabled)}
              </button>
            </div>
            <div class="mt-2 flex flex-wrap gap-2 text-[11px] text-muted sm:text-xs">
              <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                {getAlertWebhookServiceLabelFromTemplates(
                  webhook.service || 'generic',
                  props.templates(),
                )}
              </span>
              <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                {webhook.method}
              </span>
              <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-base-content">
                {getAlertDestinationSeverityLabel(
                  webhook.minimumSeverity === 'critical' || webhook.minimumSeverity === 'warning'
                    ? webhook.minimumSeverity
                    : 'all',
                )}
              </span>
              <For each={webhook.tagFilter ?? []}>
                {(tag) => (
                  <span class="rounded-sm bg-sky-50 px-2 py-0.5 text-sky-700 dark:bg-sky-900/25 dark:text-sky-300">
                    {tag}
                  </span>
                )}
              </For>
              <Show when={(webhook.tagFilter?.length ?? 0) > 1}>
                <span class="rounded-sm bg-surface-alt px-2 py-0.5 text-muted">
                  Match {webhook.tagFilterMode === 'any' ? 'any' : 'all'}
                </span>
              </Show>
            </div>
            <p class="mt-2 break-all text-[11px] font-mono text-muted sm:text-xs">{webhook.url}</p>
            <div class="mt-3 flex flex-wrap gap-2 border-t border-border-subtle pt-2 sm:justify-end w-full">
              <button
                type="button"
                onClick={() => props.onTestWebhook(webhook)}
                disabled={props.saving || props.testing === webhook.id || !webhook.enabled}
                class={`${WEBHOOK_LIST_BTN_BASE} border-border text-base-content hover:bg-surface-hover disabled:opacity-50`}
              >
                {getAlertWebhookTestLabel(props.testing === webhook.id)}
              </button>
              <button
                type="button"
                onClick={() => props.onEditWebhook(webhook)}
                disabled={props.saving}
                class={`${WEBHOOK_LIST_BTN_BASE} border-blue-300 text-blue-600 hover:bg-blue-50 dark:border-blue-500 dark:text-blue-300 dark:hover:bg-blue-900/25`}
              >
                {ALERT_WEBHOOK_EDIT_LABEL}
              </button>
              <button
                type="button"
                onClick={() => props.onDeleteWebhook(webhook)}
                disabled={props.saving}
                class={`${WEBHOOK_LIST_BTN_BASE} border-red-300 text-red-600 hover:bg-red-50 focus-visible:ring-red-500 dark:border-red-500 dark:text-red-300 dark:hover:bg-red-900/25`}
              >
                {ALERT_WEBHOOK_DELETE_LABEL}
              </button>
            </div>
          </div>
        )}
      </For>
    </div>
  );
}
