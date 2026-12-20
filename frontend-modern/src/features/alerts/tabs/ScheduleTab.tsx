import { Suspense, lazy } from 'solid-js';

import type {
  CooldownConfig,
  EscalationConfig,
  EscalationDestination,
  GroupingConfig,
  NotificationDeliveryTarget,
  QuietHoursConfig,
} from '../types';

export interface ScheduleTabProps {
  setHasUnsavedChanges: (value: boolean) => void;
  quietHours: () => QuietHoursConfig;
  setQuietHours: (value: QuietHoursConfig) => void;
  cooldown: () => CooldownConfig;
  setCooldown: (value: CooldownConfig) => void;
  grouping: () => GroupingConfig;
  setGrouping: (value: GroupingConfig) => void;
  initialNotify: () => NotificationDeliveryTarget;
  setInitialNotify: (value: NotificationDeliveryTarget) => void;
  notifyOnResolve: () => boolean;
  setNotifyOnResolve: (value: boolean) => void;
  escalation: () => EscalationConfig;
  setEscalation: (value: EscalationConfig) => void;
  escalationDestinations: () => EscalationDestination[];
  destinationsAvailable?: () => boolean;
  destinationsStatus?: () => 'ready' | 'loading' | 'error' | 'restricted';
  canWritePolicy?: () => boolean;
}

const LazyScheduleTabContent = lazy(() => import('./ScheduleTabContent'));

export function ScheduleTab(props: ScheduleTabProps) {
  return (
    <Suspense fallback={<div class="h-48" aria-hidden="true" />}>
      <LazyScheduleTabContent {...props} />
    </Suspense>
  );
}
