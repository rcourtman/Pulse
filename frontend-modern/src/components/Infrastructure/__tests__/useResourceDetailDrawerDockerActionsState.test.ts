import { createRoot, createSignal } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { useResourceDetailDrawerDockerActionsState } from '@/components/Infrastructure/useResourceDetailDrawerDockerActionsState';

const monitoringMock = vi.hoisted(() => ({
  checkDockerUpdates: vi.fn(),
}));

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: monitoringMock,
}));

describe('useResourceDetailDrawerDockerActionsState', () => {
  beforeEach(() => {
    monitoringMock.checkDockerUpdates.mockReset();
  });

  it('queues docker update checks through the dedicated action owner', async () => {
    monitoringMock.checkDockerUpdates.mockResolvedValue(undefined);

    const scope = createRoot((dispose) => {
      const [dockerHostSourceId] = createSignal<string | null>('host-1');
      return {
        dispose,
        state: useResourceDetailDrawerDockerActionsState({
          dockerHostSourceId,
        }),
      };
    });

    await scope.state.queueDockerUpdateCheck();

    expect(monitoringMock.checkDockerUpdates).toHaveBeenCalledWith('host-1');
    expect(scope.state.dockerActionNote()).toBe('Check queued.');
    scope.dispose();
  });
});
