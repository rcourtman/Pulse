import { createMemo } from 'solid-js';

import {
  getGuestOverrideIdentity,
  guestDiskAlertResourceId,
  guestDiskOverrideIdCandidates,
  guestDiskOverrideStorageId,
  guestOverrideIdCandidates,
} from '@/features/alerts/guestOverrideIdentity';
import { getAlertResourceDisplayLabel } from '@/features/alerts/helpers';
import type { Disk } from '@/types/api';
import { getUnifiedResourceAlertResourceIds } from '@/utils/alerts';
import { getMemoryPercent } from '@/types/resource';
import { getMemoryObservationPresentation } from '@/utils/memoryObservation';
import { hasPulseRelaxedGuestTag } from '@/utils/metricThresholds';
import { compareNaturalIgnoringCase } from '@/utils/naturalCompare';
import { resolveResourcePlatformType } from '@/utils/sourcePlatforms';
import { getWorkloadGuestDiskRead } from '@/utils/workloadGuestPresentation';

import type { GroupHeaderMeta, Resource as TableResource } from '../tableTypes';
import { ThresholdsDataInputs } from '../thresholdsResourceModel';
import {
  buildNodeHeaderMeta,
  buildThresholdsNodeNames,
  createOverridesMap,
  filterThresholdGroups,
  findOverrideByCandidates,
  hasThresholdDiff,
} from '../thresholdsResourceModel';

