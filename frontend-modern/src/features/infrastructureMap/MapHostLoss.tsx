import { For, Show, createMemo, createSignal, createEffect } from 'solid-js';
import ServerIcon from 'lucide-solid/icons/server';
import ServerOffIcon from 'lucide-solid/icons/server-off';
import HardDriveIcon from 'lucide-solid/icons/hard-drive';
import MonitorIcon from 'lucide-solid/icons/monitor';
import ArrowRightIcon from 'lucide-solid/icons/arrow-right';
import type { Resource } from '@/types/resource';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  hostLossInventory,
  routeImpact,
  scenarioName,
  withPlannedMove,
  type HostLossInventory,
} from './mapHostLossModel';

const label = (guest: Resource) =>
  [scenarioName(guest), guest.type === 'vm' ? 'VM' : 'CT', guest.proxmox?.vmid]
    .filter(Boolean)
    .join(' ');

function BackupPath(props: { inventory: HostLossInventory; serverId: string }) {
  const route = () => props.inventory.routes.find((r) => r.server.id === props.serverId)!;
  const [assumption, setAssumption] = createSignal('');
  createEffect(() => {
    if (assumption() && !props.inventory.candidates.some((p) => p.guest.id === assumption()))
      setAssumption('');
  });
  const impact = createMemo(() => routeImpact(props.inventory, route(), assumption()));
  const placement = () => impact().placement;
  const affected = () => impact().affected;
  const message = () => {
    if (impact().sameHost === undefined) return 'Server location unknown';
    if (!impact().sameHost) return 'Server on another host';
    if (affected().length) return 'Guest and backup access at risk';
    return 'Backup access at risk';
  };
  return (
    <section class="min-w-0 rounded-md border border-border bg-surface p-3">
      <div class="flex items-center gap-2 text-xs font-medium">
        <HardDriveIcon class="size-4 shrink-0 text-muted" aria-hidden="true" />
        <span class="min-w-0 wrap-anywhere">{scenarioName(route().server)}</span>
        <span class="ml-auto shrink-0 text-muted">PBS</span>
      </div>
      <Show when={!route().server.parentId && props.inventory.candidates.length}>
        <label class="mt-2 block text-xs text-muted">
          Assume this server runs in
          <select
            class="mt-1 block min-h-9 w-full min-w-0 rounded-sm border border-border bg-surface px-2 text-xs text-base-content focus-visible:outline-2 focus-visible:outline-blue-500"
            value={impact().hypothetical ? assumption() : ''}
            onChange={(event) => setAssumption(event.currentTarget.value)}
          >
            <option value="">Unknown</option>
            <For each={props.inventory.candidates.map((p) => p.guest.id)}>
              {(id) => (
                <option value={id}>
                  {label(props.inventory.placements.get(id)!.guest)} ·{' '}
                  {scenarioName(props.inventory.placements.get(id)!.host)}
                </option>
              )}
            </For>
          </select>
        </label>
      </Show>
      <div
        class="mt-3 grid grid-cols-2 gap-2 text-xs wrap-anywhere"
        classList={{
          'rounded-md border border-amber-500/50 bg-amber-500/10 p-2': impact().sameHost === true,
        }}
      >
        <div
          class="flex min-w-0 items-center justify-center gap-1.5 font-medium"
          classList={{
            'col-span-2 text-amber-800 dark:text-amber-300': impact().sameHost === true,
          }}
        >
          <ServerOffIcon class="size-3.5 shrink-0" aria-hidden="true" />
          {scenarioName(props.inventory.host)}
        </div>
        <Show when={impact().sameHost !== true}>
          <div class="flex min-w-0 items-center justify-center gap-1.5 text-muted">
            <ServerIcon class="size-3.5 shrink-0" aria-hidden="true" />
            {placement() ? scenarioName(placement()!.host) : 'Unknown host'}
          </div>
        </Show>
        <div class="flex min-w-0 items-center justify-center gap-1.5 rounded-sm border border-border bg-surface p-2 font-medium">
          <MonitorIcon class="size-3.5 shrink-0 text-muted" aria-hidden="true" />
          <span>
            {affected().length === 1 ? label(affected()[0]) : affected().length + ' linked guests'}
          </span>
        </div>
        <div class="flex min-w-0 items-center justify-center gap-1.5 rounded-sm border border-border bg-surface p-2 font-medium">
          <HardDriveIcon class="size-3.5 shrink-0 text-muted" aria-hidden="true" />
          <span>{scenarioName(route().server)}</span>
        </div>
      </div>
      <p
        role="status"
        class="mt-2 text-xs font-medium"
        classList={{ 'text-amber-800 dark:text-amber-300': impact().sameHost === true }}
      >
        {message()}
      </p>
      <details class="mt-2 text-xs">
        <summary class="cursor-pointer text-muted">How do we know?</summary>
        <ul class="mt-2 space-y-1 wrap-anywhere">
          <For each={Array.from(route().stores.values())}>
            {(store) => (
              <li>
                {scenarioName(store)} ·{' '}
                {(store.storage?.topConsumers ?? [])
                  .flatMap((c) => {
                    const match = c.resourceId && props.inventory.placements.get(c.resourceId);
                    return match
                      ? [label(match.guest) + ' (' + scenarioName(match.host) + ')']
                      : [];
                  })
                  .join(', ')}
              </li>
            )}
          </For>
        </ul>
        <p class="mt-2 text-muted">
          Linked guests only. Other copies and restore success are unknown.
        </p>
        <Show when={impact().hypothetical}>
          <p class="mt-1 text-muted">Server placement is assumed for this simulation.</p>
        </Show>
      </details>
    </section>
  );
}

