import { Show, type Accessor, type Component, type Setter } from 'solid-js';
import { Dialog } from '@/components/shared/Dialog';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { SelectionCardGroup } from '@/components/shared/SelectionCardGroup';
import { getAISettingsSetupDialogPresentation } from '@/utils/aiSettingsPresentation';
import { ChatGPTSignIn } from '@/components/Settings/ChatGPTSignIn';
import type { AIProvider, AISettings as AISettingsType } from '@/types/ai';
import {
  AI_SETUP_PROVIDER_OPTIONS,
  getAIProviderConfig,
  isAIProviderConfigured,
  isChatGPTSignInOffered,
} from '@/components/Settings/aiSettingsModel';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';

interface AISettingsDialogsProps {
  settings: Accessor<AISettingsType | null>;
  showSetupModal: Accessor<boolean>;
  setupProvider: Accessor<AIProvider>;
  setSetupProvider: Setter<AIProvider>;
  setupApiKey: Accessor<string>;
  setSetupApiKey: Setter<string>;
  setupOllamaUrl: Accessor<string>;
  setSetupOllamaUrl: Setter<string>;
  setupSaving: Accessor<boolean>;
  handleChatGPTSignedIn: () => Promise<void>;
  handleCloseSetupModal: () => void;
  handleSetupSubmit: () => Promise<void>;
}

export const AISettingsDialogs: Component<AISettingsDialogsProps> = (props) => {
  restoreFocusAfterBusy(props.setupSaving);
  const setupProviderConfig = () => getAIProviderConfig(props.setupProvider());
  const setupPresentation = getAISettingsSetupDialogPresentation;
  const providerOptions = () =>
    isChatGPTSignInOffered(props.settings())
      ? AI_SETUP_PROVIDER_OPTIONS
      : AI_SETUP_PROVIDER_OPTIONS.filter((option) => option.value !== 'chatgpt');
  const isChatGPT = () => props.setupProvider() === 'chatgpt';
  const isSubscriptionAgent = () =>
    props.setupProvider() === 'codex-subscription' ||
    props.setupProvider() === 'claude-subscription';

  return (
    <>
      <Show when={props.showSetupModal()}>
        <Dialog
          isOpen={true}
          onClose={props.handleCloseSetupModal}
          panelClass="max-w-md"
          closeOnBackdrop={false}
          ariaLabel={setupPresentation().ariaLabel}
        >
          <div class="flex min-h-0 w-full flex-col">
            <div class="shrink-0 bg-blue-600 px-6 py-4">
              <h2 class="text-lg font-semibold text-white">{setupPresentation().title}</h2>
              <p class="text-blue-100 text-sm mt-1">{setupPresentation().description}</p>
            </div>

            <div class="min-h-0 space-y-4 overflow-y-auto p-6">
              <SelectionCardGroup
                ariaLabel="AI provider"
                options={providerOptions()}
                value={props.setupProvider()}
                onChange={props.setSetupProvider}
                variant="compact"
              />

              <Show when={isChatGPT()}>
                <ChatGPTSignIn
                  connected={isAIProviderConfigured('chatgpt', props.settings())}
                  hideDismiss
                  disabled={props.setupSaving()}
                  onSignedIn={() => void props.handleChatGPTSignedIn()}
                />
              </Show>
              <Show
                when={isSubscriptionAgent()}
                fallback={
                  <Show
                    when={props.setupProvider() === 'ollama'}
                    fallback={
                      <Show when={!isChatGPT()}>
                        <div>
                          <label
                            for="ai-setup-api-key"
                            class="block text-sm font-medium text-base-content mb-1.5"
                          >
                            {setupProviderConfig().title} API Key
                          </label>
                          <input
                            id="ai-setup-api-key"
                            type="password"
                            value={props.setupApiKey()}
                            onInput={(event) => props.setSetupApiKey(event.currentTarget.value)}
                            placeholder={setupProviderConfig().placeholder}
                            class="w-full px-3 py-2 border border-border rounded-md bg-surface focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                          />
                          <p class="text-xs text-muted mt-1.5">
                            <ExternalTextLink href={setupProviderConfig().actionLinkHref}>
                              Get your API key →
                            </ExternalTextLink>
                          </p>
                        </div>
                      </Show>
                    }
                  >
                    <div>
                      <label
                        for="ai-setup-ollama-url"
                        class="block text-sm font-medium text-base-content mb-1.5"
                      >
                        Ollama Server URL
                      </label>
                      <input
                        id="ai-setup-ollama-url"
                        type="url"
                        value={props.setupOllamaUrl()}
                        onInput={(event) => props.setSetupOllamaUrl(event.currentTarget.value)}
                        placeholder="http://localhost:11434"
                        class="w-full px-3 py-2 border border-border rounded-md focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                      />
                      <p class="text-xs text-muted mt-1.5">
                        Ollama runs locally - no API key needed
                      </p>
                    </div>
                  </Show>
                }
              >
                <div class="rounded-md border border-border bg-surface-alt p-3 text-sm text-base-content">
                  Pulse will use this machine's existing {setupProviderConfig().title} login. No API
                  key or OAuth token is stored in Pulse. Save, then run the provider check to verify
                  the CLI and login are available to the Pulse process.
                  <p class="mt-2 text-xs">
                    <ExternalTextLink href={setupProviderConfig().actionLinkHref}>
                      {setupProviderConfig().actionLinkLabel}
                    </ExternalTextLink>
                  </p>
                </div>
              </Show>
            </div>

            <div class="flex shrink-0 justify-end gap-3 border-t border-border bg-surface-alt px-6 py-4">
              <button
                type="button"
                onClick={props.handleCloseSetupModal}
                class="px-4 py-2 text-base-content hover:bg-surface-hover rounded-md"
                disabled={props.setupSaving()}
              >
                Cancel
              </button>
              <button
                type="button"
                onClick={() => void props.handleSetupSubmit()}
                class="px-4 py-2 bg-blue-600 text-white rounded-md hover:bg-blue-700 disabled:opacity-50 flex items-center gap-2"
                disabled={
                  props.setupSaving() ||
                  (isChatGPT() && !isAIProviderConfigured('chatgpt', props.settings())) ||
                  (!isSubscriptionAgent() &&
                    !isChatGPT() &&
                    props.setupProvider() !== 'ollama' &&
                    !props.setupApiKey().trim()) ||
                  (props.setupProvider() === 'ollama' && !props.setupOllamaUrl().trim())
                }
              >
                {props.setupSaving() && <LoadingSpinner size="md" tone="inverse" />}
                {setupPresentation().submitLabel}
              </button>
            </div>
          </div>
        </Dialog>
      </Show>
    </>
  );
};

export default AISettingsDialogs;
