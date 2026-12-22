import { Component, JSX, Match, Show, Suspense, Switch, createMemo, lazy } from 'solid-js';
import LockIcon from 'lucide-solid/icons/lock';
import { showPressedTooltip, showTooltip, hideTooltip } from '@/components/shared/Tooltip';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import { presentationPolicyIsDemoMode } from '@/stores/sessionPresentationPolicy';
import { isFeatureAvailable } from '@/utils/featureReleases';
import type { ResourceDockerMeta } from '@/types/resource';
const DockerNetworkDemo = lazy(() =>
  import('./NetworkUpdateDialog').then((module) => ({
    default: module.DockerNetworkDemo,
  })),
);
const NetworkUpdateDialog = lazy(() => import('./NetworkUpdateDialog'));
const EnableRemoteCommandsDialog = lazy(() => import('./EnableRemoteCommandsDialog'));
import {
  getContainerUpdateBadgeTooltip,
  getContainerUpdateCurrentTooltip,
  getContainerUpdateErrorTooltip,
  getContainerUpdateUncheckableLabel,
  getContainerUpdateUncheckableTooltip,
  getUpdateButtonClass,
  getUpdateIconTooltip,
  hasContainerUpdate,
  hasContainerUpdateCheckedTime,
  hasContainerUpdateCurrent,
  hasContainerUpdateError,
  isContainerUpdateUncheckable,
  type ContainerUpdateBadgeProps,
  type UpdateButtonProps,
  type UpdateIconProps,
} from './containerUpdateBadgeModel';
import { useContainerUpdateButtonState } from './useContainerUpdateButtonState';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL } from '@/utils/docsLinks';

export type {
  ContainerUpdateBadgeProps,
  UpdateButtonProps,
  UpdateIconProps,
  UpdateState,
} from './containerUpdateBadgeModel';

const PASSIVE_BADGE_FOCUS_CLASS =
  'focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500';
const UPDATE_TOUCH_TARGET_CLASS = ' max-sm:min-h-11 max-sm:px-3';
// The phone Docker table compacts a span or button update badge in its cell
// (index.css, .docker-container-update-cell). Give the Help link the same
// treatment there, so both locked badges read alike.
const DOCKER_PHONE_CELL_LINK_CLASS =
  ' @max-[34rem]:[.docker-container-update-cell>&]:max-w-full ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:whitespace-normal ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:[overflow-wrap:anywhere] ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:flex-wrap ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:justify-center ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:gap-0.5 ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:px-0.5 ' +
  '@max-[34rem]:[.docker-container-update-cell>&]:text-[10px]';

const showCenteredTooltip = (content: string, target: Element) => {
  if (!content) return;
  const rect = target.getBoundingClientRect();
  showTooltip(content, rect.left + rect.width / 2, rect.top, {
    align: 'center',
    direction: 'up',
  });
};

const PassiveUpdateBadge: Component<{
  class: string;
  tooltip: () => string;
  touchTarget?: boolean;
  children: JSX.Element;
}> = (props) => (
  <span
    class={`${props.class} ${PASSIVE_BADGE_FOCUS_CLASS}${
      props.touchTarget ? UPDATE_TOUCH_TARGET_CLASS : ''
    }`}
    tabindex="0"
    aria-label={props.tooltip()}
    data-prevent-toggle
    onMouseDown={(event) => event.stopPropagation()}
    onClick={(event) => {
      event.stopPropagation();
      showPressedTooltip(props.tooltip(), event.currentTarget);
    }}
    onMouseEnter={(event) => showCenteredTooltip(props.tooltip(), event.currentTarget)}
    onMouseLeave={() => hideTooltip()}
    onFocus={(event) => showCenteredTooltip(props.tooltip(), event.currentTarget)}
    onBlur={() => hideTooltip()}
    onKeyDown={(event) => {
      if (event.key === 'Escape') {
        hideTooltip();
      } else if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        event.stopPropagation();
        showPressedTooltip(props.tooltip(), event.currentTarget);
      }
    }}
  >
    {props.children}
  </span>
);

