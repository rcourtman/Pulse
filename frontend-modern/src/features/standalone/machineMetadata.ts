import { createEffect, createMemo, createSignal, onCleanup, type Accessor } from 'solid-js';
import { AgentMetadataAPI, type AgentMetadata } from '@/api/agentMetadata';
import type { Resource, ResourceAvailabilityMeta } from '@/types/resource';
import { getActionableAgentIdFromResource } from '@/utils/agentResources';
import {
  RESOURCE_METADATA_CHANGED_EVENT,
  type ResourceMetadataChangedDetail,
} from '@/utils/resourceMetadataEvents';
import { asTrimmedString } from '@/utils/stringUtils';

export const availabilityFor = (machine: Resource): ResourceAvailabilityMeta | undefined =>
  machine.availability ??
  (machine.platformData?.availability as ResourceAvailabilityMeta | undefined);

export const isAgentlessMachine = (machine: Resource): boolean =>
  machine.type !== 'agent' &&
  machine.sourceType !== 'agent' &&
  machine.platformType !== 'agent' &&
  String(availabilityFor(machine)?.targetKind ?? '')
    .trim()
    .toLowerCase() === 'machine';

export const agentIdentityIdFor = (machine: Resource): string =>
  asTrimmedString(getActionableAgentIdFromResource(machine)) || asTrimmedString(machine.id) || '';

export const agentMetadataIdFor = (machine: Resource): string =>
  isAgentlessMachine(machine) ? '' : agentIdentityIdFor(machine);

export type MachineMetadata = ReturnType<typeof createMachineMetadata>;

/** What people saved in Pulse for the machines on the Machines page. */
export function createMachineMetadata(machines: Accessor<Resource[]>) {
  const [metadataById, setMetadataById] = createSignal<Record<string, AgentMetadata>>({});
  // The operator's name for a machine labels this page only. Matching, alerts
  // and history read the reported hostname and ID from the resource itself.
  const customNameFor = (machine: Resource): string =>
    asTrimmedString(metadataById()[agentMetadataIdFor(machine)]?.customDisplayName) ?? '';
  const agentMetadataTargetIds = createMemo(() => {
    const ids = new Set<string>();
    for (const machine of machines()) {
      const metadataId = agentMetadataIdFor(machine);
      if (metadataId) ids.add(metadataId);
    }
    return [...ids].sort();
  });
  createEffect(() => {
    const targetIds = agentMetadataTargetIds();
    if (targetIds.length === 0) {
      setMetadataById({});
      return;
    }

    let cancelled = false;
    void AgentMetadataAPI.getAllMetadata()
      .then((metadata) => {
        if (!cancelled) setMetadataById(metadata ?? {});
      })
      .catch(() => {
        if (!cancelled) setMetadataById({});
      });

    onCleanup(() => {
      cancelled = true;
    });
  });

  createEffect(() => {
    if (typeof window === 'undefined') return;

    const handleMetadataChanged = (event: Event) => {
      const detail = (event as CustomEvent<ResourceMetadataChangedDetail>).detail;
      if (!detail || detail.metadataKind !== 'agent') return;

      const metadataId = asTrimmedString(detail.metadataId);
      if (!metadataId) return;

      // Each event carries only the field that was saved.
      const { customUrl, customDisplayName } = detail;
      setMetadataById((current) => ({
        ...current,
        [metadataId]: {
          ...(current[metadataId] ?? { id: metadataId }),
          ...(customUrl === undefined ? {} : { customUrl }),
          ...(customDisplayName === undefined ? {} : { customDisplayName }),
        },
      }));
    };

    window.addEventListener(RESOURCE_METADATA_CHANGED_EVENT, handleMetadataChanged);
    onCleanup(() => {
      window.removeEventListener(RESOURCE_METADATA_CHANGED_EVENT, handleMetadataChanged);
    });
  });

  return { metadataById, setMetadataById, customNameFor };
}
