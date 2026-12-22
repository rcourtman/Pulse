import { For, Show, createEffect, createMemo, createSignal, createUniqueId } from 'solid-js';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import { formControl, formField, formLabel } from '@/components/shared/Form';

export interface SearchableSelectOption {
  id: string;
  label: string;
}

interface SearchableSelectProps {
  label: string;
  options: readonly SearchableSelectOption[];
  value: string;
  onChange: (id: string) => void;
  /** What one option is, for the empty and overflow lines. */
  optionNoun: string;
  fieldClass?: string;
}

// Enough to scan. Past this, typing is faster than scrolling.
const VISIBLE_OPTION_LIMIT = 50;

export function filterSearchableSelectOptions(
  options: readonly SearchableSelectOption[],
  query: string,
): readonly SearchableSelectOption[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return options;
  return options.filter((option) => {
    const label = option.label.toLowerCase();
    return words.every((word) => label.includes(word));
  });
}

/** A single choice from a list too long for a native select. */
export function SearchableSelect(props: SearchableSelectProps) {
  const id = `searchable-select-${createUniqueId()}`;
  const [open, setOpen] = createSignal(false);
  const [query, setQuery] = createSignal('');
  const [activeIndex, setActiveIndex] = createSignal(0);
  let inputElement: HTMLInputElement | undefined;
  let listElement: HTMLUListElement | undefined;

  const selectedLabel = () =>
    props.options.find((option) => option.id === props.value)?.label ?? props.value;
  const matches = createMemo(() => filterSearchableSelectOptions(props.options, query()));
  const visible = createMemo(() => matches().slice(0, VISIBLE_OPTION_LIMIT));
  const hiddenCount = () => matches().length - visible().length;
  const optionId = (index: number) => `${id}-option-${index}`;

  const openList = () => {
    if (open()) return;
    setQuery('');
    setActiveIndex(
      Math.max(
        0,
        visible().findIndex((option) => option.id === props.value),
      ),
    );
    setOpen(true);
  };
  const closeList = () => {
    setOpen(false);
    setQuery('');
  };
  const choose = (option: SearchableSelectOption | undefined) => {
    if (!option) return;
    closeList();
    if (option.id !== props.value) props.onChange(option.id);
  };

  createEffect(() => {
    if (!open()) return;
    const option = listElement?.querySelector(`#${CSS.escape(optionId(activeIndex()))}`);
    option?.scrollIntoView?.({ block: 'nearest' });
  });

  const handleKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (!open()) {
        openList();
        return;
      }
      const step = event.key === 'ArrowDown' ? 1 : -1;
      setActiveIndex((index) => Math.min(Math.max(index + step, 0), visible().length - 1));
    } else if (event.key === 'Enter' && open()) {
      event.preventDefault();
      choose(visible()[activeIndex()]);
    } else if (event.key === 'Escape' && open()) {
      event.preventDefault();
      event.stopPropagation();
      closeList();
    }
  };

  return (
    <div class={`${formField} relative ${props.fieldClass ?? ''}`}>
      <label class={formLabel} for={id}>
        {props.label}
      </label>
      <div class="relative">
        <input
          ref={inputElement}
          id={id}
          type="text"
          role="combobox"
          autocomplete="off"
          aria-autocomplete="list"
          aria-expanded={open()}
          aria-controls={`${id}-list`}
          aria-activedescendant={
            open() && visible().length > 0 ? optionId(activeIndex()) : undefined
          }
          class={`${formControl} pr-9! text-ellipsis`}
          placeholder={open() ? selectedLabel() : undefined}
          value={open() ? query() : selectedLabel()}
          onClick={openList}
          onInput={(event) => {
            const next = event.currentTarget.value;
            setOpen(true);
            setQuery(next);
            setActiveIndex(0);
          }}
          onKeyDown={handleKeyDown}
          onBlur={closeList}
        />
        <ChevronDownIcon
          class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted"
          aria-hidden="true"
        />
      </div>
      <Show when={open()}>
        <div
          class="absolute inset-x-0 top-full z-30 mt-1 overflow-hidden rounded-md border border-border bg-surface shadow-lg"
          // Keep focus in the field, so a press on the list or its scrollbar
          // does not close it.
          onMouseDown={(event) => event.preventDefault()}
        >
          <ul
            ref={listElement}
            id={`${id}-list`}
            role="listbox"
            aria-label={`${props.label} options`}
            class="max-h-64 overflow-y-auto py-1"
          >
            <For each={visible()}>
              {(option, index) => (
                <li
                  id={optionId(index())}
                  role="option"
                  aria-selected={option.id === props.value}
                  class={`flex min-h-11 cursor-pointer items-center px-3 py-1.5 text-sm wrap-anywhere sm:min-h-0 ${
                    index() === activeIndex()
                      ? 'bg-blue-50 text-blue-700 dark:bg-blue-950/60 dark:text-blue-200'
                      : 'text-base-content hover:bg-surface-hover'
                  } ${option.id === props.value ? 'font-medium' : ''}`}
                  onClick={() => choose(option)}
                >
                  {option.label}
                </li>
              )}
            </For>
          </ul>
          <Show when={visible().length === 0 || hiddenCount() > 0}>
            <p role="status" class="border-t border-border px-3 py-2 text-xs text-muted">
              {visible().length === 0
                ? `No ${props.optionNoun} matches.`
                : `${hiddenCount().toLocaleString()} more. Type to narrow the list.`}
            </p>
          </Show>
        </div>
      </Show>
    </div>
  );
}
