import { batch, createSignal } from 'solid-js';
import { notificationStore } from '@/stores/notifications';
import { logger } from '@/utils/logger';
import { createPlatformConnectionPanelCore } from './platformSettingsReader';
import { apiErrorCode, apiErrorDetailField, apiErrorStatus } from '@/api/responseUtils';
import {
  TrueNASAPI,
  isRedactedTrueNASSecret,
  type TrueNASConnection,
  type TrueNASConnectionInput,
} from '@/api/truenas';
import { buildMonitoredSystemImpactPreviewUnavailableState } from '@/utils/monitoredSystemPresentation';

type TrueNASAuthMode = 'apiKey' | 'userpass';

type TrueNASConnectionFeedback =
  | { kind: 'passed' }
  | { kind: 'unconfirmed' }
  | { kind: 'failed'; detail: string }
  | { kind: 'destination-refused' };

interface TrueNASConnectionFormState {
  name: string;
  host: string;
  port: string;
  pollIntervalSeconds: string;
  authMode: TrueNASAuthMode;
  apiKey: string;
  username: string;
  password: string;
  useHttps: boolean;
  insecureSkipVerify: boolean;
  fingerprint: string;
  enabled: boolean;
  monitorDatasets: boolean;
  monitorPools: boolean;
  monitorReplication: boolean;
  hasStoredApiKey: boolean;
  hasStoredPassword: boolean;
}

const REDACTED_SECRET = '********';

const createEmptyFormState = (): TrueNASConnectionFormState => ({
  name: '',
  host: '',
  port: '',
  pollIntervalSeconds: '60',
  authMode: 'apiKey',
  apiKey: '',
  username: '',
  password: '',
  useHttps: true,
  insecureSkipVerify: false,
  fingerprint: '',
  enabled: true,
  monitorDatasets: true,
  monitorPools: true,
  monitorReplication: true,
  hasStoredApiKey: false,
  hasStoredPassword: false,
});

const buildFormStateFromConnection = (
  connection: TrueNASConnection,
): TrueNASConnectionFormState => {
  const hasStoredAPIKey = isRedactedTrueNASSecret(connection.apiKey);
  const hasStoredPassword = isRedactedTrueNASSecret(connection.password);
  const authMode: TrueNASAuthMode =
    hasStoredAPIKey || Boolean((connection.apiKey || '').trim()) ? 'apiKey' : 'userpass';

  return {
    name: connection.name || '',
    host: connection.host || '',
    port: connection.port ? String(connection.port) : '',
    pollIntervalSeconds: String(connection.pollIntervalSeconds ?? 60),
    authMode,
    apiKey: '',
    username: connection.username || '',
    password: '',
    useHttps: connection.useHttps,
    insecureSkipVerify: connection.insecureSkipVerify,
    fingerprint: connection.fingerprint || '',
    enabled: connection.enabled,
    monitorDatasets: connection.monitorDatasets,
    monitorPools: connection.monitorPools,
    monitorReplication: connection.monitorReplication,
    hasStoredApiKey: hasStoredAPIKey,
    hasStoredPassword: hasStoredPassword,
  };
};

const parseOptionalPort = (value: string): number | undefined => {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const parsed = Number(trimmed);
  if (!Number.isInteger(parsed) || parsed < 1 || parsed > 65535) {
    throw new Error('Port must be a whole number between 1 and 65535');
  }
  return parsed;
};

