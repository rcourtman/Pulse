import { onCleanup, onMount } from 'solid-js';
import { useBeforeLeave } from '@solidjs/router';

interface UnsavedChangesGuardOptions {
  /** Edits a full page unload would lose. */
  hasUnsavedChanges: () => boolean;
  /** Whether this in-app navigation would lose them. */
  shouldConfirmLeave: (to: string | number, fromPathname: string) => boolean;
  confirmation: () => string;
}

/** Asks before in-app navigation or a page unload drops unsaved edits. */
export const useUnsavedChangesGuard = (options: UnsavedChangesGuardOptions) => {
  const handleBeforeUnload = (event: BeforeUnloadEvent) => {
    if (!options.hasUnsavedChanges()) return;
    event.preventDefault();
    event.returnValue = ''; // Standard way to show confirmation dialog
  };

  onMount(() => window.addEventListener('beforeunload', handleBeforeUnload));
  onCleanup(() => window.removeEventListener('beforeunload', handleBeforeUnload));

  useBeforeLeave((event) => {
    if (!options.shouldConfirmLeave(event.to, event.from.pathname)) return;
    if (!confirm(options.confirmation())) {
      event.preventDefault();
    }
  });
};
