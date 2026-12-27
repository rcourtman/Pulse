import { UpdatesAPI, type UpdateInfo, type UpdatePlan } from '@/api/updates';

// Settings and the banner can read the same check at once. A fresh check
// can have different storage or readiness even for the same version.
const pending = new WeakMap<UpdateInfo, Promise<UpdatePlan>>();

export function getUpdatePlanForOffer(info: UpdateInfo): Promise<UpdatePlan> {
  const existing = pending.get(info);
  if (existing) return existing;

  const request = UpdatesAPI.getUpdatePlan(info.latestVersion.trim()).finally(() => {
    pending.delete(info);
  });
  pending.set(info, request);
  return request;
}
