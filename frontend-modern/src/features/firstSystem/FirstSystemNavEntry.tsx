import { A, useLocation } from '@solidjs/router';
import PlusIcon from 'lucide-solid/icons/plus';
import { START_PATH } from '@/routing/resourceLinks';

const LABEL = 'Get started';

const useCurrent = () => {
  const location = useLocation();
  return () => (location.pathname.replace(/\/+$/, '') === START_PATH ? 'page' : undefined);
};

/** The way back to the first page from Settings, where the navigation is otherwise empty. */
export function FirstSystemNavEntry() {
  const current = useCurrent();
  return (
    <A
      href={START_PATH}
      aria-current={current()}
      class={`tab relative flex cursor-pointer select-none items-center gap-1 whitespace-nowrap rounded-t border border-transparent px-1 py-1.5 text-xs font-medium transition-colors focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-blue-500 xl:px-2 xl:text-sm 2xl:gap-1.5 2xl:px-3 ${
        current()
          ? 'border-border border-b border-b-surface bg-surface font-semibold text-blue-600 shadow-xs dark:text-blue-400'
          : 'text-muted hover:bg-surface-hover hover:text-base-content'
      }`}
    >
      <PlusIcon class="tab-icon h-4 w-4 shrink-0" aria-hidden="true" />
      <span>{LABEL}</span>
    </A>
  );
}

/** The same on narrow screens, in the header. */
export function FirstSystemHeaderEntry() {
  const current = useCurrent();
  return (
    <A
      href={START_PATH}
      aria-current={current()}
      class="inline-flex h-9 items-center gap-1.5 whitespace-nowrap rounded-md border border-border bg-surface px-2.5 text-xs font-medium text-base-content hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 aria-[current=page]:border-blue-500"
    >
      <PlusIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
      <span>{LABEL}</span>
    </A>
  );
}
