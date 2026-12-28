import { Button } from '@/components/shared/Button';
import { getAlertResourceIncidentRefreshLabel } from '@/utils/alertIncidentPresentation';
import { getAlertTimelineFailureState } from '@/utils/alertOverviewPresentation';

interface IncidentRefreshButtonProps {
  loading: boolean;
  failed: boolean;
  refreshLabel?: string;
  onRefresh: () => void;
}

// Retry and Refresh repeat the same read. Keep one button mounted and
// focusable while it runs, including when earlier events are still visible.
export function IncidentRefreshButton(props: IncidentRefreshButtonProps) {
  const retry = () => props.failed && !props.loading;
  return (
    <Button
      size="xs"
      type="button"
      class="shrink-0 aria-disabled:opacity-50"
      classList={{ 'text-blue-700 dark:text-blue-300': retry() }}
      aria-label={retry() ? undefined : props.refreshLabel}
      aria-disabled={props.loading}
      aria-busy={props.loading}
      onClick={() => {
        if (!props.loading) props.onRefresh();
      }}
    >
      {retry()
        ? getAlertTimelineFailureState().actionLabel
        : getAlertResourceIncidentRefreshLabel(props.loading)}
    </Button>
  );
}
