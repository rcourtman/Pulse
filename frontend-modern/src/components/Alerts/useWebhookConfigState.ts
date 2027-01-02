import { createEffect, createSignal, onCleanup } from 'solid-js';
import type { Accessor } from 'solid-js';

import { NotificationsAPI, type Webhook, type WebhookTemplate } from '@/api/notifications';
import { notificationStore } from '@/stores/notifications';
import { toNotificationMinimumSeverity } from '@/utils/notificationMinimumSeverity';
import { getAPIWriteRefusalReason } from '@/utils/apiAccessError';
import { getWebhookSaveRefusal } from '@/utils/alertDestinationsPresentation';
import { sessionCanReadSystemSettings } from '@/stores/sessionSettingsCapabilities';
import { logger } from '@/utils/logger';
import {
  ALERT_WEBHOOK_REDACTED_VALUE,
  getAlertWebhookCustomFieldInputs,
  getAlertWebhookCustomFieldsIssue,
  getAlertWebhookHeadersIssue,
  getAlertWebhookMaskedSecretOriginIssue,
  getAlertWebhookMutationSuccess,
  getAlertWebhookPayloadTemplateIssue,
  getAlertWebhookUrlIssue,
  isAlertWebhookCustomFieldSatisfiedByHeaders,
  normalizeAlertWebhookCustomFields,
} from '@/utils/alertWebhookPresentation';

import type { WebhookConfigProps } from './WebhookConfig';
import { setHasUnsavedWebhookDraft } from './webhookDraft';

export type HeaderInput = {
  id: string;
  key: string;
  value: string;
};

export type CustomFieldInput = HeaderInput & {
  label?: string;
  placeholder?: string;
  required?: boolean;
};

export type WebhookConfigFormData = Omit<Webhook, 'id'> & {
  service: string;
  payloadTemplate?: string;
};

type SetterLike<T> = (value: T | ((prev: T) => T)) => T;

const createDefaultFormData = (): WebhookConfigFormData => ({
  name: '',
  url: '',
  method: 'POST',
  service: 'generic',
  headers: { 'Content-Type': 'application/json' },
  enabled: true,
  payloadTemplate: '',
  customFields: {},
  mention: '',
  tagFilter: [],
  tagFilterMode: 'all',
  minimumSeverity: 'all',
});

const buildMapFromInputs = (
  inputs: Array<{ key: string; value: string }>,
): Record<string, string> => {
  const map: Record<string, string> = {};
  for (const { key, value } of inputs) {
    const trimmedKey = key.trim();
    if (trimmedKey) map[trimmedKey] = value;
  }
  return map;
};

const createHeaderInput = (index: number, key = '', value = ''): HeaderInput => ({
  id: `header-${Date.now()}-${index}`,
  key,
  value,
});

const createCustomFieldInput = (
  field: Omit<CustomFieldInput, 'id'>,
  index: number,
): CustomFieldInput => ({
  id: `custom-${field.key || 'field'}-${Date.now()}-${index}`,
  ...field,
});

export interface WebhookListError {
  webhookId?: string;
  message: string;
}

export interface WebhookFormValidation {
  urlIssue: ReturnType<typeof getAlertWebhookUrlIssue>;
  maskedSecretOriginIssue: ReturnType<typeof getAlertWebhookMaskedSecretOriginIssue>;
  payloadTemplateIssue: ReturnType<typeof getAlertWebhookPayloadTemplateIssue>;
  customFieldsIssue: ReturnType<typeof getAlertWebhookCustomFieldsIssue>;
  headersIssue: ReturnType<typeof getAlertWebhookHeadersIssue>;
  missingRequiredLabels: string[];
  hasValidationIssues: boolean;
  canSubmitOrTest: boolean;
}

