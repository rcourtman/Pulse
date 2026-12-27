import { createEffect, createSignal, onCleanup } from 'solid-js';
import type { Accessor } from 'solid-js';

import { NotificationsAPI, type Webhook, type WebhookTemplate } from '@/api/notifications';
import { toNotificationMinimumSeverity } from '@/utils/notificationMinimumSeverity';
import { getAPIWriteRefusalReason } from '@/utils/apiAccessError';
import { logger } from '@/utils/logger';
import {
  ALERT_WEBHOOK_REDACTED_VALUE,
  getAlertWebhookCustomFieldInputs,
  getAlertWebhookCustomFieldsIssue,
  getAlertWebhookHeadersIssue,
  getAlertWebhookMaskedSecretOriginIssue,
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
  inputs.forEach(({ key, value }) => {
    if (key) {
      map[key] = value;
    }
  });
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

interface WebhookConfigState {
  adding: Accessor<boolean>;
  saving: Accessor<boolean>;
  saveError: Accessor<string | null>;
  mutationError: Accessor<string | null>;
  templateLoadError: Accessor<boolean>;
  retryingTemplates: Accessor<boolean>;
  editingId: Accessor<string | null>;
  originalUrl: Accessor<string>;
  formData: Accessor<WebhookConfigFormData>;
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
  const [mutationError, setMutationError] = createSignal<string | null>(null);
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
  const mutateList = async (
    mutate: () => boolean | Promise<boolean>,
    describeRefusal = (reason: string) => `The server refused the change. ${reason}`,
  ) => {
    if (disposed || saving() || adding()) return;
    setSaving(true);
    setMutationError(null);
    const failureMessage =
      'Could not confirm all webhook changes. Some destinations may already have changed. Check the configured destinations before trying again.';
    try {
      if ((await mutate()) !== true && !disposed) setMutationError(failureMessage);
    } catch (error) {
      // Only the server's own refusal is shown. Other callback/provider text
      // may contain private destination details.
      const reason = getAPIWriteRefusalReason(error);
      if (!disposed) setMutationError(reason ? describeRefusal(reason) : failureMessage);
    } finally {
      if (!disposed) setSaving(false);
    }
  };

  const describeBulkRefusal = (reason: string) =>
    `The server refused one of the changes, so the rest were not sent. Some destinations may already have changed. ${reason}`;

  const toggleAllWebhooks = (enabled: boolean) =>
    mutateList(async () => {
      // Capture only changed rows before yielding. Each acknowledgement updates
      // inventory; a failure leaves earlier accepted changes intact, not rolled back.
      const submitted = props.webhooks
        .filter((webhook) => webhook.enabled !== enabled)
        .map((webhook) => structuredClone({ ...webhook, enabled }));
      for (const webhook of submitted) {
        if (disposed) return false;
        if ((await props.onUpdate(webhook)) !== true) return false;
      }
      return true;
    }, describeBulkRefusal);

  const toggleWebhook = (webhook: Webhook) =>
    mutateList(() => props.onUpdate(structuredClone({ ...webhook, enabled: !webhook.enabled })));

  const deleteWebhook = async (webhook: Webhook) => {
    if (!webhook.id) return;
    await mutateList(() => props.onDelete(webhook.id));
  };

  const allEnabled = () => props.webhooks.every((webhook) => webhook.enabled);
  const someEnabled = () => props.webhooks.some((webhook) => webhook.enabled);

  const openAddForm = () => {
    if (disposed || saving()) return;
    draftEditedSinceOpen = false;
    props.onDismissTestResult?.('temp-new-webhook');
    setSaveError(null);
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

  const hasMissingRequiredCustomFields = () => {
    const service = formData().service;
    const headers = headerInputs();
    return customFieldInputs().some(
      (field) =>
        field.required &&
        !field.value.trim() &&
        !isAlertWebhookCustomFieldSatisfiedByHeaders(service, field.key, headers),
    );
  };

  const hasValidationIssues = () => {
    const data = formData();
    const headers = headerInputs();
    const customFields = customFieldInputs();
    return Boolean(
      getAlertWebhookUrlIssue(data.url, data.service) ||
      getAlertWebhookMaskedSecretOriginIssue(
        Boolean(editingId()),
        originalUrl(),
        data.url,
        headers,
        customFields,
      ) ||
      getAlertWebhookPayloadTemplateIssue(data.service, data.payloadTemplate || '') ||
      getAlertWebhookCustomFieldsIssue(data.service, customFields) ||
      getAlertWebhookHeadersIssue(headers),
    );
  };

  const saveWebhook = async () => {
    if (disposed || saving()) return;
    const data = formData();
    const trimmedName = data.name.trim();
    const trimmedUrl = data.url.trim();
    if (!trimmedName || !trimmedUrl || hasMissingRequiredCustomFields() || hasValidationIssues()) {
      return;
    }

    const headers = buildMapFromInputs(headerInputs());
    const customFields = buildMapFromInputs(customFieldInputs());
    const normalizedCustomFields = normalizeAlertWebhookCustomFields(data.service, customFields);

    setSaving(true);
    setSaveError(null);
    // The owner updates inventory only after an acknowledged API write. Do
    // not discard this draft (including masked saved fields) on an unconfirmed
    // result, and never retry a potentially accepted create automatically.
    const failureMessage =
      'Could not confirm the save. Your changes are still here. Check the configured destinations in another tab before trying again.';
    try {
      const accepted = editingId()
        ? await props.onUpdate({
            ...data,
            url: trimmedUrl,
            id: editingId()!,
            headers,
            service: data.service,
            template: data.payloadTemplate,
            customFields: normalizedCustomFields,
            mention: data.mention,
          })
        : await props.onAdd({
            name: data.name,
            url: trimmedUrl,
            method: data.method,
            headers,
            enabled: data.enabled,
            service: data.service,
            template: data.payloadTemplate,
            customFields: normalizedCustomFields,
            mention: data.mention,
            tagFilter: data.tagFilter ?? [],
            tagFilterMode: data.tagFilterMode === 'any' ? 'any' : 'all',
            minimumSeverity: toNotificationMinimumSeverity(data.minimumSeverity),
          });
      if (!disposed) {
        if (accepted === true) resetForm();
        else setSaveError(failureMessage);
      }
    } catch (error) {
      // Only the server's own refusal is shown. Other callback/provider text
      // can contain submitted destination details.
      const reason = getAPIWriteRefusalReason(error);
      if (!disposed) {
        setSaveError(reason ? `Not saved. Your changes are still here. ${reason}` : failureMessage);
      }
    } finally {
      if (!disposed) setSaving(false);
    }
  };

  const testWebhookForm = () => {
    const data = formData();
    const trimmedUrl = data.url.trim();
    if (
      !data.name.trim() ||
      !trimmedUrl ||
      hasMissingRequiredCustomFields() ||
      hasValidationIssues()
    ) {
      return;
    }
    const headers = buildMapFromInputs(headerInputs());
    const customFields = buildMapFromInputs(customFieldInputs());
    const { payloadTemplate, ...restFormData } = data;
    const testPayload = {
      ...restFormData,
      url: trimmedUrl,
      headers,
      customFields: normalizeAlertWebhookCustomFields(data.service, customFields),
      template: payloadTemplate ?? restFormData.template ?? '',
    };
    const tempId = editingId() || 'temp-new-webhook';
    props.onTest(tempId, testPayload);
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
    originalUrl,
    formData,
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
