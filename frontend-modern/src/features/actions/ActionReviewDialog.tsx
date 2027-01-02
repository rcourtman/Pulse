import { focusIfLost } from '@/utils/focusIfLost';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { formatRelativeTime } from '@/utils/format';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  Show,
  Suspense,
  lazy,
  createResource,
  createEffect,
  on,
  createMemo,
  createSignal,
  onCleanup,
  type Component,
} from 'solid-js';
import XIcon from 'lucide-solid/icons/x';
import ArrowUpRightIcon from 'lucide-solid/icons/arrow-up-right';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { SecurityAPI } from '@/api/security';
import { Button, ButtonLink } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import type { ActionDetailResponse } from '@/types/actionAudit';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResolvedResource } from '@/features/platformNavigation/useResolvedResource';
import { ActionDecisionPacket } from './ActionDecisionPacket';
import {
  formatActionName,
  getActionAuditStatePresentation,
  getActionOriginDestination,
  getActionResourcePresentation,
} from './actionPresentation';
import { getAPTActionPresentation, getGuestBackupNote } from './aptActionPresentation';

const ActionAuditRecovery = lazy(() => import('./ActionAuditRecovery'));

// The server's bounded reconciliation window is one hour. This is only a
// presentation threshold: the server remains the authority for every write.
const RECEIPT_WAIT_RECOVERY_AGE_MS = 60 * 60 * 1000;
const RECEIPT_POLL_INTERVAL_MS = 4000;
const STEP_POLL_INTERVAL_MS = 2000;

const agedReceiptPending = (detail: ActionDetailResponse | null, now: number): boolean => {
  if (detail?.audit.state !== 'executing' || detail.attempt?.state !== 'receipt_pending') {
    return false;
  }
  const createdAt = Date.parse(detail.attempt.createdAt);
  const updatedAt = Date.parse(detail.attempt.updatedAt);
  return (
    Number.isFinite(createdAt) &&
    Number.isFinite(updatedAt) &&
    now >= Math.max(createdAt, updatedAt) + RECEIPT_WAIT_RECOVERY_AGE_MS
  );
};

