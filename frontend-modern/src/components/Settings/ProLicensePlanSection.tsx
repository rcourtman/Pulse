import { Component, For, Show } from 'solid-js';
import CheckIcon from 'lucide-solid/icons/check';
import RefreshCw from 'lucide-solid/icons/refresh-cw';
import type { DockerUpdateCommands, ProRuntimeSwitch, UpdateStatus } from '@/api/updates';
import { Button, ButtonLink } from '@/components/shared/Button';
import { InlineNotice, type InlineNoticeTone } from '@/components/shared/InlineNotice';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { CopyCommandBlock } from '@/components/Settings/CopyCommandBlock';
import {
  getBrokerRegistryLoginPrompt,
  getDockerImageEnvLine,
} from '@/components/Settings/updatesSettingsModel';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { isHostedModeEnabled } from '@/stores/license';
import { licenseEntitlementsLoadError } from '@/stores/licenseEntitlements';
import {
  formatPaymentGraceEnd,
  getLicenseStatusLoadingState,
  getNoActiveSelfHostedActivationState,
  PULSE_PRO_MANAGE_BILLING_URL,
  PULSE_PRO_RETRIEVE_LICENSE_URL,
  type SelfHostedPatrolControlActionIntent,
  type SelfHostedPlanComparisonCardPresentation,
} from '@/utils/licensePresentation';
import { isExternalUpgradeHref, type UpgradeDestination } from '@/utils/upgradeNavigation';
import { rememberPlanTask } from '@/utils/pricingHandoff';
import { focusLicenseKey } from './SelfHostedCommercialRecoverySection';
import { SELF_HOSTED_PRO_BILLING_PRESENTATION } from './selfHostedBillingPresentation';
import { CommercialStatGrid } from './CommercialBillingSections';

interface Notice {
  title: string;
  body: string;
  tone: string;
}

interface ActionNotice extends Notice {
  actionLabel: string;
  actionDestination: UpgradeDestination;
}

interface ProRuntimeSwitchState {
  info: ProRuntimeSwitch | null;
  loading: boolean;
  loadError: string | null;
  switching: boolean;
  status: UpdateStatus | null;
  error: string | null;
  onRefresh: () => void;
  onSwitch: () => void;
}

interface ProLicensePlanSectionProps {
  activationSuccessSummary: {
    title: string;
    body: string;
    tone: string;
    highlightsLabel: string;
    highlights: string[];
    actionLabel?: string;
    actionUrl?: string;
    actionIntent?: SelfHostedPatrolControlActionIntent | 'return_to_task';
  } | null;
  commercialMigrationNotice: Notice | null;
  commercialPlanModel: {
    summary: Array<{ label: string; value: string | number }>;
    details: Array<{ label: string; value: string | number }>;
  };
  currentPlanSummary: {
    title: string;
    body: string;
    badgeClass: string;
    statusLabel: string;
    unlockedFeaturesLabel: string;
    unlockedFeatures: string[];
    includedExtrasLabel?: string;
    includedExtras: string[];
    supplementalBadges: string[];
    supplementalSummary?: string;
    privateRuntimeAction?: {
      actionLabel: string;
      actionUrl: string;
    };
    patrolControlAction?: {
      actionLabel: string;
      actionUrl: string;
      actionIntent: SelfHostedPatrolControlActionIntent;
    };
  };
  entitlements: {
    in_grace_period?: boolean;
    grace_period_end?: string | null;
    payment_failed?: boolean;
  } | null;
  grandfatheredPriceNotice: Notice | null;
  hasLicenseDetails: boolean;
  loading: boolean;
  onReload: () => void;
  onCheckoutStart?: () => void;
  planComparisonSummary: {
    cards: SelfHostedPlanComparisonCardPresentation[];
    action: {
      label: string;
      destination: UpgradeDestination;
    } | null;
  };
  planSelectionPrompt: ActionNotice | null;
  planStatus: {
    title: string;
    body: string;
    items: Array<{
      label: string;
      statusLabel: string;
      state: 'active' | 'partial' | 'missing';
      detail: string;
    }>;
  } | null;
  purchaseActivationNotice: Notice | null;
  purchaseActivationAction: {
    label: string;
    destination: UpgradeDestination;
  } | null;
  proRuntimeSwitchState?: ProRuntimeSwitchState;
}

