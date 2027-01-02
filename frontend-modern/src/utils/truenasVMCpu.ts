import type { ResourceTrueNASVMMeta } from '@/types/resource';

const positiveCount = (value: number | null | undefined): number | null =>
  typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : null;

// The CPUs a TrueNAS VM's guest sees. In vm.query, "vcpus" counts sockets,
// "cores" is per socket and "threads" is per core, and each defaults to 1.
export const getTrueNASVMCpuCount = (vm: ResourceTrueNASVMMeta | undefined): number | null => {
  const counts = [vm?.vcpus, vm?.cores, vm?.threads].map(positiveCount);
  if (counts.every((count) => count === null)) return null;
  return counts.reduce<number>((total, count) => total * (count ?? 1), 1);
};
