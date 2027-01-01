import { Show, createResource, createSignal, type Component } from 'solid-js';
import { AIAPI } from '@/api/ai';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { controlClass } from '@/components/shared/Form';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';

const USAGE_URL = 'https://chatgpt.com/settings/usage';

interface ChatGPTSignInProps {
  /** Whether the settings use the plan. A change reads the sign-in again. */
  connected: boolean;
  disabled?: boolean;
  /** Setup has its own button that carries on, so the notice needs none. */
  hideDismiss?: boolean;
  onSignedIn: () => void;
}

export const ChatGPTSignIn: Component<ChatGPTSignInProps> = (props) => {
  const [status, { mutate }] = createResource(
    () => String(props.connected),
    () => AIAPI.getChatGPTStatus(),
  );
  const [signInUrl, setSignInUrl] = createSignal('');
  const [address, setAddress] = createSignal('');
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  let root: HTMLDivElement | undefined;
  const [justSignedIn, setJustSignedIn] = createSignal(false);

  const current = () => (status.error ? undefined : status());
  const ready = () => Boolean(current()?.connected && !current()?.needs_sign_in);

  restoreFocusAfterBusy(busy, () => root);

  const run = async (step: () => Promise<void>) => {
    setBusy(true);
    setError('');
    try {
      await step();
    } catch (cause) {
      setError(cause instanceof Error && cause.message ? cause.message : 'Something went wrong');
    } finally {
      setBusy(false);
    }
  };

  const start = () =>
    void run(async () => {
      const { url } = await AIAPI.startChatGPTSignIn();
      setSignInUrl(url);
      setAddress('');
      // A browser may block this, so the steps also carry the link.
      window.open(url, '_blank', 'noopener,noreferrer');
    });

  const finish = () =>
    void run(async () => {
      mutate(await AIAPI.completeChatGPTSignIn(address().trim()));
      setSignInUrl('');
      setAddress('');
      setJustSignedIn(true);
      props.onSignedIn();
    });

  return (
    <div ref={root} tabIndex={-1} class="space-y-3 text-sm text-base-content focus:outline-hidden">
      <Show when={current()?.needs_sign_in && !signInUrl()}>
        <CalloutCard tone="warning" scale="compact" padding="sm" title="Your sign-in has ended">
          <p class="text-xs">
            Patrol and Assistant can't use your ChatGPT plan until you sign in again.
          </p>
        </CalloutCard>
      </Show>

      <Show when={ready() && justSignedIn()}>
        <CalloutCard
          tone="success"
          scale="compact"
          padding="sm"
          title="You're using your ChatGPT plan"
        >
          <p class="text-xs">
            What Patrol and Assistant do counts towards your plan's limits. Pulse never switches to
            paid API use on its own.
          </p>
          <Show when={!props.hideDismiss}>
            <Button size="sm" class="mt-2" onClick={() => setJustSignedIn(false)}>
              Got it
            </Button>
          </Show>
        </CalloutCard>
      </Show>

      <Show when={!ready() && !signInUrl()}>
        <p class="text-xs text-muted">
          Run Patrol and Assistant on the ChatGPT Plus or Pro plan you already pay for, without an
          API key. This is separate from anything you pay for Pulse. The information Patrol and
          Assistant work with is sent to OpenAI.
        </p>
        <Button variant="primary" disabled={busy() || props.disabled} onClick={start}>
          Continue with ChatGPT
        </Button>
      </Show>

      <Show when={ready()}>
        <p>
          Signed in
          <Show when={current()?.email}>
            {' as '}
            <span class="font-medium">{current()?.email}</span>
          </Show>
          . <ExternalTextLink href={USAGE_URL}>Manage usage</ExternalTextLink>
        </p>
      </Show>

      <Show when={signInUrl()}>
        <div class="space-y-2 rounded-md border border-border bg-surface p-3">
          <ol class="list-decimal space-y-1.5 pl-4 text-xs">
            <li>
              Sign in on the OpenAI page that just opened.{' '}
              <ExternalTextLink href={signInUrl()}>Open it here</ExternalTextLink> if it didn't.
            </li>
            <li>
              Your browser then shows a page that can't be reached. That's expected, because the
              page only carries the answer back to Pulse.
            </li>
            <li>Copy the whole address from the address bar and paste it below.</li>
          </ol>
          <label for="chatgpt-callback-address" class="block text-xs font-medium">
            Address
          </label>
          <input
            id="chatgpt-callback-address"
            type="text"
            autocomplete="off"
            spellcheck={false}
            value={address()}
            onInput={(event) => setAddress(event.currentTarget.value)}
            onKeyDown={(event) => {
              if (event.key !== 'Enter') return;
              // The settings page around this is a form with its own save.
              event.preventDefault();
              if (address().trim() && !busy()) finish();
            }}
            placeholder="http://127.0.0.1:…/auth/callback?code=…"
            class={controlClass()}
            disabled={busy()}
          />
          <div class="flex flex-wrap gap-2">
            <Button variant="primary" disabled={busy() || !address().trim()} onClick={finish}>
              {busy() ? 'Finishing...' : 'Finish sign-in'}
            </Button>
            <Button disabled={busy()} onClick={start}>
              Start again
            </Button>
          </div>
        </div>
      </Show>

      <Show when={error() || status.error}>
        <p role="alert" class="text-xs text-red-600 dark:text-red-400">
          {error() || "Pulse couldn't read the ChatGPT sign-in."}
        </p>
      </Show>
    </div>
  );
};
