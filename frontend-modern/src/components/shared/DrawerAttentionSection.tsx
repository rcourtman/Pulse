import { For, Show, createSignal, createUniqueId, type Component } from 'solid-js';

import {
  formatAlertSeverityLabel,
  getAlertSeverityBadgeClass,
} from '@/utils/alertSeverityPresentation';

import { Button } from './Button';

export interface DrawerAttentionItem {
  id: string;
  message: string;
  /** Secondary line, e.g. what clears an alert whose reading has dropped. */
  detail?: string;
  /** Hover text when it should say more than the message. */
  title?: string;
  subject?: string;
  metric?: string;
  severity?: string;
  acknowledged?: boolean;
}

interface DrawerAttentionSectionProps {
  items: DrawerAttentionItem[];
  /**
   * Name of the drawer's own resource. When an alert's subject matches this
   * name, the redundant subject prefix is omitted so single-resource alerts
   * stay concise while child-resource alerts still name the affected child.
   */
  drawerSubject?: string;
}

const COLLAPSED_ITEM_LIMIT = 3;

const normalizeSubject = (value: string | undefined): string => (value ?? '').trim().toLowerCase();

export const DrawerAttentionSection: Component<DrawerAttentionSectionProps> = (props) => {
  const headingId = createUniqueId();
  const [expanded, setExpanded] = createSignal(false);
  const isSingle = () => props.items.length === 1;
  const hasOverflow = () => props.items.length > COLLAPSED_ITEM_LIMIT;
  const hiddenCount = () => Math.max(0, props.items.length - COLLAPSED_ITEM_LIMIT);
  const visibleItems = () =>
    expanded() ? props.items : props.items.slice(0, COLLAPSED_ITEM_LIMIT);
  const suppressOwnerSubject = () => {
    const owner = normalizeSubject(props.drawerSubject);
    if (!owner) return false;
    return props.items.every((item) => {
      const subject = item.subject?.trim();
      return !subject || normalizeSubject(subject) === owner;
    });
  };
  const visibleSubject = (subject: string | undefined): string | undefined => {
    const trimmed = subject?.trim();
    if (!trimmed) return undefined;
    if (suppressOwnerSubject()) {
      const owner = normalizeSubject(props.drawerSubject);
      if (owner && normalizeSubject(trimmed) === owner) return undefined;
    }
    return trimmed;
  };

  return (
    <Show when={props.items.length > 0}>
      <section
        data-testid="drawer-attention-section"
        aria-labelledby={headingId}
        class="w-full overflow-hidden rounded-md border border-border bg-surface"
      >
        <Show when={!isSingle()}>
          <header class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-border bg-surface-alt px-3 py-1">
            <h3
              id={headingId}
              class="text-[11px] font-semibold uppercase tracking-wide text-base-content"
            >
              Needs attention
            </h3>
            <div class="flex items-center gap-2">
              <span class="shrink-0 text-[11px] tabular-nums text-muted">
                {props.items.length} active
              </span>
              <Show when={hasOverflow()}>
                <Button
                  variant="ghost"
                  size="xs"
                  class="min-h-6 px-1.5 py-0 text-[11px] text-muted hover:text-base-content"
                  aria-expanded={expanded()}
                  onClick={() => setExpanded((current) => !current)}
                >
                  {expanded()
                    ? 'Show fewer alerts'
                    : `Show ${hiddenCount()} more ${hiddenCount() === 1 ? 'alert' : 'alerts'}`}
                </Button>
              </Show>
            </div>
          </header>
        </Show>

        <ul class="flex flex-wrap" aria-label="Active alerts">
          <For each={visibleItems()}>
            {(item) => {
              const subject = () => visibleSubject(item.subject);
              return (
                <li
                  class={
                    isSingle()
                      ? 'grid min-w-0 flex-[1_1_min(100%,20rem)] grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-0.5 px-3 py-1.5'
                      : '-ml-px -mt-px grid min-w-0 flex-[1_1_min(100%,20rem)] grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-0.5 border-l border-t border-border px-3 py-1.5'
                  }
                >
                  <div class="min-w-0">
                    <Show
                      when={isSingle()}
                      fallback={
                        <>
                          <Show when={subject() || item.metric}>
                            <p class="flex min-w-0 flex-wrap items-baseline gap-x-1.5 text-xs">
                              <Show when={subject()}>
                                {(name) => (
                                  <span class="min-w-0 wrap-anywhere font-semibold text-base-content">
                                    {name()}
                                  </span>
                                )}
                              </Show>
                              <Show when={subject() && item.metric}>
                                <span class="text-muted" aria-hidden="true">
                                  ·
                                </span>
                              </Show>
                              <Show when={item.metric}>
                                <span class="text-muted">{item.metric}</span>
                              </Show>
                            </p>
                          </Show>
                          <p
                            class="wrap-break-word text-xs leading-snug text-base-content"
                            title={item.title ?? item.message}
                          >
                            {item.message}
                          </p>
                        </>
                      }
                    >
                      <div class="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 text-xs">
                        <h3
                          id={headingId}
                          class="m-0 shrink-0 text-[10px] font-semibold uppercase tracking-wide text-muted"
                        >
                          Needs attention
                        </h3>
                        <span class="sr-only">1 active</span>
                        <Show when={subject() || item.metric}>
                          <span class="inline-flex min-w-0 flex-wrap items-baseline gap-x-1 text-xs">
                            <Show when={subject()}>
                              {(name) => (
                                <span class="min-w-0 wrap-anywhere font-semibold text-base-content">
                                  {name()}
                                </span>
                              )}
                            </Show>
                            <Show when={subject() && item.metric}>
                              <span class="text-muted" aria-hidden="true">
                                ·
                              </span>
                            </Show>
                            <Show when={item.metric}>
                              <span class="text-muted">{item.metric}</span>
                            </Show>
                          </span>
                        </Show>
                        <span
                          class="min-w-0 wrap-break-word leading-snug text-base-content"
                          title={item.title ?? item.message}
                        >
                          {item.message}
                        </span>
                      </div>
                    </Show>
                    <Show when={item.detail}>
                      <p class="wrap-break-word text-xs leading-snug text-muted">{item.detail}</p>
                    </Show>
                  </div>
                  <span
                    class={
                      item.acknowledged
                        ? 'inline-flex shrink-0 self-start items-center rounded-sm bg-surface-alt px-1.5 py-0.5 text-[10px] font-semibold uppercase text-muted'
                        : `${getAlertSeverityBadgeClass(item.severity || 'warning')} self-start`
                    }
                  >
                    {item.acknowledged
                      ? 'Acknowledged'
                      : formatAlertSeverityLabel(item.severity, 'Warning')}
                  </span>
                </li>
              );
            }}
          </For>
        </ul>
      </section>
    </Show>
  );
};
