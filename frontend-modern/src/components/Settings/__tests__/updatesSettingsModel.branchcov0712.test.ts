/**
 * Branch-coverage tests for the exported helpers in updatesSettingsModel.
 * Each block targets a single function and drives both arms of every
 * conditional / ternary / optional-chain / guard / early-return branch that is
 * reachable from the public surface.
 *
 * Targets: buildUpdateInstallGuide, getUpdateChannelCardOptions.
 */
import { describe, expect, it } from 'vitest';
import { buildUpdateInstallGuide, getUpdateChannelCardOptions } from '../updatesSettingsModel';
import type { DockerUpdateCommands, UpdateInfo, UpdatePlan, VersionInfo } from '@/api/updates';

// ---- Fixtures ---------------------------------------------------------------
// Mirror the shapes used by the sibling UpdateInstallGuide.test.tsx so the two
// files stay consistent. The model only consumes narrow Picks of these types.

type VersionInfoPick = Pick<VersionInfo, 'deploymentType' | 'isDocker'>;
type UpdateInfoPick = Pick<UpdateInfo, 'latestVersion' | 'dockerUpdate'>;
type UpdatePlanPick = Pick<UpdatePlan, 'canAutoUpdate' | 'instructions' | 'readiness'>;

const makeVersionInfo = (overrides: Partial<VersionInfoPick> = {}): VersionInfoPick => ({
  deploymentType: 'systemd',
  isDocker: false,
  ...overrides,
});

const makeUpdateInfo = (overrides: Partial<UpdateInfoPick> = {}): UpdateInfoPick => ({
  latestVersion: 'v6.0.5',
  ...overrides,
});

const makeUpdatePlan = (overrides: Partial<UpdatePlanPick> = {}): UpdatePlanPick => ({
  canAutoUpdate: false,
  ...overrides,
});

const digest = 'sha256:' + 'ab'.repeat(32);
const pinnedRef = `registry.pulserelay.pro/pulse/pulse-pro@${digest}`;
const makeDockerUpdate = (overrides: Partial<DockerUpdateCommands> = {}): DockerUpdateCommands => ({
  version: 'v6.0.5',
  image: 'registry.pulserelay.pro/pulse/pulse-pro',
  imageDigest: digest,
  loginCommand:
    "printf '%s' '<activation-key>' | docker login registry.pulserelay.pro -u 'lic_test' --password-stdin",
  composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
  composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
  ...overrides,
});

// ---- getUpdateChannelCardOptions --------------------------------------------
// Branches: the `versionInfo?.isSourceBuild` optional chain. Four reachable
// arms: input undefined (chain short-circuits -> disabled undefined), input
// null (chain short-circuits -> disabled undefined), isSourceBuild true
// (disabled true), isSourceBuild false (disabled false). The full option
// shape (value/title/description/tone) is constant across all arms.

describe('getUpdateChannelCardOptions', () => {
  it('returns both options with disabled undefined when versionInfo is omitted (optional-chain short-circuit)', () => {
    expect(getUpdateChannelCardOptions()).toStrictEqual([
      {
        value: 'stable',
        title: 'Stable',
        description: 'Production-ready releases for paid and self-hosted environments',
        tone: 'success',
        disabled: undefined,
      },
      {
        value: 'rc',
        title: 'Preview',
        description: 'Beta user-testing builds and release candidates for opt-in validation',
        tone: 'accent',
        disabled: undefined,
      },
    ]);
  });

  it('returns both options with disabled undefined when versionInfo is null (optional-chain short-circuit)', () => {
    const options = getUpdateChannelCardOptions(null);
    expect(options[0]?.disabled).toBeUndefined();
    expect(options[1]?.disabled).toBeUndefined();
  });

  it('disables both options for a source build (isSourceBuild true arm)', () => {
    const options = getUpdateChannelCardOptions({ isSourceBuild: true });
    expect(options[0]?.disabled).toBe(true);
    expect(options[1]?.disabled).toBe(true);
    // value/tone are unaffected by the branch.
    expect(options[0]?.value).toBe('stable');
    expect(options[0]?.tone).toBe('success');
    expect(options[1]?.value).toBe('rc');
    expect(options[1]?.tone).toBe('accent');
  });

  it('leaves both options enabled for a packaged build (isSourceBuild false arm)', () => {
    const options = getUpdateChannelCardOptions({ isSourceBuild: false });
    expect(options[0]?.disabled).toBe(false);
    expect(options[1]?.disabled).toBe(false);
    // Titles/descriptions are the constant copy.
    expect(options[0]?.title).toBe('Stable');
    expect(options[1]?.title).toBe('Preview');
  });
});

