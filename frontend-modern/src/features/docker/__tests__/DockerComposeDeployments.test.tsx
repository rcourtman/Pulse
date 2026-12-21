import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { DockerComposeDeployments } from '../DockerComposeDeployments';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: {
    listComposeDeployments: vi.fn(),
  },
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  syncSessionSettingsCapabilities({ requiresAuth: false });
});

describe('DockerComposeDeployments', () => {
  it('renders reviewed service deployment links with interactive blue and focus styling', async () => {
    vi.mocked(ResourceActionsAPI.listComposeDeployments).mockResolvedValueOnce({
      actions: [
        {
          id: 'act-deploy-1',
          state: 'completed',
          updatedAt: '2026-11-29T01:30:00Z',
          request: {
            params: {
              composeService: 'api',
              afterImage: 'ghcr.io/example/api:v2.4.1',
            },
          },
          result: {
            actionResultV2: {
              execution: { summary: 'Updated api service cleanly.' },
              compensation: {},
            },
          },
          composeObservation: {
            image: 'matched',
            endpoint: 'passed',
          },
        } as never,
      ],
    });

    const { container } = render(() => (
      <Router>
        <Route
          path="*"
          component={() => <DockerComposeDeployments runtime="host-1" project="document-ingest" />}
        />
      </Router>
    ));

    const details = container.querySelector('details')!;
    details.open = true;
    fireEvent(details, new Event('toggle'));

    const link = await screen.findByRole('link', { name: /api · completed/i });
    expect(link).toHaveClass(
      'text-blue-600',
      'dark:text-blue-400',
      'focus-visible:outline-blue-500',
    );
    expect(link).not.toHaveClass('text-primary');
    expect(screen.getByText('Completed')).toBeInTheDocument();
  });

  it('renders semantic badges, observation tones, live relative time, and guards invalid timestamps', async () => {
    const start = Date.parse('2026-12-06T14:20:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    try {
      vi.mocked(ResourceActionsAPI.listComposeDeployments).mockResolvedValueOnce({
        actions: [
          {
            id: 'act-deploy-failed',
            state: 'failed',
            updatedAt: new Date(start - 5 * 60_000).toISOString(),
            request: {
              params: {
                composeService: 'api',
                afterImage: 'ghcr.io/example/api:v2.5.0',
              },
            },
            result: {
              actionResultV2: {
                execution: { summary: 'Container exited with status 137.' },
                compensation: { summary: 'Rolled back to previous image.' },
              },
            },
            composeObservation: {
              image: 'not_running',
              endpoint: 'failed',
            },
          } as never,
          {
            id: 'act-deploy-pending',
            state: 'pending_approval',
            updatedAt: '',
            request: {
              params: {
                composeService: 'worker',
                afterImage: '',
              },
            },
            composeObservation: {
              image: 'different',
              endpoint: 'waiting',
            },
          } as never,
        ],
      });

      const { container } = render(() => (
        <Router>
          <Route
            path="*"
            component={() => <DockerComposeDeployments runtime="host-1" project="media-stack" />}
          />
        </Router>
      ));

      const details = container.querySelector('details')!;
      details.open = true;
      fireEvent(details, new Event('toggle'));

      expect(await screen.findByText('Approval required')).toBeInTheDocument();
      expect(screen.getByText('Failed')).toBeInTheDocument();
      expect(screen.queryByText(/pending approval/i)).not.toBeInTheDocument();
      expect(screen.queryByText(/invalid date/i)).not.toBeInTheDocument();
      expect(screen.getByText(/5 mins ago/)).toBeInTheDocument();

      const failedEndpoint = screen.getByText('An HTTP check failed on the reviewed deployment');
      expect(failedEndpoint.closest('p')).toHaveClass('text-red-700');

      const differentImage = screen.getByText('The service runs a different image digest');
      expect(differentImage.closest('p')).toHaveClass('text-amber-700');

      // Only one <time> element should render since the second record has an empty timestamp.
      expect(container.querySelectorAll('time')).toHaveLength(1);

      vi.advanceTimersByTime(60_000);
      expect(screen.getByText(/6 mins ago/)).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('surfaces real deployment read errors in an alert notice with retry', async () => {
    vi.mocked(ResourceActionsAPI.listComposeDeployments)
      .mockRejectedValueOnce(new Error('Action audit backend temporarily unavailable'))
      .mockResolvedValueOnce({ actions: [] });

    const { container } = render(() => (
      <Router>
        <Route
          path="*"
          component={() => <DockerComposeDeployments runtime="host-1" project="media-stack" />}
        />
      </Router>
    ));

    const details = container.querySelector('details')!;
    details.open = true;
    fireEvent(details, new Event('toggle'));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Action audit backend temporarily unavailable');

    await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(
      await screen.findByText('No reviewed service updates for this application.'),
    ).toBeInTheDocument();
    expect(ResourceActionsAPI.listComposeDeployments).toHaveBeenCalledTimes(2);
  });

  it('skips compose deployment reads and shows a calm restricted notice without action approval access', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { actionApprove: false } as never,
    });

    const { container } = render(() => (
      <Router>
        <Route
          path="*"
          component={() => <DockerComposeDeployments runtime="host-1" project="media-stack" />}
        />
      </Router>
    ));

    const details = container.querySelector('details')!;
    details.open = true;
    fireEvent(details, new Event('toggle'));

    expect(await screen.findByTestId('docker-compose-deployments-restricted')).toHaveTextContent(
      'Service deployment history requires administrator privileges or action approval access.',
    );
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /refresh observations/i })).not.toBeInTheDocument();
    expect(ResourceActionsAPI.listComposeDeployments).not.toHaveBeenCalled();
  });
});