const UpdateArrowIcon: Component<{ class?: string }> = (props) => (
  <svg
    class={props.class}
    fill="none"
    viewBox="0 0 24 24"
    stroke="currentColor"
    stroke-width="2"
    aria-hidden="true"
  >
    <path
      stroke-linecap="round"
      stroke-linejoin="round"
      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12"
    />
  </svg>
);

const ErrorIndicatorIcon: Component<{ class?: string }> = (props) => (
  <svg
    class={props.class}
    fill="none"
    viewBox="0 0 24 24"
    stroke="currentColor"
    stroke-width="2"
    aria-hidden="true"
  >
    <path
      stroke-linecap="round"
      stroke-linejoin="round"
      d="M12 8v4m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"
    />
  </svg>
);

const SpinnerIcon: Component<{ class?: string }> = (props) => (
  <svg class={props.class} fill="none" viewBox="0 0 24 24" aria-hidden="true">
    <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
    <path
      class="opacity-75"
      fill="currentColor"
      d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
    />
  </svg>
);

const CheckIcon: Component<{ class?: string }> = (props) => (
  <svg
    class={props.class}
    fill="none"
    viewBox="0 0 24 24"
    stroke="currentColor"
    stroke-width="2"
    aria-hidden="true"
  >
    <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
  </svg>
);

const XIcon: Component<{ class?: string }> = (props) => (
  <svg
    class={props.class}
    fill="none"
    viewBox="0 0 24 24"
    stroke="currentColor"
    stroke-width="2"
    aria-hidden="true"
  >
    <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
  </svg>
);

/**
 * ContainerUpdateBadge displays Docker image update check results.
 * Update-available states use a blue color scheme to differentiate from health/status badges.
 */
export const ContainerUpdateBadge: Component<ContainerUpdateBadgeProps> = (props) => {
  // Subscribe to the shared clock only when a rendered verdict displays a check age.
  const needsLiveClock = createMemo(
    () =>
      hasContainerUpdateCheckedTime(props.updateStatus) &&
      (hasContainerUpdate(props.updateStatus) ||
        hasContainerUpdateError(props.updateStatus) ||
        (Boolean(props.showCurrent) && hasContainerUpdateCurrent(props.updateStatus))),
  );
  const readNow = createMemo<() => number | undefined>(() =>
    needsLiveClock() ? useRelativeTimeNow() : () => undefined,
  );
  return (
    <Show
      when={
        hasContainerUpdate(props.updateStatus) ||
        hasContainerUpdateError(props.updateStatus) ||
        isContainerUpdateUncheckable(props.updateStatus) ||
        (props.showCurrent && hasContainerUpdateCurrent(props.updateStatus))
      }
    >
      <Switch>
        <Match when={hasContainerUpdate(props.updateStatus)}>
          <PassiveUpdateBadge
            class="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-blue-100 text-blue-700 dark:bg-blue-900/25 dark:text-blue-300 cursor-help"
            tooltip={() => getContainerUpdateBadgeTooltip(props.updateStatus, readNow()())}
            touchTarget={props.touchTarget}
          >
            <UpdateArrowIcon class="w-3 h-3" />
            <Show when={!props.compact}>
              <span>Update</span>
            </Show>
          </PassiveUpdateBadge>
        </Match>
        <Match when={isContainerUpdateUncheckable(props.updateStatus)}>
          <PassiveUpdateBadge
            class="inline-flex items-center justify-center gap-1 rounded-full bg-surface-alt px-1.5 py-0.5 text-[11px] font-medium text-muted cursor-help"
            tooltip={() => getContainerUpdateUncheckableTooltip(props.updateStatus)}
            touchTarget={props.touchTarget}
          >
            <span>{getContainerUpdateUncheckableLabel(props.updateStatus)}</span>
          </PassiveUpdateBadge>
        </Match>
        <Match when={hasContainerUpdateError(props.updateStatus)}>
          <PassiveUpdateBadge
            class="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-surface-alt text-muted cursor-help"
            tooltip={() => getContainerUpdateErrorTooltip(props.updateStatus, readNow()())}
            touchTarget={props.touchTarget}
          >
            <ErrorIndicatorIcon class="w-3 h-3" />
            <span>Check failed</span>
          </PassiveUpdateBadge>
        </Match>
        <Match when={props.showCurrent && hasContainerUpdateCurrent(props.updateStatus)}>
          <PassiveUpdateBadge
            class="inline-flex items-center justify-center gap-1 rounded-full bg-surface-alt px-1.5 py-0.5 text-[11px] font-medium text-muted cursor-help"
            tooltip={() => getContainerUpdateCurrentTooltip(props.updateStatus, readNow()())}
            touchTarget={props.touchTarget}
          >
            <Show when={!props.compact}>
              <CheckIcon class="w-3 h-3" />
            </Show>
            <span>Current</span>
          </PassiveUpdateBadge>
        </Match>
      </Switch>
    </Show>
  );
};

