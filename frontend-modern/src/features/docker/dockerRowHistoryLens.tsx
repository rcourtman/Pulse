import { Show, createMemo, createSignal, type Accessor, type JSX } from 'solid-js';

import {
  MetricHistoryRangeSegmentedControl,
  MetricHoverModeSegmentedControl,
} from '@/components/Workloads/MetricDisplayModeSegmentedControl';
import { MetricMiniSparkline } from '@/components/Workloads/MetricMiniSparkline';
import {
  useMetricHistoryRangePreference,
  useMetricHoverModePreference,
} from '@/components/Workloads/metricHistoryPreferences';
import { MetricBarWithHistory, createRowHistoryLens } from '@/components/Workloads/rowHistoryLens';
import {
  createRowMetricHistoryQueue,
  type RowMetricHistoryTarget,
} from '@/components/Workloads/rowMetricHistoryQueue';
import {
  TEMPERATURE_SPARKLINE_UNIT,
  getMetricSparklineSeriesFromChartData,
  hasRenderableMetricSeries,
  type HostTableMetric,
} from '@/components/Workloads/workloadMetricHistoryModel';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import type { Resource } from '@/types/resource';
import { formatCpuPercent, formatPercent } from '@/utils/format';
import { formatTemperature } from '@/utils/temperature';

import { getDockerHostDrawerHistoryTarget } from './dockerHostDrawerModel';

const METRICS: Record<
  HostTableMetric,
  { label: string; unit: string; format: (value: number) => string }
> = {
  cpu: { label: 'CPU', unit: '%', format: formatCpuPercent },
  memory: { label: 'memory', unit: '%', format: formatPercent },
  disk: { label: 'disk', unit: '%', format: formatPercent },
  temperature: {
    label: 'temperature',
    unit: TEMPERATURE_SPARKLINE_UNIT,
    format: (value) => formatTemperature(value, { decimals: 1 }),
  },
};

export const dockerHostHistoryTarget = (host: Resource): RowMetricHistoryTarget | null => {
  const target = getDockerHostDrawerHistoryTarget(host);
  return target && { rowId: host.id, ...target };
};

export const dockerContainerHistoryTarget = (
  container: Resource,
): RowMetricHistoryTarget | null => {
  const resourceType = container.metricsTarget?.resourceType;
  const resourceId = container.metricsTarget?.resourceId?.trim();
  return resourceType && resourceId ? { rowId: container.id, resourceType, resourceId } : null;
};

/**
 * The Docker overview's History hover. It keeps the Row hover and range choices
 * saved for the workloads tables, and reads one row's own history when that row
 * is hovered or focused: nothing before the first hover, and no other row. A
 * phone has no hover, so there it stays off.
 */
export const createDockerHistoryLens = () => {
  const [hoverMode, setHoverMode] = useMetricHoverModePreference();
  const [range, setRange] = useMetricHistoryRangePreference();
  const [activeTarget, setActiveTarget] = createSignal<RowMetricHistoryTarget | null>(null);
  const { isMobile } = useBreakpoint();
  const enabled = () => hoverMode() === 'history' && !isMobile();
  const history = createRowMetricHistoryQueue<RowMetricHistoryTarget>({
    range,
    onDemand: enabled,
    activeRow: activeTarget,
    targetFor: (target) => target,
  });
  return {
    hoverMode,
    setHoverMode,
    range,
    setRange,
    enabled,
    setActiveTarget,
    getHistory: history.getHistory,
  };
};

export type DockerHistoryLens = ReturnType<typeof createDockerHistoryLens>;

export const createDockerRowHistory = (options: {
  lens: DockerHistoryLens | undefined;
  target: Accessor<RowMetricHistoryTarget | null>;
  /** Stopped, offline and stale rows keep their last values instead. */
  live: Accessor<boolean>;
  metrics: readonly HostTableMetric[];
  name: Accessor<string>;
}) => {
  const seriesFor = (metric: HostTableMetric) => {
    const target = options.target();
    return getMetricSparklineSeriesFromChartData(
      target ? options.lens?.getHistory(target)?.metrics : undefined,
      metric,
    );
  };
  const row = createRowHistoryLens({
    enabled: () => Boolean(options.lens?.enabled()) && options.live(),
    hasHistory: () =>
      options.metrics.some((metric) => hasRenderableMetricSeries(seriesFor(metric))),
    onPreview: () => options.lens?.setActiveTarget(options.target()),
    onPreviewEnd: () => options.lens?.setActiveTarget(null),
  });
  return { ...row, seriesFor, name: options.name };
};

/** One metric cell: its resting reading, or this row's history while hovered. */
export const DockerRowHistoryMetric = (props: {
  history: ReturnType<typeof createDockerRowHistory>;
  metric: HostTableMetric;
  /** The current reading; without one the cell keeps saying so. */
  value: number | undefined;
  /** Names what the line measures when the cell's own label is not enough. */
  label?: string;
  children: JSX.Element;
}) => {
  const metric = () => METRICS[props.metric];
  const valueLabel = createMemo(() =>
    props.value === undefined ? undefined : metric().format(props.value),
  );
  return (
    <MetricBarWithHistory
      preview={props.history.visible() && props.value !== undefined}
      bar={props.children}
    >
      <MetricMiniSparkline
        series={props.history.seriesFor(props.metric)}
        unit={metric().unit}
        valueLabel={valueLabel()}
        formatValue={metric().format}
        title={`${props.history.name()} ${props.label ?? metric().label} history`}
        cursorRatio={props.history.cursorRatio()}
        onCursorRatioChange={props.history.setCursorRatio}
      />
    </MetricBarWithHistory>
  );
};

const ViewOption = (props: { label: string; children: JSX.Element }) => (
  <div>
    <div class="mb-1.5 text-[10px] font-semibold uppercase tracking-wide text-muted">
      {props.label}
    </div>
    {props.children}
  </div>
);

/** The lens choices in the containers toolbar's View menu. */
export const DockerHistoryViewOptions = (props: { lens: DockerHistoryLens }) => (
  <>
    <ViewOption label="Row hover">
      <MetricHoverModeSegmentedControl
        value={props.lens.hoverMode()}
        onChange={props.lens.setHoverMode}
      />
    </ViewOption>
    <Show when={props.lens.enabled()}>
      <ViewOption label="History range">
        <MetricHistoryRangeSegmentedControl
          range={props.lens.range()}
          onRangeChange={props.lens.setRange}
        />
      </ViewOption>
    </Show>
  </>
);
