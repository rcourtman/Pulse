import { createMemo } from 'solid-js';

import {
  agentGPUResourceId,
  agentSensorResourceId,
  parseAgentGPUResourceId,
  parseAgentSensorResourceId,
} from '@/features/alerts/agentSensorIdentity';
import { getAlertResourceDisplayLabel } from '@/features/alerts/helpers';
import type { HostGPUSensor } from '@/types/api';
import { formatTemperature } from '@/utils/temperature';

import type { Override } from '../types';
import type { GroupHeaderMeta, Resource as TableResource } from '../tableTypes';
import { ThresholdsDataInputs } from '../thresholdsResourceModel';
import {
  agentDiskResourceId,
  buildAgentHeaderMeta,
  buildMachineQualifiers,
  buildThresholdsNodeNames,
  createOverridesMap,
  findOverrideByCandidates,
  hasThresholdDiff,
  hostActionId,
  hostOverrideIdCandidates,
  machineOverrideIdentity,
  machineLabel,
  matchesThresholdResourceSearch,
  platformData,
  readRecord,
  readString,
  thresholdMachines,
  uniqueIds,
} from '../thresholdsResourceModel';

const usageMetrics = ['cpu', 'memory'] as const;

function usageLabel(metrics: readonly string[]) {
  return metrics.map((metric) => (metric === 'cpu' ? 'CPU' : 'Memory')).join(' & ');
}

// Match hostThresholdOverrideNoLock. A Machine policy replaces the entire
// node policy except for CPU and memory, which fall back independently.
// Keep the fallback in row defaults: display, edit and both save paths must
// agree on what clearing a field means, without writing it to the Machine.
function linkedPolicy(node?: Override, machine?: Override) {
  if (machine?.disabled) return { subtitle: 'Off in Machines', inherited: {} };
  if (node?.disabled) {
    return machine
      ? { subtitle: 'Proxmox off', inherited: {} }
      : { subtitle: 'Off in Proxmox', inherited: node.thresholds };
  }
  const limits = usageMetrics.filter((key) => node?.thresholds[key] !== undefined);
  const inherited = machine
    ? Object.fromEntries(limits.map((key) => [key, node?.thresholds[key]]))
    : node?.thresholds;
  const metrics = limits.filter((key) => machine?.thresholds[key] === undefined);
  const sources = [usageLabel(metrics), !machine && node?.disableConnectivity && 'Offline']
    .filter(Boolean)
    .join(' & ');
  const subtitle =
    !machine && node?.thresholds.disk !== undefined
      ? 'From Proxmox'
      : sources
        ? sources + ' from Proxmox'
        : 'Linked to Proxmox';
  return { subtitle, inherited };
}

// Searches a machine's sensor or GPU rows by name, reported ID and machine.
const filterMachineChildren = (rows: TableResource[], searchTerm: string): TableResource[] => {
  const search = searchTerm.toLowerCase();
  return search
    ? rows.filter((row) =>
        [row.name, row.rawName, row.node].some((text) => text?.toLowerCase().includes(search)),
      )
    : rows;
};

// Grouped by the machine's resource ID, not its display name, so two
// machines with the same name keep separate lists.
const groupByMachineResource = (rows: TableResource[]): Record<string, TableResource[]> => {
  const grouped: Record<string, TableResource[]> = {};
  rows.forEach((row) => {
    const key = typeof row.groupKey === 'string' && row.groupKey ? row.groupKey : 'Unknown Machine';
    (grouped[key] ??= []).push(row);
  });
  Object.values(grouped).forEach((resources) => {
    resources.sort((a, b) => a.name.localeCompare(b.name));
  });
  return grouped;
};

// Names a GPU as its alerts do (internal/alerts/host_gpu.go hostGPULabel): by
// model, with its ID when the model is unknown or the machine has several.
const gpuLabel = (gpu: HostGPUSensor, reported: HostGPUSensor[]): string => {
  const name = gpu.name?.trim();
  if (!name) return `GPU ${gpu.id}`;
  return reported.some((other) => other.id !== gpu.id && other.name?.trim() === name)
    ? `${name}, GPU ${gpu.id}`
    : name;
};