/**
 * Compact version of UpdateBadge - just an icon with no text.
 * Use this in table cells where space is limited.
 */
export const UpdateIcon: Component<UpdateIconProps> = (props) => {
  const needsLiveClock = createMemo(
    () =>
      hasContainerUpdate(props.updateStatus) && hasContainerUpdateCheckedTime(props.updateStatus),
  );
  const readNow = createMemo<() => number | undefined>(() =>
    needsLiveClock() ? useRelativeTimeNow() : () => undefined,
  );
  return (
    <Show when={hasContainerUpdate(props.updateStatus)}>
      <PassiveUpdateBadge
        class="inline-flex items-center justify-center w-5 h-5 rounded-full bg-blue-100 text-blue-700 dark:bg-blue-900/25 dark:text-blue-300 cursor-help"
        tooltip={() => getUpdateIconTooltip(props.updateStatus, readNow()())}
      >
        <UpdateArrowIcon class="w-3 h-3" />
      </PassiveUpdateBadge>
    </Show>
  );
};

/**
 * UpdateButton displays a clickable button to trigger container updates.
 * Uses a persistent store to maintain state across WebSocket refreshes.
 *
 * If the server has disabled Docker update actions (via PULSE_DISABLE_DOCKER_UPDATE_ACTIONS
 * or the Settings UI), this component will render a read-only UpdateBadge instead,
 * allowing users to see that updates are available without being able to trigger them.
 *
 * While system settings are loading, the button displays in a disabled/loading state
 * to prevent premature clicks before the server configuration is known.
 */
export const UpdateButton: Component<
  UpdateButtonProps & Pick<ResourceDockerMeta, 'networkUpdateBlock'>
> = (props) => (
  <Show
    when={
      isFeatureAvailable('dockerNetworkUpdate') &&
      presentationPolicyIsDemoMode() &&
      (props.networkUpdate || props.networkUpdateBlock === 'ca-selected')
    }
    fallback={<ContainerUpdateAction {...props} />}
  >
    <Suspense>
      <DockerNetworkDemo
        networkUpdate={props.networkUpdate}
        networkUpdateBlock={props.networkUpdateBlock}
        hostName={props.hostName}
      />
    </Suspense>
  </Show>
);

