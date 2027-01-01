import { For, Show, createResource, createSignal, onCleanup, type Component } from 'solid-js';
import { SecurityAPI, type APITokenRecord } from '@/api/security';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { Button } from '@/components/shared/Button';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { SETUP_ASSIST_SCOPE } from '@/constants/apiScopes';
import { buildAISetupPrompt } from '@/features/aiSetup/aiSetupPrompt';
import { AI_SETUP_ANCHOR } from '@/routing/resourceLinks';
import { notificationStore } from '@/stores/notifications';
import { sessionCanManageAPIAccess } from '@/stores/sessionSettingsCapabilities';
import { copyToClipboard } from '@/utils/clipboard';
import { logger } from '@/utils/logger';
import CopyCommandBlock from './CopyCommandBlock';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';

const KEY_CAN = [
  'Read what Pulse sees and how it is set up',
  'Connect systems, and make install commands for agents',
  'Add service checks and webhooks',
  'Change alert levels, and turn alerts on or off',
];

const KEY_CANNOT = [
  'Read passwords or webhook addresses already saved in Pulse',
  'Change or remove a connection, check or webhook you already have',
  'Make other keys, change sign-in, or update Pulse',
  'Let Pulse run commands on your machines',
];

const isActiveSetupKey = (record: APITokenRecord): boolean =>
  (record.scopes ?? []).includes(SETUP_ASSIST_SCOPE) &&
  (!record.expiresAt || Date.parse(record.expiresAt) > Date.now());

const formatEnd = (value?: string): string =>
  value
    ? new Date(value).toLocaleString(undefined, {
        weekday: 'long',
        hour: 'numeric',
        minute: '2-digit',
      })
    : 'in 24 hours';

/** Lets somebody hand setup to their own AI assistant, with a key made for that. */
export const AISetupPanel: Component = () => {
  const [keys, { mutate, refetch }] = createResource(sessionCanManageAPIAccess, async () =>
    (await SecurityAPI.listTokens()).filter(isActiveSetupKey),
  );
  const [created, setCreated] = createSignal<{ id: string; prompt: string } | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [copied, setCopied] = createSignal(false);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(copiedTimer));

  let actions: HTMLDivElement | undefined;
  // Making or cancelling a key replaces the button that was pressed.
  restoreFocusAfterBusy(busy, () => actions?.querySelector<HTMLElement>('[data-setup-key-action]'));

  const activeKeys = () => (keys.error ? [] : (keys() ?? []));

  const showCopied = () => {
    setCopied(true);
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => setCopied(false), 3000);
  };

  const copyPrompt = async () => {
    const prompt = created()?.prompt;
    if (!prompt) return;
    if (await copyToClipboard(prompt)) {
      showCopied();
    } else {
      notificationStore.error('Your browser blocked the copy. Select the text and copy it.');
    }
  };

  const createKey = async () => {
    setBusy(true);
    try {
      const { token, record } = await SecurityAPI.createToken('AI setup', [SETUP_ASSIST_SCOPE], {
        expiresIn: '24h',
      });
      setCreated({
        id: record.id,
        prompt: buildAISetupPrompt({ address: window.location.origin, key: token }),
      });
      mutate((previous) => [record, ...(previous ?? [])]);
    } catch (error) {
      logger.error('Could not create a setup key', error);
      notificationStore.error('Pulse could not create the key. Try again.');
      void refetch();
    } finally {
      setBusy(false);
    }
  };

  const cancelKey = async (id: string) => {
    setBusy(true);
    try {
      await SecurityAPI.deleteToken(id);
      mutate((previous) => (previous ?? []).filter((record) => record.id !== id));
      if (created()?.id === id) setCreated(null);
      notificationStore.success('Key cancelled. Your AI can no longer use Pulse.');
    } catch (error) {
      logger.error('Could not cancel a setup key', error);
      notificationStore.error('Pulse could not cancel the key. Try again.');
      void refetch();
    } finally {
      setBusy(false);
    }
  };

  return (
    <SettingsPanel
      id={AI_SETUP_ANCHOR}
      class="scroll-mt-20"
      title={
        <span class="inline-flex flex-wrap items-center gap-2">
          Set up with your own AI
          <FeaturePreviewTag feature="aiSetup" />
        </span>
      }
    >
      <div class="max-w-3xl space-y-2 text-sm text-muted">
        <p>
          Copy a prompt into an AI that can run commands on your home network, such as Claude Code,
          Codex or OpenCode. It asks what you run, shows you a plan, and sets Pulse up once you
          agree. An ordinary chat website can't reach your Pulse.
        </p>
        <p>
          Whatever the AI reads goes to the company that runs it, including the names of your
          systems, unless the model runs at home.
        </p>
      </div>

      <div class="grid gap-4 text-sm sm:grid-cols-2">
        <div>
          <h3 class="font-semibold text-base-content">The key lets your AI</h3>
          <ul class="mt-1 list-disc space-y-1 pl-5 text-muted">
            <For each={KEY_CAN}>{(item) => <li>{item}</li>}</For>
          </ul>
        </div>
        <div>
          <h3 class="font-semibold text-base-content">It can't</h3>
          <ul class="mt-1 list-disc space-y-1 pl-5 text-muted">
            <For each={KEY_CANNOT}>{(item) => <li>{item}</li>}</For>
          </ul>
        </div>
      </div>

      <Show
        when={sessionCanManageAPIAccess()}
        fallback={
          <p class="text-sm text-muted">Ask someone who manages this Pulse to create the key.</p>
        }
      >
        <div ref={actions} class="space-y-3 sm:space-y-6">
          <Show when={created()}>
            {(current) => (
              <div class="space-y-3">
                <div class="flex flex-wrap items-center gap-3">
                  <Button
                    data-setup-key-action
                    variant="primary"
                    size="settingsAction"
                    onClick={() => void copyPrompt()}
                  >
                    Copy prompt
                  </Button>
                  <span class="text-sm text-muted" role="status">
                    {copied() ? 'Copied' : 'The key is in the prompt. Pulse shows it only now.'}
                  </span>
                </div>
                <details class="rounded-md border border-border p-3">
                  <summary class="cursor-pointer text-sm font-semibold text-base-content">
                    Read the prompt
                  </summary>
                  <div class="mt-3">
                    <CopyCommandBlock
                      command={current().prompt}
                      onCopy={showCopied}
                      codeClass="block whitespace-pre-wrap break-words rounded-md border border-border bg-page p-3 pr-12 font-mono text-xs text-base-content"
                    />
                  </div>
                </details>
              </div>
            )}
          </Show>

          <For each={activeKeys()}>
            {(record) => (
              <div class="flex flex-wrap items-center justify-between gap-3 rounded-md border border-border p-3 text-sm">
                <p class="text-base-content">
                  A key is active. It stops working {formatEnd(record.expiresAt)}.
                </p>
                <Button
                  variant="secondary"
                  size="settingsAction"
                  disabled={busy()}
                  onClick={() => void cancelKey(record.id)}
                >
                  Cancel key
                </Button>
              </div>
            )}
          </For>
          <Show when={keys.error}>
            <p class="text-sm text-muted">Pulse could not check for a key that is still active.</p>
          </Show>

          <Show when={!created()}>
            <Button
              data-setup-key-action
              variant="primary"
              size="settingsAction"
              disabled={busy()}
              onClick={() => void createKey()}
            >
              Create a 24-hour key and prompt
            </Button>
          </Show>
        </div>
      </Show>
    </SettingsPanel>
  );
};

export default AISetupPanel;