// The readings in the order and units of the limit columns.
const gpuReadingLabel = (gpu: HostGPUSensor): string => {
  const parts: string[] = [];
  if (gpu.temperatureCelsius) parts.push(formatTemperature(gpu.temperatureCelsius));
  if (typeof gpu.utilizationPercent === 'number') {
    parts.push(`GPU ${Math.round(gpu.utilizationPercent)}%`);
  }
  if (typeof gpu.memoryUsedBytes === 'number' && gpu.memoryTotalBytes) {
    parts.push(`Memory ${Math.round((gpu.memoryUsedBytes / gpu.memoryTotalBytes) * 100)}%`);
  }
  return parts.join(' · ');
};

export function useThresholdsHostData(inputs: ThresholdsDataInputs) {
  const { props, editingId, searchTerm } = inputs;

  const machineQualifiers = createMemo(() => buildMachineQualifiers(props.agents ?? []));

  const machines = createMemo(() => thresholdMachines(props.agents ?? []));
  const linkedMachines = createMemo(() => {
    const nodeIds = new Set((props.nodes ?? []).map((node) => node.id));
    return new Map(
      machines()
        .filter((machine) => nodeIds.has(machine.id))
        .map((machine) => [machine.id, machineOverrideIdentity(machine)] as const),
    );
  });

  const nodesWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const search = searchTerm().toLowerCase();
    const overridesMap = createOverridesMap(props.overrides());

    const nameOf = buildThresholdsNodeNames(props.nodes ?? []);
    const nodes = (props.nodes ?? []).map((node) => {
      const override = overridesMap.get(node.id);
      const machine = linkedMachines().get(node.id);
      const machineOverride =
        machine && findOverrideByCandidates(overridesMap, machine.overrideIdCandidates);
      const machineMetrics = usageMetrics.filter(
        (key) => machineOverride?.thresholds[key] !== undefined,
      );
      const data = platformData(node);
      const clusterName = (data?.clusterName as string | undefined) ?? undefined;
      const isClusterMember =
        (data?.isClusterMember as boolean | undefined) ?? Boolean(node.clusterId);
      const hasCustomThresholds = hasThresholdDiff(
        override,
        props.nodeDefaults as Record<string, number | undefined>,
      );
      const note = typeof override?.note === 'string' ? override.note : undefined;
      const hasNote = Boolean(note && note.trim().length > 0);

      const { rawName: originalDisplayName, name: friendlyName } = nameOf(node);
      const rawName = node.name;
      const sanitizedName = friendlyName || originalDisplayName || rawName.split('.')[0] || rawName;
      const guestUrlValue = typeof data?.guestURL === 'string' ? data.guestURL.trim() : '';
      const hostValue = (typeof data?.host === 'string' ? data.host.trim() : '') || rawName;
      const normalizedHost =
        guestUrlValue && guestUrlValue !== ''
          ? guestUrlValue.startsWith('http')
            ? guestUrlValue
            : `https://${guestUrlValue}`
          : hostValue.startsWith('http://') || hostValue.startsWith('https://')
            ? hostValue
            : `https://${hostValue.includes(':') ? hostValue : `${hostValue}:8006`}`;

      return {
        id: node.id,
        // The node's own alerts are raised on its Proxmox node ID. A node merged
        // with its Pulse agent hands CPU, memory and disk to the agent, whose
        // alerts its Machines row shows against the agent's limits.
        alertResourceIds: uniqueIds(node.proxmox?.sourceId, node.id),
        subtitle: !machine
          ? undefined
          : machineOverride?.disabled
            ? 'Off in Machines'
            : machineMetrics.length
              ? usageLabel(machineMetrics) + ' in Machines'
              : 'Linked agent',
        name: sanitizedName,
        displayName: sanitizedName,
        rawName: originalDisplayName,
        host: normalizedHost,
        type: 'agent' as const,
        resourceType: 'Virtualization Host',
        status: node.status,
        uptime: node.uptime,
        cpu: (node.cpu?.current ?? 0) / 100,
        memory: node.memory?.current,
        hasOverride:
          hasCustomThresholds ||
          hasNote ||
          Boolean(override?.disabled) ||
          Boolean(override?.disableConnectivity),
        disabled: override?.disabled || false,
        disableConnectivity: override?.disableConnectivity || false,
        thresholds: override?.thresholds || {},
        defaults: props.nodeDefaults,
        clusterName: isClusterMember ? clusterName?.trim() : undefined,
        isClusterMember,
        instance: node.platformId,
        note,
      } satisfies TableResource;
    });

    return search ? nodes.filter((node) => matchesThresholdResourceSearch(node, search)) : nodes;
  }, []);

  const allAgentsWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const overridesMap = createOverridesMap(props.overrides());
    const seen = new Set((props.nodes ?? []).map((node) => node.id));
    const agents: TableResource[] = machines().map((agentResource) => {
      const identity = machineOverrideIdentity(agentResource);
      const override = findOverrideByCandidates(overridesMap, identity.overrideIdCandidates);
      const linked = linkedMachines().has(agentResource.id);
      const node = linked ? overridesMap.get(agentResource.id) : undefined;
      const policy = linked ? linkedPolicy(node, override) : undefined;
      const note = typeof override?.note === 'string' ? override.note : undefined;
      const displayName = getAlertResourceDisplayLabel(agentResource);
      const data = platformData(agentResource);
      const agentData = readRecord(data?.agent);

      identity.overrideIdCandidates.forEach((candidate) => seen.add(candidate));

      return {
        ...identity,
        alertResourceIds: [identity.overrideStorageId],
        subtitle: policy?.subtitle,
        linkedMachine: linked,
        linkedNodeDisabled: node?.disabled,
        linkedNodeOfflineDisabled: node?.disableConnectivity,
        name: displayName,
        displayName,
        rawName: agentResource.identity?.hostname ?? agentResource.name,
        qualifier: machineQualifiers().get(agentResource.id),
        type: 'agent' as const,
        resourceType: 'System',
        node: displayName,
        instance:
          readString(agentData?.platform) ||
          readString(agentData?.osName) ||
          readString(data?.platform) ||
          readString(data?.osName) ||
          '',
        status: agentResource.status,
        // Even a Machine value equal to its group default can mask a
        // different node limit. Keep that override visible and resettable.
        hasOverride: linked
          ? Boolean(override)
          : hasThresholdDiff(override, props.agentDefaults) ||
            Boolean(note?.trim() || override?.disabled || override?.disableConnectivity),
        disabled: Boolean((override ?? node)?.disabled),
        disableConnectivity: override?.disableConnectivity || false,
        thresholds: override?.thresholds || {},
        defaults: policy?.inherited
          ? { ...props.agentDefaults, ...policy.inherited }
          : props.agentDefaults,
        note,
      } satisfies TableResource;
    });

    (props.overrides() ?? [])
      .filter((override) => override.type === 'agent' && !seen.has(override.id))
      .forEach((override) => {
        const name = override.name?.trim() || override.id;
        agents.push({
          id: override.id,
          name,
          displayName: name,
          rawName: name,
          type: 'agent' as const,
          resourceType: 'System',
          node: '',
          instance: '',
          status: 'unknown',
          subtitle: 'No matching agent',
          hasOverride: true,
          disabled: override.disabled || false,
          disableConnectivity: override.disableConnectivity || false,
          thresholds: override.thresholds || {},
          defaults: props.agentDefaults,
          note: typeof override.note === 'string' ? override.note : undefined,
        } satisfies TableResource);
      });

    return agents;
  }, []);

  const agentsWithOverrides = createMemo(() => {
    const search = searchTerm().toLowerCase();
    const agents = allAgentsWithOverrides();
    return search
      ? agents.filter((agent) => matchesThresholdResourceSearch(agent, search))
      : agents;
  });

  const allAgentDisksWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const overridesMap = createOverridesMap(props.overrides());
    const seen = new Set<string>();
    const disks: TableResource[] = [];

    (props.agents ?? []).forEach((agentResource) => {
      const agentDisplayName = machineLabel(agentResource, machineQualifiers());
      const agentIdCandidates = hostOverrideIdCandidates(agentResource);
      const agentIdForActions = hostActionId(agentResource);
      const data = platformData(agentResource);
      const platformAgent = readRecord(data?.agent);
      const disksFromPlatformRoot = Array.isArray(data?.disks) ? data.disks : null;
      const disksFromPlatformAgent = Array.isArray(platformAgent?.disks)
        ? platformAgent.disks
        : null;
      const disksFromResourceAgent = Array.isArray(agentResource.agent?.disks)
        ? agentResource.agent.disks
        : null;
      const disksForAgent = (disksFromPlatformRoot ||
        disksFromPlatformAgent ||
        disksFromResourceAgent ||
        []) as Array<{
        mountpoint?: string;
        device?: string;
        used?: number;
        total?: number;
        type?: string;
      }>;

      disksForAgent.forEach((disk) => {
        const diskLabel = disk.mountpoint?.trim() || disk.device?.trim() || 'disk';
        const resourceIdCandidates = agentIdCandidates.map((agentId) =>
          agentDiskResourceId(agentId, disk.mountpoint || '', disk.device),
        );
        const override = findOverrideByCandidates(overridesMap, resourceIdCandidates);
        const resourceId = override?.id || resourceIdCandidates[0];
        if (!resourceId) return;

        const note = typeof override?.note === 'string' ? override.note : undefined;
        const hasNote = Boolean(note && note.trim().length > 0);
        const hasCustomThresholds = hasThresholdDiff(override, {
          disk: props.agentDefaults.disk,
        });

        seen.add(resourceId);

        disks.push({
          id: resourceId,
          name: diskLabel,
          displayName: diskLabel,
          rawName: disk.device || diskLabel,
          type: 'agentDisk' as const,
          resourceType: 'System Disk',
          host: agentIdForActions,
          node: agentDisplayName,
          instance: disk.type || '',
          status: agentResource.status,
          hasOverride: hasCustomThresholds || hasNote || Boolean(override?.disabled),
          disabled: override?.disabled || false,
          thresholds: override?.thresholds || {},
          defaults: { disk: props.agentDefaults.disk },
          note,
          subtitle: `${((disk.used || 0) / 1024 / 1024 / 1024).toFixed(1)} / ${((disk.total || 0) / 1024 / 1024 / 1024).toFixed(1)} GB`,
        } satisfies TableResource);
      });
    });

    (props.overrides() ?? [])
      .filter((override) => override.type === 'agentDisk' && !seen.has(override.id))
      .forEach((override) => {
        const name = override.name || override.id;
        disks.push({
          id: override.id,
          name,
          displayName: name,
          rawName: name,
          type: 'agentDisk' as const,
          resourceType: 'System Disk',
          host: '',
          node: 'Unknown Agent',
          instance: '',
          status: 'unknown',
          hasOverride: true,
          disabled: override.disabled || false,
          thresholds: override.thresholds || {},
          defaults: { disk: props.agentDefaults.disk },
          note: typeof override.note === 'string' ? override.note : undefined,
        });
      });

    return disks;
  }, []);

  const agentDisksTotal = createMemo(() => allAgentDisksWithOverrides().length);

  const agentDisksWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }
    const search = searchTerm().toLowerCase();
    const disks = allAgentDisksWithOverrides();
    return search
      ? disks.filter(
          (disk) =>
            disk.name.toLowerCase().includes(search) || disk.node?.toLowerCase().includes(search),
        )
      : disks;
  }, []);

  const agentDisksGroupedByAgent = createMemo<Record<string, TableResource[]>>(() => {
    const grouped: Record<string, TableResource[]> = {};
    agentDisksWithOverrides().forEach((disk) => {
      const key = disk.node?.trim() || 'Unknown Agent';
      if (!grouped[key]) {
        grouped[key] = [];
      }
      grouped[key].push(disk);
    });

    Object.values(grouped).forEach((resources) => {
      resources.sort((a, b) => a.name.localeCompare(b.name));
    });

    return grouped;
  });

  // One row per usable temperature sensor a machine reports, plus every sensor
  // that has saved alert settings, so a configured sensor stays editable and
  // removable while it reads invalid, has gone missing or its machine is
  // offline. Sensors have no global default: the presentation default of 0
  // makes an unconfigured row read Off, which is what the alert engine does.
  const allAgentSensorsWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const overridesMap = createOverridesMap(props.overrides());
    // Configured sensor IDs parsed once, by host, so each machine reads only
    // its own entries.
    const configuredSensorIdsByHost = new Map<string, string[]>();
    (props.overrides() ?? []).forEach((override) => {
      if (override.type !== 'agentSensor') return;
      const parsed = parseAgentSensorResourceId(override.id);
      if (!parsed) return;
      const ids = configuredSensorIdsByHost.get(parsed.hostId) ?? [];
      ids.push(parsed.sensorId);
      configuredSensorIdsByHost.set(parsed.hostId, ids);
    });
    const seen = new Set<string>();
    const sensors: TableResource[] = [];

    (props.agents ?? []).forEach((agentResource) => {
      const hostId = readString(agentResource.agent?.agentId) || hostActionId(agentResource);
      const agentDisplayName = machineLabel(agentResource, machineQualifiers());
      const hostReporting =
        agentResource.status !== 'offline' && agentResource.agent?.stale !== true;
      const reported = (agentResource.agent?.sensors?.native ?? []).filter(
        (sensor) => sensor.kind === 'temperature',
      );
      const reportedById = new Map(reported.map((sensor) => [sensor.id, sensor]));
      const labelCounts = new Map<string, number>();
      reported.forEach((sensor) => {
        const labelKey = `${sensor.chip}\u0000${sensor.label}`;
        labelCounts.set(labelKey, (labelCounts.get(labelKey) ?? 0) + 1);
      });

      const sensorIds = new Set(
        reported.filter((sensor) => sensor.status === 'ok').map((sensor) => sensor.id),
      );
      configuredSensorIdsByHost.get(hostId)?.forEach((sensorId) => sensorIds.add(sensorId));

      sensorIds.forEach((sensorId) => {
        const resourceId = agentSensorResourceId(hostId, sensorId);
        const override = overridesMap.get(resourceId);
        const sensor = reportedById.get(sensorId);
        const label = sensor?.label.trim() || sensorId;
        const name =
          sensor && (labelCounts.get(`${sensor.chip}\u0000${sensor.label}`) ?? 0) > 1
            ? `${label} (${sensor.channel})`
            : label;
        const chip = sensor?.chip || sensorId.split('/')[0] || '';
        let readingMessage: string | undefined;
        let reading: string | undefined;
        if (!sensor) {
          readingMessage = 'Not reported by this machine. Saved alert settings are retained.';
        } else if (!hostReporting) {
          readingMessage = 'Machine is not reporting, so there is no current reading.';
        } else if (sensor.status !== 'ok' || typeof sensor.value !== 'number') {
          readingMessage = 'No valid reading from this sensor.';
        } else {
          reading = formatTemperature(sensor.value, { decimals: 1 });
        }

        seen.add(resourceId);
        sensors.push({
          id: resourceId,
          name,
          displayName: name,
          rawName: sensorId,
          type: 'agentSensor' as const,
          resourceType: 'Machine Sensor',
          groupKey: agentResource.id,
          node: agentDisplayName,
          instance: chip,
          status: agentResource.status,
          // The default is presentation-only, so any stored entry is an
          // override: a saved 0 stays visible and removable.
          hasOverride: Boolean(override),
          note: override?.note,
          disabled: override?.disabled || false,
          thresholds: override?.thresholds || {},
          defaults: { temperature: 0 },
          presentationDefaults: true,
          subtitle: reading ? `${reading} · ${chip}` : chip,
          readingMessage,
        } satisfies TableResource);
      });
    });

    (props.overrides() ?? [])
      .filter((override) => override.type === 'agentSensor' && !seen.has(override.id))
      .forEach((override) => {
        const parsed = parseAgentSensorResourceId(override.id);
        const name = parsed?.sensorId || override.name || override.id;
        sensors.push({
          id: override.id,
          name,
          displayName: name,
          rawName: name,
          type: 'agentSensor' as const,
          resourceType: 'Machine Sensor',
          groupKey: parsed?.hostId || override.node || 'Unknown Machine',
          node: override.node || parsed?.hostId || 'Unknown Machine',
          instance: '',
          status: 'unknown',
          hasOverride: true,
          disabled: override.disabled || false,
          thresholds: override.thresholds || {},
          defaults: { temperature: 0 },
          presentationDefaults: true,
          note: override.note,
          readingMessage: 'Machine not found. Saved alert settings are retained.',
        } satisfies TableResource);
      });

    return sensors;
  }, []);

  const agentSensorsTotal = createMemo(() => allAgentSensorsWithOverrides().length);

  const agentSensorsWithOverrides = createMemo<TableResource[]>((prev = []) =>
    editingId() ? prev : filterMachineChildren(allAgentSensorsWithOverrides(), searchTerm()),
  );

  const agentSensorsGroupedByAgent = createMemo(() =>
    groupByMachineResource(agentSensorsWithOverrides()),
  );

  // One row per GPU a machine reports, plus every GPU with saved limits, on
  // the same terms as the sensors above: no defaults, and Off until set.
  const allAgentGPUsWithOverrides = createMemo<TableResource[]>((prev = []) => {
    if (editingId()) {
      return prev;
    }

    const gpuOverrides = (props.overrides() ?? []).filter(
      (override) => override.type === 'agentGPU',
    );
    const overridesMap = createOverridesMap(gpuOverrides);
    const seen = new Set<string>();
    const gpus: TableResource[] = [];
    const addRow = (row: {
      id: string;
      name: string;
      gpuId: string;
      groupKey: string;
      node: string;
      status: string;
      subtitle?: string;
      readingMessage?: string;
    }) => {
      const override = overridesMap.get(row.id);
      seen.add(row.id);
      gpus.push({
        id: row.id,
        name: row.name,
        displayName: row.name,
        rawName: row.gpuId,
        type: 'agentGPU' as const,
        resourceType: 'Machine GPU',
        groupKey: row.groupKey,
        node: row.node,
        status: row.status,
        hasOverride: Boolean(override),
        note: override?.note,
        disabled: override?.disabled || false,
        thresholds: override?.thresholds || {},
        defaults: { temperature: 0, gpu: 0, memory: 0 },
        presentationDefaults: true,
        subtitle: row.subtitle,
        readingMessage: row.readingMessage,
      } satisfies TableResource);
    };

    (props.agents ?? []).forEach((agentResource) => {
      const hostId = readString(agentResource.agent?.agentId) || hostActionId(agentResource);
      const row = {
        groupKey: agentResource.id,
        node: machineLabel(agentResource, machineQualifiers()),
        status: agentResource.status,
      };
      const hostReporting =
        agentResource.status !== 'offline' && agentResource.agent?.stale !== true;
      const reported = agentResource.agent?.sensors?.gpu ?? [];

      reported.forEach((gpu) => {
        const gpuId = gpu.id ?? '';
        const id = agentGPUResourceId(hostId, gpuId);
        if (!gpuId || seen.has(id)) return;
        const reading = hostReporting ? gpuReadingLabel(gpu) : '';
        addRow({
          ...row,
          id,
          gpuId,
          name: gpuLabel(gpu, reported),
          subtitle: reading || undefined,
          readingMessage: !hostReporting
            ? 'Machine is not reporting, so there is no current reading.'
            : reading
              ? undefined
              : 'No valid reading from this GPU.',
        });
      });

      gpuOverrides.forEach((override) => {
        const parsed = parseAgentGPUResourceId(override.id);
        if (parsed?.hostId !== hostId || seen.has(override.id)) return;
        addRow({
          ...row,
          id: override.id,
          gpuId: parsed.gpuId,
          name: `GPU ${parsed.gpuId}`,
          readingMessage: 'Not reported by this machine. Saved alert settings are retained.',
        });
      });
    });

    gpuOverrides.forEach((override) => {
      if (seen.has(override.id)) return;
      const parsed = parseAgentGPUResourceId(override.id);
      addRow({
        id: override.id,
        gpuId: parsed?.gpuId ?? override.id,
        name: override.name || override.id,
        groupKey: parsed?.hostId || override.node || 'Unknown Machine',
        node: override.node || parsed?.hostId || 'Unknown Machine',
        status: 'unknown',
        readingMessage: 'Machine not found. Saved alert settings are retained.',
      });
    });

    return gpus;
  }, []);

  const agentGPUsTotal = createMemo(() => allAgentGPUsWithOverrides().length);

  const agentGPUsWithOverrides = createMemo<TableResource[]>((prev = []) =>
    editingId() ? prev : filterMachineChildren(allAgentGPUsWithOverrides(), searchTerm()),
  );

  const agentGPUsGroupedByAgent = createMemo(() =>
    groupByMachineResource(agentGPUsWithOverrides()),
  );

  const agentGroupHeaderMeta = createMemo<Record<string, GroupHeaderMeta>>(() => {
    const meta: Record<string, GroupHeaderMeta> = {};
    const headers = (props.agents ?? []).map((agent) =>
      buildAgentHeaderMeta(agent, machineQualifiers()),
    );
    headers.forEach(({ headerMeta, keys }) => {
      keys.forEach((key: string) => {
        meta[key] = headerMeta;
      });
    });
    // Disks are grouped by shown name, which can be another machine's hostname.
    headers.forEach(({ headerMeta }) => {
      if (headerMeta.displayName) meta[headerMeta.displayName] = headerMeta;
    });
    return meta;
  });

  return {
    nodesWithOverrides,
    agentsWithOverrides,
    agentsTotal: () => allAgentsWithOverrides().length,
    agentDisksTotal,
    agentDisksWithOverrides,
    agentDisksGroupedByAgent,
    agentSensorsTotal,
    agentSensorsWithOverrides,
    agentSensorsGroupedByAgent,
    agentGPUsTotal,
    agentGPUsWithOverrides,
    agentGPUsGroupedByAgent,
    agentGroupHeaderMeta,
  };
}
