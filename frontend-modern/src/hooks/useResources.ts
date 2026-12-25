/**
 * useResources Hook
 *
 * Provides reactive access to unified resources via the REST-backed unified resources hook.
 * This is the primary way for frontend components to access resource data.
 * Tests can still inject a store override.
 *
 * Example usage:
 * ```tsx
 * const { resources, byType, children } = useResources();
 *
 * // Get all resources
 * <For each={resources()}>{r => <div>{r.name}</div>}</For>
 *
 * // Get resources of one type
 * <For each={byType('vm')}>{r => <div>{r.name}</div>}</For>
 * ```
 */

import { createMemo, createRoot, getOwner, onCleanup, type Accessor } from 'solid-js';
import { unwrap } from 'solid-js/store';
import { getGlobalWebSocketStore } from '@/stores/websocket-global';
import { useUnifiedResources } from '@/hooks/useUnifiedResources';
import type {
  Resource,
  ResourceType,
  PlatformType,
  ResourceStatus,
  ResourceFilter,
} from '@/types/resource';
import {
  isInfrastructure,
  isWorkload,
  getCpuPercent,
  getMemoryPercent,
  getDiskPercent,
} from '@/types/resource';
type ResourceStoreLike = Pick<ReturnType<typeof getGlobalWebSocketStore>, 'state'>;

interface UseResourcesReturn {
  /** All unified resources */
  resources: Accessor<Resource[]>;

  /**
   * The same rows as plain objects, for a model that reads the whole estate and
   * is rebuilt whole. Reading it depends on one signal, which changes once per
   * applied update, instead of on every field of every resource. Read only: the
   * rows are the store's own, and are updated in place.
   */
  snapshot: Accessor<Resource[]>;

  /** Force a network refresh of unified resources */
  refetch: () => Promise<Resource[]>;

  /** Apply a local resource reconciliation */
  mutate: (value: Resource[] | ((prev: Resource[]) => Resource[])) => Resource[];

  /** Resources by type */
  byType: (type: ResourceType) => Resource[];

  /** Get a single resource by ID */
  get: (id: string) => Resource | undefined;

  /** Get children of a resource (e.g., VMs of a node) */
  children: (parentId: string) => Resource[];

  /** Whether the initial canonical resource snapshot is still loading */
  loading: Accessor<boolean>;

  /** Latest canonical resource fetch error */
  error: Accessor<unknown>;
}

let sharedAllResources: {
  value: UseResourcesReturn;
  users: number;
  dispose: () => void;
} | null = null;

// Every reader of all resources gets the same rows, so they share one copy for
// as long as any of them is mounted. Each used to build a store of the whole
// estate and bring it up to date on every live update: the Patrol page has four
// readers and Alerts has two.
function useSharedAllResources(): UseResourcesReturn {
  if (!sharedAllResources) {
    // Its own root, so it outlives whichever reader happened to come first and
    // never waits on that reader's Suspense boundary.
    sharedAllResources = createRoot((dispose) => {
      const value = createResources();
      return { value, users: 0, dispose };
    }, null);
  }
  const shared = sharedAllResources;
  shared.users += 1;
  onCleanup(() => {
    shared.users -= 1;
    if (shared.users > 0) return;
    if (sharedAllResources === shared) sharedAllResources = null;
    shared.dispose();
  });
  return shared.value;
}

/**
 * Hook for accessing unified resources with reactive filtering.
 */
export function useResources(
  storeOverride?: ResourceStoreLike,
  options?: { retainReadError?: boolean },
): UseResourcesReturn {
  // Without an owner nothing would ever release the shared copy.
  return storeOverride || options || !getOwner()
    ? createResources(storeOverride, options)
    : useSharedAllResources();
}

function createResources(
  storeOverride?: ResourceStoreLike,
  options?: { retainReadError?: boolean },
): UseResourcesReturn {
  // Get the WebSocket store instance
  const wsStore = storeOverride ?? getGlobalWebSocketStore();

  // Use REST-backed unified resources when no test override is provided.
  // The `query: ''` fetches ALL resource types (no type filter).
  const unifiedHook = storeOverride
    ? null
    : useUnifiedResources({
        query: '',
        cacheKey: 'all-resources',
        initialHydration: 'prefer-ws-then-rest',
        // Selection consumers must keep a failed canonical read across cached
        // remounts and websocket paints until a successful read replaces it.
        retainReadError: options?.retainReadError,
      });

  // All resources from the unified source.
  const resources = createMemo<Resource[]>(() => {
    if (unifiedHook) {
      return unifiedHook.resources() ?? [];
    }
    // Test override path: read directly from provided store
    return wsStore.state.resources ?? [];
  });

  const snapshot = (): Resource[] => {
    if (!unifiedHook) return resources();
    unifiedHook.resourceSnapshotChange();
    return unwrap(resources());
  };

  const refetch = async (): Promise<Resource[]> => {
    if (unifiedHook) {
      return unifiedHook.refetch();
    }
    return resources();
  };

  const mutate = (value: Resource[] | ((prev: Resource[]) => Resource[])): Resource[] => {
    if (unifiedHook) {
      return unifiedHook.mutate(value);
    }
    const current = resources();
    return typeof value === 'function' ? value(current) : value;
  };

  // Filter by type
  const byType = (type: ResourceType): Resource[] => {
    return resources().filter((r) => r.type === type);
  };

  // Get single resource by ID
  const get = (id: string): Resource | undefined => {
    return resources().find((r) => r.id === id);
  };

  // Get children of a parent
  const children = (parentId: string): Resource[] => {
    return resources().filter((r) => r.parentId === parentId);
  };

  return {
    resources,
    snapshot,
    refetch,
    mutate,
    byType,
    get,
    children,
    loading: unifiedHook?.loading ?? (() => false),
    error: unifiedHook?.error ?? (() => undefined),
  };
}

// Re-export types and helpers
export type { Resource, ResourceType, PlatformType, ResourceStatus, ResourceFilter };
export { isInfrastructure, isWorkload, getCpuPercent, getMemoryPercent, getDiskPercent };
