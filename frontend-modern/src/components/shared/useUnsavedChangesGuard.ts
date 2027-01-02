import { onCleanup, onMount } from 'solid-js';
import { useBeforeLeave } from '@solidjs/router';

interface UnsavedChangesGuardOptions {
  /** Edits a full page unload would lose. */
  hasUnsavedChanges: () => boolean;
  /** Whether this in-app navigation would lose them. */
  shouldConfirmLeave: (to: string | number, fromPathname: string) => boolean;
  confirmation: () => string;
  /** Edits a switch to another organization would lose. Defaults to all of them. */
  losesOnOrganizationSwitch?: () => boolean;
}

const activeGuards = new Set<UnsavedChangesGuardOptions>();

/** Asks before a switch to another organization drops unsaved edits. */
export const confirmOrganizationSwitch = (): boolean => {
  for (const guard of activeGuards) {
    const losesEdits = guard.losesOnOrganizationSwitch ?? guard.hasUnsavedChanges;
    if (losesEdits() && !confirm(guard.confirmation())) return false;
  }
  return true;
};

/** Asks before in-app navigation or a page unload drops unsaved edits. */
export const useUnsavedChangesGuard = (options: UnsavedChangesGuardOptions) => {
  const handleBeforeUnload = (event: BeforeUnloadEvent) => {
    if (!options.hasUnsavedChanges()) return;
    event.preventDefault();
    event.returnValue = ''; // Standard way to show confirmation dialog
  };

  onMount(() => {
    window.addEventListener('beforeunload', handleBeforeUnload);
    activeGuards.add(options);
  });
  onCleanup(() => {
    window.removeEventListener('beforeunload', handleBeforeUnload);
    activeGuards.delete(options);
  });

  useBeforeLeave((event) => {
    if (!options.shouldConfirmLeave(event.to, event.from.pathname)) return;
    if (!confirm(options.confirmation())) {
      event.preventDefault();
    }
  });
};
