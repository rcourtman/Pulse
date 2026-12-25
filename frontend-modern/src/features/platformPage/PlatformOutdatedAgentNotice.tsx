import { Show, createMemo, createSignal } from 'solid-js';
import { ArrowRight, Info } from 'lucide-solid';
import { InlineNotice } from '@/components/shared/InlineNotice';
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
// It is maintenance, not an incident, so it is one quiet line in the info tone
// rather than a multi-line warning above every tab: the affected names sit
// behind a toggle and the update action stays one click away.
export function PlatformOutdatedAgentNotice(props: PlatformOutdatedAgentNoticeProps) {
  const count = createMemo(() => props.hosts.length);
  const names = createMemo(() => props.hosts.map((host) => host.name).join(', '));
  const [showAllHosts, setShowAllHosts] = createSignal(false);
  const actionLabel = createMemo(() => props.actionLabel || 'Open Infrastructure settings');
  const subjectSingular = createMemo(() => props.subjectSingular || 'host');
  const subjectPlural = createMemo(() => props.subjectPlural || 'hosts');
  const visible = createMemo(() => count() > 0 && !presentationPolicyIsReadOnly());

  // The first part says what is wrong, the second what an update brings. A phone
  // shows the second with the names, so the notice does not push the page down.
  const message = createMemo((): [string, string] => {
    const target = props.targetVersion ? ` to ${props.targetVersion}` : '';
    const latest = (props.copyVariant || 'missing-data') === 'latest-detail';
    if (count() === 1) {
      const host = props.hosts[0];
      const lead = `${host.name} runs an older Pulse agent (${host.version})`;
      return latest
        ? [`${lead}.`, ` Update it${target} for the latest ${props.missingLabel}.`]
        : [`${lead}, so ${props.missingLabel} for this ${subjectSingular()} may be missing.`, ''];
    }
    const lead = `${count()} ${subjectPlural()} run an older Pulse agent`;
    return latest
      ? [`${lead}.`, ` Update them${target} for the latest ${props.missingLabel}.`]
      : [lead, `, so ${props.missingLabel} may be missing.`];
  });

  return (
    <Show when={visible()}>
      <InlineNotice
        role="status"
        data-testid="platform-outdated-agent-notice"
        tone="info"
        icon={<Info aria-hidden="true" />}
      >
        {/* CSS closes the first part where it was cut at its comma. */}
        <span
          class={
            message()[1].startsWith(',') && !showAllHosts()
              ? "max-sm:after:content-['.']"
              : undefined
          }
        >
          {message()[0]}
        </span>
        <Show when={message()[1]}>
          <span class={showAllHosts() ? undefined : 'max-sm:hidden'}>{message()[1]}</span>
        </Show>
        <Show when={count() > 1}>
          {' '}
          <button
            type="button"
            class="font-medium underline underline-offset-2 hover:no-underline focus-visible:rounded-xs focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2"
            aria-expanded={showAllHosts()}
            onClick={() => setShowAllHosts((current) => !current)}
          >
            {showAllHosts() ? 'Hide names' : `Which ${subjectPlural()}?`}
          </button>
        </Show>
        <Show when={sessionCanReadInfrastructureSettings() ? props.actionHref : undefined}>
          {(href) => (
            <>
              {' '}
              <a
                href={href()}
                class="inline-flex items-center gap-1 whitespace-nowrap font-semibold underline-offset-2 hover:underline"
              >
                {actionLabel()}
                <ArrowRight aria-hidden="true" class="h-3.5 w-3.5" />
              </a>
            </>
          )}
        </Show>
        <Show when={count() > 1 && showAllHosts()}>
          <p class="mt-1 wrap-break-word">Affected: {names()}.</p>
        </Show>
      </InlineNotice>
    </Show>
  );
}

export default PlatformOutdatedAgentNotice;
