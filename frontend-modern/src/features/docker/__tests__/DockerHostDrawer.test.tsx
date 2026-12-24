import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Resource } from '@/types/resource';

import { DockerHostDrawer } from '../DockerHostDrawer';

vi.mock('../DockerHostDrawerOverview', () => ({
  DockerHostDrawerManagement: () => null,
  DockerHostDrawerOverview: (props: { historyGroups?: { id: string }[] }) => (
    <div data-testid="history-groups">
      {props.historyGroups?.map((group) => group.id).join(', ')}
    </div>
  ),
}));

const makeHost = (gpu: { id: string; temperatureCelsius?: number }[]): Resource =>
  ({
    id: 'agent:docker-1',
    name: 'docker-1',
    displayName: 'docker-1',
    platformType: 'docker',
    status: 'online',
    type: 'agent',
    lastSeen: Date.now(),
    agent: { agentId: 'docker-1', sensors: { gpu } },
    docker: { hostname: 'docker-1' },
  }) as unknown as Resource;

afterEach(cleanup);

describe('DockerHostDrawer history charts', () => {
  it('charts the GPU only on a host that has one', () => {
    render(() => <DockerHostDrawer host={makeHost([{ id: 'gpu-0', temperatureCelsius: 61 }])} />);
    expect(screen.getByTestId('history-groups')).toHaveTextContent(/gpu/i);
    cleanup();
    render(() => <DockerHostDrawer host={makeHost([])} />);
    expect(screen.getByTestId('history-groups')).not.toHaveTextContent(/gpu/i);
  });
});