export function useThresholdsGuestData(inputs: ThresholdsDataInputs) {
  const { props, editingId, searchTerm } = inputs;

  // Every guest's row, built and sorted once per change of guests or settings.
  // The search only picks from these, so typing does not rebuild them.
  const allGuestsGroupedByNode = createMemo<Record<string, TableResource[]>>((prev = {}) => {
    if (editingId()) {
      return prev;
    }

    const overridesMap = createOverridesMap(props.overrides());

    const guests = (props.allGuests() ?? []).map((guest) => {
      const guestIdentity = getGuestOverrideIdentity(guest);
      const vmid = guestIdentity?.vmid;
      const node = guestIdentity?.node ?? '';
      const instance = guestIdentity?.instance ?? guest.platformId ?? '';
      const override = findOverrideByCandidates(overridesMap, guestOverrideIdCandidates(guest));
      const overrideSeverity = override?.poweredOffSeverity;
      const note = typeof override?.note === 'string' ? override.note : undefined;
      const hasNote = Boolean(note && note.trim().length > 0);
      const hasCustomThresholds = hasThresholdDiff(
        override,
        props.guestDefaults as Record<string, number | undefined>,
      );
      const hasOverride =
        hasCustomThresholds ||
        hasNote ||
        Boolean(override?.disabled) ||
        Boolean(override?.disableConnectivity) ||
        overrideSeverity !== undefined;
      // The alert engine reads pulse-relaxed only from Proxmox guests.
      const platformType = resolveResourcePlatformType(guest);
      const pulseRelaxed =
        (!platformType || platformType === 'proxmox-pve') && hasPulseRelaxedGuestTag(guest.tags);

      const backupDefaults = props.backupDefaults();
      const backup = override?.backup
        ? override.backup.inheritEnabled
          ? { ...override.backup, enabled: backupDefaults.enabled }
          : override.backup
        : backupDefaults;

      return {
        id: guest.id,
        alertResourceIds: getUnifiedResourceAlertResourceIds(guest),
        name: getAlertResourceDisplayLabel(guest),
        displayName: getAlertResourceDisplayLabel(guest),
        rawName: guest.name,
        type: 'guest' as const,
        resourceType: guest.type === 'vm' ? 'VM' : 'Container',
        vmid,
        node,
        instance,
        status: guest.status,
        hasOverride,
        disabled: override?.disabled || false,
        disableConnectivity: override?.disableConnectivity || false,
        thresholds: override?.thresholds || {},
        defaults: props.guestDefaults,
        backup,
        snapshot: override?.snapshot || props.snapshotDefaults(),
        poweredOffSeverity: overrideSeverity,
        pulseRelaxed,
        note,
      };
    });

    const grouped: Record<string, TableResource[]> = {};
    guests.forEach((guest) => {
      const groupKey = guest.instance || guest.node || 'Unknown';
      if (!grouped[groupKey]) {
        grouped[groupKey] = [];
      }
      grouped[groupKey].push(guest);
    });

    // Sort by the name the row actually displays; vmid is not rendered here,
    // so a vmid-first order reads as unsorted (#1680). vmid only breaks ties.
    Object.keys(grouped).forEach((node) => {
      grouped[node].sort((a, b) => {
        const byName = compareNaturalIgnoringCase(a.name, b.name);
        if (byName !== 0) return byName;
        return (a.vmid ?? 0) - (b.vmid ?? 0);
      });
    });

    return grouped;
  }, {});

  const guestsGroupedByNode = createMemo<Record<string, TableResource[]>>((prev = {}) => {
    if (editingId()) {
      return prev;
    }

    const search = searchTerm().toLowerCase();
    return filterThresholdGroups(
      allGuestsGroupedByNode(),
      search,
      (guest) =>
        guest.name.toLowerCase().includes(search) ||
        Boolean(guest.vmid?.toString().includes(search)) ||
        Boolean(guest.node?.toLowerCase().includes(search)),
    );
  }, {});

  const guestsFlat = createMemo<TableResource[]>(() =>
    Object.values(guestsGroupedByNode() ?? {}).flat(),
  );

  // Running VMs whose only memory figure is a Proxmox one that counts cache, so
  // their memory alerts depend on vmMemoryAlertsIncludeCache. This mirrors
  // vmMemoryCountsCache in internal/alerts, and leaves out VMs whose memory
  // alerts are off anyway. The list ignores the search box.
  const cachedMemoryVMNames = (): string[] => {
    const overridesMap = createOverridesMap(props.overrides());
    return (props.allGuests() ?? [])
      .filter((guest) => {
        if (guest.type !== 'vm' || guest.proxmox?.osName?.toLowerCase().includes('windows')) {
          return false;
        }
        const reading = getMemoryObservationPresentation(
          guest.memory ? getMemoryPercent(guest) : undefined,
          guest.memory?.observation,
          false,
          { guestKind: 'vm' },
        );
        // The server's own state, as the browser's clock may run behind.
        if (guest.memory?.observation?.state !== 'current' || !reading?.mayIncludeCache) {
          return false;
        }
        const override = findOverrideByCandidates(overridesMap, guestOverrideIdCandidates(guest));
        const trigger = override?.thresholds?.memory ?? props.guestDefaults.memory;
        return !override?.disabled && typeof trigger === 'number' && trigger > 0;
      })
      .map((guest) => getAlertResourceDisplayLabel(guest))
      .sort(compareNaturalIgnoringCase);
  };

  const allGuestDisksWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const overridesMap = createOverridesMap(props.overrides());
    const seen = new Set<string>();
    const guestDisks: TableResource[] = [];

    (props.allGuests() ?? []).forEach((guest) => {
      const disks = guest.proxmox?.disks ?? [];
      const guestName = getAlertResourceDisplayLabel(guest);
      const guestIdentity = getGuestOverrideIdentity(guest);
      // Native power state stays separate from a canonical row kept online
      // by another source. Use the same admission as Workloads, not the
      // continued presence of filesystem numbers as a freshness claim.
      const runtimeStatus = (guest.proxmox?.runtimeStatus || guest.status).trim().toLowerCase();
      const diskRead = getWorkloadGuestDiskRead(
        {
          status: runtimeStatus === 'offline' ? 'stopped' : runtimeStatus,
          diskStatusReason: guest.proxmox?.diskStatusReason,
        },
        guest.type === 'vm',
      );

      disks.forEach((disk: Disk) => {
        // The unified resources payload omits zero-valued numerics, so
        // total/used/usage may all be absent; usage < 0 is the poller's
        // "unknown" sentinel and stays excluded.
        const total = disk?.total ?? 0;
        const used = disk?.used ?? 0;
        if (!disk || total <= 0 || (typeof disk.usage === 'number' && disk.usage < 0)) return;
        const usagePercent =
          typeof disk.usage === 'number' && Number.isFinite(disk.usage)
            ? disk.usage
            : (used / total) * 100;

        const candidates = guestDiskOverrideIdCandidates(guest, disk.mountpoint, disk.device);
        const storageId = guestDiskOverrideStorageId(guest, disk.mountpoint, disk.device);
        const alertResourceId = guestDiskAlertResourceId(guest, disk.mountpoint, disk.device);
        if (!storageId || !alertResourceId) return;

        const override = findOverrideByCandidates(overridesMap, candidates);
        const note = typeof override?.note === 'string' ? override.note : undefined;
        const hasNote = Boolean(note && note.trim().length > 0);
        const label = disk.mountpoint?.trim() || disk.device?.trim() || 'disk';
        const hasCustomThresholds = hasThresholdDiff(override, {
          disk: props.guestDefaults.disk,
        });
        candidates.forEach((candidate) => seen.add(candidate));
        seen.add(storageId);

        guestDisks.push({
          id: alertResourceId,
          overrideIdCandidates: candidates,
          overrideStorageId: storageId,
          name: label,
          displayName: label,
          rawName: disk.device || label,
          type: 'guestDisk' as const,
          resourceType: 'Guest Filesystem',
          host: guest.id,
          node: guestName,
          groupKey: guestIdentity
            ? `${guestName} · ${guestIdentity.instance}/${guestIdentity.vmid}`
            : guestName,
          // Unified payloads carry the filesystem under `filesystem`; the
          // legacy state payload uses `type`.
          instance: disk.filesystem || disk.type || '',
          vmid: guestIdentity?.vmid,
          status: guest.status,
          hasOverride: hasCustomThresholds || hasNote || Boolean(override?.disabled),
          disabled: override?.disabled || false,
          thresholds: override?.thresholds || {},
          defaults: { disk: props.guestDefaults.disk },
          note,
          subtitle:
            diskRead.state === 'unavailable'
              ? 'Usage unavailable'
              : `${diskRead.state === 'last-known' ? 'Last known ' : ''}${(used / 1024 / 1024 / 1024).toFixed(1)} / ${(total / 1024 / 1024 / 1024).toFixed(1)} GB · ${usagePercent.toFixed(1)}%`,
          readingMessage: diskRead.message ?? undefined,
        } satisfies TableResource);
      });
    });

    (props.overrides() ?? [])
      .filter((override) => override.type === 'guestDisk' && !seen.has(override.id))
      .forEach((override) => {
        const name = override.name || override.id;
        guestDisks.push({
          id: override.id,
          overrideIdCandidates: [override.id],
          overrideStorageId: override.id,
          name,
          displayName: name,
          rawName: name,
          type: 'guestDisk' as const,
          resourceType: 'Guest Filesystem',
          node: override.node || 'Unknown Guest',
          instance: override.instance || '',
          status: 'unknown',
          subtitle: 'Usage unavailable',
          readingMessage: 'No current filesystem reading. Saved alert settings are retained.',
          hasOverride: true,
          disabled: override.disabled || false,
          thresholds: override.thresholds || {},
          defaults: { disk: props.guestDefaults.disk },
          note: typeof override.note === 'string' ? override.note : undefined,
        });
      });

    return guestDisks;
  }, []);

  const guestDisksTotal = createMemo(() => allGuestDisksWithOverrides().length);

  const guestDisksWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }
    const search = searchTerm().toLowerCase();
    const guestDisks = allGuestDisksWithOverrides();
    return search
      ? guestDisks.filter(
          (disk) =>
            disk.name.toLowerCase().includes(search) ||
            disk.node?.toLowerCase().includes(search) ||
            disk.rawName?.toLowerCase().includes(search),
        )
      : guestDisks;
  }, []);

  const guestDisksGroupedByGuest = createMemo<Record<string, TableResource[]>>(() => {
    const grouped: Record<string, TableResource[]> = {};
    guestDisksWithOverrides().forEach((disk) => {
      const guestName =
        (typeof disk.groupKey === 'string' && disk.groupKey.trim()) ||
        disk.node?.trim() ||
        'Unknown Guest';
      if (!grouped[guestName]) grouped[guestName] = [];
      grouped[guestName].push(disk);
    });
    Object.values(grouped).forEach((disks) => disks.sort((a, b) => a.name.localeCompare(b.name)));
    return grouped;
  });

  const guestGroupHeaderMeta = createMemo<Record<string, GroupHeaderMeta>>(() => {
    const meta: Record<string, GroupHeaderMeta> = {};
    const nodes = props.nodes ?? [];
    const nameOf = buildThresholdsNodeNames(nodes);
    const headers = nodes.map((node) => buildNodeHeaderMeta(node, nameOf));
    headers.forEach(({ headerMeta, keys }) => {
      keys.forEach((key: string) => {
        meta[key] = headerMeta;
      });
    });
    // Another site's node can call itself what this one is shown as.
    headers.forEach(({ headerMeta }) => {
      [headerMeta.rawName, headerMeta.displayName].forEach((name) => {
        if (name) meta[name] = headerMeta;
      });
    });
    return meta;
  });

  return {
    guestDisksGroupedByGuest,
    guestDisksTotal,
    guestDisksWithOverrides,
    guestsGroupedByNode,
    guestsFlat,
    cachedMemoryVMNames,
    guestGroupHeaderMeta,
  };
}
