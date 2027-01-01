import {
  For,
  Show,
  createSignal,
  createUniqueId,
  onMount,
  untrack,
  type Component,
} from 'solid-js';
import { createStore } from 'solid-js/store';

import {
  AgentMetadataAPI,
  MAX_SENSOR_HISTORY,
  type SensorPreference,
  type SensorPreferences,
} from '@/api/agentMetadata';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { formCheckbox, formControlDense } from '@/components/shared/Form';
import { dispatchResourceMetadataChanged } from '@/utils/resourceMetadataEvents';

import { temperatureSensorGroups } from './hostSensorPreferences';
import { naturalCompare, type NativeSensorChipGroup } from './resourceDetailMappers';

interface ManageSensorsDialogProps {
  agentId: string;
  groups: NativeSensorChipGroup[];
  onClose: () => void;
}

interface SensorChoiceGroup {
  title: string;
  isChip: boolean;
  rows: { id: string; label: string; value: string }[];
}

export const ManageSensorsDialog: Component<ManageSensorsDialogProps> = (props) => {
  const titleId = `manage-sensors-${createUniqueId()}`;
  // Rows stay as they were on opening, so a live report cannot move the field
  // being typed in.
  const agentId = untrack(() => props.agentId);
  const reported: SensorChoiceGroup[] = untrack(() =>
    temperatureSensorGroups(props.groups).map((group) => ({
      title: group.chip,
      isChip: true,
      rows: group.rows,
    })),
  );
  const [choices, setChoices] = createStore<Record<string, SensorPreference>>({});
  const [groups, setGroups] = createSignal<SensorChoiceGroup[]>();
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  // Read again on opening: saving replaces every choice for the machine.
  onMount(async () => {
    try {
      const saved = (await AgentMetadataAPI.getMetadata(agentId)).sensorPreferences ?? {};
      const reportedIds = new Set(reported.flatMap((group) => group.rows.map((row) => row.id)));
      const missing = Object.keys(saved)
        .filter((id) => !reportedIds.has(id))
        .sort(naturalCompare);
      setChoices(saved);
      setGroups([
        ...reported,
        ...(missing.length > 0
          ? [
              {
                title: 'Not reported now',
                isChip: false,
                rows: missing.map((id) => ({ id, label: id, value: '' })),
              },
            ]
          : []),
      ]);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load sensor settings.');
    }
  });

  const historyCount = () => Object.values(choices).filter((choice) => choice.history).length;
  const update = (id: string, change: SensorPreference) =>
    setChoices(id, { ...choices[id], ...change });

  const save = async () => {
    if (saving()) return;
    setError('');
    setSaving(true);
    const next: SensorPreferences = {};
    for (const [id, choice] of Object.entries(choices)) {
      const name = choice.name?.trim();
      if (name || choice.history) {
        next[id] = { ...(name ? { name } : {}), ...(choice.history ? { history: true } : {}) };
      }
    }
    try {
      await AgentMetadataAPI.updateMetadata(agentId, { sensorPreferences: next });
      dispatchResourceMetadataChanged({
        metadataKind: 'agent',
        metadataId: agentId,
        sensorPreferences: next,
      });
      props.onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save sensor settings.');
      setSaving(false);
    }
  };

  return (
    <Dialog
      isOpen
      onClose={props.onClose}
      ariaLabelledBy={titleId}
      layout="mobile-sheet"
      panelClass="max-w-xl"
    >
      <div class="border-b border-border px-4 py-3">
        <h2 id={titleId} class="text-base font-semibold text-base-content">
          Manage sensors
        </h2>
        <p class="mt-1 text-xs text-muted">
          Name this machine's temperature sensors and choose up to {MAX_SENSOR_HISTORY} to chart
          with the CPU. History starts when you save.
        </p>
      </div>
      <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-3">
        <Show when={!groups() && !error()}>
          <p class="text-xs text-muted">Loading sensors...</p>
        </Show>
        <For each={groups()}>
          {(group) => (
            <section>
              <h3
                class="mb-1 text-[11px] font-semibold text-base-content break-all"
                classList={{ 'font-mono': group.isChip }}
              >
                {group.title}
              </h3>
              <ul class="divide-y divide-border rounded-sm border border-border">
                <For each={group.rows}>
                  {(row) => {
                    const history = () => choices[row.id]?.history === true;
                    return (
                      <li
                        class="flex flex-wrap items-center gap-x-3 gap-y-1 px-2.5 py-2"
                        data-sensor-id={row.id}
                      >
                        <div class="flex min-w-0 flex-1 basis-full items-baseline justify-between gap-2 text-xs sm:basis-0">
                          <span class="min-w-0 wrap-anywhere text-base-content">{row.label}</span>
                          <span class="shrink-0 tabular-nums text-muted">{row.value}</span>
                        </div>
                        <input
                          type="text"
                          aria-label={`Name for ${row.label} (${row.id})`}
                          class={`${formControlDense} min-w-0 flex-1`}
                          maxLength={60}
                          placeholder="Name"
                          value={choices[row.id]?.name ?? ''}
                          disabled={saving()}
                          onInput={(event) => update(row.id, { name: event.currentTarget.value })}
                        />
                        <label class="inline-flex min-h-11 shrink-0 cursor-pointer items-center gap-2 text-xs text-base-content sm:min-h-9">
                          <input
                            type="checkbox"
                            class={formCheckbox}
                            aria-label={`Keep history for ${row.label} (${row.id})`}
                            checked={history()}
                            disabled={
                              saving() || (!history() && historyCount() >= MAX_SENSOR_HISTORY)
                            }
                            onChange={(event) =>
                              update(row.id, { history: event.currentTarget.checked })
                            }
                          />
                          History
                        </label>
                      </li>
                    );
                  }}
                </For>
              </ul>
            </section>
          )}
        </For>
      </div>
      <div class="flex flex-wrap items-center justify-end gap-2 border-t border-border px-4 py-3">
        <span role="status" class="mr-auto text-xs tabular-nums text-muted">
          {historyCount()} of {MAX_SENSOR_HISTORY} keep history
        </span>
        <Show when={error()}>
          <p role="alert" class="basis-full text-xs text-red-700 dark:text-red-300">
            {error()}
          </p>
        </Show>
        <Button variant="secondary" size="mdCompact" onClick={props.onClose}>
          Cancel
        </Button>
        <Button
          variant="primary"
          size="mdCompact"
          disabled={!groups()}
          isLoading={saving()}
          onClick={() => void save()}
        >
          Save
        </Button>
      </div>
    </Dialog>
  );
};
