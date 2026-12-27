const CEPH_TYPE_SET = new Set(['rbd', 'cephfs', 'ceph']);

export const isCephType = (type?: string | null): boolean => {
  const normalized = (type ?? '').trim().toLowerCase();
  return CEPH_TYPE_SET.has(normalized);
};
