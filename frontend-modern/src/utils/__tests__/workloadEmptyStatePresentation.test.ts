import { describe, expect, it } from 'vitest';
import {
  getWorkloadsDisconnectedState,
  getWorkloadsGuestsEmptyState,
  getWorkloadsInfrastructureEmptyState,
  getWorkloadsLoadingState,
  getWorkloadsNoInventoryState,
} from '@/utils/workloadEmptyStatePresentation';

describe('workloadEmptyStatePresentation', () => {
  it('returns the infrastructure onboarding empty state', () => {
    const state = getWorkloadsInfrastructureEmptyState();

    expect(state).toEqual({
      title: 'No infrastructure sources connected',
      description:
        'Start in Settings → Infrastructure by choosing a source strategy. Connect a platform API for inventory and health, install Pulse Agent for host telemetry, or use both when you want full coverage.',
      actionLabel: 'Add infrastructure source',
    });
    expect(state.description).not.toContain('Settings → Infrastructure → Proxmox');
  });

  it('returns the guest filter empty state for empty search', () => {
    expect(getWorkloadsGuestsEmptyState('')).toEqual({
      title: 'No guests found',
      description: 'No guests match your current filters',
    });
  });

  it('returns the guest filter empty state for a search term', () => {
    expect(getWorkloadsGuestsEmptyState('  proxmox  ')).toEqual({
      title: 'No guests found',
      description: 'No guests match your search "proxmox"',
    });
  });

  it('returns the workloads loading-state copy', () => {
    expect(getWorkloadsLoadingState(false)).toEqual({
      title: 'Loading workloads...',
      description: 'Connecting to monitoring service',
    });
    expect(getWorkloadsLoadingState(true)).toEqual({
      title: 'Loading workloads...',
      description: 'Reconnecting to monitoring service…',
    });
  });

  it('returns the workloads disconnected-state copy', () => {
    expect(getWorkloadsDisconnectedState(true)).toEqual({
      title: 'Connection lost',
      description: 'Attempting to reconnect…',
      actionLabel: undefined,
    });
    expect(getWorkloadsDisconnectedState(false)).toEqual({
      title: 'Connection lost',
      description: 'Unable to connect to the backend server',
      actionLabel: 'Reconnect now',
    });
  });

  it('returns the workloads unavailable and empty states', () => {
    expect(getWorkloadsNoInventoryState()).toEqual({
      title: 'No workload inventory available',
      description:
        'Pulse has infrastructure sources, but no VM, container, or pod inventory is available right now. Review source credentials, permissions, and collection status in Settings → Infrastructure.',
      actionLabel: 'Review infrastructure sources',
    });
    expect(getWorkloadsNoInventoryState(true)).toEqual(getWorkloadsNoInventoryState());
  });

  it('drops the Settings → Infrastructure call to action without infrastructureRead', () => {
    const state = getWorkloadsNoInventoryState(false);

    expect(state).toEqual({
      title: 'No workload inventory available',
      description:
        'Pulse has infrastructure sources, but no VM, container, or pod inventory is available right now. Contact a Pulse administrator to check source credentials, permissions, and collection status.',
      actionLabel: undefined,
    });
    // A viewer cannot open Settings → Infrastructure (the nav item is gated on
    // infrastructureRead), so neither the link nor the copy may point there.
    expect(state.actionLabel).toBeUndefined();
    expect(state.description).not.toContain('Settings → Infrastructure');
    expect(state.description).not.toContain('Review');
  });
});
