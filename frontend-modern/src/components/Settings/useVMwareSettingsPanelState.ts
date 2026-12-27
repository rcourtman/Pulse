import { batch, createSignal } from 'solid-js';
import { createPlatformConnectionPanelCore } from './platformSettingsReader';
import {
  VMwareAPI,
  isRedactedVMwareSecret,
  type VMwareConnection,
  type VMwareConnectionInput,
  type VMwareConnectionTestResult,
} from '@/api/vmware';
import { apiErrorCode, apiErrorDetailField, apiErrorStatus } from '@/api/responseUtils';
import { notificationStore } from '@/stores/notifications';
import { logger } from '@/utils/logger';
import { buildMonitoredSystemImpactPreviewUnavailableState } from '@/utils/monitoredSystemPresentation';
import {
  buildVMwareConnectionFailurePresentation,
  type VMwareConnectionFailurePresentation,
} from './vmwareConnectionFailurePresentation';

interface VMwareConnectionFormState {
  name: string;
  host: string;
  port: string;
  username: string;
  password: string;
  insecureSkipVerify: boolean;
  enabled: boolean;
  monitorVms: boolean;
  monitorHosts: boolean;
  monitorDatastores: boolean;
  hasStoredPassword: boolean;
}

type VMwareConnectionTestFeedback = Omit<VMwareConnectionFailurePresentation, 'tone'> & {
  tone: VMwareConnectionFailurePresentation['tone'] | 'success';
};

const REDACTED_SECRET = '********';

const createEmptyFormState = (): VMwareConnectionFormState => ({
  name: '',
  host: '',
  port: '443',
  username: '',
  password: '',
  insecureSkipVerify: false,
  enabled: true,
  monitorVms: true,
  monitorHosts: true,
  monitorDatastores: true,
  hasStoredPassword: false,
});

const buildFormStateFromConnection = (connection: VMwareConnection): VMwareConnectionFormState => ({
  name: connection.name || '',
  host: connection.host || '',
  port: connection.port ? String(connection.port) : '443',
  username: connection.username || '',
  password: '',
  insecureSkipVerify: connection.insecureSkipVerify,
  enabled: connection.enabled,
  monitorVms: connection.monitorVms,
  monitorHosts: connection.monitorHosts,
  monitorDatastores: connection.monitorDatastores,
  hasStoredPassword: isRedactedVMwareSecret(connection.password),
});

const parseOptionalPort = (value: string): number | undefined => {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const parsed = Number(trimmed);
  if (!Number.isInteger(parsed) || parsed < 1 || parsed > 65535) {
    throw new Error('Port must be a whole number between 1 and 65535');
  }
  return parsed;
};

const getErrorMessage = (error: unknown, fallback: string): string => {
  if (error instanceof Error && error.message.trim()) {
    return error.message;
  }
  if (
    error &&
    typeof error === 'object' &&
    'message' in error &&
    typeof (error as { message?: unknown }).message === 'string'
  ) {
    const message = (error as { message: string }).message.trim();
    if (message) {
      return message;
    }
  }
  return fallback;
};

const getVMwareErrorMessage = (error: unknown, fallback: string): string =>
  apiErrorDetailField(error, 'error') ?? getErrorMessage(error, fallback);

const isDestinationConfigurationError = (error: unknown) =>
  apiErrorCode(error) === 'destination_not_allowed' ||
  apiErrorCode(error) === 'vmware_invalid_config' ||
  apiErrorDetailField(error, 'category') === 'invalid_config';

const buildConnectionTestFeedback = (
  result: VMwareConnectionTestResult,
): VMwareConnectionTestFeedback => {
  if (!result.success) {
    return {
      tone: 'warning',
      title: 'Connection test not confirmed',
      message: 'Pulse did not receive a success result from the test.',
    };
  }
  const release = result.viRelease?.trim();
  const version = release ? ` (VI JSON ${release})` : '';
  const checked = `Pulse signed in and read basic inventory${version}.`;
  if (!result.degraded) {
    return {
      tone: 'success',
      title: 'vCenter API checks passed',
      message: checked,
    };
  }
  const count = result.issueCount || result.issues.length || 1;
  const diagnostic =
    result.issues.find((issue) => issue.message?.trim())?.message?.trim() ||
    `${count} optional VMware read${count === 1 ? '' : 's'} could not be completed.`;
  return {
    tone: 'warning',
    title: 'Limited vCenter data access',
    message: diagnostic,
    guidance: checked,
  };
};

