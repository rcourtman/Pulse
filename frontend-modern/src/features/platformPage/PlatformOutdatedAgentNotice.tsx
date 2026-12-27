import { Show, createMemo } from 'solid-js';
import { ArrowRight } from 'lucide-solid';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import type { OutdatedAgentHost } from './agentVersion';

type PlatformOutdatedAgentNoticeProps = {
  // Resources on this page whose agent is behind the server version.
  hosts: OutdatedAgentHost[];
  // The version users should update to (the server's version). Optional: the
  // notice still reads sensibly without it.
  targetVersion?: string;
  // What the update unlocks, e.g. "images, networks, and storage".
  // Default copy phrases this as missing data; latest-detail copy phrases it as
  // newer agent-contributed detail for hybrid platform pages.
  missingLabel: string;
  copyVariant?: 'missing-data' | 'latest-detail';
  actionHref?: string;
  actionLabel?: string;
  subjectSingular?: string;
  subjectPlural?: string;
};

// Inline, self-explaining notice shown on a platform page when one or more of
// its resources run an agent too old to report part of the page's inventory. It
// is rendered only when there is an actually-outdated resource, so the page
// stays clean in the healthy case. This is the breadcrumb that distinguishes a
// genuinely-empty detail tab from one hidden by a stale agent.
//
// It is maintenance, not an incident, so it is one quiet line in the info tone.
// Opening it says what an update brings, names the hosts and links the commands.
export function PlatformOutdatedAgentNotice(props: PlatformOutdatedAgentNoticeProps) {
  const count = createMemo(() => props.hosts.length);
  const names = createMemo(() => props.hosts.map((host) => host.name).join(', '));
  const actionLabel = createMemo(() => props.actionLabel || 'Open Infrastructure settings');
  const subjectSingular = createMemo(() => props.subjectSingular || 'host');
  const subjectPlural = createMemo(() => props.subjectPlural || 'hosts');
  const visible = createMemo(() => count() > 0 && !presentationPolicyIsReadOnly());

  const headline = createMemo(() =>
    count() === 1
      ? `${props.hosts[0].name} runs an older Pulse agent (${props.hosts[0].version}).`
      : `${count()} ${subjectPlural()} run an older Pulse agent.`,
  );
  const consequence = createMemo(() => {
    const one = count() === 1;
    if ((props.copyVariant || 'missing-data') === 'latest-detail') {
      const target = props.targetVersion ? ` to ${props.targetVersion}` : '';
      return `Update ${one ? 'it' : 'them'}${target} for the latest ${props.missingLabel}.`;
    }
    return `Missing until ${one ? `this ${subjectSingular()} is` : 'they are'} updated: ${props.missingLabel}.`;
  });

  return (
    <Show when={visible()}>
      <DisclosureNotice
        data-testid="platform-outdated-agent-notice"
        tone="info"
        headline={<span role="status">{headline()}</span>}
      >
        <p>{consequence()}</p>
        <Show when={count() > 1}>
          <p class="mt-1 wrap-break-word">Affected: {names()}.</p>
        </Show>
        <Show when={sessionCanReadInfrastructureSettings() ? props.actionHref : undefined}>
          {(href) => (
            <a
              href={href()}
              class="inline-flex min-h-11 items-center gap-1 font-semibold underline-offset-2 hover:underline sm:min-h-7"
            >
              {actionLabel()}
              <ArrowRight aria-hidden="true" class="h-3.5 w-3.5" />
            </a>
          )}
        </Show>
      </DisclosureNotice>
    </Show>
  );
}

export default PlatformOutdatedAgentNotice;
