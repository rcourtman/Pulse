import { For, Show, createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';
import { Button } from '@/components/shared/Button';
import { FormSelect } from '@/components/shared/FormSelect';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { eventBus } from '@/stores/events';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanManageDocker } from '@/stores/sessionSettingsCapabilities';
import type { Resource } from '@/types/resource';
import { apiFetchJSON, getOrgID } from '@/utils/apiClient';

type LogTail = { lines: string[] | null; truncated: boolean };

const readLiveLogErrorMessage = (err: unknown): string =>
  err instanceof Error && err.message.trim() ? err.message.trim() : 'Could not read live logs.';

export function DockerLiveLogs(props: {
  hostId: string;
  enabled: boolean;
  containers: Resource[];
}) {
  const [selected, setSelected] = createSignal('');
  const [following, setFollowing] = createSignal(false);
  const [tail, setTail] = createSignal<LogTail>();
  const [error, setError] = createSignal('');
  let active: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const available = createMemo(() => props.containers.filter((c) => c.docker?.containerId));
  const container = createMemo(
    () => available().find((c) => c.docker?.containerId === selected()) ?? available()[0],
  );
  const stop = () => {
    active?.abort();
    active = undefined;
    clearTimeout(timer);
    setFollowing(false);
    setTail(undefined);
    setError('');
  };
  // POST /api/agents/docker/log-tail requires RequireOrgAdmin + docker:manage.
  const canManageDocker = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();
  const scope = createMemo(() =>
    JSON.stringify([
      props.hostId,
      props.enabled,
      container()?.docker?.containerId,
      canManageDocker(),
    ]),
  );
  createEffect(on(scope, stop, { defer: true }));
  const offOrg = eventBus.on('org_switched', stop);
  const offMembership = eventBus.on('organizations_changed', stop);
  onCleanup(() => {
    stop();
    offOrg();
    offMembership();
  });

  const follow = () => {
    const id = container()?.docker?.containerId;
    if (!props.enabled || !id || following() || !canManageDocker()) return;
    const controller = new AbortController();
    active = controller;
    const org = getOrgID() || 'default';
    const hostId = props.hostId;
    setError('');
    setFollowing(true);
    const read = async () => {
      try {
        const latest = await apiFetchJSON<LogTail>('/api/agents/docker/log-tail', {
          method: 'POST',
          body: JSON.stringify({ hostId, containerId: id }),
          signal: controller.signal,
          retry: false,
          cache: 'no-store',
          expectedOrgID: org,
        });
        if (active !== controller) return;
        setTail(latest);
        timer = setTimeout(() => void read(), 1000);
      } catch (err) {
        if (active !== controller) return;
        stop();
        setError(readLiveLogErrorMessage(err));
      }
    };
    void read();
  };
  return (
    <details
      class="rounded-lg border border-border bg-surface p-4 text-sm"
      onToggle={(e) => {
        if (!e.currentTarget.open) stop();
      }}
    >
      <summary class="cursor-pointer rounded-xs font-semibold focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500">
        Live container logs
      </summary>
      <Show
        when={props.enabled && canManageDocker()}
        fallback={
          <p class="mt-2 text-muted">
            {!canManageDocker()
              ? 'Live reads require an administrator session on your Pulse instance.'
              : 'To allow live reads, set PULSE_ENABLE_LIVE_LOGS=true on the Docker agent and restart it.'}
          </p>
        }
      >
        <p class="my-2 text-muted">
          Follow the latest 30 masked lines from one container. The view refreshes when the agent
          reports.
        </p>
        <Show
          when={available().length > 0}
          fallback={
            <p class="mt-2 text-xs text-muted">
              No containers with live log IDs are currently reported for this application.
            </p>
          }
        >
          <div class="flex flex-wrap items-end gap-2">
            <FormSelect
              label="Container"
              value={container()?.docker?.containerId ?? ''}
              onChange={(e) => {
                stop();
                setSelected(e.currentTarget.value);
              }}
            >
              <For each={available()}>
                {(c) => <option value={c.docker!.containerId}>{c.displayName || c.name}</option>}
              </For>
            </FormSelect>
            <Button
              size="mdCompact"
              disabled={!container()}
              aria-busy={following() && !tail()}
              onClick={() => (following() ? stop() : follow())}
            >
              {following() ? 'Stop following' : 'Follow logs'}
            </Button>
          </div>
        </Show>
        <Show when={following() && !tail()}>
          <p role="status" class="mt-2 text-xs text-muted">
            Waiting for the agent…
          </p>
        </Show>
        <Show when={following() && tail()}>
          <p role="status" class="mt-2 flex items-center gap-1.5 text-xs text-muted">
            <StatusDot size="sm" variant="success" ariaHidden />
            <span>Following {container()?.displayName || container()?.name}</span>
          </p>
        </Show>
        <Show when={error()}>
          {(message) => (
            <InlineNotice tone="danger" role="alert" class="mt-3">
              <span class="wrap-break-word">{message()}</span>
            </InlineNotice>
          )}
        </Show>
        <Show when={tail()}>
          {(latest) => (
            <>
              <Show when={latest().truncated}>
                <p class="mt-2 text-xs text-muted">Showing the end of the log.</p>
              </Show>
              <pre class="mt-2 max-h-64 overflow-auto whitespace-pre-wrap wrap-anywhere rounded bg-surface-alt p-2 font-mono text-xs">
                {latest().lines?.join('\n') || 'The container returned no log lines.'}
              </pre>
            </>
          )}
        </Show>
      </Show>
    </details>
  );
}
