import { isFeatureAvailable } from '@/utils/featureReleases';
import { createMemo, createSignal, useContext } from 'solid-js';
import { ContainerUpdateReviewContext } from './ContainerUpdateReviewProvider';
import { ResourceActionsAPI } from '@/api/resourceActions';
import {
  getContainerUpdateState,
  markContainerQueued,
  markContainerUpdateError,
  markContainerUpdateInconclusive,
  markContainerUpdateSuccess,
  updateStates,
} from '@/stores/containerUpdates';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteOrgSettings } from '@/stores/sessionSettingsCapabilities';
import { areSystemSettingsLoaded, shouldHideDockerUpdateActions } from '@/stores/systemSettings';
import { getActionReadinessRefusal } from '@/utils/actionReadiness';
import type { ActionDetailResponse } from '@/types/actionAudit';
import type { EnableRemoteCommandsTarget } from './hostCommandAccessContext';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  getUpdateButtonLabel,
  getUpdateButtonTooltip,
  getUpdatePlanErrorMessage,
  getUpdateUnavailableExplanation,
  hasContainerUpdate,
  hasContainerUpdateCheckedTime,
  hasContainerUpdateCurrent,
  hasContainerUpdateError,
  isContainerUpdateUncheckable,
  isCommandChannelOfflineUpdateRefusal,
  isHostCommandsDisabledUpdateRefusal,
  type UpdateButtonProps,
  type UpdateState,
} from './containerUpdateBadgeModel';

const newUpdateRequestId = (): string =>
  typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `container-update-${Date.now()}-${Math.random().toString(16).slice(2)}`;

const ACTION_TERMINAL_STATES = ['completed', 'failed', 'rejected', 'expired'];

