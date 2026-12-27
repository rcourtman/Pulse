import { Component } from 'solid-js';
import type { Agent, Node } from '@/types/api';
import { InfoCardFrame, InfoCardKeyValueRow } from '@/components/shared/InfoCardFrame';
import { formatBytes } from '@/utils/format';

type HardwareCardProps = { variant: 'node'; node: Node } | { variant: 'agent'; agent: Agent };

// Both sources report logical CPUs (hardware threads), not physical cores:
// Proxmox nodes carry the node's maxcpu, and host agents and TrueNAS report
// their logical CPU count. The drawer Overview names the same value
// "N logical CPUs", so the Hardware card uses the same words.
const LOGICAL_CPUS_LABEL = 'Logical CPUs';

const logicalCpuValue = (count: number | undefined): string =>
  typeof count === 'number' && Number.isFinite(count) && count > 0 ? `${count}` : 'Unknown';

export const HardwareCard: Component<HardwareCardProps> = (props) => {
  if (props.variant === 'node') {
    const node = props.node;
    return (
      <InfoCardFrame>
        <div class="text-[11px] font-medium uppercase tracking-wide text-base-content mb-2">
          Hardware
        </div>
        <div class="space-y-1.5 text-[11px]">
          <InfoCardKeyValueRow
            label="CPU Model"
            value={node.cpuInfo?.model || 'Unknown'}
            valueClass="truncate"
            valueTitle={node.cpuInfo?.model || 'Unknown'}
          />
          <InfoCardKeyValueRow
            label={LOGICAL_CPUS_LABEL}
            value={logicalCpuValue(node.cpuInfo?.cores)}
          />
          <InfoCardKeyValueRow label="Memory" value={formatBytes(node.memory?.total || 0)} />
        </div>
      </InfoCardFrame>
    );
  }

  const agentInfo = props.agent;
  return (
    <InfoCardFrame>
      <div class="text-[11px] font-medium uppercase tracking-wide text-base-content mb-2">
        Hardware
      </div>
      <div class="space-y-1.5 text-[11px]">
        <InfoCardKeyValueRow
          label={LOGICAL_CPUS_LABEL}
          value={logicalCpuValue(props.agent.cpuCount)}
        />
        <InfoCardKeyValueRow label="Memory" value={formatBytes(agentInfo.memory?.total || 0)} />
        <InfoCardKeyValueRow label="Agent" value={agentInfo.agentVersion} />
      </div>
    </InfoCardFrame>
  );
};
