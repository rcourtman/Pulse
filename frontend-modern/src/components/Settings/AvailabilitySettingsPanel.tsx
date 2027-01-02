import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  Show,
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  onMount,
  type Component,
} from 'solid-js';
import type { Resource } from '@/types/resource';
import { isAgentlessAvailabilityResource } from '@/features/standalone/standalonePageModel';
import { useLocation, useNavigate } from '@solidjs/router';
import { INFRASTRUCTURE_MAP_PATH } from '@/routing/resourceLinks';
import { getAvailabilityTargetAddLabel, isNetworkGearKind } from '@/utils/availabilityTargetKinds';
import { isFeatureAvailable } from '@/utils/featureReleases';
import Plus from 'lucide-solid/icons/plus';
import RotateCw from 'lucide-solid/icons/rotate-cw';
import Activity from 'lucide-solid/icons/activity';
import X from 'lucide-solid/icons/x';
import { Button } from '@/components/shared/Button';
import { EmptyState } from '@/components/shared/EmptyState';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { Dialog } from '@/components/shared/Dialog';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { PlatformWindowedList } from '@/features/platformPage/PlatformWindowedList';
import { useResources } from '@/hooks/useResources';
import { buildProbeAgentOptions } from '@/utils/availabilityProbeAgents';
import {
  AvailabilityTargetsAPI,
  type AvailabilityTarget,
  type AvailabilityTargetKind,
} from '@/api/availabilityTargets';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { getOrgID } from '@/utils/apiClient';
import { normalizeOrgScope } from '@/utils/orgScope';
import { AvailabilityTargetSlot } from './ConnectionEditor/CredentialSlots/AvailabilityTargetSlot';
import {
  buildAvailabilitySettingsPath,
  buildAvailabilityTargetAddPath,
  getAvailabilityTargetAddKind,
  getAvailabilityTargetAddPrefill,
  getAvailabilityTargetAddressLabel,
  getAvailabilityTargetKindLabel,
  getAvailabilityTargetMethodLabel,
  getAvailabilityTargetProbeSourceLabel,
  getAvailabilityTargetStatusClass,
  getAvailabilityTargetStatusLabel,
  getAvailabilityTargetStatusTitle,
  getAvailabilityTargetsSummary,
  getAvailabilityTestDescription,
  type AvailabilityTargetAddPrefill,
  shouldOpenAvailabilityTargetAddDialog,
} from './availabilitySettingsModel';

type AvailabilityDialogState =
  | {
      mode: 'add';
      initialTargetKind?: AvailabilityTargetKind;
      prefill: AvailabilityTargetAddPrefill;
    }
  | { mode: 'edit'; target: AvailabilityTarget }
  | null;

const sortTargets = (targets: readonly AvailabilityTarget[]): AvailabilityTarget[] =>
  [...targets].sort((left, right) => left.name.localeCompare(right.name));