interface WebhookConfigState {
  adding: Accessor<boolean>;
  saving: Accessor<boolean>;
  saveError: Accessor<string | null>;
  mutationError: Accessor<WebhookListError | null>;
  templateLoadError: Accessor<boolean>;
  retryingTemplates: Accessor<boolean>;
  editingId: Accessor<string | null>;
  formData: Accessor<WebhookConfigFormData>;
  formValidation: Accessor<WebhookFormValidation>;
  templates: Accessor<WebhookTemplate[]>;
  currentTemplate: Accessor<WebhookTemplate | undefined>;
  showServiceDropdown: Accessor<boolean>;
  headerInputs: Accessor<HeaderInput[]>;
  customFieldInputs: Accessor<CustomFieldInput[]>;
  allEnabled: Accessor<boolean>;
  someEnabled: Accessor<boolean>;
  setFormData: SetterLike<WebhookConfigFormData>;
  setShowServiceDropdown: SetterLike<boolean>;
  retryLoadTemplates: () => Promise<void>;
  openAddForm: () => void;
  cancelForm: () => void;
  editWebhook: (webhook: Webhook) => void;
  selectService: (service: string) => void;
  saveWebhook: () => Promise<void>;
  testWebhookForm: () => void;
  toggleAllWebhooks: (enabled: boolean) => Promise<void>;
  toggleWebhook: (webhook: Webhook) => Promise<void>;
  deleteWebhook: (webhook: Webhook) => Promise<void>;
  updateHeaderInput: (index: number, patch: Partial<HeaderInput>) => void;
  removeHeaderInput: (index: number) => void;
  addHeaderInput: () => void;
  updateCustomFieldInput: (index: number, patch: Partial<CustomFieldInput>) => void;
  removeCustomFieldInput: (index: number) => void;
  addCustomFieldInput: () => void;
  clearMaskedSecrets: () => void;
}