const ContainerUpdateAction: Component<UpdateButtonProps> = (props) => {
  let trigger: HTMLButtonElement | undefined;
  const returnFocus = () =>
    trigger?.isConnected && !trigger.disabled
      ? trigger
      : (document.getElementById('main') ?? undefined);
  const state = useContainerUpdateButtonState(props, returnFocus);
  let lockedTriggerRef: HTMLButtonElement | undefined;
  const readOnlyUpdateExplanation = () => state.updateUnavailableExplanation();
  const shouldRenderReadOnlyStatus = () =>
    state.currentState() === 'idle' &&
    (hasContainerUpdateError(props.updateStatus) ||
      hasContainerUpdateCurrent(props.updateStatus) ||
      isContainerUpdateUncheckable(props.updateStatus) ||
      state.isUpdateUnavailable() ||
      state.isReadOnly() ||
      (state.settingsLoaded() && state.shouldHideButton()));

  return (
    <Show when={state.hasUpdate()}>
      <>
        <Show
          when={shouldRenderReadOnlyStatus()}
          fallback={
            <div class="inline-flex items-center gap-1" data-prevent-toggle>
              <button
                type="button"
                ref={trigger}
                aria-haspopup={state.group() ? 'dialog' : undefined}
                class={`${getUpdateButtonClass(state.currentState(), state.isUpdateUnavailable())} ${PASSIVE_BADGE_FOCUS_CLASS}${
                  props.touchTarget ? UPDATE_TOUCH_TARGET_CLASS : ''
                }`}
                onClick={async (event) => {
                  const target = event.currentTarget;
                  const initial = state.currentState();
                  const keyboard = event.detail === 0 && document.activeElement === target;
                  if (initial === 'error' || initial === 'success') {
                    showPressedTooltip(state.buttonTooltip(), target);
                  } else {
                    hideTooltip();
                  }
                  await state.handleClick(event);
                  if (
                    initial !== 'idle' ||
                    !target.isConnected ||
                    state.currentState() !== 'error'
                  ) {
                    return;
                  }
                  // Planning disables the button. Restore lost keyboard focus
                  // and explain a refusal without requiring a second hover.
                  if (keyboard && document.activeElement === document.body) {
                    target.focus({ preventScroll: true });
                  }
                  if (keyboard ? document.activeElement === target : target.matches(':hover')) {
                    showPressedTooltip(state.buttonTooltip(), target);
                  }
                }}
                onMouseDown={(e) => {
                  e.stopPropagation();
                }}
                disabled={state.isButtonDisabled()}
                aria-label={state.buttonTooltip() || state.buttonLabel()}
                data-prevent-toggle
                onMouseEnter={(e) => showCenteredTooltip(state.buttonTooltip(), e.currentTarget)}
                onMouseLeave={() => hideTooltip()}
                onFocus={(e) => showCenteredTooltip(state.buttonTooltip(), e.currentTarget)}
                onBlur={() => hideTooltip()}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') hideTooltip();
                }}
              >
                <Show when={!state.settingsLoaded()}>
                  <UpdateArrowIcon class="w-3 h-3 animate-pulse opacity-50" />
                </Show>
                <Show when={state.settingsLoaded()}>
                  <Switch>
                    <Match when={state.currentState() === 'updating'}>
                      <SpinnerIcon class="w-3 h-3 animate-spin" />
                    </Match>
                    <Match
                      when={
                        state.currentState() === 'queued' || state.currentState() === 'inconclusive'
                      }
                    >
                      <ErrorIndicatorIcon class="w-3 h-3" />
                    </Match>
                    <Match when={state.currentState() === 'success'}>
                      <CheckIcon class="w-3 h-3" />
                    </Match>
                    <Match when={state.currentState() === 'error'}>
                      <XIcon class="w-3 h-3" />
                    </Match>
                    <Match when={state.currentState() === 'idle'}>
                      <UpdateArrowIcon class="w-3 h-3" />
                    </Match>
                  </Switch>
                </Show>
                <Show when={!props.compact}>
                  <span class={!state.settingsLoaded() ? 'opacity-50' : ''}>
                    {state.buttonLabel()}
                  </span>
                </Show>
              </button>
            </div>
          }
        >
          <Show
            when={hasContainerUpdate(props.updateStatus) && state.isUpdateUnavailable()}
            fallback={
              <ContainerUpdateBadge
                updateStatus={props.updateStatus}
                compact={props.compact}
                showCurrent={true}
                touchTarget={props.touchTarget}
              />
            }
          >
            <Show
              when={state.canEnableRemoteCommands()}
              fallback={
                <Show
                  when={state.isCommandChannelOffline()}
                  fallback={
                    <PassiveUpdateBadge
                      class="inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 dark:bg-amber-900/25 dark:text-amber-200 cursor-help"
                      tooltip={readOnlyUpdateExplanation}
                      touchTarget={props.touchTarget}
                    >
                      <LockIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
                      <span>{state.isSharedNetwork() ? 'Manual' : 'Update'}</span>
                    </PassiveUpdateBadge>
                  }
                >
                  {/* Commands are on but the connection is down. Help has the
                      checks, and says not to reinstall or retry (#1891). */}
                  <a
                    href={DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL}
                    class={`inline-flex cursor-pointer items-center gap-1 whitespace-nowrap rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 transition-colors hover:bg-amber-200/80 dark:bg-amber-900/25 dark:text-amber-200 dark:hover:bg-amber-900/45 ${PASSIVE_BADGE_FOCUS_CLASS}${DOCKER_PHONE_CELL_LINK_CLASS}${
                      props.touchTarget ? UPDATE_TOUCH_TARGET_CLASS : ''
                    }`}
                    aria-label={readOnlyUpdateExplanation()}
                    data-prevent-toggle
                    data-command-channel-help="update"
                    onMouseDown={(event) => event.stopPropagation()}
                    onClick={(event) => {
                      // Keep the row closed; the router still handles navigation.
                      event.stopPropagation();
                      hideTooltip();
                    }}
                    onMouseEnter={(event) =>
                      showCenteredTooltip(readOnlyUpdateExplanation(), event.currentTarget)
                    }
                    onMouseLeave={() => hideTooltip()}
                    onFocus={(event) =>
                      showCenteredTooltip(readOnlyUpdateExplanation(), event.currentTarget)
                    }
                    onBlur={() => hideTooltip()}
                    onKeyDown={(event) => {
                      if (event.key === 'Escape') hideTooltip();
                    }}
                  >
                    <LockIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
                    <span>Update</span>
                  </a>
                </Show>
              }
            >
              <button
                ref={lockedTriggerRef}
                type="button"
                class={`inline-flex cursor-pointer items-center gap-1 whitespace-nowrap rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 transition-colors hover:bg-amber-200/80 dark:bg-amber-900/25 dark:text-amber-200 dark:hover:bg-amber-900/45 ${PASSIVE_BADGE_FOCUS_CLASS}${
                  props.touchTarget ? UPDATE_TOUCH_TARGET_CLASS : ''
                }`}
                aria-label={readOnlyUpdateExplanation()}
                aria-haspopup="dialog"
                data-prevent-toggle
                data-enable-remote-commands-trigger="update"
                onMouseDown={(event) => event.stopPropagation()}
                onClick={(event) => {
                  event.stopPropagation();
                  hideTooltip();
                  state.setEnableCommandsOpen(true);
                }}
                onMouseEnter={(event) =>
                  showCenteredTooltip(readOnlyUpdateExplanation(), event.currentTarget)
                }
                onMouseLeave={() => hideTooltip()}
                onFocus={(event) =>
                  showCenteredTooltip(readOnlyUpdateExplanation(), event.currentTarget)
                }
                onBlur={() => hideTooltip()}
                onKeyDown={(event) => {
                  if (event.key === 'Escape') hideTooltip();
                }}
              >
                <LockIcon class="h-3 w-3 shrink-0" aria-hidden="true" />
                <span>Update</span>
              </button>
            </Show>
          </Show>
        </Show>
        <Show when={state.reviewGroup()} keyed>
          {(snapshot) => (
            <Suspense>
              <NetworkUpdateDialog
                group={snapshot}
                host={state.effectiveHostName()}
                changed={
                  snapshot.revision !== state.group()?.revision ||
                  state.isReadOnly() ||
                  state.isUpdateUnavailable() ||
                  state.shouldHideButton()
                }
                loading={state.currentState() === 'updating'}
                error={state.groupError()}
                onReview={state.planGroup}
                onClose={state.closeGroup}
                returnFocus={returnFocus}
              />
            </Suspense>
          )}
        </Show>
        <ActionReviewDialog
          detail={state.reviewDetail()}
          onClose={state.handleReviewClosed}
          onChanged={state.handleReviewChanged}
        />
        <Show when={state.enableCommandsOpen()}>
          <Suspense>
            <EnableRemoteCommandsDialog
              isOpen={state.enableCommandsOpen()}
              target={state.hostCommandTarget()}
              commandsEnabled={state.effectiveHostCommandsEnabled()}
              onClose={() => state.setEnableCommandsOpen(false)}
              onContinue={state.continueAfterEnableCommands}
              returnFocus={() => lockedTriggerRef}
            />
          </Suspense>
        </Show>
      </>
    </Show>
  );
};

export default ContainerUpdateBadge;
