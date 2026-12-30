import { render, screen, within } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';

import { AvailabilityProbeStatusCard } from '../AvailabilityProbeStatusCard';

describe('AvailabilityProbeStatusCard', () => {
  it.each([
    [false, 'Paused'],
    [true, 'Not checked'],
  ])('does not call a check with no result down (enabled: %s)', (enabled, label) => {
    render(() => (
      <AvailabilityProbeStatusCard
        availability={{ targetId: 'nas', protocol: 'http', enabled, available: false }}
      />
    ));

    expect(screen.getByText(label)).toBeInTheDocument();
    expect(screen.queryByText('Down')).not.toBeInTheDocument();
    expect(screen.queryByText('Freshness')).not.toBeInTheDocument();
  });

  it('does not read the port of a refused connection as an HTTP status', () => {
    render(() => (
      <AvailabilityProbeStatusCard
        availability={{
          targetId: 'nas',
          address: '192.168.1.5',
          protocol: 'https',
          enabled: true,
          available: false,
          lastError: 'dial tcp 192.168.1.5:443: connect: connection refused',
          lastChecked: '2026-08-30T19:00:00Z',
        }}
      />
    ));

    expect(screen.getByText('Unreachable')).toBeInTheDocument();
    expect(screen.queryByText('HTTP 443')).not.toBeInTheDocument();
  });

  it('shows disagreement and keeps every observation path visible', () => {
    render(() => (
      <AvailabilityProbeStatusCard
        availability={{
          targetId: 'customer-api',
          address: 'api.service.local',
          protocol: 'https',
          enabled: true,
          available: true,
          aggregateState: 'degraded',
          disagreement: true,
          expectedLocations: 3,
          reportingLocations: 2,
          locations: [
            {
              locationId: 'pulse:local',
              kind: 'pulse',
              outcome: 'reachable',
              available: true,
              latencyMillis: 8,
              lastChecked: '2026-08-30T19:00:00Z',
            },
            {
              locationId: 'agent:edge-a',
              kind: 'agent',
              probeAgentId: 'edge-a',
              outcome: 'unreachable',
              available: false,
              lastChecked: '2026-08-30T19:00:00Z',
            },
            {
              locationId: 'agent:edge-b',
              kind: 'agent',
              probeAgentId: 'edge-b',
              outcome: 'indeterminate',
              available: false,
              stale: true,
              lastChecked: '2026-08-30T18:00:00Z',
            },
          ],
        }}
      />
    ));

    expect(screen.getByText('Paths disagree')).toBeInTheDocument();
    const paths = screen.getByText('Observation paths').parentElement?.parentElement;
    expect(paths).not.toBeNull();
    const scope = within(paths!);
    expect(scope.getByText('2/3 reporting')).toBeInTheDocument();
    expect(scope.getByText('This Pulse server')).toBeInTheDocument();
    expect(scope.getByText('8 ms')).toBeInTheDocument();
    expect(scope.getByText('edge-a')).toBeInTheDocument();
    expect(scope.getByText('Unreachable')).toBeInTheDocument();
    expect(scope.getByText('edge-b')).toBeInTheDocument();
    expect(scope.getByText('No recent report')).toBeInTheDocument();

    const firstLocationRow = scope.getByText('This Pulse server').closest('.rounded-sm');
    expect(firstLocationRow).toHaveClass('bg-surface-alt');
    expect(firstLocationRow).not.toHaveClass('bg-base-200/60');
  });

  it.each([
    ['a job that has never reported', {}, 'Waiting for ping'],
    ['a job that reported', { available: true, lastChecked: '2026-08-30T19:00:00Z' }, 'Up'],
    ['a job that missed its time', { lastChecked: '2026-08-30T19:00:00Z' }, 'Down'],
  ])('describes %s as a job, not an endpoint', (_, state, label) => {
    render(() => (
      <AvailabilityProbeStatusCard
        availability={{
          targetId: 'backup',
          protocol: 'push',
          enabled: true,
          available: false,
          ...state,
        }}
      />
    ));

    expect(screen.getByText(label)).toBeInTheDocument();
    expect(screen.getByText('Run time')).toBeInTheDocument();
    for (const probeWord of ['Latency', 'Target', 'Reachability', 'Responding normally']) {
      expect(screen.queryByText(probeWord)).not.toBeInTheDocument();
    }
  });
});
