import { Show, createEffect, createSignal, on, onCleanup, type Component } from 'solid-js';
import {
  getPatrolUpdates,
  installPatrolUpdatesNow,
  savePatrolUpdates,
  stopPatrolUpdates,
  type PatrolUpdateSchedule as Schedule,
  type PatrolUpdateView,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { presentationPolicyHidesUpgradePrompts } from '@/stores/sessionPresentationPolicy';
import { focusFirstField, focusWhenShown } from '@/utils/focusRescue';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  PATROL_NEEDS_PRO,
  PATROL_UPDATES_REFRESH_MS,
  canUpdateNow,
  patrolListNote,
  describePatrolUpdateSchedule,
  patrolBackupAge,
  patrolKeptBack,
  PatrolUpdateFields,
  suggestedPatrolUpdateSchedule,
} from './PatrolUpdateFields';
import { PatrolUpdateGap } from './PatrolUpdateGap';
import {
  PATROL_CHECKS_UPDATE,
  PATROL_STOPPED_UPDATES,
  patrolUpdateNextStep,
  patrolWaitsForAnother,
} from './patrolUpdateHold';
import { sessionCanActOnPatrolActions } from './patrolSessionAccess';

interface PatrolUpdateScheduleProps {
  resourceId: string;
}

const BUTTON_CLASS = 'min-h-11 sm:min-h-0';
/** Lets someone hand the updates of one resource to Patrol, at a time that suits them. */
export const PatrolUpdateSchedule: Component<PatrolUpdateScheduleProps> = (props) => {
  const now = useRelativeTimeNow();
  const [view, setView] = createSignal<PatrolUpdateView | null>(null);
  const [draft, setDraft] = createSignal<Schedule | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [stopping, setStopping] = createSignal(false);
  const [error, setError] = createSignal('');

  createEffect(
    on(
      () => props.resourceId,
      (resourceId) => {
        setView(null);
        setDraft(null);
        setStopping(false);
        setError('');
        void getPatrolUpdates(resourceId)
          .then((next) => {
            if (props.resourceId === resourceId) setView(next);
          })
          // Without this the tab still works for everything Patrol watches.
          .catch(() => undefined);
      },
    ),
  );

  // An update can start, and end, while someone is looking.
  const refresh = window.setInterval(() => {
    const resourceId = props.resourceId;
    if (!view()?.plan || draft() || busy() || document.hidden) return;
    // The checks above speak of the same updates.
    void patrolRoundsStore.refresh();
    void getPatrolUpdates(resourceId)
      .then((next) => {
        if (props.resourceId === resourceId && !draft() && !busy()) setView(next);
      })
      .catch(() => undefined);
  }, PATROL_UPDATES_REFRESH_MS);
  onCleanup(() => window.clearInterval(refresh));

  const change = async (action: () => Promise<PatrolUpdateView>) => {
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      setView(await action());
      setDraft(null);
      setStopping(false);
    } catch (cause) {
      setError(
        cause instanceof Error && cause.message
          ? cause.message
          : 'Pulse could not do that. Try again.',
      );
    } finally {
      setBusy(false);
    }
  };

  let editButton: HTMLButtonElement | undefined;
  let stopButton: HTMLButtonElement | undefined;

  const save = (schedule: Schedule) =>
    change(() => savePatrolUpdates(props.resourceId, schedule, view()?.plan?.revision ?? 0));

  const carryOn = () => {
    const { revision, days, start_minute, end_minute, timezone, backup_days, first } =
      view()!.plan!;
    const schedule = { days, start_minute, end_minute, timezone, backup_days, first };
    return change(() => savePatrolUpdates(props.resourceId, schedule, revision, true));
  };

  const edit = () => {
    const plan = view()?.plan;
    setError('');
    setDraft(
      plan
        ? {
            days: plan.days,
            start_minute: plan.start_minute,
            end_minute: plan.end_minute,
            timezone: plan.timezone,
            backup_days: plan.backup_days,
            first: plan.first,
          }
        : suggestedPatrolUpdateSchedule(Boolean(view()?.status.guest)),
    );
  };

  const waitsForAnother = () => Boolean(view() && patrolWaitsForAnother(view()!));
  const waiting = (status: PatrolUpdateView['status']) => {
    const kept = patrolKeptBack(status.kept_back);
    if (status.waiting > 0) {
      const count = status.waiting === 1 ? '1 update is' : `${status.waiting} updates are`;
      return [`${count} waiting.`, kept].filter(Boolean).join(' ');
    }
    return status.stale_lists
      ? "Pulse can't tell which updates are waiting, because its package lists are missing or old. Patrol fetches new ones before it installs."
      : kept || patrolListNote(status) || 'No updates are waiting.';
  };

  return (
    <Show when={view()}>
      {(current) => {
        const status = () => current().status;
        const plan = () => current().plan;
        const offersPro = () => Boolean(status().needs_pro);
        return (
          <section
            class="rounded-lg border border-border p-3"
            aria-label="Updates"
            data-testid="patrol-update-schedule"
          >
            <h3 class="text-sm font-semibold text-base-content">Updates</h3>
            <Show when={error()}>
              <InlineNotice tone="danger" role="alert" class="mt-2">
                {error()}
              </InlineNotice>
            </Show>
            <Show when={(plan()?.stopped || status().changed) && !draft()}>
              <InlineNotice tone="warning" class="mt-2">
                <p>
                  {status().changed
                    ? `Patrol installs nothing here. ${status().blocked ?? ''}`
                    : `${PATROL_STOPPED_UPDATES} ${plan()?.last_run?.summary ?? ''}`}
                </p>
                <Show when={sessionCanActOnPatrolActions()}>
                  <Button
                    variant="secondary"
                    size="sm"
                    class={`mt-2 ${BUTTON_CLASS}`}
                    isLoading={busy()}
                    onClick={() => void carryOn()}
                  >
                    Carry on installing updates
                  </Button>
                </Show>
              </InlineNotice>
            </Show>
            <Show
              when={draft()}
              fallback={
                <div class="mt-1 flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <div class="min-w-0 space-y-0.5 text-sm text-muted">
                    <Show
                      when={plan()}
                      fallback={
                        <p>
                          <Show
                            when={!status().gap}
                            fallback={
                              <>
                                Patrol can't install updates here yet.{' '}
                                <PatrolUpdateGap status={status()} />
                              </>
                            }
                          >
                            {waiting(status())}{' '}
                            {offersPro() && presentationPolicyHidesUpgradePrompts()
                              ? PATROL_NEEDS_PRO
                              : 'Patrol can install updates for you, at a time you choose.'}
                          </Show>
                        </p>
                      }
                    >
                      {(saved) => (
                        <>
                          <Show when={offersPro()}>
                            <p class="text-base-content">
                              Patrol isn't installing updates now, because that needs Pulse Pro.
                              This schedule is kept.
                            </p>
                          </Show>
                          <p classList={{ 'text-base-content': !offersPro() }}>
                            The saved schedule is {describePatrolUpdateSchedule(saved())}
                            <Show when={saved().backup_days > 0}>
                              , with a backup from {patrolBackupAge(saved().backup_days)}
                            </Show>
                            .
                          </p>
                          <p>
                            {status().installing ? (
                              'Patrol is installing updates now.'
                            ) : status().gap ? (
                              <PatrolUpdateGap status={status()} />
                            ) : (
                              (!status().changed && status().blocked) ||
                              [waiting(status()), patrolUpdateNextStep(current())]
                                .filter(Boolean)
                                .join(' ')
                            )}
                            <Show
                              when={
                                !saved().stopped &&
                                !status().installing &&
                                !(waitsForAnother() && saved().last_run?.state === 'skipped') &&
                                saved().last_run
                              }
                            >
                              {(run) => (
                                <>
                                  {' '}
                                  Last time, {formatRelativeTime(run().at, { now: now() })}:{' '}
                                  {run().summary}
                                </>
                              )}
                            </Show>
                            <Show when={saved().watch}> {PATROL_CHECKS_UPDATE}</Show>
                          </p>
                        </>
                      )}
                    </Show>
                    <Show when={status().reboot_required}>
                      <p>
                        Restart it to finish installing earlier updates. Patrol doesn't do that by
                        itself.
                      </p>
                    </Show>
                  </div>
                  <Show when={sessionCanActOnPatrolActions()}>
                    <div class="flex shrink-0 gap-1">
                      <Show
                        when={stopping()}
                        fallback={
                          <>
                            <Show when={canUpdateNow(current())}>
                              <Button
                                variant="secondary"
                                size="sm"
                                class={BUTTON_CLASS}
                                isLoading={busy()}
                                onClick={() =>
                                  void change(() =>
                                    installPatrolUpdatesNow(props.resourceId, plan()!.revision),
                                  )
                                }
                              >
                                Update now
                              </Button>
                            </Show>
                            <Show when={!status().gap && !offersPro()}>
                              <Button
                                ref={editButton}
                                variant={plan() ? 'ghost' : 'secondary'}
                                size="sm"
                                class={BUTTON_CLASS}
                                onClick={edit}
                              >
                                {plan() ? 'Change' : 'Keep it updated'}
                              </Button>
                            </Show>
                            <Show
                              when={
                                offersPro() &&
                                !status().gap &&
                                !presentationPolicyHidesUpgradePrompts()
                              }
                            >
                              <UpgradeButtonLink
                                destination={getUpgradeActionDestination('ai_autofix')}
                                size="sm"
                                mobileFullWidth={false}
                                class={BUTTON_CLASS}
                              >
                                Get Pro to turn this on
                              </UpgradeButtonLink>
                            </Show>
                            <Show when={plan()}>
                              <Button
                                ref={stopButton}
                                variant="ghost"
                                size="sm"
                                class={BUTTON_CLASS}
                                onClick={() => setStopping(true)}
                              >
                                Turn off
                              </Button>
                            </Show>
                          </>
                        }
                      >
                        <Button
                          variant="danger"
                          size="sm"
                          class={BUTTON_CLASS}
                          isLoading={busy()}
                          onClick={() =>
                            void change(async () => {
                              await stopPatrolUpdates(props.resourceId);
                              return getPatrolUpdates(props.resourceId);
                            })
                          }
                        >
                          Stop installing updates
                        </Button>
                        <Button
                          ref={focusWhenShown}
                          variant="ghost"
                          size="sm"
                          class={BUTTON_CLASS}
                          disabled={busy()}
                          onClick={() => {
                            setStopping(false);
                            queueMicrotask(() => stopButton?.focus());
                          }}
                        >
                          Keep
                        </Button>
                      </Show>
                    </div>
                  </Show>
                </div>
              }
            >
              {(schedule) => (
                <form
                  ref={focusFirstField}
                  class="mt-2 space-y-3"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void save(schedule());
                  }}
                >
                  <PatrolUpdateFields
                    schedule={schedule()}
                    guest={status().guest}
                    onChange={setDraft}
                  />
                  <div class="flex flex-wrap gap-2">
                    <Button
                      type="submit"
                      variant="primary"
                      size="sm"
                      class={BUTTON_CLASS}
                      isLoading={busy()}
                    >
                      Save
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      class={BUTTON_CLASS}
                      disabled={busy()}
                      onClick={() => {
                        setDraft(null);
                        setError('');
                        queueMicrotask(() => editButton?.focus());
                      }}
                    >
                      Cancel
                    </Button>
                  </div>
                </form>
              )}
            </Show>
          </section>
        );
      }}
    </Show>
  );
};
