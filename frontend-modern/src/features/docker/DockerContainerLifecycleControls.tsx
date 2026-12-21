import {
  For,
  Match,
  Show,
  Suspense,
  Switch,
  createEffect,
  createMemo,
  createSignal,
  lazy,
  onCleanup,
  type Component,
} from 'solid-js';
import { Portal } from 'solid-js/web';
import Loader2Icon from 'lucide-solid/icons/loader-2';
import MoreHorizontalIcon from 'lucide-solid/icons/more-horizontal';
import PlayIcon from 'lucide-solid/icons/play';
import RotateCwIcon from 'lucide-solid/icons/rotate-cw';
import SquareIcon from 'lucide-solid/icons/square';
import TerminalIcon from 'lucide-solid/icons/terminal';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import {
  extractHostCommandAccessContext,
  type EnableRemoteCommandsTarget,
} from '@/components/shared/hostCommandAccessContext';

const EnableRemoteCommandsDialog = lazy(
  () => import('@/components/shared/EnableRemoteCommandsDialog'),
);
import { hideTooltip, showPressedTooltip } from '@/components/shared/Tooltip';
import { useMenuButton } from '@/components/shared/useMenuButton';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteOrgSettings } from '@/stores/sessionSettingsCapabilities';
import type { ActionDetailResponse } from '@/types/actionAudit';
import type { Resource } from '@/types/resource';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  dockerContainerLifecycleActions,
  dockerContainerLifecycleName,
  dockerContainerRuntimeLabel,
  dockerVPNStart,
  getDockerContainerLifecycleDisabledReason,
  getDockerContainerLifecycleDisplayReason,
  getDockerContainerLifecycleDisplayReasons,
  getFirstHostCommandsDisabledLifecycleAction,
  isDockerContainerLifecycleHostCommandsDisabled,
  type DockerContainerLifecycleAction,
} from './dockerContainerLifecycleActions';

type DockerContainerLifecycleSurface = 'docker-page' | 'resource-detail';
type DockerContainerLifecycleSettledContext = {
  action: DockerContainerLifecycleAction;
  actionId: string;
  resource: Resource;
};
type DockerContainerLifecycleControlsProps = {
  resource: Resource;
  host?: Resource | null;
  class?: string;
  surface?: DockerContainerLifecycleSurface;
  collapsed?: boolean;
  onActionSettled?: (context: DockerContainerLifecycleSettledContext) => void | Promise<void>;
};

const buttonBaseClass =
  'inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-sm border text-muted transition-colors focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/60 focus-visible:ring-offset-1 focus-visible:ring-offset-surface sm:h-7 sm:w-7';
const enabledButtonClass =
  'border-border-subtle bg-surface hover:border-blue-400 hover:bg-blue-50 hover:text-blue-700 dark:hover:bg-blue-950/40 dark:hover:text-blue-300';
const disabledButtonClass = 'cursor-not-allowed border-border-subtle bg-surface-alt opacity-55';
const enableCommandsButtonClass =
  'cursor-pointer border-border-subtle bg-surface-alt opacity-65 hover:border-amber-400/80 hover:bg-amber-50/70 hover:text-amber-700 hover:opacity-100 dark:hover:bg-amber-950/35 dark:hover:text-amber-300';
const runningButtonClass =
  'cursor-wait border-blue-400 bg-blue-50 text-blue-700 dark:bg-blue-950/40';

const newRequestId = (): string =>
  typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `docker-container-action-${Date.now()}-${Math.random().toString(16).slice(2)}`;

const iconForAction = (action: DockerContainerLifecycleAction): Component<{ class?: string }> => {
  switch (action) {
    case 'start':
      return PlayIcon;
    case 'stop':
      return SquareIcon;
    case 'restart':
      return RotateCwIcon;
  }
};

const surfaceLabel = (surface?: DockerContainerLifecycleSurface): string =>
  surface === 'resource-detail' ? 'resource details' : 'Docker page';
const requestedByForSurface = (surface?: DockerContainerLifecycleSurface): string =>
  surface === 'resource-detail' ? 'ui:resource-detail' : 'ui:docker-page';

