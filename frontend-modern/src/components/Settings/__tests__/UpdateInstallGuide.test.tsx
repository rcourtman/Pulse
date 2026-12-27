import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { UpdateInstallGuide } from '../UpdateInstallGuide';

describe('UpdateInstallGuide', () => {
  afterEach(() => {
    cleanup();
  });

  it.each([false, true])(
    'keeps source Docker builds out of release installation guidance (cached update: %s)',
    (available) => {
      render(() => (
        <UpdateInstallGuide
          versionInfo={{
            version: '6.4.1+test.1913.bd37ae18',
            build: 'development',
            runtime: 'go',
            isDocker: true,
            isSourceBuild: true,
            isDevelopment: true,
          }}
          updateInfo={{
            available,
            currentVersion: '6.4.1+test.1913.bd37ae18',
            latestVersion: '6.4.4',
            releaseNotes: '',
            downloadUrl: '',
            isPrerelease: false,
            isMajorUpgrade: false,
          }}
          updatePlan={null}
          isInstalling={false}
          isProRuntime={false}
          onInstallUpdate={vi.fn()}
        />
      ));
      expect(
        screen.getByText(
          'Verify the data mount and backup before replacing your custom container image.',
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText('Docker Installation')).not.toBeInTheDocument();
      expect(document.querySelector('code')).toBeNull();
      expect(screen.queryByRole('button', { name: /install/i })).not.toBeInTheDocument();
    },
  );

  it('shows upgrade readiness checks from the update plan', () => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={{
          version: 'v6.0.0-rc.6',
          build: 'release',
          runtime: 'go',
          isDocker: false,
          isSourceBuild: false,
          isDevelopment: false,
          deploymentType: 'systemd',
        }}
        updateInfo={{
          available: true,
          currentVersion: 'v6.0.0-rc.6',
          latestVersion: 'v6.0.0',
          releaseNotes: '',
          releaseDate: '2026-05-28T00:00:00Z',
          downloadUrl: 'https://example.invalid/pulse.tar.gz',
          isPrerelease: false,
          isMajorUpgrade: false,
        }}
        updatePlan={{
          canAutoUpdate: true,
          instructions: ['Install Pulse'],
          prerequisites: [],
          requiresRoot: true,
          rollbackSupport: true,
          readiness: {
            status: 'ready',
            summary: 'Upgrade checks passed for this Pulse instance.',
            checks: [
              {
                id: 'agent-continuity',
                status: 'pass',
                title: 'Agent continuity',
                summary: 'Registered agents have recent heartbeats.',
                details: ['1 v5 or legacy agent can continue reporting.'],
              },
            ],
          },
        }}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={vi.fn()}
      />
    ));

    expect(screen.getByText('Upgrade checks')).toBeInTheDocument();
    expect(screen.getByText('Upgrade checks passed for this Pulse instance.')).toBeInTheDocument();
    expect(screen.getByText('Agent continuity')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Install Update' })).toBeEnabled();
    expect(screen.getByText(/verifies the update before stopping Pulse/)).toBeVisible();
    expect(document.querySelector('code')).toBeNull();
    expect(screen.getByText('1 v5 or legacy agent can continue reporting.')).toBeInTheDocument();
  });

  it('blocks the automatic install action when readiness is blocked', () => {
    const onInstallUpdate = vi.fn();
    render(() => (
      <UpdateInstallGuide
        versionInfo={{
          version: 'v6.0.0-rc.6',
          build: 'release',
          runtime: 'go',
          isDocker: false,
          isSourceBuild: false,
          isDevelopment: false,
          deploymentType: 'systemd',
        }}
        updateInfo={{
          available: true,
          currentVersion: 'v6.0.0-rc.6',
          latestVersion: 'v6.0.0',
          releaseNotes: '',
          releaseDate: '2026-05-28T00:00:00Z',
          downloadUrl: 'https://example.invalid/pulse.tar.gz',
          isPrerelease: false,
          isMajorUpgrade: false,
        }}
        updatePlan={{
          canAutoUpdate: true,
          instructions: ['Install Pulse'],
          prerequisites: [],
          requiresRoot: true,
          rollbackSupport: true,
          readiness: {
            status: 'blocked',
            summary: 'Resolve 1 blocked upgrade check before installing this update.',
            checks: [
              {
                id: 'agent-token-scopes',
                status: 'blocked',
                title: 'Agent token scopes',
                summary:
                  'Registered agents exist, but no loaded API token grants agent reporting scope.',
              },
            ],
          },
        }}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={onInstallUpdate}
      />
    ));

    const installButton = screen.getByRole('button', { name: 'Install blocked' });
    expect(installButton).toBeDisabled();
    expect(screen.queryByText(/systemctl|curl |sudo tar/)).toBeNull();
    expect(screen.queryByText(/ready to install/)).toBeNull();
    fireEvent.click(installButton);
    expect(onInstallUpdate).not.toHaveBeenCalled();
  });

  const dockerVersionInfo = {
    version: 'v6.0.0',
    build: 'release',
    runtime: 'go',
    isDocker: true,
    isSourceBuild: false,
    isDevelopment: false,
    deploymentType: 'docker',
  };

  const dockerUpdatePlan = {
    canAutoUpdate: false,
    instructions: [],
    prerequisites: [],
    requiresRoot: false,
    rollbackSupport: true,
  };

  const digest = 'sha256:' + 'ab'.repeat(32);
  const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
  const dockerUpdate = {
    version: 'v6.0.5',
    image: 'registry.pulserelay.pro/pulse/pulse-pro',
    imageDigest: digest,
    loginCommand:
      "printf '%s' '<activation-key>' | docker login registry.pulserelay.pro -u 'lic_test' --password-stdin",
    composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
    composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
  };

  const availableDockerUpdateInfo = {
    available: true,
    currentVersion: 'v6.0.0',
    latestVersion: 'v6.0.5',
    releaseNotes: '',
    releaseDate: '2026-07-01T00:00:00Z',
    downloadUrl: 'https://license.example.invalid/v1/downloads/pulse-pro?version=v6.0.5',
    isPrerelease: false,
    isMajorUpgrade: false,
  };

  it.each(['manual', 'systemd', 'proxmoxve'])('links to the signed %s procedure', (type) => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={{ ...dockerVersionInfo, deploymentType: type, isDocker: false }}
        updateInfo={availableDockerUpdateInfo}
        updatePlan={{ ...dockerUpdatePlan, requiresRoot: true }}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={vi.fn()}
      />
    ));
    expect(screen.queryByRole('button', { name: 'Install Update' })).toBeNull();
    expect(document.querySelector('code')).toBeNull();
    expect(screen.getByRole('link', { name: 'Manual update instructions' })).toHaveAttribute(
      'href',
      expect.stringContaining('INSTALL#manual-update'),
    );
  });

  function renderPaidDockerGuide(loginCommand?: string) {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={{
          ...availableDockerUpdateInfo,
          dockerUpdate: { ...dockerUpdate, loginCommand },
        }}
        updatePlan={dockerUpdatePlan}
        isInstalling={false}
        isProRuntime={true}
        onInstallUpdate={vi.fn()}
      />
    ));
  }

  it.each([
    ['legacy', dockerUpdate.loginCommand, 'lic_test'],
    ['current', "docker login 'registry.pulserelay.pro' --username 'pulse-pro'", 'pulse-pro'],
  ])(
    'keeps both digest pins and shows only hidden-prompt sign-in for %s guidance',
    (_, input, username) => {
      renderPaidDockerGuide(input);

      expect(screen.getByText(dockerUpdate.composePullCommand)).toBeInTheDocument();
      expect(screen.getByText(dockerUpdate.composeUpCommand)).toBeInTheDocument();
      expect(screen.queryByText(/docker pull rcourtman\/pulse/)).not.toBeInTheDocument();
      const login = screen.getByText(
        `docker login registry.pulserelay.pro --username '${username}'`,
      );
      expect(login.closest('p')).toHaveTextContent(/only at Docker’s hidden Password prompt/);
      expect(screen.queryByText(/<activation-key>|--password-stdin/)).not.toBeInTheDocument();
      // The image is saved in .env as its own copyable step, ahead of the pull.
      expect(
        screen.getByText(`PULSE_IMAGE=${dockerUpdate.image}@${dockerUpdate.imageDigest}`),
      ).toBeInTheDocument();
      expect(screen.getAllByRole('button', { name: 'Copy to clipboard' })).toHaveLength(3);
    },
  );

  it('links to Private Release Access rather than showing unknown broker login text', () => {
    const unrecognised = 'Unexpected broker sign-in guidance';
    renderPaidDockerGuide(unrecognised);
    expect(screen.queryByText(unrecognised)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Private Release Access' })).toHaveAttribute(
      'href',
      'https://pulserelay.pro/download.html',
    );
  });

  it('does not invent a login action when guidance was not supplied', () => {
    renderPaidDockerGuide();
    expect(screen.queryByText(/If the pull is denied/)).not.toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'Copy to clipboard' })).toHaveLength(3);
  });

  it('withholds community commands on a Pro docker install even without broker commands', () => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={availableDockerUpdateInfo}
        updatePlan={dockerUpdatePlan}
        isInstalling={false}
        isProRuntime={true}
        onInstallUpdate={vi.fn()}
      />
    ));

    expect(screen.getByText(/Private Release Access/)).toBeInTheDocument();
    expect(
      screen.queryByText(/docker compose pull && docker compose up -d/),
    ).not.toBeInTheDocument();
  });

  it('replaces the idle docker community commands with the Pro notice', () => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={{ ...availableDockerUpdateInfo, available: false, latestVersion: 'v6.0.0' }}
        updatePlan={null}
        isInstalling={false}
        isProRuntime={true}
        onInstallUpdate={vi.fn()}
      />
    ));

    expect(screen.getByText(/digest-pinned commands from your license server/)).toBeInTheDocument();
    expect(screen.queryByText(/docker pull rcourtman\/pulse/)).not.toBeInTheDocument();
    expect(
      screen.queryByText('docker compose pull && docker compose up -d'),
    ).not.toBeInTheDocument();
  });

  it.each([false, true])('keeps replacement actions out of the data warning, Pro %s', (isPro) => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={{
          ...availableDockerUpdateInfo,
          dockerUpdate: isPro ? dockerUpdate : undefined,
        }}
        updatePlan={{
          ...dockerUpdatePlan,
          instructions: ['docker pull local/pulse:6.0.5'],
          readiness: {
            status: 'attention',
            summary: 'Review the data location.',
            checks: [
              {
                id: 'container-data-persistence',
                status: 'warning',
                title: 'Container data persistence',
                summary: 'Keep your original container.',
                details: ['Copy the stopped installation before replacing it.'],
              },
            ],
          },
        }}
        isInstalling={false}
        isProRuntime={isPro}
        onInstallUpdate={vi.fn()}
      />
    ));
    expect(screen.getByText('Copy the stopped installation before replacing it.')).toBeVisible();
    expect(screen.queryByText(/docker pull|docker compose|docker rm|ready to install/)).toBeNull();
    expect(screen.getByRole('link', { name: 'How to move your Docker data' })).toHaveAttribute(
      'href',
      expect.stringContaining('AUTO_UPDATE#docker'),
    );
  });

  it.each([true, false])('omits Docker commands without a plan, available %s', (available) => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={{ ...availableDockerUpdateInfo, available }}
        updatePlan={null}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={vi.fn()}
      />
    ));
    expect(screen.getByText(/Check Now/)).toBeVisible();
    expect(screen.queryByText(/docker pull|docker rm|docker compose|ready to install/)).toBeNull();
  });

  it('uses the saved deployment plan and never guesses the name of the container', () => {
    render(() => (
      <UpdateInstallGuide
        versionInfo={dockerVersionInfo}
        updateInfo={availableDockerUpdateInfo}
        updatePlan={{
          ...dockerUpdatePlan,
          instructions: ['docker pull local/pulse:6.0.5', 'Recreate only the Pulse service.'],
        }}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={vi.fn()}
      />
    ));

    expect(screen.getByText('docker pull local/pulse:6.0.5')).toBeVisible();
    expect(screen.getByText('Recreate only the Pulse service.')).toBeVisible();
    expect(
      screen.queryByText(/docker stop|docker rm|docker compose up|rcourtman\/pulse/),
    ).toBeNull();
  });
});