export function useWebhookConfigState(props: WebhookConfigProps): WebhookConfigState {
  const [adding, setAdding] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [saveError, setSaveError] = createSignal<string | null>(null);
  const [mutationError, setMutationError] = createSignal<WebhookListError | null>(null);
  const [templateLoadError, setTemplateLoadError] = createSignal(false);
  const [retryingTemplates, setRetryingTemplates] = createSignal(false);
  const [editingId, setEditingId] = createSignal<string | null>(null);
  const [originalUrl, setOriginalUrl] = createSignal('');
  const [formData, _setFormData] = createSignal<WebhookConfigFormData>(createDefaultFormData());
  const [templates, setTemplates] = createSignal<WebhookTemplate[]>([]);
  const [showServiceDropdown, setShowServiceDropdown] = createSignal(false);
  const [headerInputs, setHeaderInputs] = createSignal<HeaderInput[]>([]);
  const [customFieldInputs, _setCustomFieldInputs] = createSignal<CustomFieldInput[]>([]);
  let disposed = false;
  let draftEditedSinceOpen = false;
  onCleanup(() => {
    disposed = true;
    setHasUnsavedWebhookDraft(false);
  });

  const notifyDraftEdited = () => {
    if (!adding()) return;
    draftEditedSinceOpen = true;
    setHasUnsavedWebhookDraft(true);
    props.onDraftEdited?.(editingId() || 'temp-new-webhook');
  };

  const setFormData: SetterLike<WebhookConfigFormData> = (value) => {
    notifyDraftEdited();
    return _setFormData(value as Parameters<typeof _setFormData>[0]);
  };

  const setCustomFieldInputs = (inputs: CustomFieldInput[]) => {
    _setCustomFieldInputs(inputs);
    _setFormData((prev) => ({
      ...prev,
      customFields: buildMapFromInputs(inputs),
    }));
  };

  const updateCustomFieldInputs = (updater: (inputs: CustomFieldInput[]) => CustomFieldInput[]) => {
    notifyDraftEdited();
    _setCustomFieldInputs((prev) => {
      const next = updater(prev);
      _setFormData((prevForm) => ({
        ...prevForm,
        customFields: buildMapFromInputs(next),
      }));
      return next;
    });
  };

  const resetForm = () => {
    const activeEditingId = editingId();
    props.onDismissTestResult?.('temp-new-webhook');
    if (activeEditingId && draftEditedSinceOpen) {
      props.onDismissTestResult?.(activeEditingId);
    }
    draftEditedSinceOpen = false;
    setHasUnsavedWebhookDraft(false);
    setSaveError(null);
    setAdding(false);
    setEditingId(null);
    setOriginalUrl('');
    _setFormData(createDefaultFormData());
    setHeaderInputs([]);
    setCustomFieldInputs([]);
    setShowServiceDropdown(false);
  };

  const loadTemplates = async (isRetry = false) => {
    if (disposed || (isRetry && retryingTemplates())) return;
    if (isRetry) {
      setRetryingTemplates(true);
    }
    try {
      const data = await NotificationsAPI.getWebhookTemplates();
      if (disposed) return;
      setTemplates(data);
      setTemplateLoadError(false);
    } catch (err) {
      if (disposed) return;
      logger.error('Failed to load webhook templates:', err);
      setTemplateLoadError(true);
    } finally {
      if (!disposed && isRetry) {
        setRetryingTemplates(false);
      }
    }
  };

  const retryLoadTemplates = () => loadTemplates(true);

  createEffect(() => {
    void loadTemplates(false);
  });

  const currentTemplate = () =>
    templates().find((template) => template.service === formData().service);

  // The form and list share one writer. Do not let a late toggle acknowledgement
  // replace a later operator choice, or let list changes invalidate an open draft.
  const mutateList = async (action: 'update' | 'delete' | 'bulk', submitted: Webhook[]) => {
    if (disposed || saving() || adding() || !submitted.length) return;
    setSaving(true);
    setMutationError(null);
    try {
      for (const [index, webhook] of submitted.entries()) {
        if (disposed) return;
        let reason: string | null = null;
        try {
          const accepted =
            action === 'delete' ? await props.onDelete(webhook.id) : await props.onUpdate(webhook);
          if (accepted === true) continue;
        } catch (error) {
          // Only the server's refusal is safe to display. Other callback text
          // may contain private destination details.
          reason = getAPIWriteRefusalReason(error);
        }
        if (disposed) return;
        if (action === 'bulk') {
          const earlier = index ? ' Earlier changes still apply.' : '';
          const detail = reason
            ? earlier + ' ' + reason
            : ' Some destinations may already have changed. Check the list before trying again.';
          setMutationError({ message: `Stopped at ${webhook.name}.${detail}` });
        } else {
          setMutationError({
            webhookId: webhook.id,
            message: reason
              ? `The server refused the change. ${reason}`
              : 'Could not confirm the change. Check the configured destinations before trying again.',
          });
        }
        return;
      }
    } finally {
      if (!disposed) setSaving(false);
    }
    // For a batch the live enabled count gives one result for the whole action.
    if (!disposed && action !== 'bulk')
      notificationStore.success(getAlertWebhookMutationSuccess(action));
  };

  const toggleAllWebhooks = (enabled: boolean) => {
    // Each acknowledgment updates inventory. Snapshot only rows that need changing.
    const submitted = props.webhooks
      .filter((webhook) => webhook.enabled !== enabled)
      .map((webhook) => structuredClone({ ...webhook, enabled }));
    return mutateList('bulk', submitted);
  };

  const toggleWebhook = (webhook: Webhook) =>
    mutateList('update', [structuredClone({ ...webhook, enabled: !webhook.enabled })]);

  const deleteWebhook = async (webhook: Webhook) => {
    if (webhook.id) await mutateList('delete', [webhook]);
  };

  const allEnabled = () => props.webhooks.every((webhook) => webhook.enabled);
  const someEnabled = () => props.webhooks.some((webhook) => webhook.enabled);

  const openAddForm = () => {
    if (disposed || saving()) return;
    draftEditedSinceOpen = false;
    props.onDismissTestResult?.('temp-new-webhook');
    setSaveError(null);
    setMutationError(null);
    setAdding(true);
    setEditingId(null);
    setOriginalUrl('');
    _setFormData(createDefaultFormData());
    // A new webhook starts by choosing the service: most installs want
    // Discord, Telegram, ntfy and the like, not the generic JSON form.
    setShowServiceDropdown(true);
    setHeaderInputs([createHeaderInput(0, 'Content-Type', 'application/json')]);
    setCustomFieldInputs([]);
  };

  const cancelForm = () => {
    if (disposed || saving()) return;
    resetForm();
  };

  const editWebhook = (webhook: Webhook) => {
    if (disposed || saving()) return;
    draftEditedSinceOpen = false;
    props.onDismissTestResult?.('temp-new-webhook');
    setSaveError(null);
    setMutationError(null);
    if (webhook.id) {
      setEditingId(webhook.id);
    }
    setOriginalUrl(webhook.url || '');

    _setFormData({
      ...webhook,
      service: webhook.service || 'generic',
      payloadTemplate: webhook.template || '',
      customFields: normalizeAlertWebhookCustomFields(
        webhook.service || 'generic',
        webhook.customFields || {},
      ),
      mention: webhook.mention || '',
      tagFilter: webhook.tagFilter ?? [],
      tagFilterMode: webhook.tagFilterMode === 'any' ? 'any' : 'all',
      minimumSeverity: toNotificationMinimumSeverity(webhook.minimumSeverity),
    });

    const headers = webhook.headers || {};
    setHeaderInputs(
      Object.entries(headers).map(([key, value], index) => createHeaderInput(index, key, value)),
    );

    const service = webhook.service || 'generic';
    const existingCustomFields = webhook.customFields || {};
    setCustomFieldInputs(
      getAlertWebhookCustomFieldInputs(service, existingCustomFields).map((field, index) =>
        createCustomFieldInput(field, index),
      ),
    );

    setShowServiceDropdown(false);
    setAdding(true);
  };

  const selectService = (service: string) => {
    const previousTemplate = currentTemplate();
    const template = templates().find((candidate) => candidate.service === service);

    if (template) {
      const previousTemplateDefaults = new Map<string, string>(
        Object.entries(previousTemplate?.headers || { 'Content-Type': 'application/json' }).map(
          ([key, value]) => [key.trim().toLowerCase(), value.trim()],
        ),
      );
      const nextHeaders: Record<string, string> = { ...(template.headers || {}) };
      const nextHeaderKeysLower = new Set(
        Object.keys(nextHeaders).map((key) => key.trim().toLowerCase()),
      );

      for (const existing of headerInputs()) {
        const key = existing.key.trim();
        const lower = key.toLowerCase();
        if (!key || lower === 'content-type' || nextHeaderKeysLower.has(lower)) {
          continue;
        }
        const prevDefault = previousTemplateDefaults.get(lower);
        if (prevDefault !== undefined && prevDefault === existing.value.trim()) {
          continue;
        }
        nextHeaders[key] = existing.value;
        nextHeaderKeysLower.add(lower);
      }

      setFormData((prev) => ({
        ...prev,
        service: template.service,
        method: template.method,
        headers: nextHeaders,
        // A name Pulse filled in follows the service; a typed name stays.
        name:
          !prev.name || (!editingId() && prev.name === previousTemplate?.name)
            ? template.name
            : prev.name,
        payloadTemplate: service === 'generic' ? prev.payloadTemplate : '',
      }));

      setHeaderInputs(
        Object.entries(nextHeaders).map(([key, value], index) =>
          createHeaderInput(index, key, value),
        ),
      );
    } else {
      setFormData((prev) => ({
        ...prev,
        service,
      }));
    }

    const preservedCustomFields = buildMapFromInputs(
      customFieldInputs().filter((field) => field.value.trim() !== ''),
    );
    setCustomFieldInputs(
      getAlertWebhookCustomFieldInputs(service, preservedCustomFields).map((field, index) =>
        createCustomFieldInput(field, index),
      ),
    );
    setShowServiceDropdown(false);
  };

  const formValidation = (): WebhookFormValidation => {
    const data = formData();
    const headers = headerInputs();
    const customFields = customFieldInputs();
    const urlIssue = getAlertWebhookUrlIssue(data.url, data.service);
    const maskedSecretOriginIssue = getAlertWebhookMaskedSecretOriginIssue(
      Boolean(editingId()),
      originalUrl(),
      data.url,
      headers,
      customFields,
    );
    const payloadTemplateIssue = getAlertWebhookPayloadTemplateIssue(
      data.service,
      data.payloadTemplate || '',
    );
    const customFieldsIssue = getAlertWebhookCustomFieldsIssue(data.service, customFields);
    const headersIssue = getAlertWebhookHeadersIssue(headers);
    const missingRequiredLabels: string[] = [];
    if (!data.name.trim()) missingRequiredLabels.push('a name');
    if (!data.url.trim()) missingRequiredLabels.push('a webhook URL');
    for (const field of customFields) {
      if (
        field.required &&
        !field.value.trim() &&
        !isAlertWebhookCustomFieldSatisfiedByHeaders(data.service, field.key, headers)
      ) {
        missingRequiredLabels.push(field.label || field.key || 'required field');
      }
    }
    const hasValidationIssues = Boolean(
      urlIssue ||
      maskedSecretOriginIssue ||
      payloadTemplateIssue ||
      customFieldsIssue ||
      headersIssue,
    );
    return {
      urlIssue,
      maskedSecretOriginIssue,
      payloadTemplateIssue,
      customFieldsIssue,
      headersIssue,
      missingRequiredLabels,
      hasValidationIssues,
      canSubmitOrTest: missingRequiredLabels.length === 0 && !hasValidationIssues,
    };
  };

  const buildWebhookPayload = () => {
    const { payloadTemplate, ...rest } = formData();
    return {
      ...rest,
      name: rest.name.trim(),
      url: rest.url.trim(),
      headers: buildMapFromInputs(headerInputs()),
      customFields: normalizeAlertWebhookCustomFields(
        rest.service,
        buildMapFromInputs(customFieldInputs()),
      ),
      template: payloadTemplate ?? rest.template ?? '',
      tagFilter: rest.tagFilter ?? [],
      tagFilterMode: rest.tagFilterMode === 'any' ? ('any' as const) : ('all' as const),
      minimumSeverity: toNotificationMinimumSeverity(rest.minimumSeverity),
    };
  };

  const saveWebhook = async () => {
    if (disposed || saving() || !formValidation().canSubmitOrTest) return;
    const payload = buildWebhookPayload();

    setSaving(true);
    setSaveError(null);
    // The owner updates inventory only after an acknowledged API write. Do
    // not discard this draft (including masked saved fields) on an unconfirmed
    // result, and never retry a potentially accepted create automatically.
    const failureMessage =
      'Could not confirm the save. Your changes are still here. Check the configured destinations in another tab before trying again.';
    const id = editingId();
    try {
      const accepted = id ? await props.onUpdate({ ...payload, id }) : await props.onAdd(payload);
      if (disposed) return;
      if (accepted !== true) {
        setSaveError(failureMessage);
        return;
      }
    } catch (error) {
      // Only the server's own refusal is shown. Other callback/provider text
      // can contain submitted destination details.
      const reason = getAPIWriteRefusalReason(error);
      if (!disposed) {
        setSaveError(
          reason
            ? `Not saved. Your changes are still here. ${getWebhookSaveRefusal(reason, sessionCanReadSystemSettings())}`
            : failureMessage,
        );
      }
      return;
    } finally {
      if (!disposed) setSaving(false);
    }
    if (id && mutationError()?.webhookId === id) setMutationError(null);
    resetForm();
    notificationStore.success(getAlertWebhookMutationSuccess(id ? 'update' : 'add'));
  };

  const testWebhookForm = () => {
    if (!formValidation().canSubmitOrTest) return;
    props.onTest(editingId() || 'temp-new-webhook', buildWebhookPayload());
  };

  const updateHeaderInput = (index: number, patch: Partial<HeaderInput>) => {
    notifyDraftEdited();
    setHeaderInputs((inputs) => {
      const next = [...inputs];
      next[index] = { ...next[index], ...patch };
      return next;
    });
  };

  const removeHeaderInput = (index: number) => {
    notifyDraftEdited();
    setHeaderInputs((inputs) => inputs.filter((_, currentIndex) => currentIndex !== index));
  };

  const addHeaderInput = () => {
    notifyDraftEdited();
    setHeaderInputs((inputs) => [...inputs, createHeaderInput(inputs.length)]);
  };

  const updateCustomFieldInput = (index: number, patch: Partial<CustomFieldInput>) => {
    updateCustomFieldInputs((inputs) => {
      const next = [...inputs];
      next[index] = { ...next[index], ...patch };
      return next;
    });
  };

  const removeCustomFieldInput = (index: number) => {
    updateCustomFieldInputs((inputs) => inputs.filter((_, currentIndex) => currentIndex !== index));
  };

  const addCustomFieldInput = () => {
    updateCustomFieldInputs((inputs) => [
      ...inputs,
      createCustomFieldInput({ key: '', value: '' }, inputs.length),
    ]);
  };

  const isContentType = (key: string) => key.trim().toLowerCase() === 'content-type';
  // The server masks every saved header. Content-Type is not a secret, so put
  // back the service's own value instead of asking for it.
  const defaultContentType = () =>
    Object.entries(currentTemplate()?.headers ?? {}).find(([key]) => isContentType(key))?.[1] ??
    'application/json';

  const clearMaskedSecrets = () => {
    setHeaderInputs((inputs) =>
      inputs.map((header) =>
        header.value === ALERT_WEBHOOK_REDACTED_VALUE
          ? { ...header, value: isContentType(header.key) ? defaultContentType() : '' }
          : header,
      ),
    );
    updateCustomFieldInputs((inputs) =>
      inputs.map((field) =>
        field.value === ALERT_WEBHOOK_REDACTED_VALUE ? { ...field, value: '' } : field,
      ),
    );
  };

  return {
    adding,
    saving,
    saveError,
    mutationError,
    templateLoadError,
    retryingTemplates,
    editingId,
    formData,
    formValidation,
    templates,
    currentTemplate,
    showServiceDropdown,
    headerInputs,
    customFieldInputs,
    allEnabled,
    someEnabled,
    setFormData,
    setShowServiceDropdown,
    retryLoadTemplates,
    openAddForm,
    cancelForm,
    editWebhook,
    selectService,
    saveWebhook,
    testWebhookForm,
    toggleAllWebhooks,
    toggleWebhook,
    deleteWebhook,
    updateHeaderInput,
    removeHeaderInput,
    addHeaderInput,
    updateCustomFieldInput,
    removeCustomFieldInput,
    addCustomFieldInput,
    clearMaskedSecrets,
  };
}
