import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal, Show, type JSX } from 'solid-js';
import { ContainerUpdateReviewProvider } from '../ContainerUpdateReviewProvider';
import NetworkUpdateDialog from '../NetworkUpdateDialog';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import {
  ContainerUpdateBadge,
  UpdateButton,
  UpdateIcon,
} from '@/components/shared/ContainerUpdateBadge';
import {
  getUpdatePlanErrorMessage,
  hasContainerUpdateCheckedTime,
} from '@/components/shared/containerUpdateBadgeModel';
import { createTooltipSystem, hideTooltip } from '@/components/shared/Tooltip';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import {
  getContainerUpdateState,
  markContainerQueued,
  markContainerUpdateError,
  markContainerUpdateInconclusive,
  markContainerUpdateSuccess,
} from '@/stores/containerUpdates';

vi.mock('@/api/monitoring', () => ({
  MonitoringAPI: {},
}));

vi.mock('@/stores/containerUpdates', () => ({
  clearContainerUpdateState: vi.fn(),
  getContainerUpdateState: vi.fn(() => undefined),
  markContainerQueued: vi.fn(),
  markContainerUpdateError: vi.fn(),
  markContainerUpdateInconclusive: vi.fn(),
  markContainerUpdateSuccess: vi.fn(),
  updateStates: vi.fn(() => ({})),
}));

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: { getAction: vi.fn(), planAction: vi.fn() },
}));

let reportOutcome: (detail: never) => void;
vi.mock('@/features/actions/ActionReviewDialog', () => ({
  ActionReviewDialog: (props: {
    detail: { audit: { id: string } } | null;
    onClose: () => void;
    onChanged: (detail: never) => void;
  }) => (
    <div
      data-testid="action-review-fixture"
      onDblClick={() => props.onClose()}
      ref={() => (reportOutcome = props.onChanged)}
    >
      {props.detail?.audit.id}
    </div>
  ),
}));

