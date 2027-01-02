import { For, Index, Show, createEffect, on } from 'solid-js';
import XIcon from 'lucide-solid/icons/x';
import { StatusDot } from '@/components/shared/StatusDot';
import type { StatusIndicatorVariant } from '@/utils/status';
import { mapConnectionPreview, type MapConnectionNote } from './infrastructureMapServices';

export interface MapInspectorField {
  text: string;
  tone?: 'default' | 'warning' | 'danger' | 'metric';
}

export interface MapInspectorSummary {
  name: string;
  meta?: string;
  dotVariant?: StatusIndicatorVariant;
  dotColor?: string;
  dotHollow?: boolean;
  anomalies: MapInspectorField[];
  links?: MapConnectionNote[];
  fields: MapInspectorField[];
  hint?: string;
}

function ConnectionNote(props: {
  note: MapConnectionNote;
  pinned: boolean;
  hrefForResource: (id: string) => string | null;
}) {
  const group = () => {
    const note = props.note;
    return props.pinned && typeof note !== 'string' ? note : null;
  };
  return (
    <Show when={group()} fallback={mapConnectionPreview(props.note)}>
      {(note) => (
        <>
          {note().label}
          {' ('}
          <For each={note().clients.map((client) => client.id)}>
            {(id, at) => {
              const name = () => note().clients[at()]?.name;
              return (
                <>
                  {at() > 0 ? ', ' : ''}
                  <Show when={id && props.hrefForResource(id)} fallback={name()}>
                    {(href) => (
                      <a
                        class="inline-block max-w-full text-blue-700 underline underline-offset-2 hover:no-underline dark:text-blue-300"
                        href={href()}
                      >
                        {name()}
                      </a>
                    )}
                  </Show>
                </>
              );
            }}
          </For>
          {')'}
        </>
      )}
    </Show>
  );
}

