import { createMemo, createRoot } from 'solid-js';
import { createStore } from 'solid-js/store';
import { describe, expect, it } from 'vitest';

import type { DockerHealthProbe, Resource } from '@/types/resource';
import {
  getDockerContainerHealthCheckPresentation,
  getDockerContainerRunStatePresentation,
  getDockerContainerStatePresentation,
  getDockerContainerUptimeSeconds,
} from '../dockerContainerStatePresentation';
import {
  DOCKER_CONTAINER_NOT_RESPONDING_LABEL,
  mapDockerContainerStatus,
} from '../dockerPageModel';

const container = (docker: NonNullable<Resource['docker']>, status = 'online'): Resource =>
  ({
    id: 'app-container-1',
    type: 'app-container',
    name: 'web',
    status,
    docker,
  }) as Resource;

describe('getDockerContainerStatePresentation', () => {
  it('follows only the fields it shows, so a metrics update does not recompute it', () => {
    createRoot((dispose) => {
      const [row, setRow] = createStore(
        container({ containerState: 'running', restartCount: 9, uptimeSeconds: 10 }),
      );
      let runs = 0;
      const state = createMemo(() => {
        runs += 1;
        return getDockerContainerStatePresentation(row);
      });
      expect(state().label).toBe('Running');

      setRow('cpu', { current: 42 });
      setRow('docker', 'uptimeSeconds', 20);
      setRow('docker', 'restartCount', 10);
      expect(state().label).toBe('Running');
      expect(runs).toBe(1);

      setRow('docker', 'containerState', 'paused');
      expect(state().label).toBe('Paused');
      expect(runs).toBe(2);
      dispose();
    });
  });

  it('reads a running container plainly and names its health check on hover', () => {
    expect(
      getDockerContainerStatePresentation(
        container({ containerState: 'running', health: 'healthy' }),
      ),
    ).toEqual({
      label: 'Healthy',
      title: 'Running, and its health check is passing',
      tone: null,
    });
    expect(getDockerContainerStatePresentation(container({ containerState: 'running' }))).toEqual({
      label: 'Running',
      title: 'Running, with no health check',
      tone: null,
    });
  });

  it('flags a failing or starting health check on a running container', () => {
    expect(
      getDockerContainerStatePresentation(
        container({ containerState: 'running', health: 'unhealthy' }),
      ),
    ).toEqual({
      label: 'Unhealthy',
      title: 'Running, but its health check is failing',
      tone: 'danger',
    });
    expect(
      getDockerContainerStatePresentation(
        container({ containerState: 'running', health: 'starting' }),
      ),
    ).toEqual({
      label: 'Starting',
      title: 'Running, and its health check has not passed yet',
      tone: 'warning',
    });
  });

  it('shows the exit code of a container that crashed, and mutes a clean stop', () => {
    expect(
      getDockerContainerStatePresentation(container({ containerState: 'exited', exitCode: 139 })),
    ).toEqual({ label: 'Exited (139)', title: 'Exited with code 139', tone: 'danger' });
    expect(
      getDockerContainerStatePresentation(container({ containerState: 'exited', exitCode: 0 })),
    ).toEqual({ label: 'Exited', title: 'Exited with code 0', tone: 'muted' });
    expect(getDockerContainerStatePresentation(container({ containerState: 'paused' }))).toEqual({
      label: 'Paused',
      title: 'Paused',
      tone: 'muted',
    });
  });

  it('says when an exited container had run out of memory', () => {
    // docker inspect of a container killed at its memory limit.
    const killed = container({ containerState: 'exited', exitCode: 137, oomKilled: true });
    expect(getDockerContainerStatePresentation(killed)).toEqual({
      label: 'Exited (137)',
      title: 'Exited with code 137 after running out of memory',
      tone: 'danger',
    });
    expect(getDockerContainerRunStatePresentation(killed).label).toBe(
      'Exited (137), out of memory',
    );
    // A forced stop exits 137 too.
    expect(
      getDockerContainerRunStatePresentation(
        container({ containerState: 'exited', exitCode: 137, oomKilled: false }),
      ).label,
    ).toBe('Exited (137)');
  });

  it('says what a dead container means on hover', () => {
    expect(getDockerContainerStatePresentation(container({ containerState: 'dead' }))).toEqual({
      label: 'Dead',
      title: 'Docker failed to stop or remove it',
      tone: 'danger',
    });
  });

  it('marks a restarting container for attention', () => {
    expect(
      getDockerContainerStatePresentation(container({ containerState: 'restarting' })),
    ).toEqual({ label: 'Restarting', title: 'Docker is restarting it', tone: 'warning' });
  });
});

