import { For, Show, createMemo, createSignal, type JSX } from 'solid-js';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import type { Resource, ResourceAgentMeta } from '@/types/resource';
import { getOrgID } from '@/utils/apiClient';
import { InlineNotice } from './shared/InlineNotice';
import { TechnicalDetailsDisclosure } from './shared/TechnicalDetailsDisclosure';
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
      if (agent.aptCheckState === 'disabled-after-upgrade' && !agent.stale) upgraded++;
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
        tone="warning"
        layout="banner"
        actionHref={canOpenInfrastructure() ? buildInfrastructureWorkspacePath() : undefined}
        actionLabel={
          canOpenInfrastructure() ? 'See machines and how to turn checks back on' : undefined
        }
        onDismiss={dismiss}
        dismissLabel="Dismiss APT upgrade notice"
      >
        <strong>
          APT checks are off on {count()} upgraded {count() === 1 ? 'agent' : 'agents'}.
        </strong>{' '}
        Each machine now needs your permission to report package updates.
      </InlineNotice>
    </Show>
  );
}

export function AptPermission(props: { agents?: ResourceAgentMeta[]; children?: JSX.Element }) {
  return (
    <TechnicalDetailsDisclosure
      title="How to allow or stop APT checks"
      subtitle={props.agents ? 'View agent status and instructions' : 'Controlled on each machine'}
      dataTestId="apt-permission"
      class="rounded-lg border border-border bg-surface px-4 py-3"
    >
      <div class="max-w-3xl space-y-3 text-sm [overflow-wrap:anywhere]">
        <p>
          Older agents checked automatically. After an upgrade, APT checks stay off until you allow
          them on each machine. Off means the pending package count is unknown.
        </p>
        <Show when={props.agents}>
          {(agents) => (
            <section aria-label="APT checks by agent">
              <h3 class="font-medium">APT checks by agent</h3>
              <dl class="mt-1 max-h-48 overflow-y-auto divide-y divide-border">
                <For each={agents()}>
                  {(agent) => (
                    <div class="flex flex-wrap justify-between gap-x-4 py-1.5">
                      <dt>{agent.hostname || agent.agentId}</dt>
                      <dd>{aptStatus(agent)}</dd>
                    </div>
                  )}
                </For>
              </dl>
            </section>
          )}
        </Show>
        <AptCheckInstructions>{props.children}</AptCheckInstructions>
      </div>
    </TechnicalDetailsDisclosure>
  );
}

export function AptCheckInstructions(props: { children?: JSX.Element }) {
  return (
    <>
      <p>
        <strong>What runs</strong> <code>apt-get -s -o Debug::NoLocking=1 upgrade</code> on the
        first report after startup and at most every 30 minutes thereafter. This uses local package
        lists without refreshing them, installing packages or restarting services.
      </p>
      <p>
        <strong>What leaves the machine</strong> Pulse and any configured observers receive the
        update count, names and versions for up to 200 packages, an inventory fingerprint, check
        time, error status and whether a restart is needed.
      </p>
      {props.children}
      <div class="space-y-1">
        <p>Set one value in the agent’s service environment and restart the agent.</p>
        <p>
          <strong>Allow</strong> <code>PULSE_ENABLE_APT_UPDATE_CHECKS=true</code>
        </p>
        <p>
          <strong>Stop</strong> <code>PULSE_ENABLE_APT_UPDATE_CHECKS=false</code>
        </p>
        <p>
          For systemd, run <code>sudo systemctl edit pulse-agent.service</code> and add
        </p>
        <pre class="whitespace-pre-wrap rounded bg-surface-alt p-2">
          <code>{'[Service]\nEnvironment=PULSE_ENABLE_APT_UPDATE_CHECKS=true'}</code>
        </pre>
        <p>
          Save, then run <code>sudo systemctl restart pulse-agent.service</code>. To stop checks,
          set the value to <code>false</code> and restart again. An explicit denial takes
          precedence.
        </p>
        <p class="text-muted">
          Remote commands can stay off. Remove the systemd override before changing the agent’s
          service profile.
        </p>
      </div>
    </>
  );
}