/** The preview shares the legend's footprint. Only an explicit pin expands it. */
export function MapInspectorBar(props: {
  summary: MapInspectorSummary;
  spaceToPin: boolean;
  pinned: boolean;
  href?: string | null;
  hrefForResource: (id: string) => string | null;
  onDismiss: () => void;
  onLeave: () => void;
  ref: (element: HTMLElement) => void;
}) {
  const line = () => (props.pinned ? 'wrap-anywhere' : 'truncate');
  let content: HTMLDivElement | undefined;
  let focusedLink: HTMLAnchorElement | undefined;
  // A report can reorder the links or remove the focused client. Keep the
  // same destination when it still exists, otherwise read from the pin.
  createEffect(
    on(
      () => props.summary.links,
      () => {
        if (!props.pinned || !focusedLink || document.activeElement !== document.body) return;
        const href = focusedLink.href;
        const same = Array.from(content?.querySelectorAll('a') ?? []).find(
          (link) => link.href === href,
        );
        (same ?? content)?.focus();
      },
      { defer: true },
    ),
  );
  return (
    <section
      ref={props.ref}
      aria-label="Inspected item"
      data-testid="infrastructure-map-inspector"
      class={`@container/map-inspector col-start-1 row-start-1 flex min-w-0 items-center gap-3 rounded-md border px-3 text-xs ${
        props.pinned
          ? 'relative border-blue-500/60 bg-surface py-2.5 shadow-sm'
          : 'absolute inset-0 border-border bg-surface-alt'
      }`}
      onFocusIn={(event) => {
        focusedLink =
          event.target instanceof HTMLAnchorElement && content?.contains(event.target)
            ? event.target
            : undefined;
      }}
      onFocusOut={(event) => {
        // Removing a link or the whole bar on refresh has no next target.
        // Restore focus for those updates. The map handles outside presses.
        const next = event.relatedTarget;
        if (props.pinned && next instanceof Node && !event.currentTarget.contains(next))
          props.onLeave();
      }}
    >
      <div
        ref={content}
        id="infrastructure-map-inspector-content"
        class={`min-w-0 flex-1 space-y-0.5 ${props.pinned ? 'max-h-[30dvh] overflow-y-auto pr-1' : 'overflow-hidden'}`}
        tabIndex={props.pinned ? 0 : undefined}
      >
        <div class={`flex items-center gap-x-2 gap-y-1 ${props.pinned ? 'flex-wrap' : ''}`}>
          <span
            class={`inline-flex min-w-0 items-center gap-1.5 font-semibold text-base-content ${props.pinned ? 'max-w-full' : 'max-w-[40%] shrink-0'}`}
          >
            <Show
              when={props.summary.dotColor}
              fallback={
                <Show
                  when={!props.summary.dotHollow}
                  fallback={
                    <span
                      class="h-2 w-2 shrink-0 rounded-full border-[1.5px] border-slate-400"
                      aria-hidden="true"
                    />
                  }
                >
                  <StatusDot variant={props.summary.dotVariant ?? 'muted'} size="sm" />
                </Show>
              }
            >
              {(color) => (
                <span
                  class="h-2 w-2 shrink-0 rounded-full"
                  style={{ background: color() }}
                  aria-hidden="true"
                />
              )}
            </Show>
            <span class={line()}>{props.summary.name}</span>
          </span>
          <Show when={props.summary.meta}>
            <span class={`min-w-0 shrink-[2] text-muted ${line()}`}>{props.summary.meta}</span>
          </Show>
          <Show when={props.summary.anomalies.length}>
            <span class={`min-w-0 ${props.pinned ? '' : 'max-w-[55%]'} ${line()}`}>
              <For each={props.summary.anomalies}>
                {(anomaly, index) => (
                  <span
                    data-map-inspector-anomaly={anomaly.tone}
                    class={`font-semibold ${anomaly.tone === 'danger' ? 'text-red-700 dark:text-red-300' : 'text-amber-800 dark:text-amber-300'}`}
                  >
                    {index() > 0 ? ' · ' : ''}
                    {anomaly.text}
                  </span>
                )}
              </For>
            </span>
          </Show>
          <Show when={!props.pinned && props.summary.hint}>
            <span class="sr-only ml-auto shrink-0 whitespace-nowrap text-[11px] text-muted @min-[40rem]/map-inspector:not-sr-only">
              {props.summary.hint}
            </span>
          </Show>
        </div>
        <div class={`text-muted ${line()}`}>
          <Show when={props.summary.links?.length}>
            <div
              class={`font-medium text-base-content ${props.pinned ? 'flex flex-wrap gap-x-3 gap-y-0.5' : 'inline'}`}
            >
              <Index each={props.summary.links}>
                {(entry, index) => (
                  <span class={props.pinned ? 'min-w-0 max-w-full' : ''}>
                    {!props.pinned && index > 0 ? ' · ' : ''}
                    <ConnectionNote
                      note={entry()}
                      pinned={props.pinned}
                      hrefForResource={props.hrefForResource}
                    />
                  </span>
                )}
              </Index>
            </div>
          </Show>
          <For each={props.summary.fields}>
            {(field, index) => (
              <>
                {index() > 0 || (!props.pinned && props.summary.links?.length) ? ' · ' : ''}
                <span class={field.tone === 'metric' ? 'tabular-nums text-base-content' : ''}>
                  {field.text}
                </span>
              </>
            )}
          </For>
        </div>
      </div>
      <Show
        when={props.pinned}
        fallback={
          <Show when={props.spaceToPin}>
            <span class="hidden shrink-0 items-center gap-1.5 text-muted @min-[30rem]/map-inspector:inline-flex">
              <kbd class="rounded-sm border border-border px-1 font-sans text-[11px]">Space</kbd> to
              pin
            </span>
          </Show>
        }
      >
        <div class="flex shrink-0 items-center gap-2 @max-[24rem]/map-inspector:flex-col">
          <Show when={props.href}>
            {(href) => (
              <a
                class="inline-flex min-h-6 items-center font-medium text-blue-700 underline-offset-2 hover:underline dark:text-blue-300"
                href={href()}
              >
                Open
              </a>
            )}
          </Show>
          <button
            type="button"
            class="inline-flex h-8 w-8 items-center justify-center rounded-md border border-border bg-surface text-base-content hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500"
            aria-label="Close pinned details"
            title="Close pinned details (Esc)"
            aria-keyshortcuts="Escape"
            onClick={props.onDismiss}
          >
            <XIcon class="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
      </Show>
    </section>
  );
}
