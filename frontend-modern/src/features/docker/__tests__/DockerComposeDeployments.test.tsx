import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { DockerComposeDeployments } from '../DockerComposeDeployments';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: {
    listComposeDeployments: vi.fn(),
  },
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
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
  });
});