export const DockerContainerLifecycleControls: Component<DockerContainerLifecycleControlsProps> = (
  props,
) => {
  const [planningAction, setPlanningAction] = createSignal<DockerContainerLifecycleAction | null>(
    null,
  );
  const [reviewAction, setReviewAction] = createSignal<DockerContainerLifecycleAction | null>(null);
  const [reviewDetail, setReviewDetail] = createSignal<ActionDetailResponse | null>(null);
  const [lastError, setLastError] = createSignal('');
  const [menuOpen, setMenuOpen] = createSignal(false);
  const [menuPosition, setMenuPosition] = createSignal({ left: 0, top: 0 });
  const [enableCommandsAction, setEnableCommandsAction] =
    createSignal<DockerContainerLifecycleAction | null>(null);
  let menuTriggerRef: HTMLButtonElement | undefined;
  let menuRef: HTMLDivElement | undefined;
  let lastEnableTriggerRef: HTMLElement | undefined;
  const menuButton = useMenuButton({
    isOpen: menuOpen,
    setOpen: setMenuOpen,
    trigger: () => menuTriggerRef,
    menu: () => menuRef,
  });

  const updateMenuPosition = () => {
    if (!menuTriggerRef || typeof window === 'undefined') return;
    const rect = menuTriggerRef.getBoundingClientRect();
    const menuWidth = 208;
    // Reasons make the height vary, and the portal mounts just after this first runs.
    const menuHeight = menuRef?.offsetHeight || 132;
    const fitsBelow = rect.bottom + 4 + menuHeight + 8 <= window.innerHeight;
    setMenuPosition({
      left: Math.max(8, Math.min(window.innerWidth - menuWidth - 8, rect.right - menuWidth)),
      top: fitsBelow ? rect.bottom + 4 : Math.max(8, rect.top - menuHeight - 4),
    });
  };

  const isReadOnly = () => presentationPolicyIsReadOnly();
  const vpn = createMemo(() => dockerVPNStart(props.resource));
  const actions = () => dockerContainerLifecycleActions(props.resource);
  const actionLabel = (action: DockerContainerLifecycleAction, label: string) =>
    action === 'start' && vpn() ? 'Retry start' : label;

  createEffect(() => {
    if (isReadOnly() && menuOpen()) {
      menuButton.closeMenu(false);
    }
  });

  createEffect(() => {
    if (!menuOpen() || typeof window === 'undefined') return;
    updateMenuPosition();
    queueMicrotask(updateMenuPosition);
    const closeOnOutsidePointer = (event: PointerEvent) => {
      const target = event.target;
      if (target instanceof Element && target.closest('[data-docker-lifecycle-menu-root]')) return;
      menuButton.closeMenu();
    };
    window.addEventListener('resize', updateMenuPosition);
    window.addEventListener('scroll', updateMenuPosition, true);
    document.addEventListener('pointerdown', closeOnOutsidePointer);
    onCleanup(() => {
      window.removeEventListener('resize', updateMenuPosition);
      window.removeEventListener('scroll', updateMenuPosition, true);
      document.removeEventListener('pointerdown', closeOnOutsidePointer);
    });
  });

  const prepareLifecycleReview = async (
    action: DockerContainerLifecycleAction,
    options?: { bypassReadinessCheck?: boolean },
  ) => {
    if (isReadOnly() || (action === 'start' && vpn()?.ready === false)) return;
    const disabledReason = options?.bypassReadinessCheck
      ? undefined
      : getDockerContainerLifecycleDisabledReason(props.resource, action);
    if (disabledReason || planningAction()) return;
    const containerName = dockerContainerLifecycleName(props.resource);
    const runtimeLabel = dockerContainerRuntimeLabel(props.resource);
    const reason =
      action === 'start' && vpn()?.ready
        ? `Retry starting ${containerName} after Gluetun recovered. Only this container will start. Pulse checks the VPN again before starting it.`
        : `${action} ${runtimeLabel} container ${containerName} from the ${surfaceLabel(props.surface)}.`;
    setPlanningAction(action);
    setLastError('');
    try {
      const plan = await ResourceActionsAPI.planAction({
        requestId: newRequestId(),
        resourceId: props.resource.id,
        capabilityName: action,
        params: {},
        reason,
        requestedBy: requestedByForSurface(props.surface),
      });
      if (!plan.allowed) throw new Error(plan.message || 'Pulse refused the action plan.');
      setReviewAction(action);
      setReviewDetail(await ResourceActionsAPI.getAction(plan.actionId));
    } catch (error) {
      const message =
        error instanceof Error && error.message.trim()
          ? error.message.trim()
          : 'Action review could not be prepared.';
      setLastError(message);
      notificationStore.error(message);
    } finally {
      setPlanningAction(null);
    }
  };

  const hostCommandContext = createMemo(() =>
    extractHostCommandAccessContext(props.host, {
      hostName:
        asTrimmedString(props.resource.docker?.hostname) ||
        asTrimmedString(props.resource.parentName) ||
        undefined,
      agentId:
        asTrimmedString(props.resource.docker?.agentId) ||
        asTrimmedString(props.resource.docker?.hostSourceId) ||
        undefined,
    }),
  );
  // POST /api/agent-install-command requires RequireOrgAdmin + settings:write.
  const canManageHostCommands = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteOrgSettings();
  const isCommandsDisabledForAction = (action: DockerContainerLifecycleAction) =>
    isDockerContainerLifecycleHostCommandsDisabled(
      props.resource,
      action,
      hostCommandContext().commandsEnabled,
    );
  const firstCommandsDisabledAction = createMemo(() =>
    getFirstHostCommandsDisabledLifecycleAction(
      props.resource,
      hostCommandContext().commandsEnabled,
    ),
  );
  const enableCommandsTarget = createMemo<EnableRemoteCommandsTarget | null>(() => {
    const action = enableCommandsAction();
    if (!action) return null;
    return {
      ...hostCommandContext(),
      hostResourceId: hostCommandContext().hostResourceId || props.resource.parentId || undefined,
      containerName: dockerContainerLifecycleName(props.resource),
      actionKind: action,
    };
  });
  const disabledReasons = () =>
    getDockerContainerLifecycleDisplayReasons(props.resource, {
      hostName: hostCommandContext().hostName,
      hostCommandsEnabled: hostCommandContext().commandsEnabled,
    });
  const reasonsId = () => `${menuButton.menuId}-reasons`;

  const titleForAction = (action: DockerContainerLifecycleAction, label: string): string => {
    const disabledReason = getDockerContainerLifecycleDisplayReason(props.resource, action, {
      hostName: hostCommandContext().hostName,
      hostCommandsEnabled: hostCommandContext().commandsEnabled,
    });
    const containerName = dockerContainerLifecycleName(props.resource);
    if (disabledReason) {
      if (isCommandsDisabledForAction(action) && canManageHostCommands()) {
        return `${label} unavailable: ${disabledReason} Click to enable.`;
      }
      return `${label} unavailable: ${disabledReason}`;
    }
    if (planningAction() === action) return `Preparing review for ${action} ${containerName}`;
    if (lastError()) return `${label} ${containerName}. Last error: ${lastError()}`;
    if (action === 'start' && vpn()?.ready)
      return `Retry start for ${containerName}. ${vpn()?.reason}`;
    return `Review ${action} for ${containerName}`;
  };

  const openEnableCommandsFor = (
    action: DockerContainerLifecycleAction,
    trigger?: HTMLElement | null,
  ) => {
    lastEnableTriggerRef = trigger ?? undefined;
    hideTooltip();
    setEnableCommandsAction(action);
  };

  return (
    <Show
      when={!isReadOnly()}
      fallback={
        props.surface === 'resource-detail' ? null : (
          <span
            class="text-xs text-muted"
            data-docker-lifecycle-readonly="true"
            aria-label="Container actions unavailable in read-only mode"
            title="Container actions are disabled in read-only mode"
          >
            —
          </span>
        )
      }
    >
      <div
        class={`inline-flex items-center justify-center gap-1 ${props.class ?? ''}`.trim()}
        data-prevent-toggle
        data-docker-container-actions-surface={props.surface ?? 'docker-page'}
        data-docker-lifecycle-menu-root
      >
        <Show
          when={props.collapsed}
          fallback={
            <For each={actions()}>
              {(spec) => {
                const unavailable = () =>
                  Boolean(getDockerContainerLifecycleDisabledReason(props.resource, spec.action));
                const canEnable = () =>
                  unavailable() &&
                  isCommandsDisabledForAction(spec.action) &&
                  canManageHostCommands();
                const busy = () => planningAction() !== null && planningAction() !== spec.action;
                const Icon = iconForAction(spec.action);
                const title = createMemo(() =>
                  titleForAction(spec.action, actionLabel(spec.action, spec.label)),
                );
                let dismissReason: (() => void) | undefined;
                createEffect(() => {
                  title();
                  onCleanup(() => dismissReason?.());
                });
                return (
                  <button
                    type="button"
                    class={`${buttonBaseClass} ${vpn() ? 'w-auto! gap-1 px-2 text-xs font-medium whitespace-nowrap' : ''} ${
                      planningAction() === spec.action
                        ? runningButtonClass
                        : canEnable() && !busy()
                          ? enableCommandsButtonClass
                          : unavailable() || busy()
                            ? disabledButtonClass
                            : enabledButtonClass
                    }`}
                    disabled={busy()}
                    // Not `disabled`, which would swallow the tap that asks why or opens setup.
                    aria-disabled={unavailable() && !canEnable() ? 'true' : undefined}
                    aria-haspopup={canEnable() ? 'dialog' : undefined}
                    title={title()}
                    aria-label={title()}
                    data-docker-container-action={spec.action}
                    data-enable-remote-commands-trigger={canEnable() ? spec.action : undefined}
                    onMouseDown={(event) => event.stopPropagation()}
                    onMouseLeave={() => hideTooltip()}
                    onBlur={() => hideTooltip()}
                    onKeyDown={(event) => event.stopPropagation()}
                    onClick={(event) => {
                      event.stopPropagation();
                      if (canEnable()) {
                        openEnableCommandsFor(spec.action, event.currentTarget);
                        return;
                      }
                      if (unavailable()) {
                        dismissReason = showPressedTooltip(title(), event.currentTarget);
                        return;
                      }
                      void prepareLifecycleReview(spec.action);
                    }}
                  >
                    <Switch>
                      <Match when={planningAction() === spec.action}>
                        <Loader2Icon class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                      </Match>
                      <Match when={true}>
                        <Icon class="h-3.5 w-3.5" aria-hidden="true" />
                      </Match>
                    </Switch>
                    <Show when={vpn()}>{actionLabel(spec.action, spec.label)}</Show>
                  </button>
                );
              }}
            </For>
          }
        >
          {/* The 28px menu button overhangs the row by 2px each way, so it no
            longer sets a 37px row height beside the 33px rows of every other
            table. */}
          <button
            ref={menuTriggerRef}
            type="button"
            id={menuButton.triggerId}
            class={`-my-0.5 inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-sm border ${enabledButtonClass}`}
            title={`Container actions for ${dockerContainerLifecycleName(props.resource)}`}
            aria-label={`Container actions for ${dockerContainerLifecycleName(props.resource)}`}
            aria-haspopup="menu"
            aria-expanded={menuOpen() ? 'true' : 'false'}
            aria-controls={menuButton.menuId}
            onMouseDown={(event) => event.stopPropagation()}
            onKeyDown={(event) => {
              event.stopPropagation();
              menuButton.handleTriggerKeyDown(event);
            }}
            onClick={(event) => {
              event.stopPropagation();
              updateMenuPosition();
              menuButton.toggleMenu();
            }}
          >
            <MoreHorizontalIcon class="h-4 w-4" aria-hidden="true" />
          </button>

          <Show when={menuOpen()}>
            <Portal mount={document.body}>
              <div
                ref={menuRef}
                id={menuButton.menuId}
                data-prevent-toggle
                data-docker-lifecycle-menu-root
                role="menu"
                aria-labelledby={menuButton.triggerId}
                aria-describedby={disabledReasons().length > 0 ? reasonsId() : undefined}
                class="fixed z-9999 w-52 rounded-md border border-border bg-surface p-1 text-left shadow-lg"
                style={{ left: `${menuPosition().left}px`, top: `${menuPosition().top}px` }}
                onMouseDown={(event) => event.stopPropagation()}
                onClick={(event) => event.stopPropagation()}
                onKeyDown={(event) => {
                  event.stopPropagation();
                  menuButton.handleMenuKeyDown(event);
                }}
              >
                <Show when={vpn()?.ready}>
                  <p class="px-2 py-1 text-xs text-muted">{vpn()?.reason}</p>
                </Show>
                <For each={actions()}>
                  {(spec) => {
                    const disabled = () =>
                      Boolean(
                        getDockerContainerLifecycleDisabledReason(props.resource, spec.action),
                      ) ||
                      (planningAction() !== null && planningAction() !== spec.action);
                    const Icon = iconForAction(spec.action);
                    return (
                      <button
                        type="button"
                        role="menuitem"
                        tabindex="-1"
                        class="flex w-full items-center gap-2 rounded-sm px-2 py-2 text-left text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/60 disabled:cursor-not-allowed disabled:opacity-50"
                        disabled={disabled()}
                        title={titleForAction(spec.action, actionLabel(spec.action, spec.label))}
                        aria-label={titleForAction(
                          spec.action,
                          actionLabel(spec.action, spec.label),
                        )}
                        data-docker-container-action={spec.action}
                        onClick={(event) => {
                          event.stopPropagation();
                          menuButton.closeMenu(true);
                          void prepareLifecycleReview(spec.action);
                        }}
                      >
                        <Show
                          when={planningAction() === spec.action}
                          fallback={<Icon class="h-3.5 w-3.5" aria-hidden="true" />}
                        >
                          <Loader2Icon class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                        </Show>
                        <span>{actionLabel(spec.action, spec.label)}</span>
                      </button>
                    );
                  }}
                </For>
                <Show when={disabledReasons().length > 0}>
                  <div
                    id={reasonsId()}
                    class="mt-1 space-y-1 border-t border-border-subtle px-2 pt-1.5 pb-1 text-[11px] leading-snug text-muted"
                    data-docker-lifecycle-disabled-reasons
                  >
                    <For each={disabledReasons()}>{(reason) => <div>{reason}</div>}</For>
                  </div>
                </Show>
                <Show when={canManageHostCommands() ? firstCommandsDisabledAction() : undefined}>
                  {(action) => (
                    <button
                      type="button"
                      role="menuitem"
                      tabindex="-1"
                      class="mt-1 flex w-full items-center gap-2 rounded-sm border-t border-border-subtle px-2 py-2 text-left text-xs font-medium text-amber-700 transition-colors hover:bg-amber-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500/60 dark:text-amber-300 dark:hover:bg-amber-950/35"
                      data-enable-remote-commands-trigger="menu"
                      onClick={(event) => {
                        event.stopPropagation();
                        menuButton.closeMenu(false);
                        openEnableCommandsFor(action(), menuTriggerRef);
                      }}
                    >
                      <TerminalIcon class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>Enable remote commands</span>
                    </button>
                  )}
                </Show>
              </div>
            </Portal>
          </Show>
        </Show>
        <Show when={Boolean(enableCommandsAction())}>
          <Suspense>
            <EnableRemoteCommandsDialog
              isOpen={Boolean(enableCommandsAction())}
              target={enableCommandsTarget()}
              commandsEnabled={hostCommandContext().commandsEnabled}
              onClose={() => setEnableCommandsAction(null)}
              onContinue={() => {
                const action = enableCommandsAction();
                if (action) {
                  void prepareLifecycleReview(action, { bypassReadinessCheck: true });
                }
              }}
              returnFocus={() => lastEnableTriggerRef}
            />
          </Suspense>
        </Show>
        <ActionReviewDialog
          detail={reviewDetail()}
          onClose={() => setReviewDetail(null)}
          onChanged={async (detail) => {
            setReviewDetail(detail);
            const action = reviewAction();
            if (
              !action ||
              !['completed', 'failed', 'rejected', 'expired'].includes(detail.audit.state)
            )
              return;
            try {
              await props.onActionSettled?.({
                action,
                actionId: detail.audit.id,
                resource: props.resource,
              });
            } catch {
              notificationStore.warning(
                'Action recorded. Refresh container inventory to see the latest state.',
              );
            }
          }}
        />
      </div>
    </Show>
  );
};

export default DockerContainerLifecycleControls;
