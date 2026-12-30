import { For, createEffect, createSignal, on } from 'solid-js';
import Server from 'lucide-solid/icons/server';

import { Card } from '@/components/shared/Card';
import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { DISK_TEMPERATURE_TYPE_FIELDS } from '@/features/alerts/thresholds/trueNASDiskTemperature';
import { getTemperatureSymbol, temperatureStore } from '@/utils/temperature';
import {
  fromTemperatureDisplayValue,
  getTemperatureDisplayBounds,
  toTemperatureDisplayValue,
} from './alertResourceTableModel';

const AGENT_THRESHOLD_COLUMNS = ['CPU %', 'Memory %', 'Disk %', 'Disk Temp °C'];
const DISK_TEMP_BY_TYPE_BOUNDS = { min: 1, max: 100 } as const;

export function ThresholdsTableAgentsResourcesSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;
  const tempSymbol = () => getTemperatureSymbol();
  const isFahrenheit = () => temperatureStore.unit() === 'fahrenheit';
  const diskTempBounds = () => getTemperatureDisplayBounds(DISK_TEMP_BY_TYPE_BOUNDS);
  const [diskTempDrafts, setDiskTempDrafts] = createSignal<Record<string, string | undefined>>({});

  createEffect(on(temperatureStore.unit, () => setDiskTempDrafts({}), { defer: true }));

  return (
    <ThresholdsTableResourceSection
      {...props}
      id="agents"
      title={state.sectionTitles.agents}
      resources={state.agentsWithOverrides}
      columns={AGENT_THRESHOLD_COLUMNS}
      icon={<Server class="h-5 w-5" />}
      typeKey="agent"
      emptyMessage={state.AGENT_THRESHOLDS_FILTER_EMPTY_STATE}
      globalDisableFlag={tableProps.disableAllAgents}
      onToggleGlobalDisable={() => tableProps.setDisableAllAgents(!tableProps.disableAllAgents())}
      showOfflineAlertsColumn={true}
      globalDisableOfflineFlag={tableProps.disableAllAgentsOffline}
      onToggleGlobalDisableOffline={() =>
        tableProps.setDisableAllAgentsOffline(!tableProps.disableAllAgentsOffline())
      }
      onToggleNodeConnectivity={state.toggleNodeConnectivity}
      defaults={tableProps.agentDefaults}
      factoryDefaults={tableProps.factoryAgentDefaults}
      setGlobalDefaults={tableProps.setAgentDefaults}
      afterTable={
        <Card padding="md" tone="card" class="mt-4">
          <h3 class="text-sm font-semibold text-base-content">Disk temperature by type</h3>
          <p class="mt-1 text-xs text-muted">
            Alert trigger in {tempSymbol()} for each disk type, for agent, TrueNAS and Proxmox
            disks. Warning colors start {isFahrenheit() ? '9°F' : '5°C'} below the trigger. A Disk
            Temp override on a host above replaces these for all of that host's disks, and a TrueNAS
            Disks value replaces them for TrueNAS disks.
          </p>
          <div class="mt-4 grid gap-4 sm:grid-cols-3">
            <For each={DISK_TEMPERATURE_TYPE_FIELDS}>
              {(field) => {
                const shownValue = () => {
                  const celsius = tableProps.diskTempByType[field.key];
                  return celsius !== undefined ? toTemperatureDisplayValue(celsius) : '';
                };
                return (
                  <div>
                    <label
                      for={`disk-temp-by-type-${field.key}`}
                      class="text-xs font-medium uppercase tracking-wide text-muted"
                    >
                      {field.label} {tempSymbol()}
                    </label>
                    <input
                      type="number"
                      min={diskTempBounds().min}
                      max={diskTempBounds().max}
                      id={`disk-temp-by-type-${field.key}`}
                      disabled={isReadOnly()}
                      value={diskTempDrafts()[field.key] ?? shownValue()}
                      onInput={(event) => {
                        if (isReadOnly()) return;
                        const raw = event.currentTarget.value;
                        setDiskTempDrafts((prev) => ({ ...prev, [field.key]: raw }));
                        const value = Number(raw);
                        const { min, max } = diskTempBounds();
                        if (raw.trim() === '' || !Number.isFinite(value) || value < min) return;
                        if (value > max) {
                          event.currentTarget.value = String(max);
                          setDiskTempDrafts((prev) => ({ ...prev, [field.key]: undefined }));
                        }
                        const normalized = Math.round(
                          fromTemperatureDisplayValue(
                            Math.min(value, max),
                            DISK_TEMP_BY_TYPE_BOUNDS,
                          ),
                        );
                        if (normalized === tableProps.diskTempByType[field.key]) return;
                        tableProps.setDiskTempByType((prev) => ({
                          ...prev,
                          [field.key]: normalized,
                        }));
                        tableProps.setHasUnsavedChanges(true);
                      }}
                      onBlur={(event) => {
                        // Emptied or rounded, the saved trigger still applies, so show it.
                        setDiskTempDrafts((prev) => ({ ...prev, [field.key]: undefined }));
                        event.currentTarget.value = String(shownValue());
                      }}
                      class="mt-1 w-full rounded-md border border-border bg-surface p-2 text-sm text-base-content focus:border-sky-500 focus:outline-hidden focus:ring-2 focus:ring-sky-200 dark:focus:border-sky-400 dark:focus:ring-sky-600"
                    />
                  </div>
                );
              }}
            </For>
          </div>
        </Card>
      }
    />
  );
}