describe('a running container whose availability check is failing', () => {
  const failingCheck = {
    name: 'web:8081',
    enabled: true,
    available: false,
    consecutiveFailures: 2,
    failureThreshold: 2,
    correlationState: 'attached' as const,
  };
  const withChecks = (
    docker: NonNullable<Resource['docker']>,
    checks: NonNullable<Resource['availabilityChecks']>,
  ): Resource => ({ ...container(docker), availabilityChecks: checks });

  // The State column is sized for words up to "Exited (139)"; a longer label
  // is cut short at phone-landscape and narrow laptop widths.
  it('keeps the failing-check label within the State column budget', () => {
    const label = DOCKER_CONTAINER_NOT_RESPONDING_LABEL;
    expect(label.length).toBeLessThanOrEqual('Exited (139)'.length);
  });

  it('says the service is not responding and names the check on hover', () => {
    const resource = withChecks({ containerState: 'running' }, [failingCheck]);
    expect(mapDockerContainerStatus(resource)).toEqual({
      variant: 'warning',
      label: 'No answer',
    });
    expect(getDockerContainerStatePresentation(resource)).toEqual({
      label: 'No answer',
      title: 'Running, but its availability check is failing: web:8081',
      tone: 'warning',
    });
  });

  it('waits for the failure threshold, like the alert', () => {
    const resource = withChecks({ containerState: 'running' }, [
      { ...failingCheck, consecutiveFailures: 1 },
    ]);
    expect(mapDockerContainerStatus(resource)).toEqual({ variant: 'success', label: 'Running' });
  });

  it('ignores a check that is disabled, passing or not attached to this container', () => {
    for (const check of [
      { ...failingCheck, enabled: false },
      { ...failingCheck, available: true, consecutiveFailures: 0 },
      { ...failingCheck, correlationState: 'standalone' as const },
    ]) {
      expect(
        mapDockerContainerStatus(withChecks({ containerState: 'running' }, [check])).label,
      ).toBe('Running');
    }
  });

  it('leaves a stopped container and a failing Docker health check to their own words', () => {
    expect(
      mapDockerContainerStatus(
        withChecks({ containerState: 'exited', exitCode: 0 }, [failingCheck]),
      ).label,
    ).toBe('Exited');
    expect(
      mapDockerContainerStatus(
        withChecks({ containerState: 'running', health: 'unhealthy' }, [failingCheck]),
      ),
    ).toEqual({ variant: 'danger', label: 'Unhealthy' });
  });

  it('keeps the drawer run state plain, since the drawer lists the checks itself', () => {
    expect(
      getDockerContainerRunStatePresentation(
        withChecks({ containerState: 'running' }, [failingCheck]),
      ).label,
    ).toBe('Running');
  });
});

describe('a container whose agent reported no Docker state', () => {
  it('reads the online resource status as running, health check and uptime included', () => {
    expect(
      getDockerContainerStatePresentation(container({ health: 'unhealthy' }, 'online')),
    ).toEqual({
      label: 'Unhealthy',
      title: 'Running, but its health check is failing',
      tone: 'danger',
    });
    expect(getDockerContainerStatePresentation(container({}, 'online'))).toEqual({
      label: 'Running',
      title: 'Running, with no health check',
      tone: null,
    });
    expect(getDockerContainerUptimeSeconds(container({ uptimeSeconds: 120 }, 'online'))).toBe(120);
  });
});

describe('getDockerContainerUptimeSeconds', () => {
  it('reports the current run of a running or paused container', () => {
    expect(
      getDockerContainerUptimeSeconds(container({ containerState: 'running', uptimeSeconds: 8 })),
    ).toBe(8);
    expect(
      getDockerContainerUptimeSeconds(container({ containerState: 'paused', uptimeSeconds: 3600 })),
    ).toBe(3600);
  });

  it('drops the leftover uptime Docker keeps on a stopped container', () => {
    expect(
      getDockerContainerUptimeSeconds(
        container({ containerState: 'exited', exitCode: 1, uptimeSeconds: 184082 }),
      ),
    ).toBeUndefined();
    expect(
      getDockerContainerUptimeSeconds(container({ containerState: 'running', uptimeSeconds: 0 })),
    ).toBeUndefined();
  });
});