export function MapHostLoss(props: { hostId: string; resources: readonly Resource[] }) {
  const now = useRelativeTimeNow();
  const live = createMemo(() => hostLossInventory(props.resources, props.hostId, now()));
  const [move, setMove] = createSignal('');
  const options = createMemo(() => live()?.incoming ?? []);
  createEffect(() => {
    if (move() && !options().some((p) => p.guest.id === move())) setMove('');
  });
  const inventory = createMemo(() => {
    const state = live();
    return state && withPlannedMove(state, move());
  });
  return (
    <div class="min-h-0 flex-1 space-y-3 overflow-y-auto p-3" data-testid="map-host-loss">
      <Show
        when={inventory()}
        fallback={<p class="text-xs text-muted">Current host placement unavailable.</p>}
      >
        {(state) => (
          <>
            <Show when={options().length > 0}>
              <label class="block text-xs text-muted">
                Simulate moving a guest here
                <select
                  class="mt-1 block min-h-9 w-full min-w-0 rounded-sm border border-border bg-surface px-2 text-xs text-base-content focus-visible:outline-2 focus-visible:outline-blue-500"
                  value={move()}
                  onChange={(event) => setMove(event.currentTarget.value)}
                >
                  <option value="">Current placement</option>
                  <For each={options().map((p) => p.guest.id)}>
                    {(id) => (
                      <option value={id}>
                        {label(live()!.placements.get(id)!.guest)} ·{' '}
                        {scenarioName(live()!.placements.get(id)!.host)}
                      </option>
                    )}
                  </For>
                </select>
              </label>
            </Show>
            <Show when={move()}>
              <div class="grid grid-cols-[1fr_auto_1fr] items-center gap-2 text-xs" role="status">
                <div class="flex items-center gap-2 rounded-md bg-surface-alt p-2">
                  <ServerIcon class="size-4 shrink-0 text-muted" aria-hidden="true" />
                  <div>
                    Running here
                    <strong class="block text-lg tabular-nums">{live()!.local.length}</strong>
                  </div>
                </div>
                <ArrowRightIcon class="size-4 text-muted" aria-hidden="true" />
                <div class="flex items-center gap-2 rounded-md bg-surface-alt p-2">
                  <ServerOffIcon
                    class="size-4 shrink-0 text-amber-700 dark:text-amber-300"
                    aria-hidden="true"
                  />
                  <div>
                    At risk after move
                    <strong class="block text-lg tabular-nums">{state().local.length}</strong>
                  </div>
                </div>
              </div>
            </Show>
            <Show
              when={state().local.length > 0}
              fallback={<p class="text-xs text-muted">No confirmed running guests.</p>}
            >
              <details class="text-xs">
                <summary class="cursor-pointer rounded-sm bg-surface-alt p-2 font-medium">
                  Affected guests before failover ({state().local.length})
                </summary>
                <ul class="mt-2 grid gap-1 wrap-anywhere">
                  <For each={state().local}>{(r) => <li>{label(r)}</li>}</For>
                </ul>
              </details>
            </Show>
            <Show when={state().uncertain}>
              <p class="text-xs text-muted">Unconfirmed guests · {state().uncertain}</p>
            </Show>
            <h3 class="text-xs font-medium">Backup paths</h3>
            <For
              each={state().routes.map((r) => r.server.id)}
              fallback={<p class="text-xs text-muted">No current PBS links to assess.</p>}
            >
              {(id) => <BackupPath inventory={state()} serverId={id} />}
            </For>
          </>
        )}
      </Show>
    </div>
  );
}
