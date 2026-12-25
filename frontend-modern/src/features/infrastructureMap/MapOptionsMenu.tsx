import { Index, Show, createEffect, createSignal, onCleanup, type JSX } from 'solid-js';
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
  testId?: string;
  choose: () => void;
}

export interface MapOptionGroup {
  label: string;
  options: MapOption[];
}

/** Everything the map can do that is not needed on every visit, behind one button. */
export function MapOptionsMenu(props: { groups: MapOptionGroup[]; active: boolean }): JSX.Element {
  const [open, setOpen] = createSignal(false);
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
    const outside = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!menu?.contains(target) && !trigger?.contains(target)) button.closeMenu();
    };
    document.addEventListener('pointerdown', outside, true);
    onCleanup(() => document.removeEventListener('pointerdown', outside, true));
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
        class="gap-1.5"
        aria-haspopup="menu"
        aria-expanded={open()}
        aria-controls={open() ? button.menuId : undefined}
        data-testid="infrastructure-map-options"
        onClick={button.toggleMenu}
        onKeyDown={button.handleTriggerKeyDown}
      >
        <SlidersIcon class="h-3.5 w-3.5" aria-hidden="true" />
        Options
      </Button>
      <Show when={open()}>
        <div
          ref={(element) => {
            menu = element;
          }}
          id={button.menuId}
          role="menu"
          aria-labelledby={button.triggerId}
          class="absolute top-full right-0 z-40 mt-1 w-64 rounded-md border border-border bg-surface py-1 shadow-lg"
          onKeyDown={button.handleMenuKeyDown}
        >
          {/* By position, so an option keeps its button, and the focus on it, when it
              is ticked or a new reading arrives. */}
          <Index each={props.groups.filter((group) => group.options.length > 0)}>
            {(group, index) => (
              <div
                role="group"
                aria-label={group().label}
                class={index > 0 ? 'mt-1 border-t border-border pt-1' : ''}
              >
                <p class="px-3 pt-1 pb-0.5 text-[11px] font-medium text-muted" aria-hidden="true">
                  {group().label}
                </p>
                <Index each={group().options}>
                  {(option) => (
                    <button
                      type="button"
                      role={role(option())}
                      aria-checked={option().checked}
                      tabindex={-1}
                      title={option().title}
                      data-testid={option().testId}
                      class="flex min-h-11 w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] text-base-content hover:bg-surface-hover focus-visible:bg-surface-hover focus-visible:outline-hidden sm:min-h-8"
                      onClick={() => choose(option())}
                    >
                      <span class="grid h-4 w-4 shrink-0 place-items-center" aria-hidden="true">
                        <Show when={option().checked}>
                          <CheckIcon class="h-4 w-4 text-blue-600 dark:text-blue-300" />
                        </Show>
                      </span>
                      <span class="min-w-0 truncate">{option().label}</span>
                    </button>
                  )}
                </Index>
              </div>
            )}
          </Index>
        </div>
      </Show>
    </div>
  );
}
