import { Show, createMemo, createSignal, type Component } from 'solid-js';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';

import type { HistoryTimeRange } from '@/api/charts';
import {
  createHostSensorPreferences,
  getSensorCurrentMetrics,
  hasTemperatureSensors,
  withSensorHistorySeries,
} from '@/components/Infrastructure/hostSensorPreferences';
import { buildNativeSensorChipGroups } from '@/components/Infrastructure/resourceDetailMappers';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import { getDrawerHeaderActionButtonClass } from '@/components/shared/buttonModel';
import { DrawerSubjectHeading } from '@/components/shared/DrawerSubjectHeading';
import { ObjectDrawerCollapseButton } from '@/components/shared/ObjectDrawerHeader';
import { Subtabs } from '@/components/shared/Subtabs';
import { WebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { nodeOverrideIdCandidates } from '@/features/alerts/alertOverridesModel';
import { showsPatrolFor } from '@/features/patrol/patrolPresence';
import { PatrolTabLabel } from '@/features/patrol/PatrolTabLabel';
import { ResourcePatrolSection } from '@/features/patrol/ResourcePatrolSection';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { Alert, Disk, Node } from '@/types/api';
import type { DiskThresholdsResolver, MetricDisplayThresholds } from '@/utils/metricThresholds';
import { resolveHostFilesystemDiskThresholds } from '@/utils/resourceThresholds';
import { getNodeDisplayName } from '@/utils/nodes';
import { getSimpleStatusIndicator, type StatusIndicator } from '@/utils/status';

import { GUEST_DRAWER_HISTORY_DEFAULT_RANGE } from './guestDrawerModel';
import {
  createHistoryWindowControl,
  GuestDrawerHistoryRangeSelect,
} from './GuestDrawerHistoryRangeSelect';
import { NodeDrawerOverview } from './NodeDrawerOverview';
import {
  getNodeDrawerCurrentMetrics,
  getNodeDrawerHistoryGroups,
  getNodeDrawerHistoryTarget,
} from './nodeDrawerModel';

interface NodeDrawerProps {
  node: Node;
  readingState?: StatusIndicator & { lastKnown?: boolean };
  disks?: Disk[];
  diskThresholds?: DiskThresholdsResolver;
  temperatureThresholds?: MetricDisplayThresholds | null;
  alerts?: Alert[];
  /**
   * The node's own alerts, matched by its identities rather than by node
   * name. `alerts` also lists its guests'; only these describe its metrics.
   */
  ownAlerts?: Alert[];
  /** The node's web interface, the same link its table row opens. */
  webInterfaceUrl?: string;
  onClose?: () => void;
}

type NodeDrawerTab = 'overview' | 'patrol' | 'manage';

export const NodeDrawer: Component<NodeDrawerProps> = (props) => {
  const [activeTab, setActiveTab] = createSignal<NodeDrawerTab>('overview');
  const [historyRange, setHistoryRange] = createSignal<HistoryTimeRange>(
    GUEST_DRAWER_HISTORY_DEFAULT_RANGE,
  );
  const alertsActivation = useAlertsActivation();

  const headingId = () => `node-drawer-heading-${props.node.id}`;
  const displayName = createMemo(() => getNodeDisplayName(props.node));
  const historyTarget = createMemo(() => getNodeDrawerHistoryTarget(props.node));
  const sensorGroups = createMemo(() => buildNativeSensorChipGroups(props.node.sensors));
  // Sensor history is stored under the linked agent, which the charts read.
  const sensorAgentId = createMemo(() => {
    const target = historyTarget();
    return target?.resourceType === 'agent' && hasTemperatureSensors(sensorGroups())
      ? target.resourceId
      : '';
  });
  const sensorPreferences = createHostSensorPreferences(sensorAgentId);
  const historyGroups = createMemo(() =>
    withSensorHistorySeries(
      getNodeDrawerHistoryGroups(props.node),
      sensorGroups(),
      sensorPreferences(),
    ),
  );
  const currentMetrics = createMemo(() => ({
    ...getNodeDrawerCurrentMetrics(props.node),
    ...(props.node.sensorsStale
      ? {}
      : getSensorCurrentMetrics(props.node.sensors, sensorPreferences())),
  }));
  // The drawer lists alerts for the node's guests too; only the node's own
  // alerts describe the metrics on its charts.
  const ownAlerts = createMemo(() => {
    if (props.ownAlerts) return props.ownAlerts;
    const ids = new Set(nodeOverrideIdCandidates(props.node));
    return (props.alerts ?? []).filter((alert) => ids.has(alert.resourceId));
  });
  const headerIndicator = createMemo(
    () => props.readingState ?? getSimpleStatusIndicator(props.node.status),
  );
  const diskThresholds = createMemo<DiskThresholdsResolver>(() =>
    props.diskThresholds !== undefined
      ? props.diskThresholds
      : props.node.linkedAgentId && typeof alertsActivation.config === 'function'
        ? (disk: Disk) =>
            resolveHostFilesystemDiskThresholds(
              alertsActivation.config(),
              nodeOverrideIdCandidates(props.node),
              disk,
            )
        : alertsActivation.getMetricThresholds(
            'node',
            'disk',
            nodeOverrideIdCandidates(props.node),
          ),
  );
  const temperatureThresholds = createMemo(() =>
    props.temperatureThresholds !== undefined
      ? props.temperatureThresholds
      : alertsActivation.getMetricThresholds(
          'node',
          'temperature',
          nodeOverrideIdCandidates({ ...props.node, linkedAgentId: undefined }),
        ),
  );

  const historyWindow = createHistoryWindowControl();
  const showsPatrol = () => showsPatrolFor(props.node.id);

  return (
    <section class="space-y-2.5" aria-labelledby={headingId()} data-testid="node-drawer">
      <Subtabs
        ariaLabel="Node drawer sections"
        listClass="sm:gap-4"
        tabClass="sm:min-h-8 sm:py-1.5 sm:text-[13px]"
        value={activeTab()}
        onChange={(value) => setActiveTab(value as NodeDrawerTab)}
        tabs={[
          { value: 'overview', label: 'Overview' },
          ...(showsPatrol() ? [{ value: 'patrol', label: <PatrolTabLabel /> }] : []),
          { value: 'manage', label: 'Manage' },
        ]}
        leading={
          <DrawerSubjectHeading
            headingId={headingId()}
            title={displayName()}
            statusVariant={headerIndicator().variant}
            statusLabel={headerIndicator().label}
          />
        }
        trailing={
          <Show when={activeTab() === 'overview' && historyTarget()}>
            <GuestDrawerHistoryRangeSelect
              range={historyRange()}
              onRangeChange={setHistoryRange}
              windowControl={historyWindow}
            />
          </Show>
        }
        actions={
          <Show when={props.onClose || props.webInterfaceUrl?.trim()}>
            <>
              <Show when={props.webInterfaceUrl?.trim()}>
                <WebInterfaceLink
                  url={props.webInterfaceUrl}
                  ariaLabel={`Open web interface for ${displayName()}`}
                  class={getDrawerHeaderActionButtonClass()}
                >
                  <ExternalLinkIcon class="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Open</span>
                </WebInterfaceLink>
              </Show>
              <Show when={props.onClose}>
                {(onClose) => (
                  <ObjectDrawerCollapseButton
                    collapseLabel={`Collapse ${displayName()} details`}
                    onCollapse={onClose()}
                  />
                )}
              </Show>
            </>
          </Show>
        }
      />

      {/* Use CSS hidden instead of Show to avoid mount/unmount which causes scroll jumps.
          overflow-anchor: none prevents browser scroll anchoring from jumping when display toggles. */}
      <div class={`[overflow-anchor:none] ${activeTab() === 'overview' ? '' : 'hidden'}`}>
        <NodeDrawerOverview
          node={props.node}
          lastKnown={props.readingState?.lastKnown}
          disks={props.disks}
          diskThresholds={diskThresholds()}
          temperatureThresholds={temperatureThresholds()}
          alerts={props.alerts}
          historyTarget={historyTarget()}
          historyRange={historyRange()}
          historyWindow={historyWindow}
          historyGroups={historyGroups()}
          currentMetrics={currentMetrics()}
          historyEnabled={activeTab() === 'overview'}
          metricAlerts={ownAlerts()}
          sensorAgentId={sensorAgentId()}
          sensorPreferences={sensorPreferences()}
        />
      </div>

      <Show when={activeTab() === 'patrol'}>
        <ResourcePatrolSection resourceId={props.node.id} resourceName={displayName()} />
      </Show>

      <div class={`[overflow-anchor:none] ${activeTab() === 'manage' ? '' : 'hidden'}`}>
        <Show when={activeTab() === 'manage'}>
          <div data-testid="node-manage-tab">
            <Show when={props.node.haMaintenance}>
              <div
                class="mb-3 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800/70 dark:bg-amber-950/30 dark:text-amber-200"
                data-testid="node-ha-maintenance-notice"
              >
                <span class="font-medium">Proxmox HA maintenance mode active.</span> Node alerts and
                Patrol findings are suppressed automatically until maintenance ends in Proxmox.
              </div>
            </Show>
            <ResourceOperatorStateSection
              resourceId={props.node.id}
              resourceType="node"
              platformType="proxmox"
            />
          </div>
        </Show>
      </div>
    </section>
  );
};