vi.mock('@/stores/systemSettings', () => ({
  areSystemSettingsLoaded: () => true,
  shouldHideDockerUpdateActions: () => false,
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  hideTooltip();
  vi.mocked(getContainerUpdateState).mockReturnValue(undefined);
});

describe('ContainerUpdateBadge', () => {
  it('renders the error badge fallback when update detection fails', () => {
    render(() => (
      <ContainerUpdateBadge
        updateStatus={{
          updateAvailable: false,
          lastChecked: 0,
          error: 'request timed out',
        }}
      />
    ));

    expect(screen.getByText('Check failed')).toBeInTheDocument();
  });

  it('binds a service update review to its exact Compose source and proposed image', async () => {
    const change = {
      project: 'photos',
      service: 'api',
      mode: 'git' as const,
      sourceHash: 'reviewed',
      beforeImage: 'web:1',
      afterImage: 'web:1@sha256:next',
    };
    vi.mocked(ResourceActionsAPI.planAction).mockRejectedValueOnce(new Error('review refused'));
    render(() => (
      <UpdateButton
        resourceId="resource-1"
        agentId="runtime-east"
        containerId="web"
        containerName="web"
        composeUpdate={change}
        updateStatus={{ updateAvailable: true, lastChecked: 0 }}
      />
    ));
    fireEvent.click(await screen.findByRole('button', { name: /update/i }));
    await waitFor(() =>
      expect(ResourceActionsAPI.planAction).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceId: 'resource-1',
          capabilityName: 'update',
          params: {
            composeRuntime: 'runtime-east',
            composeProject: 'photos',
            composeService: 'api',
            sourceHash: 'reviewed',
            afterImage: change.afterImage,
          },
        }),
      ),
    );
  });

  it('explains a refused plan at the focused button without another activation', async () => {
    const [entry, setEntry] = createSignal<ReturnType<typeof getContainerUpdateState>>();
    vi.mocked(getContainerUpdateState).mockImplementation(entry);
    vi.mocked(markContainerUpdateError).mockImplementationOnce((_, __, message) => {
      setEntry({ state: 'error', startedAt: Date.now(), message });
    });
    vi.mocked(ResourceActionsAPI.planAction).mockRejectedValueOnce(new Error('Review refused'));
    const TooltipRoot = createTooltipSystem();
    render(() => (
      <>
        <TooltipRoot />
        <UpdateButton
          resourceId="resource-1"
          agentId="agent-1"
          containerId="web"
          containerName="web"
          updateStatus={{ updateAvailable: true, lastChecked: 0 }}
        />
      </>
    ));
    const trigger = screen.getByRole('button', { name: /update/i });
    trigger.focus();
    fireEvent.click(trigger);
    await waitFor(() =>
      expect(document.querySelector('[data-tooltip="true"]')).toHaveTextContent('Review refused'),
    );
    expect(trigger).toHaveFocus();
    fireEvent.keyDown(trigger, { key: 'Escape' });
    expect(document.querySelector('[data-tooltip="true"]')).toBeNull();
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledTimes(1);
  });

  it('reviews a fixed VPN group and explicitly opts in to a client image change', async () => {
    const members = ['gluetun', 'byparr', 'qbittorrent'].map((name, i) => ({
      id: name,
      name,
      image: name + ':latest',
      imageId: 'old',
      target: i === 1 ? undefined : 'new',
      running: true,
    }));
    vi.mocked(ResourceActionsAPI.planAction).mockRejectedValueOnce(new Error('Group changed'));
    const [revision, setRevision] = createSignal('first');
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="vpn"
        containerName="gluetun"
        resourceId="resource-1"
        networkUpdate={{ revision: revision(), members }}
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: /Update together/ }));
    const choice = await screen.findByRole('checkbox', { name: /qbittorrent/ });
    expect(screen.getByText(/15 minutes or more/)).toBeVisible();
    expect(choice).not.toBeChecked();
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
    const evidence = screen.getByText('qbittorrent:latest').closest('details');
    expect(evidence).toHaveTextContent('Current image ID old');
    expect(evidence).toHaveTextContent('Available digest new');
    fireEvent.click(choice);
    expect(evidence).toHaveTextContent('Proposed digest new');
    expect(evidence).not.toHaveTextContent('Available digest');
    const review = screen.getByRole('button', { name: 'Review update' });
    fireEvent.click(review);
    expect(await screen.findByRole('alert')).toHaveTextContent('Group changed');
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledWith(
      expect.objectContaining({
        params: {
          networkMembers: members.map(({ name, running, image, imageId, target }) => ({
            name,
            running,
            image,
            imageId,
            target: target ?? '',
          })),
          networkRevision: 'first',
          upgradeClients: 'qbittorrent',
        },
      }),
    );
    setRevision('second');
    expect(review).toBeDisabled();
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledTimes(1);
  });

  it('allows demo selections without exposing a plan or approval', () => {
    const close = vi.fn();
    const members = ['gluetun', 'client'].map((name) => ({
      id: name,
      name,
      image: name,
      imageId: 'old',
      target: 'new',
      running: true,
    }));
    render(() => (
      <NetworkUpdateDialog
        demo
        group={{ revision: 'example', members }}
        loading={false}
        changed={false}
        error=""
        onClose={close}
        returnFocus={() => undefined}
      />
    ));
    const choice = screen.getByRole('checkbox', { name: 'Update client image' });
    fireEvent.click(choice);
    expect(choice).toBeChecked();
    expect(screen.queryByRole('button', { name: 'Review update' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(close).toHaveBeenCalledOnce();
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
  });

  it('keeps the group action visible when Docker replaces the provider row', async () => {
    vi.mocked(ResourceActionsAPI.planAction).mockResolvedValueOnce({
      allowed: true,
      actionId: 'replace-group',
    } as never);
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: { id: 'replace-group', state: 'pending' },
    } as never);
    const [present, setPresent] = createSignal(true);
    const members = ['gluetun', 'client'].map((name) => ({
      id: name,
      name,
      image: name,
      imageId: 'old',
      target: 'new',
      running: true,
    }));
    render(() => (
      <ContainerUpdateReviewProvider>
        <Show when={present()}>
          <UpdateButton
            agentId="agent-1"
            containerId="vpn"
            containerName="gluetun"
            resourceId="resource-1"
            networkUpdate={{ revision: 'original', members }}
            updateStatus={{ updateAvailable: true, lastChecked: 1 }}
          />
        </Show>
      </ContainerUpdateReviewProvider>
    ));
    fireEvent.click(screen.getByRole('button', { name: /Update together/ }));
    fireEvent.click(await screen.findByRole('button', { name: 'Review update' }));
    const review = await screen.findByText('replace-group');
    setPresent(false);
    expect(screen.queryByRole('button', { name: /Update together/ })).toBeNull();
    expect(review).toBeInTheDocument();
    setPresent(true);
    expect(screen.getByText('replace-group')).toBe(review);
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledTimes(1);
  });

  it('keeps a single update review open after the update replaces its row', async () => {
    vi.mocked(ResourceActionsAPI.planAction).mockResolvedValueOnce({
      allowed: true,
      actionId: 'replace-one',
    } as never);
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: { id: 'replace-one', state: 'pending' },
    } as never);
    const [present, setPresent] = createSignal(true);
    render(() => (
      <ContainerUpdateReviewProvider>
        <Show when={present()}>
          <UpdateButton
            agentId="agent-1"
            containerId="web-old"
            containerName="web"
            resourceId="resource-1"
            updateStatus={{ updateAvailable: true, lastChecked: 1 }}
          />
        </Show>
      </ContainerUpdateReviewProvider>
    ));
    fireEvent.click(screen.getByRole('button', { name: /update/i }));
    const review = await screen.findByText('replace-one');
    setPresent(false);
    expect(screen.queryByRole('button', { name: /update/i })).toBeNull();
    expect(review).toBeInTheDocument();
  });

  it('renders the pinned badge instead of a failure for digest-pinned images', () => {
    render(() => (
      <ContainerUpdateBadge
        updateStatus={{
          updateAvailable: false,
          lastChecked: 0,
          error: 'digest-pinned image',
        }}
      />
    ));

    expect(screen.getByText('Pinned')).toBeInTheDocument();
    expect(screen.queryByText('Check failed')).not.toBeInTheDocument();
  });

  it('renders the pinned badge through the update button for digest-pinned images', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="backup"
        updateStatus={{
          updateAvailable: false,
          currentDigest: 'sha256:current',
          lastChecked: 0,
          error: 'digest-pinned image',
        }}
      />
    ));

    expect(screen.getByText('Pinned')).toBeInTheDocument();
    expect(screen.queryByText('Check failed')).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('renders the update action button when an update is available', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.getByRole('button', { name: /update/i })).toBeInTheDocument();
  });

  it('grows to a 44px phone target only where the caller asks for it', () => {
    const status = {
      updateAvailable: true,
      currentDigest: 'sha256:current',
      latestDigest: 'sha256:latest',
      lastChecked: 0,
    };
    const table = render(() => (
      <UpdateButton agentId="agent-1" containerId="c-1" containerName="web" updateStatus={status} />
    ));
    expect(screen.getByRole('button', { name: /update/i })).not.toHaveClass('max-sm:min-h-11');
    table.unmount();

    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="c-2"
        containerName="web"
        updateStatus={status}
        touchTarget
      />
    ));
    expect(screen.getByRole('button', { name: /update/i })).toHaveClass('max-sm:min-h-11');
  });

  it('shows update availability and host guidance without an action when the server refuses updates', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        actionReadiness={[
          {
            name: 'update',
            available: false,
            reasonCode: 'command_agent_disconnected',
            reason: 'The Pulse agent on this host is still on an older version.',
          },
        ]}
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.getByText('Update')).toBeInTheDocument();
    const status = screen.getByLabelText(
      'Update available. The Pulse agent on this host is still on an older version.',
    );
    fireEvent.click(status);
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
  });

  it('explains manual updates for network providers without sending a plan', () => {
    const reason = 'Replacing vpn alone would disconnect client.';
    render(() => (
      <UpdateButton
        agentId="host"
        containerId="vpn"
        containerName="vpn"
        resourceId="app-container:vpn"
        actionReadiness={[
          { name: 'update', available: false, reasonCode: 'docker_network_shared', reason },
        ]}
        updateStatus={{ updateAvailable: true, lastChecked: 0 }}
      />
    ));
    const status = screen.getByLabelText(`Update available. ${reason}`);
    expect(status).toHaveTextContent('Manual');
    fireEvent.click(status);
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
  });

  describe('on a touch screen', () => {
    const renderOnTouchScreen = (button: () => JSX.Element) => {
      vi.stubGlobal(
        'matchMedia',
        vi.fn().mockReturnValue({ matches: false, media: '(hover: hover) and (pointer: fine)' }),
      );
      const TooltipRoot = createTooltipSystem();
      render(() => (
        <>
          <TooltipRoot />
          {button()}
        </>
      ));
    };
    const tooltipText = () => document.body.querySelector('[data-tooltip="true"]')?.textContent;

    it('explains a locked update on a tap and dismisses the reason on scroll', () => {
      renderOnTouchScreen(() => (
        <UpdateButton
          agentId="agent-1"
          containerId="container-1"
          containerName="web"
          resourceId="resource-1"
          actionReadiness={[
            {
              name: 'update',
              available: false,
              reasonCode: 'command_agent_disconnected',
              reason: 'Docker / Podman command agent is not connected.',
            },
          ]}
          updateStatus={{
            updateAvailable: true,
            currentDigest: 'sha256:current',
            latestDigest: 'sha256:latest',
            lastChecked: 0,
          }}
        />
      ));

      fireEvent.click(
        screen.getByLabelText('Update available. Docker / Podman command agent is not connected.'),
      );

      expect(tooltipText()).toContain('Docker / Podman command agent is not connected.');
      fireEvent.scroll(window);
      expect(tooltipText()).toBeUndefined();
    });

    it('says why an update failed on a tap', () => {
      vi.mocked(getContainerUpdateState).mockReturnValue({
        state: 'error',
        startedAt: Date.now() - 1_000,
        message: 'Image pull timed out.',
      });
      renderOnTouchScreen(() => (
        <UpdateButton agentId="agent-1" containerId="container-1" containerName="web" />
      ));

      fireEvent.click(screen.getByRole('button', { name: /Update failed/ }));

      expect(tooltipText()).toContain('Image pull timed out.');
    });

    it('shows Check failed, Current, Pinned, read-only Update, and UpdateIcon details on tap without toggling a parent row', () => {
      const checkedAt = Date.now() - 3 * 3_600_000 - 60_000;
      const onRowClick = vi.fn();
      renderOnTouchScreen(() => (
        <div onClick={onRowClick}>
          <ContainerUpdateBadge
            updateStatus={{
              updateAvailable: false,
              lastChecked: checkedAt,
              error: 'registry unauthorized (401)',
            }}
          />
          <ContainerUpdateBadge
            showCurrent={true}
            updateStatus={{
              updateAvailable: false,
              currentDigest: 'sha256:0123456789abcdef',
              lastChecked: checkedAt,
            }}
          />
          <ContainerUpdateBadge
            updateStatus={{
              updateAvailable: false,
              lastChecked: 0,
              error: 'digest-pinned image',
            }}
          />
          <ContainerUpdateBadge
            updateStatus={{
              updateAvailable: true,
              currentDigest: 'sha256:0123456789abcdef',
              latestDigest: 'sha256:fedcba9876543210',
              lastChecked: checkedAt,
            }}
          />
          <UpdateIcon
            updateStatus={{
              updateAvailable: true,
              currentDigest: 'sha256:0123456789abcdef',
              latestDigest: 'sha256:fedcba9876543210',
              lastChecked: checkedAt,
            }}
          />
        </div>
      ));

      const failedBadge = screen.getByLabelText(
        /Update check failed: registry unauthorized \(401\)/,
      );
      fireEvent.click(failedBadge);
      expect(tooltipText()).toContain('registry unauthorized (401)');
      expect(tooltipText()).toContain('Checked 3 hours ago');

      const currentBadge = screen.getByLabelText(/Image is current/);
      fireEvent.click(currentBadge);
      expect(tooltipText()).toContain('Image is current');
      expect(tooltipText()).toContain('Checked 3 hours ago');

      const pinnedBadge = screen.getByLabelText(/pinned to a specific digest/i);
      fireEvent.click(pinnedBadge);
      expect(tooltipText()).toContain('pinned to a specific digest');

      const readOnlyUpdate = screen.getByLabelText(/Image update available/);
      fireEvent.click(readOnlyUpdate);
      expect(tooltipText()).toContain('Image update available');
      expect(tooltipText()).toContain('Checked 3 hours ago');

      const iconBadge = screen.getByLabelText(/^Update available Current:/);
      fireEvent.click(iconBadge);
      expect(tooltipText()).toContain('Update available');
      expect(tooltipText()).toContain('Checked 3 hours ago');

      expect(onRowClick).not.toHaveBeenCalled();
    });
  });

  it('shows and dismisses tooltips on keyboard focus, Enter/Space, and Escape for passive badges and update buttons', () => {
    vi.stubGlobal(
      'matchMedia',
      vi.fn().mockReturnValue({ matches: true, media: '(hover: hover) and (pointer: fine)' }),
    );
    const checkedAt = Date.now() - 2 * 3_600_000 - 60_000;
    const onRowClick = vi.fn();
    const TooltipRoot = createTooltipSystem();
    render(() => (
      <>
        <TooltipRoot />
        <div onClick={onRowClick}>
          <ContainerUpdateBadge
            updateStatus={{
              updateAvailable: false,
              lastChecked: checkedAt,
              error: 'registry 429',
            }}
          />
          <UpdateButton
            agentId="agent-1"
            containerId="container-kb"
            containerName="web"
            resourceId="resource-1"
            updateStatus={{
              updateAvailable: true,
              currentDigest: 'sha256:0123456789abcdef',
              latestDigest: 'sha256:fedcba9876543210',
              lastChecked: checkedAt,
            }}
          />
        </div>
      </>
    ));

    const tooltip = () => document.body.querySelector('[data-tooltip="true"]');
    const failedBadge = screen.getByLabelText(/Update check failed: registry 429/);
    expect(failedBadge).toHaveAttribute('tabindex', '0');
    fireEvent.focus(failedBadge);
    expect(tooltip()?.textContent).toContain('registry 429');
    fireEvent.keyDown(failedBadge, { key: 'Escape' });
    expect(tooltip()).toBeNull();

    fireEvent.keyDown(failedBadge, { key: 'Enter' });
    expect(tooltip()?.textContent).toContain('Checked 2 hours ago');
    expect(onRowClick).not.toHaveBeenCalled();
    fireEvent.blur(failedBadge);
    expect(tooltip()).toBeNull();

    const actionButton = screen.getByRole('button', { name: /Click to review and update/ });
    fireEvent.focus(actionButton);
    expect(tooltip()?.textContent).toContain('Click to review and update');
    expect(tooltip()?.textContent).toContain('Checked 2 hours ago');
    fireEvent.keyDown(actionButton, { key: 'Escape' });
    expect(tooltip()).toBeNull();
  });

  it('forwards touchTarget to passive read-only badges rendered through UpdateButton', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-touch"
        containerName="web"
        touchTarget
        updateStatus={{
          updateAvailable: false,
          lastChecked: 0,
          error: 'registry timeout',
        }}
      />
    ));

    expect(screen.getByText('Check failed').closest('[tabindex="0"]')).toHaveClass(
      'max-sm:min-h-11',
    );
  });

  it('ticks cached check ages live on passive badges and validates checked timestamps', () => {
    vi.useFakeTimers();
    try {
      const baseTime = Date.parse('2026-12-06T12:00:00.000Z');
      vi.setSystemTime(baseTime);
      const checkedAt = baseTime - 65_000;

      expect(
        hasContainerUpdateCheckedTime({ updateAvailable: false, lastChecked: checkedAt }),
      ).toBe(true);
      expect(hasContainerUpdateCheckedTime({ updateAvailable: false, lastChecked: 0 })).toBe(false);
      expect(
        hasContainerUpdateCheckedTime({
          updateAvailable: false,
          lastChecked: '0001-01-01T00:00:00Z' as unknown as number,
        }),
      ).toBe(false);

      render(() => (
        <ContainerUpdateBadge
          showCurrent={true}
          updateStatus={{
            updateAvailable: false,
            currentDigest: 'sha256:0123456789abcdef',
            lastChecked: checkedAt,
          }}
        />
      ));

      const badge = screen.getByText('Current').parentElement!;
      expect(badge.getAttribute('aria-label')).toContain('Checked 1 min ago');

      vi.advanceTimersByTime(60_000);
      expect(badge.getAttribute('aria-label')).toContain('Checked 2 mins ago');
    } finally {
      vi.useRealTimers();
    }
  });

  it('offers no update the server does not advertise', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="branch-vpn"
        resourceId="resource-1"
        updateNotOfferedReason="Docker inventory for this host is offline."
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.getByLabelText(/Docker inventory for this host is offline/)).toBeInTheDocument();
  });

  it('opens the inline enable-commands dialog when an admin clicks the locked update button', async () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="sonarr"
        resourceId="resource-1"
        actionReadiness={[
          {
            name: 'update',
            available: false,
            reasonCode: 'command_agent_disconnected',
            reason: 'Docker / Podman command agent is not connected.',
          },
        ]}
        hostName="Tower"
        hostCommandsEnabled={false}
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    const trigger = screen.getByRole('button', {
      name: 'Update available. Click to enable remote commands on Tower.',
    });
    expect(trigger).toHaveAttribute('aria-haspopup', 'dialog');
    fireEvent.click(trigger);

    expect(
      await screen.findByRole(
        'heading',
        { name: 'Enable remote commands on Tower' },
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  });

  it('links a locked update to the connection checks in Help when the command channel is down', () => {
    const rowClick = vi.fn();
    render(() => (
      <div onClick={rowClick}>
        <UpdateButton
          agentId="agent-1"
          containerId="container-1"
          containerName="jellyfin"
          resourceId="resource-1"
          actionReadiness={[
            {
              name: 'update',
              available: false,
              reasonCode: 'command_agent_disconnected',
              reason: 'Docker / Podman command agent is not connected.',
            },
          ]}
          hostName="omvfox"
          hostCommandsEnabled={true}
          touchTarget
          updateStatus={{
            updateAvailable: true,
            currentDigest: 'sha256:current',
            latestDigest: 'sha256:latest',
            lastChecked: 0,
          }}
        />
      </div>
    ));

    const link = screen.getByRole('link', {
      name: 'Update available. Command channel to omvfox is offline. Open Help for the connection checks.',
    });
    expect(link).toHaveAttribute('href', '/docs/DOCKER#command-agent-is-not-connected');
    expect(link).toHaveClass('max-sm:min-h-11');
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    // jsdom cannot navigate; the browser proof covers the routed navigation.
    link.addEventListener('click', (event) => event.preventDefault());
    fireEvent.click(link);
    expect(rowClick).not.toHaveBeenCalled();
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
  });

  it('keeps other locked updates as a passive badge without a Help link', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        actionReadiness={[
          {
            name: 'update',
            available: false,
            reasonCode: 'command_agent_disconnected',
            reason: 'Docker / Podman command agent is not connected.',
          },
        ]}
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(
      screen.getByLabelText('Update available. Docker / Podman command agent is not connected.'),
    ).toHaveAttribute('tabindex', '0');
  });

  it('keeps the button enabled when the update readiness entry is available', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        actionReadiness={[{ name: 'restart', available: false, reason: 'restart refused' }]}
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.getByRole('button', { name: /update/i })).not.toBeDisabled();
  });

  it('renders a visible current state when the checked image is up to date', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        compact={true}
        updateStatus={{
          updateAvailable: false,
          currentDigest: 'sha256:current',
          lastChecked: 0,
        }}
      />
    ));

    expect(screen.getByText('Current')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('renders a visible failed check state without exposing an update button', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        compact={true}
        updateStatus={{
          updateAvailable: false,
          lastChecked: 0,
          error: 'request timed out',
        }}
      />
    ));

    expect(screen.getByText('Check failed')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('names how old the registry check is on the current and failed-check badges', () => {
    const checkedAt = Date.now() - 3 * 3_600_000 - 60_000;
    render(() => (
      <>
        <ContainerUpdateBadge
          showCurrent={true}
          updateStatus={{
            updateAvailable: false,
            currentDigest: 'sha256:current',
            lastChecked: checkedAt,
          }}
        />
        <ContainerUpdateBadge
          updateStatus={{ updateAvailable: false, lastChecked: checkedAt, error: 'registry 429' }}
        />
      </>
    ));

    expect(screen.getByText('Current').parentElement).toHaveAttribute(
      'aria-label',
      'Image is current\nDigest: sha256:curre...\nChecked 3 hours ago',
    );
    expect(screen.getByText('Check failed').parentElement).toHaveAttribute(
      'aria-label',
      'Update check failed: registry 429\nChecked 3 hours ago',
    );
  });

  const closeRunningReview = async () => {
    vi.mocked(ResourceActionsAPI.planAction).mockResolvedValueOnce({
      allowed: true,
      actionId: 'running-one',
    } as never);
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: { id: 'running-one', state: 'pending' },
    } as never);
    render(() => (
      <ContainerUpdateReviewProvider>
        <UpdateButton
          agentId="agent-1"
          containerId="web-old"
          containerName="web"
          resourceId="resource-1"
          updateStatus={{ updateAvailable: true, lastChecked: 1 }}
        />
      </ContainerUpdateReviewProvider>
    ));
    fireEvent.click(screen.getByRole('button', { name: /update/i }));
    fireEvent.dblClick(await screen.findByText('running-one'));
    expect(screen.queryByText('running-one')).toBeNull();
  };

  it.each([[['executing']], [['approved', 'executing']]])(
    'marks the row as updating when its review is closed mid-update (%s)',
    async (states) => {
      vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue({
        audit: { id: 'running-one', state: states[0] },
      } as never);
      await closeRunningReview();
      if (states.length > 1) {
        await waitFor(() => expect(ResourceActionsAPI.getAction).toHaveBeenCalledTimes(2));
        expect(markContainerQueued).not.toHaveBeenCalled();
        vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue({
          audit: { id: 'running-one', state: 'executing' },
        } as never);
      }
      await waitFor(
        () => expect(markContainerQueued).toHaveBeenCalledWith('agent-1', 'web-old', 'running-one'),
        { timeout: 4000 },
      );
    },
  );

  it('keeps the reported outcome when the read after closing arrives late', async () => {
    let answer!: (detail: never) => void;
    vi.mocked(ResourceActionsAPI.getAction).mockReturnValue(
      new Promise((resolve) => (answer = resolve)),
    );
    await closeRunningReview();
    reportOutcome({ audit: { id: 'running-one', state: 'failed' } } as never);
    expect(markContainerUpdateError).toHaveBeenCalledOnce();
    answer({ audit: { id: 'running-one', state: 'executing' } } as never);
    await new Promise((resolve) => setTimeout(resolve));
    expect(markContainerQueued).not.toHaveBeenCalled();
  });

  it('records a re-read outcome for the container that was clicked', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'queued',
      startedAt: Date.now() - 60_000,
      actionId: 'action-1',
    });
    let answer!: (detail: never) => void;
    vi.mocked(ResourceActionsAPI.getAction).mockReturnValueOnce(
      new Promise((resolve) => (answer = resolve)),
    );
    const [containerId, setContainerId] = createSignal('container-1');
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId={containerId()}
        containerName="web"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: /outcome not yet known/i }));
    setContainerId('container-2');
    answer({ audit: { id: 'action-1', state: 'executing' } } as never);
    await waitFor(() =>
      expect(markContainerQueued).toHaveBeenCalledWith('agent-1', 'container-1', 'action-1'),
    );
  });

  it('keeps an audited update pending when the registry check no longer shows an update', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'queued',
      startedAt: Date.now() - 60_000,
      actionId: 'action-pending-1',
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue({
      audit: { id: 'action-pending-1', state: 'executing' },
    } as never);
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: false, currentDigest: 'sha256:current', lastChecked: 1 }}
      />
    ));

    const review = screen.getByRole('button', { name: /outcome not yet known/i });
    expect(review).toBeEnabled();
    expect(screen.getByText('Review action')).toBeVisible();
    expect(screen.queryByText('Current')).not.toBeInTheDocument();
    expect(markContainerUpdateSuccess).not.toHaveBeenCalled();

    fireEvent.click(review);
    await waitFor(() =>
      expect(ResourceActionsAPI.getAction).toHaveBeenCalledWith('action-pending-1'),
    );
    expect(await screen.findByTestId('action-review-fixture')).toHaveTextContent(
      'action-pending-1',
    );
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
    expect(markContainerUpdateSuccess).not.toHaveBeenCalled();
  });

  it('keeps an inconclusive audit reviewable instead of offering another update', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'inconclusive',
      startedAt: Date.now() - 3600_000,
      actionId: 'action-unknown-1',
    });
    vi.mocked(ResourceActionsAPI.getAction).mockRejectedValueOnce(new Error('offline'));
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));

    const review = screen.getByRole('button', { name: /outcome unknown/i });
    fireEvent.click(review);
    await waitFor(() =>
      expect(ResourceActionsAPI.getAction).toHaveBeenCalledWith('action-unknown-1'),
    );
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
    expect(screen.getByText('Review action')).toBeVisible();
    expect(screen.getByRole('button', { name: /Could not re-read the action/i })).toBeVisible();
  });

  it('keeps an operator-closed audit outcome unknown rather than showing an update failure', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'queued',
      startedAt: Date.now() - 60_000,
      actionId: 'action-pending-1',
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: {
        id: 'action-pending-1',
        state: 'failed',
        result: { actionResultV2: { execution: { reasonCode: 'operator_force_failed' } } },
      },
    } as never);
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /outcome not yet known/i }));
    await waitFor(() =>
      expect(markContainerUpdateInconclusive).toHaveBeenCalledWith(
        'agent-1',
        'container-1',
        'action-pending-1',
      ),
    );
    expect(markContainerUpdateError).not.toHaveBeenCalled();
    expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
  });

  it('uses explicit blue focus outlines on read-only locked update pills instead of dead outline-primary', () => {
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-locked"
        containerName="web"
        resourceId="resource-1"
        updateStatus={{
          updateAvailable: true,
          currentDigest: 'sha256:current',
          latestDigest: 'sha256:latest',
          lastChecked: 1,
        }}
        actionReadiness={[
          {
            name: 'update',
            available: false,
            reasonCode: 'stale_inventory',
            reason: 'Docker inventory for this host is stale.',
          },
        ]}
      />
    ));

    const pill = screen.getByText('Update').closest('[tabindex="0"]');
    expect(pill).not.toBeNull();
    expect(pill).toHaveClass(
      'focus-visible:outline-solid',
      'focus-visible:outline-2',
      'focus-visible:outline-offset-2',
      'focus-visible:outline-blue-500',
    );
    expect(pill).not.toHaveClass('focus-visible:outline-primary');
  });

  it('marks completed updates with inconclusive verification as inconclusive instead of success', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'queued',
      startedAt: Date.now() - 10_000,
      actionId: 'action-inconclusive-1',
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: {
        id: 'action-inconclusive-1',
        state: 'completed',
        result: {
          actionResultV2: {
            execution: { status: 'succeeded' },
            verification: {
              status: 'inconclusive',
              reasonCode: 'container_health_starting',
              summary: 'Health check is still starting.',
            },
          },
        },
      },
    } as never);
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="web"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /outcome not yet known/i }));
    await waitFor(() =>
      expect(markContainerUpdateInconclusive).toHaveBeenCalledWith(
        'agent-1',
        'container-1',
        'action-inconclusive-1',
      ),
    );
    expect(markContainerUpdateSuccess).not.toHaveBeenCalled();
  });

  it('surfaces the recorded execution failure summary on the row error state', async () => {
    vi.mocked(getContainerUpdateState).mockReturnValue({
      state: 'queued',
      startedAt: Date.now() - 10_000,
      actionId: 'action-failed-1',
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce({
      audit: {
        id: 'action-failed-1',
        state: 'failed',
        result: {
          actionResultV2: {
            execution: {
              status: 'failed',
              reasonCode: 'update_failed_rolled_back',
              summary: 'The update failed and the agent rolled back to the original container.',
            },
          },
        },
      },
    } as never);
    render(() => (
      <UpdateButton
        agentId="agent-1"
        containerId="container-1"
        containerName="gluetun"
        resourceId="resource-1"
        updateStatus={{ updateAvailable: true, lastChecked: 1 }}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /outcome not yet known/i }));
    await waitFor(() =>
      expect(markContainerUpdateError).toHaveBeenCalledWith(
        'agent-1',
        'container-1',
        'The update failed and the agent rolled back to the original container.',
      ),
    );
  });

  it('renders a passive read-only update badge instead of a clickable update button in read-only sessions', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });

    try {
      render(() => (
        <UpdateButton
          agentId="agent-1"
          containerId="container-1"
          containerName="web"
          resourceId="resource-1"
          updateStatus={{
            updateAvailable: true,
            currentDigest: 'sha256:current',
            latestDigest: 'sha256:latest',
            lastChecked: 0,
          }}
        />
      ));

      expect(screen.getByText('Update')).toBeInTheDocument();
      expect(screen.queryByRole('button')).not.toBeInTheDocument();
      expect(ResourceActionsAPI.planAction).not.toHaveBeenCalled();
    } finally {
      syncSessionPresentationPolicy({
        requiresAuth: false,
        settingsCapabilities: { infrastructureRead: true } as never,
      });
    }
  });

  it('keeps the locked update badge passive for settings:read-only tokens that cannot mint an install command', () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true } as never,
    });

    try {
      render(() => (
        <UpdateButton
          agentId="tower-1"
          containerId="container-1"
          containerName="gluetun"
          hostName="Tower"
          hostCommandsEnabled={false}
          resourceId="app-container:tower-1:gluetun"
          updateStatus={{
            updateAvailable: true,
            currentDigest: 'sha256:current',
            latestDigest: 'sha256:latest',
            lastChecked: 0,
          }}
          actionReadiness={[
            {
              name: 'update',
              available: false,
              reasonCode: 'host_commands_disabled',
              reason: 'Commands are not enabled on the Pulse agent on Tower.',
            },
          ]}
        />
      ));

      expect(screen.getByText('Update')).toBeInTheDocument();
      expect(
        document.querySelector('[data-enable-remote-commands-trigger="update"]'),
      ).not.toBeInTheDocument();
    } finally {
      syncSessionPresentationPolicy({
        requiresAuth: false,
        settingsCapabilities: { infrastructureRead: true } as never,
      });
    }
  });
});

describe('getUpdatePlanErrorMessage', () => {
  it('prefers the availability refusal reason over the generic message', () => {
    const error = Object.assign(new Error('Action execution is unavailable'), {
      details: {
        reasonCode: 'operation_receipt_unsupported',
        reason: 'The Pulse agent on this host is still on an older version.',
      },
    });

    expect(getUpdatePlanErrorMessage(error)).toBe(
      'The Pulse agent on this host is still on an older version.',
    );
  });

  it('falls back to the error message when no reason detail exists', () => {
    expect(getUpdatePlanErrorMessage(new Error('Pulse refused the update plan.'))).toBe(
      'Pulse refused the update plan.',
    );
  });

  it('falls back to a default when the error is empty', () => {
    expect(getUpdatePlanErrorMessage(new Error(''))).toBe('Failed to plan the update');
    expect(getUpdatePlanErrorMessage(null)).toBe('Failed to plan the update');
  });
});
