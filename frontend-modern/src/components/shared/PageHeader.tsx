import { JSX, Show, createEffect, onCleanup, splitProps } from 'solid-js';
import { useKioskMode } from '@/hooks/useKioskMode';
import { claimPageTitle } from '@/stores/pageTitle';

type PageHeaderProps = {
  id?: string;
  title: JSX.Element;
  description?: JSX.Element;
  descriptionVisibility?: 'desktop' | 'always';
  titleMeta?: JSX.Element;
  actions?: JSX.Element;
  class?: string;
  titleClass?: string;
  descriptionClass?: string;
} & Omit<JSX.HTMLAttributes<HTMLDivElement>, 'title'>;

export function PageHeader(props: PageHeaderProps) {
  const [local, rest] = splitProps(props, [
    'id',
    'title',
    'description',
    'descriptionVisibility',
    'titleMeta',
    'actions',
    'class',
    'titleClass',
    'descriptionClass',
  ]);

  const kioskMode = useKioskMode();

  // Name the page in the browser tab. AppLayout falls back to the section name
  // when the title is rich JSX or the header leaves.
  createEffect(() => {
    if (typeof local.title !== 'string') return;
    const title = local.title.trim();
    if (!title) return;
    onCleanup(claimPageTitle(title));
  });

  const descriptionClass = () =>
    local.descriptionVisibility === 'always'
      ? `mt-1 text-sm font-medium text-muted ${local.descriptionClass ?? ''}`.trim()
      : `mt-1 hidden text-sm font-medium text-muted sm:block ${local.descriptionClass ?? ''}`.trim();

  return (
    <Show when={!kioskMode()}>
      <div
        data-page-header=""
        class={`flex flex-row items-start justify-between gap-2 sm:gap-4 ${local.class ?? ''}`.trim()}
        {...rest}
      >
        <div class="min-w-0">
          <div class="flex items-center gap-3">
            <h1
              id={local.id}
              class={`text-xl font-normal text-heading sm:text-2xl ${local.titleClass ?? ''}`.trim()}
            >
              {local.title}
            </h1>
            <Show when={local.titleMeta}>{local.titleMeta}</Show>
          </div>
          <Show when={local.description}>
            <p class={descriptionClass()}>{local.description}</p>
          </Show>
        </div>
        <Show when={local.actions}>
          <div class="w-auto shrink-0">{local.actions}</div>
        </Show>
      </div>
    </Show>
  );
}

export default PageHeader;
