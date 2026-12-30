import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { getActionableAgentIdFromResource } from '@/utils/agentResources';
import { isAlertsDetectionEnabled } from '@/utils/alertsActivation';

const noAlertStyles = {
  rowClass: '',
  indicatorClass: '',
  badgeClass: '',
  hasAlert: false,
  alertCount: 0,
  severity: null as 'critical' | 'warning' | 'info' | null,
  hasPoweredOffAlert: false,
  hasNonPoweredOffAlert: false,
  hasUnacknowledgedAlert: false,
  unacknowledgedCount: 0,
  acknowledgedCount: 0,
  hasAcknowledgedOnlyAlert: false,
};

/**
 * The host an alert was raised under, on the connection that raised it.
 * Installations can reuse host names, so a name alone does not identify one.
 * `instances` are the labels a platform's alerts carry for that connection.
 */
interface AlertNodeScope {
  node: string;
  instances: readonly string[];
}

// TrueNAS alerts name no connection, and the producers spell the platform differently.
export const TRUENAS_ALERT_INSTANCES = ['TrueNAS', 'Truenas'] as const;

const alertIsOnNode = (alert: Alert, scope: AlertNodeScope | undefined): boolean =>
  scope !== undefined && alert.node === scope.node && scope.instances.includes(alert.instance);

// Get alert highlighting styles based on active alerts for a resource.
// When nodeMatch is provided, also includes alerts raised under that node
// (covers storage/topology/disk alerts that belong to a node but have a
// different resourceId than the node itself).
export const getAlertStyles = (
  resourceId: string | string[],
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
  nodeMatch?: AlertNodeScope,
) => {
  if (!alertsEnabled) {
    return noAlertStyles;
  }

  return getAlertStylesForAlerts(
    getAlertsForResource(
      Array.isArray(resourceId) ? resourceId : [resourceId],
      activeAlerts,
      alertsEnabled,
      nodeMatch,
    ),
  );
};

// Alert highlighting for a unified resource's row, from the open alerts its
// drawer lists under "Needs attention" (getAlertsForUnifiedResource). Matching
// by display name misses machines whose alerts are keyed on the agent or
// Docker host id, and a row that disagrees with its own drawer hides the
// problem until someone opens it.
export const getUnifiedResourceAlertStyles = (
  resource: Resource,
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
) => {
  if (!alertsEnabled) {
    return noAlertStyles;
  }

  return getAlertStylesForAlerts(
    getAlertsForUnifiedResource(resource, activeAlerts, alertsEnabled),
  );
};

// A guest filesystem's alert is raised on "<guest ID>-disk-<key>", which names no
// resource; the server records the guest it belongs to in its metadata.
const alertNamesResource = (alert: Alert, ids: ReadonlySet<string>): boolean => {
  const guestId = alert.metadata?.guestResourceId;
  return ids.has(alert.resourceId) || (typeof guestId === 'string' && ids.has(guestId));
};