const formatDate = (value?: string | null) => {
  if (!value) return 'Not available';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString();
};

const commercialMigrationNoticeTone = (notice: Notice): InlineNoticeTone =>
  notice.tone.includes('red-') ? 'danger' : 'warning';

const statusStateClass = (state: 'active' | 'partial' | 'missing') => {
  switch (state) {
    case 'active':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-200';
    case 'partial':
      return 'bg-amber-100 text-amber-700 dark:bg-amber-900/25 dark:text-amber-200';
    case 'missing':
      return 'bg-red-100 text-red-700 dark:bg-red-900/25 dark:text-red-200';
  }
};

const formatProRuntimeVersion = (version?: string) => {
  const trimmed = (version || '').trim();
  if (!trimmed) return '';
  return trimmed.startsWith('v') ? trimmed : `v${trimmed}`;
};

const getProRuntimeSwitchRefusalCopy = (info: ProRuntimeSwitch): string => {
  const targetVersion = formatProRuntimeVersion(info.version);
  switch (info.reason) {
    case 'older_release':
      return targetVersion
        ? `The published Pulse Pro runtime (${targetVersion}) is older than this install (${formatProRuntimeVersion(info.currentVersion)}). Wait for the next Pulse Pro release so switching does not downgrade this server.`
        : 'The published Pulse Pro runtime is older than this install. Wait for the next Pulse Pro release so switching does not downgrade this server.';
    case 'prerelease_only':
      return targetVersion
        ? `Only preview build ${targetVersion} is published for Pulse Pro right now, and this install follows the stable channel.`
        : 'Only a preview Pulse Pro build is published right now, and this install follows the stable channel.';
    case 'source_build':
      return 'This install was built from source and cannot be switched automatically. Install the private Pulse Pro release from downloads instead.';
    case 'unsupported_deployment':
      return 'Automatic runtime switching is only supported on systemd, Proxmox VE LXC, and Docker installs. Use Pulse Pro downloads to install the private runtime manually.';
    case 'not_eligible':
      return 'The license server did not grant Pulse Pro runtime downloads for this activation. Confirm your subscription is active or open Pulse Pro downloads.';
    case 'unavailable':
      return 'Could not reach the Pulse Pro download service right now. Try checking again in a moment or open Pulse Pro downloads.';
    default:
      return 'Install the private Pulse Pro runtime from downloads to unlock Pro-only features on this server.';
  }
};

interface DockerSwitchStep {
  id: string;
  title: string;
  lead?: string;
  command?: string;
  note?: string;
}

// A community container has never signed in to the Pulse Pro registry, so the
// pull is refused until it does: sign-in is a step here, not a fallback. The
// broker's pull and recreate commands set PULSE_IMAGE for one command only, so
// the image is also saved in .env or the next plain `docker compose up -d`
// would put the container back on the community image.
const getDockerSwitchSteps = (docker: DockerUpdateCommands): DockerSwitchStep[] => {
  const loginPrompt = getBrokerRegistryLoginPrompt(docker);
  const envLine = getDockerImageEnvLine(docker);
  return [
    loginPrompt
      ? {
          id: 'login',
          title: 'Sign in to the Pulse Pro registry',
          command: loginPrompt,
          note: 'Enter your activation key at Docker’s hidden Password prompt.',
        }
      : {
          id: 'login',
          title: 'Sign in to the Pulse Pro registry',
          note: 'Use the sign-in command on the Pulse Pro downloads page. The pull is refused until you have signed in.',
        },
    ...(envLine
      ? [
          {
            id: 'env',
            title: 'Save the Pulse Pro image in .env',
            lead: 'Put this line in the .env file beside your compose file, replacing any PULSE_IMAGE line already there.',
            command: envLine,
            note: 'Without it, a later plain docker compose up -d puts this container back on the community image. If your compose file has a fixed image: line, set that line to this image instead.',
          },
        ]
      : []),
    {
      id: 'pull',
      title: 'Pull the Pulse Pro image',
      command: docker.composePullCommand,
    },
    {
      id: 'up',
      title: 'Recreate the container on the Pulse Pro image',
      command: docker.composeUpCommand,
    },
  ];
};

