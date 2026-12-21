import { For, Show, createSignal, type Component } from 'solid-js';
import { Dialog } from './Dialog';
import { Button } from './Button';
import type { UpdateButtonProps } from './containerUpdateBadgeModel';

type Group = NonNullable<UpdateButtonProps['networkUpdate']>;

const NetworkUpdateDialog: Component<{
  group: Group;
  host?: string;
  changed: boolean;
  loading: boolean;
  error: string;
  onClose: () => void;
  onReview: (clients: string[]) => void;
  returnFocus: () => HTMLElement | undefined;
}> = (props) => {
  const [selected, setSelected] = createSignal<string[]>([]);
  const clients = () =>
    props.group.members
      .slice(1)
      .filter((m) => m.target && selected().includes(m.name))
      .map((m) => m.name);
  const close = () => {
    if (!props.loading) props.onClose();
  };
  return (
    <Dialog
      isOpen
      onClose={close}
      ariaLabel="Update together"
      panelClass="max-w-xl"
      returnFocus={props.returnFocus}
    >
      <header class="border-b border-border px-5 py-4">
        <p class="break-words text-xs text-muted">{props.host}</p>
        <h2 class="text-lg font-semibold">Update together</h2>
        <p class="mt-1 text-sm">
          Running apps will be offline until {props.group.members[0].name} passes its VPN health
          check. Stopped apps stay stopped.
        </p>
      </header>
      <div class="min-h-0 overflow-y-auto px-5 py-2 text-sm">
        <ul class="divide-y divide-border">
          <For each={props.group.members}>
            {(m, i) => {
              const upgrade = () => i() === 0 || selected().includes(m.name);
              return (
                <li class="py-3">
                  <div class="flex flex-wrap items-center justify-between gap-x-2">
                    <span class="min-w-0 break-all font-semibold">
                      {m.name}
                      {!m.running && ' (stopped)'}
                    </span>
                    <Show
                      when={i() > 0 && m.target}
                      fallback={
                        <span class="text-xs text-muted">
                          {i() === 0 ? 'Update VPN' : 'Reconnect only'}
                        </span>
                      }
                    >
                      <label class="inline-flex min-h-10 cursor-pointer items-center gap-2 text-xs font-medium">
                        <input
                          type="checkbox"
                          aria-label={`Update ${m.name} image`}
                          disabled={props.loading || props.changed}
                          checked={upgrade()}
                          onChange={(e) =>
                            setSelected(
                              e.currentTarget.checked
                                ? [...selected(), m.name]
                                : selected().filter((n) => n !== m.name),
                            )
                          }
                        />
                        Update image
                      </label>
                    </Show>
                  </div>
                  <details class="mt-1 text-xs text-muted">
                    <summary class="cursor-pointer break-all">{m.image}</summary>
                    <p class="mt-1 break-all">Current image ID {m.imageId}</p>
                    <Show when={m.target}>
                      <p class="mt-1 break-all">
                        {upgrade() ? 'Proposed digest' : 'Available digest'} {m.target}
                      </p>
                    </Show>
                  </details>
                </li>
              );
            }}
          </For>
        </ul>
        <p class="mb-2 rounded-md bg-surface-alt p-3 text-xs">
          Unchecked apps keep their current images. Pulse will reconnect every client to the new VPN
          container. If recovery fails, check the VPN before starting clients. Restoring containers
          cannot undo changes to app data.
        </p>
        <Show when={props.changed || props.error}>
          <p role="alert" class="py-2 text-sm text-red-700 dark:text-red-300">
            {props.changed
              ? 'This group changed or is unavailable. Close this window and review it again.'
              : props.error}
          </p>
        </Show>
      </div>
      <footer class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-border px-5 py-3">
        <Button variant="secondary" disabled={props.loading} onClick={close}>
          Cancel
        </Button>
        <Button
          variant="primary"
          disabled={props.changed || props.loading}
          isLoading={props.loading}
          onClick={() => props.onReview(clients())}
        >
          Review update
        </Button>
      </footer>
    </Dialog>
  );
};
export default NetworkUpdateDialog;