export function getAlertStylesForAlerts(alertsForResource: Alert[]) {
  const unacknowledgedAlerts = alertsForResource.filter((alert) => !alert.acknowledged);
  const acknowledgedAlerts = alertsForResource.filter((alert) => alert.acknowledged);

  let highestSeverity: 'critical' | 'warning' | 'info' | null = null;
  let hasPoweredOffAlert = false;
  let hasNonPoweredOffAlert = false;

  unacknowledgedAlerts.forEach((alert) => {
    if (
      alert.level === 'critical' ||
      (alert.level === 'warning' && highestSeverity !== 'critical') ||
      (alert.level === 'info' && highestSeverity === null)
    ) {
      highestSeverity = alert.level;
    }

    if (alert.type === 'powered-off') {
      hasPoweredOffAlert = true;
    } else {
      hasNonPoweredOffAlert = true;
    }
  });

  const alertCount = alertsForResource.length;
  const unacknowledgedCount = unacknowledgedAlerts.length;
  const acknowledgedCount = acknowledgedAlerts.length;
  const hasUnacknowledgedAlert = unacknowledgedCount > 0;
  const hasAlert = alertCount > 0;

  if (highestSeverity === 'critical') {
    return {
      rowClass: 'bg-red-50 dark:bg-red-950/25 border-l-4 border-red-500 dark:border-red-400',
      indicatorClass: 'bg-red-500',
      badgeClass: 'bg-red-100 text-red-800 dark:bg-red-900/25 dark:text-red-200',
      hasAlert,
      alertCount,
      severity: 'critical' as const,
      hasPoweredOffAlert,
      hasNonPoweredOffAlert,
      hasUnacknowledgedAlert,
      unacknowledgedCount,
      acknowledgedCount,
      hasAcknowledgedOnlyAlert: !hasUnacknowledgedAlert && acknowledgedCount > 0,
    };
  }

  if (highestSeverity === 'warning') {
    return {
      rowClass:
        'bg-yellow-50 dark:bg-yellow-950/25 border-l-4 border-yellow-500 dark:border-yellow-400',
      indicatorClass: 'bg-yellow-500',
      badgeClass: 'bg-yellow-100 text-yellow-800 dark:bg-yellow-900/25 dark:text-yellow-200',
      hasAlert,
      alertCount,
      severity: 'warning' as const,
      hasPoweredOffAlert,
      hasNonPoweredOffAlert,
      hasUnacknowledgedAlert,
      unacknowledgedCount,
      acknowledgedCount,
      hasAcknowledgedOnlyAlert: !hasUnacknowledgedAlert && acknowledgedCount > 0,
    };
  }

  if (highestSeverity === 'info') {
    return {
      rowClass: 'bg-blue-50 dark:bg-blue-950/25 border-l-4 border-blue-500 dark:border-blue-400',
      indicatorClass: 'bg-blue-500',
      badgeClass: 'bg-blue-100 text-blue-800 dark:bg-blue-900/25 dark:text-blue-200',
      hasAlert,
      alertCount,
      severity: 'info' as const,
      hasPoweredOffAlert,
      hasNonPoweredOffAlert,
      hasUnacknowledgedAlert,
      unacknowledgedCount,
      acknowledgedCount,
      hasAcknowledgedOnlyAlert: !hasUnacknowledgedAlert && acknowledgedCount > 0,
    };
  }

  return {
    rowClass: '',
    indicatorClass: '',
    badgeClass: '',
    hasAlert,
    alertCount,
    severity: null,
    hasPoweredOffAlert,
    hasNonPoweredOffAlert,
    hasUnacknowledgedAlert,
    unacknowledgedCount,
    acknowledgedCount,
    hasAcknowledgedOnlyAlert: !hasUnacknowledgedAlert && acknowledgedCount > 0,
  };
}

export function getAlertsForResource(
  resourceIds: string[],
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
  nodeMatch?: AlertNodeScope,
): Alert[] {
  if (!alertsEnabled) return [];
  const ids = new Set(resourceIds.filter(Boolean));
  return Object.values(activeAlerts).filter(
    (alert) => alertNamesResource(alert, ids) || alertIsOnNode(alert, nodeMatch),
  );
}

const ALERT_LEVEL_RANK: Record<Alert['level'], number> = { critical: 0, warning: 1, info: 2 };

const sortAlertsBySeverity = (alerts: Alert[]): Alert[] =>
  alerts.sort(
    (a, b) =>
      (ALERT_LEVEL_RANK[a.level] ?? 3) - (ALERT_LEVEL_RANK[b.level] ?? 3) ||
      Date.parse(a.startTime) - Date.parse(b.startTime),
  );

