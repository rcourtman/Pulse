import { createEffect, createSignal, onCleanup, type Accessor } from 'solid-js';

import { AgentMetadataAPI, type SensorPreferences } from '@/api/agentMetadata';
import type { GuestDrawerHistoryGroupConfig } from '@/components/Workloads/guestDrawerModel';
import { agentSensorHistoryMetric } from '@/features/alerts/agentSensorIdentity';
import type { HostSensorSummary } from '@/types/api';
import {
  RESOURCE_METADATA_CHANGED_EVENT,
  type ResourceMetadataChangedDetail,
} from '@/utils/resourceMetadataEvents';

import { naturalCompare, type NativeSensorChipGroup } from './resourceDetailMappers';

// One per sensor that can keep history, apart from the CPU line's red.
const SENSOR_SERIES_COLORS = ['#3b82f6', '#f59e0b', '#10b981', '#8b5cf6', '#06b6d4', '#ec4899'];

const isTemperatureSensorId = (sensorId: string): boolean => /\/temp\d+$/.test(sensorId);

/** The chip groups without their fan rows. */
export const temperatureSensorGroups = (groups: NativeSensorChipGroup[]): NativeSensorChipGroup[] =>
  groups
    .map((group) => ({ ...group, rows: group.rows.filter((row) => isTemperatureSensorId(row.id)) }))
    .filter((group) => group.rows.length > 0);

export const hasTemperatureSensors = (groups: NativeSensorChipGroup[]): boolean =>
  groups.some((group) => group.rows.some((row) => isTemperatureSensorId(row.id)));

/** The sensor names and history choices saved for an agent; empty until read. */
export const createHostSensorPreferences = (
  agentId: Accessor<string>,
): Accessor<SensorPreferences> => {
  const [preferences, setPreferences] = createSignal<SensorPreferences>({});

  createEffect(() => {
    const id = agentId();
    setPreferences({});
    if (!id) return;

    let superseded = false;
    const handleMetadataChanged = (event: Event) => {
      const detail = (event as CustomEvent<ResourceMetadataChangedDetail>).detail;
      if (detail?.metadataKind !== 'agent' || detail.metadataId !== id) return;
      if (!detail.sensorPreferences) return;
      superseded = true;
      setPreferences(detail.sensorPreferences);
    };
    window.addEventListener(RESOURCE_METADATA_CHANGED_EVENT, handleMetadataChanged);
    void AgentMetadataAPI.getMetadata(id)
      .then((metadata) => {
        if (!superseded) setPreferences(metadata?.sensorPreferences ?? {});
      })
      .catch(() => {
        // Without saved choices the drawer shows the chip's own labels.
      });
    onCleanup(() => {
      superseded = true;
      window.removeEventListener(RESOURCE_METADATA_CHANGED_EVENT, handleMetadataChanged);
    });
  });

  return preferences;
};

/** Shows saved names in place of the chip's labels, which move to the title. */
export const withSensorNames = (
  groups: NativeSensorChipGroup[],
  preferences: SensorPreferences | undefined,
): NativeSensorChipGroup[] =>
  groups.map((group) => ({
    ...group,
    rows: group.rows.map((row) => {
      const name = preferences?.[row.id]?.name;
      return name ? { ...row, label: name, valueTitle: `${row.label} · ${row.valueTitle}` } : row;
    }),
  }));

/**
 * Adds the sensors chosen for history to the Thermals chart. A chosen sensor
 * that is no longer reported keeps its series, so its stored history stays.
 */
export const withSensorHistorySeries = (
  historyGroups: GuestDrawerHistoryGroupConfig[],
  sensorGroups: NativeSensorChipGroup[],
  preferences: SensorPreferences,
): GuestDrawerHistoryGroupConfig[] => {
  const chosen = Object.keys(preferences)
    .filter((id) => preferences[id].history)
    .sort(naturalCompare);
  if (chosen.length === 0) return historyGroups;

  const chipLabels = new Map(
    sensorGroups.flatMap((group) => group.rows.map((row) => [row.id, row.label] as const)),
  );
  const labels = chosen.map((id) => preferences[id].name || chipLabels.get(id) || id);
  return historyGroups.map((group) => {
    if (group.id !== 'thermals') return group;
    const taken = [...group.series.map((series) => series.label), ...labels];
    return {
      ...group,
      series: [
        ...group.series,
        ...chosen.map((id, index) => ({
          metric: agentSensorHistoryMetric(id),
          // Two NVMe drives can both report "Composite".
          label:
            labels[index] !== id && taken.filter((label) => label === labels[index]).length > 1
              ? `${labels[index]} (${id})`
              : labels[index],
          unit: group.unit,
          color: SENSOR_SERIES_COLORS[index % SENSOR_SERIES_COLORS.length],
        })),
      ],
    };
  });
};

/** Current readings of the chosen sensors, for the chart before any history is stored. */
export const getSensorCurrentMetrics = (
  sensors: HostSensorSummary | undefined,
  preferences: SensorPreferences,
): Record<string, number> => {
  const metrics: Record<string, number> = {};
  for (const sensor of sensors?.native ?? []) {
    if (
      preferences[sensor.id]?.history &&
      sensor.status === 'ok' &&
      typeof sensor.value === 'number' &&
      Number.isFinite(sensor.value)
    ) {
      metrics[agentSensorHistoryMetric(sensor.id)] = sensor.value;
    }
  }
  return metrics;
};
