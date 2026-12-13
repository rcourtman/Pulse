import { batch, createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';
import { unwrap } from 'solid-js/store';
import { getOrgID } from '@/utils/apiClient';
import { eventBus } from '@/stores/events';
import { logger } from '@/utils/logger';
import type { MonitoredSystemLedgerPreviewResponse } from '@/api/monitoredSystemLedger';
import { apiErrorStatus } from '@/api/responseUtils';
import type { MonitoredSystemImpactPreviewUnavailableState } from '@/utils/monitoredSystemPresentation';

interface PlatformReaderSnapshot {
  org: string;
  user: string | undefined;
  allowed: boolean;
  controller: AbortController;
}

export function createPlatformConnectionPanelCore<TConnection extends { id: string }, TForm>(opts: {
  canLoad?: () => boolean;
  currentUser?: () => string | undefined;
  createEmptyFormState: () => TForm;
  clearFeedback: () => void;
  listConnections: (requestOpts: {
    expectedOrgID: string;
    signal: AbortSignal;
    retry: boolean;
  }) => Promise<TConnection[]>;
  getErrorMessage: (error: unknown, fallback: string) => string;
  platformName: string;
  logPrefix: string;
  disabledFallback: string;
}) {
  const [connections, setConnections] = createSignal<TConnection[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [loadingError, setLoadingError] = createSignal<string | null>(null);
  const [featureDisabled, setFeatureDisabled] = createSignal(false);
  const [featureDisabledMessage, setFeatureDisabledMessage] = createSignal('');
  const [dialogOpen, setDialogOpen] = createSignal(false);
  const [deleteDialogOpen, setDeleteDialogOpen] = createSignal(false);
  const [editingConnectionId, setEditingConnectionId] = createSignal<string | null>(null);
  const [pendingDeleteConnection, setPendingDeleteConnection] = createSignal<TConnection | null>(
    null,
  );
  const [form, setForm] = createSignal<TForm>(opts.createEmptyFormState());
  const [saving, setSaving] = createSignal(false);
  const [testing, setTesting] = createSignal(false);
  const [deleting, setDeleting] = createSignal(false);
  const [previewing, setPreviewing] = createSignal(false);
  const [monitoredSystemPreview, setMonitoredSystemPreview] =
    createSignal<MonitoredSystemLedgerPreviewResponse | null>(null);
  const [monitoredSystemPreviewUnavailableState, setMonitoredSystemPreviewUnavailableState] =
    createSignal<MonitoredSystemImpactPreviewUnavailableState | null>(null);
  const [monitoredSystemPreviewGenericError, setMonitoredSystemPreviewGenericError] = createSignal<
    string | null
  >(null);
  const monitoredSystemPreviewErrorTitle = createMemo(
    () => monitoredSystemPreviewUnavailableState()?.title ?? null,
  );
  const monitoredSystemPreviewError = createMemo(
    () => monitoredSystemPreviewUnavailableState()?.message ?? monitoredSystemPreviewGenericError(),
  );
  const editingConnection = createMemo(
    () => connections().find((connection) => connection.id === editingConnectionId()) ?? null,
  );

  const accessAllowed = () => opts.canLoad?.() ?? true;
  const currentOrg = () => getOrgID() || 'default';
  const snapshot = (): PlatformReaderSnapshot => ({
    org: currentOrg(),
    user: opts.currentUser?.(),
    allowed: accessAllowed(),
    controller: new AbortController(),
  });
  const [reader, setReader] = createSignal<PlatformReaderSnapshot>(snapshot());
  const [accessRejected, setAccessRejected] = createSignal(false);
  let disposed = false;
  let readController: AbortController | undefined;
  let dialogVersion = 0;

  const isCurrentReader = (accepted = reader()) =>
    !disposed &&
    accepted === reader() &&
    !accepted.controller.signal.aborted &&
    accepted.org === currentOrg() &&
    accepted.user === opts.currentUser?.() &&
    accepted.allowed === accessAllowed();

  const requestOptions = (accepted = reader(), signal = accepted.controller.signal) => ({
    expectedOrgID: accepted.org,
    signal,
    retry: false,
  });

  const busy = () => saving() || testing() || deleting() || previewing();
  const isCurrentConnection = (connection: TConnection) =>
    connections().some((current) => unwrap(current) === unwrap(connection));

  const clearPreview = () => {
    setMonitoredSystemPreview(null);
    setMonitoredSystemPreviewUnavailableState(null);
    setMonitoredSystemPreviewGenericError(null);
  };

  const resetDialogState = () => {
    dialogVersion += 1;
    setDialogOpen(false);
    setEditingConnectionId(null);
    setForm(() => opts.createEmptyFormState());
    opts.clearFeedback();
    clearPreview();
  };

  const resetDeleteDialogState = () => {
    setDeleteDialogOpen(false);
    setPendingDeleteConnection(null);
  };

  const resetReader = (reload = true) => {
    reader().controller.abort();
    readController?.abort();
    readController = undefined;
    batch(() => {
      setReader(snapshot());
      resetDialogState();
      resetDeleteDialogState();
      setConnections([]);
      setLoadingError(null);
      setFeatureDisabled(false);
      setFeatureDisabledMessage('');
      setAccessRejected(false);
      setSaving(false);
      setTesting(false);
      setDeleting(false);
      setPreviewing(false);
      setLoading(false);
    });
    if (!disposed && reload) void loadConnections();
  };

  const ensureReader = () => {
    if (isCurrentReader()) return true;
    if (!disposed) resetReader();
    return false;
  };

  const canAct = () =>
    ensureReader() && accessAllowed() && !accessRejected() && !featureDisabled() && !busy();

  const withdrawOnDenial = (error: unknown) => {
    if (![401, 403].includes(apiErrorStatus(error) ?? 0)) return false;
    resetReader(false);
    setAccessRejected(true);
    setLoadingError(
      `${opts.platformName} settings access could not be verified. Reload before making changes.`,
    );
    return true;
  };

  const loadConnections = async () => {
    if (!ensureReader() || !accessAllowed() || readController || busy()) return;
    const accepted = reader();
    const controller = new AbortController();
    readController = controller;
    const isCurrent = () => isCurrentReader(accepted) && readController === controller;
    batch(() => {
      setLoading(true);
      setLoadingError(null);
    });
    try {
      const nextConnections = await opts.listConnections(
        requestOptions(accepted, controller.signal),
      );
      if (!isCurrent()) return;
      batch(() => {
        setConnections(nextConnections);
        if (
          editingConnectionId() &&
          !nextConnections.some((connection) => connection.id === editingConnectionId())
        )
          resetDialogState();
        if (
          pendingDeleteConnection() &&
          !nextConnections.some((connection) => connection.id === pendingDeleteConnection()?.id)
        )
          resetDeleteDialogState();
        setAccessRejected(false);
        setFeatureDisabled(false);
        setFeatureDisabledMessage('');
      });
    } catch (error) {
      if (!isCurrent()) return;
      if (withdrawOnDenial(error)) return;
      batch(() => {
        setConnections([]);
        resetDialogState();
        resetDeleteDialogState();
      });
      if (apiErrorStatus(error) === 404) {
        setFeatureDisabled(true);
        setFeatureDisabledMessage(opts.getErrorMessage(error, opts.disabledFallback));
        return;
      }
      setLoadingError(
        opts.getErrorMessage(error, `Failed to load ${opts.platformName} connections`),
      );
      logger.error(`${opts.logPrefix} Failed to load connections`, error);
    } finally {
      if (isCurrent()) {
        readController = undefined;
        setLoading(false);
      }
    }
  };

  createEffect(
    on([accessAllowed, () => opts.currentUser?.()], (current, previous) => {
      if (!previous || current.some((value, index) => value !== previous[index])) resetReader();
    }),
  );
  const unsubscribeOrg = eventBus.on('org_switched', () => {
    if (!isCurrentReader()) resetReader();
  });
  onCleanup(() => {
    disposed = true;
    unsubscribeOrg();
    resetReader(false);
  });

  return {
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
    monitoredSystemPreviewUnavailableState,
    setMonitoredSystemPreviewUnavailableState,
    monitoredSystemPreviewGenericError,
    setMonitoredSystemPreviewGenericError,
    monitoredSystemPreviewErrorTitle,
    monitoredSystemPreviewError,
    editingConnection,
    reader,
    getDialogVersion: () => dialogVersion,
    bumpDialogVersion: () => {
      dialogVersion += 1;
    },
    canEditDraft: () => ensureReader() && accessAllowed() && !accessRejected(),
    isCurrentReader,
    requestOptions,
    isCurrentConnection,
    clearPreview,
    resetDialogState,
    resetDeleteDialogState,
    canAct,
    withdrawOnDenial,
    loadConnections,
  };
}
