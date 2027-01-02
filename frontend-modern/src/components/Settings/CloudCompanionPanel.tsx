import { Component, For, Show, createEffect, on } from 'solid-js';
import Cloud from 'lucide-solid/icons/cloud';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { Card } from '@/components/shared/Card';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { Toggle } from '@/components/shared/Toggle';
import { StatusDot } from '@/components/shared/StatusDot';
import { FeatureGateSection } from '@/components/shared/FeatureGateSection';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { FormSelect } from '@/components/shared/FormSelect';
import { formField, labelClass, controlClass, formHelpText } from '@/components/shared/Form';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import type { CompanionWebhookFormat } from '@/api/companion';
import {
  COMPANION_GRACE_OPTIONS,
  COMPANION_WEBHOOK_FORMATS,
  useCloudCompanionPanelState,
  type CloudCompanionPanelProps,
} from './useCloudCompanionPanelState';

export const CloudCompanionPanel: Component<CloudCompanionPanelProps> = (props) => {
  const state = useCloudCompanionPanelState(props);

  let trialStart: HTMLButtonElement | undefined;
  let trialEmailInput: HTMLInputElement | undefined;
  let trialCodeInput: HTMLInputElement | undefined;

  const trialStepTarget = () =>
    ({ idle: trialStart, email: trialEmailInput, code: trialCodeInput })[state.trialStep()];
  // Each step replaces the button that was pressed, so go to the next field.
  createEffect(
    on(state.trialStep, () => queueMicrotask(() => trialStepTarget()?.focus()), { defer: true }),
  );
  restoreFocusAfterBusy(state.trialSubmitting, trialStepTarget);

  let generateLinkButton: HTMLButtonElement | undefined;
  let webhookUrlInput: HTMLInputElement | undefined;
  restoreFocusAfterBusy(
    () => state.saving() || state.testingAlert(),
    () => webhookUrlInput,
  );
  restoreFocusAfterBusy(
    () => state.mintingToken() || state.revokingToken(),
    () => generateLinkButton,
  );

  const connectionDot = () => {
    const cfg = state.state();
    if (!cfg || !cfg.tunnel_enabled) {
      return { variant: 'muted' as const, label: 'Cloud Companion tunnel inactive', pulse: false };
    }
    if (cfg.tunnel_connected) {
      return {
        variant: 'success' as const,
        label: 'Connected to Cloud Companion relay',
        pulse: true,
      };
    }
    return { variant: 'warning' as const, label: 'Waiting for relay connection', pulse: false };
  };

  return (
    <SettingsPanel
      title={
        <span class="inline-flex items-center gap-2">
          <span>Cloud Companion</span>
          <FeaturePreviewTag feature="cloudCompanion" />
        </span>
      }
      action={
        <a
          href="/docs/CLOUD_COMPANION"
          class="text-xs font-medium text-muted underline underline-offset-2 hover:text-base-content"
        >
          How Cloud Companion works
        </a>
      }
    >
      <Show
        when={state.licenseReady() && !state.loading()}
        fallback={
          <div role="status" class="text-sm text-muted">
            Loading Cloud Companion settings...
          </div>
        }
      >
        <Show
          when={state.companionEntitled()}
          fallback={
            <div class="space-y-4">
              <Card padding="md">
                <FeatureGateSection
                  icon={<Cloud size={20} strokeWidth={2} />}
                  title="Hosted Cloud Companion"
                  body="Get off-site outage alerts when your network or Pulse server goes down, plus zero-config HTTPS browser access without opening ports or managing a VPN."
                  upgradeDestination={getUpgradeActionDestination('relay')}
                  showUpgradePrompts={state.showCommercialPreview()}
                />
              </Card>

              <Show when={state.showCommercialPreview() && state.canManage()}>
                <Card padding="md">
                  <div class="space-y-3">
                    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                      <div>
                        <p class="text-sm font-medium text-base-content">
                          Try Cloud Companion free for 14 days
                        </p>
                        <p class="text-xs text-muted mt-0.5">
                          No card required. Runs directly on this Community build with no reinstall,
                          then reverts cleanly to Community when the trial ends.
                        </p>
                      </div>
                      <Show when={state.trialStep() === 'idle'}>
                        <Button
                          ref={trialStart}
                          variant="primary"
                          size="sm"
                          class="shrink-0 whitespace-nowrap"
                          onClick={state.handleOpenTrialForm}
                        >
                          Start 14-day free trial
                        </Button>
                      </Show>
                    </div>

                    <Show when={state.trialError()}>
                      {(msg) => (
                        <InlineNotice id="companion-trial-error" tone="danger" role="alert">
                          {msg()}
                        </InlineNotice>
                      )}
                    </Show>

                    <Show when={state.trialNotice()}>
                      {(msg) => (
                        <InlineNotice tone="info" role="status">
                          {msg()}
                        </InlineNotice>
                      )}
                    </Show>

                    <Show when={state.trialStep() === 'email'}>
                      <form
                        class="space-y-3 border-t border-border pt-3"
                        onSubmit={(e) => {
                          e.preventDefault();
                          void state.handleRequestTrialCode();
                        }}
                      >
                        <div class={formField}>
                          <label for="companion-trial-email" class={labelClass()}>
                            Email address
                          </label>
                          <input
                            ref={trialEmailInput}
                            id="companion-trial-email"
                            aria-invalid={state.trialError() ? 'true' : undefined}
                            aria-describedby={
                              state.trialError()
                                ? 'companion-trial-error companion-trial-email-help'
                                : 'companion-trial-email-help'
                            }
                            type="email"
                            autocomplete="email"
                            placeholder="you@example.com"
                            class={controlClass()}
                            value={state.trialEmail()}
                            disabled={state.trialSubmitting()}
                            onInput={(e) => state.setTrialEmail(e.currentTarget.value)}
                          />
                          <p id="companion-trial-email-help" class={formHelpText}>
                            I will email a 6-digit code to confirm this trial. No card is collected.
                          </p>
                        </div>
                        <div class="flex flex-wrap items-center gap-2">
                          <Button
                            type="submit"
                            variant="primary"
                            size="sm"
                            disabled={state.trialSubmitting()}
                          >
                            {state.trialSubmitting() ? 'Sending code...' : 'Send verification code'}
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            disabled={state.trialSubmitting()}
                            onClick={state.handleCancelTrialForm}
                          >
                            Cancel
                          </Button>
                        </div>
                      </form>
                    </Show>

                    <Show when={state.trialStep() === 'code'}>
                      <form
                        class="space-y-3 border-t border-border pt-3"
                        onSubmit={(e) => {
                          e.preventDefault();
                          void state.handleConfirmTrialCode();
                        }}
                      >
                        <div class={formField}>
                          <label for="companion-trial-code" class={labelClass()}>
                            Verification code
                          </label>
                          <input
                            ref={trialCodeInput}
                            id="companion-trial-code"
                            aria-invalid={state.trialError() ? 'true' : undefined}
                            aria-describedby={
                              state.trialError()
                                ? 'companion-trial-error companion-trial-code-help'
                                : 'companion-trial-code-help'
                            }
                            type="text"
                            inputmode="numeric"
                            autocomplete="one-time-code"
                            placeholder="123456"
                            class={controlClass()}
                            value={state.trialCode()}
                            disabled={state.trialSubmitting()}
                            onInput={(e) => state.setTrialCode(e.currentTarget.value)}
                          />
                          <p id="companion-trial-code-help" class={formHelpText}>
                            Enter the 6-digit code sent to {state.trialEmail().trim()}.
                          </p>
                        </div>
                        <div class="flex flex-wrap items-center gap-2">
                          <Button
                            type="submit"
                            variant="primary"
                            size="sm"
                            disabled={state.trialSubmitting()}
                          >
                            {state.trialSubmitting() ? 'Activating...' : 'Activate 14-day trial'}
                          </Button>
                          <Button
                            type="button"
                            variant="secondary"
                            size="sm"
                            disabled={state.trialSubmitting()}
                            onClick={() => void state.handleRequestTrialCode()}
                          >
                            Resend code
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            disabled={state.trialSubmitting()}
                            onClick={state.handleCancelTrialForm}
                          >
                            Cancel
                          </Button>
                        </div>
                      </form>
                    </Show>
                  </div>
                </Card>
              </Show>
            </div>
          }
        >
          <Show when={state.showCommercialPreview() && state.activeCompanionTrial()}>
            {(trial) => {
              const remainingLabel = () => {
                const days = trial().daysRemaining;
                if (days <= 0) return 'less than 1 day remaining';
                return days === 1 ? '1 day remaining' : `${days} days remaining`;
              };
              const planDest = () => getUpgradeActionDestination('relay');
              return (
                <InlineNotice
                  tone="info"
                  role="status"
                  actionHref={planDest().href || undefined}
                  actionLabel={planDest().href ? 'View plans' : undefined}
                >
                  Cloud Companion 14-day trial active ({remainingLabel()}). When the trial ends,
                  off-site watchdogs pause automatically and this instance reverts cleanly to
                  Community.
                </InlineNotice>
              );
            }}
          </Show>

          <Show when={!state.canManage()}>
            <InlineNotice tone="info" role="note">
              Cloud Companion settings are read-only for this account.
            </InlineNotice>
          </Show>

          <Show when={state.errorMessage()}>
            {(msg) => (
              <InlineNotice tone="danger" role="alert">
                {msg()}
              </InlineNotice>
            )}
          </Show>

          <Show when={state.noticeMessage()}>
            {(msg) => (
              <InlineNotice tone="success" role="status">
                {msg()}
              </InlineNotice>
            )}
          </Show>

          <Show
            when={state.state()}
            fallback={
              <Card padding="md">
                <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <p class="text-sm font-medium text-base-content">
                      Cloud Companion settings are currently unavailable
                    </p>
                    <p class="text-xs text-muted mt-0.5">
                      Retry loading your current configuration before making changes.
                    </p>
                  </div>
                  <Button variant="secondary" size="sm" onClick={() => void state.refresh()}>
                    Retry
                  </Button>
                </div>
              </Card>
            }
          >
            <Card padding="md">
              <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex items-center gap-3">
                  <StatusDot
                    variant={connectionDot().variant}
                    size="md"
                    pulse={connectionDot().pulse}
                  />
                  <div>
                    <p class="text-sm font-medium text-base-content">{connectionDot().label}</p>
                    <Show when={state.state()?.instance_id}>
                      <p class="text-xs text-muted mt-0.5">
                        Instance ID: <code>{state.state()!.instance_id}</code>
                      </p>
                    </Show>
                    <Show when={state.state()?.relay_status?.last_delivery_at}>
                      <p class="text-xs text-muted mt-0.5">
                        Last off-site delivery: {state.state()!.relay_status!.last_delivery_at}
                      </p>
                    </Show>
                    <Show when={state.state()?.relay_status?.last_delivery_error}>
                      <p class="text-xs text-red-600 dark:text-red-400 mt-0.5">
                        Last delivery error: {state.state()!.relay_status!.last_delivery_error}
                      </p>
                    </Show>
                    <Show when={state.state()?.last_tunnel_error}>
                      <p class="text-xs text-red-600 dark:text-red-400 mt-0.5">
                        Tunnel error: {state.state()!.last_tunnel_error}
                      </p>
                    </Show>
                  </div>
                </div>
                <Button variant="secondary" size="sm" onClick={() => void state.refresh()}>
                  Refresh status
                </Button>
              </div>
            </Card>

            <Card padding="md" class="space-y-4">
              <div>
                <h3 class="text-sm font-semibold text-base-content">Off-Site Dead-Man Watchdog</h3>
                <p class="text-xs text-muted mt-1">
                  Monitors your outbound relay tunnel from outside your network. If your home
                  server, ISP, or Pulse goes offline longer than the grace window, Pulse sends an
                  off-site outage alert and a recovery alert when it returns.
                </p>
              </div>

              <div class={formField}>
                <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <span class={labelClass()}>Enable off-site outage watchdog</span>
                    <p id="companion-watchdog-help" class={formHelpText}>
                      Requires an HTTPS webhook destination (Discord, ntfy, Slack, or generic JSON).
                    </p>
                  </div>
                  <Toggle
                    ariaLabel="Enable off-site outage watchdog"
                    ariaDescribedBy="companion-watchdog-help"
                    checked={state.watchdogEnabled()}
                    onChange={(e) => state.setWatchdogEnabled(e.currentTarget.checked)}
                    disabled={!state.canManage() || state.saving()}
                    containerClass="self-end sm:self-auto"
                  />
                </div>
              </div>

              <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <FormSelect
                  id="companion-grace-seconds"
                  label="Offline grace window"
                  value={String(state.graceSeconds())}
                  onChange={(e) => state.setGraceSeconds(Number(e.currentTarget.value))}
                  disabled={!state.canManage() || state.saving()}
                >
                  <For each={COMPANION_GRACE_OPTIONS}>
                    {(opt) => <option value={String(opt.seconds)}>{opt.label}</option>}
                  </For>
                </FormSelect>

                <FormSelect
                  id="companion-webhook-format"
                  label="Webhook payload format"
                  value={state.webhookFormat()}
                  onChange={(e) =>
                    state.setWebhookFormat(e.currentTarget.value as CompanionWebhookFormat)
                  }
                  disabled={!state.canManage() || state.saving()}
                >
                  <For each={COMPANION_WEBHOOK_FORMATS}>
                    {(fmt) => <option value={fmt.value}>{fmt.label}</option>}
                  </For>
                </FormSelect>
              </div>

              <div class={formField}>
                <label for="companion-instance-label" class={labelClass()}>
                  Instance label
                </label>
                <input
                  id="companion-instance-label"
                  type="text"
                  maxLength={80}
                  class={controlClass()}
                  value={state.instanceLabel()}
                  onInput={(e) => state.setInstanceLabel(e.currentTarget.value)}
                  placeholder="e.g. Homelab PVE or Office Cluster"
                  disabled={!state.canManage() || state.saving()}
                />
              </div>

              <div class={formField}>
                <label for="companion-webhook-url" class={labelClass()}>
                  Off-site HTTPS webhook URL
                </label>
                <input
                  ref={webhookUrlInput}
                  id="companion-webhook-url"
                  type="url"
                  aria-describedby={
                    state.state()?.webhook_configured ? 'companion-webhook-help' : undefined
                  }
                  class={controlClass()}
                  value={state.webhookUrlDraft()}
                  onInput={(e) => state.setWebhookUrlDraft(e.currentTarget.value)}
                  placeholder={
                    state.state()?.webhook_configured
                      ? `Saved webhook configured (${state.state()!.webhook_host || 'https'}). Enter a new URL to replace it.`
                      : 'https://ntfy.sh/your-topic or https://discord.com/api/webhooks/...'
                  }
                  disabled={!state.canManage() || state.saving()}
                />
                <Show when={state.state()?.webhook_configured}>
                  <p id="companion-webhook-help" class={formHelpText}>
                    Saved destination host: <code>{state.state()!.webhook_host}</code>. Stored URL
                    secrets are never returned to the browser.
                  </p>
                </Show>
              </div>

              <div class="flex flex-wrap items-center gap-2 pt-1">
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => void state.handleSave()}
                  disabled={!state.canManage() || state.saving()}
                >
                  {state.saving() ? 'Saving...' : 'Save Cloud Companion settings'}
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => void state.handleSendTestAlert()}
                  disabled={
                    !state.canManage() ||
                    state.testingAlert() ||
                    !state.state()?.webhook_configured ||
                    !state.state()?.tunnel_connected
                  }
                  title={
                    !state.state()?.webhook_configured
                      ? 'Save an off-site HTTPS webhook URL before sending a test alert.'
                      : !state.state()?.tunnel_connected
                        ? 'Wait for the Cloud Companion relay tunnel to connect before sending a test alert.'
                        : undefined
                  }
                >
                  {state.testingAlert() ? 'Sending...' : 'Send off-site test alert'}
                </Button>
                <Show when={state.state()?.webhook_configured}>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void state.handleClearWebhook()}
                    disabled={!state.canManage() || state.saving()}
                  >
                    Remove saved webhook
                  </Button>
                </Show>
              </div>
            </Card>

            <Card padding="md" class="space-y-4">
              <div>
                <h3 class="text-sm font-semibold text-base-content">
                  Zero-Config Browser Remote Access
                </h3>
                <p class="text-xs text-muted mt-1">
                  Open your Pulse dashboard in any browser over the outbound relay tunnel without
                  port forwarding or VPN setup. Remote access requires both an active remote access
                  token and your normal Pulse login.
                </p>
              </div>

              <div class={formField}>
                <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <span class={labelClass()}>Allow authenticated browser remote access</span>
                    <p id="companion-remote-help" class={formHelpText}>
                      Save settings after changing this toggle before generating a remote link.
                    </p>
                  </div>
                  <Toggle
                    ariaLabel="Allow authenticated browser remote access"
                    ariaDescribedBy="companion-remote-help"
                    checked={state.browserRemoteEnabled()}
                    onChange={(e) => state.setBrowserRemoteEnabled(e.currentTarget.checked)}
                    disabled={!state.canManage() || state.saving()}
                    containerClass="self-end sm:self-auto"
                  />
                </div>
              </div>

              <div class="flex flex-wrap items-center gap-2">
                <Button
                  ref={generateLinkButton}
                  variant="secondary"
                  size="sm"
                  onClick={() => void state.handleCreateBrowserToken()}
                  disabled={
                    !state.canManage() ||
                    state.mintingToken() ||
                    !state.state()?.browser_remote_enabled
                  }
                  title={
                    !state.state()?.browser_remote_enabled
                      ? 'Enable and save browser remote access before generating a link.'
                      : undefined
                  }
                >
                  {state.mintingToken() ? 'Generating...' : 'Generate remote access link'}
                </Button>
                <Show when={state.state()?.browser_token_active}>
                  <Button
                    variant="danger"
                    size="sm"
                    onClick={() => void state.handleRevokeBrowserToken()}
                    disabled={!state.canManage() || state.revokingToken()}
                  >
                    {state.revokingToken() ? 'Revoking...' : 'Revoke active link'}
                  </Button>
                </Show>
              </div>

              <Show when={state.state()?.browser_token_active && !state.revealedToken()}>
                <p class="text-xs text-muted">
                  An active remote access link is configured. Generating a new link or revoking it
                  immediately ends existing remote browser sessions.
                </p>
              </Show>

              <Show when={state.revealedToken()}>
                {(minted) => (
                  <div class="rounded-md border border-border bg-surface-alt p-3 space-y-2">
                    <p class="text-xs font-medium text-base-content">
                      One-time remote access link (shown once)
                    </p>
                    <code class="block text-xs font-mono break-all select-all text-base-content">
                      {minted().remote_url || minted().token}
                    </code>
                    <div class="flex flex-wrap items-center gap-2">
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => void state.handleCopyRemoteLink()}
                      >
                        {state.copiedLink() ? 'Copied' : 'Copy link'}
                      </Button>
                      <span class="sr-only" role="status">
                        {state.copiedLink() ? 'Link copied.' : ''}
                      </span>
                      <Show when={minted().remote_url}>
                        <ExternalTextLink href={minted().remote_url!} variant="compactAction">
                          Open remote dashboard
                        </ExternalTextLink>
                      </Show>
                    </div>
                  </div>
                )}
              </Show>
            </Card>
          </Show>
        </Show>
      </Show>
    </SettingsPanel>
  );
};

export default CloudCompanionPanel;
