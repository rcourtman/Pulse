import { focusIfLost } from '@/utils/focusIfLost';
import { Show, createEffect, on } from 'solid-js';

import type { Webhook } from '@/api/notifications';
import type { AlertDestinationTestResult } from '@/utils/alertDestinationsPresentation';
import { ALERT_WEBHOOK_ADD_LABEL } from '@/utils/alertWebhookPresentation';

import { WebhookConfigForm } from './WebhookConfigForm';
import { WebhookConfigList } from './WebhookConfigList';
import { useWebhookConfigState } from './useWebhookConfigState';

export interface WebhookConfigProps {
  webhooks: Webhook[];
  onAdd: (webhook: Omit<Webhook, 'id'>) => boolean | Promise<boolean>;
  onUpdate: (webhook: Webhook) => boolean | Promise<boolean>;
  onDelete: (id: string) => boolean | Promise<boolean>;
  onTest: (id: string, webhookData?: Omit<Webhook, 'id'>) => void;
  testing?: string | null;
  testResults?: Record<string, AlertDestinationTestResult>;
  onDismissTestResult?: (webhookId: string) => void;
  onDraftEdited?: (webhookId: string) => void;
  canWrite?: boolean;
}

export function WebhookConfig(props: WebhookConfigProps) {
  const state = useWebhookConfigState(props);
  const canWrite = () => props.canWrite !== false;
  const activeFormTestKey = () => state.editingId() || 'temp-new-webhook';
  const activeFormTestResult = () => props.testResults?.[activeFormTestKey()] ?? null;

  let rootRef: HTMLDivElement | undefined;
  let addButtonRef: HTMLButtonElement | undefined;
  let openedId: string | null | undefined;

  const focusButton = (button: HTMLButtonElement | undefined) => {
    if (!button?.isConnected) return;
    button.focus({ preventScroll: true });
    button.scrollIntoView?.({ block: 'center' });
  };

  // Closing the form removes the focused control. Continue from the webhook that
  // was edited, or from the add button, once the list accepts input again.
  createEffect(
    on([state.adding, state.saving, state.editingId], ([adding, saving, editingId]) => {
      if (adding) {
        openedId = editingId;
        return;
      }
      if (saving || openedId === undefined) return;
      const id = openedId;
      openedId = undefined;
      if (document.activeElement && document.activeElement !== document.body) return;
      const editButton = id
        ? [...(rootRef?.querySelectorAll<HTMLButtonElement>('[data-webhook-edit]') ?? [])].find(
            (button) => button.dataset.webhookEdit === id,
          )
        : undefined;
      focusButton(editButton ?? addButtonRef);
    }),
  );

  const saveWebhook = async (submit: HTMLButtonElement) => {
    await state.saveWebhook();
    // A pending save can blur its button. A refusal leaves the form open.
    if (state.saveError() && document.activeElement === document.body) focusButton(submit);
  };

  const deleteWebhook = async (webhook: Webhook) => {
    const index = props.webhooks.findIndex((candidate) => candidate.id === webhook.id);
    await state.deleteWebhook(webhook);
    // The same place in the list is the webhook itself after a refusal, or the
    // next one after a removal.
    focusIfLost(() => {
      const editButtons = rootRef?.querySelectorAll<HTMLButtonElement>('[data-webhook-edit]');
      return editButtons?.[Math.min(index, editButtons.length - 1)] ?? addButtonRef;
    });
  };

  return (
    <div ref={rootRef} class="space-y-6 min-w-0 w-full">
      <Show when={props.webhooks.length > 0}>
        <WebhookConfigList
          webhooks={props.webhooks}
          templates={state.templates}
          testing={props.testing}
          testResults={props.testResults}
          editingId={state.adding() ? state.editingId() : null}
          onDismissTestResult={props.onDismissTestResult}
          saving={state.saving() || state.adding()}
          mutationError={state.mutationError()}
          canWrite={canWrite()}
          allEnabled={state.allEnabled}
          someEnabled={state.someEnabled}
          toggleAllWebhooks={state.toggleAllWebhooks}
          onToggleWebhook={state.toggleWebhook}
          onTestWebhook={(webhook) => webhook.id && props.onTest(webhook.id)}
          onEditWebhook={state.editWebhook}
          onDeleteWebhook={(webhook) => void deleteWebhook(webhook)}
        />
      </Show>

      <Show when={state.saving() && !state.adding()}>
        <p role="status" class="text-xs text-muted">
          Saving webhook changes…
        </p>
      </Show>

      <Show when={canWrite() && state.adding()}>
        <WebhookConfigForm
          editingId={state.editingId}
          formData={state.formData}
          formValidation={state.formValidation}
          setFormData={state.setFormData}
          templates={state.templates}
          currentTemplate={state.currentTemplate}
          showServiceDropdown={state.showServiceDropdown}
          setShowServiceDropdown={state.setShowServiceDropdown}
          headerInputs={state.headerInputs}
          customFieldInputs={state.customFieldInputs}
          selectService={state.selectService}
          updateHeaderInput={state.updateHeaderInput}
          removeHeaderInput={state.removeHeaderInput}
          addHeaderInput={state.addHeaderInput}
          updateCustomFieldInput={state.updateCustomFieldInput}
          removeCustomFieldInput={state.removeCustomFieldInput}
          addCustomFieldInput={state.addCustomFieldInput}
          clearMaskedSecrets={state.clearMaskedSecrets}
          cancelForm={state.cancelForm}
          testWebhookForm={state.testWebhookForm}
          saveWebhook={saveWebhook}
          testing={props.testing}
          testResult={activeFormTestResult}
          onDismissTestResult={
            props.onDismissTestResult
              ? () => props.onDismissTestResult?.(activeFormTestKey())
              : undefined
          }
          saving={state.saving}
          saveError={state.saveError}
          templateLoadError={state.templateLoadError}
          retryingTemplates={state.retryingTemplates}
          retryLoadTemplates={state.retryLoadTemplates}
        />
      </Show>

      <Show when={canWrite() && !state.adding()}>
        <button
          ref={addButtonRef}
          type="button"
          onClick={state.openAddForm}
          disabled={state.saving()}
          class="min-h-11 w-full border border-dashed border-border px-2 py-1 text-xs text-muted hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0"
        >
          + {ALERT_WEBHOOK_ADD_LABEL}
        </button>
      </Show>
    </div>
  );
}
