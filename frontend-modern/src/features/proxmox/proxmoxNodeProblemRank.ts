import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { getUnifiedResourceAlertStyles } from '@/utils/alerts';
import type { StatusIndicator } from '@/utils/status';

// The capped node preview hides every row past its limit, so the nodes an
// operator has to act on come first: offline, then critical alerts, then stale
// or degraded readings and warning alerts.
export const getProxmoxNodeProblemRank = (
  node: Resource,
  reading: Pick<StatusIndicator, 'variant'>,
  activeAlerts: Record<string, Alert>,
  alertsEnabled: boolean,
): number => {
  if (reading.variant === 'danger') return 0;
  const alerts = getUnifiedResourceAlertStyles(node, activeAlerts, alertsEnabled);
  if (alerts.hasUnacknowledgedAlert && alerts.severity === 'critical') return 1;
  if (reading.variant === 'warning') return 2;
  return alerts.hasUnacknowledgedAlert && alerts.severity === 'warning' ? 2 : 3;
};
