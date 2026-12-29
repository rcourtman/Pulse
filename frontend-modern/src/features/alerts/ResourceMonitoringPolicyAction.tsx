import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import { Portal } from 'solid-js/web';

import {
  type ResourceLifecycleState,
  type ResourceMonitoringMode,
  type ResourceOperatorState,
  buildResourceOperatorStateInput,
  getResourceOperatorState,
  setResourceOperatorState,
} from '@/api/resourceOperatorState';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { getAPIReadAccessErrorMessage } from '@/utils/apiAccessError';
import { getOrgID } from '@/utils/apiClient';
import { describeResourceInventoryOwnership } from '@/utils/resourceMonitoringPolicy';
import { getServerNow } from '@/utils/relativeTimeClock';
import { useMenuButton } from '@/components/shared/useMenuButton';

interface ResourceMonitoringPolicyActionProps {
  resourceId: string;
  resourceName: string;
  resourceType?: string;
  platformType?: string;
  onPolicyApplied?: () => void | Promise<void>;
}

interface PolicyChoice {
  label: string;
  description: string;
  monitoringMode?: ResourceMonitoringMode;
  lifecycleState?: ResourceLifecycleState;
}

const MENU_WIDTH = 288;
const ESTIMATED_MENU_HEIGHT = 240;

