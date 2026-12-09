import ChevronUpIcon from 'lucide-solid/icons/chevron-up';
import { children, createMemo, Show, splitProps, type JSX } from 'solid-js';

export interface ObjectDrawerHeaderProps extends JSX.HTMLAttributes<HTMLDivElement> {
  actions?: JSX.Element;
  children: JSX.Element;
  collapseLabel: string;
  onCollapse: () => void;
}

function isRenderableActionNode(item: JSX.Element): boolean {
  if (item == null || typeof item === 'boolean') return false;
  if (typeof item === 'string') return item.trim().length > 0;
  if (typeof item === 'object' && 'nodeType' in item) {
    const node = item as Node;
    if (node.nodeType === 8) return false; // COMMENT_NODE
    if (node.nodeType === 3) return (node.textContent ?? '').trim().length > 0; // TEXT_NODE
  }
  return true;
}

function isSingleInlineAction(items: JSX.Element[]): boolean {
  if (items.length !== 1) return false;
  const [only] = items;
  if (typeof only === 'object' && only !== null && 'nodeType' in only) {
    const node = only as Node;
    if (node.nodeType === 1) {
      const tag = (node as Element).tagName.toUpperCase();
      return tag === 'A' || tag === 'BUTTON';
    }
  }
  return false;
}

export interface ObjectDrawerCollapseButtonProps {
  collapseLabel: string;
  onCollapse: () => void;
  class?: string;
}

export function ObjectDrawerCollapseButton(props: ObjectDrawerCollapseButtonProps) {
  return (
    <button
      type="button"
      onClick={() => props.onCollapse()}
      aria-label={props.collapseLabel}
      title={props.collapseLabel}
      class={`inline-flex h-9 w-9 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:h-7 sm:w-7 ${props.class ?? ''}`.trim()}
    >
      <ChevronUpIcon class="h-4 w-4" aria-hidden="true" />
    </button>
  );
}

export function ObjectDrawerHeader(props: ObjectDrawerHeaderProps) {
  const [local, rest] = splitProps(props, [
    'actions',
    'children',
    'class',
    'collapseLabel',
    'onCollapse',
  ]);
  const resolvedActions = children(() => local.actions);
  const actionItems = createMemo(() => resolvedActions.toArray().filter(isRenderableActionNode));
  const hasActions = () => actionItems().length > 0;
  // Keep a single compact link/button (such as "Open") inline beside the title
  // on phones, while wrapping multi-action groups or action containers onto a
  // second row below 640px so host identity is never crushed vertically.
  const wrapActionsOnMobile = () => hasActions() && !isSingleInlineAction(actionItems());

  return (
    <div
      {...rest}
      class={`relative -m-1 flex min-h-9 min-w-0 items-start justify-between rounded-md p-1 sm:min-h-7 ${
        wrapActionsOnMobile() ? 'flex-wrap gap-x-3 gap-y-1.5 sm:flex-nowrap' : 'gap-3'
      } ${local.class ?? ''}`.trim()}
    >
      <button
        type="button"
        class="absolute inset-0 z-0 cursor-pointer rounded-md transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
        onClick={local.onCollapse}
        aria-label={local.collapseLabel}
        title={local.collapseLabel}
      />
      <div class="pointer-events-none relative z-10 min-w-0 flex-1">{local.children}</div>
      <Show when={hasActions()}>
        <div
          data-object-drawer-header-actions
          class={
            wrapActionsOnMobile()
              ? 'pointer-events-none relative z-10 order-3 flex w-full shrink-0 flex-wrap items-center gap-1.5 sm:order-none sm:w-auto sm:flex-nowrap *:pointer-events-auto'
              : 'pointer-events-none relative z-10 flex shrink-0 items-center gap-1.5 *:pointer-events-auto'
          }
        >
          {actionItems()}
        </div>
      </Show>
      <ChevronUpIcon
        class="pointer-events-none relative z-10 mt-1 h-4 w-4 shrink-0 text-muted sm:mt-0.5"
        aria-hidden="true"
      />
    </div>
  );
}
