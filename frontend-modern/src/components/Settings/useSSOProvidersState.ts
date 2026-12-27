import { batch, createEffect, createMemo, createSignal, on, onCleanup, onMount } from 'solid-js';
import { apiFetch, apiErrorFromResponse, getOrgID } from '@/utils/apiClient';
import { copyToClipboardFallback } from '@/utils/clipboard';
import { eventBus } from '@/stores/events';
import { createStore } from 'solid-js/store';
import { notificationStore } from '@/stores/notifications';
import { logger } from '@/utils/logger';
import {
  getSSOCopySuccessMessage,
  getSSOCopyErrorMessage,
  getSSOConnectionTestErrorMessage,
  getSSOConnectionTestLimitedMessage,
  getSSODraftTestFinding,
  getSSOMetadataFetchErrorMessage,
  getSSOMetadataUrlRequiredMessage,
  getSSOProviderDeleteErrorMessage,
  getSSOProviderDeleteSuccessMessage,
  getSSOProviderSaveErrorMessage,
  getSSOProviderSaveSuccessMessage,
  getSSOProviderToggleErrorMessage,
  getSSOProviderToggleSuccessMessage,
  getSSOTestResultPresentation,
} from '@/utils/ssoProviderPresentation';
import type {
  MetadataPreview,
  ProviderForm,
  SSOProvider,
  SSOProvidersResponse,
  SSOProviderTestResult,
} from '@/components/Settings/ssoProvidersModel';
import {
  buildMetadataPreviewPayload,
  buildProviderPayload,
  buildProviderTestPayload,
  canTestProviderForm,
  createEmptyProviderForm,
  getProviderTestSource,
  mapProviderDetailsToForm,
  ProviderGroupRuleError,
} from '@/components/Settings/ssoProvidersModel';

interface SSOProvidersPanelProps {
  onConfigUpdated?: () => void;
  canManage?: boolean;
  currentUser?: string;
  localLoginHidden?: boolean;
}

const createInventoryCheck = () => {
  let complete!: () => void;
  const completion = new Promise<void>((resolve) => {
    complete = resolve;
  });
  return { completion, complete };
};

type ProviderInventoryRead = {
  controller: AbortController;
  check: ReturnType<typeof createInventoryCheck>;
};

