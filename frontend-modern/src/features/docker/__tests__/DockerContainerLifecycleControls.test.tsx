import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { createTooltipSystem, hideTooltip } from '@/components/shared/Tooltip';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Resource } from '@/types/resource';
import { DockerContainerLifecycleControls } from '../DockerContainerLifecycleControls';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: { getAction: vi.fn(), planAction: vi.fn() },
}));

vi.mock('@/features/actions/ActionReviewDialog', () => ({
  ActionReviewDialog: () => null,
}));

const AGENT_REFUSAL = 'Docker / Podman command agent is not connected.';

const refusedContainer = (): Resource =>
  ({
    id: 'app-container:docker-host:web',
    name: 'web',
    displayName: 'web',
    platformId: 'docker-1',
    platformType: 'docker',
    sourceType: 'agent',
    sources: ['docker'],
    status: 'running',
    type: 'app-container',
    lastSeen: 1_700_000_000_000,
    docker: {
      runtime: 'docker',
      agentId: 'agent-1',
      containerId: 'abc123',
      containerState: 'running',
    },
    actionReadiness: [
      {
        name: 'stop',
        available: false,
        reasonCode: 'command_agent_disconnected',
        reason: AGENT_REFUSAL,
      },
      {
        name: 'restart',
        available: false,
        reasonCode: 'command_agent_disconnected',
        reason: AGENT_REFUSAL,
      },
    ],
  }) as Resource;

const useTouchScreen = () =>
  vi.stubGlobal(
    'matchMedia',
    vi.fn().mockReturnValue({ matches: false, media: '(hover: hover) and (pointer: fine)' }),
  );

const tooltipText = () => document.body.querySelector('[data-tooltip="true"]')?.textContent ?? null;

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  hideTooltip();
});

