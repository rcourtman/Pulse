import { For, Show, createSignal, type JSX } from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import type { Resource, ResourceAgentMeta } from '@/types/resource';
import { CopyCommandBlock } from '@/components/Settings/CopyCommandBlock';
import { notificationStore } from '@/stores/notifications';
import { isFeatureAvailable } from '@/utils/featureReleases';

// A linked machine can appear on more than one resource. Count the reporting
// agent once and don't attribute permission to a conflicting identity.
export function aptAgents(resources: readonly Resource[]) {
  const agents = new Map<string, ResourceAgentMeta>();
  for (const { agent } of resources) {
    if (!agent?.agentId || agent.identityConflict) continue;
    // Settings lists a choice, so leave out systems that have none to make.
    if (agent.aptCheckState === 'unsupported' || agent.packageUpdates?.supported === false)
      continue;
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

export function canExplainApt(agent: ResourceAgentMeta) {
  return (
    !agent.stale &&
    agent.aptCheckState !== 'unsupported' &&
    (agent.packageUpdates?.supported || !!agent.aptCheckState)
  );
}

// The exact check, as in aptSimulateArgs in internal/hostagent.
const APT_CHECK = 'apt-get -s -o Debug::NoLocking=1 -o Dir::Bin::ischroot=/bin/false upgrade';

function GuideSection(props: {
  title: string;
  subtitle?: string;
  children: JSX.Element;
  expanded?: boolean;
  onToggle?: () => void;
}) {
  const [localOpen, setLocalOpen] = createSignal(false);
  const open = () => props.expanded ?? localOpen();
  return (
    <div class="min-w-0">
      <button
        type="button"
        class="flex min-h-11 w-full items-center gap-2 rounded-md px-3 py-2 text-left hover:bg-surface-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500"
        aria-expanded={open()}
        onClick={() => (props.onToggle ? props.onToggle() : setLocalOpen(!open()))}
      >
        <ChevronRight
          class="size-4 shrink-0 text-muted"
          classList={{ 'rotate-90': open() }}
          aria-hidden="true"
        />
        <span class="flex flex-wrap items-baseline gap-x-3">
          <span class="font-medium">{props.title}</span>
          <Show when={props.subtitle}>
            <span class="text-xs text-muted">{props.subtitle}</span>
          </Show>
        </span>
      </button>
      <Show when={open()}>
        <div class="space-y-2 px-3 pb-3 text-xs leading-5 [overflow-wrap:anywhere]">
          {props.children}
        </div>
      </Show>
    </div>
  );
}

export function AptPermission(props: { agents: ResourceAgentMeta[]; individual?: boolean }) {
  const upgraded = () =>
    props.agents.some((agent) => !agent.stale && agent.aptCheckState === 'disabled-after-upgrade');
  return (
    <div data-testid="apt-permission" class="rounded-lg border border-border bg-surface text-sm">
      <GuideSection
        title="Package update checks (APT)"
        subtitle={props.individual ? aptStatus(props.agents[0]) : 'Optional on each machine'}
      >
        <p class="text-muted">
          <Show when={upgraded()}>
            Older agents checked automatically. You can leave checks off after upgrading.{' '}
          </Show>
          When checks are off, the package count is unknown. Other monitoring continues.
        </p>
        <div class="grid items-start gap-3" classList={{ 'lg:grid-cols-2': !props.individual }}>
          <Show when={!props.individual}>
            <section aria-label="APT checks by agent" class="min-w-0">
              <dl class="max-h-56 divide-y divide-border overflow-y-auto pr-2">
                <For each={props.agents}>
                  {(agent) => (
                    <div class="flex flex-wrap justify-between gap-x-3 py-1.5">
                      <dt>{agent.hostname || agent.agentId}</dt>
                      <dd class="text-muted">{aptStatus(agent)}</dd>
                    </div>
                  )}
                </For>
              </dl>
            </section>
          </Show>
          <AptCheckInstructions />
        </div>
      </GuideSection>
    </div>
  );
}

// Sorts after the override.conf that `systemctl edit` writes, so the latest
// choice wins on machines set up with the older instructions.
const APT_CHOICE_FILE = '/etc/systemd/system/pulse-agent.service.d/zz-pulse-apt-checks.conf';

export function aptChecksCommand(enable: boolean): string {
  return [
    'mkdir -p /etc/systemd/system/pulse-agent.service.d',
    `printf '[Service]\\nEnvironment=PULSE_ENABLE_APT_UPDATE_CHECKS=${enable}\\n' > ${APT_CHOICE_FILE}`,
    'systemctl daemon-reload',
    'systemctl restart pulse-agent.service',
  ].join(' && ');
}

function LocalSteps(props: { enable: boolean; expanded: boolean; onToggle: () => void }) {
  return (
    <GuideSection
      expanded={props.expanded}
      onToggle={props.onToggle}
      title={props.enable ? 'How to turn checks on' : 'How to turn checks off'}
    >
      <p>
        Run this as root on each machine where you want checks {props.enable ? 'on' : 'off'}. It
        saves your choice and restarts the agent.
      </p>
      <Show when={props.enable}>
        <p>
          On a Proxmox node whose agent also has remote commands on, the agent then runs the same
          check inside every running Debian, Devuan and Ubuntu LXC container on that node. You can’t
          leave out single containers. With remote commands off, it checks only the node.
        </p>
      </Show>
      <CopyCommandBlock
        command={aptChecksCommand(props.enable)}
        codeClass="block whitespace-pre-wrap rounded bg-surface-alt p-2 pr-12 font-mono"
        onCopy={() => {
          notificationStore.success('Command copied to clipboard.');
        }}
      />
      <p class="text-muted">
        Without systemd, set{' '}
        <code>
          {/* Allow narrow dialogs to wrap at a field boundary without changing copied text. */}
          PULSE_ENABLE_APT_
          <wbr />
          UPDATE_CHECKS={props.enable ? 'true' : 'false'}
        </code>{' '}
        in <code>/etc/default/pulse-agent</code>, or with <code>export</code> in{' '}
        <code>/etc/conf.d/pulse-agent</code> on OpenRC, and restart the agent.
      </p>
      <p class="text-muted">
        An explicit denial takes precedence. Remove the systemd override before changing the agent’s
        service profile: <code>{APT_CHOICE_FILE}</code>.
      </p>
    </GuideSection>
  );
}

export function AptCheckInstructions() {
  // Keep opposing service overrides out of the same set of instructions.
  const [choice, setChoice] = createSignal<'on' | 'off'>();
  const toggle = (value: 'on' | 'off') =>
    setChoice((current) => (current === value ? undefined : value));
  return (
    <div class="min-w-0 divide-y divide-border rounded-md border border-border text-xs text-base-content">
      <GuideSection title="What the agent checks and shares">
        <p>
          The agent asks APT what it would upgrade, on the first report after startup and at most
          every 30 minutes after that: <code>{APT_CHECK}</code>. It reads local package lists
          without refreshing them, installing packages or restarting services.
        </p>
        <p>
          Pulse and any configured observers receive the update count, names and versions for up to
          200 packages, which of them are security updates, an inventory fingerprint, check time,
          error status and whether a restart is needed.
        </p>
        <p>
          Checks work with remote commands off. If they are on for this agent too, Pulse can also
          refresh the lists and install updates, but only when someone confirms it or a schedule you
          set up allows it. On a Proxmox node, both together also check and update its running
          Debian, Devuan and Ubuntu LXC containers, with commands run inside them.
        </p>
        <Show when={isFeatureAvailable('softwareUpdates')}>
          <p>
            It also reads the names, sizes and dates of the local package lists, and reports when
            they were refreshed or why that time is unknown.
          </p>
          <Show when={import.meta.env.DEV}>
            <p>Kernel inventory requires a separate opt-in on a development agent.</p>
          </Show>
        </Show>
      </GuideSection>
      <LocalSteps enable expanded={choice() === 'on'} onToggle={() => toggle('on')} />
      <LocalSteps enable={false} expanded={choice() === 'off'} onToggle={() => toggle('off')} />
    </div>
  );
}