export function ResourceMonitoringPolicyAction(props: ResourceMonitoringPolicyActionProps) {
  const canWriteMonitoring = () =>
    !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  const [saving, setSaving] = createSignal(false);
  const [menuOpen, setMenuOpen] = createSignal(false);
  const [menuPosition, setMenuPosition] = createSignal({ left: 0, top: 0 });
  const [currentState, setCurrentState] = createSignal<ResourceOperatorState | null>(null);
  const [stateLoaded, setStateLoaded] = createSignal(false);
  const [loadingState, setLoadingState] = createSignal(false);
  const [loadError, setLoadError] = createSignal<string | null>(null);
  let triggerRef: HTMLButtonElement | undefined;
  let menuRef: HTMLDivElement | undefined;
  let disposed = false;
  let loadSequence = 0;
  let scopeVersion = 0;
  const resetPolicyState = () => {
    ++loadSequence;
    setCurrentState(null);
    setStateLoaded(false);
    setLoadingState(false);
    setLoadError(null);
  };
  const unsubscribeOrgSwitched = eventBus.on('org_switched', () => {
    ++scopeVersion;
    setMenuOpen(false);
    setSaving(false);
    resetPolicyState();
  });
  onCleanup(() => {
    disposed = true;
    ++scopeVersion;
    ++loadSequence;
    unsubscribeOrgSwitched();
  });
  const menuButton = useMenuButton({
    isOpen: menuOpen,
    setOpen: setMenuOpen,
    trigger: () => triggerRef,
    menu: () => menuRef,
  });

  // Reset cached policy when the card's target resource changes.
  createEffect(() => {
    props.resourceId;
    resetPolicyState();
  });

  const loadCurrentPolicyState = async (resourceId: string) => {
    const seq = ++loadSequence;
    const org = getOrgID() || 'default';
    const version = scopeVersion;
    const isCurrentLoad = () =>
      !disposed &&
      version === scopeVersion &&
      seq === loadSequence &&
      props.resourceId === resourceId &&
      (getOrgID() || 'default') === org;
    setLoadingState(true);
    setLoadError(null);
    try {
      const state = await getResourceOperatorState(resourceId, { expectedOrgID: org });
      if (!isCurrentLoad()) return;
      setCurrentState(state);
      setStateLoaded(true);
    } catch (error) {
      if (!isCurrentLoad()) return;
      setStateLoaded(false);
      setLoadError(
        getAPIReadAccessErrorMessage(error) ?? 'Could not load current monitoring policy.',
      );
    } finally {
      if (isCurrentLoad()) {
        setLoadingState(false);
      }
    }
  };

  // The menu renders through a portal with fixed positioning so it can extend
  // past the alert card's scroll container: rendered in place, the last card's
  // menu is clipped at the container edge (#1737). The rendered height is
  // measured once mounted because the choice descriptions wrap, so a fixed
  // estimate under-clamps at the viewport bottom.
  const updateMenuPosition = () => {
    if (!triggerRef || typeof window === 'undefined') return;
    const rect = triggerRef.getBoundingClientRect();
    const menuHeight = menuRef?.offsetHeight || ESTIMATED_MENU_HEIGHT;
    setMenuPosition({
      left: Math.max(8, Math.min(window.innerWidth - MENU_WIDTH - 8, rect.right - MENU_WIDTH)),
      top: Math.max(8, Math.min(window.innerHeight - menuHeight - 8, rect.bottom + 4)),
    });
  };

  createEffect(() => {
    if (!menuOpen() || typeof window === 'undefined') return;
    void loadCurrentPolicyState(props.resourceId);
    updateMenuPosition();
    const closeOnOutsidePointer = (event: PointerEvent) => {
      const target = event.target;
      if (target instanceof Element && target.closest('[data-monitoring-policy-menu-root]')) {
        return;
      }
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

  // Re-clamp vertical menu placement whenever the inline load-error notice
  // mounts or clears so the bottom choice never clips below the viewport.
  createEffect(() => {
    if (!menuOpen() || typeof window === 'undefined') return;
    loadError();
    const rafId = window.requestAnimationFrame(updateMenuPosition);
    onCleanup(() => window.cancelAnimationFrame(rafId));
  });

  const isCurrentChoice = (choice: PolicyChoice): boolean => {
    if (!stateLoaded()) return false;
    const state = currentState();
    const activeLifecycle = state?.lifecycleState ?? 'active';
    const activeMode =
      state?.monitoringMode ?? (state?.intentionallyOffline ? 'expected_offline' : 'normal');
    if (choice.lifecycleState === 'retired') {
      return activeLifecycle === 'retired';
    }
    return activeLifecycle !== 'retired' && choice.monitoringMode === activeMode;
  };

  const ownership = () =>
    describeResourceInventoryOwnership(props.resourceType, props.platformType);
  // Owner labels such as "container runtime" open sentences in this menu.
  const ownerSubject = () => {
    const label = ownership().ownerLabel;
    return label.charAt(0).toUpperCase() + label.slice(1);
  };
  const choices = (): PolicyChoice[] => [
    {
      label: 'Normal monitoring',
      description: 'Resume all Alerts and Patrol attention.',
      monitoringMode: 'normal',
      lifecycleState: 'active',
    },
    {
      label: 'Expected offline',
      description: 'Hide availability noise but keep other monitoring active.',
      monitoringMode: 'expected_offline',
      lifecycleState: 'active',
    },
    {
      label: 'Mute all attention',
      description: 'Stop Alerts and Patrol while keeping the resource visible.',
      monitoringMode: 'muted',
      lifecycleState: 'active',
    },
    {
      label: 'Retire from monitoring',
      description: `${ownerSubject()} keeps the inventory record. Pulse stops attention and automation.`,
      lifecycleState: 'retired',
    },
  ];

  const applyChoice = async (choice: PolicyChoice) => {
    if (saving() || disposed) return;
    const targetResourceId = props.resourceId;
    const targetResourceName = props.resourceName;
    const org = getOrgID() || 'default';
    const version = scopeVersion;
    const requestOptions = { expectedOrgID: org };
    const isCurrentScope = () =>
      !disposed && version === scopeVersion && (getOrgID() || 'default') === org;
    setSaving(true);
    try {
      const current = await getResourceOperatorState(targetResourceId, requestOptions);
      if (!isCurrentScope()) return;
      const input = buildResourceOperatorStateInput(current, {
        monitoringMode: choice.monitoringMode,
        lifecycleState: choice.lifecycleState,
      });
      const persisted = await setResourceOperatorState(targetResourceId, input, requestOptions);
      if (!isCurrentScope()) return;
      if (props.resourceId === targetResourceId) {
        ++loadSequence;
        setCurrentState(
          persisted ?? {
            canonicalId: targetResourceId,
            ...input,
            setAt: new Date(getServerNow()).toISOString(),
          },
        );
        setStateLoaded(true);
      }
      menuButton.closeMenu(true);
      void props.onPolicyApplied?.();
      notificationStore.success(`${choice.label} saved for ${targetResourceName}`);
    } catch (error) {
      if (!isCurrentScope()) return;
      notificationStore.error(
        error instanceof Error ? error.message : 'Failed to update resource monitoring',
      );
    } finally {
      if (isCurrentScope()) setSaving(false);
    }
  };

  return (
    <Show when={canWriteMonitoring()}>
      <div
        class="relative"
        data-monitoring-policy-menu-root
        onClick={(event) => event.stopPropagation()}
      >
        <button
          type="button"
          ref={triggerRef}
          id={menuButton.triggerId}
          disabled={saving()}
          aria-busy={saving()}
          aria-haspopup="menu"
          aria-expanded={menuOpen()}
          aria-controls={menuButton.menuId}
          class="inline-flex min-h-11 cursor-pointer items-center rounded-md border border-border bg-surface px-2.5 py-1.5 text-xs font-medium text-base-content transition-colors hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:cursor-not-allowed disabled:opacity-60 sm:min-h-0"
          onKeyDown={menuButton.handleTriggerKeyDown}
          onClick={(event) => {
            event.stopPropagation();
            if (saving()) return;
            updateMenuPosition();
            menuButton.toggleMenu();
          }}
        >
          {saving() ? 'Saving…' : 'Monitoring'}
        </button>
        <Show when={menuOpen()}>
          <Portal mount={document.body}>
            <div
              ref={menuRef}
              id={menuButton.menuId}
              data-monitoring-policy-menu-root
              role="menu"
              aria-labelledby={menuButton.triggerId}
              aria-busy={loadingState() || saving()}
              class="fixed z-9999 w-72 rounded-md border border-border bg-surface p-1.5 shadow-lg"
              style={{ left: `${menuPosition().left}px`, top: `${menuPosition().top}px` }}
              onMouseDown={(event) => event.stopPropagation()}
              onClick={(event) => event.stopPropagation()}
              onKeyDown={(event) => {
                event.stopPropagation();
                menuButton.handleMenuKeyDown(event);
              }}
            >
              <p class="px-2 pb-1.5 text-[11px] text-muted">
                This changes Pulse policy only. {ownerSubject()} remains the inventory owner.
              </p>
              <Show when={loadError()}>
                {(errorMessage) => (
                  <div
                    role="alert"
                    data-testid="monitoring-policy-load-error"
                    class="mx-1 mb-1.5 flex items-center justify-between gap-2 rounded-sm border border-amber-300 bg-amber-50 px-2 py-1.5 text-[11px] text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200"
                  >
                    <span class="min-w-0 leading-tight">{errorMessage()}</span>
                    <button
                      type="button"
                      disabled={loadingState() || saving()}
                      class="shrink-0 rounded-sm border border-amber-400 bg-surface px-1.5 py-0.5 text-[11px] font-medium text-amber-900 hover:bg-amber-100 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40"
                      onClick={() => void loadCurrentPolicyState(props.resourceId)}
                    >
                      {loadingState() ? 'Retrying…' : 'Retry'}
                    </button>
                  </div>
                )}
              </Show>
              <For each={choices()}>
                {(choice) => {
                  const active = () => isCurrentChoice(choice);
                  return (
                    <button
                      type="button"
                      role="menuitem"
                      aria-current={active() ? 'true' : undefined}
                      tabindex="-1"
                      disabled={saving()}
                      class="block w-full rounded-sm px-2 py-2 text-left hover:bg-surface-hover focus:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 disabled:opacity-50"
                      onClick={() => void applyChoice(choice)}
                    >
                      <span class="flex items-center justify-between gap-2">
                        <span class="text-xs font-medium text-base-content">{choice.label}</span>
                        <Show when={active()}>
                          <span class="shrink-0 rounded-sm bg-blue-100 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-blue-700 dark:bg-blue-900/40 dark:text-blue-200">
                            Current
                          </span>
                        </Show>
                      </span>
                      <span class="mt-0.5 block text-[11px] leading-tight text-muted">
                        {choice.description}
                      </span>
                    </button>
                  );
                }}
              </For>
            </div>
          </Portal>
        </Show>
      </div>
    </Show>
  );
}