const parsePollIntervalSeconds = (value: string): number => {
  const trimmed = value.trim();
  if (!trimmed) return 60;
  const parsed = Number(trimmed);
  if (!Number.isInteger(parsed) || parsed < 1 || parsed > 3600) {
    throw new Error('Poll interval must be a whole number between 1 and 3600 seconds');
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

// Connection tests fail with a generic top-level message ("Failed to connect
// to TrueNAS") while the actionable cause — e.g. the exact x509 verification
// error — rides in details.error. Prefer it so users can tell an untrusted CA
// from a hostname mismatch instead of reaching for Skip TLS Verification
// (#1602). Mirrors getVMwareErrorMessage.
const getTrueNASErrorMessage = (error: unknown, fallback: string): string =>
  apiErrorDetailField(error, 'error') ?? getErrorMessage(error, fallback);

const isDestinationRefusal = (error: unknown) =>
  apiErrorStatus(error) === 403 && apiErrorCode(error) === 'destination_not_allowed';

const monitoredSystemImpactPreviewUnavailableStateFromError = (error: unknown) => {
  return buildMonitoredSystemImpactPreviewUnavailableState({
    code: apiErrorCode(error),
    reason: apiErrorDetailField(error, 'reason'),
  });
};

// Mirrors resolveEndpoint in internal/truenas/client.go: a scheme in the host
// wins over the checkbox, and without a port Pulse connects over HTTPS.
export const usesUnencryptedTrueNASConnection = (
  form: Pick<TrueNASConnectionFormState, 'host' | 'port' | 'useHttps'>,
): boolean => {
  if (!form.port.trim()) return false;
  const scheme = /^([a-z]+):\/\//i.exec(form.host.trim())?.[1]?.toLowerCase();
  return scheme ? scheme === 'http' : !form.useHttps;
};

const buildConnectionInput = (form: TrueNASConnectionFormState): TrueNASConnectionInput => {
  const port = parseOptionalPort(form.port);
  const pollIntervalSeconds = parsePollIntervalSeconds(form.pollIntervalSeconds);
  const name = form.name.trim();
  const host = form.host.trim();
  const fingerprint = form.fingerprint.trim();
  const username = form.username.trim();

  if (!host) {
    throw new Error('Enter the TrueNAS host name or IP address.');
  }
  if (form.authMode === 'apiKey' && !username) {
    throw new Error('Enter the TrueNAS user that owns this API key.');
  }

  const input: TrueNASConnectionInput = {
    ...(name ? { name } : {}),
    host,
    ...(port !== undefined ? { port } : {}),
    pollIntervalSeconds,
    useHttps: form.useHttps,
    insecureSkipVerify: form.insecureSkipVerify,
    // Empty is meaningful when editing: it explicitly clears a previously
    // pinned certificate fingerprint. Omitting the field makes the backend's
    // merge preserve the stored value (#1631).
    fingerprint,
    enabled: form.enabled,
    monitorDatasets: form.monitorDatasets,
    monitorPools: form.monitorPools,
    monitorReplication: form.monitorReplication,
  };

  if (form.authMode === 'apiKey') {
    input.apiKey = form.apiKey.trim() || (form.hasStoredApiKey ? REDACTED_SECRET : '');
    input.username = username;
    input.password = '';
    if (!input.apiKey) throw new Error('Enter the TrueNAS API key.');
  } else {
    input.apiKey = '';
    input.username = username;
    input.password = form.password.trim() || (form.hasStoredPassword ? REDACTED_SECRET : '');
    if (!username || !input.password) throw new Error('Enter the TrueNAS username and password.');
  }

  return input;
};

// `canLoad` gates the reader lifetime: /api/truenas/connections is RequireAdmin and
// this hook is constructed for every settings tab, so a non-admin session would
// otherwise 403 on any settings page. Defaults to enabled for callers (tests,
// stories) that have no capability to hand it.
export function useTrueNASSettingsPanelState({
  canLoad,
  currentUser,
}: {
  canLoad?: () => boolean;
  currentUser?: () => string | undefined;
} = {}) {
  const [connectionFeedback, setConnectionFeedback] =
    createSignal<TrueNASConnectionFeedback | null>(null);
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
  } = createPlatformConnectionPanelCore<TrueNASConnection, TrueNASConnectionFormState>({
    canLoad,
    currentUser,
    createEmptyFormState,
    clearFeedback: () => setConnectionFeedback(null),
    listConnections: (reqOpts) => TrueNASAPI.listConnections(reqOpts),
    getErrorMessage,
    platformName: 'TrueNAS',
    logPrefix: '[TrueNAS Settings]',
    disabledFallback: 'TrueNAS integration has been explicitly disabled',
  });

  const openCreateDialog = () => {
    if (!canAct()) return;
    batch(() => {
      resetDialogState();
      resetDeleteDialogState();
      setDialogOpen(true);
    });
  };
  const openEditDialog = (connection: TrueNASConnection) => {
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
  const openDeleteDialog = (connection: TrueNASConnection) => {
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
  const updateForm = (patch: Partial<TrueNASConnectionFormState>) => {
    if (!canEditDraft() || !dialogOpen() || saving()) return;
    bumpDialogVersion();
    batch(() => {
      setConnectionFeedback(null);
      clearPreview();
      setForm((current) => ({ ...current, ...patch }));
    });
  };
  const handleActionError = (error: unknown, fallback: string, log: string) => {
    if (withdrawOnDenial(error)) {
      notificationStore.error(loadingError()!);
      return;
    }
    notificationStore.error(getTrueNASErrorMessage(error, fallback));
    logger.error(log, error);
  };

  const testCurrentForm = async () => {
    if (!canAct() || !dialogOpen()) return false;
    const accepted = reader();
    const version = getDialogVersion();
    const isCurrent = () => isCurrentReader(accepted) && version === getDialogVersion();
    batch(() => {
      setTesting(true);
      setConnectionFeedback(null);
    });
    try {
      const payload = buildConnectionInput(form());
      const id = editingConnectionId();
      const reply = id
        ? await TrueNASAPI.testSavedConnection(id, payload, requestOptions(accepted))
        : await TrueNASAPI.testConnection(payload, requestOptions(accepted));
      if (!isCurrent()) return false;
      setConnectionFeedback(reply.success ? { kind: 'passed' } : { kind: 'unconfirmed' });
      return reply.success;
    } catch (error) {
      if (!isCurrentReader(accepted)) return false;
      // A refused address belongs to this draft. An actual access denial
      // belongs to the reader and still withdraws it after a draft edit.
      if (isDestinationRefusal(error)) {
        if (isCurrent()) setConnectionFeedback({ kind: 'destination-refused' });
        return false;
      }
      if (withdrawOnDenial(error)) notificationStore.error(loadingError()!);
      else if (isCurrent()) {
        setConnectionFeedback({
          kind: 'failed',
          detail: getTrueNASErrorMessage(error, 'Pulse could not complete this test.'),
        });
        logger.error('[TrueNAS Settings] Connection test failed', error);
      }
      return false;
    } finally {
      if (isCurrentReader(accepted)) setTesting(false);
    }
  };

  const testSavedConnection = async (connection: TrueNASConnection) => {
    if (!canAct() || !isCurrentConnection(connection)) return;
    const accepted = reader();
    setTesting(true);
    try {
      await TrueNASAPI.testSavedConnection(connection.id, undefined, requestOptions(accepted));
      if (!isCurrentReader(accepted)) return;
      notificationStore.success(
        `TrueNAS connection successful for ${connection.name || connection.host}`,
      );
    } catch (error) {
      if (isCurrentReader(accepted))
        handleActionError(
          error,
          'TrueNAS connection failed',
          '[TrueNAS Settings] Saved connection test failed',
        );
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
      clearPreview();
    });
    try {
      const payload = buildConnectionInput(form());
      const preview = editingConnectionId()
        ? await TrueNASAPI.previewSavedConnection(
            editingConnectionId()!,
            payload,
            requestOptions(accepted),
          )
        : await TrueNASAPI.previewConnection(payload, requestOptions(accepted));
      if (!isCurrent()) return null;
      setMonitoredSystemPreview(preview);
      return preview;
    } catch (error) {
      // An obsolete reader cannot withdraw its replacement; an obsolete draft
      // on the same reader still must withdraw on lost access.
      if (!isCurrentReader(accepted)) return null;
      if (withdrawOnDenial(error)) {
        notificationStore.error(loadingError()!);
        return null;
      }
      if (!isCurrent()) return null;
      const unavailableState = monitoredSystemImpactPreviewUnavailableStateFromError(error);
      if (unavailableState) setMonitoredSystemPreviewUnavailableState(unavailableState);
      else
        setMonitoredSystemPreviewGenericError(
          getTrueNASErrorMessage(error, 'Could not preview monitored-system impact'),
        );
      logger.error('[TrueNAS Settings] Preview failed', error);
      return null;
    } finally {
      if (isCurrentReader(accepted)) setPreviewing(false);
    }
  };

  const saveCurrentForm = async () => {
    if (!canAct() || !dialogOpen()) return;
    const accepted = reader();
    const version = getDialogVersion();
    batch(() => {
      setSaving(true);
      if (connectionFeedback()?.kind === 'destination-refused') setConnectionFeedback(null);
    });
    try {
      const payload = buildConnectionInput(form());
      if (editingConnectionId()) {
        await TrueNASAPI.updateConnection(
          editingConnectionId()!,
          payload,
          requestOptions(accepted),
        );
      } else {
        await TrueNASAPI.createConnection(payload, requestOptions(accepted));
      }
      if (!isCurrentReader(accepted)) return;
      notificationStore.success(
        editingConnectionId() ? 'TrueNAS connection updated' : 'TrueNAS connection added',
      );
      batch(resetDialogState);
      setSaving(false);
      await loadConnections();
    } catch (error) {
      if (!isCurrentReader(accepted)) return;
      setMonitoredSystemPreviewUnavailableState(null);
      if (isDestinationRefusal(error)) {
        if (version === getDialogVersion()) setConnectionFeedback({ kind: 'destination-refused' });
        return;
      }
      handleActionError(
        error,
        'Failed to save TrueNAS connection',
        '[TrueNAS Settings] Save failed',
      );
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
      await TrueNASAPI.deleteConnection(connection.id, requestOptions(accepted));
      if (!isCurrentReader(accepted)) return;
      notificationStore.success(`Removed ${connection.name || connection.host}`);
      resetDeleteDialogState();
      setDeleting(false);
      await loadConnections();
    } catch (error) {
      if (isCurrentReader(accepted))
        handleActionError(
          error,
          'Failed to remove TrueNAS connection',
          '[TrueNAS Settings] Delete failed',
        );
    } finally {
      if (isCurrentReader(accepted)) setDeleting(false);
    }
  };

  return {
    closeDeleteDialog,
    closeDialog,
    connections,
    connectionFeedback,
    deleteDialogOpen,
    deletePendingConnection,
    deleting,
    dialogOpen,
    editingConnection,
    featureDisabled,
    featureDisabledMessage,
    form,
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

export type TrueNASSettingsPanelState = ReturnType<typeof useTrueNASSettingsPanelState>;

export default useTrueNASSettingsPanelState;
