import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { UpdatePlan } from '@/api/updates';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';

// Mutable mock state shared across the hoisted vi.mock factories below.
const { mock, getUpdatePlanMock, copyToClipboardMock } = vi.hoisted(() => ({
  getUpdatePlanMock: vi.fn(),
  copyToClipboardMock: vi.fn(),
  mock: {
    runtimeBuild: 'community' as string,
    hostedMode: false,
    deploymentType: 'systemd' as string,
    dockerUpdate: undefined as
      | {
          version: string;
          image: string;
          imageDigest: string;
          loginCommand?: string;
          composePullCommand: string;
          composeUpCommand: string;
        }
      | undefined,
    releaseNotes: '',
    plan: {
      canAutoUpdate: true,
      requiresRoot: false,
      rollbackSupport: false,
      instructions: [] as string[],
    } as UpdatePlan,
  },
}));

// runtime.build is the binary-edition signal (business-hooks presence), which
// is what UpdateBanner keys the Pro paths off of.
vi.mock('@/stores/license', () => ({
  runtimeCapabilities: () => ({
    hosted_mode: mock.hostedMode,
    runtime: { build: mock.runtimeBuild },
  }),
}));

vi.mock('@/stores/updates', () => ({
  updateStore: {
    updateInfo: () => ({
      available: true,
      currentVersion: '6.0.0',
      latestVersion: '6.1.0',
      releaseNotes: mock.releaseNotes,
      releaseDate: '',
      downloadUrl:
        'https://github.com/rcourtman/Pulse/releases/download/v6.1.0/pulse-v6.1.0-linux-amd64.tar.gz',
      isPrerelease: false,
      isMajorUpgrade: false,
      dockerUpdate: mock.dockerUpdate,
    }),
    versionInfo: () => ({ version: '6.0.0', deploymentType: mock.deploymentType }),
    isUpdateVisible: () => true,
    dismissUpdate: vi.fn(),
    applyUpdate: vi.fn(() => Promise.resolve(true)),
  },
}));

vi.mock('@/api/updates', () => ({
  UpdatesAPI: {
    getUpdatePlan: (...args: unknown[]) => getUpdatePlanMock(...args),
  },
}));

vi.mock('@/utils/clipboard', () => ({
  copyToClipboard: (...args: unknown[]) => copyToClipboardMock(...args),
}));

vi.mock('./UpdateConfirmationModal', () => ({
  UpdateConfirmationModal: () => null,
}));

import { UpdateBanner } from './UpdateBanner';

const PORTAL_URL = 'https://pulserelay.pro/download.html';

getUpdatePlanMock.mockImplementation(() => Promise.resolve(mock.plan));
copyToClipboardMock.mockResolvedValue(true);

afterEach(() => {
  cleanup();
  mock.runtimeBuild = 'community';
  mock.hostedMode = false;
  mock.deploymentType = 'systemd';
  mock.dockerUpdate = undefined;
  mock.releaseNotes = '';
  mock.plan = {
    canAutoUpdate: true,
    requiresRoot: false,
    rollbackSupport: false,
    instructions: [],
    readiness: undefined,
  };
  syncSessionPresentationPolicy({
    requiresAuth: false,
    settingsCapabilities: { systemSettingsRead: true } as never,
    presentationPolicy: {
      demoMode: false,
      readOnly: false,
      hideCommercial: false,
      hideUpgrade: false,
    },
  });
  getUpdatePlanMock.mockReset();
  getUpdatePlanMock.mockImplementation(() => Promise.resolve(mock.plan));
  copyToClipboardMock.mockReset();
  copyToClipboardMock.mockResolvedValue(true);
});