export const useSSOProvidersState = (props: SSOProvidersPanelProps) => {
  const [providers, setProviders] = createSignal<SSOProvider[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [saving, setSaving] = createSignal(false);
  const [editorFeedback, setEditorFeedback] = createSignal<{
    tone: 'success' | 'error';
    message: string;
    field?: ProviderGroupRuleError['field'];
  } | null>(null);
  const [showModal, setShowModalValue] = createSignal(false);
  const [editingProvider, setEditingProvider] = createSignal<SSOProvider | null>(null);
  const [form, setForm] = createStore<ProviderForm>(createEmptyProviderForm());
  const [advancedOpen, setAdvancedOpen] = createSignal(false);
  const [deleteConfirm, setDeleteConfirmValue] = createSignal<string | null>(null);
  const [disableConfirm, setDisableConfirm] = createSignal<string | null>(null);
  const [deleteFeedback, setDeleteFeedback] = createSignal<string | null>(null);
  const [testing, setTesting] = createSignal(false);
  const [testResult, setTestResult] = createSignal<SSOProviderTestResult | null>(null);
  const [showMetadataPreview, setShowMetadataPreviewValue] = createSignal(false);
  const [metadataPreview, setMetadataPreview] = createSignal<MetadataPreview | null>(null);
  const [loadingPreview, setLoadingPreview] = createSignal(false);

  const [loadError, setLoadError] = createSignal(false);
  const [unconfirmedChange, setUnconfirmedChange] = createSignal<string | null>(null);
  const [providersLoaded, setProvidersLoaded] = createSignal(false);
  const [loadingDetails, setLoadingDetails] = createSignal(false);
  const [failedProviderDetails, setFailedProviderDetails] = createSignal<SSOProvider | null>(null);
  const [mutating, setMutating] = createSignal(false);
  const managementAllowed = createMemo(() => props.canManage !== false);
  const authenticatedUser = createMemo(() => props.currentUser);
  const currentOrg = () => getOrgID() || 'default';
  const [selectedOrg, setSelectedOrg] = createSignal(currentOrg());
  const [selectedUser, setSelectedUser] = createSignal(authenticatedUser());
  const [selectedManagement, setSelectedManagement] = createSignal(managementAllowed());
  let disposed = false;
  let contextVersion = 0;
  let editorVersion = 0;
  let inventoryRead: ProviderInventoryRead | undefined;
  let detailController: AbortController | undefined;
  let testController: AbortController | undefined;
  let previewController: AbortController | undefined;
  let mutationController: AbortController | undefined;

  const contextIsCurrent = () =>
    !disposed &&
    selectedOrg() === currentOrg() &&
    selectedUser() === authenticatedUser() &&
    selectedManagement() === managementAllowed();
  const canManage = () => contextIsCurrent() && managementAllowed();
  const canEdit = () =>
    canManage() &&
    providersLoaded() &&
    !loading() &&
    !loadError() &&
    !unconfirmedChange() &&
    !mutating();
  const isCurrentProvider = (provider: SSOProvider) => providers().includes(provider);
  const requestOptions = (controller: AbortController) => ({
    signal: controller.signal,
    expectedOrgID: selectedOrg(),
    retry: false,
  });

  const clearPreviewAndTest = () => {
    testController?.abort();
    previewController?.abort();
    testController = previewController = undefined;
    batch(() => {
      setTesting(false);
      setTestResult(null);
      setLoadingPreview(false);
      setMetadataPreview(null);
      setShowMetadataPreviewValue(false);
    });
  };
  const setShowMetadataPreview = (open: boolean) => {
    setShowMetadataPreviewValue(open);
    if (!open) setMetadataPreview(null);
  };
  const clearEditor = () => {
    editorVersion += 1;
    detailController?.abort();
    detailController = undefined;
    clearPreviewAndTest();
    batch(() => {
      setLoadingDetails(false);
      setFailedProviderDetails(null);
      setShowModalValue(false);
      setEditingProvider(null);
      setEditorFeedback(null);
      setDeleteFeedback(null);
      setForm(createEmptyProviderForm());
      setAdvancedOpen(false);
    });
  };
  const setShowModal = (open: boolean) => {
    if (!open && !mutating()) clearEditor();
  };
  const setDeleteConfirm = (id: string | null) => {
    if (mutating()) return;
    if (id === null || (canEdit() && providers().some((provider) => provider.id === id))) {
      clearEditor();
      setDeleteConfirmValue(id);
    }
  };
  // A test/preview describes exactly the submitted draft, not later edits in
  // the same dialog. Closing/replacing that dialog also releases its payload.
  createEffect(
    on(
      () => JSON.stringify(form),
      () => {
        clearPreviewAndTest();
        setEditorFeedback(null);
      },
      { defer: true },
    ),
  );

  const readProviderInventory = async (read: ProviderInventoryRead, version: number) => {
    const { controller, check } = read;
    const isCurrent = () =>
      contextIsCurrent() && version === contextVersion && inventoryRead === read;
    if (!isCurrent()) return;
    try {
      const response = await apiFetch('/api/security/sso/providers', requestOptions(controller));
      if (!isCurrent()) return;
      if (!response.ok) throw new Error('Provider read refused');
      const data = (await response.json()) as SSOProvidersResponse;
      if (!isCurrent()) return;
      const ids = new Set<string>();
      // A missing or malformed list is unknown, not an empty configuration.
      if (
        !data ||
        !Array.isArray(data.providers) ||
        data.providers.some((provider) => {
          if (
            !provider ||
            typeof provider.id !== 'string' ||
            !provider.id.trim() ||
            ids.has(provider.id) ||
            typeof provider.name !== 'string' ||
            !['oidc', 'saml'].includes(provider.type) ||
            typeof provider.enabled !== 'boolean'
          )
            return true;
          ids.add(provider.id);
          return false;
        })
      )
        throw new Error('Invalid provider inventory');
      setProviders(data.providers);
      setProvidersLoaded(true);
      setUnconfirmedChange(null);
    } catch {
      if (!isCurrent()) return;
      setLoadError(true);
      logger.error('[SSOProvidersPanel] Failed to load providers.');
    } finally {
      if (isCurrent()) {
        inventoryRead = undefined;
        setLoading(false);
        check.complete();
      }
    }
  };

  const loadProviders = (replacePendingRead = false) => {
    const previous = inventoryRead;
    if (
      !contextIsCurrent() ||
      (previous && !replacePendingRead) ||
      (mutating() && (unconfirmedChange() || (replacePendingRead && !previous)))
    )
      return;
    const version = contextVersion;
    const read: ProviderInventoryRead = {
      controller: new AbortController(),
      // An acknowledged write waits for the current saved read to finish,
      // not for the displaced request or its response body to settle.
      check: previous?.check ?? createInventoryCheck(),
    };
    inventoryRead = read;
    previous?.controller.abort();
    batch(() => {
      // Only the first explicit check releases an uncertain write's draft.
      // Restarting the read never resubmits it or clears its warning.
      if (unconfirmedChange() && !previous) {
        clearEditor();
        setDeleteConfirmValue(null);
        setDisableConfirm(null);
      }
      setLoading(true);
      setLoadError(false);
      setProvidersLoaded(false);
      setFailedProviderDetails(null);
      setProviders([]);
    });
    void readProviderInventory(read, version);
    return read.check.completion;
  };

  const cancelProviderRead = () => {
    const read = inventoryRead;
    inventoryRead = undefined;
    read?.controller.abort();
    read?.check.complete();
  };

  const resetContext = () => {
    contextVersion += 1;
    cancelProviderRead();
    mutationController?.abort();
    mutationController = undefined;
    batch(() => {
      setSelectedOrg(currentOrg());
      setSelectedUser(authenticatedUser());
      setSelectedManagement(managementAllowed());
      clearEditor();
      setProviders([]);
      setProvidersLoaded(false);
      setUnconfirmedChange(null);
      setDeleteConfirmValue(null);
      setDisableConfirm(null);
      setSaving(false);
      setMutating(false);
    });
    void loadProviders();
  };
  createEffect(on([managementAllowed, authenticatedUser], resetContext, { defer: true }));
  const unsubscribeOrg = eventBus.on('org_switched', resetContext);
  onMount(() => void loadProviders());
  onCleanup(() => {
    disposed = true;
    contextVersion += 1;
    cancelProviderRead();
    mutationController?.abort();
    clearEditor();
    setProviders([]);
    unsubscribeOrg();
  });

  const openAddModal = (type: 'oidc' | 'saml') => {
    if (!canEdit()) return;
    clearEditor();
    setDeleteConfirmValue(null);
    setForm('type', type);
    setShowModalValue(true);
  };

  const openEditModal = async (provider: SSOProvider) => {
    if (!canEdit() || !isCurrentProvider(provider)) return;
    clearEditor();
    setDeleteConfirmValue(null);
    const version = editorVersion;
    const context = contextVersion;
    const controller = new AbortController();
    detailController = controller;
    const isCurrent = () =>
      canEdit() &&
      version === editorVersion &&
      context === contextVersion &&
      detailController === controller;
    setLoadingDetails(true);
    try {
      const response = await apiFetch(
        `/api/security/sso/providers/${encodeURIComponent(provider.id)}`,
        requestOptions(controller),
      );
      if (!isCurrent()) return;
      if (!response.ok) throw new Error('Provider details refused');
      const data = await response.json();
      if (!isCurrent()) return;
      if (!data || data.id !== provider.id || data.type !== provider.type)
        throw new Error('Mismatched provider details');
      setForm(mapProviderDetailsToForm(data));
      // Registration and saved-secret hints belong to this detail read.
      // Omission must clear any older inventory evidence.
      setEditingProvider({
        ...provider,
        oidcIssuerUrl: data.oidc?.issuerUrl ?? provider.oidcIssuerUrl,
        oidcClientSecretSet: data.oidcClientSecretSet === true,
        oidcCallbackUrl: data.oidcCallbackUrl,
        samlMetadataUrl: data.samlMetadataUrl,
        samlAcsUrl: data.samlAcsUrl,
      });
      setShowModalValue(true);
    } catch {
      if (!isCurrent()) return;
      logger.error('[SSOProvidersPanel] Failed to load provider details.');
      setFailedProviderDetails(provider);
    } finally {
      if (detailController === controller) {
        detailController = undefined;
        setLoadingDetails(false);
      }
    }
  };

  const beginMutation = () => {
    if (!canEdit()) return;
    const context = contextVersion;
    const controller = new AbortController();
    mutationController = controller;
    setMutating(true);
    return {
      options: requestOptions(controller),
      isCurrent: () =>
        contextIsCurrent() && context === contextVersion && mutationController === controller,
      finish: () => {
        if (mutationController !== controller) return;
        mutationController = undefined;
        setMutating(false);
        setSaving(false);
      },
    };
  };

  const isDefiniteRefusal = (status: number) =>
    [400, 401, 403, 404, 409, 422, 429].includes(status);
  const requireInventoryCheck = (operation: 'save' | 'deletion' | 'update') => {
    // A network/gateway/server failure is not evidence of server-side rollback.
    // Retain the draft and last-read cards, but do not invite another write.
    clearPreviewAndTest();
    batch(() => {
      setEditorFeedback(null);
      setProvidersLoaded(false);
      setUnconfirmedChange(
        `The provider ${operation} could not be confirmed. It may already have been applied. Check saved providers before making another change.`,
      );
    });
  };

  const handleSave = async (event?: Event) => {
    event?.preventDefault();
    if (!showModal() || testing() || loadingPreview() || !canEdit()) return;
    let payload: ReturnType<typeof buildProviderPayload>;
    try {
      payload = buildProviderPayload(form);
    } catch (error) {
      if (!(error instanceof ProviderGroupRuleError)) throw error;
      setAdvancedOpen(true);
      setEditorFeedback({ tone: 'error', message: error.message, field: error.field });
      return;
    }
    const mutation = beginMutation();
    if (!mutation) return;
    const isEdit = Boolean(editingProvider());
    const providerId = editingProvider()?.id;
    setEditorFeedback(null);
    setSaving(true);
    try {
      const response = await apiFetch(
        isEdit
          ? `/api/security/sso/providers/${encodeURIComponent(providerId!)}`
          : '/api/security/sso/providers',
        {
          ...mutation.options,
          method: isEdit ? 'PUT' : 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        },
      );
      if (!mutation.isCurrent()) return;
      if (!response.ok) {
        if (!isDefiniteRefusal(response.status)) {
          requireInventoryCheck('save');
          logger.error('[SSOProvidersPanel] Provider save could not be confirmed.', {
            status: response.status,
          });
          return;
        }
        // The refusal is known even if its optional guidance cannot be read.
        const error = await apiErrorFromResponse(response).catch(() => undefined);
        if (!mutation.isCurrent()) return;
        setEditorFeedback({ tone: 'error', message: getSSOProviderSaveErrorMessage(error) });
        logger.error('[SSOProvidersPanel] Failed to save provider.', { status: response.status });
        return;
      }
      notificationStore.success(getSSOProviderSaveSuccessMessage(isEdit));
      clearEditor();
      await loadProviders();
      if (mutation.isCurrent()) props.onConfigUpdated?.();
    } catch {
      if (!mutation.isCurrent()) return;
      // A lost response cannot establish whether the server saved the change.
      logger.error('[SSOProvidersPanel] Failed to save provider.');
      requireInventoryCheck('save');
    } finally {
      mutation.finish();
    }
  };

  const handleDelete = async (providerId: string) => {
    if (
      deleteConfirm() !== providerId ||
      !providers().some((provider) => provider.id === providerId)
    )
      return;
    const mutation = beginMutation();
    if (!mutation) return;
    setDeleteFeedback(null);
    try {
      const response = await apiFetch(
        `/api/security/sso/providers/${encodeURIComponent(providerId)}`,
        {
          ...mutation.options,
          method: 'DELETE',
        },
      );
      if (!mutation.isCurrent()) return;
      if (!response.ok) {
        if (isDefiniteRefusal(response.status)) {
          // The background toast remains inert while this confirmation is open.
          // Keep the same bounded feedback in its active accessibility scope too.
          const message = getSSOProviderDeleteErrorMessage();
          setDeleteFeedback(message);
          notificationStore.error(message);
        } else requireInventoryCheck('deletion');
        return;
      }
      notificationStore.success(getSSOProviderDeleteSuccessMessage());
      setDeleteConfirmValue(null);
      await loadProviders();
      if (mutation.isCurrent()) props.onConfigUpdated?.();
    } catch {
      if (!mutation.isCurrent()) return;
      logger.error('[SSOProvidersPanel] Failed to delete provider.');
      requireInventoryCheck('deletion');
    } finally {
      mutation.finish();
    }
  };

  // With the local form hidden, the last enabled provider is the only thing
  // the sign-in page still offers.
  const isLastSignInOption = (provider: SSOProvider) =>
    props.localLoginHidden === true &&
    provider.enabled &&
    !providers().some((other) => other.enabled && other.id !== provider.id);

  const handleToggleEnabled = async (provider: SSOProvider) => {
    if (!isCurrentProvider(provider) || !canEdit()) return;
    if (isLastSignInOption(provider) && disableConfirm() !== provider.id) {
      setDisableConfirm(provider.id);
      return;
    }
    setDisableConfirm(null);
    const mutation = beginMutation();
    if (!mutation) return;
    clearEditor();
    try {
      // Only writable fields; omitted nested configuration and secret are preserved.
      const response = await apiFetch(
        `/api/security/sso/providers/${encodeURIComponent(provider.id)}`,
        {
          ...mutation.options,
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            id: provider.id,
            name: provider.name,
            type: provider.type,
            enabled: !provider.enabled,
            displayName: provider.displayName,
            iconUrl: provider.iconUrl,
            priority: provider.priority,
            allowedGroups: provider.allowedGroups ?? [],
            allowedDomains: provider.allowedDomains ?? [],
            allowedEmails: provider.allowedEmails ?? [],
            groupsClaim: provider.groupsClaim,
            groupRoleMappings: provider.groupRoleMappings,
          }),
        },
      );
      if (!mutation.isCurrent()) return;
      if (!response.ok) {
        if (isDefiniteRefusal(response.status))
          notificationStore.error(getSSOProviderToggleErrorMessage());
        else requireInventoryCheck('update');
        return;
      }
      notificationStore.success(getSSOProviderToggleSuccessMessage(!provider.enabled));
      await loadProviders();
      if (mutation.isCurrent()) props.onConfigUpdated?.();
    } catch {
      if (!mutation.isCurrent()) return;
      logger.error('[SSOProvidersPanel] Failed to toggle provider.');
      requireInventoryCheck('update');
    } finally {
      mutation.finish();
    }
  };

  const copyToClipboard = async (text: string, label: string) => {
    if (!contextIsCurrent()) return;
    const context = contextVersion;
    const editor = editorVersion;
    let copied = false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        copied = true;
      }
    } catch {
      // Fall through to execCommand fallback for non-HTTPS or restricted contexts.
    }
    if (!copied) copied = copyToClipboardFallback(text);
    if (!contextIsCurrent() || context !== contextVersion || editor !== editorVersion) return;
    const message = copied ? getSSOCopySuccessMessage(label) : getSSOCopyErrorMessage(label);
    if (showModal()) {
      setEditorFeedback({ tone: copied ? 'success' : 'error', message });
    } else if (copied) {
      notificationStore.success(message);
    } else {
      notificationStore.error(message);
    }
  };

  const testResultPresentation = createMemo(() =>
    testResult() ? getSSOTestResultPresentation(Boolean(testResult()?.success)) : null,
  );

  const testConnection = async () => {
    const source = getProviderTestSource(form);
    if (!canEdit() || !showModal() || !source || testing() || loadingPreview()) return;
    const controller = new AbortController();
    testController = controller;
    const version = editorVersion;
    const context = contextVersion;
    const payload = JSON.stringify(buildProviderTestPayload(form));
    const isCurrent = () =>
      canEdit() &&
      showModal() &&
      version === editorVersion &&
      context === contextVersion &&
      testController === controller &&
      payload === JSON.stringify(buildProviderTestPayload(form));
    setEditorFeedback(null);
    setTesting(true);
    setTestResult(null);
    try {
      const response = await apiFetch('/api/security/sso/providers/test', {
        ...requestOptions(controller),
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: payload,
      });
      if (!isCurrent()) return;
      if (response.status === 400) {
        const finding = getSSODraftTestFinding(source, await response.json());
        if (!isCurrent()) return;
        if (finding) {
          setTestResult({ success: false, ...finding });
          return;
        }
      }
      if (response.status === 429) {
        setTestResult({ success: false, message: getSSOConnectionTestLimitedMessage() });
        return;
      }
      if (!response.ok) throw new Error('Connection test refused');
      const result = (await response.json()) as SSOProviderTestResult;
      if (!isCurrent()) return;
      if (result?.success !== true || typeof result.message !== 'string') {
        throw new Error('No successful connection test result');
      }
      setTestResult({ success: true, message: result.message, details: result.details });
    } catch {
      if (!isCurrent()) return;
      logger.error('[SSOProvidersPanel] Test connection failed.');
      setTestResult({ success: false, message: getSSOConnectionTestErrorMessage() });
    } finally {
      if (testController === controller) {
        testController = undefined;
        setTesting(false);
      }
    }
  };

  const canTest = () => canTestProviderForm(form);

  const fetchMetadataPreview = async () => {
    if (!canEdit() || !showModal() || testing() || loadingPreview()) {
      return;
    }
    setEditorFeedback(null);
    if (!form.samlIdpMetadataUrl.trim()) {
      setEditorFeedback({ tone: 'error', message: getSSOMetadataUrlRequiredMessage() });
      return;
    }

    const controller = new AbortController();
    previewController = controller;
    const version = editorVersion;
    const context = contextVersion;
    const payload = JSON.stringify(buildMetadataPreviewPayload(form));
    const isCurrent = () =>
      canEdit() &&
      showModal() &&
      version === editorVersion &&
      context === contextVersion &&
      previewController === controller &&
      payload === JSON.stringify(buildMetadataPreviewPayload(form));
    setLoadingPreview(true);
    setMetadataPreview(null);

    try {
      const response = await apiFetch('/api/security/sso/providers/metadata/preview', {
        ...requestOptions(controller),
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: payload,
      });

      if (!isCurrent()) return;
      if (!response.ok) {
        const error = await apiErrorFromResponse(response);
        if (!isCurrent()) return;
        setEditorFeedback({ tone: 'error', message: getSSOMetadataFetchErrorMessage(error) });
        logger.error('[SSOProvidersPanel] Metadata preview failed.', { status: response.status });
        return;
      }

      const preview = (await response.json()) as MetadataPreview;
      if (!isCurrent()) return;
      setMetadataPreview(preview);
      setShowMetadataPreview(true);
    } catch {
      if (!isCurrent()) return;
      logger.error('[SSOProvidersPanel] Metadata preview failed.');
      setEditorFeedback({ tone: 'error', message: getSSOMetadataFetchErrorMessage() });
    } finally {
      if (previewController === controller) {
        previewController = undefined;
        setLoadingPreview(false);
      }
    }
  };

  return {
    providers,
    loading,
    loadError,
    unconfirmedChange,
    loadProviders,
    loadingDetails,
    failedProviderDetails,
    canEdit,
    mutating,
    saving,
    editorFeedback,
    showModal,
    setShowModal,
    editingProvider,
    form,
    setForm,
    advancedOpen,
    setAdvancedOpen,
    deleteConfirm,
    deleteFeedback,
    setDeleteConfirm,
    testing,
    testResult,
    setTestResult,
    showMetadataPreview,
    setShowMetadataPreview,
    metadataPreview,
    loadingPreview,
    canManage,
    openAddModal,
    openEditModal,
    handleSave,
    handleDelete,
    handleToggleEnabled,
    isLastSignInOption,
    disableConfirm,
    setDisableConfirm,
    copyToClipboard,
    testResultPresentation,
    testConnection,
    canTest,
    fetchMetadataPreview,
  };
};
