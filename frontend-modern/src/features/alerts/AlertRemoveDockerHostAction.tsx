import { Show, createSignal, onCleanup } from 'solid-js';

import { MonitoringAPI } from '@/api/monitoring';
import { apiErrorStatus } from '@/api/responseUtils';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanManageDocker } from '@/stores/sessionSettingsCapabilities';
import type { Alert } from '@/types/api';
import { getOrgID } from '@/utils/apiClient';
import {
  getAlertOverviewCancelLabel,
  getAlertOverviewRemoveDockerHostDescription,
  getAlertOverviewRemoveDockerHostDone,
  getAlertOverviewRemoveDockerHostFailed,
  getAlertOverviewRemoveDockerHostLabel,
  getAlertOverviewRemoveDockerHostOnline,
  getAlertOverviewRemoveDockerHostTitle,
} from '@/utils/alertOverviewPresentation';

/** Closes the alert of a Docker host that is gone for good, listed or not. */
export function AlertRemoveDockerHostAction(props: { alert: Alert }) {
  const hostId = () => {
    const id = props.alert.metadata?.hostId;
    return props.alert.type === 'docker-host-offline' && typeof id === 'string' ? id.trim() : '';
  };
  const name = () => props.alert.resourceName || hostId();
  const [open, setOpen] = createSignal(false);
  const [removing, setRemoving] = createSignal(false);
  const [error, setError] = createSignal('');
  let scopeVersion = 0;
  let disposed = false;
  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    scopeVersion += 1;
    setOpen(false);
    setRemoving(false);
    setError('');
  });
  onCleanup(() => {
    disposed = true;
    scopeVersion += 1;
    unsubscribeOrgSwitched();
  });

  // A failure must stay readable, so the question can't be closed meanwhile.
  const close = () => {
    if (!removing()) setOpen(false);
  };

  const remove = async () => {
    if (removing() || disposed) return;
    const targetHostId = hostId();
    const targetName = name();
    const version = scopeVersion;
    const org = getOrgID() || 'default';
    const isCurrentScope = () =>
      !disposed && scopeVersion === version && (getOrgID() || 'default') === org;
    setRemoving(true);
    setError('');
    try {
      // Only a host Pulse does not list needs force, which would also remove
      // one that has just come back online.
      const response = await MonitoringAPI.deleteDockerRuntime(targetHostId);
      if (!isCurrentScope()) return;
      if (!response.success) {
        await MonitoringAPI.deleteDockerRuntime(targetHostId, { force: true });
        if (!isCurrentScope()) return;
      }
      setOpen(false);
      notificationStore.success(getAlertOverviewRemoveDockerHostDone(targetName));
    } catch (err) {
      if (!isCurrentScope()) return;
      // Pulse answers 410 when the host is reporting again.
      if (apiErrorStatus(err) === 410) {
        setError(getAlertOverviewRemoveDockerHostOnline(targetName));
      } else {
        setError(err instanceof Error ? err.message : getAlertOverviewRemoveDockerHostFailed());
      }
    } finally {
      if (isCurrentScope()) setRemoving(false);
    }
  };

  return (
    <Show when={hostId() && !presentationPolicyIsReadOnly() && sessionCanManageDocker()}>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setError('');
          setOpen(true);
        }}
      >
        {getAlertOverviewRemoveDockerHostLabel()}
      </Button>
      <Dialog
        isOpen={open()}
        onClose={close}
        panelClass="max-w-md"
        ariaLabel={getAlertOverviewRemoveDockerHostTitle(name())}
      >
        <div class="p-5">
          <h2 class="text-lg font-semibold text-base-content [overflow-wrap:anywhere]">
            {getAlertOverviewRemoveDockerHostTitle(name())}
          </h2>
          <Show when={name() !== hostId()}>
            <code class="block break-all text-sm text-muted" dir="ltr">
              {hostId()}
            </code>
          </Show>
          <p class="mt-1 text-sm text-muted">{getAlertOverviewRemoveDockerHostDescription()}</p>
          <Show when={error()}>
            <p role="alert" class="mt-3 text-sm text-red-700 dark:text-red-300">
              {error()}
            </p>
          </Show>
          <div class="mt-4 flex justify-end gap-2">
            <Button variant="ghost" size="sm" disabled={removing()} onClick={close}>
              {getAlertOverviewCancelLabel()}
            </Button>
            <Button variant="danger" size="sm" isLoading={removing()} onClick={() => void remove()}>
              {getAlertOverviewRemoveDockerHostLabel()}
            </Button>
          </div>
        </div>
      </Dialog>
    </Show>
  );
}
