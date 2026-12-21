import { Show, Suspense, lazy } from 'solid-js';
import { AlertDestinationsLoadingState } from '../AlertDestinationsLoadingState';
import type { AlertDestinationsTabStateProps } from '../useAlertDestinationsTabState';

export interface DestinationsTabProps extends AlertDestinationsTabStateProps {
  requestedRehearsalID?: () => string | undefined;
  hasUnsavedChanges?: () => boolean;
  setHasUnsavedChanges: (value: boolean) => void;
  setEmailConfig: (config: ReturnType<AlertDestinationsTabStateProps['emailConfig']>) => void;
  deadManPingUrl: () => string;
  setDeadManPingUrl: (value: string) => void;
  deadManSavedConfigured?: () => boolean;
  deadManStatusRefreshVersion?: () => number;
  pushMinimumSeverity: () => 'all' | 'critical';
  setPushMinimumSeverity: (value: 'all' | 'critical') => void;
}

const LazyDestinationsTabContent = lazy(() => import('./DestinationsTabContent'));

export function DestinationsTab(props: DestinationsTabProps) {
  return (
    <Show
      when={!props.isLoadingDestinations() && !props.isRetrying()}
      fallback={<AlertDestinationsLoadingState />}
    >
      {/* Delivery health remains readable independently of destination settings.
          The loaded tab hides saved details and editors on any settings error. */}
      <Suspense fallback={<AlertDestinationsLoadingState />}>
        <LazyDestinationsTabContent {...props} />
      </Suspense>
    </Show>
  );
}
