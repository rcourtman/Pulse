import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  on,
  type Component,
} from 'solid-js';
import {
  connectPatrolApp,
  disconnectPatrolApp,
  getPatrolApp,
  type PatrolAppKind,
  type PatrolAppView,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { focusFirstField, focusWhenShown } from '@/utils/focusRescue';

interface PatrolAppConnectionProps {
  resourceId: string;
  /** Called with the connected app, or undefined when there is none. */
  onChange: (app: PatrolAppKind | undefined) => void;
}

const BUTTON_CLASS = 'min-h-11 sm:min-h-0';

type ConnectionError = { message: string; fingerprint?: string };

const readError = (cause: unknown): ConnectionError => {
  const error = cause as { message?: string; details?: Record<string, unknown> };
  const fingerprint = error?.details?.fingerprint;
  return {
    message: error?.message || 'Pulse could not do that. Try again.',
    // Sent only when the app's certificate is the problem.
    fingerprint: typeof fingerprint === 'string' ? fingerprint : undefined,
  };
};

/** Lets Patrol ask the app that runs in a resource how it is doing. */
export const PatrolAppConnection: Component<PatrolAppConnectionProps> = (props) => {
  const id = createUniqueId();
  const [view, setView] = createSignal<PatrolAppView | null>(null);
  const [editing, setEditing] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [removing, setRemoving] = createSignal(false);
  const [error, setError] = createSignal<ConnectionError | null>(null);
  const [app, setApp] = createSignal('');
  const [url, setUrl] = createSignal('');
  const [username, setUsername] = createSignal('');
  const [secret, setSecret] = createSignal('');

  const kindOf = (name?: string) => view()?.apps.find((kind) => kind.app === name);
  const connected = createMemo(() => kindOf(view()?.connection?.app));
  const suggested = createMemo(() => kindOf(view()?.suggested_app));
  const chosen = createMemo(() => kindOf(app()));
  const keepsSecret = () => {
    const connection = view()?.connection;
    return Boolean(
      connection?.has_secret &&
      connection.app === app() &&
      connection.url === url().trim() &&
      (connection.username ?? '') === username().trim(),
    );
  };

  const show = (next: PatrolAppView) => {
    setView(next);
    props.onChange(connected());
  };

  createEffect(
    on(
      () => props.resourceId,
      (resourceId) => {
        setView(null);
        setEditing(false);
        void getPatrolApp(resourceId)
          .then((next) => {
            if (props.resourceId === resourceId) show(next);
          })
          // Without this the tab still works for everything Pulse sees itself.
          .catch(() => undefined);
      },
    ),
  );

  const open = () => {
    const current = view();
    if (!current) return;
    setApp(current.connection?.app ?? current.suggested_app ?? current.apps[0]?.app ?? '');
    setUrl(current.connection?.url ?? current.suggested_url ?? '');
    setUsername(current.connection?.username ?? '');
    setSecret('');
    setError(null);
    setEditing(true);
  };

  const connect = async (fingerprint?: string) => {
    if (busy()) return;
    setBusy(true);
    setError(null);
    const connection = view()?.connection;
    try {
      show(
        await connectPatrolApp({
          resource_id: props.resourceId,
          app: app(),
          url: url().trim(),
          ...(chosen()?.needs_username ? { username: username().trim() } : {}),
          ...(secret() || !keepsSecret() ? { secret: secret() } : {}),
          fingerprint:
            fingerprint ?? (connection?.url === url().trim() ? connection?.fingerprint : undefined),
        }),
      );
      setSecret('');
      setEditing(false);
    } catch (cause) {
      setError(readError(cause));
    } finally {
      setBusy(false);
    }
  };

  const disconnect = async () => {
    setBusy(true);
    setError(null);
    try {
      await disconnectPatrolApp(props.resourceId);
      show(await getPatrolApp(props.resourceId));
      setRemoving(false);
    } catch (cause) {
      setError(readError(cause));
    } finally {
      setBusy(false);
    }
  };

  let openButton: HTMLButtonElement | undefined;
  let disconnectButton: HTMLButtonElement | undefined;

  return (
    <Show when={view()}>
      {(current) => (
        <section
          class="rounded-lg border border-border p-3"
          aria-label="App connection"
          data-testid="patrol-app-connection"
        >
          <Show when={error()}>
            {(shown) => (
              <InlineNotice tone="danger" role="alert" class="mb-3">
                <p>{shown().message}</p>
                <Show when={shown().fingerprint}>
                  {(fingerprint) => (
                    <>
                      <p class="mt-1">
                        This is normal for an app that made its own certificate. Trust it only if
                        this is your {chosen()?.name}.
                      </p>
                      <p class="mt-1 break-all font-mono text-xs">{fingerprint()}</p>
                      <Button
                        variant="secondary"
                        size="sm"
                        class={`mt-2 ${BUTTON_CLASS}`}
                        isLoading={busy()}
                        onClick={() => void connect(fingerprint())}
                      >
                        Trust this certificate
                      </Button>
                    </>
                  )}
                </Show>
              </InlineNotice>
            )}
          </Show>
          <Show
            when={editing()}
            fallback={
              <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <p class="min-w-0 text-sm text-muted">
                  <Show
                    when={connected()}
                    fallback={
                      suggested()
                        ? `This looks like ${suggested()!.name}. Connect it and Patrol can also watch what it does.`
                        : `Running ${current()
                            .apps.map((kind) => kind.name)
                            .join(', ')
                            .replace(
                              /, ([^,]*)$/,
                              ' or $1',
                            )} here? Connect it and Patrol can also watch what it does.`
                    }
                  >
                    {(kind) => (
                      <>
                        <span class="text-base-content">Connected to {kind().name}</span>{' '}
                        <span class="wrap-anywhere">at {current().connection?.url}</span>
                      </>
                    )}
                  </Show>
                </p>
                <div class="flex shrink-0 gap-1">
                  <Show
                    when={!removing()}
                    fallback={
                      <>
                        <Button
                          variant="danger"
                          size="sm"
                          class={BUTTON_CLASS}
                          isLoading={busy()}
                          onClick={() => void disconnect()}
                        >
                          Disconnect
                        </Button>
                        <Button
                          ref={focusWhenShown}
                          variant="ghost"
                          size="sm"
                          class={BUTTON_CLASS}
                          disabled={busy()}
                          onClick={() => {
                            setRemoving(false);
                            queueMicrotask(() => disconnectButton?.focus());
                          }}
                        >
                          Keep
                        </Button>
                      </>
                    }
                  >
                    <Button
                      ref={openButton}
                      variant={connected() ? 'ghost' : 'secondary'}
                      size="sm"
                      class={BUTTON_CLASS}
                      onClick={open}
                    >
                      {connected()
                        ? 'Change'
                        : suggested()
                          ? `Connect ${suggested()!.name}`
                          : 'Connect an app'}
                    </Button>
                    <Show when={connected()}>
                      <Button
                        ref={disconnectButton}
                        variant="ghost"
                        size="sm"
                        class={BUTTON_CLASS}
                        onClick={() => setRemoving(true)}
                      >
                        Disconnect
                      </Button>
                    </Show>
                  </Show>
                </div>
              </div>
            }
          >
            <form
              ref={focusFirstField}
              class="grid gap-3 sm:grid-cols-2"
              autocomplete="off"
              onSubmit={(event) => {
                event.preventDefault();
                void connect();
              }}
            >
              <FormSelect
                label="App"
                value={app()}
                onChange={(event) => setApp(event.currentTarget.value)}
              >
                <For each={current().apps}>
                  {(kind) => <option value={kind.app}>{kind.name}</option>}
                </For>
              </FormSelect>
              <div class={formField}>
                <label class={labelClass()} for={`${id}-url`}>
                  Address
                </label>
                <input
                  id={`${id}-url`}
                  class={controlClass()}
                  inputmode="url"
                  autocapitalize="off"
                  spellcheck={false}
                  required
                  value={url()}
                  onInput={(event) => setUrl(event.currentTarget.value)}
                  placeholder="http://192.168.1.5:7878"
                />
              </div>
              <Show when={chosen()?.needs_username}>
                <div class={formField}>
                  <label class={labelClass()} for={`${id}-user`}>
                    User name
                  </label>
                  <input
                    id={`${id}-user`}
                    class={controlClass()}
                    autocomplete="off"
                    autocapitalize="off"
                    spellcheck={false}
                    value={username()}
                    onInput={(event) => setUsername(event.currentTarget.value)}
                  />
                </div>
              </Show>
              <div class={formField}>
                <label class={labelClass()} for={`${id}-secret`}>
                  {chosen()?.secret_label}
                </label>
                <input
                  id={`${id}-secret`}
                  type="password"
                  class={controlClass()}
                  autocomplete="new-password"
                  aria-describedby={`${id}-hint`}
                  value={secret()}
                  onInput={(event) => setSecret(event.currentTarget.value)}
                  placeholder={keepsSecret() ? 'Saved. Leave empty to keep it.' : ''}
                />
                <p id={`${id}-hint`} class={formHelpText}>
                  {chosen()?.secret_hint}
                </p>
              </div>
              <div class="flex flex-wrap items-center gap-2 sm:col-span-2">
                <Button
                  type="submit"
                  variant="primary"
                  size="sm"
                  class={BUTTON_CLASS}
                  disabled={!url().trim()}
                  isLoading={busy()}
                >
                  Connect
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class={BUTTON_CLASS}
                  disabled={busy()}
                  onClick={() => {
                    setEditing(false);
                    setError(null);
                    queueMicrotask(() => openButton?.focus());
                  }}
                >
                  Cancel
                </Button>
                <p class="text-xs text-muted">
                  Patrol only reads from the app. The {chosen()?.secret_label.toLowerCase()} is
                  stored encrypted.
                </p>
              </div>
            </form>
          </Show>
        </section>
      )}
    </Show>
  );
};
