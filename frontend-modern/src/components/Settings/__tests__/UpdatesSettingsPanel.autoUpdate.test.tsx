import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { UpdateInfo, UpdatePlan } from '@/api/updates';
import type { AutoUpdateCapability } from '@/types/config';
import { UPDATES_PANEL_COPY } from '@/utils/updatesPresentation';
import { UpdatesSettingsPanel } from '../UpdatesSettingsPanel';

describe('UpdatesSettingsPanel automatic update controls', () => {
  afterEach(() => {
    cleanup();
  });

  const mountPanel = (
    options: {
      initialChannel?: 'stable' | 'rc';
      initialAutoUpdate?: boolean;
      capability?: AutoUpdateCapability | null;
      envLocked?: boolean;
      docker?: boolean;
      offer?: UpdateInfo;
      plan?: UpdatePlan;
    } = {},
  ) => {
    const [updateChannel, setUpdateChannel] = createSignal<'stable' | 'rc'>(
      options.initialChannel ?? 'stable',
    );
    const [autoUpdateEnabled, setAutoUpdateEnabled] = createSignal(
      options.initialAutoUpdate ?? false,
    );
    const [previewConsent, setPreviewConsent] = createSignal(false);
    const [proConsent, setProConsent] = createSignal(false);
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <UpdatesSettingsPanel
        versionInfo={() => ({
          version: '6.10.0-beta.3',
          build: 'release',
          runtime: 'go',
          isDocker: Boolean(options.docker),
          isSourceBuild: false,
          isDevelopment: false,
          deploymentType: options.docker ? 'docker' : 'systemd',
        })}
        updateInfo={() => options.offer ?? null}
        checkingForUpdates={() => false}
        updateChannel={updateChannel}
        setUpdateChannel={setUpdateChannel}
        autoUpdateEnabled={autoUpdateEnabled}
        setAutoUpdateEnabled={setAutoUpdateEnabled}
        setAutoUpdatePreviewConsent={setPreviewConsent}
        setAutoUpdateProConsent={setProConsent}
        autoUpdateEnvLocked={() => Boolean(options.envLocked)}
        autoUpdateCapability={() =>
          options.capability !== undefined
            ? options.capability
            : { supported: true, previewSupported: true }
        }
        checkForUpdates={vi.fn().mockResolvedValue(undefined)}
        setHasUnsavedChanges={setHasUnsavedChanges}
        updatePlan={() => options.plan ?? null}
        onInstallUpdate={vi.fn()}
        isInstalling={() => false}
      />
    ));

    return { updateChannel, autoUpdateEnabled, previewConsent, proConsent, setHasUnsavedChanges };
  };

  it('resets auto-update off when switching from Stable to Preview and allows explicit Preview opt-in', () => {
    const state = mountPanel({ initialChannel: 'stable', initialAutoUpdate: true });

    const toggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(toggle.checked).toBe(true);
    expect(toggle.disabled).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: /Preview/i }));

    expect(state.updateChannel()).toBe('rc');
    expect(state.autoUpdateEnabled()).toBe(false);
    expect(state.previewConsent()).toBe(false);
    expect(toggle.checked).toBe(false);
    expect(toggle.disabled).toBe(false);

    fireEvent.click(toggle);

    expect(state.autoUpdateEnabled()).toBe(true);
    expect(state.previewConsent()).toBe(true);
    expect(toggle.checked).toBe(true);
    expect(screen.getByText(UPDATES_PANEL_COPY.autoUpdatePreviewScheduleNote)).toBeInTheDocument();
  });

  it.each([true, false])('respects a Docker storage block (capability %s)', (known) => {
    mountPanel({
      docker: true,
      capability: known ? { supported: false, previewSupported: false, reason: 'docker' } : null,
      offer: {
        available: true,
        currentVersion: '6.10.0-beta.3',
        latestVersion: '6.11.0',
        releaseNotes: '',
        downloadUrl: '',
        isMajorUpgrade: false,
        isPrerelease: false,
      },
      plan: {
        canAutoUpdate: false,
        requiresRoot: false,
        rollbackSupport: false,
        readiness: {
          status: 'blocked',
          summary: 'Protect the data',
          checks: [
            {
              id: 'container-data-persistence',
              title: 'Container data persistence',
              status: 'blocked',
              summary: 'Keep this container',
            },
          ],
        },
      },
    });
    expect(screen.getByText('Keep this container')).toBeInTheDocument();
    expect(screen.getByTestId('updates-auto-check-toggle')).toBeDisabled();
    expect(document.body).not.toHaveTextContent(/recreate the container|docker (rm|stop|pull)/i);
    expect(screen.getByTestId('updates-auto-update-unsupported-notice')).toHaveTextContent(
      /persistent storage.*full backup/i,
    );
  });

  it('disables the toggle and explains why on Docker, Pro, and outdated host helpers', () => {
    mountPanel({
      initialChannel: 'stable',
      initialAutoUpdate: true,
      capability: { supported: false, previewSupported: false, reason: 'docker' },
    });
    const dockerToggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(dockerToggle.disabled).toBe(true);
    expect(dockerToggle.checked).toBe(false);
    expect(screen.getByTestId('updates-auto-update-unsupported-notice')).toHaveTextContent(
      UPDATES_PANEL_COPY.autoUpdateUnsupportedDocker,
    );

    cleanup();
    mountPanel({
      initialChannel: 'rc',
      initialAutoUpdate: false,
      capability: {
        supported: true,
        previewSupported: false,
        previewReason: 'helper_outdated',
      },
    });
    const outdatedToggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(outdatedToggle.disabled).toBe(true);
    expect(screen.getByTestId('updates-auto-update-unsupported-notice')).toHaveTextContent(
      UPDATES_PANEL_COPY.autoUpdatePreviewHelperOutdated,
    );
  });

  it('enables explicit Pulse Pro in-app opt-in and shows Pro overnight schedule note', () => {
    const state = mountPanel({
      initialChannel: 'rc',
      initialAutoUpdate: false,
      capability: { supported: true, previewSupported: true, mechanism: 'in_app' },
    });

    const toggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(toggle.disabled).toBe(false);
    expect(toggle.checked).toBe(false);

    fireEvent.click(toggle);

    expect(state.autoUpdateEnabled()).toBe(true);
    expect(state.proConsent()).toBe(true);
    expect(state.previewConsent()).toBe(true);
    expect(
      screen.getByText(UPDATES_PANEL_COPY.autoUpdateProPreviewScheduleNote),
    ).toBeInTheDocument();
  });

  it('locks the toggle when PULSE_DISABLE_AUTO_UPDATE or Pro activation blocks updates', () => {
    mountPanel({
      initialChannel: 'stable',
      initialAutoUpdate: true,
      capability: { supported: true, previewSupported: true, mechanism: 'in_app' },
      envLocked: true,
    });
    const envToggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(envToggle.disabled).toBe(true);
    expect(envToggle.checked).toBe(false);
    expect(screen.getByTestId('updates-auto-update-unsupported-notice')).toHaveTextContent(
      UPDATES_PANEL_COPY.autoUpdateUnsupportedEnvDisabled,
    );

    cleanup();
    mountPanel({
      initialChannel: 'stable',
      initialAutoUpdate: false,
      capability: {
        supported: false,
        previewSupported: false,
        mechanism: 'in_app',
        reason: 'pro_not_activated',
      },
    });
    const unactivatedToggle = screen.getByTestId('updates-auto-check-toggle') as HTMLInputElement;
    expect(unactivatedToggle.disabled).toBe(true);
    expect(screen.getByTestId('updates-auto-update-unsupported-notice')).toHaveTextContent(
      UPDATES_PANEL_COPY.autoUpdateUnsupportedProNotActivated,
    );
  });
});
