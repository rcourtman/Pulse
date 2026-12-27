import { getInfrastructureSourceStrategyDescription } from '@/utils/infrastructureSettingsPresentation';

export function getWorkloadsInfrastructureEmptyState() {
  return {
    title: 'No infrastructure sources connected',
    description: getInfrastructureSourceStrategyDescription(),
    actionLabel: 'Add infrastructure source',
  } as const;
}

export function getWorkloadsGuestsEmptyState(search: string) {
  const normalized = search.trim();
  return {
    title: 'No guests found',
    description:
      normalized.length > 0
        ? `No guests match your search "${normalized}"`
        : 'No guests match your current filters',
  } as const;
}

/**
 * `canReviewInfrastructureSources` reflects the session's `infrastructureRead`
 * capability — the same gate that decides whether Settings → Infrastructure is
 * in the nav at all. A viewer without it reaches this state (the inventory
 * source issues that trigger it are served at monitoring:read), so the copy has
 * to stop naming a page they cannot open and point them at someone who can.
 */
export function getWorkloadsNoInventoryState(canReviewInfrastructureSources = true) {
  return {
    title: 'No workload inventory available',
    description: canReviewInfrastructureSources
      ? 'Pulse has infrastructure sources, but no VM, container, or pod inventory is available right now. Review source credentials, permissions, and collection status in Settings → Infrastructure.'
      : 'Pulse has infrastructure sources, but no VM, container, or pod inventory is available right now. Contact a Pulse administrator to check source credentials, permissions, and collection status.',
    actionLabel: canReviewInfrastructureSources ? 'Review infrastructure sources' : undefined,
  } as const;
}

export function getWorkloadsLoadingState(reconnecting: boolean) {
  return {
    title: 'Loading workloads...',
    description: reconnecting
      ? 'Reconnecting to monitoring service…'
      : 'Connecting to monitoring service',
  } as const;
}

export function getWorkloadsDisconnectedState(reconnecting: boolean) {
  return {
    title: 'Connection lost',
    description: reconnecting
      ? 'Attempting to reconnect…'
      : 'Unable to connect to the backend server',
    actionLabel: reconnecting ? undefined : 'Reconnect now',
  } as const;
}
