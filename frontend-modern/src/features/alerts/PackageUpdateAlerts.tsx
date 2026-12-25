import { For, createUniqueId } from 'solid-js';
import { FormSelect } from '@/components/shared/FormSelect';

const presets = [0, 1, 5, 10, 25, 50, 100];

export function PackageUpdateAlerts(props: {
  minimum: number;
  security: boolean;
  disabled: boolean;
  onChange: (minimum: number) => void;
  onSecurityChange: (enabled: boolean) => void;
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
          Warn per machine that reports its updates. This won’t turn on checks or install updates.
        </p>
      </div>
      <div class="flex flex-col gap-2 sm:shrink-0 sm:items-end">
        <label class="inline-flex min-h-9 items-center gap-2 text-xs sm:min-h-0">
          <input
            type="checkbox"
            class="size-4 rounded border-border text-blue-600 focus:ring-blue-500"
            checked={props.security}
            disabled={props.disabled}
            onChange={(event) => props.onSecurityChange(event.currentTarget.checked)}
          />
          Any security update
        </label>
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
    </div>
  );
}