describe('UpdateBanner Pro edition update paths', () => {
  it('keeps in-app apply for the Pro binary on auto-updatable deployments', async () => {
    mock.runtimeBuild = 'pro';

    render(() => <UpdateBanner />);

    // The Pro binary updates from the license server download broker, so the
    // in-app apply affordance must render once the plan resolves.
    expect(await screen.findByRole('button', { name: 'Apply Update' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Private Release Access/ })).not.toBeInTheDocument();
  });

  it('explains the private release source when the Pro banner is expanded', async () => {
    mock.runtimeBuild = 'pro';

    render(() => <UpdateBanner />);
    await screen.findByRole('button', { name: 'Apply Update' });
    fireEvent.click(screen.getByTitle('Show more'));

    expect(screen.getByText(/private Pulse Pro build from the license server/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply Update Automatically' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Private Release Access/ })).not.toBeInTheDocument();
  });

  it('routes non-auto-updatable Pro deployments to the portal', async () => {
    mock.runtimeBuild = 'pro';
    mock.plan = {
      canAutoUpdate: false,
      requiresRoot: false,
      rollbackSupport: false,
      instructions: [],
    };

    render(() => <UpdateBanner />);

    const portalLink = await screen.findByRole('link', { name: /Private Release Access/ });
    expect(portalLink).toHaveAttribute('href', PORTAL_URL);
    expect(screen.queryByRole('button', { name: /Apply Update/ })).not.toBeInTheDocument();
  });

  it('shows the portal steps (archive + .sshsig) for manual Pro deployments when expanded', async () => {
    mock.runtimeBuild = 'pro';
    mock.plan = {
      canAutoUpdate: false,
      requiresRoot: false,
      rollbackSupport: false,
      instructions: [],
    };

    render(() => <UpdateBanner />);
    await screen.findByRole('link', { name: /Private Release Access/ });
    fireEvent.click(screen.getByTitle('Show more'));

    expect(screen.getByText('Pulse Pro update')).toBeInTheDocument();
    expect(screen.getByText(/install\.sh --archive/)).toBeInTheDocument();
    expect(screen.getByText(/\.sshsig/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Apply Update/ })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Open Private Release Access/ })).toHaveAttribute(
      'href',
      PORTAL_URL,
    );
  });

  it('shows digest-pinned docker commands for Pro docker deployments when expanded', async () => {
    const digest = 'sha256:' + 'ab'.repeat(32);
    const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
    mock.runtimeBuild = 'pro';
    mock.plan = {
      canAutoUpdate: false,
      requiresRoot: false,
      rollbackSupport: false,
      instructions: [],
    };
    mock.dockerUpdate = {
      version: 'v6.1.0',
      image: 'registry.pulserelay.pro/pulse/pulse-pro',
      imageDigest: digest,
      composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
      composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
    };

    render(() => <UpdateBanner />);
    await screen.findByRole('link', { name: /Private Release Access/ });
    fireEvent.click(screen.getByTitle('Show more'));

    expect(screen.getByText('Pulse Pro update')).toBeInTheDocument();
    expect(screen.getByText(`PULSE_IMAGE='${pinnedRef}' docker compose pull`)).toBeInTheDocument();
    expect(screen.getByText(`PULSE_IMAGE='${pinnedRef}' docker compose up -d`)).toBeInTheDocument();
    // The binary archive steps and community image must not appear for a
    // Docker Pro deployment with broker commands available.
    expect(screen.queryByText(/install\.sh --archive/)).not.toBeInTheDocument();
    expect(screen.queryByText(/docker pull rcourtman\/pulse/)).not.toBeInTheDocument();
  });

  it('keeps the in-app apply button for the community binary', async () => {
    mock.runtimeBuild = 'community';

    render(() => <UpdateBanner />);

    // Apply appears once the (async) update plan resolves with canAutoUpdate.
    expect(await screen.findByRole('button', { name: 'Apply Update' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Private Release Access/ })).not.toBeInTheDocument();
  });
});