const clampProgress = (progress?: number): number => {
  if (typeof progress !== 'number' || Number.isNaN(progress)) return 0;
  return Math.max(0, Math.min(100, Math.round(progress)));
};

export const ProLicensePlanSection: Component<ProLicensePlanSectionProps> = (props) => {
  const getCurrentPlanPatrolControlAction = () => {
    const action = props.currentPlanSummary.patrolControlAction;
    if (!action) {
      return null;
    }
    if (
      props.activationSuccessSummary?.actionIntent === 'return_to_task' ||
      props.activationSuccessSummary?.actionIntent === action.actionIntent
    ) {
      return null;
    }
    return action;
  };
  const getPlanStatusSummary = () => {
    const status = props.planStatus;
    if (!status) {
      return '';
    }
    const attentionCount = status.items.filter((item) => item.state !== 'active').length;
    if (attentionCount > 0) {
      return attentionCount === 1
        ? '1 item needs attention'
        : `${attentionCount} items need attention`;
    }
    return status.items.length === 1 ? '1 item ready' : `${status.items.length} items ready`;
  };

  return (
    <>
      <Show when={props.activationSuccessSummary}>
        {(summary) => (
          <div
            role="status"
            aria-live="polite"
            tabIndex={-1}
            ref={(element) =>
              queueMicrotask(() => {
                if (!element.isConnected) return;
                element.focus({ preventScroll: true });
                element.scrollIntoView?.({ block: 'start' });
              })
            }
            class={`mb-4 scroll-mt-16 rounded-md border p-3 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 ${summary().tone}`}
          >
            <p class="font-medium">{summary().title}</p>
            <p class="mt-1 text-xs opacity-90">{summary().body}</p>
            <Show
              when={(() => {
                const actionUrl = summary().actionUrl;
                const actionLabel = summary().actionLabel;
                return actionUrl && actionLabel ? { href: actionUrl, label: actionLabel } : null;
              })()}
            >
              {(action) => (
                <ButtonLink
                  href={action().href}
                  onClick={() => {
                    if (summary().actionIntent === 'return_to_task') rememberPlanTask(null);
                  }}
                  target={isExternalUpgradeHref(action().href) ? '_blank' : undefined}
                  variant="outline"
                  size="settingsActionXs"
                  class="mt-3 gap-1"
                >
                  {action().label}
                </ButtonLink>
              )}
            </Show>
            <Show when={summary().highlights.length > 0}>
              <div class="mt-3">
                <p class="text-[11px] uppercase tracking-wide opacity-80">
                  {summary().highlightsLabel}
                </p>
                <ul class="mt-2 grid gap-2 sm:grid-cols-2">
                  <For each={summary().highlights}>
                    {(feature) => (
                      <li class="text-xs flex items-center gap-2">
                        <span class="w-1.5 h-1.5 rounded-full bg-current"></span>
                        {feature}
                      </li>
                    )}
                  </For>
                </ul>
              </div>
            </Show>
          </div>
        )}
      </Show>
      <Show when={props.purchaseActivationNotice}>
        {(notice) => (
          <div class={`mb-4 rounded-md border p-3 text-sm ${notice().tone}`}>
            <p class="font-medium">{notice().title}</p>
            <p class="mt-1 text-xs opacity-90">{notice().body}</p>
            <Show when={props.purchaseActivationAction}>
              {(action) => (
                <UpgradeButtonLink
                  variant="outline"
                  size="settingsActionXs"
                  class="mt-3 gap-1"
                  destination={action().destination}
                  onClick={(event) => {
                    if (action().destination.hardNavigation) {
                      props.onCheckoutStart?.();
                      return;
                    }
                    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
                    // An interrupted return already owns this recovery URL.
                    // Do not scroll back to the top after focusing its field.
                    if (event.currentTarget.href === window.location.href) event.preventDefault();
                    focusLicenseKey();
                  }}
                >
                  {action().label}
                </UpgradeButtonLink>
              )}
            </Show>
          </div>
        )}
      </Show>
      <Show when={props.planSelectionPrompt}>
        {(prompt) => (
          <div class={`mb-4 rounded-md border p-3 text-sm ${prompt().tone}`}>
            <p class="font-medium">{prompt().title}</p>
            <p class="mt-1 text-xs opacity-90">{prompt().body}</p>
            <Show when={props.planComparisonSummary.cards[0]?.runtimeNote}>
              {(note) => <p class="mt-2 text-sm">{note()}</p>}
            </Show>
            <UpgradeButtonLink
              variant="outline"
              size="settingsActionXs"
              class="mt-3 gap-1"
              destination={prompt().actionDestination}
              onClick={props.onCheckoutStart}
            >
              {prompt().actionLabel}
            </UpgradeButtonLink>
          </div>
        )}
      </Show>
      {/* A plan that could not be read falls back to Community. Naming it, or
          offering an upgrade, would be wrong for someone who pays. */}
      <Show when={licenseEntitlementsLoadError()}>
        <div
          role="alert"
          class="mb-4 rounded-md border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800 dark:border-amber-800 dark:bg-amber-900/25 dark:text-amber-200"
        >
          <p class="font-medium">Pulse could not load your plan</p>
          <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">
            Your plan has not changed. Paid features may be missing here until it loads.
          </p>
          <div class="mt-2 flex flex-wrap items-center gap-3">
            <Button
              type="button"
              variant="warning"
              size="settingsActionXs"
              class="gap-2"
              disabled={props.loading}
              onClick={props.onReload}
            >
              <RefreshCw class={`w-3 h-3 ${props.loading ? 'animate-spin' : ''}`} />
              Try again
            </Button>
            <Show when={!isHostedModeEnabled()}>
              <ExternalTextLink href={PULSE_PRO_MANAGE_BILLING_URL} variant="inlineInherit">
                {SELF_HOSTED_PRO_BILLING_PRESENTATION.manageSubscriptionActionLabel}
              </ExternalTextLink>
            </Show>
          </div>
        </div>
      </Show>
      <Show when={!licenseEntitlementsLoadError()}>
        <div class="mb-4 rounded-md border border-border bg-surface-alt p-4">
          <div class="flex flex-wrap items-center gap-2">
            <span
              class={`px-2 py-1 text-xs font-medium rounded-full ${props.currentPlanSummary.badgeClass}`}
            >
              {props.currentPlanSummary.statusLabel}
            </span>
            <For each={props.currentPlanSummary.supplementalBadges}>
              {(badge) => (
                <span class="px-2 py-1 text-xs font-medium rounded-full bg-surface text-base-content border border-border">
                  {badge}
                </span>
              )}
            </For>
            <Show when={props.entitlements?.in_grace_period}>
              <span class="text-xs text-amber-700 dark:text-amber-300">
                <Show
                  when={props.entitlements?.payment_failed}
                  fallback={<>Grace until {formatDate(props.entitlements?.grace_period_end)}</>}
                >
                  Last payment failed.{' '}
                  <Show
                    when={formatPaymentGraceEnd(props.entitlements?.grace_period_end)}
                    fallback="Pro switches off soon."
                  >
                    {(until) => <>Pro stays on until {until()}.</>}
                  </Show>{' '}
                  <ExternalTextLink
                    href={PULSE_PRO_MANAGE_BILLING_URL}
                    variant="inlineInherit"
                    class="font-semibold"
                  >
                    Update your payment method
                  </ExternalTextLink>
                </Show>
              </span>
            </Show>
          </div>
          <p class="mt-3 text-lg font-semibold text-base-content">
            {props.currentPlanSummary.title}
          </p>
          <p class="mt-1 text-sm text-muted">{props.currentPlanSummary.body}</p>
          <Show when={props.currentPlanSummary.supplementalSummary}>
            {(summary) => <p class="mt-2 text-xs text-muted">{summary()}</p>}
          </Show>
          {/* Always here, whatever this install reports: someone can be paying for a
            plan that is not activated on it. Hosted workspaces are billed in
            Pulse Account instead. */}
          <Show when={!isHostedModeEnabled()}>
            <p class="mt-2 text-xs text-muted" data-testid="manage-subscription">
              <Show when={!props.hasLicenseDetails}>
                {SELF_HOSTED_PRO_BILLING_PRESENTATION.manageSubscriptionBody}{' '}
              </Show>
              <ExternalTextLink href={PULSE_PRO_MANAGE_BILLING_URL}>
                {SELF_HOSTED_PRO_BILLING_PRESENTATION.manageSubscriptionActionLabel}
              </ExternalTextLink>
            </p>
          </Show>
          <Show when={props.currentPlanSummary.privateRuntimeAction}>
            {(action) => (
              <Show
                when={props.proRuntimeSwitchState}
                fallback={
                  <ButtonLink
                    href={action().actionUrl}
                    target="_blank"
                    variant="outline"
                    size="settingsActionXs"
                    class="mt-3 gap-1"
                  >
                    {action().actionLabel}
                  </ButtonLink>
                }
              >
                {(switchState) => (
                  <div
                    class="mt-4 rounded-md border border-border bg-surface p-4"
                    data-testid="pro-runtime-switch-card"
                  >
                    <Show
                      when={!switchState().loading}
                      fallback={
                        <div class="flex items-center gap-2 text-xs text-muted">
                          <RefreshCw class="h-3.5 w-3.5 animate-spin shrink-0" />
                          <span>Checking Pulse Pro runtime availability...</span>
                        </div>
                      }
                    >
                      <Show
                        when={switchState().info?.available && switchState().info?.installInPlace}
                      >
                        <div class="space-y-3">
                          <div class="flex flex-wrap items-center gap-2">
                            <p class="text-sm font-semibold text-base-content">
                              Switch this install to Pulse Pro
                            </p>
                            <Show when={formatProRuntimeVersion(switchState().info?.version)}>
                              {(versionLabel) => (
                                <span class="rounded-full border border-border bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-base-content">
                                  {versionLabel()}
                                </span>
                              )}
                            </Show>
                          </div>
                          <p class="text-xs text-muted">
                            Downloads the signed Pulse Pro binary, creates a rollback backup, and
                            restarts Pulse in place. Your monitoring data and configuration stay
                            intact.
                          </p>
                          <Show when={switchState().status}>
                            {(status) => (
                              <div
                                class="space-y-1.5 rounded-md border border-border bg-surface-alt p-3"
                                role="status"
                                aria-live="polite"
                              >
                                <div class="flex items-center justify-between gap-2 text-xs">
                                  <span class="font-medium text-base-content">
                                    {status().message || 'Switching to Pulse Pro...'}
                                  </span>
                                  <span class="tabular-nums text-muted">
                                    {clampProgress(status().progress)}%
                                  </span>
                                </div>
                                <div
                                  class="h-2 w-full overflow-hidden rounded-full bg-border"
                                  role="progressbar"
                                  aria-label="Pulse Pro runtime switch progress"
                                  aria-valuemin={0}
                                  aria-valuemax={100}
                                  aria-valuenow={clampProgress(status().progress)}
                                >
                                  <div
                                    class="h-full rounded-full bg-blue-600 transition-all duration-300 dark:bg-blue-500"
                                    style={{ width: `${clampProgress(status().progress)}%` }}
                                  />
                                </div>
                              </div>
                            )}
                          </Show>
                          <Show when={switchState().error}>
                            {(errorMessage) => (
                              <div
                                role="alert"
                                class="rounded-md border border-red-200 bg-red-50 p-3 text-xs text-red-800 dark:border-red-800 dark:bg-red-950/30 dark:text-red-200"
                              >
                                {errorMessage()}
                              </div>
                            )}
                          </Show>
                          <div class="flex flex-wrap items-center gap-2">
                            <Button
                              type="button"
                              variant="primary"
                              size="settingsActionXs"
                              disabled={switchState().switching}
                              onClick={() => switchState().onSwitch()}
                            >
                              {switchState().switching
                                ? 'Switching to Pulse Pro...'
                                : switchState().error
                                  ? 'Retry switch to Pulse Pro'
                                  : 'Switch to Pulse Pro'}
                            </Button>
                            <ButtonLink
                              href={action().actionUrl}
                              target="_blank"
                              variant="outline"
                              size="settingsActionXs"
                              class="gap-1"
                            >
                              {action().actionLabel}
                            </ButtonLink>
                          </div>
                        </div>
                      </Show>

                      <Show when={switchState().info?.available && switchState().info?.docker}>
                        {(docker) => (
                          <div class="space-y-3">
                            <div class="flex flex-wrap items-center gap-2">
                              <p class="text-sm font-semibold text-base-content">
                                Switch this container to Pulse Pro
                              </p>
                              <Show when={formatProRuntimeVersion(docker().version)}>
                                {(versionLabel) => (
                                  <span class="rounded-full border border-border bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-base-content">
                                    {versionLabel()}
                                  </span>
                                )}
                              </Show>
                            </div>
                            <p class="text-xs text-muted">
                              Docker containers cannot replace their own binary in place. Run these
                              steps on your Docker host, in the folder that holds your compose file.
                            </p>
                            <For each={getDockerSwitchSteps(docker())}>
                              {(step, index) => (
                                <div class="space-y-2" data-testid={`pro-docker-switch-${step.id}`}>
                                  <p class="text-xs font-medium text-base-content">
                                    {index() + 1}. {step.title}
                                  </p>
                                  <Show when={step.lead}>
                                    <p class="text-xs text-muted">{step.lead}</p>
                                  </Show>
                                  <Show when={step.command}>
                                    {(command) => (
                                      <CopyCommandBlock
                                        command={command()}
                                        codeClass="block rounded-md border border-border bg-page p-2.5 pr-14 font-mono text-xs text-base-content whitespace-pre-wrap break-all"
                                      />
                                    )}
                                  </Show>
                                  <Show when={step.note}>
                                    <p class="text-xs text-muted">
                                      {step.note}
                                      <Show when={step.id === 'login' && step.command}>
                                        {' '}
                                        Need a key?{' '}
                                        <ExternalTextLink href={PULSE_PRO_RETRIEVE_LICENSE_URL}>
                                          Get an activation key
                                        </ExternalTextLink>{' '}
                                        with your purchase email.
                                      </Show>
                                    </p>
                                  </Show>
                                </div>
                              )}
                            </For>
                            <p class="text-sm text-base-content">
                              After the container restarts, refresh Plans to check that Pulse Pro is
                              running.
                            </p>
                            <div class="flex flex-wrap items-center gap-2">
                              <Button
                                type="button"
                                variant="primary"
                                size="settingsActionXs"
                                disabled={props.loading}
                                onClick={props.onReload}
                              >
                                Refresh Plans
                              </Button>
                              <ButtonLink
                                href={action().actionUrl}
                                target="_blank"
                                variant="outline"
                                size="settingsActionXs"
                                class="gap-1"
                              >
                                {action().actionLabel}
                              </ButtonLink>
                            </div>
                          </div>
                        )}
                      </Show>

                      <Show
                        when={
                          !(
                            switchState().info?.available &&
                            (switchState().info?.installInPlace || switchState().info?.docker)
                          )
                        }
                      >
                        <div class="space-y-3">
                          <p class="text-xs text-muted">
                            {switchState().loadError
                              ? `Could not check automatic Pulse Pro runtime switching: ${switchState().loadError}`
                              : switchState().info
                                ? getProRuntimeSwitchRefusalCopy(switchState().info!)
                                : 'Install the private Pulse Pro runtime from downloads to unlock Pro-only features on this server.'}
                          </p>
                          <div class="flex flex-wrap items-center gap-2">
                            <Show
                              when={
                                Boolean(switchState().loadError) ||
                                switchState().info?.reason === 'unavailable'
                              }
                            >
                              <Button
                                type="button"
                                variant="outline"
                                size="settingsActionXs"
                                onClick={() => switchState().onRefresh()}
                              >
                                Check again
                              </Button>
                            </Show>
                            <ButtonLink
                              href={action().actionUrl}
                              target="_blank"
                              variant="outline"
                              size="settingsActionXs"
                              class="gap-1"
                            >
                              {action().actionLabel}
                            </ButtonLink>
                          </div>
                        </div>
                      </Show>
                    </Show>
                  </div>
                )}
              </Show>
            )}
          </Show>
          <Show when={getCurrentPlanPatrolControlAction()}>
            {(action) => (
              <ButtonLink
                href={action().actionUrl}
                target={isExternalUpgradeHref(action().actionUrl) ? '_blank' : undefined}
                variant="outline"
                size="settingsActionXs"
                class="mt-3 gap-1"
              >
                {action().actionLabel}
              </ButtonLink>
            )}
          </Show>
          <Show when={props.currentPlanSummary.unlockedFeatures.length > 0}>
            <div class="mt-4">
              <p class="text-xs uppercase tracking-wide text-muted mb-2">
                {props.currentPlanSummary.unlockedFeaturesLabel}
              </p>
              <ul class="grid gap-2 sm:grid-cols-2">
                <For each={props.currentPlanSummary.unlockedFeatures}>
                  {(feature) => (
                    <li class="text-sm text-base-content flex items-center gap-2">
                      <span class="w-1.5 h-1.5 rounded-full bg-emerald-400"></span>
                      {feature}
                    </li>
                  )}
                </For>
              </ul>
            </div>
          </Show>
          <Show when={props.currentPlanSummary.includedExtras.length > 0}>
            <div class="mt-4">
              <p class="text-xs uppercase tracking-wide text-muted mb-2">
                {props.currentPlanSummary.includedExtrasLabel || 'Included extras'}
              </p>
              <ul class="grid gap-2 sm:grid-cols-2">
                <For each={props.currentPlanSummary.includedExtras}>
                  {(feature) => (
                    <li class="text-sm text-base-content flex items-center gap-2">
                      <span class="w-1.5 h-1.5 rounded-full bg-blue-600 dark:bg-blue-400"></span>
                      {feature}
                    </li>
                  )}
                </For>
              </ul>
            </div>
          </Show>
        </div>
        <Show when={props.planStatus}>
          {(status) => (
            <details class="mb-4 rounded-md border border-border bg-surface p-4">
              <summary class="cursor-pointer text-sm font-medium text-base-content">
                <span>{status().title}</span>{' '}
                <span class="text-xs font-normal text-muted">({getPlanStatusSummary()})</span>
              </summary>
              <div class="mt-3">
                <p class="text-xs text-muted">{status().body}</p>
                <ul class="mt-4 grid gap-3">
                  <For each={status().items}>
                    {(item) => (
                      <li class="border-t border-border pt-3 first:border-t-0 first:pt-0">
                        <div class="flex flex-wrap items-center gap-2">
                          <p class="text-sm font-medium text-base-content">{item.label}</p>
                          <span
                            class={`rounded-full px-2 py-1 text-[11px] font-medium ${statusStateClass(
                              item.state,
                            )}`}
                          >
                            {item.statusLabel}
                          </span>
                        </div>
                        <p class="mt-1 text-xs text-muted">{item.detail}</p>
                      </li>
                    )}
                  </For>
                </ul>
              </div>
            </details>
          )}
        </Show>
        <Show when={props.planComparisonSummary.cards.length > 0}>
          <div class="mb-4 space-y-4">
            <p class="text-xs font-semibold uppercase tracking-wide text-blue-700 dark:text-blue-300">
              {SELF_HOSTED_PRO_BILLING_PRESENTATION.planComparisonSectionTitle}
            </p>
            <For each={props.planComparisonSummary.cards}>
              {(card) => (
                <section
                  class="overflow-hidden rounded-lg border border-blue-200 bg-surface dark:border-blue-900"
                  aria-label={`${card.title} plan`}
                >
                  <div class="flex flex-col gap-4 border-b border-blue-100 bg-blue-50 p-5 sm:flex-row sm:items-start sm:justify-between dark:border-blue-900 dark:bg-blue-950/30">
                    <div class="min-w-0">
                      <h3 class="text-lg font-semibold text-base-content">{card.title}</h3>
                      <p class="mt-1 text-sm text-muted">{card.tagline}</p>
                      <Show when={card.runtimeNote}>
                        <p
                          class="mt-3 text-sm text-base-content"
                          data-testid="plan-card-runtime-note"
                        >
                          {card.runtimeNote}
                        </p>
                      </Show>
                    </div>
                    <div class="flex shrink-0 flex-col gap-3 sm:items-end sm:text-right">
                      <div>
                        <p class="text-2xl font-semibold text-base-content">{card.price}</p>
                        <p class="text-xs text-muted">{card.priceNote}</p>
                      </div>
                      <Show when={props.planComparisonSummary.action}>
                        {(action) => (
                          <UpgradeButtonLink
                            variant="primary"
                            destination={action().destination}
                            onClick={props.onCheckoutStart}
                          >
                            {card.actionLabel ?? action().label}
                          </UpgradeButtonLink>
                        )}
                      </Show>
                    </div>
                  </div>
                  <div class="grid gap-5 p-5 sm:grid-cols-3">
                    <For each={card.groups}>
                      {(group) => (
                        <div class="min-w-0">
                          <p class="text-xs font-semibold uppercase tracking-wide text-muted">
                            {group.title}
                          </p>
                          <ul class="mt-2 space-y-2">
                            <For each={group.items}>
                              {(item) => (
                                <li class="flex gap-2 text-sm text-base-content">
                                  <CheckIcon
                                    class="mt-0.5 h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400"
                                    aria-hidden="true"
                                  />
                                  <span>{item}</span>
                                </li>
                              )}
                            </For>
                          </ul>
                        </div>
                      )}
                    </For>
                  </div>
                </section>
              )}
            </For>
          </div>
        </Show>
      </Show>
      <Show when={props.commercialMigrationNotice}>
        {(notice) => (
          <InlineNotice tone={commercialMigrationNoticeTone(notice())} class="mb-4">
            <p class="font-medium">{notice().title}</p>
            <p class="mt-1 text-xs">{notice().body}</p>
          </InlineNotice>
        )}
      </Show>
      <Show when={props.grandfatheredPriceNotice}>
        {(notice) => (
          <div class={`mb-4 rounded-md border p-3 text-sm ${notice().tone}`}>
            <p class="font-medium">{notice().title}</p>
            <p class="mt-1 text-xs opacity-90">{notice().body}</p>
          </div>
        )}
      </Show>
      <Show when={!licenseEntitlementsLoadError()}>
        <Show
          when={!props.loading}
          fallback={<p class="text-sm ">{getLicenseStatusLoadingState().text}</p>}
        >
          <Show
            when={props.hasLicenseDetails}
            fallback={
              <div class="text-sm text-muted">{getNoActiveSelfHostedActivationState().text}</div>
            }
          >
            <CommercialStatGrid items={props.commercialPlanModel.summary} />

            <div class="grid gap-4 sm:grid-cols-2">
              <For each={props.commercialPlanModel.details}>
                {(item) => (
                  <div>
                    <p class="text-xs uppercase tracking-wide text-muted">{item.label}</p>
                    <p class="text-sm font-medium text-base-content">{item.value}</p>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </Show>
      </Show>
    </>
  );
};
