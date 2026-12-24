import { Show, createEffect, createMemo, createSignal, type Component } from 'solid-js';

import { MonitoringAPI } from '@/api/monitoring';
import { Button } from '@/components/shared/Button';
import { InfoCardFrame } from '@/components/shared/InfoCardFrame';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanManageDocker } from '@/stores/sessionSettingsCapabilities';
import type { Resource } from '@/types/resource';
import { asTrimmedString } from '@/utils/stringUtils';

/** Names a Docker host in Pulse. The host itself, its links and its containers keep the hostname. */
export const DockerHostNameField: Component<{ host: Resource }> = (props) => {
  const hostId = () => asTrimmedString(props.host.docker?.hostSourceId);
  const reportedName = () =>
    asTrimmedString(props.host.docker?.hostname) ||
    asTrimmedString(props.host.docker?.displayName) ||
    props.host.id;
  // PUT /api/agents/docker/runtimes/{id}/display-name requires RequireOrgAdmin + docker:manage.
  const canEdit = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();
  // Memoized so that a live update with the same name keeps what is being typed.
  const liveName = createMemo(() => asTrimmedString(props.host.docker?.customDisplayName) ?? '');
  // Held here too, since the host's next live update can trail the save.
  const [savedName, setSavedName] = createSignal('');
  const [value, setValue] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');

  const showSaved = (name: string) => {
    setSavedName(name);
    setValue(name);
  };
  createEffect(() => showSaved(liveName()));

  const save = async (name: string) => {
    const id = hostId();
    if (!id || saving() || name === savedName()) return;
    setError('');
    setStatus('');
    setSaving(true);
    try {
      await MonitoringAPI.setDockerRuntimeDisplayName(id, name);
      showSaved(name);
      setStatus(name ? 'Name saved.' : 'Reported hostname restored.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save name.');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Show when={hostId()}>
      <InfoCardFrame data-testid="docker-host-name-field">
        <h3 class="mb-1.5 text-[11px] font-medium uppercase tracking-wide text-base-content">
          Name
        </h3>
        <Show
          when={canEdit()}
          fallback={<span class="text-xs text-base-content">{savedName() || reportedName()}</span>}
        >
          <div class="flex flex-wrap items-center gap-2">
            <input
              type="text"
              aria-label="Host name in Pulse"
              maxLength={100}
              class="min-w-[180px] flex-1 text-xs px-2.5 py-1.5 border border-border rounded-md bg-surface text-base-content focus:ring-1 focus:ring-blue-500 focus:border-blue-500"
              placeholder={reportedName()}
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
              Save name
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
          Reported hostname: <span class="font-medium">{reportedName()}</span>. A name saved here
          replaces it on the Docker page, and may show on other pages. Nothing changes on the host.
        </p>
      </InfoCardFrame>
    </Show>
  );
};
