import { Show, createMemo } from 'solid-js';
import { ArrowRight } from 'lucide-solid';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';
import type { OutdatedSensorSetupNode } from './sensorSetup';

type PlatformOutdatedSensorSetupNoticeProps = {
  // Nodes whose SSH temperature setup predates the pulse-sensors wrapper.
  nodes: OutdatedSensorSetupNode[];
  actionHref?: string;
  actionLabel?: string;
};

// Leads with the label the nodes table shows so the user can match the row,
// then names the Proxmox node the setup script is re-run on when that label
// does not already contain it.
const formatNodeLabel = (node: OutdatedSensorSetupNode): string =>
  node.nodeName ? `${node.name} (${node.nodeName})` : node.name;

// Inline notice shown on the Proxmox page when a node's SSH temperature
// monitoring was set up by a pre-v6.0.0-rc.6 setup script. That setup locks
// the SSH key to `sensors -j`, so SATA/SAS disk temperatures silently never
// appear (only NVMe shows, via kernel hwmon). Rendered only when an affected
// node actually has SATA/SAS disks without temperatures, so the page stays
// clean in the healthy case. Sibling of PlatformOutdatedAgentNotice.
export function PlatformOutdatedSensorSetupNotice(props: PlatformOutdatedSensorSetupNoticeProps) {
  const count = createMemo(() => props.nodes.length);
  const names = createMemo(() => props.nodes.map(formatNodeLabel).join(', '));
  const actionLabel = createMemo(() => props.actionLabel || 'Open Infrastructure settings');
  const actionHref = createMemo(() =>
    !presentationPolicyIsReadOnly() && sessionCanReadInfrastructureSettings()
      ? props.actionHref
      : undefined,
  );

  const headline = createMemo(() =>
    count() === 1
      ? `${formatNodeLabel(props.nodes[0])} cannot read SATA/SAS disk temperatures.`
      : `${count()} nodes cannot read SATA/SAS disk temperatures.`,
  );

  return (
    <Show when={count() > 0}>
      <DisclosureNotice
        data-testid="platform-outdated-sensor-setup-notice"
        tone="warning"
        headline={<span role="status">{headline()}</span>}
      >
        <p>
          {count() === 1
            ? 'It uses an older temperature monitoring setup. Re-run the node setup script to upgrade it.'
            : 'They use an older temperature monitoring setup. Re-run the node setup script on each to upgrade them.'}
        </p>
        <Show when={count() > 1}>
          <p class="mt-1 wrap-break-word">Affected: {names()}.</p>
        </Show>
        <Show when={actionHref()}>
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

export default PlatformOutdatedSensorSetupNotice;
