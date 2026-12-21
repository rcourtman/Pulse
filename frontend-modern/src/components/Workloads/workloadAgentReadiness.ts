import type { WorkloadGuest } from '@/types/workloads';
import { isGuestRunning } from '@/utils/status';
import { resolveWorkloadType } from '@/utils/workloads';

const isOciSystemContainer = (guest: WorkloadGuest): boolean =>
  guest.type === 'oci-container' || (guest as { isOci?: boolean }).isOci === true;

const hasInGuestPulseAgent = (guest: WorkloadGuest): boolean =>
  (guest.agentVersion || '').trim().length > 0;

export const hasExplicitWorkloadActionAgent = (guest: WorkloadGuest): boolean => {
  const target = guest.discoveryTarget;
  if (!target) return false;
  const workloadType = resolveWorkloadType(guest);
  if (workloadType !== 'vm' && workloadType !== 'system-container') return false;
  return (
    (target.agentId || '').trim().length > 0 &&
    (target.resourceId || '').trim().length > 0 &&
    (target.resourceType === 'vm' || target.resourceType === 'system-container')
  );
};

export const isInGuestPulseAgentEligibleWorkload = (guest: WorkloadGuest): boolean => {
  if ((guest as { template?: boolean }).template === true) return false;

  const workloadType = resolveWorkloadType(guest);
  if (workloadType === 'vm') return true;
  if (workloadType === 'system-container') return !isOciSystemContainer(guest);
  return false;
};

export const shouldShowInGuestAgentInstallCue = (
  guest: WorkloadGuest,
  parentNodeOnline = true,
): boolean =>
  isInGuestPulseAgentEligibleWorkload(guest) &&
  !hasInGuestPulseAgent(guest) &&
  !hasExplicitWorkloadActionAgent(guest) &&
  isGuestRunning(guest, parentNodeOnline);

export const WORKLOAD_ACTION_AGENT_LABEL = 'Node agent assigned';
export const getWorkloadActionAgentTitle = (guest: WorkloadGuest): string => {
  const node = (guest.node || '').trim();
  return node
    ? `Governed actions are assigned to the Pulse Agent on ${node}. Assignment is not a current connection check.`
    : 'Governed actions are assigned to the parent node Pulse Agent. Assignment is not a current connection check.';
};
