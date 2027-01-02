import { Component, For, Match, Show, Switch, onMount } from 'solid-js';
import type { ProbeCandidate } from '@/api/connections';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { formControl, formField, formHelpText, formLabel } from '@/components/shared/Form';
import { formatConnectionErrorMessage } from '@/utils/connectionErrorPresentation';
import { getInfrastructureAgentHostProfileSupportText } from '@/utils/infrastructureOnboardingPresentation';
import type { CompletedProbePhase, ConnectionEditorState } from './useConnectionEditor';
import { CONNECTION_TYPE_LABELS } from './useConnectionEditor';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';

interface AddressProbeStepProps {
  state: ConnectionEditorState;
  onSelectCandidate: (candidate: ProbeCandidate) => void;
  onInstallAgent?: () => void;
  onChooseSourceTypeInstead?: () => void;
  onProbeSubmitted?: () => void;
  onProbeResolved?: (outcome: CompletedProbePhase) => void;
}

export const AddressProbeStep: Component<AddressProbeStepProps> = (props) => {
  let addressInput!: HTMLInputElement;
  onMount(() => {
    if (props.state.address()) addressInput.focus();
  });

  restoreFocusAfterBusy(() => props.state.phase() === 'probing');

  const probeAnnouncement = () => {
    if (props.state.phase() === 'probing') return 'Checking this address.';
    if (props.state.phase() !== 'detected') return '';
    const names = props.state
      .candidates()
      .map((candidate) => CONNECTION_TYPE_LABELS[candidate.type] ?? candidate.type);
    return `Detected ${names.join(', ')}. Choose it below to continue.`;
  };

  const handleSubmit = async (event: SubmitEvent) => {
    event.preventDefault();
    if (props.state.phase() === 'probing' || props.state.address().trim().length === 0) {
      return;
    }

    props.onProbeSubmitted?.();
    const outcome = await props.state.runProbe();
    if (outcome) props.onProbeResolved?.(outcome);
  };

  return (
    <form class="space-y-4" onSubmit={handleSubmit}>
      <div class={formField}>
        <label class={formLabel} for="connection-address">
          API endpoint
        </label>
        <input
          ref={addressInput}
          id="connection-address"
          type="text"
          class={formControl}
          placeholder="vcenter.lab.local, truenas.lan, https://pve.lab:8006"
          value={props.state.address()}
          onInput={(event) => props.state.setAddress(event.currentTarget.value)}
          autocomplete="off"
          spellcheck={false}
          aria-describedby="connection-address-help"
          disabled={props.state.phase() === 'probing'}
        />
        <p id="connection-address-help" class={formHelpText}>
          Paste a hostname, IP, or URL for a supported API-backed platform. Pulse validates the
          match and asks for credentials next.
          <span class="block" role="status">
            <Switch>
              <Match
                when={props.state.phase() === 'address-changed' && props.state.address().trim()}
              >
                Address changed. Probe this endpoint to check for a match.
              </Match>
              <Match when={probeAnnouncement()}>
                {(text) => <span class="sr-only">{text()}</span>}
              </Match>
            </Switch>
          </span>
        </p>
      </div>

      <div class="flex items-center gap-2">
        <Button
          type="submit"
          variant="primary"
          size="settingsAction"
          disabled={props.state.phase() === 'probing' || props.state.address().trim().length === 0}
        >
          {props.state.phase() === 'probing' ? 'Probing…' : 'Probe API endpoint'}
        </Button>
      </div>

      <Show when={props.state.phase() === 'error' && props.state.errorMessage().length > 0}>
        <CalloutCard
          role="alert"
          class="wrap-anywhere"
          tone="danger"
          scale="compact"
          padding="sm"
          description={
            formatConnectionErrorMessage(props.state.errorMessage()) ?? props.state.errorMessage()
          }
        />
      </Show>

      <Show when={props.state.phase() === 'no-match'}>
        <CalloutCard
          role="status"
          tone="warning"
          scale="compact"
          padding="sm"
          title={
            props.state.unreachable()
              ? 'Pulse could not reach that address.'
              : 'No supported API-backed platform detected at that address.'
          }
          description={
            <>
              <Show when={props.state.unreachable()}>
                Nothing there accepted a connection. Check the address and port, and that the system
                is running.{' '}
              </Show>
              Pulse Agent supports {getInfrastructureAgentHostProfileSupportText()}.
            </>
          }
        >
          <div class="flex flex-col gap-2 pt-2 sm:flex-row sm:flex-wrap">
            <Show when={props.onChooseSourceTypeInstead}>
              <Button
                type="button"
                variant="outline"
                size="settingsAction"
                onClick={props.onChooseSourceTypeInstead}
              >
                Choose a source type instead
              </Button>
            </Show>
            <Show when={props.onInstallAgent}>
              <Button
                type="button"
                variant="outline"
                size="settingsAction"
                onClick={props.onInstallAgent}
              >
                Install Pulse Agent instead
              </Button>
            </Show>
          </div>
        </CalloutCard>
      </Show>

      <Show when={props.state.phase() === 'detected' && props.state.candidates().length > 0}>
        <div class="space-y-2">
          <div class="flex items-baseline justify-between">
            <div class="text-sm font-semibold text-base-content">Detected</div>
            <Show when={props.state.probedMs() > 0}>
              <div class="text-xs text-muted">Probed in {props.state.probedMs()} ms</div>
            </Show>
          </div>
          <ul class="divide-y divide-border rounded-md border border-border">
            <For each={props.state.candidates()}>
              {(candidate) => {
                const hintEntries = Object.entries(candidate.hints ?? {});
                return (
                  <li>
                    <button
                      type="button"
                      class="flex w-full flex-col items-start gap-1 px-3 py-2.5 text-left transition-colors hover:bg-surface-hover"
                      onClick={() => props.onSelectCandidate(candidate)}
                    >
                      <div class="text-sm font-medium text-base-content">
                        {CONNECTION_TYPE_LABELS[candidate.type] ?? candidate.type}
                      </div>
                      <div class="text-xs text-muted">{candidate.host}</div>
                      <Show when={hintEntries.length > 0}>
                        <div class="mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-muted">
                          <For each={hintEntries}>
                            {([key, value]) => (
                              <span>
                                <span class="font-medium">{key}:</span> {value}
                              </span>
                            )}
                          </For>
                        </div>
                      </Show>
                    </button>
                  </li>
                );
              }}
            </For>
          </ul>
        </div>
      </Show>
    </form>
  );
};
