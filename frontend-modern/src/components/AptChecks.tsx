import { For, Show, createMemo, createSignal, type JSX } from 'solid-js';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import type { Resource, ResourceAgentMeta } from '@/types/resource';
import { getOrgID } from '@/utils/apiClient';
import { InlineNotice } from './shared/InlineNotice';
import ChevronDown from 'lucide-solid/icons/chevron-down';
import PackageIcon from 'lucide-solid/icons/package';
import InfoIcon from 'lucide-solid/icons/info';
import { StatusDot } from './shared/StatusDot';
import { buildInfrastructureWorkspacePath } from './Settings/infrastructureWorkspaceModel';

// A linked machine can appear on more than one resource. Count the reporting
// agent once and don't attribute permission to a conflicting identity.
export function aptAgents(resources: readonly Resource[]) {
  const agents = new Map<string, ResourceAgentMeta>();
  for (const { agent } of resources) {
    if (!agent?.agentId || agent.identityConflict) continue;
    const key = 'agent:' + agent.agentId;
    if (!agents.has(key) || agents.get(key)?.stale) agents.set(key, agent);
  }
  return agents;
}

export function aptStatus(agent: ResourceAgentMeta): string {
  const report = agent.packageUpdates;
  if (agent.stale) return 'Agent stopped reporting';
  if (agent.aptCheckState === 'disabled-after-upgrade') return 'Off after upgrade';
  if (agent.aptCheckState === 'disabled') return 'Off';
  if (agent.aptCheckState === 'unsupported' || report?.supported === false) return 'Unsupported';
  if (report?.error) return 'Check failed';
  if (!report?.checkedAt || !(Date.parse(report.checkedAt) > 0)) {
    return agent.aptCheckState === 'enabled' ? 'Waiting for a report' : 'No report';
  }
  return agent.aptCheckState === 'enabled' ? 'On' : 'Automatic on older agent';
}

const offAfterUpgrade = (agent: ResourceAgentMeta) =>
  agent.aptCheckState === 'disabled-after-upgrade' && !agent.stale;

export function AptUpgradeNotice(props: { resources: readonly Resource[]; username?: string }) {
  const [dismissed, setDismissed] = createSignal<string>();
  const key = createMemo(
    () => 'pulse:apt-opt-in:v1:' + JSON.stringify([getOrgID(), props.username]),
  );
  const hidden = createMemo(() => {
    if (dismissed() === key()) return true;
    try {
      return localStorage.getItem(key()) === 'true';
    } catch {
      return false;
    }
  });
  const count = createMemo(() => {
    if (hidden()) return 0;
    let upgraded = 0;
    for (const agent of aptAgents(props.resources).values()) {
      if (offAfterUpgrade(agent)) upgraded++;
    }
    return upgraded;
  });
  const canOpenInfrastructure = createMemo(
    () => !presentationPolicyIsReadOnly() && sessionCanReadInfrastructureSettings(),
  );
  function dismiss() {
    setDismissed(key());
    try {
      localStorage.setItem(key(), 'true');
    } catch {
      /* Dismiss for this session. */
    }
  }
  return (
    <Show when={count() > 0}>
      <InlineNotice
        role="status"
        tone="info"
        layout="banner"
        icon={<InfoIcon />}
        onDismiss={dismiss}
        dismissLabel="Dismiss package check notice"
      >
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
          <div>
            Package checks are off on{' '}
            <strong>
              {count()} {count() === 1 ? 'machine' : 'machines'}
            </strong>
            . After this upgrade, Pulse needs permission to show available updates.
          </div>
          <Show
            when={canOpenInfrastructure()}
            fallback={<span>Ask your administrator if you need update counts.</span>}
          >
            <a
              class="inline-flex min-h-11 items-center font-medium underline underline-offset-2 sm:min-h-0"
              href={buildInfrastructureWorkspacePath() + '#apt-checks'}
            >
              View machines and setup
            </a>
          </Show>
        </div>
      </InlineNotice>
    </Show>
  );
}

function AgentChecks(props: { agents: ResourceAgentMeta[] }) {
  return (
    <section aria-label="APT checks by agent" class="min-w-0">
      <h3 class="mb-1 text-xs font-medium text-muted">Agents ({props.agents.length})</h3>
      <dl
        tabindex="0"
        aria-label="Agent status"
        class="max-h-56 overflow-y-auto divide-y divide-border pr-2 focus-visible:outline-offset-2"
      >
        <For each={props.agents}>
          {(agent) => {
            const state = () => aptStatus(agent);
            return (
              <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2">
                <dt class="min-w-0 font-medium [overflow-wrap:anywhere]">
                  {agent.hostname || agent.agentId}
                </dt>
                <dd class="flex items-center gap-2 text-xs text-muted">
                  <StatusDot
                    size="sm"
                    variant={
                      offAfterUpgrade(agent)
                        ? 'warning'
                        : state() === 'Check failed'
                          ? 'danger'
                          : state() === 'On'
                            ? 'success'
                            : 'muted'
                    }
                  />
                  {state()}
                </dd>
              </div>
            );
          }}
        </For>
      </dl>
    </section>
  );
}