// The alert keys one unified resource answers to. Alerts raised on the unified
// resource itself (provider incidents, availability, TrueNAS, vSphere,
// Kubernetes) carry its id; poller alerts carry the canonical primary id, the
// Proxmox source id or the metrics target (PBS, PMG, storage). A machine also
// answers to its agent ("agent:<id>") and Docker runtime ("docker:<id>") keys,
// and its components' alerts nest under those: "agent:<id>/disk:<mount>",
// "agent:<id>/raid:<device>", "docker:<id>/<container>".
const getUnifiedResourceAlertKeys = (
  resource: Resource,
): {
  exact: Set<string>;
  componentPrefixes: string[];
  localStorage?: { node: string; instances: string[] };
} => {
  const exact = new Set<string>();
  const add = (value: string | undefined) => {
    const trimmed = value?.trim();
    if (trimmed) exact.add(trimmed);
  };
  add(resource.id);
  add(resource.canonicalIdentity?.primaryId);
  resource.canonicalIdentity?.supersededIds?.forEach(add);
  add(resource.proxmox?.sourceId);
  add(resource.metricsTarget?.resourceId);
  // An agent raises its own storage's alerts on "agent:<id>/storage:<name>",
  // which is that storage's metrics target with the machine's prefix.
  if (resource.type === 'storage' && resource.metricsTarget?.resourceId?.includes('/storage:')) {
    add(`agent:${resource.metricsTarget.resourceId.trim()}`);
  }
  // PBS and PMG alerts are keyed on the instance id (internal/alerts pmg.go,
  // pbs.go), which the platform tables match too; the drawer must not depend
  // on a metrics target being set to find them.
  add(resource.pbs?.instanceId);
  add(resource.pmg?.instanceId);
  // The alert engine keys a Docker container's alerts on its host and
  // container ID ("docker:<host>/<container ID>"), or on its name when it has
  // no ID (internal/alerts DockerContainerResourceID).
  if (resource.type === 'app-container') {
    const dockerHostId = resource.docker?.hostSourceId?.trim();
    const containerId = resource.docker?.containerId?.trim();
    const containerName = resource.name?.trim().replace(/^\/+/, '');
    if (dockerHostId && containerId) add(`docker:${dockerHostId}/${containerId}`);
    else if (dockerHostId && containerName) add(`docker:${dockerHostId}/name:${containerName}`);
  }
  // And a Swarm service's on the host that reported it and the service ID.
  if (resource.type === 'docker-service') {
    const dockerHostId = resource.docker?.hostSourceId?.trim();
    const serviceId = resource.docker?.serviceId?.trim();
    if (dockerHostId && serviceId) add(`docker:${dockerHostId}/service/${serviceId}`);
  }

  const machine = new Set<string>();
  const componentPrefixes: string[] = [];
  let localStorage: { node: string; instances: string[] } | undefined;
  if (resource.type === 'agent' || resource.type === 'docker-host') {
    const agentId = getActionableAgentIdFromResource(resource);
    if (agentId) machine.add(agentId.startsWith('agent:') ? agentId : `agent:${agentId}`);
    // The backend writes the agent key of a machine reported through a linked
    // agent (a Proxmox node, a Docker host) into the canonical aliases.
    resource.canonicalIdentity?.aliases
      ?.filter((alias) => alias.startsWith('agent:'))
      .forEach((alias) => machine.add(alias));
    // Docker hosts are "docker-host" resources or agents with a Docker runtime;
    // the backend keys their alerts on the Docker host's source id.
    const dockerHostId =
      resource.docker?.hostSourceId?.trim() ||
      (resource.metricsTarget?.resourceType === 'docker-host'
        ? resource.metricsTarget.resourceId?.trim()
        : undefined);
    if (dockerHostId) machine.add(`docker:${dockerHostId}`);
    // A Proxmox node's physical disks raise health and wearout alerts on
    // "<instance>:<node>:disk:<device>" (ProxmoxPhysicalDiskAlertResourceID).
    const instance = resource.proxmox?.instance?.trim();
    const nodeName = resource.proxmox?.nodeName?.trim();
    if (instance && nodeName) componentPrefixes.push(`${instance}:${nodeName}:disk:`);
    // Its own storage (local, local-zfs) raises usage, offline and ZFS alerts
    // on the storage id under the node's name. Storage shared across a cluster
    // is recorded under "cluster", so it never matches one node. A clustered
    // connection records storage under the cluster's name, not its own, unless
    // another cluster shares that name; its alerts name no connection beyond it.
    if (nodeName) {
      localStorage = {
        node: nodeName,
        instances: [instance, resource.proxmox?.clusterName?.trim()].filter(
          (value): value is string => Boolean(value),
        ),
      };
    }
  }
  machine.forEach(add);
  componentPrefixes.push(...[...machine].map((key) => `${key}/`));
  return { exact, componentPrefixes, localStorage };
};

const isLocalStorageAlert = (
  alert: Alert,
  localStorage: { node: string; instances: string[] } | undefined,
): boolean => {
  if (!localStorage || alert.node !== localStorage.node) return false;
  const resourceType = alert.metadata?.resourceType;
  if (typeof resourceType !== 'string' || resourceType.trim().toLowerCase() !== 'storage') {
    return false;
  }
  return (
    localStorage.instances.length === 0 ||
    !alert.instance ||
    localStorage.instances.includes(alert.instance)
  );
};

/**
 * The resource IDs a unified resource's own alerts are raised on: its unified
 * id, the poller's source or metrics-target id, and a machine's "agent:<id>"
 * and "docker:<id>" keys. Alerts on its components nest under the latter.
 */
export const getUnifiedResourceAlertResourceIds = (resource: Resource): string[] => [
  ...getUnifiedResourceAlertKeys(resource).exact,
];

// A table of leaf resources only needs each resource's own alerts. Index the
// stream once so filtering an estate doesn't rescan every alert for every row.
export function indexOwnAlertsForUnifiedResources(
  resources: readonly Resource[],
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean,
): Map<string, Alert[]> {
  const matches = new Map<string, Alert[]>();
  if (!alertsEnabled) return matches;
  const byTarget = new Map<string, Alert[]>();
  for (const alert of Object.values(activeAlerts)) {
    const bucket = byTarget.get(alert.resourceId);
    if (bucket) bucket.push(alert);
    else byTarget.set(alert.resourceId, [alert]);
  }
  if (byTarget.size === 0) return matches;
  for (const resource of resources) {
    const alerts = getUnifiedResourceAlertResourceIds(resource).flatMap(
      (id) => byTarget.get(id) ?? [],
    );
    if (alerts.length) matches.set(resource.id, sortAlertsBySeverity(alerts));
  }
  return matches;
}

