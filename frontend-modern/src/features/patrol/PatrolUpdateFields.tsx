import { For, Show, createEffect, createUniqueId, type Component } from 'solid-js';
import type { PatrolUpdateSchedule as Schedule, PatrolUpdateView } from '@/api/patrol';
import { controlClass, formField, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { SelectablePillButton } from '@/components/shared/SelectablePillButton';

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

const MIN_WINDOW_MINUTES = 60;

/** Says in the browser what Pulse would refuse, before anything is saved. */
const windowProblem = ({ start_minute, end_minute }: Schedule) =>
  (end_minute - start_minute + 24 * 60) % (24 * 60) < MIN_WINDOW_MINUTES
    ? 'Give Patrol at least an hour.'
    : '';

/** How often an open page looks whether an update has started or finished. */
export const PATROL_UPDATES_REFRESH_MS = 15_000;

export const patrolKeptBack = (count = 0) =>
  count > 0 ? `APT kept ${count} ${count === 1 ? 'update' : 'updates'} back.` : '';

/** Whether "Update now" would do anything. */
export const canUpdateNow = ({ status, plan }: PatrolUpdateView) =>
  Boolean(
    plan &&
    !plan.stopped &&
    !plan.watch &&
    !status.gap &&
    !status.blocked &&
    !status.needs_pro &&
    !status.installing &&
    !status.due &&
    (status.waiting > 0 || status.stale_lists),
  );

/** Said plainly where Pulse shows no upgrade button. */
export const PATROL_NEEDS_PRO = 'Installing updates on a schedule needs Pulse Pro.';

/** What an empty count can tell us about the package lists. */
export const patrolListNote = (status: PatrolUpdateView['status']) => {
  if (status.check_missed) return "Pulse can't tell which updates are waiting.";
  if (status.local_lists)
    return "The local package lists show no updates. Pulse can't tell when they were last refreshed.";
  return '';
};

/** When Patrol may install, for the end of a sentence. */
export const describePatrolUpdateSchedule = (schedule: Schedule) => {
  const list = (days: readonly (readonly [string, string])[]) =>
    new Intl.ListFormat(undefined).format(days.map(([, name]) => name));
  const chosen = DAYS.filter(([day]) => schedule.days.includes(day));
  const others = DAYS.filter(([day]) => !schedule.days.includes(day));
  const days =
    chosen.length === 0 ? 'day' : others.length < 3 ? `day except ${list(others)}` : list(chosen);
  return `every ${days} between ${toClock(schedule.start_minute)} and ${toClock(schedule.end_minute)}`;
};

export const patrolBackupAge = (days: number) =>
  days === 1 ? 'the last day' : `the last ${days} days`;

export const suggestedPatrolUpdateSchedule = (guest: boolean): Schedule => ({
  days: [],
  start_minute: 3 * 60,
  end_minute: 5 * 60,
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  backup_days: guest ? 7 : 0,
});

/** Which of several things gets the same updates before the others. */
export const PatrolUpdateFirst: Component<{
  things: readonly { id: string; name: string }[];
  first: string;
  onChange: (id: string) => void;
}> = (props) => (
  <FormSelect
    label="Update first"
    fieldClass="max-w-md"
    help="The others get the same updates once this one has worked for 15 minutes. If it can't be updated, they don't wait for it."
    value={props.things.some(({ id }) => id === props.first) ? props.first : ''}
    onChange={(event) => props.onChange(event.currentTarget.value)}
  >
    <option value="">Whichever was updated longest ago</option>
    <For each={props.things}>{({ id, name }) => <option value={id}>{name}</option>}</For>
  </FormSelect>
);

/** The days, the hours and the backup Patrol needs before it installs updates. */
export const PatrolUpdateFields: Component<{
  schedule: Schedule;
  /** A Proxmox backup could protect what is updated. */
  guest?: boolean;
  onChange: (schedule: Schedule) => void;
}> = (props) => {
  const id = createUniqueId();
  const update = (part: Partial<Schedule>) => props.onChange({ ...props.schedule, ...part });

  let notAfter: HTMLInputElement | undefined;
  createEffect(() => notAfter?.setCustomValidity(windowProblem(props.schedule)));

  // No days means every day, so the last one cannot be switched off.
  const dayChosen = (day: string) =>
    props.schedule.days.length === 0 || props.schedule.days.includes(day);
  const toggleDay = (day: string) => {
    const days = DAYS.map(([name]) => name).filter((name) =>
      name === day ? !dayChosen(name) : dayChosen(name),
    );
    if (days.length > 0) update({ days: days.length === DAYS.length ? [] : days });
  };

  return (
    <>
      <div role="group" aria-label="Days" class="flex flex-wrap gap-1.5">
        <For each={DAYS}>
          {([day, name]) => (
            <SelectablePillButton
              active={dayChosen(day)}
              aria-label={name}
              onClick={() => toggleDay(day)}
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
            value={toClock(props.schedule.start_minute)}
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
            ref={notAfter}
            id={`${id}-to`}
            type="time"
            aria-invalid={windowProblem(props.schedule) ? 'true' : undefined}
            aria-describedby={windowProblem(props.schedule) ? `${id}-window` : undefined}
            required
            class={controlClass()}
            value={toClock(props.schedule.end_minute)}
            onChange={(event) => {
              const value = event.currentTarget.value;
              if (value) update({ end_minute: toMinute(value) });
            }}
          />
        </div>
        <Show when={props.guest}>
          <FormSelect
            label="Only with a backup from"
            fieldClass="col-span-2 sm:col-span-1"
            value={String(props.schedule.backup_days)}
            onChange={(event) => update({ backup_days: Number(event.currentTarget.value) })}
          >
            <For each={BACKUP_DAYS}>
              {(days) => <option value={String(days)}>{patrolBackupAge(days)}</option>}
            </For>
            <option value="0">Don't check for a backup</option>
          </FormSelect>
        </Show>
      </div>
      <Show when={windowProblem(props.schedule)}>
        {(problem) => (
          <p id={`${id}-window`} role="alert" class="text-sm text-base-content">
            {problem()}
          </p>
        )}
      </Show>
      <p class="text-xs text-muted">
        {props.schedule.timezone?.trim()
          ? `Times are in ${props.schedule.timezone.trim()}.`
          : 'Time zone unavailable.'}{' '}
        Services can restart briefly while an update installs. If one fails, Patrol stops and tells
        you.
      </p>
    </>
  );
};
