import { For, Show, createMemo, splitProps } from 'solid-js';
import { Dynamic } from 'solid-js/web';
import {
  getFilterButtonGroupButtonClass,
  getFilterButtonGroupClass,
  getFilterButtonGroupCompactLabel,
  getFilterButtonGroupLabelClass,
  type FilterButtonGroupProps,
} from './filterButtonGroupModel';
import { useFilterButtonGroupState } from './useFilterButtonGroupState';

export type {
  FilterButtonGroupProps,
  FilterButtonGroupOptionTone,
  FilterOption,
} from './filterButtonGroupModel';

export function FilterButtonGroup<T extends string | number>(props: FilterButtonGroupProps<T>) {
  const [local, divProps] = splitProps(props, [
    'options',
    'value',
    'onChange',
    'ariaLabel',
    'label',
    'class',
    'variant',
    'disabled',
  ]);
  const filterButtonGroup = useFilterButtonGroupState(props);
  // Counts/labels are refreshed by callers with new option objects. The
  // logical value owns the button, so those updates cannot discard focus.
  const optionsByValue = createMemo(
    () => new Map(local.options.map((option) => [option.value, option] as const)),
  );
  const groupLabel = () => local.ariaLabel ?? divProps['aria-label'] ?? 'Filter Options';

  return (
    <div
      {...divProps}
      class={getFilterButtonGroupClass(filterButtonGroup.variant(), local.class)}
      role={divProps.role ?? 'group'}
      aria-label={groupLabel()}
    >
      <Show when={local.label}>
        <span class={getFilterButtonGroupLabelClass(filterButtonGroup.variant())}>
          {local.label}
        </span>
      </Show>
      <For each={[...optionsByValue().keys()]}>
        {(value) => {
          const initialOption = optionsByValue().get(value)!;
          // Keep a retiring child safe until For removes its withdrawn key.
          const option = () => optionsByValue().get(value) ?? initialOption;
          const renderedLabel = () => option().visualLabel ?? option().label;
          // Hidden text, because an aria-label has to repeat what the button
          // shows, and "Critical, 11" does not repeat "Critical" beside "11".
          const countedName = () => {
            const entry = option();
            return entry.ariaLabel || entry.visualLabel || entry.count === undefined
              ? undefined
              : `${entry.label}, ${entry.count.toLocaleString()}`;
          };
          const accessibleLabel = () => {
            const entry = option();
            return (
              entry.ariaLabel ?? (entry.visualLabel || countedName() ? undefined : entry.label)
            );
          };
          const iconClass = () =>
            filterButtonGroup.variant() === 'compact'
              ? 'h-3 w-3'
              : 'w-4 h-4 sm:w-[18px] sm:h-[18px]';

          return (
            <button
              type="button"
              aria-label={accessibleLabel()}
              title={option().title}
              onClick={() => filterButtonGroup.handleOptionClick(option())}
              class={getFilterButtonGroupButtonClass(
                filterButtonGroup.variant(),
                filterButtonGroup.isOptionActive(option()),
                filterButtonGroup.isOptionDisabled(option()),
                option().tone,
              )}
              aria-pressed={filterButtonGroup.isOptionActive(option())}
              disabled={filterButtonGroup.isOptionDisabled(option())}
            >
              {option().leading}
              <Show when={option().icon}>
                {(Icon) => <Dynamic component={Icon()} class={iconClass()} />}
              </Show>
              <span class="relative inline-flex items-baseline gap-1.5 whitespace-nowrap">
                <Show when={countedName()}>
                  <span class="sr-only">{countedName()}</span>
                </Show>
                <Show
                  when={option().visualLabel}
                  fallback={
                    filterButtonGroup.variant() === 'prominent' ? (
                      <span aria-hidden={countedName() ? 'true' : undefined}>{option().label}</span>
                    ) : (
                      <>
                        <span
                          class="hidden sm:inline"
                          aria-hidden={countedName() ? 'true' : undefined}
                        >
                          {option().label}
                        </span>
                        <span class="sm:hidden" aria-hidden={countedName() ? 'true' : undefined}>
                          {getFilterButtonGroupCompactLabel(option())}
                        </span>
                      </>
                    )
                  }
                >
                  <span class="inline-flex items-center gap-1">{renderedLabel()}</span>
                </Show>
                <Show when={option().count !== undefined}>
                  <span
                    class="inline-block text-[11px] font-semibold leading-4 tabular-nums"
                    aria-hidden="true"
                  >
                    {option().count!.toLocaleString()}
                  </span>
                </Show>
              </span>
            </button>
          );
        }}
      </For>
    </div>
  );
}

export default FilterButtonGroup;