export function useContainerUpdateButtonState(
  props: UpdateButtonProps,
  returnFocus?: () => HTMLElement | undefined,
) {
  const openShellReview = useContext(ContainerUpdateReviewContext);
  type Group = NonNullable<UpdateButtonProps['networkUpdate']>;
  const group = () => (isFeatureAvailable('dockerNetworkUpdate') ? props.networkUpdate : undefined);
  const [reviewGroup, setReviewGroup] = createSignal<Group>();
  const [localState, setLocalState] = createSignal<'idle' | 'planning'>('idle');
  const [errorMessage, setErrorMessage] = createSignal('');
  const [reviewDetail, setReviewDetail] = createSignal<ActionDetailResponse | null>(null);
  const [enableCommandsOpen, setEnableCommandsOpen] = createSignal(false);

  const settingsLoaded = () => areSystemSettingsLoaded();
  const isReadOnly = () => presentationPolicyIsReadOnly();
  const shouldHideButton = () => shouldHideDockerUpdateActions() || isReadOnly();

  const storeState = createMemo(() => {
    updateStates();
    return getContainerUpdateState(props.agentId, props.containerId);
  });

  const currentState = (): UpdateState => {
    const stored = storeState();
    if (stored) {
      switch (stored.state) {
        case 'queued':
          return 'queued';
        case 'updating':
          return 'updating';
        case 'success':
          return 'success';
        case 'error':
          return 'error';
        case 'inconclusive':
          return 'inconclusive';
      }
    }

    if (props.externalState === 'updating' || props.externalState === 'queued') return 'updating';
    if (props.externalState === 'error') return 'error';
    const local = localState();
    return local === 'planning' ? 'updating' : local;
  };

  // Subscribe to the shared relative-time clock only while an active tooltip
  // renders a ticking elapsed duration or cached check age.
  const needsLiveClock = createMemo(
    () =>
      currentState() === 'updating' ||
      (currentState() === 'idle' &&
        hasContainerUpdate(props.updateStatus) &&
        hasContainerUpdateCheckedTime(props.updateStatus)),
  );
  const readNow = createMemo<() => number | undefined>(() =>
    needsLiveClock() ? useRelativeTimeNow() : () => undefined,
  );

  const hasUpdate = () =>
    hasContainerUpdate(props.updateStatus) ||
    hasContainerUpdateError(props.updateStatus) ||
    hasContainerUpdateCurrent(props.updateStatus) ||
    isContainerUpdateUncheckable(props.updateStatus) ||
    currentState() !== 'idle';

  // Server-evaluated refusal for the update capability (agent disconnected,
  // agent too old, stale inventory), or the capability not advertised at all.
  // Render a passive update status with the reason instead of suggesting that
  // Pulse can apply the update.
  // Only gates the actionable states; in-flight and settled states keep their
  // own presentation.
  const updateUnavailableReason = (): string | undefined => {
    if (currentState() !== 'idle') return undefined;
    if (props.networkUpdate && !group()) return 'This update is unavailable in this build.';
    return (
      getActionReadinessRefusal(props.actionReadiness, 'update') ??
      (hasContainerUpdate(props.updateStatus) ? props.updateNotOfferedReason : undefined)
    );
  };
  const updateUnavailableReasonCode = (): string | undefined =>
    props.actionReadiness?.find(
      (item) => item.name?.trim().toLowerCase() === 'update' && item.available === false,
    )?.reasonCode;
  const effectiveHostName = (): string | undefined =>
    props.hostCommandAccess?.hostName || props.hostName;
  const effectiveHostCommandsEnabled = (): boolean | undefined =>
    props.hostCommandAccess?.commandsEnabled ?? props.hostCommandsEnabled;
  const isUpdateUnavailable = () => Boolean(updateUnavailableReason());
  const isHostCommandsDisabled = () =>
    isUpdateUnavailable() &&
    isHostCommandsDisabledUpdateRefusal({
      reasonCode: updateUnavailableReasonCode(),
      hostCommandsEnabled: effectiveHostCommandsEnabled(),
    });
  const isCommandChannelOffline = () =>
    isUpdateUnavailable() &&
    isCommandChannelOfflineUpdateRefusal({
      reasonCode: updateUnavailableReasonCode(),
      hostCommandsEnabled: effectiveHostCommandsEnabled(),
    });
  // POST /api/agent-install-command requires RequireOrgAdmin + settings:write.
  const canEnableRemoteCommands = () =>
    isHostCommandsDisabled() && !presentationPolicyIsReadOnly() && sessionCanWriteOrgSettings();
  const hostCommandTarget = createMemo<EnableRemoteCommandsTarget | null>(() => {
    if (!enableCommandsOpen()) return null;
    const base = props.hostCommandAccess;
    return {
      hostResourceId: base?.hostResourceId,
      hostName: base?.hostName || props.hostName?.trim() || 'this host',
      agentId: base?.agentId || props.agentId,
      hostname: base?.hostname,
      platform: base?.platform,
      hostProfile: base?.hostProfile,
      collectionMode: base?.collectionMode,
      commandsEnabled: effectiveHostCommandsEnabled(),
      containerName: props.containerName,
      actionKind: 'update',
    };
  });
  const updateUnavailableExplanation = (): string =>
    getUpdateUnavailableExplanation({
      reason: updateUnavailableReason() ?? '',
      reasonCode: updateUnavailableReasonCode(),
      hostName: effectiveHostName(),
      hostCommandsEnabled: effectiveHostCommandsEnabled(),
      canEnableCommands: canEnableRemoteCommands(),
    });

  const isButtonDisabled = () =>
    currentState() === 'updating' ||
    ((currentState() === 'queued' || currentState() === 'inconclusive') &&
      !storeState()?.actionId) ||
    !settingsLoaded() ||
    isUpdateUnavailable();
  const buttonTooltip = () => {
    if (!settingsLoaded()) return 'Loading settings...';
    if (group() && currentState() === 'idle' && !isUpdateUnavailable())
      return 'Update together. Review the VPN and its clients.';
    const refusal = updateUnavailableReason();
    if (refusal) return `Update unavailable: ${refusal}`;
    const state = currentState();
    const tooltip = getUpdateButtonTooltip({
      state,
      updateStatus: props.updateStatus,
      storeState: storeState(),
      errorMessage: errorMessage(),
      now: readNow()(),
    });
    return (state === 'queued' || state === 'inconclusive') && errorMessage()
      ? `${errorMessage()} ${tooltip}`
      : tooltip;
  };
  const buttonLabel = () =>
    group() && currentState() === 'idle'
      ? `Update ${group()?.members.length}`
      : getUpdateButtonLabel(currentState(), settingsLoaded());

  // An update replaces the container, so this row leaves the table while its
  // review is still open. The signed-in shell keeps the review and its result.
  const showReview = (detail: ActionDetailResponse, agentId: string, containerId: string) => {
    if (openShellReview) {
      openShellReview(detail, (next) => recordOutcome(next, agentId, containerId), returnFocus);
    } else {
      setReviewDetail(detail);
    }
  };

  // Updates run as audited actions: the update click plans an action for
  // the container's update capability and opens the review dialog, which owns
  // approval and execution. The legacy direct-update endpoint is retired.
  const planUpdateReview = async (review?: Group, clients: string[] = []) => {
    if (
      (props.networkUpdate && (!review || review.revision !== group()?.revision)) ||
      (review && !group())
    )
      return;
    if (review && (isButtonDisabled() || shouldHideButton())) return;
    if (isReadOnly()) return;
    const resourceId = (props.resourceId ?? '').trim();
    if (!resourceId) {
      const message = 'Container update action is unavailable for this row.';
      setErrorMessage(message);
      markContainerUpdateError(props.agentId, props.containerId, message);
      return;
    }
    const { agentId, containerId } = props;
    setLocalState('planning');
    try {
      const plan = await ResourceActionsAPI.planAction({
        requestId: newUpdateRequestId(),
        resourceId,
        capabilityName: 'update',
        params: review
          ? {
              networkRevision: review.revision,
              networkMembers: review.members.map(({ name, running, image, imageId, target }) => ({
                name,
                running,
                image,
                imageId,
                target: target ?? '',
              })),
              ...(clients.length ? { upgradeClients: clients.join(',') } : {}),
            }
          : props.composeUpdate
            ? {
                composeRuntime: props.agentId,
                composeProject: props.composeUpdate.project,
                composeService: props.composeUpdate.service,
                sourceHash: props.composeUpdate.sourceHash,
                afterImage: props.composeUpdate.afterImage,
              }
            : {},
        reason: review
          ? `Update ${props.containerName} and reconnect all reviewed VPN clients. Clients that were stopped will stay stopped.`
          : props.composeUpdate
            ? `Review the ${props.composeUpdate.mode === 'git' ? 'Git proposal' : 'local Compose change'} for ${props.composeUpdate.project}/${props.composeUpdate.service}.`
            : `Update container ${props.containerName} to its latest image.`,
        requestedBy: 'ui:container-update',
      });
      if (!plan.allowed) {
        throw new Error(plan.message || 'Pulse refused the update plan.');
      }
      const detail = await ResourceActionsAPI.getAction(plan.actionId);
      setReviewGroup(undefined);
      showReview(detail, agentId, containerId);
      setLocalState('idle');
    } catch (error) {
      const message = getUpdatePlanErrorMessage(error);
      setErrorMessage(message);
      setLocalState('idle');
      if (!review) markContainerUpdateError(agentId, containerId, message);
    }
  };

  const openReview = () => {
    const current = group();
    if (!current) return planUpdateReview();
    setErrorMessage('');
    setReviewGroup({ revision: current.revision, members: current.members.map((m) => ({ ...m })) });
  };

  // One click plans the governed action and opens the review dialog; the
  // dialog is the confirmation surface, so no in-row confirming hop exists.
  const handleClick = async (event: MouseEvent) => {
    event.stopPropagation();
    event.preventDefault();

    const state = currentState();
    if (state === 'queued' || state === 'inconclusive') {
      const actionId = storeState()?.actionId;
      if (!actionId) return;
      // The row can move to another container while the read is in flight.
      const { agentId, containerId } = props;
      try {
        const detail = await ResourceActionsAPI.getAction(actionId);
        showReview(detail, agentId, containerId);
        recordOutcome(detail, agentId, containerId);
        setErrorMessage('');
      } catch {
        setErrorMessage('Could not re-read the action. No new update was sent.');
      }
      return;
    }
    if (state === 'updating' || state === 'success' || state === 'error') return;
    if (isUpdateUnavailable()) return;

    if (state === 'idle') {
      await openReview();
    }
  };

  const handleReviewClosed = () => {
    setReviewDetail(null);
  };

  const handleReviewChanged = (detail: ActionDetailResponse) => {
    setReviewDetail(detail);
    recordOutcome(detail, props.agentId, props.containerId);
  };

  const recordOutcome = (detail: ActionDetailResponse, agentId: string, containerId: string) => {
    const state = detail.audit.state;
    if (state === 'executing') {
      markContainerQueued(agentId, containerId, detail.audit.id);
      props.onUpdateTriggered?.();
      return;
    }
    if (!ACTION_TERMINAL_STATES.includes(state)) return;
    if (state === 'completed') {
      const verification = detail.audit.result?.actionResultV2?.verification;
      if (verification?.status === 'inconclusive') {
        markContainerUpdateInconclusive(agentId, containerId, detail.audit.id);
        props.onUpdateTriggered?.();
        return;
      }
      if (verification?.status === 'contradicted') {
        const message =
          verification.summary?.trim() ||
          'The update ran, but verification failed. See Actions under Alerts for details.';
        setErrorMessage(message);
        markContainerUpdateError(agentId, containerId, message);
        props.onUpdateTriggered?.();
        return;
      }
      markContainerUpdateSuccess(agentId, containerId);
      props.onUpdateTriggered?.();
    } else if (state === 'failed') {
      const truth = detail.audit.result?.actionResultV2;
      if (truth?.execution.reasonCode === 'operator_force_failed') {
        markContainerUpdateInconclusive(agentId, containerId, detail.audit.id);
        return;
      }
      const message =
        truth?.execution.summary?.trim() ||
        truth?.compensation.summary?.trim() ||
        'The update action failed. See Actions under Alerts for the audit trail.';
      setErrorMessage(message);
      markContainerUpdateError(agentId, containerId, message);
    }
  };

  return {
    buttonLabel,
    buttonTooltip,
    canEnableRemoteCommands,
    continueAfterEnableCommands: () => void openReview(),
    group,
    reviewGroup,
    closeGroup: () => setReviewGroup(undefined),
    groupError: errorMessage,
    planGroup: (clients: string[]) => {
      const snapshot = reviewGroup();
      if (snapshot) {
        setErrorMessage('');
        void planUpdateReview(snapshot, clients);
      }
    },
    currentState,
    effectiveHostName,
    effectiveHostCommandsEnabled,
    enableCommandsOpen,
    handleClick,
    handleReviewChanged,
    handleReviewClosed,
    hasUpdate,
    hostCommandTarget,
    isButtonDisabled,
    isCommandChannelOffline,
    isSharedNetwork: () => updateUnavailableReasonCode() === 'docker_network_shared',
    isReadOnly,
    isUpdateUnavailable,
    reviewDetail,
    setEnableCommandsOpen,
    settingsLoaded,
    shouldHideButton,
    updateUnavailableExplanation,
    updateUnavailableReason,
  };
}
