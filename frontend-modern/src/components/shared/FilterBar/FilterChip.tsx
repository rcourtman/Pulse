import {
  Component,
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  on,
  onCleanup,
} from 'solid-js';
import XIcon from 'lucide-solid/icons/x';
import CheckIcon from 'lucide-solid/icons/check';
import SearchIcon from 'lucide-solid/icons/search';
import { clearFilter, formatFilterChipValue, type FilterDef } from './filterCatalog';

interface FilterChipProps {
  filter: FilterDef;
}

const matchesQuery = (label: string, query: string): boolean => label.toLowerCase().includes(query);

export const FilterChip: Component<FilterChipProps> = (props) => {
  const [open, setOpen] = createSignal(false);
  const [query, setQuery] = createSignal('');
  const [activeIndex, setActiveIndex] = createSignal(0);
  const listId = createUniqueId();
  const optionId = (index: number) => `${listId}-option-${index}`;
  let containerRef: HTMLDivElement | undefined;
  let triggerRef: HTMLButtonElement | undefined;
  let listRef: HTMLDivElement | undefined;
  let searchInputRef: HTMLInputElement | undefined;

  // Closing removes the focused field, which would send the next Tab back to
  // the top of the page.
  const closeAndRestoreFocus = () => {
    setOpen(false);
    triggerRef?.focus({ preventScroll: true });
  };

  const handleClickOutside = (event: MouseEvent) => {
    if (containerRef && !containerRef.contains(event.target as Node)) {
      setOpen(false);
    }
  };

  const handleEscape = (event: KeyboardEvent) => {
    if (event.key !== 'Escape') return;
    if (containerRef?.contains(document.activeElement)) closeAndRestoreFocus();
    else setOpen(false);
  };

  createEffect(() => {
    if (!open()) return;
    document.addEventListener('mousedown', handleClickOutside);
    document.addEventListener('keydown', handleEscape);
    onCleanup(() => {
      document.removeEventListener('mousedown', handleClickOutside);
      document.removeEventListener('keydown', handleEscape);
    });
  });

  // Reset search + active index whenever the popover opens; auto-focus the
  // search input so typing narrows the value list immediately.
  createEffect(
    on(open, (isOpen) => {
      setQuery('');
      setActiveIndex(0);
      if (isOpen) {
        queueMicrotask(() => searchInputRef?.focus());
      }
    }),
  );

  const filteredOptions = createMemo(() => {
    const q = query().trim().toLowerCase();
    const all = props.filter.options();
    if (!q) return all;
    return all.filter((option) => matchesQuery(option.label, q));
  });

  // Clamp active index when the option list narrows.
  createEffect(() => {
    const length = filteredOptions().length;
    if (length === 0) {
      if (activeIndex() !== 0) setActiveIndex(0);
      return;
    }
    if (activeIndex() >= length) setActiveIndex(length - 1);
  });

  const commitActive = () => {
    const options = filteredOptions();
    if (options.length === 0) return;
    const index = Math.max(0, Math.min(activeIndex(), options.length - 1));
    const option = options[index];
    if (!option) return;
    props.filter.setValue(option.value);
    closeAndRestoreFocus();
  };

  const handleSearchKeyDown = (event: KeyboardEvent) => {
    const length = filteredOptions().length;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      if (length === 0) return;
      setActiveIndex((index) => (index + 1) % length);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      if (length === 0) return;
      setActiveIndex((index) => (index - 1 + length) % length);
    } else if (event.key === 'Enter') {
      event.preventDefault();
      commitActive();
    }
  };

  createEffect(() => {
    if (!open()) return;
    listRef
      ?.querySelector(`#${CSS.escape(optionId(activeIndex()))}`)
      ?.scrollIntoView?.({ block: 'nearest' });
  });

  // Seed activeIndex on the currently-selected option when the popover opens
  // so Enter without further typing keeps the existing value (no-op) rather
  // than picking the first option in the list.
  createEffect(
    on(open, (isOpen) => {
      if (!isOpen) return;
      const options = filteredOptions();
      const selectedIndex = options.findIndex((option) => option.value === props.filter.value());
      if (selectedIndex >= 0) setActiveIndex(selectedIndex);
    }),
  );

  return (
    <div
      ref={containerRef}
      class="relative inline-flex"
      classList={{ 'min-w-0 max-w-full': props.filter.wrapValue }}
    >
      <div
        class="inline-flex items-center rounded-full border border-blue-200 bg-blue-50 text-xs dark:border-blue-900/25 dark:bg-blue-950/40"
        classList={{ 'min-w-0': props.filter.wrapValue }}
      >
        <button
          ref={triggerRef}
          type="button"
          onClick={() => setOpen((value) => !value)}
          aria-haspopup="dialog"
          aria-expanded={open()}
          classList={{ 'min-w-0 text-left': props.filter.wrapValue }}
          class="inline-flex items-center gap-1 rounded-l-full py-0.5 pl-2 pr-1 text-base-content hover:bg-blue-100/70 dark:hover:bg-blue-900/40"
        >
          <span class="text-muted">{props.filter.label}:</span>
          <span class="font-medium" classList={{ 'min-w-0 wrap-anywhere': props.filter.wrapValue }}>
            {formatFilterChipValue(props.filter)}
          </span>
        </button>
        <button
          type="button"
          onClick={() => clearFilter(props.filter)}
          aria-label={`Remove ${props.filter.label} filter`}
          classList={{ 'shrink-0': props.filter.wrapValue }}
          class="relative rounded-r-full py-0.5 pr-2 pl-1 after:absolute after:-inset-y-1 after:inset-x-0 text-muted hover:bg-blue-100 hover:text-base-content dark:hover:bg-blue-900/50"
        >
          <XIcon class="h-3 w-3" />
        </button>
      </div>

      <Show when={open()}>
        <div
          role="dialog"
          aria-label={props.filter.label}
          class="absolute left-0 top-[calc(100%+0.25rem)] z-50 w-56 max-w-[calc(100vw-2rem)] rounded-md border border-border bg-surface shadow-lg"
        >
          <div class="border-b border-border-subtle px-3 py-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted">
            {props.filter.label}
          </div>
          <div class="relative border-b border-border-subtle">
            <SearchIcon class="pointer-events-none absolute left-2.5 top-1/2 h-3 w-3 -translate-y-1/2 text-muted" />
            <input
              ref={searchInputRef}
              type="text"
              role="combobox"
              autocomplete="off"
              aria-autocomplete="list"
              aria-expanded={filteredOptions().length > 0}
              aria-controls={listId}
              aria-activedescendant={
                filteredOptions().length > 0 ? optionId(activeIndex()) : undefined
              }
              value={query()}
              onInput={(event) => setQuery(event.currentTarget.value)}
              onKeyDown={handleSearchKeyDown}
              placeholder="Filter values..."
              aria-label={`Filter ${props.filter.label} values`}
              class="w-full bg-transparent py-1.5 pl-7 pr-2 text-xs text-base-content placeholder-muted outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:rounded-sm"
            />
          </div>
          <Show when={filteredOptions().length === 0}>
            <div role="status" class="px-3 py-3 text-xs text-muted">
              No values match.
            </div>
          </Show>
          <Show when={filteredOptions().length > 0}>
            <div
              ref={listRef}
              id={listId}
              role="listbox"
              aria-label={`${props.filter.label} values`}
              class="max-h-64 overflow-y-auto py-1"
            >
              <For each={filteredOptions()}>
                {(option, index) => {
                  const isSelected = () => props.filter.value() === option.value;
                  const isActive = () => activeIndex() === index();
                  return (
                    <button
                      type="button"
                      id={optionId(index())}
                      role="option"
                      tabIndex={-1}
                      aria-selected={isSelected()}
                      onMouseEnter={() => setActiveIndex(index())}
                      onClick={() => {
                        props.filter.setValue(option.value);
                        closeAndRestoreFocus();
                      }}
                      class={`flex w-full items-center justify-between px-3 py-1.5 text-left text-xs text-base-content hover:bg-surface-hover ${
                        isActive() ? 'bg-surface-hover' : ''
                      }`}
                    >
                      <span
                        class={isSelected() ? 'font-medium' : ''}
                        classList={{ 'min-w-0 wrap-anywhere': props.filter.wrapValue }}
                      >
                        {option.label}
                      </span>
                      <Show when={isSelected()}>
                        <CheckIcon class="h-3 w-3 text-blue-600 dark:text-blue-400" />
                      </Show>
                    </button>
                  );
                }}
              </For>
            </div>
          </Show>
        </div>
      </Show>
    </div>
  );
};