describe('UpdateBanner on native hosts and LXC with an update helper', () => {
  it('waits for the plan before directing the user to Apply Update', async () => {
    mock.deploymentType = 'proxmoxve';

    render(() => <UpdateBanner />);

    expect(screen.queryByText(/signed Pulse installer/i)).toBeNull();
    expect(await screen.findByRole('button', { name: 'Apply Update' })).toBeInTheDocument();
    expect(
      screen.getByText('Use Apply Update here. Avoid legacy community update helpers.'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/ProxmoxVE LXC/i)).toBeNull();
    expect(screen.queryByText(/type 'update' in console/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByTitle('Show more'));
    expect(screen.getByText(/Safe upgrade:/)).toBeInTheDocument();
  });

  it('keeps manual instructions accurate on native hosts with the same helper', async () => {
    mock.deploymentType = 'proxmoxve';
    mock.plan.canAutoUpdate = false;
    render(() => <UpdateBanner />);

    const advice = 'Use the signed Pulse installer. Avoid legacy community update helpers.';
    expect(await screen.findByText(advice)).toBeInTheDocument();
    expect(screen.queryByText(/ProxmoxVE LXC/i)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Apply Update' })).toBeNull();
  });
});

describe('UpdateBanner release-note preview', () => {
  it("shows customer-facing What's improved bullets in the expanded banner", async () => {
    mock.releaseNotes = `# Pulse v6.4.0-rc.2 Release Notes

Infrastructure views stay fast and predictable as your environment grows.

## What's improved

- **Faster infrastructure views** — Tables stay responsive as estates grow.
- **Lighter realtime updates** — Pages do less work when resources change.

## Fixes

- Saved API keys are no longer returned to the browser.
`;

    render(() => <UpdateBanner />);
    await screen.findByRole('button', { name: 'Apply Update' });
    fireEvent.click(screen.getByTitle('Show more'));

    expect(await screen.findByText("What's new in v6.1.0")).toBeInTheDocument();
    expect(screen.getByText(/Faster infrastructure views/)).toBeInTheDocument();
    expect(screen.getByText(/Lighter realtime updates/)).toBeInTheDocument();
    expect(screen.queryByText(/Saved API keys/)).not.toBeInTheDocument();
  });
});

describe('UpdateBanner upgrade readiness checks', () => {
  it('blocks in-app apply and surfaces blocked checks when readiness is blocked', async () => {
    mock.plan = {
      canAutoUpdate: true,
      requiresRoot: false,
      rollbackSupport: true,
      instructions: ['Restart Pulse now.'],
      readiness: {
        status: 'blocked',
        summary: 'Resolve 1 blocked upgrade check before installing this update.',
        checks: [
          {
            id: 'server-update-path',
            status: 'pass',
            title: 'Server update path',
            summary: 'Automatic install and rollback support are available for this deployment.',
          },
          {
            id: 'agent-token-scopes',
            status: 'blocked',
            title: 'Agent token scopes',
            summary: 'All loaded agent reporting tokens are expired.',
            details: [
              'Create or refresh an agent install token before relying on agent reconnect.',
            ],
          },
        ],
      },
    };

    render(() => <UpdateBanner />);

    expect(await screen.findByText('Update blocked')).toBeInTheDocument();
    // On a phone the arrow alone leads to the checks.
    expect(screen.getByText('Update blocked')).toHaveClass('max-sm:hidden');
    expect(screen.getByRole('button', { name: 'Review checks' })).toHaveClass('max-sm:hidden');
    expect(screen.getByTitle('Show more')).not.toHaveClass('max-sm:hidden');
    expect(screen.queryByRole('button', { name: 'Apply Update' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Review checks' }));

    const panel = screen.getByTestId('update-readiness-panel');
    expect(panel).toHaveAttribute('role', 'alert');
    expect(
      within(panel).getByText('Resolve 1 blocked upgrade check before installing this update.'),
    ).toBeInTheDocument();
    expect(within(panel).getByText('Agent token scopes')).toBeInTheDocument();
    expect(
      within(panel).getByText('All loaded agent reporting tokens are expired.'),
    ).toBeInTheDocument();
    expect(
      within(panel).getByText(
        'Create or refresh an agent install token before relying on agent reconnect.',
      ),
    ).toBeInTheDocument();

    // Blocked checks appear before passing checks so operators see the blocker first.
    const items = within(panel).getAllByRole('listitem');
    expect(items[0]).toHaveTextContent('Agent token scopes');
    expect(items[0]).toHaveTextContent('Blocked');

    const installBlockedButton = screen.getByRole('button', { name: 'Install blocked' });
    expect(installBlockedButton).toBeDisabled();
    expect(screen.queryByText('Restart Pulse now.')).toBeNull();
    expect(
      screen.queryByRole('button', { name: 'Apply Update Automatically' }),
    ).not.toBeInTheDocument();
  });

  it.each(['community', 'pro'])(
    'shows recovery before Docker replacement for %s',
    async (edition) => {
      mock.runtimeBuild = edition;
      mock.deploymentType = 'docker';
      if (edition === 'pro') {
        mock.dockerUpdate = {
          version: 'v6.1.0',
          image: 'registry.pulserelay.pro/pulse/pulse-pro',
          imageDigest: 'sha256:' + 'ab'.repeat(32),
          composePullCommand: 'docker compose pull',
          composeUpCommand: 'docker compose up -d',
        };
      }
      mock.plan = {
        canAutoUpdate: false,
        requiresRoot: false,
        rollbackSupport: false,
        instructions: ['docker pull rcourtman/pulse:v6.1.0'],
        readiness: {
          status: 'blocked',
          summary: 'Protect your data before installing.',
          checks: [
            {
              id: 'container-data-persistence',
              status: 'blocked',
              title: 'Container data persistence',
              summary: 'Replacing this container will erase your Pulse data.',
              details: [
                'Keep this container.',
                'With Pulse safely stopped, copy everything in /data to a private volume.',
                'Mount the copy at /data and check your history before updating.',
              ],
            },
          ],
        },
      };

      render(() => <UpdateBanner />);

      const review = await screen.findByRole('button', { name: 'Review checks' });
      expect(screen.getByText('Move Pulse data before updating')).toBeVisible();
      expect(screen.queryByText('Manual steps required')).toBeNull();
      fireEvent.click(review);

      const panel = screen.getByTestId('update-readiness-panel');
      expect(panel).toHaveAttribute('role', 'alert');
      expect(within(panel).getByText('Container data persistence')).toBeInTheDocument();
      expect(
        within(panel).getByText('Replacing this container will erase your Pulse data.'),
      ).toBeVisible();
      const steps = within(panel).getByText('Keep this container.').closest('ul')!;
      expect(
        within(steps)
          .getAllByRole('listitem')
          .map((item) => item.textContent),
      ).toEqual([
        'Keep this container.',
        'With Pulse safely stopped, copy everything in /data to a private volume.',
        'Mount the copy at /data and check your history before updating.',
      ]);
      expect(
        screen.queryByText(/docker pull|docker compose up|pull image and recreate/),
      ).toBeNull();
      expect(screen.getByRole('link', { name: 'How to move your Docker data' })).toHaveAttribute(
        'href',
        expect.stringContaining('AUTO_UPDATE#docker'),
      );
    },
  );

  it.each(['manual', 'systemd', 'proxmoxve'])(
    'displays %s guidance as text instead of copyable commands',
    async (type) => {
      mock.deploymentType = type;
      mock.plan = {
        canAutoUpdate: type !== 'manual',
        requiresRoot: true,
        rollbackSupport: true,
        instructions: ['Verify the signature before stopping Pulse.'],
      };
      render(() => <UpdateBanner />);
      await screen.findByText(type === 'manual' ? 'Manual steps required' : 'Apply Update');
      fireEvent.click(screen.getByTitle('Show more'));
      expect(screen.getByText('Verify the signature before stopping Pulse.')).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Copy step 1 command' })).toBeNull();
    },
  );

  it('offers the configured pull only when the Docker plan has no data warning', async () => {
    mock.deploymentType = 'docker';
    mock.plan = {
      canAutoUpdate: false,
      requiresRoot: false,
      rollbackSupport: true,
      instructions: ['docker pull local/pulse:6.1.0', 'Use the original Compose file.'],
      readiness: { status: 'ready', summary: 'Ready', checks: [] },
    };
    render(() => <UpdateBanner />);
    expect(await screen.findByText('Manual steps required')).toHaveClass('max-sm:hidden');
    fireEvent.click(screen.getByRole('button', { name: /show.*details/i }));
    expect(screen.getByText('docker pull local/pulse:6.1.0')).toBeVisible();
    expect(screen.getByText('Use the original Compose file.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Copy step 2 command' })).toBeNull();
  });

  it('keeps the collapsed banner clean when all readiness checks pass', async () => {
    mock.plan = {
      canAutoUpdate: true,
      requiresRoot: false,
      rollbackSupport: true,
      instructions: [],
      readiness: {
        status: 'ready',
        summary: 'Upgrade checks passed for this Pulse instance.',
        checks: [
          {
            id: 'server-update-path',
            status: 'pass',
            title: 'Server update path',
            summary: 'Automatic install and rollback support are available for this deployment.',
          },
        ],
      },
    };

    render(() => <UpdateBanner />);

    expect(await screen.findByRole('button', { name: 'Apply Update' })).toBeInTheDocument();
    expect(screen.queryByText('Update blocked')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /upgrade warning/i })).not.toBeInTheDocument();

    fireEvent.click(screen.getByTitle('Show more'));
    expect(screen.getByText('Upgrade checks passed for this Pulse instance.')).toBeInTheDocument();
  });
});

describe('UpdateBanner plan recovery, copy feedback, and accessibility', () => {
  it('surfaces update plan fetch errors and retries cleanly', async () => {
    getUpdatePlanMock
      .mockRejectedValueOnce(new Error('Update planner timed out'))
      .mockResolvedValueOnce({
        canAutoUpdate: true,
        requiresRoot: false,
        rollbackSupport: true,
        instructions: [],
      });

    render(() => <UpdateBanner />);

    expect(await screen.findByText('Update check incomplete')).toBeInTheDocument();
    const expandButton = screen.getByRole('button', { name: 'Show update details' });
    expect(expandButton).toHaveAttribute('aria-controls', 'update-banner-details');
    expect(expandButton).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(expandButton);
    expect(expandButton).toHaveAttribute('aria-expanded', 'true');
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Could not load update instructions or upgrade checks');
    expect(alert).toHaveTextContent('Update planner timed out');

    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }));
    expect(
      await screen.findByRole('button', { name: 'Apply Update Automatically' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('copies Pro Docker commands with feedback and surfaces clipboard failures', async () => {
    const digest = 'sha256:' + 'cd'.repeat(32);
    const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
    mock.runtimeBuild = 'pro';
    mock.plan = {
      canAutoUpdate: false,
      requiresRoot: false,
      rollbackSupport: false,
      instructions: [],
    };
    mock.dockerUpdate = {
      version: 'v6.1.0',
      image: 'registry.pulserelay.pro/pulse/pulse-pro',
      imageDigest: digest,
      composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
      composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
    };

    render(() => <UpdateBanner />);
    await screen.findByRole('link', { name: /Private Release Access/ });
    fireEvent.click(screen.getByTitle('Show more'));

    const pullCopy = screen.getByRole('button', { name: 'Copy Docker pull command' });
    fireEvent.click(pullCopy);
    expect(copyToClipboardMock).toHaveBeenCalledWith(mock.dockerUpdate.composePullCommand);
    expect(
      await screen.findByRole('button', { name: 'Copied Docker pull command' }),
    ).toBeInTheDocument();

    copyToClipboardMock.mockResolvedValueOnce(false);
    const upCopy = screen.getByRole('button', { name: 'Copy Docker restart command' });
    fireEvent.click(upCopy);
    expect(await screen.findByRole('alert')).toHaveTextContent('Unable to copy to clipboard');
  });

  it('hides the banner and skips /api/updates/plan when the session cannot read system updates or runs hosted', () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { systemSettingsRead: false, infrastructureRead: true } as never,
    });

    const { unmount } = render(() => <UpdateBanner />);
    expect(screen.queryByTestId('update-banner')).not.toBeInTheDocument();
    expect(getUpdatePlanMock).not.toHaveBeenCalled();
    unmount();

    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    mock.hostedMode = true;
    render(() => <UpdateBanner />);
    expect(screen.queryByTestId('update-banner')).not.toBeInTheDocument();
    expect(getUpdatePlanMock).not.toHaveBeenCalled();
  });

  it('keeps update status visible but hides Apply Update for settings:read-only tokens and read-only sessions', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { systemSettingsRead: true } as never,
    });

    const { unmount } = render(() => <UpdateBanner />);
    expect(await screen.findByText('New version available: 6.1.0')).toBeInTheDocument();
    expect(getUpdatePlanMock).toHaveBeenCalledWith('6.1.0');
    expect(screen.queryByRole('button', { name: 'Apply Update' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByTitle('Show more'));
    expect(await screen.findByTestId('update-banner-apply-restricted')).toHaveTextContent(
      'settings:write',
    );
    expect(
      screen.queryByRole('button', { name: 'Apply Update Automatically' }),
    ).not.toBeInTheDocument();
    unmount();

    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { systemSettingsRead: true } as never,
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    render(() => <UpdateBanner />);
    expect(await screen.findByText('New version available: 6.1.0')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Apply Update' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByTitle('Show more'));
    expect(await screen.findByTestId('update-banner-apply-restricted')).toHaveTextContent(
      'read-only mode',
    );
    expect(
      screen.queryByRole('button', { name: 'Apply Update Automatically' }),
    ).not.toBeInTheDocument();
  });
});