const AvailabilitySettingsContent: Component = () => {
  const now = useRelativeTimeNow();
  const location = useLocation();
  const navigate = useNavigate();
  const { resources } = useResources();
  const probeAgentOptions = createMemo(() => buildProbeAgentOptions(resources()));
  // The Machines availability tab reads these same resources, so the counts and
  // colours here come from the same status logic when they are loaded.
  const availabilityResourceByTargetId = createMemo(() => {
    const byId = new Map<string, Resource>();
    for (const resource of resources()) {
      if (!isAgentlessAvailabilityResource(resource)) continue;
      const targetId = resource.availability?.targetId;
      if (targetId) byId.set(targetId, resource);
    }
    return byId;
  });
  const resourceForTarget = (target: AvailabilityTarget) =>
    availabilityResourceByTargetId().get(target.id);
  const [targets, setTargets] = createSignal<AvailabilityTarget[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [dialog, setDialog] = createSignal<AvailabilityDialogState>(null);
  // The list is behind the open dialog, so an action that fails there says so there.
  const [dialogError, setDialogError] = createSignal<string | null>(null);
  const [pendingActionId, setPendingActionId] = createSignal<string | null>(null);
  const [testingTargetId, setTestingTargetId] = createSignal<string | null>(null);
  const [deleteConfirmingId, setDeleteConfirmingId] = createSignal<string | null>(null);
  const sortedTargets = createMemo(() => sortTargets(targets()));

  const loadTargets = async () => {
    setLoading(true);
    setError(null);
    try {
      setTargets(await AvailabilityTargetsAPI.list());
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load availability checks.');
    } finally {
      setLoading(false);
    }
  };

  const showActionError = (target: AvailabilityTarget, message: string) => {
    const current = dialog();
    if (current?.mode === 'edit' && current.target.id === target.id) setDialogError(message);
    else setError(message);
  };

  const openAddDialog = (targetKind: AvailabilityTargetKind = 'service') => {
    setDeleteConfirmingId(null);
    navigate(buildAvailabilityTargetAddPath(targetKind), { scroll: false });
  };

  const closeDialog = (replace = false) => {
    const current = dialog();
    setDialog(null);
    setDialogError(null);
    setDeleteConfirmingId(null);
    // The map sent the owner here to add one thing. Saved or not, that is
    // where they were, and where what they added is drawn.
    if (
      current?.mode === 'add' &&
      current.prefill.from === 'map' &&
      isFeatureAvailable('infrastructureMap') &&
      // Only while this page is still the one they are on: a save that lands
      // after they have gone elsewhere must not pull them back.
      location.pathname.replace(/\/+$/, '') === buildAvailabilitySettingsPath()
    ) {
      navigate(INFRASTRUCTURE_MAP_PATH, { replace: true });
      return;
    }
    if (location.pathname === buildAvailabilitySettingsPath() && location.search) {
      navigate(buildAvailabilitySettingsPath(), { replace, scroll: false });
    }
  };

  const handleSaved = () => {
    void loadTargets();
    closeDialog(true);
  };

  const toggleTarget = async (target: AvailabilityTarget) => {
    setPendingActionId(target.id);
    setError(null);
    setDialogError(null);
    try {
      await AvailabilityTargetsAPI.update(target.id, { enabled: !target.enabled });
      await loadTargets();
      const currentDialog = dialog();
      if (currentDialog?.mode === 'edit' && currentDialog.target.id === target.id) {
        const updated = targets().find((item) => item.id === target.id);
        if (updated) setDialog({ mode: 'edit', target: updated });
      }
    } catch (err) {
      showActionError(
        target,
        err instanceof Error ? err.message : 'Failed to update availability check.',
      );
    } finally {
      setPendingActionId(null);
    }
  };

  const testTarget = async (target: AvailabilityTarget) => {
    setPendingActionId(target.id);
    setTestingTargetId(target.id);
    setError(null);
    try {
      const result = await AvailabilityTargetsAPI.testSaved(target.id);
      const message = `${target.name}: ${getAvailabilityTestDescription(result, target.protocol)}`;
      if (result.outcome === 'indeterminate') notificationStore.warning(message);
      else if (result.success) notificationStore.success(message);
      else notificationStore.error(message);
      await loadTargets();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Availability test failed.');
    } finally {
      setPendingActionId(null);
      setTestingTargetId(null);
    }
  };

  const requestRemoveTarget = async (target: AvailabilityTarget) => {
    if (deleteConfirmingId() !== target.id) {
      setDeleteConfirmingId(target.id);
      return;
    }

    setPendingActionId(target.id);
    setError(null);
    setDialogError(null);
    try {
      await AvailabilityTargetsAPI.remove(target.id);
      await loadTargets();
      closeDialog(true);
    } catch (err) {
      showActionError(
        target,
        err instanceof Error ? err.message : 'Failed to remove availability check.',
      );
    } finally {
      setPendingActionId(null);
    }
  };

  createEffect(() => {
    if (shouldOpenAvailabilityTargetAddDialog(location.pathname, location.search)) {
      setDialog({
        mode: 'add',
        initialTargetKind: getAvailabilityTargetAddKind(location.pathname, location.search),
        prefill: getAvailabilityTargetAddPrefill(location.pathname, location.search),
      });
      return;
    }

    const current = dialog();
    if (current?.mode === 'add') {
      setDialog(null);
    }
  });

  onMount(() => {
    void loadTargets();
  });

  const dialogTitle = createMemo(() => {
    const current = dialog();
    if (current?.mode === 'edit') return `Manage ${current.target.name}`;
    return getAvailabilityTargetAddLabel(current?.initialTargetKind);
  });

  const dialogDescription = createMemo(() => {
    const current = dialog();
    if (current?.mode === 'edit') {
      return `${getAvailabilityTargetMethodLabel(current.target)} · ${getAvailabilityTargetAddressLabel(current.target)}`;
    }
    if (current?.mode === 'add' && current.initialTargetKind === 'machine') {
      return 'Use reachability checks for servers, desktops, laptops, and other computers that do not run Pulse Agent.';
    }
    if (
      current?.mode === 'add' &&
      isNetworkGearKind(current.initialTargetKind) &&
      isFeatureAvailable('infrastructureMap')
    ) {
      return 'Pulse cannot see network gear by itself. A check gives it a live status and draws it on the map as the device it is.';
    }
    return 'Use ICMP ping, TCP port, or HTTP checks for devices and services that cannot run Pulse Agent.';
  });

  return (
    <div class="space-y-6">
      <SettingsPanel title="Availability checks" noPadding>
        <div class="border-b border-border bg-surface px-4 py-3">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="min-w-0">
              <div class="text-sm font-semibold text-base-content">
                {targets().length === 0 && (loading() || error())
                  ? 'Availability checks'
                  : getAvailabilityTargetsSummary(targets(), resourceForTarget, now())}
              </div>
              <p class="mt-1 text-xs leading-5 text-muted">
                Monitor endpoint-only devices and services with ICMP, TCP, and HTTP probes.
              </p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                size="mdCompact"
                class="min-h-11 gap-2 sm:min-h-9"
                onClick={() => void loadTargets()}
                disabled={loading()}
              >
                <RotateCw class={`h-4 w-4 ${loading() ? 'animate-spin' : ''}`} />
                Refresh
              </Button>
              <Button
                type="button"
                variant="primary"
                size="mdCompact"
                class="min-h-11 gap-2 sm:min-h-9"
                onClick={() => openAddDialog('service')}
              >
                <Plus class="h-4 w-4" />
                Add service/device check
              </Button>
            </div>
          </div>
        </div>

        <div class="divide-y divide-border">
          <Show when={loading() && targets().length === 0}>
            <div class="p-4 text-sm text-muted">Loading availability checks...</div>
          </Show>

          <Show when={error()}>
            {(message) => (
              <div
                role="alert"
                class="border-b border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200"
              >
                {message()}
              </div>
            )}
          </Show>

          <Show
            when={sortedTargets().length > 0}
            fallback={
              <Show when={!loading() && !error()}>
                <EmptyState
                  variant="panel"
                  icon={<Activity class="h-5 w-5" />}
                  title="No availability checks yet"
                  description="Add a ping, TCP port, MQTT broker, ESPHome device, HTTP health check, or another endpoint that only needs reachability monitoring."
                  actions={
                    <Button
                      type="button"
                      variant="primary"
                      size="mdCompact"
                      class="min-h-9! gap-2"
                      onClick={() => openAddDialog('service')}
                    >
                      <Plus class="h-4 w-4" />
                      Add service/device check
                    </Button>
                  }
                />
              </Show>
            }
          >
            <PlatformWindowedList
              items={sortedTargets}
              estimatedItemHeight={92}
              enableThreshold={24}
              windowSize={32}
            >
              {(target) => {
                const pending = () => pendingActionId() === target.id;
                const testing = () => testingTargetId() === target.id;
                return (
                  <div class="grid gap-3 px-4 py-4 md:grid-cols-[minmax(0,1fr)_auto] md:items-center">
                    <div class="min-w-0 space-y-2">
                      <div class="flex flex-wrap items-center gap-2">
                        <div class="truncate text-sm font-semibold text-base-content">
                          {target.name}
                        </div>
                        <span
                          class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${getAvailabilityTargetStatusClass(target, resourceForTarget(target), now())}`}
                          title={getAvailabilityTargetStatusTitle(
                            target,
                            resourceForTarget(target),
                            now(),
                          )}
                        >
                          {getAvailabilityTargetStatusLabel(
                            target,
                            resourceForTarget(target),
                            now(),
                          )}
                        </span>
                        <Show
                          when={getAvailabilityTargetProbeSourceLabel(target, probeAgentOptions())}
                        >
                          {(sourceLabel) => (
                            <MetadataBadge
                              tone="muted"
                              size="xs"
                              appearance="outline"
                              data-availability-probe-source={target.status?.probeAgentId}
                            >
                              {sourceLabel()}
                            </MetadataBadge>
                          )}
                        </Show>
                      </div>
                      <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
                        <span>{getAvailabilityTargetKindLabel(target)}</span>
                        <span aria-hidden="true">·</span>
                        <span>{getAvailabilityTargetMethodLabel(target)}</span>
                        <span aria-hidden="true">·</span>
                        <span class="break-all">{getAvailabilityTargetAddressLabel(target)}</span>
                      </div>
                    </div>
                    <div class="flex flex-wrap items-center gap-2 md:justify-end">
                      <Show when={target.protocol !== 'push'}>
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          class="min-h-11 sm:min-h-8"
                          onClick={() => void testTarget(target)}
                          disabled={pending()}
                          aria-label={`Test ${target.name}`}
                        >
                          {testing() ? 'Testing…' : 'Test'}
                        </Button>
                      </Show>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        class="min-h-11 sm:min-h-8"
                        onClick={() => void toggleTarget(target)}
                        disabled={pending()}
                        aria-label={`${target.enabled ? 'Pause' : 'Resume'} ${target.name}`}
                      >
                        {target.enabled ? 'Pause' : 'Resume'}
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        class="min-h-11 sm:min-h-8"
                        onClick={() => {
                          setDeleteConfirmingId(null);
                          setDialog({ mode: 'edit', target });
                        }}
                        aria-label={`Manage ${target.name}`}
                      >
                        Manage
                      </Button>
                    </div>
                  </div>
                );
              }}
            </PlatformWindowedList>
          </Show>
        </div>
      </SettingsPanel>

      <Show when={dialog()}>
        {(dialogAccessor) => {
          // Which check the dialog is for is fixed while it is open. Its saved
          // state is not: Pause and Resume replace the target.
          const current = dialogAccessor();
          const editingTarget = () => {
            const state = dialogAccessor();
            return state.mode === 'edit' ? state.target : null;
          };
          const isDialogTargetPending = () =>
            Boolean(editingTarget()) && pendingActionId() === editingTarget()?.id;
          return (
            <Dialog
              isOpen={true}
              onClose={() => closeDialog(true)}
              ariaLabel={dialogTitle()}
              panelClass="max-w-4xl"
            >
              <div class="flex h-full min-h-0 flex-col">
                <div class="flex items-start justify-between gap-4 border-b border-border bg-surface-alt px-4 py-4 sm:px-6">
                  <div class="min-w-0 space-y-1 wrap-anywhere">
                    <h2 class="text-base font-semibold text-base-content">{dialogTitle()}</h2>
                    <p class="text-sm text-muted">{dialogDescription()}</p>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="iconMd"
                    onClick={() => closeDialog(true)}
                    aria-label="Close availability check dialog"
                  >
                    <X class="h-4 w-4" />
                  </Button>
                </div>
                <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
                  <AvailabilityTargetSlot
                    editingTargetId={editingTarget()?.id}
                    initialTargetKind={
                      current.mode === 'add' ? current.initialTargetKind : undefined
                    }
                    initialName={current.mode === 'add' ? current.prefill.name : undefined}
                    initialAddress={current.mode === 'add' ? current.prefill.address : undefined}
                    onCancel={() => closeDialog(true)}
                    onSaved={handleSaved}
                    onToggleEnabled={
                      editingTarget() ? () => void toggleTarget(editingTarget()!) : undefined
                    }
                    togglePending={isDialogTargetPending()}
                    connectionEnabled={editingTarget()?.enabled}
                    onDelete={
                      editingTarget() ? () => void requestRemoveTarget(editingTarget()!) : undefined
                    }
                    deletePending={isDialogTargetPending()}
                    deleteConfirming={
                      Boolean(editingTarget()) && deleteConfirmingId() === editingTarget()?.id
                    }
                    deleteError={dialogError()}
                  />
                </div>
              </div>
            </Dialog>
          );
        }}
      </Show>
    </div>
  );
};

// Checks belong to one organization. A new selection starts over, so the last
// one's checks, and a reply still on its way for them, cannot stay on the page.
export const AvailabilitySettingsPanel: Component = () => {
  const [organization, setOrganization] = createSignal(normalizeOrgScope(getOrgID()));
  onCleanup(eventBus.on('org_switched', (orgID) => setOrganization(normalizeOrgScope(orgID))));
  return (
    <Show keyed when={organization()}>
      <AvailabilitySettingsContent />
    </Show>
  );
};