const disclosureClass =
  'flex min-h-11 cursor-pointer list-none items-center justify-between gap-3 rounded-md px-3 py-2 text-sm font-medium hover:bg-surface-hover focus-visible:outline-offset-2 [&::-webkit-details-marker]:hidden [&>svg:last-child]:shrink-0';
const codeClass =
  'block select-all rounded-md border border-border bg-surface-alt px-2.5 py-2 font-mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]';

function CheckInstructions(props: { children?: JSX.Element }) {
  return (
    <div class="min-w-0 space-y-3">
      <p class="max-w-prose text-muted">
        Older agents checked automatically. Checks now need your permission because they send
        package names and versions to Pulse and any configured observers. Checks never install
        updates.
      </p>
      <p class="max-w-prose text-muted">
        You can leave checks off. The agent won’t report an update count. Other monitoring
        continues.
      </p>
      <div class="max-w-3xl divide-y divide-border rounded-lg border border-border">
        <details class="group/setup">
          <summary class={disclosureClass}>
            How to turn checks on or off
            <ChevronDown aria-hidden="true" class="size-4 text-muted group-open/setup:rotate-180" />
          </summary>
          <div class="space-y-3 px-3 pb-3 pt-2">
            <p>
              On Debian or Ubuntu, set one value in the agent’s service environment on the machine,
              then restart the agent.
            </p>
            <div class="space-y-1.5">
              <code class={codeClass}>PULSE_ENABLE_APT_UPDATE_CHECKS=true</code>
              <code class={codeClass}>PULSE_ENABLE_APT_UPDATE_CHECKS=false</code>
              <p class="text-xs text-muted">
                Use true to allow checks or false to stop them. An explicit denial takes precedence.
              </p>
            </div>
            <h4 class="font-medium">Example for systemd</h4>
            <ol class="list-decimal space-y-3 pl-5 marker:text-muted">
              <li>
                Open the service override.
                <code class={codeClass}>sudo systemctl edit pulse-agent.service</code>
              </li>
              <li>
                Add these lines. To stop checks, replace true with false.
                <code class={codeClass}>
                  {'[Service]\nEnvironment=PULSE_ENABLE_APT_UPDATE_CHECKS=true'}
                </code>
              </li>
              <li>
                Save and restart the agent.
                <code class={codeClass}>sudo systemctl restart pulse-agent.service</code>
              </li>
            </ol>
            <p class="text-xs text-muted">
              Remote commands can stay off. Remove the systemd override before changing the agent’s
              service profile.
            </p>
          </div>
        </details>
        <details class="group/privacy">
          <summary class={disclosureClass}>
            What runs and what gets shared
            <ChevronDown
              aria-hidden="true"
              class="size-4 text-muted group-open/privacy:rotate-180"
            />
          </summary>
          <div class="max-w-prose space-y-2 px-3 pb-3 pt-2">
            <p>
              The agent runs a local APT simulation on its first report after startup, then at most
              every 30 minutes.
            </p>
            <code class={codeClass}>apt-get -s -o Debug::NoLocking=1 upgrade</code>
            <p>It doesn’t refresh package lists, install packages or restart services.</p>
            <p>
              Pulse and configured observers receive the update count, check time, error status,
              restart requirement and an inventory fingerprint. The report includes names, installed
              versions and available versions for up to 200 pending packages.
            </p>
            {props.children}
          </div>
        </details>
      </div>
    </div>
  );
}

export function AptPermission(props: { agents?: ResourceAgentMeta[]; children?: JSX.Element }) {
  const upgraded = createMemo(() => props.agents?.filter(offAfterUpgrade).length ?? 0);
  return (
    <details
      data-testid="apt-permission"
      class="@container group/apt rounded-lg border border-border bg-surface text-sm"
      ref={(panel) => {
        if (props.agents && window.location.hash === '#apt-checks') panel.open = true;
      }}
    >
      <summary class={`${disclosureClass} px-4 py-3`}>
        <PackageIcon aria-hidden="true" class="size-4 shrink-0 text-muted" />
        <span class="flex flex-1 flex-wrap items-center gap-x-3 gap-y-1">
          <span class="font-semibold">Package update checks (APT)</span>
          <Show
            when={upgraded()}
            fallback={<span class="text-xs font-normal text-muted">Managed on each machine</span>}
          >
            <span class="inline-flex items-center gap-1.5 text-xs">
              <StatusDot variant="warning" size="sm" />
              {upgraded()} off after upgrade
            </span>
          </Show>
        </span>
        <ChevronDown aria-hidden="true" class="size-4 text-muted group-open/apt:rotate-180" />
      </summary>
      <div
        id={props.agents ? 'apt-checks' : undefined}
        class="grid min-w-0 scroll-mt-28 gap-5 border-t border-border p-4 [overflow-wrap:anywhere]"
        classList={{ '@3xl:grid-cols-2': !!props.agents }}
      >
        <Show when={props.agents}>{(agents) => <AgentChecks agents={agents()} />}</Show>
        <CheckInstructions>{props.children}</CheckInstructions>
      </div>
    </details>
  );
}
