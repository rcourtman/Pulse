import { For, createUniqueId } from 'solid-js';
import { FormSelect } from '@/components/shared/FormSelect';

const presets = [0, 1, 5, 10, 25, 50, 100];

export function PackageUpdateAlerts(props: {
  minimum: number;
  disabled: boolean;
  onChange: (minimum: number) => void;
}) {
  const help = createUniqueId();
  // Preserve thresholds saved by the API even when outside the common choices.
  const options = () =>
    presets.includes(props.minimum) ? presets : [...presets, props.minimum].sort((a, b) => a - b);
  return (
    <div
      id="package-updates"
      class="flex flex-col gap-2 rounded-md border border-border bg-surface px-3.5 py-2 sm:flex-row sm:items-center sm:justify-between sm:gap-4"
    >
      <div>
        <h3 class="text-sm font-medium text-base-content">Package updates</h3>
        <p id={help} class="text-xs text-muted">
          Warn per machine using current APT or Proxmox reports. This won’t enable checks or install
          updates.
        </p>
      </div>
      <FormSelect
        label="Package updates per machine"
        labelClass="sr-only"
        density="compact"
        fieldClass="sm:w-48 sm:shrink-0"
        aria-describedby={help}
        disabled={props.disabled}
        value={String(props.minimum)}
        onInput={(event) => {
          const value = Number(event.currentTarget.value);
          if (!props.disabled && value !== props.minimum) props.onChange(value);
        }}
      >
        <For each={options()}>
          {(minimum) => (
            <option value={minimum}>
              {minimum === 0 ? 'Off' : minimum === 1 ? 'Any update' : minimum + ' or more'}
            </option>
          )}
        </For>
      </FormSelect>
    </div>
  );
}