// ---- buildUpdateInstallGuide ------------------------------------------------
// Branches covered below:
//  - !versionInfo guard (null and undefined -> null)
//  - proxmoxve deployment arm
//  - docker arm: deploymentType === 'docker' vs the (!deploymentType && isDocker) fallback
//  - docker arm: updateInfo?.dockerUpdate truthy (pro steps) vs absent
//  - pro steps inner: loginCommand present (note pushed) vs absent
//  - docker arm: isProRuntime true (pro-unavailable notice) vs community guidance
//  - systemd/manual arm (both OR operands)
//  - development arm
//  - final return null (unknown deploymentType, and undefined+!isDocker fallthrough)

describe('buildUpdateInstallGuide', () => {
  // -- !versionInfo guard ----------------------------------------------------

  it('returns null when versionInfo is null (!versionInfo guard)', () => {
    expect(buildUpdateInstallGuide(null, makeUpdateInfo(), makeUpdatePlan(), false)).toBeNull();
  });

  it('returns null when versionInfo is undefined (!versionInfo guard)', () => {
    expect(
      buildUpdateInstallGuide(undefined, makeUpdateInfo(), makeUpdatePlan(), false),
    ).toBeNull();
  });

  it('routes an auto-updatable proxmox LXC away from the legacy community helper', () => {
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'proxmoxve' }),
      makeUpdateInfo({ latestVersion: 'v6.0.5' }),
      makeUpdatePlan({ canAutoUpdate: true }),
      false,
    );
    expect(guide).toStrictEqual({
      headerTitle: 'Update Available',
      headerSummary: 'Version v6.0.5 is ready to install',
      introText:
        'Use "Install Update" above. It stages and verifies the release before stopping Pulse and preserves rollback.',
      steps: [
        {
          id: 'proxmox-safe-update',
          title: 'Install from this page',
          note: 'Do not run a legacy community-scripts `update` helper. Under memory or disk pressure it can stop Pulse before its download succeeds.',
        },
      ],
    });
  });

  it('routes a manual-only proxmox LXC to the signed Pulse installer', () => {
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'proxmoxve' }),
      makeUpdateInfo({ latestVersion: 'v6.0.5' }),
      makeUpdatePlan({ canAutoUpdate: false }),
      false,
    );
    expect(guide?.introText).toBe(
      'Use the supported signed Pulse installer for this manual update.',
    );
    expect(guide?.steps).toStrictEqual([
      {
        id: 'proxmox-signed-installer',
        title: 'Follow the signed installer instructions',
        note: 'Use docs/INSTALL.md from the matching Pulse release and follow its pinned SSH-signature verification flow. Do not run a legacy community-scripts `update` helper.',
      },
    ]);
  });

  // -- docker arm: pro steps (dockerUpdate present) --------------------------

  it('returns digest-pinned pro docker steps when dockerUpdate is present (with login note)', () => {
    const dockerUpdate = makeDockerUpdate();
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'docker', isDocker: true }),
      makeUpdateInfo({ dockerUpdate }),
      makeUpdatePlan(),
      false,
    );
    // The dockerUpdate arm overrides introText with the Docker host copy.
    expect(guide?.introText).toBe(
      'Run these steps on the Docker host, in the folder that holds your compose file:',
    );
    // The image is saved in .env first, or a later plain `docker compose up -d`
    // would put the container back on the previous image.
    expect(guide?.steps).toHaveLength(3);
    expect(guide?.steps[0]).toStrictEqual({
      id: 'docker-pro-env',
      title: 'Save the new image in .env',
      command: `PULSE_IMAGE=${pinnedRef}`,
      commandCodeClass: expect.any(String),
      note: expect.stringContaining('.env file beside your compose file'),
    });
    expect(guide?.steps[1]).toStrictEqual({
      id: 'docker-pro-pull',
      title: 'Pull the new Pulse Pro image (pinned to this release\u2019s digest)',
      command: dockerUpdate.composePullCommand,
      commandCodeClass: expect.any(String),
    });
    expect(guide?.steps[2]).toStrictEqual({
      id: 'docker-pro-up',
      title: 'Recreate the container on the new image',
      command: dockerUpdate.composeUpCommand,
      commandCodeClass: expect.any(String),
    });
    expect(guide?.registryLogin).toEqual({
      promptCommand: "docker login registry.pulserelay.pro --username 'lic_test'",
    });
  });

  it('omits sign-in guidance when the broker supplies no login command', () => {
    const dockerUpdate = makeDockerUpdate({ loginCommand: undefined });
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'docker', isDocker: true }),
      makeUpdateInfo({ dockerUpdate }),
      makeUpdatePlan(),
      false,
    );
    expect(guide?.steps.map((s) => s.id)).toStrictEqual([
      'docker-pro-env',
      'docker-pro-pull',
      'docker-pro-up',
    ]);
    expect(guide?.registryLogin).toBeUndefined();
  });

  it('reaches the pro steps arm via the (!deploymentType && isDocker) docker fallback, not just deploymentType==="docker"', () => {
    // Empty/undefined deploymentType with isDocker true must still hit the
    // docker branch via the second OR operand.
    const dockerUpdate = makeDockerUpdate();
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: undefined, isDocker: true }),
      makeUpdateInfo({ dockerUpdate }),
      makeUpdatePlan(),
      false,
    );
    expect(guide?.steps[0]?.id).toBe('docker-pro-env');
    expect(guide?.steps[1]?.id).toBe('docker-pro-pull');
    expect(guide?.headerSummary).toBe('Version v6.0.5 is ready to install');
  });

  // -- docker arm: isProRuntime, no dockerUpdate -----------------------------

  it('returns the pro-unavailable notice when isProRuntime and no dockerUpdate (isProRuntime true arm)', () => {
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'docker', isDocker: true }),
      makeUpdateInfo({ dockerUpdate: undefined }),
      makeUpdatePlan(),
      true,
    );
    expect(guide?.introText).toBe('Follow these steps to update:');
    expect(guide?.steps).toHaveLength(1);
    expect(guide?.steps[0]?.id).toBe('docker-pro-unavailable');
    expect(guide?.steps[0]?.title).toBe('');
    // Concrete substrings of the withhold-community-image notice.
    expect(guide?.steps[0]?.note).toContain('Pulse Pro image');
    expect(guide?.steps[0]?.note).toContain('Private Release Access');
    expect(guide?.steps[0]?.note).toContain('Do not pull the public rcourtman/pulse image');
  });

  it('presents the pull from the server and leaves every other step as guidance', () => {
    const pull = "docker pull 'registry.example/pulse:6.0.5'";
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'docker', isDocker: true }),
      makeUpdateInfo(),
      makeUpdatePlan({ instructions: [pull, 'Check the mounted data.'] }),
    );
    expect(guide?.steps.map((s) => [s.command, s.note])).toEqual([
      [pull, undefined],
      [undefined, 'Check the mounted data.'],
    ]);
  });

  it('does not invent commands when a Docker plan omits instructions', () => {
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'docker', isDocker: true }),
      makeUpdateInfo(),
      makeUpdatePlan(),
    );
    expect(guide?.steps).toEqual([]);
  });

  it.each(['systemd', 'manual'])(
    'requires a plan before advising a %s update',
    (deploymentType) => {
      const info = makeVersionInfo({ deploymentType });
      for (const plan of [null, undefined]) {
        expect(buildUpdateInstallGuide(info, makeUpdateInfo(), plan)).toBeNull();
      }
      const ready = buildUpdateInstallGuide(
        info,
        makeUpdateInfo(),
        makeUpdatePlan({ canAutoUpdate: true }),
      );
      expect(ready?.introText).toContain('verifies the update before stopping Pulse');
      expect(ready?.steps).toEqual([]);
      const manual = buildUpdateInstallGuide(info, makeUpdateInfo(), makeUpdatePlan());
      expect(manual?.introText).toContain('signature');
      expect(manual?.manualGuide).toBe(true);
      expect(manual?.steps).toEqual([]);
      const paid = buildUpdateInstallGuide(info, makeUpdateInfo(), makeUpdatePlan(), true);
      expect(paid?.introText).toContain('private Pulse Pro');
      expect(paid?.steps).toEqual([]);
    },
  );

  // -- development arm -------------------------------------------------------

  it('returns the git/make development guide for the development arm', () => {
    const guide = buildUpdateInstallGuide(
      makeVersionInfo({ deploymentType: 'development' }),
      makeUpdateInfo(),
      makeUpdatePlan({ canAutoUpdate: false }),
      false,
    );
    expect(guide).toStrictEqual({
      headerTitle: 'Update Available',
      headerSummary: 'Version v6.0.5 is ready to install',
      introText: 'Follow these steps to update manually:',
      steps: [
        {
          id: 'development-pull',
          title: 'Pull the latest changes',
          command: 'git pull origin main',
        },
        {
          id: 'development-build',
          title: 'Rebuild and restart',
          command: 'make build && make run',
        },
      ],
    });
  });

  // -- final return null -----------------------------------------------------

  it('returns null for an unrecognised non-empty deployment type (final fallthrough)', () => {
    expect(
      buildUpdateInstallGuide(
        makeVersionInfo({ deploymentType: 'kubernetes', isDocker: false }),
        makeUpdateInfo(),
        makeUpdatePlan(),
        false,
      ),
    ).toBeNull();
  });

  it('returns null when deploymentType is absent and isDocker is false (docker OR fallback fails -> fallthrough)', () => {
    expect(
      buildUpdateInstallGuide(
        makeVersionInfo({ deploymentType: undefined, isDocker: false }),
        makeUpdateInfo(),
        makeUpdatePlan(),
        false,
      ),
    ).toBeNull();
  });

  it('omits the installation guide until the target is known', () => {
    const lxc = makeVersionInfo({ deploymentType: 'proxmoxve' });
    expect(buildUpdateInstallGuide(lxc, null, makeUpdatePlan())).toBeNull();
    expect(buildUpdateInstallGuide(lxc, makeUpdateInfo(), null)).toBeNull();
  });
});
