import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { SetupCompletionPanel } from '../SetupCompletionPanel';

vi.mock('@/utils/featureReleases', () => ({
  isFeatureAvailable: (feature: string) => feature === 'simpleStart',
}));
vi.mock('@/utils/apiClient', () => ({ apiFetchJSON: vi.fn().mockResolvedValue({}) }));

const state = { username: 'admin', password: 'secret-password', apiToken: 'setup-token' };

describe('last setup step with the simple start', () => {
  afterEach(cleanup);

  it('leaves one thing to do after saving the sign-in details', () => {
    const onComplete = vi.fn();
    render(() => (
      <SetupCompletionPanel state={state} onComplete={onComplete} connectedResourcesOverride={[]} />
    ));

    expect(screen.getByText('secret-password')).toBeInTheDocument();
    expect(screen.queryByText('Ways to connect')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Install Pulse Agent' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Choose what to monitor' }));
    expect(onComplete).toHaveBeenCalledWith('/start');
  });
});