export const ActionReviewDialog: Component<{
  detail: ActionDetailResponse | null;
  onClose: () => void;
  onChanged?: (detail: ActionDetailResponse) => void | Promise<void>;
  returnFocus?: () => HTMLElement | undefined;
  /**
   * Link the resource the action acts on. Only a host that keeps the review
   * in the address (the Actions page's `?action=`) should ask: leaving for
   * the resource and pressing Back must return to the same review, and a
   * review opened from the resource itself has nowhere new to go.
   */
  showResourceLink?: boolean;
  /**
   * Set by a page whose own button asked for this action, so that one press
   * here both approves and runs it. Both records are still written.
   */
  confirmLabel?: string;
}> = (props) => {
  const [pending, setPending] = createSignal<'review' | 'execution'>();
  const busy = () => pending() !== undefined;
  const [error, setError] = createSignal('');
  const [receiptWaitingNote, setReceiptWaitingNote] = createSignal('');
  const [receiptRefreshError, setReceiptRefreshError] = createSignal('');
  const [runningStep, setRunningStep] = createSignal<ActionDetailResponse['currentStep']>();
  const [clock, setClock] = createSignal(getServerNow());
  const [canForceFail, setCanForceFail] = createSignal(false);
  const [recoveryOpen, setRecoveryOpen] = createSignal(false);
  const [recoveryReason, setRecoveryReason] = createSignal('');
  const [recoveryConfirmed, setRecoveryConfirmed] = createSignal(false);
  const audit = () => props.detail?.audit;
  // The dialog sets itself up again, focus included, whenever this changes, so
  // a fresh record of the same action must not look like a new opening.
  const isOpen = createMemo(() => Boolean(props.detail));
  const receiptWaiting = () =>
    audit()?.state === 'executing' && props.detail?.attempt?.state === 'receipt_pending';
  const originDestination = () => getActionOriginDestination(audit()?.origin);
  const resource = createMemo(() => {
    const record = audit();
    return record
      ? getActionResourcePresentation(record.request.resourceId, record.resource)
      : { label: '', detail: '' };
  });
  // The review asks the operator to check the resource before approving or
  // retrying, so it links to the page that shows it.
  const registryResource = useResolvedResource(() =>
    props.showResourceLink ? audit()?.request.resourceId : undefined,
  );
  const resourceHref = createMemo(() => {
    const record = audit();
    if (!record || !props.showResourceLink) return null;
    const resolved = registryResource();
    // A bare VM might belong to another platform or to a view this build
    // does not have. Don't focus or offer a provisional Proxmox link while
    // its lookup can still change or remove the destination.
    if (resolved === undefined && record.resource?.type?.trim().toLowerCase() === 'vm') {
      return null;
    }
    return buildResourcePagePath({
      id: record.request.resourceId,
      name: record.resource?.name,
      type: record.resource?.type,
      resource: resolved,
    });
  });
  const readOnly = createMemo(
    () => props.detail?.readOnly === true || presentationPolicyIsReadOnly(),
  );
  const canOfferRecovery = createMemo(
    () => !readOnly() && canForceFail() && agedReceiptPending(props.detail, clock()),
  );
  let activeAuditId: string | undefined;
  createEffect(() => {
    const nextAuditId = props.detail?.audit.id;
    if (nextAuditId !== activeAuditId) {
      activeAuditId = nextAuditId;
      setError('');
      setReceiptWaitingNote('');
    }
  });
  createEffect(() => {
    const detail = props.detail;
    setReceiptRefreshError('');
    setRecoveryOpen(false);
    setRecoveryReason('');
    setRecoveryConfirmed(false);
    setCanForceFail(false);
    if (
      detail?.audit.state !== 'executing' ||
      detail.attempt?.state !== 'receipt_pending' ||
      readOnly()
    ) {
      if (detail?.audit.state !== 'executing' || detail.attempt?.state !== 'receipt_pending') {
        setReceiptWaitingNote('');
      }
      return;
    }
    let current = true;
    void SecurityAPI.getStatus()
      .then((status) => {
        // The route repeats this admin/settings-write gate and additionally
        // checks action-execute authority. Never infer permission from the UI.
        if (current) setCanForceFail(status.settingsCapabilities?.authenticationWrite === true);
      })
      .catch(() => {
        if (current) setCanForceFail(false);
      });
    onCleanup(() => {
      current = false;
    });
  });
  createEffect(() => {
    if (!props.detail) return;
    setClock(getServerNow());
    const timer = window.setInterval(() => setClock(getServerNow()), 1000);
    onCleanup(() => window.clearInterval(timer));
  });
  // Poll automatically while waiting for an agent receipt so long-running
  // updates or dropped HTTP responses settle in the open dialog without manual
  // retries. Re-reading the action record never re-dispatches execution.
  createEffect(() => {
    const actionId = audit()?.id;
    if (!actionId || !receiptWaiting()) return;
    let active = true;
    let polling = false;
    const poll = async () => {
      if (!active || polling || busy()) return;
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
      polling = true;
      try {
        const latest = await ResourceActionsAPI.getAction(actionId);
        if (!active) return;
        setReceiptRefreshError('');
        if (latest.audit.state !== 'executing') {
          setError('');
          setReceiptWaitingNote('');
        }
        await props.onChanged?.(latest);
      } catch {
        /* keep waiting quietly until the next automatic poll or manual check */
      } finally {
        polling = false;
      }
    };
    const timer = window.setInterval(() => {
      void poll();
    }, RECEIPT_POLL_INTERVAL_MS);
    onCleanup(() => {
      active = false;
      window.clearInterval(timer);
    });
  });
  // The execute request stays open until the action ends. Read the agent's
  // current step beside it, without handing this half-finished record to the
  // page: it would replace the review with the lost-connection notice.
  createEffect(() => {
    const actionId = audit()?.id;
    if (!actionId || pending() !== 'execution') return;
    let active = true;
    let polling = false;
    const poll = async () => {
      if (polling || document.visibilityState === 'hidden') return;
      polling = true;
      try {
        const latest = await ResourceActionsAPI.getAction(actionId);
        if (active) setRunningStep(latest.currentStep);
      } catch {
        /* the execute request still reports the outcome */
      } finally {
        polling = false;
      }
    };
    const timer = window.setInterval(() => void poll(), STEP_POLL_INTERVAL_MS);
    onCleanup(() => {
      active = false;
      window.clearInterval(timer);
      setRunningStep(undefined);
    });
  });
  // A decision disables its button and the next state often has other buttons.
  // Stay on the button when it remains, or move to the title beside the new state.
  let title: HTMLHeadingElement | undefined;
  let control: HTMLButtonElement | undefined;
  createEffect(
    on([busy, () => audit()?.state], ([isBusy]) => {
      if (isBusy) {
        const active = document.activeElement;
        if (active instanceof HTMLButtonElement) control = active;
        return;
      }
      const used = control;
      control = undefined;
      focusIfLost(() => (used?.isConnected && !used.disabled ? used : title));
    }),
  );
  const currentStep = () =>
    pending() === 'execution'
      ? runningStep()
      : receiptWaiting()
        ? props.detail?.currentStep
        : undefined;
  const hasCurrentPolicyProvenance = createMemo(
    () => audit()?.plan.policyDecision?.status === 'resolved',
  );
  const readiness = createMemo(() => props.detail?.readiness);
  const reviewedPlanHash = createMemo(() => audit()?.plan.planHash?.trim() || '');
  // Do not offer approval while a held or incomplete review hides affected clients.
  const networkParams = createMemo(() => {
    const request = audit()?.request;
    const params = request?.params;
    return request?.capabilityName === 'update' &&
      params &&
      ('networkRevision' in params || 'networkMembers' in params || 'upgradeClients' in params)
      ? params
      : undefined;
  });
  const [networkModule] = createResource(
    () => !!networkParams() && isFeatureAvailable('dockerNetworkUpdate'),
    () => import('./NetworkUpdateReview').catch(() => null),
  );
  const networkReview = createMemo(() => {
    const params = networkParams();
    if (params && isFeatureAvailable('dockerNetworkUpdate'))
      return networkModule()?.renderNetworkReview(params);
  });
  const reviewComplete = () => !networkParams() || !!networkReview();
  const aptParametersValid = createMemo(() => {
    const action = audit();
    return action ? getAPTActionPresentation(action)?.parametersValid !== false : false;
  });
  const isExpired = createMemo(() => {
    const expiresAt = audit()?.plan.expiresAt;
    if (!expiresAt) return true;
    const timestamp = new Date(expiresAt).valueOf();
    return Number.isNaN(timestamp) || timestamp <= clock();
  });
  const canReject = () =>
    !readOnly() &&
    reviewedPlanHash() &&
    hasCurrentPolicyProvenance() &&
    aptParametersValid() &&
    reviewComplete() &&
    !isExpired() &&
    audit()?.state === 'pending_approval';
  const canApprove = () => canReject() && readiness()?.ready === true;
  // Low-risk capabilities (rollback-supported, routine) collapse the decision
  // to one confirmation: a single click records the approval and dispatches
  // execution. Both lifecycle records are still written server-side.
  const singleConfirmation = createMemo(
    () =>
      !networkParams() &&
      (Boolean(props.confirmLabel) || audit()?.capabilityAutoAuthorization === 'low_risk'),
  );
  const canExecute = () =>
    !readOnly() &&
    reviewedPlanHash() &&
    hasCurrentPolicyProvenance() &&
    aptParametersValid() &&
    reviewComplete() &&
    !isExpired() &&
    readiness()?.ready === true &&
    (audit()?.state === 'approved' ||
      (audit()?.state === 'planned' && !audit()?.plan.requiresApproval));
  const invalidActionMessage = createMemo(() => {
    const state = audit()?.state;
    const actionable =
      state === 'pending_approval' ||
      state === 'approved' ||
      state === 'planned' ||
      state === 'expired';
    if (!actionable) return '';
    if (readOnly())
      return 'This session is read-only. You can inspect the action and its policy evidence, but you cannot approve or run it.';
    if (!reviewedPlanHash())
      return 'This action has no reviewed plan identity. Close it and create a new plan before approving or running anything.';
    if (!hasCurrentPolicyProvenance())
      return 'This action has no current server policy provenance. Close it and create a new plan before approving or running anything.';
    if (!reviewComplete())
      return networkModule.loading
        ? 'Loading the reviewed changes…'
        : 'This build cannot display all reviewed changes. Close the action and review it again.';
    if (!aptParametersValid())
      return 'This host-maintenance action contains unexpected operator-selected parameters. Close it and create a new plan. Do not approve or run this record.';
    if (readiness() && !readiness()!.ready) {
      return [readiness()!.message, readiness()!.remediation].filter(Boolean).join(' ');
    }
    if (isExpired())
      return 'This action review expired. Refresh the plan so current resource and policy state can be checked again.';
    return '';
  });

  const guestBackup = createMemo(() => {
    const action = audit();
    return action ? getGuestBackupNote(action, clock()) : undefined;
  });

  const canRefreshPlan = createMemo(
    () =>
      !readOnly() &&
      reviewComplete() &&
      Boolean(reviewedPlanHash()) &&
      (readiness()?.refreshable === true || isExpired()) &&
      ['planned', 'pending_approval', 'approved', 'expired'].includes(audit()?.state ?? ''),
  );

  const actionableErrorMessage = (cause: unknown, fallback: string): string => {
    if (!(cause instanceof Error)) return fallback;
    const details = (cause as Error & { details?: Record<string, string> }).details;
    const reason = details?.reason?.trim();
    return reason || cause.message || fallback;
  };

  const refresh = async (): Promise<ActionDetailResponse | undefined> => {
    const actionId = audit()?.id;
    if (!actionId) return undefined;
    const detail = await ResourceActionsAPI.getAction(actionId);
    await props.onChanged?.(detail);
    return detail;
  };

  const refreshReceipt = async () => {
    const actionId = audit()?.id;
    if (!actionId || !receiptWaiting() || busy()) return;
    setPending('review');
    setReceiptRefreshError('');
    try {
      const latest = await ResourceActionsAPI.getAction(actionId);
      await props.onChanged?.(latest);
    } catch {
      setReceiptRefreshError('Could not re-read this action. No new action was sent.');
    } finally {
      setPending(undefined);
    }
  };

  const decide = async (outcome: 'approved' | 'rejected') => {
    const action = audit();
    if (!action || busy()) return;
    setPending('review');
    setError('');
    try {
      await ResourceActionsAPI.decideAction(
        action.id,
        outcome,
        reviewedPlanHash(),
        `Operator ${outcome} from Actions review.`,
      );
      await refresh();
      notificationStore.success(
        outcome === 'approved'
          ? 'Approved. Nothing has run yet. Press Run action when you are ready.'
          : 'Action rejected.',
      );
      if (outcome === 'rejected') props.onClose();
    } catch (cause) {
      setError(actionableErrorMessage(cause, 'The decision could not be recorded.'));
    } finally {
      setPending(undefined);
    }
  };

  const refreshPlan = async () => {
    const action = audit();
    if (!action || busy()) return;
    setPending('review');
    setError('');
    try {
      const replacement = await ResourceActionsAPI.refreshAction(action.id, reviewedPlanHash());
      await props.onChanged?.(replacement);
      notificationStore.success('Plan refreshed. Review the replacement before approving it.');
    } catch (cause) {
      setError(actionableErrorMessage(cause, 'The action plan could not be refreshed.'));
      try {
        await refresh();
      } catch {
        /* preserve the refresh failure */
      }
    } finally {
      setPending(undefined);
    }
  };

  const execute = async (approve = false) => {
    const action = audit();
    if (!action || busy()) return;
    setPending('execution');
    setError('');
    setReceiptWaitingNote('');
    try {
      const hash = reviewedPlanHash();
      if (approve) {
        await ResourceActionsAPI.decideAction(
          action.id,
          'approved',
          hash,
          'Operator approved from Actions review.',
        );
      }
      await ResourceActionsAPI.executeAction(
        action.id,
        hash,
        'Operator confirmed execution from Actions review.',
      );
      await refresh();
      notificationStore.success(
        approve
          ? 'Action approved and dispatched. Review the recorded outcome below.'
          : 'Action sent. Its recorded outcome is below.',
      );
    } catch (cause) {
      let latest: ActionDetailResponse | undefined;
      try {
        latest = await ResourceActionsAPI.getAction(action.id);
      } catch {
        /* keep the actionable execution error */
      }
      if (latest?.audit.state === 'executing' && latest.attempt?.state === 'receipt_pending') {
        setError('');
        setReceiptWaitingNote(
          'The request lost its connection before finishing, but Pulse already sent this action once. Checking automatically for the agent receipt.',
        );
      } else if (latest?.audit.result?.actionResultV2) {
        setError('');
        setReceiptWaitingNote('');
      } else {
        setError(
          actionableErrorMessage(
            cause,
            approve ? 'The action could not be approved and run.' : 'The action could not be run.',
          ),
        );
      }
      if (latest) {
        await props.onChanged?.(latest);
      }
    } finally {
      setPending(undefined);
    }
  };

  const closeStuckAudit = async () => {
    const currentDetail = props.detail;
    const reason = recoveryReason().trim();
    if (
      !currentDetail ||
      !canOfferRecovery() ||
      !recoveryOpen() ||
      !recoveryConfirmed() ||
      reason.length < 15 ||
      busy()
    )
      return;

    setPending('review');
    setError('');
    let recorded = false;
    try {
      const latest = await ResourceActionsAPI.getAction(currentDetail.audit.id);
      if (
        !agedReceiptPending(latest, getServerNow()) ||
        latest.attempt?.id !== currentDetail.attempt?.id ||
        latest.attempt?.updatedAt !== currentDetail.attempt?.updatedAt
      ) {
        await props.onChanged?.(latest);
        setRecoveryOpen(false);
        setError(
          'The action changed while you were reviewing it. No audit override was sent. Review its latest outcome.',
        );
        return;
      }

      const outcome = await ResourceActionsAPI.forceFailAction(currentDetail.audit.id, reason);
      recorded = true;
      // Keep the server's terminal audit visible even if the follow-up read
      // fails; do not invite a second override after a successful mutation.
      let displayed: ActionDetailResponse = { ...latest, audit: outcome.audit };
      try {
        displayed = await ResourceActionsAPI.getAction(currentDetail.audit.id);
      } catch {
        setError(
          'The audit was closed, but its latest details could not be loaded. Refresh the action history.',
        );
      }
      await props.onChanged?.(displayed);
      setRecoveryOpen(false);
      notificationStore.success(
        'Audit closed with an unknown operation outcome. Check the resource before any retry.',
      );
    } catch (cause) {
      setError(
        recorded
          ? 'The audit was closed, but the view could not refresh. Reload action history before doing anything else.'
          : actionableErrorMessage(cause, 'The audit could not be closed.'),
      );
      if (!recorded) {
        try {
          await refresh();
        } catch {
          /* preserve the override failure */
        }
      }
    } finally {
      setPending(undefined);
    }
  };

  return (
    <Dialog
      isOpen={isOpen()}
      onClose={props.onClose}
      ariaLabelledBy="action-review-title"
      returnFocus={props.returnFocus}
      panelClass="max-w-3xl"
    >
      <Show when={audit()}>
        {(record) => (
          <div class="flex max-h-[min(90vh,900px)] flex-col">
            <header class="flex items-start justify-between gap-3 border-b border-border bg-surface-alt/70 px-4 py-2.5">
              <div class="min-w-0">
                <p class="text-[10px] font-semibold uppercase tracking-wide text-muted">
                  Governed action review
                </p>
                <div class="mt-0.5 flex flex-wrap items-center gap-2">
                  <h2
                    ref={title}
                    id="action-review-title"
                    tabIndex={-1}
                    class="outline-hidden text-base font-medium text-heading leading-snug"
                  >
                    {formatActionName(record().request.capabilityName)}
                  </h2>
                  <MetadataBadge
                    tone={
                      receiptWaiting() ? 'warning' : getActionAuditStatePresentation(record()).tone
                    }
                  >
                    <span role="status">
                      {receiptWaiting()
                        ? 'Receipt pending'
                        : pending() === 'execution'
                          ? 'Waiting for result'
                          : getActionAuditStatePresentation(record()).label}
                    </span>
                  </MetadataBadge>
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
                  <span>
                    {resource().label}
                    <Show when={resource().detail}> · {resource().detail}</Show>
                  </span>
                  <Show when={resourceHref()}>
                    {(href) => (
                      <ButtonLink
                        href={href()}
                        variant="ghost"
                        size="xs"
                        class="min-h-11 gap-1 px-1.5 sm:min-h-0"
                      >
                        Open resource
                        <ArrowUpRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
                      </ButtonLink>
                    )}
                  </Show>
                  <Show when={originDestination()}>
                    {(destination) => (
                      <ButtonLink
                        href={destination().href}
                        variant="ghost"
                        size="xs"
                        class="min-h-11 gap-1 px-1.5 sm:min-h-0"
                      >
                        {destination().exact ? 'Open Patrol record' : 'Open Patrol'}
                        <ArrowUpRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
                      </ButtonLink>
                    )}
                  </Show>
                </div>
              </div>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Close action review"
                onClick={props.onClose}
              >
                <XIcon class="h-4 w-4" />
              </Button>
            </header>
            <Show when={currentStep()}>
              {(step) => (
                <p
                  data-testid="action-current-step"
                  class="border-b border-border px-4 py-2 text-sm"
                >
                  <span role="status" class="break-words font-medium">
                    {step().message}
                  </span>{' '}
                  <span class="text-xs text-muted">
                    Reported {formatRelativeTime(step().reportedAt, { now: clock() })}
                  </span>
                </p>
              )}
            </Show>
            <div class="overflow-y-auto px-4 py-3">
              <Show when={receiptWaiting()}>
                <section
                  aria-labelledby="action-receipt-waiting-heading"
                  data-testid="action-receipt-waiting"
                  class="mb-3 rounded-md border border-amber-300 bg-amber-50 p-3 text-xs dark:bg-amber-950/40"
                >
                  <h3 id="action-receipt-waiting-heading" class="font-semibold">
                    Waiting for the agent receipt
                  </h3>
                  <p class="mt-2">
                    Pulse sent this action once, but its outcome is not known yet. The agent may
                    still be working or may have finished. Do not start the action again from a new
                    plan. Check the actual resource if the wait persists.
                  </p>
                  <Show when={receiptWaitingNote()}>
                    <p
                      data-testid="action-receipt-waiting-note"
                      class="mt-2 font-medium text-amber-950 dark:text-amber-100"
                    >
                      {receiptWaitingNote()}
                    </p>
                  </Show>
                  <div class="mt-3 flex flex-wrap items-center gap-3">
                    <Button
                      variant="secondary"
                      size="sm"
                      isLoading={busy()}
                      onClick={() => void refreshReceipt()}
                    >
                      Check for receipt
                    </Button>
                    <span class="text-xs text-muted">
                      Checking automatically every few seconds while this dialog is open.
                    </span>
                  </div>
                  <Show when={receiptRefreshError()}>
                    <p role="alert" class="mt-2 text-red-800 dark:text-red-200">
                      {receiptRefreshError()}
                    </p>
                  </Show>
                </section>
              </Show>
              <Show when={guestBackup()}>
                {(note) => (
                  <p
                    data-testid="action-guest-backup"
                    class={`mb-3 rounded-md border p-3 text-xs ${
                      note().recent
                        ? 'border-border bg-surface text-base-content'
                        : 'border-amber-300 bg-amber-50 text-amber-950 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-100'
                    }`}
                  >
                    {note().text}
                  </p>
                )}
              </Show>
              <ActionDecisionPacket
                networkReview={networkReview()}
                audit={record()}
                detail={props.detail ?? undefined}
              />
              <Show when={canOfferRecovery()}>
                <Suspense>
                  <ActionAuditRecovery
                    recoveryOpen={recoveryOpen}
                    setRecoveryOpen={setRecoveryOpen}
                    recoveryReason={recoveryReason}
                    setRecoveryReason={setRecoveryReason}
                    recoveryConfirmed={recoveryConfirmed}
                    setRecoveryConfirmed={setRecoveryConfirmed}
                    busy={busy}
                    closeStuckAudit={closeStuckAudit}
                  />
                </Suspense>
              </Show>
              <Show when={invalidActionMessage()}>
                <div
                  role="alert"
                  data-testid="action-review-invalid"
                  class="mt-4 rounded-sm border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
                >
                  {invalidActionMessage()}
                </div>
              </Show>
              <Show when={error()}>
                <div
                  role="alert"
                  class="mt-4 rounded-sm border border-red-300 bg-red-50 p-3 text-sm text-red-800 dark:bg-red-950/40 dark:text-red-200"
                >
                  {error()}
                </div>
              </Show>
            </div>
            <footer class="flex flex-col-reverse gap-2 border-t border-border bg-surface-alt/70 px-4 py-2.5 sm:flex-row sm:justify-end">
              <Button onClick={props.onClose}>Close</Button>
              <Show when={canRefreshPlan()}>
                <Button variant="primary" isLoading={busy()} onClick={() => void refreshPlan()}>
                  Refresh plan
                </Button>
              </Show>
              <Show when={canReject()}>
                <Button variant="danger" disabled={busy()} onClick={() => void decide('rejected')}>
                  Reject
                </Button>
              </Show>
              <Show when={canApprove()}>
                <Show
                  when={singleConfirmation()}
                  fallback={
                    <Button
                      variant="primary"
                      isLoading={busy()}
                      onClick={() => void decide('approved')}
                    >
                      Approve
                    </Button>
                  }
                >
                  <Button variant="primary" isLoading={busy()} onClick={() => void execute(true)}>
                    {props.confirmLabel ?? 'Approve and run'}
                  </Button>
                </Show>
              </Show>
              <Show when={canExecute()}>
                <Button variant="primary" isLoading={busy()} onClick={() => void execute()}>
                  {props.confirmLabel ?? 'Run action'}
                </Button>
              </Show>
            </footer>
          </div>
        )}
      </Show>
    </Dialog>
  );
};
