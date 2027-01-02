import { Component, For, Show, createResource, createSignal } from 'solid-js';
import HistoryIcon from 'lucide-solid/icons/history';
import { UpdatesAPI, type UpdateHistoryEntry } from '@/api/updates';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanApplySystemUpdates } from '@/stores/sessionSettingsCapabilities';
import { updateStore } from '@/stores/updates';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { getShippedDocUrl } from '@/utils/docsLinks';
import { describeUpdateHistoryFailure } from './updateHistoryPresentation';

const HISTORY_LIMIT = 20;

const formatVersionLabel = (version: string): string => {
  const trimmed = version.trim();
  if (!trimmed) return 'unknown';
  return trimmed.startsWith('v') ? trimmed : `v${trimmed}`;
};

const formatTimestamp = (timestamp: string): string => {
  const date = new Date(timestamp);
  return Number.isNaN(date.getTime()) ? timestamp : date.toLocaleString();
};

const actionLabel = (entry: UpdateHistoryEntry): string => {
  switch (entry.action) {
    case 'rollback':
      return 'Rollback';
    default:
      return entry.initiated_by === 'auto' ? 'Automatic update' : 'Update';
  }
};

const statusPresentation = (status: string): { label: string; className: string } => {
  switch (status) {
    case 'success':
      return { label: 'Succeeded', className: 'text-emerald-600 dark:text-emerald-400' };
    case 'failed':
      return { label: 'Failed', className: 'text-red-600 dark:text-red-400' };
    case 'in_progress':
      return { label: 'In progress', className: 'text-blue-600 dark:text-blue-400' };
    case 'rolled_back':
      return { label: 'Rolled back', className: 'text-amber-600 dark:text-amber-400' };
    case 'cancelled':
      return { label: 'Cancelled', className: 'text-muted' };
    default:
      return { label: status, className: 'text-muted' };
  }
};

// A rollback uses the backup taken before this update was applied, so it
// is only offered where that backup is still retained on disk (the backend
// clears backup_path when retention prunes it) and the update actually landed. The
// server also checks that the saved version can read the active stores.
const canRollBack = (entry: UpdateHistoryEntry): boolean =>
  entry.action === 'update' &&
  entry.status === 'success' &&
  Boolean(entry.backup_path) &&
  !entry.rollback_blocked_reason;

