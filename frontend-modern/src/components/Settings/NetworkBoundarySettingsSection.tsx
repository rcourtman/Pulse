import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { HelpNote, helpNoteDescribedBy } from '@/components/shared/HelpNote';
import { Component, Show } from 'solid-js';
import type { NetworkBoundarySettingsSectionProps } from './networkSettingsModel';

interface EnvironmentOverrideAlertProps {
  description: string;
  title: string;
}

function EnvironmentOverrideAlert(props: EnvironmentOverrideAlertProps) {
  return (
    <div class="mt-2 p-2 bg-amber-100 dark:bg-amber-900/25 border border-amber-300 dark:border-amber-700 rounded-sm text-xs text-amber-800 dark:text-amber-200">
      <div class="flex items-center gap-1">
        <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-width="2"
            d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z"
          />
        </svg>
        <span>{props.title}</span>
      </div>
      <div class="mt-1 text-amber-700 dark:text-amber-300">{props.description}</div>
    </div>
  );
}

export const NetworkBoundarySettingsSection: Component<NetworkBoundarySettingsSectionProps> = (
  props,
) => {
  return (
    <div class="divide-y divide-border">
      <section class="p-4 sm:p-6 space-y-4">
        <h3 class="flex items-center gap-2 text-sm font-medium text-base-content">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
          >
            <path d="M10 13a5 5 0 007.54.54l3-3a5 5 0 00-7.07-7.07l-1.72 1.71"></path>
            <path d="M14 11a5 5 0 00-7.54-.54l-3 3a5 5 0 007.07 7.07l1.71-1.71"></path>
          </svg>
          Public URL
        </h3>
        <div class="space-y-2">
          <label for="pulse-public-url" class="text-sm font-medium text-base-content">
            Pulse URL for Alerts and Agent Commands
          </label>
          <HelpNote
            id="pulse-public-url-help"
            class="text-xs text-muted"
            title="Pulse URL"
            more={
              <>
                Where email alert links and copied agent install/update commands point back to
                Pulse. If you access Pulse at <code>https://pulse.example.com</code>, enter that
                URL. When this is empty, Pulse works it out from each request, which may not be
                right with Docker port mappings.
              </>
            }
          >
            The address you use to reach Pulse. Required for Docker with custom ports.
          </HelpNote>
          <div class="relative">
            <input
              id="pulse-public-url"
              type="text"
              aria-describedby="pulse-public-url-help"
              value={props.publicURL()}
              onInput={(e) => {
                if (!props.envOverrides().publicURL) {
                  props.setPublicURL(e.currentTarget.value);
                  props.setHasUnsavedChanges(true);
                }
              }}
              disabled={props.envOverrides().publicURL}
              placeholder="https://pulse.example.com"
              class={`w-full min-h-10 sm:min-h-10 px-3 py-2.5 text-sm border rounded-md ${
                props.envOverrides().publicURL
                  ? 'border-amber-300 dark:border-amber-600 bg-amber-50 dark:bg-amber-900/25 cursor-not-allowed opacity-75'
                  : 'border-border bg-surface'
              }`}
            />
            <Show when={props.envOverrides().publicURL}>
              <EnvironmentOverrideAlert
                title="Overridden by PULSE_PUBLIC_URL environment variable"
                description="Remove the env var and restart to enable UI configuration"
              />
            </Show>
          </div>
        </div>
      </section>

      <section class="p-4 sm:p-6 space-y-4">
        <h3 class="flex items-center gap-2 text-sm font-medium text-base-content">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
          >
            <circle cx="12" cy="12" r="10"></circle>
            <path d="M2 12h20M12 2a15.3 15.3 0 014 10 15.3 15.3 0 01-4 10 15.3 15.3 0 01-4-10 15.3 15.3 0 014-10z"></path>
          </svg>
          Network Settings
        </h3>
        <div class="space-y-2">
          <label for="cors-allowed-origins" class="text-sm font-medium text-base-content">
            CORS Allowed Origins
          </label>
          <HelpNote
            id="cors-origin-help"
            class="text-xs text-muted"
            title="CORS Allowed Origins"
            more={
              <>
                For a separate browser app, allow only its exact trusted origin (scheme, host and
                port), without a path or trailing slash. Separate origins with commas. Empty grants
                no cross-origin browser permission. * allows any origin without credentialed browser
                access. It is not a login or proxy repair. CORS does not replace authentication,
                CSRF protection or TLS.
              </>
            }
          >
            A same-origin reverse proxy needs no CORS exception. List only origins you trust: *
            allows any.
          </HelpNote>
          <div class="relative">
            <input
              id="cors-allowed-origins"
              type="text"
              aria-describedby={helpNoteDescribedBy('cors-origin-help')}
              value={props.allowedOrigins()}
              onInput={(e) => {
                if (!props.envOverrides().allowedOrigins) {
                  props.setAllowedOrigins(e.currentTarget.value);
                  props.setHasUnsavedChanges(true);
                }
              }}
              disabled={props.envOverrides().allowedOrigins}
              placeholder="https://app.example.com:8443"
              class={`w-full min-h-10 sm:min-h-10 px-3 py-2.5 text-sm border rounded-md ${
                props.envOverrides().allowedOrigins
                  ? 'border-amber-300 dark:border-amber-600 bg-amber-50 dark:bg-amber-900/25 cursor-not-allowed opacity-75'
                  : 'border-border bg-surface'
              }`}
            />
            <Show when={props.envOverrides().allowedOrigins}>
              <EnvironmentOverrideAlert
                title="Overridden by ALLOWED_ORIGINS environment variable"
                description="Remove the env var and restart to enable UI configuration"
              />
            </Show>
          </div>
        </div>
      </section>

      <section class="p-4 sm:p-6 space-y-4">
        <h3 class="flex items-center gap-2 text-sm font-medium text-base-content">
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
          >
            <rect x="3" y="4" width="18" height="14" rx="2"></rect>
            <path d="M7 20h10"></path>
          </svg>
          Embedding
        </h3>
        <p class="text-xs text-muted">Allow Pulse to be embedded in iframes (e.g., Homepage)</p>
        <div class="space-y-3">
          <label
            for="allowEmbedding"
            class="flex min-h-6 w-fit cursor-pointer items-center gap-2 text-sm text-base-content"
          >
            <input
              type="checkbox"
              id="allowEmbedding"
              checked={props.allowEmbedding()}
              onChange={(e) => {
                props.setAllowEmbedding(e.currentTarget.checked);
                props.setHasUnsavedChanges(true);
              }}
              class="h-5 w-5 sm:h-4 sm:w-4 rounded-sm border-border text-blue-600 focus:ring-blue-500"
            />
            Allow iframe embedding
          </label>

          <Show when={props.allowEmbedding()}>
            <div class="space-y-2">
              <label for="allowed-embed-origins" class="text-xs font-medium text-base-content">
                Allowed Embed Origins (optional)
              </label>
              <p id="allowed-embed-origins-help" class="text-xs text-muted">
                Comma-separated list of origins that can embed Pulse (leave empty for same-origin
                only)
              </p>
              <input
                id="allowed-embed-origins"
                type="text"
                aria-describedby="allowed-embed-origins-help"
                value={props.allowedEmbedOrigins()}
                onInput={(e) => {
                  props.setAllowedEmbedOrigins(e.currentTarget.value);
                  props.setHasUnsavedChanges(true);
                }}
                placeholder="https://my.domain, https://pulse.example.com"
                class="w-full min-h-10 sm:min-h-10 px-3 py-2.5 text-sm border rounded-md border-border bg-surface"
              />
              <p class="text-xs text-muted">
                Example: If Pulse is at <code>pulse.my.domain</code> and your homepage is at{' '}
                <code>my.domain</code>, add <code>https://my.domain</code> here.
              </p>
            </div>
          </Show>
        </div>
      </section>

      <section class="p-4 sm:p-6 space-y-4">
        <h3 class="text-sm font-semibold text-base-content flex items-center gap-2">
          <svg
            xmlns="http://www.w3.org/2000/svg"
            class="h-5 w-5 sm:h-4 sm:w-4"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
          >
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              stroke-width={2}
              d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"
            />
          </svg>
          Webhook Security
        </h3>
        <div class="space-y-3">
          <div>
            <label for="webhook-private-cidrs" class="text-sm font-medium text-base-content">
              Allowed Private IP Ranges for Webhooks
            </label>
            <HelpNote
              id="webhook-private-cidrs-help"
              class="mb-2 text-xs text-muted"
              title="Private IP ranges"
              more={
                <>
                  Enter trusted CIDR ranges to allow webhooks to internal services. For example,{' '}
                  <code>192.168.1.0/24,10.0.0.0/8</code> allows both of those networks. Localhost
                  and cloud metadata services stay blocked.
                </>
              }
            >
              Webhooks to private addresses are blocked unless you list them here.
            </HelpNote>
            <input
              id="webhook-private-cidrs"
              type="text"
              aria-describedby="webhook-private-cidrs-help"
              value={props.webhookAllowedPrivateCIDRs()}
              onInput={(e) => {
                props.setWebhookAllowedPrivateCIDRs(e.currentTarget.value);
                props.setHasUnsavedChanges(true);
              }}
              placeholder="192.168.1.0/24, 10.0.0.0/8"
              class="w-full min-h-10 sm:min-h-10 px-3 py-2.5 text-sm border rounded-md border-border bg-surface"
            />
          </div>
        </div>
      </section>

      <details class="group p-4 text-xs text-muted sm:p-6">
        <summary class="flex min-h-11 cursor-pointer list-none items-center gap-1.5 rounded-sm text-sm font-medium text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 [&::-webkit-details-marker]:hidden">
          Change the port Pulse runs on
          <ChevronRightIcon
            class="h-4 w-4 shrink-0 transition-transform group-open:rotate-90"
            aria-hidden="true"
          />
        </summary>
        <p class="mt-2">
          Run <code class="font-mono">systemctl edit pulse</code> and add:
        </p>
        <pre class="mt-1 overflow-x-auto rounded-md border border-border bg-surface-alt p-3 font-mono text-base-content">
          {'[Service]\nEnvironment="FRONTEND_PORT=8080"'}
        </pre>
        <p class="mt-2">
          Then restart: <code class="font-mono">sudo systemctl restart pulse</code>
        </p>
      </details>
    </div>
  );
};