const monitoredSystemImpactPreviewUnavailableStateFromError = (error: unknown) => {
  return buildMonitoredSystemImpactPreviewUnavailableState({
    code: apiErrorCode(error),
    reason: apiErrorDetailField(error, 'reason'),
  });
};

const buildConnectionInput = (form: VMwareConnectionFormState): VMwareConnectionInput => {
  const port = parseOptionalPort(form.port);
  const name = form.name.trim();
  const host = form.host.trim();
  const username = form.username.trim();
  const password = form.password.trim() || (form.hasStoredPassword ? REDACTED_SECRET : '');

  if (!host) {
    throw new Error('Enter the vCenter host name or IP address.');
  }
  if (!username || !password) {
    throw new Error('Enter the username and password Pulse should use for vCenter.');
  }

  return {
    ...(name ? { name } : {}),
    host,
    ...(port !== undefined ? { port } : {}),
    username,
    password,
    insecureSkipVerify: form.insecureSkipVerify,
    enabled: form.enabled,
    monitorVms: form.monitorVms,
    monitorHosts: form.monitorHosts,
    monitorDatastores: form.monitorDatastores,
  };
};

// Settings constructs this hook for every tab. Keep both inventory and actions
// with the org/user/capability reader that admitted them, not just its first load.
export function useVMwareSettingsPanelState({
  canLoad,
  currentUser,
}: {
  canLoad?: () => boolean;
  currentUser?: () => string | undefined;
} = {}) {
  const [connectionFailure, setConnectionFailure] =
    createSignal<VMwareConnectionFailurePresentation | null>(null);
  const [connectionTestFeedback, setConnectionTestFeedback] =
    createSignal<VMwareConnectionTestFeedback | null>(null);
  const {
    connections,
    loading,
    loadingError,
    featureDisabled,
    featureDisabledMessage,
    dialogOpen,
    setDialogOpen,
    deleteDialogOpen,
    setDeleteDialogOpen,
    editingConnectionId,
    setEditingConnectionId,
    pendingDeleteConnection,
    setPendingDeleteConnection,
    form,
    setForm,
    saving,
    setSaving,
    testing,
    setTesting,
    deleting,
    setDeleting,
    previewing,
    setPreviewing,
    monitoredSystemPreview,
    setMonitoredSystemPreview,
    setMonitoredSystemPreviewUnavailableState,
    setMonitoredSystemPreviewGenericError,
    monitoredSystemPreviewErrorTitle,
    monitoredSystemPreviewError,
    editingConnection,
    reader,
    getDialogVersion,
    bumpDialogVersion,
    canEditDraft,
    isCurrentReader,
    requestOptions,
    isCurrentConnection,
    clearPreview,
    resetDialogState,
    resetDeleteDialogState,
    canAct,
    withdrawOnDenial,
    loadConnections,
  } = createPlatformConnectionPanelCore<VMwareConnection, VMwareConnectionFormState>({
    canLoad,
    currentUser,
    createEmptyFormState,
    clearFeedback: () => {
      setConnectionFailure(null);
      setConnectionTestFeedback(null);
    },
    listConnections: (reqOpts) => VMwareAPI.listConnections(reqOpts),
    getErrorMessage,
    platformName: 'VMware',
    logPrefix: '[VMware Settings]',
    disabledFallback: 'VMware integration has been explicitly disabled',
  });

  const openCreateDialog = () => {
    if (!canAct()) return;
    batch(() => {
      resetDialogState();
      resetDeleteDialogState();
      setDialogOpen(true);
    });
  };
  const openEditDialog = (connection: VMwareConnection) => {
    if (!canAct() || !isCurrentConnection(connection)) return;
    batch(() => {
      resetDialogState();
      resetDeleteDialogState();
      setEditingConnectionId(connection.id);
      setForm(buildFormStateFromConnection(connection));
      setDialogOpen(true);
    });
  };
  const closeDialog = () => {
    if (saving() || testing()) return;
    batch(resetDialogState);
  };
  const openDeleteDialog = (connection: VMwareConnection) => {
    if (!canAct() || !isCurrentConnection(connection)) return;
    batch(() => {
      resetDialogState();
      setPendingDeleteConnection(connection);
      setDeleteDialogOpen(true);
    });
  };
  const closeDeleteDialog = () => {
    if (!deleting()) resetDeleteDialogState();
  };
  const updateForm = (patch: Partial<VMwareConnectionFormState>) => {
    if (!canEditDraft() || !dialogOpen() || saving()) return;
    bumpDialogVersion();
    batch(() => {
      setConnectionFailure(null);
      setConnectionTestFeedback(null);
      clearPreview();
      setForm((current) => ({ ...current, ...patch }));
    });
  };
  const notifyDenial = (error: unknown, connectionAttempt = false) => {
    // This exact refusal describes the requested destination, not loss of
    // settings access. Only connection attempts may retain their admitted
    // reader/draft; inventory, deletion and every other 401/403 still withdraw.
    if (
      connectionAttempt &&
      apiErrorStatus(error) === 403 &&
      apiErrorCode(error) === 'destination_not_allowed'
    )
      return false;
    if (!withdrawOnDenial(error)) return false;
    notificationStore.error(loadingError()!);
    return true;
  };

  const testCurrentForm = async () => {
    if (!canAct() || !dialogOpen()) return false;
    const accepted = reader();
    const version = getDialogVersion();
    const isCurrent = () => isCurrentReader(accepted) && version === getDialogVersion();
    batch(() => {
      setTesting(true);
      setConnectionFailure(null);
      setConnectionTestFeedback(null);
    });
    try {
      const payload = buildConnectionInput(form());
      const result = editingConnectionId()
        ? await VMwareAPI.testSavedConnection(
            editingConnectionId()!,
            payload,
            requestOptions(accepted),
          )
        : await VMwareAPI.testConnection(payload, requestOptions(accepted));
      if (!isCurrent()) return false;
      setConnectionTestFeedback(buildConnectionTestFeedback(result));
      return result.success;
    } catch (error) {
      if (!isCurrentReader(accepted)) return false;
      // A changed draft obsoletes its test result, but not this reader's denial.
      if (notifyDenial(error, true) || !isCurrent()) return false;
      const failure = buildVMwareConnectionFailurePresentation({
        code: apiErrorCode(error),
        category: apiErrorDetailField(error, 'category'),
        message: getVMwareErrorMessage(error, 'VMware connection failed'),
        fallback: 'VMware connection failed',
      });
      // Keep the result with the tested draft, not in a toast behind the dialog.
      setConnectionTestFeedback(failure);
      logger.error('[VMware Settings] Connection test failed', error);
      return false;
    } finally {
      if (isCurrentReader(accepted)) setTesting(false);
    }
  };

  const testSavedConnection = async (connection: VMwareConnection) => {
    if (!canAct() || !isCurrentConnection(connection)) return;
    const accepted = reader();
    setTesting(true);
    try {
      const result = await VMwareAPI.testSavedConnection(
        connection.id,
        undefined,
        requestOptions(accepted),
      );
      if (!isCurrentReader(accepted)) return;
      const feedback = buildConnectionTestFeedback(result);
      if (!result.success) {
        notificationStore.warning(
          `VMware connection test not confirmed for ${connection.name || connection.host}`,
        );
      } else if (feedback.tone === 'warning') {
        notificationStore.warning(
          `VMware connection for ${connection.name || connection.host} has limited data access: ${feedback.message}`,
        );
      } else {
        notificationStore.success(
          `VMware connection successful for ${connection.name || connection.host}`,
        );
      }
    } catch (error) {
      if (!isCurrentReader(accepted) || notifyDenial(error, true)) return;
      const failure = buildVMwareConnectionFailurePresentation({
        code: apiErrorCode(error),
        category: apiErrorDetailField(error, 'category'),
        message: getVMwareErrorMessage(error, 'VMware connection failed'),
        fallback: 'VMware connection failed',
        defaultGuidance:
          'Retry the saved connection test after reviewing the VMware runtime status for this vCenter.',
        defaultTitle: 'Saved connection test failed',
      });
      notificationStore.error(failure.message);
      logger.error('[VMware Settings] Saved connection test failed', error);
    } finally {
      if (isCurrentReader(accepted)) {
        setTesting(false);
        await loadConnections();
      }
    }
  };

  const previewCurrentForm = async () => {
    if (!canAct() || !dialogOpen()) return null;
    const accepted = reader();
    const version = getDialogVersion();
    const isCurrent = () => isCurrentReader(accepted) && version === getDialogVersion();
    batch(() => {
      setPreviewing(true);
      setConnectionFailure(null);
      clearPreview();
    });
    try {
      const payload = buildConnectionInput(form());
      const preview = editingConnectionId()
        ? await VMwareAPI.previewSavedConnection(
            editingConnectionId()!,
            payload,
            requestOptions(accepted),
          )
        : await VMwareAPI.previewConnection(payload, requestOptions(accepted));
      if (!isCurrent()) return null;
      setMonitoredSystemPreview(preview);
      return preview;
    } catch (error) {
      if (!isCurrentReader(accepted)) return null;
      if (notifyDenial(error, true) || !isCurrent()) return null;
      const unavailableState = monitoredSystemImpactPreviewUnavailableStateFromError(error);
      if (unavailableState) {
        setMonitoredSystemPreviewUnavailableState(unavailableState);
        logger.error('[VMware Settings] Preview failed', error);
        return null;
      }
      const failure = buildVMwareConnectionFailurePresentation({
        code: apiErrorCode(error),
        category: apiErrorDetailField(error, 'category'),
        message: getVMwareErrorMessage(error, 'Could not preview monitored-system impact'),
        fallback: 'Could not preview monitored-system impact',
      });
      setMonitoredSystemPreviewGenericError(failure.message);
      if (
        apiErrorCode(error) === 'vmware_connection_failed' ||
        isDestinationConfigurationError(error)
      )
        setConnectionFailure(failure);
      logger.error('[VMware Settings] Preview failed', error);
      return null;
    } finally {
      if (isCurrentReader(accepted)) setPreviewing(false);
    }
  };

  const saveCurrentForm = async () => {
    if (!canAct() || !dialogOpen()) return;
    const accepted = reader();
    setSaving(true);
    setConnectionFailure(null);
    try {
      const payload = buildConnectionInput(form());
      // Pulse reads an empty scope as "collect everything", so refuse it here.
      if (
        payload.monitorVms === false &&
        payload.monitorHosts === false &&
        payload.monitorDatastores === false
      ) {
        throw new Error(
          'Choose at least one of VMs, Hosts, or Datastores. To stop collecting, turn the connection off instead.',
        );
      }
      const editingID = editingConnectionId();
      if (editingID) await VMwareAPI.updateConnection(editingID, payload, requestOptions(accepted));
      else await VMwareAPI.createConnection(payload, requestOptions(accepted));
      if (!isCurrentReader(accepted)) return;
      notificationStore.success(
        editingID ? 'VMware connection updated' : 'VMware connection added',
      );
      batch(resetDialogState);
      setSaving(false);
      await loadConnections();
    } catch (error) {
      if (!isCurrentReader(accepted) || notifyDenial(error, true)) return;
      setMonitoredSystemPreviewUnavailableState(null);
      if (isDestinationConfigurationError(error)) {
        setConnectionFailure(
          buildVMwareConnectionFailurePresentation({
            code: apiErrorCode(error),
            category: apiErrorDetailField(error, 'category'),
            message: getVMwareErrorMessage(error, 'Failed to save VMware connection'),
            fallback: 'Failed to save VMware connection',
          }),
        );
      } else notificationStore.error(getErrorMessage(error, 'Failed to save VMware connection'));
      logger.error('[VMware Settings] Save failed', error);
    } finally {
      if (isCurrentReader(accepted)) setSaving(false);
    }
  };

  const deletePendingConnection = async () => {
    if (!canAct()) return;
    const connection = pendingDeleteConnection();
    if (!connection || !isCurrentConnection(connection)) return;
    const accepted = reader();
    setDeleting(true);
    try {
      await VMwareAPI.deleteConnection(connection.id, requestOptions(accepted));
      if (!isCurrentReader(accepted)) return;
      notificationStore.success(`Removed ${connection.name || connection.host}`);
      resetDeleteDialogState();
      setDeleting(false);
      await loadConnections();
    } catch (error) {
      if (!isCurrentReader(accepted) || notifyDenial(error)) return;
      notificationStore.error(getErrorMessage(error, 'Failed to remove VMware connection'));
      logger.error('[VMware Settings] Delete failed', error);
    } finally {
      if (isCurrentReader(accepted)) setDeleting(false);
    }
  };

  return {
    closeDeleteDialog,
    closeDialog,
    connections,
    deleteDialogOpen,
    deletePendingConnection,
    deleting,
    dialogOpen,
    editingConnection,
    featureDisabled,
    featureDisabledMessage,
    form,
    connectionFailure,
    connectionTestFeedback,
    loadConnections,
    loading,
    loadingError,
    openCreateDialog,
    openDeleteDialog,
    openEditDialog,
    pendingDeleteConnection,
    previewCurrentForm,
    monitoredSystemPreview,
    monitoredSystemPreviewError,
    monitoredSystemPreviewErrorTitle,
    previewing,
    saveCurrentForm,
    saving,
    testCurrentForm,
    testSavedConnection,
    testing,
    updateForm,
  };
}

export type VMwareSettingsPanelState = ReturnType<typeof useVMwareSettingsPanelState>;

export default useVMwareSettingsPanelState;