describe('drawer runtime rows', () => {
  it('splits a running container into its Docker state and its health check', () => {
    const unhealthy = container({ containerState: 'running', health: 'unhealthy' });
    expect(getDockerContainerRunStatePresentation(unhealthy)).toEqual({
      label: 'Running',
      title: 'Running',
      tone: null,
    });
    expect(getDockerContainerHealthCheckPresentation(unhealthy)).toEqual({
      label: 'Failing',
      title: 'Its health check is failing',
      tone: 'danger',
    });
    expect(
      getDockerContainerHealthCheckPresentation(
        container({ containerState: 'running', health: 'healthy' }),
      ),
    ).toMatchObject({ label: 'Passing', tone: null });
    expect(
      getDockerContainerHealthCheckPresentation(container({ containerState: 'running' })),
    ).toBeUndefined();
  });

  it('says why the health check fails when the agent reports the reason', () => {
    const refused = container({
      containerState: 'running',
      health: 'unhealthy',
      healthProbe: { reason: 'connection_refused', exitCode: 1, failingStreak: 14 },
    });
    expect(getDockerContainerHealthCheckPresentation(refused)).toEqual({
      label: 'Failing: connection refused',
      title: 'Its health check is failing: connection refused, 14 in a row',
      tone: 'danger',
    });
    expect(getDockerContainerStatePresentation(refused).title).toBe(
      'Running, but its health check is failing: connection refused, 14 in a row',
    );

    const cases: Array<[DockerHealthProbe, string]> = [
      [{ reason: 'http_status', exitCode: 22, httpStatus: 503 }, 'HTTP 503'],
      [{ reason: 'http_status', exitCode: 22 }, 'HTTP error'],
      [{ reason: 'timeout', exitCode: -1 }, 'timed out'],
      [{ reason: 'name_not_resolved', exitCode: 6 }, 'name not resolved'],
      [{ reason: 'tls', exitCode: 60 }, 'TLS error'],
      [{ reason: 'command_missing', exitCode: 127 }, 'command not found'],
      [{ reason: 'other', exitCode: 2 }, 'exit code 2'],
      [{ reason: 'a code from a newer server', exitCode: 3 }, 'exit code 3'],
    ];
    for (const [healthProbe, words] of cases) {
      expect(
        getDockerContainerHealthCheckPresentation(
          container({ containerState: 'running', health: 'unhealthy', healthProbe }),
        ),
      ).toMatchObject({
        label: `Failing: ${words}`,
        title: `Its health check is failing: ${words}`,
      });
    }
  });

  it('ignores a probe reason once the container is healthy or stopped', () => {
    const healthProbe = { reason: 'connection_refused', exitCode: 1, failingStreak: 3 };
    expect(
      getDockerContainerHealthCheckPresentation(
        container({ containerState: 'running', health: 'healthy', healthProbe }),
      ),
    ).toMatchObject({ label: 'Passing' });
    expect(
      getDockerContainerHealthCheckPresentation(
        container({ containerState: 'exited', exitCode: 1, health: 'unhealthy', healthProbe }),
      ),
    ).toBeUndefined();
  });

  it('shows no health check for a stopped container and keeps its exit code', () => {
    const crashed = container({ containerState: 'exited', exitCode: 1, health: 'unhealthy' });
    expect(getDockerContainerRunStatePresentation(crashed)).toEqual({
      label: 'Exited (1)',
      title: 'Exited with code 1',
      tone: 'danger',
    });
    expect(getDockerContainerHealthCheckPresentation(crashed)).toBeUndefined();
  });
});

describe('restart warning where the Restarts column is hidden', () => {
  it('names a crash-looping running container in State only when asked', () => {
    const looping = container({ containerState: 'running', health: 'healthy', restartCount: 7 });
    expect(getDockerContainerStatePresentation(looping, { flagRestarts: true })).toEqual({
      label: '7 restarts',
      title: 'Running. Docker has restarted it 7 times in total, not necessarily recently',
      tone: 'warning',
    });
    expect(getDockerContainerStatePresentation(looping)).toMatchObject({ label: 'Healthy' });
    expect(
      getDockerContainerStatePresentation(
        container({ containerState: 'running', restartCount: 5 }),
        { flagRestarts: true },
      ),
    ).toMatchObject({ label: 'Running', tone: null });
  });

  it('colours the row dot by the same restart verdict in every layout', () => {
    const looping = container({ containerState: 'running', health: 'healthy', restartCount: 7 });
    // The dot cannot change colour with the viewport, so it always carries
    // the verdict; the words name it where no Restarts column does.
    expect(mapDockerContainerStatus(looping)).toEqual({ variant: 'warning', label: '7 restarts' });
    expect(
      mapDockerContainerStatus(container({ containerState: 'running', restartCount: 5 })),
    ).toEqual({ variant: 'success', label: 'Running' });
    // A stopped container's restart history is not a running crash-loop.
    expect(
      mapDockerContainerStatus(container({ containerState: 'paused', restartCount: 9 })),
    ).toMatchObject({ label: 'Paused' });
    // The drawer shows the count on its own row, so its state stays Docker's.
    expect(getDockerContainerRunStatePresentation(looping)).toMatchObject({
      label: 'Running',
      tone: null,
    });
  });

  it('keeps a worse state ahead of the restart count', () => {
    expect(
      getDockerContainerStatePresentation(
        container({ containerState: 'running', health: 'unhealthy', restartCount: 9 }),
        { flagRestarts: true },
      ),
    ).toMatchObject({ label: 'Unhealthy', tone: 'danger' });
  });
});
