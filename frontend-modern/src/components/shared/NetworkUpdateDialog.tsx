import { NetworkImageDetails, networkUpdateDowntime } from './NetworkImageDetails';
import { For, Show, createSignal, type Component } from 'solid-js';
import { Dialog } from './Dialog';
import { Button } from './Button';
import type { UpdateButtonProps } from './containerUpdateBadgeModel';
import type { ResourceDockerMeta } from '@/types/resource';

type Group = NonNullable<UpdateButtonProps['networkUpdate']>;

const NetworkUpdateDialog: Component<
  {
    group: Group;
    host?: string;
    changed: boolean;
    loading: boolean;
    error: string;
    onClose: () => void;
    returnFocus: () => HTMLElement | undefined;
  } & ({ demo: true; onReview?: never } | { demo?: false; onReview: (clients: string[]) => void })
> = (props) => {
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
        <h2 class="text-lg font-medium text-heading">Update together</h2>
        <Show when={props.demo}>
          <p class="mt-1 text-sm font-medium">
            Demo only. Your choices won’t change any containers.
          </p>
        </Show>
        <p class="mt-1 text-sm">{networkUpdateDowntime}</p>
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
                  <NetworkImageDetails member={m} upgrade={upgrade()} />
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
          {props.demo ? 'Close' : 'Cancel'}
        </Button>
        <Show when={!props.demo}>
          <Button
            variant="primary"
            disabled={props.changed || props.loading}
            isLoading={props.loading}
            onClick={() => props.onReview?.(clients())}
          >
            Review update
          </Button>
        </Show>
      </footer>
    </Dialog>
  );
};
export default NetworkUpdateDialog;

// Load the read-only example with the existing review chunk. Keep it out
// of the Docker route on hosts that cannot use the development demo.
export const DockerNetworkDemo: Component<
  Pick<ResourceDockerMeta, 'networkUpdate' | 'networkUpdateBlock'> & { hostName?: string }
> = (props) => {
  const [open, setOpen] = createSignal(false);
  let trigger: HTMLButtonElement | undefined;
  const controls = { onClose: () => setOpen(false), returnFocus: () => trigger };
  return (
    <>
      <button
        type="button"
        ref={trigger}
        class="cursor-pointer whitespace-nowrap rounded-full bg-blue-100 px-1.5 py-0.5 text-xs font-medium text-blue-700 hover:underline focus-visible:ring-2 dark:bg-blue-900/25 dark:text-blue-300"
        aria-haspopup="dialog"
        onClick={(event) => {
          event.stopPropagation();
          setOpen(true);
        }}
      >
        {props.networkUpdateBlock ? 'Why blocked?' : 'Try review'}
      </button>
      <Show when={open()}>
        <Show
          when={!props.networkUpdateBlock && props.networkUpdate}
          keyed
          fallback={
            <Dialog isOpen {...controls} ariaLabel="Update blocked" panelClass="max-w-md">
              <div class="space-y-3 p-5 text-sm">
                <h2 class="text-lg font-medium text-heading">Update blocked</h2>
                <p>
                  In this demo, CA Auto Update manages part of the VPN group. To use Pulse, exclude
                  Gluetun and all its clients in CA Auto Update, then refresh.
                </p>
                <Button variant="secondary" onClick={controls.onClose}>
                  Close
                </Button>
              </div>
            </Dialog>
          }
        >
          {(group) => (
            <NetworkUpdateDialog
              demo
              group={group}
              host={props.hostName}
              changed={false}
              loading={false}
              error=""
              {...controls}
            />
          )}
        </Show>
      </Show>
    </>
  );
};