describe('DockerContainerLifecycleControls without hover', () => {
  it('only plans a fresh start for the recovered client, after an explicit retry', async () => {
    const row = refusedContainer();
    row.status = 'stopped';
    row.docker = { ...row.docker, containerState: 'exited', vpnStart: 'ready' };
    row.capabilities = [{ name: 'start', platform: 'docker' }] as Resource['capabilities'];
    vi.mocked(ResourceActionsAPI.planAction).mockResolvedValueOnce({
      allowed: false,
      message: 'Changed',
    } as Awaited<ReturnType<typeof ResourceActionsAPI.planAction>>);
    useTouchScreen();
    const TooltipRoot = createTooltipSystem();
    const [client, setClient] = createSignal<Resource>({
      ...row,
      docker: { ...row.docker, vpnStart: 'waiting' },
      capabilities: [],
    });
    render(() => (
      <>
        <TooltipRoot />
        <DockerContainerLifecycleControls resource={client()} />
      </>
    ));
    fireEvent.click(screen.getByRole('button', { name: /Retry start unavailable/ }));
    expect(tooltipText()).toContain('Gluetun was not ready');
    setClient(row);
    expect(tooltipText()).toBeNull();
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: /Retry start for web/ }));
    await waitFor(() => expect(ResourceActionsAPI.planAction).toHaveBeenCalledTimes(1));
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledWith(
      expect.objectContaining({
        resourceId: row.id,
        capabilityName: 'start',
        params: {},
        reason: expect.stringContaining('Only this container'),
      }),
    );
    expect(ResourceActionsAPI.getAction).not.toHaveBeenCalled();
  });
  it('shows each reason once in the row menu', () => {
    render(() => <DockerContainerLifecycleControls resource={refusedContainer()} collapsed />);

    fireEvent.click(screen.getByRole('button', { name: 'Container actions for web' }));

    const menu = screen.getByRole('menu', { name: 'Container actions for web' });
    const reasons = menu.querySelector('[data-docker-lifecycle-disabled-reasons]') as HTMLElement;
    expect(Array.from(reasons.children).map((reason) => reason.textContent)).toEqual([
      'Container is already running.',
      AGENT_REFUSAL,
    ]);
    expect(menu).toHaveAttribute('aria-describedby', reasons.id);
    expect(
      within(menu).getByRole('menuitem', { name: `Stop unavailable: ${AGENT_REFUSAL}` }),
    ).toBeDisabled();
  });

  it('opens a menu with reasons upward when it does not fit below its row', async () => {
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(200);
    render(() => <DockerContainerLifecycleControls resource={refusedContainer()} collapsed />);

    const trigger = screen.getByRole('button', { name: 'Container actions for web' });
    const top = window.innerHeight - 48;
    vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue({
      right: 300,
      top,
      bottom: top + 28,
    } as DOMRect);
    fireEvent.click(trigger);

    await waitFor(() => expect(screen.getByRole('menu').style.top).toBe(`${top - 200 - 4}px`));
  });

  it('answers a tap on an unavailable action on the resource detail surface', () => {
    useTouchScreen();
    const TooltipRoot = createTooltipSystem();
    render(() => (
      <>
        <TooltipRoot />
        <DockerContainerLifecycleControls resource={refusedContainer()} surface="resource-detail" />
      </>
    ));

    const restart = screen.getByRole('button', { name: `Restart unavailable: ${AGENT_REFUSAL}` });
    expect(restart).toHaveAttribute('aria-disabled', 'true');
    expect(tooltipText()).toBeNull();

    fireEvent.click(restart);

    expect(tooltipText()).toBe(`Restart unavailable: ${AGENT_REFUSAL}`);
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();

    // A touch browser fires this as soon as the tooltip mounts.
    fireEvent.mouseLeave(restart);
    expect(tooltipText()).toBe(`Restart unavailable: ${AGENT_REFUSAL}`);

    fireEvent.pointerDown(document.body);
    expect(tooltipText()).toBeNull();
  });

  it('opens the enable-commands dialog from inline buttons and collapsed menu when commands are off', async () => {
    const host = {
      id: 'agent:tower-1',
      type: 'agent',
      name: 'tower',
      displayName: 'Tower',
      agent: {
        agentId: 'tower-1',
        hostname: 'tower',
        platform: 'linux',
        hostProfile: 'unraid',
        commandsEnabled: false,
      },
    } as unknown as Resource;
    const container = {
      ...refusedContainer(),
      parentId: 'agent:tower-1',
      actionReadiness: [
        {
          name: 'stop',
          available: false,
          reasonCode: 'host_commands_disabled',
          reason:
            'Commands are not enabled on the Pulse agent on Tower. To allow them, run the Pulse install command on Tower again with "Allow Pulse to run commands on this host" ticked.',
        },
        {
          name: 'restart',
          available: false,
          reasonCode: 'host_commands_disabled',
          reason:
            'Commands are not enabled on the Pulse agent on Tower. To allow them, run the Pulse install command on Tower again with "Allow Pulse to run commands on this host" ticked.',
        },
      ],
    } as Resource;

    const { unmount } = render(() => (
      <DockerContainerLifecycleControls resource={container} host={host} />
    ));

    const restart = screen.getByRole('button', {
      name: 'Restart unavailable: Remote commands are off on Tower. Click to enable.',
    });
    expect(restart).toHaveAttribute('aria-haspopup', 'dialog');
    fireEvent.click(restart);
    expect(
      await screen.findByRole(
        'heading',
        { name: 'Enable remote commands on Tower' },
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();

    unmount();

    render(() => <DockerContainerLifecycleControls resource={container} host={host} collapsed />);
    fireEvent.click(screen.getByRole('button', { name: 'Container actions for web' }));
    const menu = screen.getByRole('menu', { name: 'Container actions for web' });
    const reasons = menu.querySelector('[data-docker-lifecycle-disabled-reasons]') as HTMLElement;
    expect(Array.from(reasons.children).map((reason) => reason.textContent)).toEqual([
      'Container is already running.',
      'Remote commands are off on Tower.',
    ]);
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Enable remote commands' }));
    expect(
      await screen.findByRole('heading', { name: 'Enable remote commands on Tower' }),
    ).toBeInTheDocument();
  });

  it('hides lifecycle mutation controls in read-only sessions across table and drawer surfaces', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    try {
      const runnable = { ...refusedContainer(), actionReadiness: [] } as Resource;

      const { container, unmount } = render(() => (
        <DockerContainerLifecycleControls resource={runnable} />
      ));

      expect(container.querySelector('[data-docker-lifecycle-readonly="true"]')).toHaveTextContent(
        '—',
      );
      expect(screen.queryByRole('button')).not.toBeInTheDocument();
      expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();

      unmount();

      const drawerView = render(() => (
        <DockerContainerLifecycleControls resource={runnable} surface="resource-detail" />
      ));
      expect(drawerView.container.textContent).toBe('');
      expect(screen.queryByRole('button')).not.toBeInTheDocument();
    } finally {
      syncSessionPresentationPolicy({
        requiresAuth: false,
        settingsCapabilities: { infrastructureRead: true } as never,
      });
    }
  });

  it('hides Enable remote commands triggers for settings:read-only tokens without settings:write', () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true } as never,
    });

    try {
      const host = {
        id: 'agent:tower-1',
        type: 'agent',
        name: 'tower',
        displayName: 'Tower',
        agent: {
          agentId: 'tower-1',
          hostname: 'tower',
          platform: 'linux',
          hostProfile: 'unraid',
          commandsEnabled: false,
        },
      } as unknown as Resource;
      const container = {
        ...refusedContainer(),
        parentId: 'agent:tower-1',
        actionReadiness: [
          {
            name: 'stop',
            available: false,
            reasonCode: 'host_commands_disabled',
            reason: 'Commands are not enabled on the Pulse agent on Tower.',
          },
          {
            name: 'restart',
            available: false,
            reasonCode: 'host_commands_disabled',
            reason: 'Commands are not enabled on the Pulse agent on Tower.',
          },
        ],
      } as Resource;

      const { unmount } = render(() => (
        <DockerContainerLifecycleControls resource={container} host={host} />
      ));

      const restart = screen.getByRole('button', {
        name: 'Restart unavailable: Remote commands are off on Tower.',
      });
      expect(restart).toHaveAttribute('aria-disabled', 'true');
      expect(restart).not.toHaveAttribute('aria-haspopup', 'dialog');
      unmount();

      render(() => <DockerContainerLifecycleControls resource={container} host={host} collapsed />);
      fireEvent.click(screen.getByRole('button', { name: 'Container actions for web' }));
      const menu = screen.getByRole('menu', { name: 'Container actions for web' });
      expect(
        within(menu).queryByRole('menuitem', { name: 'Enable remote commands' }),
      ).not.toBeInTheDocument();
    } finally {
      syncSessionPresentationPolicy({
        requiresAuth: false,
        settingsCapabilities: { infrastructureRead: true } as never,
      });
    }
  });
});
