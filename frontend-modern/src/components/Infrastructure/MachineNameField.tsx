import { Component, Show, createEffect, createMemo, createSignal } from 'solid-js';
import { AgentMetadataAPI } from '@/api/agentMetadata';
import { Button } from '@/components/shared/Button';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { dispatchResourceMetadataChanged } from '@/utils/resourceMetadataEvents';

/** A machine whose name can be changed in Pulse, and the name saved for it. */
export interface MachineNaming {
  metadataId: string;
  customName: string;
  reportedName: string;
}

export const MachineNameField: Component<{ naming: MachineNaming }> = (props) => {
  const canEdit = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();
  // Memoized so that a live update with the same name keeps what is being typed.
  const savedName = createMemo(() => props.naming.customName);
  const [value, setValue] = createSignal(savedName());
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');

  createEffect(() => setValue(savedName()));

  const save = async (name: string) => {
    if (saving() || name === savedName()) return;
    const metadataId = props.naming.metadataId;
    setError('');
    setStatus('');
    setSaving(true);
    try {
      await AgentMetadataAPI.updateMetadata(metadataId, { customDisplayName: name });
      setValue(name);
      dispatchResourceMetadataChanged({
        metadataKind: 'agent',
        metadataId,
        customDisplayName: name,
      });
      setStatus(name ? 'Name saved.' : 'Reported hostname restored.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save name.');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div data-testid="machine-name-field">
      <div class="text-[11px] font-medium uppercase tracking-wide text-base-content mb-1.5">
        Name
      </div>
      <Show
        when={canEdit()}
        fallback={
          <span class="text-xs text-base-content">{savedName() || props.naming.reportedName}</span>
        }
      >
        <div class="flex flex-wrap items-center gap-2">
          <input
            type="text"
            aria-label="Machine name"
            maxLength={100}
            class="min-w-[180px] flex-1 text-xs px-2.5 py-1.5 border border-border rounded-md bg-surface text-base-content focus:ring-1 focus:ring-blue-500 focus:border-blue-500"
            placeholder={props.naming.reportedName}
            value={value()}
            onInput={(event) => setValue(event.currentTarget.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') void save(value().trim());
            }}
            disabled={saving()}
          />
          <Button
            variant="primaryFlat"
            size="sm"
            disabled={saving() || value().trim() === savedName()}
            onClick={() => void save(value().trim())}
          >
            Save
          </Button>
          <Show when={savedName()}>
            <Button variant="outline" size="sm" disabled={saving()} onClick={() => void save('')}>
              Use hostname
            </Button>
          </Show>
        </div>
      </Show>
      <Show when={error()}>
        <p role="alert" class="mt-1.5 text-[11px] text-red-600 dark:text-red-400">
          {error()}
        </p>
      </Show>
      <Show when={status()}>
        <p role="status" class="mt-1.5 text-[11px] text-emerald-600 dark:text-emerald-400">
          {status()}
        </p>
      </Show>
      <p class="mt-1.5 whitespace-normal text-[10px] text-muted">
        Reported hostname: <span class="font-medium">{props.naming.reportedName}</span>. This name
        is only used on the Machines page. Alerts and history keep the hostname.
      </p>
    </div>
  );
};
