import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

type LeaveEvent = { to: string | number; from: { pathname: string }; preventDefault: () => void };
const router = vi.hoisted(() => ({
  leave: undefined as ((event: LeaveEvent) => void) | undefined,
}));

vi.mock('@solidjs/router', () => ({
  useBeforeLeave: (handler: (event: LeaveEvent) => void) => {
    router.leave = handler;
  },
}));

import { confirmOrganizationSwitch, useUnsavedChangesGuard } from '../useUnsavedChangesGuard';

const leaveTo = (to: string) => {
  const preventDefault = vi.fn();
  router.leave?.({ to, from: { pathname: '/here' }, preventDefault });
  return preventDefault;
};

const unload = () => {
  const event = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
};

describe('useUnsavedChangesGuard', () => {
  const [dirty, setDirty] = createSignal(false);
  const confirmMock = vi.fn(() => false);

  beforeEach(() => {
    setDirty(false);
    confirmMock.mockReset().mockReturnValue(false);
    vi.stubGlobal('confirm', confirmMock);
    render(() => {
      useUnsavedChangesGuard({
        hasUnsavedChanges: dirty,
        shouldConfirmLeave: (to) => dirty() && to !== '/here',
        confirmation: () => 'Discard?',
      });
      return null;
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('never interrupts when there is nothing to lose', () => {
    expect(leaveTo('/away')).not.toHaveBeenCalled();
    expect(confirmMock).not.toHaveBeenCalled();
    expect(unload()).toBe(false);
  });

  it('keeps the operator on the page unless they confirm', () => {
    setDirty(true);
    expect(leaveTo('/away')).toHaveBeenCalledOnce();
    expect(confirmMock).toHaveBeenCalledWith('Discard?');
    confirmMock.mockReturnValue(true);
    expect(leaveTo('/away')).not.toHaveBeenCalled();
    expect(leaveTo('/here')).not.toHaveBeenCalled();
    expect(confirmMock).toHaveBeenCalledTimes(2);
  });

  it('asks before a page unload and stops listening after unmount', () => {
    setDirty(true);
    expect(unload()).toBe(true);
    cleanup();
    expect(unload()).toBe(false);
  });

  it('asks before another organization is selected, and only for edits that would go', () => {
    expect(confirmOrganizationSwitch()).toBe(true);
    setDirty(true);
    expect(confirmOrganizationSwitch()).toBe(false);
    confirmMock.mockReturnValue(true);
    expect(confirmOrganizationSwitch()).toBe(true);
    expect(confirmMock).toHaveBeenCalledTimes(2);
    cleanup();
    render(() => {
      useUnsavedChangesGuard({
        hasUnsavedChanges: dirty,
        shouldConfirmLeave: dirty,
        confirmation: () => 'Discard?',
        losesOnOrganizationSwitch: () => false,
      });
      return null;
    });
    expect(confirmOrganizationSwitch()).toBe(true);
    expect(confirmMock).toHaveBeenCalledTimes(2);
  });
});
