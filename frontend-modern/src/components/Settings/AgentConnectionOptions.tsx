import { Show, type Component } from 'solid-js';
import { useInfrastructureOperationsContext } from './useInfrastructureOperationsState';

/**
 * How a host reaches this Pulse server when it runs a copied agent command.
 * The installer and Agent Doctor build commands from the same state, so both
 * offer the same address, certificate and verification choices.
 */
export const AgentConnectionOptions: Component = () => {
  const state = useInfrastructureOperationsContext();

  return (
    <>
      <div class="rounded-md border border-border bg-surface-hover px-4 py-3">
        <label
          for="agent-custom-connection-url"
          class="mb-1.5 block text-xs font-medium text-base-content"
        >
          Connection URL (Agent → Pulse)
        </label>
        <div class="flex gap-2">
          <input
            id="agent-custom-connection-url"
            aria-describedby="agent-custom-connection-url-help"
            type="text"
            value={state.customAgentUrl()}
            onInput={(event) => state.setCustomAgentUrl(event.currentTarget.value)}
            placeholder={state.agentUrl()}
            class="flex-1 rounded-md border bg-surface px-3 py-1.5 text-sm shadow-xs focus:border-blue-500 focus:outline-hidden focus:ring-1 focus:ring-blue-500 dark:focus:border-blue-400 dark:focus:ring-blue-800"
          />
        </div>
        <p id="agent-custom-connection-url-help" class="mt-1.5 text-xs text-muted">
          Override the address agents use to connect to this server (e.g., use IP address{' '}
          <code>http://192.0.2.50:7655</code> if DNS fails).
          <Show when={!state.customAgentUrl()}>
            <span class="ml-1">Currently using auto-detected: {state.agentUrl()}</span>
          </Show>
        </p>
      </div>

      <div class="rounded-md border border-border bg-surface-hover px-4 py-3">
        <label
          for="custom-ca-certificate-path"
          class="mb-1.5 block text-xs font-medium text-base-content"
        >
          Custom CA certificate path (optional)
        </label>
        <div class="flex gap-2">
          <input
            id="custom-ca-certificate-path"
            aria-describedby="custom-ca-certificate-path-help"
            type="text"
            value={state.customCaPath()}
            onInput={(event) => state.setCustomCaPath(event.currentTarget.value)}
            placeholder={
              state.selectedAgentUrl().startsWith('http://')
                ? 'Not needed for plain HTTP'
                : 'Examples: /etc/pulse/ca.pem or C:\\Pulse\\ca.cer'
            }
            class="flex-1 rounded-md border bg-surface px-3 py-1.5 text-sm shadow-xs focus:border-blue-500 focus:outline-hidden focus:ring-1 focus:ring-blue-500 dark:focus:border-blue-400 dark:focus:ring-blue-800"
          />
        </div>
        <p id="custom-ca-certificate-path-help" class="mt-1.5 text-xs text-muted">
          Preserves custom trust for copied install, upgrade, and uninstall commands. Shell commands
          pass <code>--cacert</code> to both the download and the installer. Windows commands set{' '}
          <code>PULSE_CACERT</code> and use a transport-aware PowerShell bootstrap for the initial
          script fetch.
        </p>
      </div>

      <Show when={state.insecureMode()}>
        <div class="rounded-md border border-amber-200 bg-amber-50 px-4 py-2 text-sm text-amber-800 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-200">
          <span class="font-medium">TLS verification disabled</span> — skip cert checks for
          self-signed setups. Not recommended for production.
        </div>
      </Show>

      <label
        class={`flex min-h-6 items-center gap-2 text-sm text-base-content ${state.isGeneratingToken() ? 'cursor-wait opacity-70' : 'cursor-pointer'}`}
        title="Skip TLS certificate verification (for self-signed certificates)"
      >
        <input
          type="checkbox"
          checked={state.insecureMode()}
          onChange={(event) => state.setInsecureMode(event.currentTarget.checked)}
          class="rounded-sm text-blue-600 focus:ring-blue-500"
        />
        Skip TLS certificate verification (self-signed certs, not recommended)
      </label>
    </>
  );
};
