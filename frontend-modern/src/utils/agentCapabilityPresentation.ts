export type AgentCapability =
  'agent' | 'docker' | 'kubernetes' | 'proxmox' | 'pbs' | 'pmg' | 'truenas' | 'availability';

export function getAgentCapabilityLabel(capability: AgentCapability): string {
  switch (capability) {
    case 'agent':
      return 'Agent';
    case 'docker':
      return 'Docker';
    case 'kubernetes':
      return 'Kubernetes';
    case 'proxmox':
      return 'Proxmox';
    case 'pbs':
      return 'PBS';
    case 'pmg':
      return 'PMG';
    case 'truenas':
      return 'TrueNAS';
    case 'availability':
      return 'Availability';
  }
}
