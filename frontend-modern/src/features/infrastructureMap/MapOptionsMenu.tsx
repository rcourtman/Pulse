import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  on,
  onCleanup,
  type JSX,
} from 'solid-js';
import CheckIcon from 'lucide-solid/icons/check';
import SlidersIcon from 'lucide-solid/icons/sliders-horizontal';
import { Button } from '@/components/shared/Button';
import { useMenuButton } from '@/components/shared/useMenuButton';

export interface MapOption {
  label: string;
  title?: string;
  /** Set on something that is on or off. Without it the option opens or does something. */
  checked?: boolean;
  /** One of a few, of which exactly one is chosen. */
  oneOf?: boolean;
  /** Stable identity when a label includes a live count. */
  id?: string;
  choose: () => void;
}

export interface MapOptionGroup {
  label: string;
  options: MapOption[];
}

/** Everything the map can do that is not needed on every visit, behind one button. */
export function MapOptionsMenu(props: {
  groups: MapOptionGroup[];
  active: boolean;
  viewportBottom: number;
}): JSX.Element {
  const [open, setOpen] = createSignal(false);
  const [placement, setPlacement] = createSignal({ above: false, height: 0 });
  const groups = createMemo(() => (open() ? props.groups.filter((g) => g.options.length) : []));
  let focused: HTMLButtonElement | undefined;
  let trigger: HTMLButtonElement | undefined;
  let menu: HTMLDivElement | undefined;
  const button = useMenuButton({
    isOpen: open,
    setOpen,
    trigger: () => trigger,
    menu: () => menu,
  });
  createEffect(() => {
    if (!open()) return;
    // A fixed fraction of the window can put the last action under the
    // phone's navigation bar. Use the same lower edge as the map itself.
    const position = (event?: Event) => {
      if (!trigger || (event && event.target === menu)) return;
      const rect = trigger.getBoundingClientRect();
      const viewport = window.visualViewport;
      const top = viewport?.offsetTop ?? 0;
      const bottom = Math.min(
        props.viewportBottom || window.innerHeight,
        top + (viewport?.height ?? window.innerHeight),
      );
      const above = rect.top - top;
      const below = bottom - rect.bottom;
      // Allow a gap on both sides, at the button and at the screen edge.
      setPlacement({ above: above > below, height: Math.max(0, Math.max(above, below) - 8) });
    };
    createEffect(() => position());
    // Notifications can move an item below the fold, or remove the action
    // altogether. Never leave a keyboard user on an invisible button.
    createEffect(
      on([groups, placement], () => {
        if (!focused || !menu) return;
        if (!focused.isConnected) {
          button.closeMenu(true);
          return;
        }
        if (!focused.matches(':focus-visible')) return;
        const item = focused.getBoundingClientRect();
        const box = menu.getBoundingClientRect();
        if (item.bottom > box.bottom) menu.scrollTop += item.bottom - box.bottom + 4;
        else if (item.top < box.top) menu.scrollTop -= box.top - item.top + 4;
      }),
    );
    window.addEventListener('scroll', position, true);
    window.visualViewport?.addEventListener('resize', position);
    const outside = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!menu?.contains(target) && !trigger?.contains(target)) button.closeMenu();
    };
    document.addEventListener('pointerdown', outside, true);
    onCleanup(() => {
      focused = undefined;
      document.removeEventListener('pointerdown', outside, true);
      window.removeEventListener('scroll', position, true);
      window.visualViewport?.removeEventListener('resize', position);
    });
  });
  const choose = (option: MapOption) => {
    // Something to turn on or off is often one of several, so the menu stays.
    if (option.checked === undefined) {
      // What opens next returns the focus to where it was, so the button has it first.
      trigger?.focus();
      setOpen(false);
    }
    option.choose();
  };
  const role = (option: MapOption) =>
    option.checked === undefined ? 'menuitem' : option.oneOf ? 'menuitemradio' : 'menuitemcheckbox';

  return (
    <div class="relative">
      <Button
        ref={(element: HTMLButtonElement) => {
          trigger = element;
        }}
        id={button.triggerId}
        variant={props.active ? 'primaryFlat' : 'secondary'}
        size="sm"
        class="min-w-11 gap-1.5"
        aria-haspopup="menu"
        aria-expanded={open()}
        aria-controls={open() ? button.menuId : undefined}
        data-testid="infrastructure-map-options"
        onClick={button.toggleMenu}
        onKeyDown={button.handleTriggerKeyDown}
      >
        <SlidersIcon class="h-3.5 w-3.5" aria-hidden="true" />
        <span class="max-[360px]:sr-only">Options</span>
      </Button>
      <Show when={open()}>
        <div
          ref={(element) => {
            menu = element;
          }}
          id={button.menuId}
          role="menu"
          aria-labelledby={button.triggerId}
          class={`absolute right-0 z-40 w-64 max-w-[calc(100vw-3.5rem)] overflow-y-auto overscroll-contain rounded-md border border-border bg-surface py-1 shadow-lg ${placement().above ? 'bottom-full mb-1' : 'top-full mt-1'}`}
          style={{ 'max-height': `${placement().height}px` }}
          onKeyDown={button.handleMenuKeyDown}
        >
          {/* Group membership changes as traffic and networks come and go.
              Key each button by its action, never its position or a live count. */}
          <For each={groups().map((group) => group.label)}>
            {(label, index) => {
              const options = () => groups()[index()].options;
              return (
                <div
                  role="group"
                  aria-label={label}
                  class={index() > 0 ? 'mt-1 border-t border-border pt-1' : ''}
                >
                  <p class="px-3 pt-1 pb-0.5 text-[11px] font-medium text-muted" aria-hidden="true">
                    {label}
                  </p>
                  <For each={options().map((option) => option.id ?? option.label)}>
                    {(_, at) => {
                      const option = () => options()[at()];
                      return (
                        <button
                          type="button"
                          role={role(option())}
                          aria-checked={option().checked}
                          tabindex={-1}
                          title={option().title}
                          data-testid={option().id}
                          class="flex min-h-11 w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] text-base-content hover:bg-surface-hover focus-visible:bg-surface-hover focus-visible:outline-hidden sm:min-h-8"
                          onFocus={(event) => (focused = event.currentTarget)}
                          onClick={() => choose(option())}
                        >
                          <span class="grid h-4 w-4 shrink-0 place-items-center" aria-hidden="true">
                            <Show when={option().checked}>
                              <CheckIcon class="h-4 w-4 text-blue-600 dark:text-blue-300" />
                            </Show>
                          </span>
                          <span class="min-w-0 truncate">{option().label}</span>
                        </button>
                      );
                    }}
                  </For>
                </div>
              );
            }}
          </For>
        </div>
      </Show>
    </div>
  );
}
