import { Component, Show } from 'solid-js';
import RadioTower from 'lucide-solid/icons/radio-tower';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { StatusDot } from '@/components/shared/StatusDot';
import { Toggle } from '@/components/shared/Toggle';
import { Card } from '@/components/shared/Card';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { formField, labelClass, controlClass, formHelpText } from '@/components/shared/Form';
import { getSettingsConfigurationLoadingState } from '@/utils/settingsShellPresentation';
import {
  RELAY_ENABLE_HELP_TEXT,
  RELAY_INFO_MESSAGE_CLASS,
  RELAY_INFO_TITLE_CLASS,
  RELAY_LAST_ERROR_CLASS,
  RELAY_LICENSE_REQUIRED_MESSAGE,
  RELAY_PAIRING_AVAILABILITY_MESSAGE,
  RELAY_PAIRING_AVAILABILITY_TITLE,
  RELAY_PRIMARY_BUTTON_CLASS,
  RELAY_READONLY_NOTICE_CLASS,
} from '@/utils/relayPresentation';
import { RelayPairingSection } from './RelayPairingSection';
import {
  useRelaySettingsPanelState,
  type RelaySettingsPanelProps,
} from './useRelaySettingsPanelState';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';

export const RelaySettingsPanel: Component<RelaySettingsPanelProps> = (props) => {
  const state = useRelaySettingsPanelState(props);
  let serverUrlInput: HTMLInputElement | undefined;
  restoreFocusAfterBusy(
    () => state.saving() || state.pairingLoading(),
    () => serverUrlInput,
  );

  // Retirement guidance is not a paid feature offer. Keep the whole message
  // readable on a phone while withholding pairing from unlicensed instances.
  if (!state.relayEnabled()) {
    return (
      <SettingsPanel title="Pulse Mobile">
        <Show
          when={!state.loading()}
          fallback={
            <div role="status" class="text-sm ">
              Loading...
            </div>
          }
        >
          <InlineNotice
            tone="info"
            role="note"
            aria-label="Pulse Mobile retirement"
            icon={<RadioTower size={20} strokeWidth={2} />}
          >
            <p class="text-sm leading-relaxed">{RELAY_LICENSE_REQUIRED_MESSAGE}</p>
          </InlineNotice>
        </Show>
      </SettingsPanel>
    );
  }

  return (
    <SettingsPanel title="Pulse Mobile">
      <Show
        when={!state.loading()}
        fallback={
          <div role="status" class="text-sm ">
            {getSettingsConfigurationLoadingState().text}
          </div>
        }
      >
        <Show when={!state.canManage()}>
          <Card tone="info" padding="md" class={RELAY_READONLY_NOTICE_CLASS}>
            Pulse Mobile settings are read-only for this account.
          </Card>
        </Show>

        <Card tone="info" padding="md" role="note" aria-label="Pulse Mobile retirement">
          <p class={RELAY_INFO_TITLE_CLASS}>{RELAY_PAIRING_AVAILABILITY_TITLE}</p>
          <p class={RELAY_INFO_MESSAGE_CLASS}>{RELAY_PAIRING_AVAILABILITY_MESSAGE}</p>
        </Card>

        <Show
          when={!state.configLoadFailed()}
          fallback={
            <InlineNotice
              tone="warning"
              role="alert"
              actionLabel="Try again"
              actionOnClick={() => void state.loadInitialConfig()}
            >
              Pulse could not load your Pulse Mobile settings, so it cannot say whether connections
              are on.
            </InlineNotice>
          }
        >
          {/* Connection Status */}
          <Card padding="md">
            <div class="flex items-center gap-3">
              <StatusDot
                variant={state.connectionPresentation().variant}
                size="md"
                pulse={state.connectionPresentation().pulse}
              />
              <div class="flex-1">
                <p class="text-sm font-medium text-base-content">
                  {state.connectionPresentation().label}
                </p>
                <Show when={state.status()?.instance_id}>
                  <p class="text-xs text-muted mt-0.5">Instance: {state.status()!.instance_id}</p>
                </Show>
                <Show when={state.status()?.connected && state.status()!.active_channels > 0}>
                  <p class="text-xs text-muted">
                    {state.status()!.active_channels} active{' '}
                    {state.status()!.active_channels === 1 ? 'channel' : 'channels'}
                  </p>
                </Show>
              </div>
            </div>
            <Show when={state.statusErrorMessage()}>
              {(message) => (
                <div role="status" class={RELAY_LAST_ERROR_CLASS}>
                  {message()}
                </div>
              )}
            </Show>
          </Card>

          {/* Enable/Disable Toggle */}
          <div class={formField}>
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <span class={labelClass()}>Allow Pulse Mobile connections</span>
                <p id="relay-enable-help" class={formHelpText}>
                  {RELAY_ENABLE_HELP_TEXT}
                </p>
              </div>
              <Toggle
                ariaLabel="Allow Pulse Mobile connections"
                ariaDescribedBy="relay-enable-help"
                checked={state.config()?.enabled ?? false}
                onChange={(e) => void state.handleToggleEnabled(e.currentTarget.checked)}
                disabled={!state.canManage() || state.saving()}
                containerClass="self-end sm:self-auto"
              />
            </div>
          </div>

          {/* Server URL */}
          <div class={formField}>
            <label for="relay-server-url" class={labelClass()}>
              Relay Server URL
            </label>
            <div class="flex flex-col gap-2 sm:flex-row">
              <input
                ref={serverUrlInput}
                id="relay-server-url"
                aria-describedby="relay-server-url-help"
                type="text"
                class={controlClass()}
                value={state.serverUrl()}
                onInput={(e) => state.setServerUrl(e.currentTarget.value)}
                placeholder="wss://relay.example.com/ws/instance"
                disabled={!state.canManage() || state.saving()}
              />
              <Show when={state.canManage() && state.serverUrl() !== state.config()?.server_url}>
                <button
                  class={`${RELAY_PRIMARY_BUTTON_CLASS} sm:self-auto self-end`}
                  onClick={() => void state.handleSaveServerUrl()}
                  disabled={state.saving()}
                >
                  Save
                </button>
              </Show>
            </div>
            <p id="relay-server-url-help" class={formHelpText}>
              The WebSocket URL of the relay server. Only change this for self-hosted relay servers.
            </p>
          </div>

          {/* Identity Fingerprint */}
          <Show when={state.config()?.identity_fingerprint}>
            <div class={formField}>
              <span class={labelClass()}>Instance Fingerprint</span>
              <code class="block text-xs font-mono text-base-content bg-surface-alt rounded-sm px-3 py-2 select-all break-all">
                {state.config()!.identity_fingerprint}
              </code>
              <p class={formHelpText}>
                This fingerprint uniquely identifies your Pulse instance. Mobile clients verify this
                fingerprint to prevent man-in-the-middle attacks.
              </p>
            </div>
          </Show>

          <Show when={state.canShowPairing()}>
            <RelayPairingSection
              canManage={state.canManage()}
              pairingLoading={state.pairingLoading()}
              pairingPayload={state.pairingPayload()}
              pairingQRCode={state.pairingQRCode()}
              saving={state.saving()}
              showPairing={state.showPairing()}
              onCopyPairingPayload={() => void state.handleCopyPairingPayload()}
              onHidePairing={() => void state.handleHidePairing()}
              onPairNewDevice={() => void state.handlePairNewDevice()}
            />
          </Show>
        </Show>
      </Show>
    </SettingsPanel>
  );
};
