import { Show } from 'solid-js';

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

  let region!: HTMLDivElement;
  let addButton: HTMLButtonElement | undefined;

  const focusButton = (button: HTMLButtonElement | undefined) => {
    if (!button?.isConnected) return;
    button.focus({ preventScroll: true });
    button.scrollIntoView?.({ block: 'center' });
  };

  // Saving can replace the entire list. Restore by ID even if the original
  // button unmounted, and only after an acknowledged write closed the form.
  const returnToList = (id: string | null) => {
    if (state.adding() || !canWrite() || !region.isConnected) return;
    const edit = id
      ? Array.from(region.querySelectorAll<HTMLButtonElement>('button[data-webhook-edit]')).find(
          (button) => button.dataset.webhookEdit === id,
        )
      : undefined;
    focusButton(edit ?? addButton);
  };
  const cancelForm = () => {
    const id = state.editingId();
    state.cancelForm();
    returnToList(id);
  };
  const saveWebhook = async (submit: HTMLButtonElement) => {
    const id = state.editingId();
    await state.saveWebhook();
    // Disabling the fieldset during a save can blur the submit button.
    // Only restore focus if the user has not moved to another control.
    if (document.activeElement !== document.body) return;
    if (state.saveError()) focusButton(submit);
    else returnToList(id);
  };

  return (
    <div ref={region} class="space-y-6 min-w-0 w-full">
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
          onDeleteWebhook={state.deleteWebhook}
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
          originalUrl={state.originalUrl}
          formData={state.formData}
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
          cancelForm={cancelForm}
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
          type="button"
          ref={addButton}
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
