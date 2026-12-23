import {
  For,
  Show,
  createEffect,
  createSignal,
  createUniqueId,
  on,
  type Component,
} from 'solid-js';
import {
  getPatrolUpdates,
  savePatrolUpdates,
  stopPatrolUpdates,
  type PatrolUpdateSchedule as Schedule,
  type PatrolUpdateView,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { controlClass, formField, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SelectablePillButton } from '@/components/shared/SelectablePillButton';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesUpgradePrompts } from '@/stores/sessionPresentationPolicy';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { sessionCanActOnPatrolActions } from './patrolSessionAccess';

interface PatrolUpdateScheduleProps {
  resourceId: string;
}

const BUTTON_CLASS = 'min-h-11 sm:min-h-0';
const DAYS = [
  ['mon', 'Monday'],
  ['tue', 'Tuesday'],
  ['wed', 'Wednesday'],
  ['thu', 'Thursday'],
  ['fri', 'Friday'],
  ['sat', 'Saturday'],
  ['sun', 'Sunday'],
] as const;
const BACKUP_DAYS = [1, 3, 7, 14, 30];

const toClock = (minute: number) =>
  `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(minute % 60).padStart(2, '0')}`;

const toMinute = (clock: string) => {
  const [hours, minutes] = clock.split(':').map(Number);
  return hours * 60 + minutes;
};

const describeSchedule = (schedule: Schedule) => {
  const list = (days: readonly (readonly [string, string])[]) =>
    new Intl.ListFormat(undefined).format(days.map(([, name]) => name));
  const chosen = DAYS.filter(([day]) => schedule.days.includes(day));
  const others = DAYS.filter(([day]) => !schedule.days.includes(day));
  const days =
    chosen.length === 0 ? 'day' : others.length < 3 ? `day except ${list(others)}` : list(chosen);
  return `every ${days} between ${toClock(schedule.start_minute)} and ${toClock(schedule.end_minute)}`;
};

const backupAge = (days: number) => (days === 1 ? 'a day' : `${days} days`);

/** Lets someone hand the updates of one resource to Patrol, at a time that suits them. */
export const PatrolUpdateSchedule: Component<PatrolUpdateScheduleProps> = (props) => {
  const id = createUniqueId();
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

  const save = (schedule: Schedule) =>
    change(() => savePatrolUpdates(props.resourceId, schedule, view()?.plan?.revision ?? 0));

  const edit = () => {
    const plan = view()?.plan;
    setError('');
    setDraft({
      days: plan?.days ?? [],
      start_minute: plan?.start_minute ?? 3 * 60,
      end_minute: plan?.end_minute ?? 5 * 60,
      timezone: plan?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone,
      backup_days: plan?.backup_days ?? (view()?.status.guest ? 7 : 0),
    });
  };

  const update = (part: Partial<Schedule>) =>
    setDraft((current) => (current ? { ...current, ...part } : current));

  // No days means every day, so the last one cannot be switched off.
  const dayChosen = (schedule: Schedule, day: string) =>
    schedule.days.length === 0 || schedule.days.includes(day);
  const toggleDay = (schedule: Schedule, day: string) => {
    const days = DAYS.map(([name]) => name).filter((name) =>
      name === day ? !dayChosen(schedule, name) : dayChosen(schedule, name),
    );
    if (days.length > 0) update({ days: days.length === DAYS.length ? [] : days });
  };

  const waiting = (count: number) =>
    count === 0
      ? 'No updates are waiting.'
      : count === 1
        ? '1 update is waiting.'
        : `${count} updates are waiting.`;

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
            <h4 class="text-sm font-semibold text-base-content">Updates</h4>
            <Show when={error()}>
              <InlineNotice tone="danger" role="alert" class="mt-2">
                {error()}
              </InlineNotice>
            </Show>
            <Show when={plan()?.stopped && !draft()}>
              <InlineNotice tone="warning" class="mt-2">
                <p>
                  Patrol stopped installing updates here because the last one failed.{' '}
                  {plan()?.last_run?.summary}
                </p>
                <Show when={sessionCanActOnPatrolActions()}>
                  <Button
                    variant="secondary"
                    size="sm"
                    class={`mt-2 ${BUTTON_CLASS}`}
                    isLoading={busy()}
                    onClick={() => void save(plan()!)}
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
                          <Show when={!status().gap} fallback={status().gap}>
                            {waiting(status().waiting)}
                            <Show when={!offersPro() || !presentationPolicyHidesUpgradePrompts()}>
                              {' '}
                              Patrol can install updates for you, at a time you choose.
                            </Show>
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
                            {offersPro() ? 'With Pro, Patrol' : 'Patrol'} installs updates{' '}
                            {describeSchedule(saved())}
                            <Show when={saved().backup_days > 0}>
                              , with a backup from the last {backupAge(saved().backup_days)}
                            </Show>
                            .
                          </p>
                          <p>
                            {status().gap || status().blocked || waiting(status().waiting)}
                            <Show when={!saved().stopped && saved().last_run}>
                              {(run) => (
                                <>
                                  {' '}
                                  Last time, {formatRelativeTime(run().at, { now: now() })}:{' '}
                                  {run().summary}
                                </>
                              )}
                            </Show>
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
                            <Show when={!status().gap && !offersPro()}>
                              <Button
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
                          variant="ghost"
                          size="sm"
                          class={BUTTON_CLASS}
                          disabled={busy()}
                          onClick={() => setStopping(false)}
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
                  class="mt-2 space-y-3"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void save(schedule());
                  }}
                >
                  <div role="group" aria-label="Days" class="flex flex-wrap gap-1.5">
                    <For each={DAYS}>
                      {([day, name]) => (
                        <SelectablePillButton
                          active={dayChosen(schedule(), day)}
                          aria-label={name}
                          onClick={() => toggleDay(schedule(), day)}
                        >
                          {name.slice(0, 3)}
                        </SelectablePillButton>
                      )}
                    </For>
                  </div>
                  <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
                    <div class={formField}>
                      <label class={labelClass()} for={`${id}-from`}>
                        Not before
                      </label>
                      <input
                        id={`${id}-from`}
                        type="time"
                        required
                        class={controlClass()}
                        value={toClock(schedule().start_minute)}
                        onChange={(event) => {
                          const value = event.currentTarget.value;
                          if (value) update({ start_minute: toMinute(value) });
                        }}
                      />
                    </div>
                    <div class={formField}>
                      <label class={labelClass()} for={`${id}-to`}>
                        Not after
                      </label>
                      <input
                        id={`${id}-to`}
                        type="time"
                        required
                        class={controlClass()}
                        value={toClock(schedule().end_minute)}
                        onChange={(event) => {
                          const value = event.currentTarget.value;
                          if (value) update({ end_minute: toMinute(value) });
                        }}
                      />
                    </div>
                    <Show when={status().guest}>
                      <FormSelect
                        label="Only with a backup from"
                        fieldClass="col-span-2 sm:col-span-1"
                        value={String(schedule().backup_days)}
                        onChange={(event) =>
                          update({ backup_days: Number(event.currentTarget.value) })
                        }
                      >
                        <For each={BACKUP_DAYS}>
                          {(days) => (
                            <option value={String(days)}>the last {backupAge(days)}</option>
                          )}
                        </For>
                        <option value="0">Don't check for a backup</option>
                      </FormSelect>
                    </Show>
                  </div>
                  <p class="text-xs text-muted">
                    Times are in {schedule().timezone.replace(/_/g, ' ')}. Services can restart
                    briefly while an update installs. If one fails, Patrol stops and tells you.
                  </p>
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
