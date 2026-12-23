import { Show, createSignal, type Component } from 'solid-js';
import { Toggle } from '@/components/shared/Toggle';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { showError } from '@/utils/toast';
import { describePatrolRoundInterval } from './patrolRoundsPresentation';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';

/** Turns the checks that need no AI on or off. It saves by itself. */
export const PatrolRoundsSetting: Component = () => {
  const [saving, setSaving] = createSignal(false);
  patrolRoundsStore.use();
  const change = async (enabled: boolean) => {
    setSaving(true);
    try {
      await patrolRoundsStore.change({ enabled });
    } catch {
      showError('Pulse could not save that. Try again.');
    } finally {
      setSaving(false);
    }
  };
  return (
    <Show when={patrolRoundsStore.rounds()}>
      {(rounds) => (
        <div
          class="flex items-center justify-between gap-3 border-b border-border pb-6"
          data-testid="patrol-rounds-setting"
        >
          <div>
            <h3 class="text-sm font-semibold text-base-content">Everyday checks</h3>
            <p class="mt-1 text-xs text-muted">
              {describePatrolRoundInterval(rounds().interval_seconds)}, Patrol looks at everything
              Pulse monitors. This uses no AI and changes nothing. It is saved right away.
            </p>
          </div>
          <Toggle
            checked={rounds().enabled}
            onChange={(event) => void change(event.currentTarget.checked)}
            disabled={saving() || !sessionCanManagePatrolObjectives()}
            ariaLabel="Everyday checks"
          />
        </div>
      )}
    </Show>
  );
};
