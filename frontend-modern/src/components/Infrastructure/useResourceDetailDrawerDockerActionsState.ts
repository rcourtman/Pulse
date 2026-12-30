import { createSignal, type Accessor } from 'solid-js';
import { MonitoringAPI } from '@/api/monitoring';

interface UseResourceDetailDrawerDockerActionsStateOptions {
  dockerHostSourceId: Accessor<string | null>;
}

const formatActionError = (error: unknown, fallback: string): string =>
  error instanceof Error && error.message ? error.message : fallback;

export const useResourceDetailDrawerDockerActionsState = (
  options: UseResourceDetailDrawerDockerActionsStateOptions,
) => {
  const [showDockerUpdateControls, setShowDockerUpdateControls] = createSignal(false);
  const [dockerActionError, setDockerActionError] = createSignal('');
  const [dockerActionNote, setDockerActionNote] = createSignal('');
  const [dockerActionBusy, setDockerActionBusy] = createSignal(false);

  const resetDockerActionFeedback = () => {
    setDockerActionError('');
    setDockerActionNote('');
  };

  const toggleDockerUpdateControls = () => {
    setShowDockerUpdateControls((value) => !value);
  };

  const queueDockerUpdateCheck = async () => {
    resetDockerActionFeedback();
    const hostId = options.dockerHostSourceId();
    if (!hostId) return false;
    try {
      setDockerActionBusy(true);
      await MonitoringAPI.checkDockerUpdates(hostId);
      setDockerActionNote('Check queued.');
      return true;
    } catch (error) {
      setDockerActionError(formatActionError(error, 'Failed to queue check'));
      return false;
    } finally {
      setDockerActionBusy(false);
    }
  };

  return {
    showDockerUpdateControls,
    dockerActionError,
    dockerActionNote,
    dockerActionBusy,
    toggleDockerUpdateControls,
    queueDockerUpdateCheck,
  };
};