/**
 * Open alerts for one unified resource, read from the websocket's active
 * alert map, most severe first. This is the canonical source for a resource
 * drawer's "Needs attention" list: resources do not embed their alerts.
 */
export function getAlertsForUnifiedResource(
  resource: Resource,
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
): Alert[] {
  if (!alertsEnabled) return [];
  const { exact, componentPrefixes, localStorage } = getUnifiedResourceAlertKeys(resource);
  return sortAlertsBySeverity(
    Object.values(activeAlerts).filter(
      (alert) =>
        alertNamesResource(alert, exact) ||
        componentPrefixes.some((prefix) => alert.resourceId?.startsWith(prefix)) ||
        isLocalStorageAlert(alert, localStorage),
    ),
  );
}

/**
 * `getAlertsForUnifiedResource` for a page that asks it of every resource. The
 * alerts are read once, so a resource costs a few lookups instead of a pass
 * over all of them.
 */
export function createUnifiedResourceAlertLookup(
  activeAlerts: Record<string, Alert>,
): (resource: Resource) => Alert[] {
  const alerts = Object.values(activeAlerts);
  if (alerts.length === 0) return () => [];
  const lookup = createAlertLookup(alerts);
  return (resource) => {
    const { exact, componentPrefixes, localStorage } = getUnifiedResourceAlertKeys(resource);
    return sortAlertsBySeverity(lookup(exact, componentPrefixes, localStorage));
  };
}

// Guest rows and drawers need the same exact IDs and filesystem owners, in feed order.
export function createAlertLookup(alerts: Alert[]) {
  const byId = new Map<string, number[]>();
  const index = (id: unknown, at: number) => {
    if (typeof id !== 'string') return;
    const known = byId.get(id);
    if (known) known.push(at);
    else byId.set(id, [at]);
  };
  const targets = alerts.map((alert) => alert.resourceId);
  alerts.forEach((alert, at) => {
    index(targets[at], at);
    index(alert.metadata?.guestResourceId, at);
  });
  return (
    exact: Iterable<string>,
    componentPrefixes: string[] = [],
    localStorage?: ReturnType<typeof getUnifiedResourceAlertKeys>['localStorage'],
  ): Alert[] => {
    const found = new Set<number>();
    for (const id of exact) {
      if (id) byId.get(id)?.forEach((at) => found.add(at));
    }
    // Only machines have these, so few resources look at every alert.
    if (componentPrefixes.length > 0 || localStorage) {
      alerts.forEach((alert, at) => {
        if (
          componentPrefixes.some((prefix) => targets[at]?.startsWith(prefix)) ||
          isLocalStorageAlert(alert, localStorage)
        ) {
          found.add(at);
        }
      });
    }
    if (found.size === 0) return [];
    // Alerts that sort alike keep the order they came in.
    return [...found].sort((a, b) => a - b).map((at) => alerts[at]);
  };
}

/**
 * Alerts raised on the resource itself, not on anything nested under it (a
 * Docker host's containers and services, a machine's disks). A drawer chart
 * draws only these: a container's memory trigger is not its host's.
 */
export function getOwnAlertsForUnifiedResource(
  resource: Resource,
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
): Alert[] {
  if (!alertsEnabled) return [];
  const { exact } = getUnifiedResourceAlertKeys(resource);
  return Object.values(activeAlerts).filter((alert) => exact.has(alert.resourceId));
}

/**
 * What a Proxmox node's drawer lists: its own alerts and those of the guests it
 * hosts on this connection. `extraResourceIds` are further identities the node's
 * alerts may be keyed on.
 */
export function getAlertsForProxmoxNode(
  node: Resource,
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean | undefined = isAlertsDetectionEnabled(),
  extraResourceIds: string[] = [],
): Alert[] {
  if (!alertsEnabled) return [];
  const nodeName = node.proxmox?.nodeName?.trim() || node.name;
  const instance = node.proxmox?.instance?.trim();
  const byId = new Map<string, Alert>();
  for (const alert of [
    ...getAlertsForUnifiedResource(node, activeAlerts, alertsEnabled),
    ...getAlertsForResource(
      extraResourceIds,
      activeAlerts,
      alertsEnabled,
      instance ? { node: nodeName, instances: [instance] } : undefined,
    ),
  ]) {
    byId.set(alert.id, alert);
  }
  return sortAlertsBySeverity([...byId.values()]);
}