export const UpdateHistorySection: Component = () => {
  const [history, { refetch }] = createResource(() => UpdatesAPI.listUpdateHistory(HISTORY_LIMIT));
  const [confirmEntry, setConfirmEntry] = createSignal<UpdateHistoryEntry | null>(null);
  const [isStartingRollback, setIsStartingRollback] = createSignal(false);
  const canStartRollback = () => !presentationPolicyIsReadOnly() && sessionCanApplySystemUpdates();

  const startRollback = async () => {
    const entry = confirmEntry();
    if (!entry || isStartingRollback()) return;

    setIsStartingRollback(true);
    try {
      const accepted = await updateStore.rollbackUpdate({
        eventId: entry.event_id,
        fromVersion: updateStore.versionInfo()?.version || entry.version_to,
        toVersion: entry.version_from,
      });
      if (accepted) {
        // The global update progress watcher picks the rollback up from the
        // status stream and owns the restart/reload flow from here.
        setConfirmEntry(null);
      } else {
        // The store already surfaced the error toast; refresh in case the
        // entry state changed underneath us (e.g. backup pruned).
        void refetch();
      }
    } finally {
      setIsStartingRollback(false);
    }
  };

  return (
    <div class="space-y-4">
      <div>
        <h4 class="flex items-center gap-2 text-sm font-medium text-base-content">
          <HistoryIcon class="w-4 h-4" aria-hidden="true" />
          Update History
        </h4>
        <p class="mt-1 text-xs text-muted">
          Updates applied through Pulse, with version rollback using a retained backup.
        </p>
      </div>

      <Show
        when={!history.loading}
        fallback={
          <div class="flex items-center gap-2 text-sm text-muted">
            <LoadingSpinner size="sm" label="Loading update history" />
            Loading update history...
          </div>
        }
      >
        <Show
          when={!history.error}
          fallback={<p class="text-sm text-muted">Update history is unavailable right now.</p>}
        >
          <Show
            when={(history() ?? []).length > 0}
            fallback={
              <p class="text-sm text-muted">No updates have been applied through Pulse yet.</p>
            }
          >
            <div class="overflow-hidden rounded-md border border-border">
              <div
                aria-hidden="true"
                class="hidden md:grid-cols-[minmax(0,1.2fr)_minmax(6.75rem,0.85fr)_minmax(0,1.4fr)_7rem_6.5rem] border-b border-border bg-surface-alt text-xs font-semibold uppercase text-muted md:grid"
              >
                <div class="px-3 py-2">When</div>
                <div class="px-3 py-2">Action</div>
                <div class="px-3 py-2">Version</div>
                <div class="px-3 py-2">Result</div>
                <div class="px-3 py-2" />
              </div>
              <ul class="divide-y divide-border text-sm">
                <For each={history()}>
                  {(entry) => {
                    const failure = describeUpdateHistoryFailure(entry);
                    const isFailed = entry.status === 'failed';
                    const rowSurfaceClass = failure
                      ? isFailed
                        ? 'bg-red-50/40 dark:bg-red-950/20'
                        : 'bg-surface-alt/50'
                      : '';
                    const status = statusPresentation(entry.status);
                    const versionFrom = formatVersionLabel(entry.version_from);
                    const versionTo = formatVersionLabel(entry.version_to);
                    return (
                      <li class={rowSurfaceClass}>
                        <div class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 px-3 py-2.5 md:grid-cols-[minmax(0,1.2fr)_minmax(6.75rem,0.85fr)_minmax(0,1.4fr)_7rem_6.5rem] md:gap-0 md:p-0">
                          <div
                            class="col-start-1 row-start-3 break-words text-xs text-muted md:col-auto md:row-auto md:px-3 md:py-2 md:text-sm"
                            title={entry.timestamp}
                          >
                            {formatTimestamp(entry.timestamp)}
                          </div>
                          <div class="col-start-1 row-start-2 break-words text-xs text-base-content md:col-auto md:row-auto md:px-3 md:py-2 md:text-sm">
                            {actionLabel(entry)}
                          </div>
                          <div
                            class="col-start-1 row-start-1 break-words font-medium text-base-content md:col-auto md:row-auto md:px-3 md:py-2 md:font-normal md:text-muted"
                            title={`${versionFrom} to ${versionTo}`}
                          >
                            {versionFrom} &rarr; {versionTo}
                          </div>
                          <div
                            class={`col-start-2 row-start-1 justify-self-end whitespace-nowrap font-medium md:col-auto md:row-auto md:justify-self-auto md:px-3 md:py-2 md:font-normal ${status.className}`}
                          >
                            {status.label}
                          </div>
                          <div class="col-start-2 row-start-2 row-span-2 self-center justify-self-end md:col-auto md:row-auto md:row-span-1 md:justify-self-auto md:px-3 md:py-2 md:text-right">
                            <Show when={canStartRollback() && canRollBack(entry)}>
                              <Button
                                variant="dangerOutline"
                                size="xs"
                                type="button"
                                class="min-h-11 whitespace-nowrap md:min-h-0"
                                onClick={() => setConfirmEntry(entry)}
                              >
                                Roll back
                              </Button>
                            </Show>
                          </div>
                        </div>
                        <Show when={entry.rollback_blocked_reason}>
                          {(reason) => (
                            <p class="px-3 pb-2.5 text-sm text-muted">
                              <span>{reason()}</span>{' '}
                              <a
                                class="text-blue-600 underline dark:text-blue-400"
                                href={`${getShippedDocUrl('AUTO_UPDATE.md')}#manual-rollback`}
                              >
                                Read the recovery instructions
                              </a>
                            </p>
                          )}
                        </Show>
                        <Show when={failure}>
                          {(reason) => (
                            <div class="px-3 pb-2.5 pt-0 text-xs">
                              <div class="flex flex-col items-start gap-1 sm:flex-row sm:items-baseline sm:gap-2">
                                <span class="sr-only">Failure cause: </span>
                                <Show when={reason().label}>
                                  {(label) => (
                                    <span
                                      class={`inline-flex shrink-0 items-center rounded px-1.5 py-0.5 text-[11px] font-medium ${
                                        isFailed
                                          ? 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-200'
                                          : 'bg-surface-alt text-base-content'
                                      }`}
                                    >
                                      {label()}
                                    </span>
                                  )}
                                </Show>
                                <span
                                  class={`w-full min-w-0 break-words whitespace-normal sm:w-auto sm:flex-1 ${
                                    isFailed
                                      ? 'text-red-900 dark:text-red-200'
                                      : 'text-base-content'
                                  }`}
                                >
                                  {reason().message}
                                </span>
                              </div>
                              <Show when={reason().details}>
                                {(details) => (
                                  <p class="mt-1 break-words whitespace-normal text-muted">
                                    {details()}
                                  </p>
                                )}
                              </Show>
                            </div>
                          )}
                        </Show>
                        <Show when={isFailed && !entry.rollback_blocked_reason}>
                          <p class="px-3 pb-2.5 text-xs">
                            <a
                              class="text-blue-600 underline dark:text-blue-400"
                              href={`${getShippedDocUrl('AUTO_UPDATE.md')}${
                                failure?.category === 'disk_space'
                                  ? '#free-up-space-for-an-update'
                                  : '#update-failed'
                              }`}
                            >
                              {failure?.category === 'disk_space'
                                ? 'How to free up space'
                                : 'What to do after a failed update'}
                            </a>
                          </p>
                        </Show>
                      </li>
                    );
                  }}
                </For>
              </ul>
            </div>
          </Show>
        </Show>
      </Show>

      <Dialog
        isOpen={confirmEntry() !== null}
        onClose={() => {
          if (!isStartingRollback()) setConfirmEntry(null);
        }}
        panelClass="max-w-lg"
        closeOnBackdrop={!isStartingRollback()}
        ariaLabel="Confirm rollback"
      >
        <Show when={confirmEntry()}>
          {(entry) => (
            <div class="w-full">
              <div class="px-6 py-4 border-b border-border">
                <h2 class="text-lg font-semibold text-base-content">
                  Roll back to Pulse {formatVersionLabel(entry().version_from)}?
                </h2>
              </div>
              <div class="px-6 py-4 space-y-3 text-sm text-base-content">
                <p class="text-muted">
                  Running now: Pulse {formatVersionLabel(updateStore.versionInfo()?.version || '')}.
                </p>
                <p>
                  This requests an installation rollback using the backup taken before the update to{' '}
                  {formatVersionLabel(entry().version_to)} on {formatTimestamp(entry().timestamp)}.
                  Pulse will restart if the rollback succeeds.
                </p>
                <p>
                  Restore scope is not reported for this backup. A scope-aware server keeps active
                  runtime data in place and restores only the binary and independent installation
                  files. Older recovery can also replace install-local data and configuration,
                  reverting later changes.
                </p>
                <p>
                  Do not assume this will undo settings or alerts. Full-state recovery requires
                  Pulse to be stopped and a consistent backup of every active store.{' '}
                  <a
                    class="text-blue-600 underline dark:text-blue-400"
                    href={`${getShippedDocUrl('AUTO_UPDATE.md')}#manual-rollback`}
                  >
                    Read the recovery instructions
                  </a>
                  .
                </p>
              </div>
              <div class="px-6 py-4 bg-surface-alt border-t border-border flex items-center justify-end gap-3">
                <Button
                  variant="ghost"
                  size="md"
                  type="button"
                  disabled={isStartingRollback()}
                  onClick={() => setConfirmEntry(null)}
                >
                  Cancel
                </Button>
                <Button
                  variant="danger"
                  size="md"
                  type="button"
                  disabled={isStartingRollback()}
                  onClick={() => void startRollback()}
                >
                  {isStartingRollback()
                    ? 'Starting rollback...'
                    : `Roll back to ${formatVersionLabel(entry().version_from)}`}
                </Button>
              </div>
            </div>
          )}
        </Show>
      </Dialog>
    </div>
  );
};
