import { onCleanup } from 'solid-js';

const ROW = '[data-alert-row]';

// Acknowledging an alert can move its row or remove it, and an alert can
// resolve at any time. The browser then drops keyboard focus to the top of the
// page. Put it on the alert that took the row's place instead.
export function keepAlertListFocus(root: HTMLElement) {
  let held: HTMLElement | undefined;
  let heldRow: HTMLElement | undefined;
  let heldGroup: HTMLElement | null = null;
  let rows: HTMLElement[] = [];

  const listRows = () => [...root.querySelectorAll<HTMLElement>(ROW)];
  const focus = (target: HTMLElement) => target.focus({ preventScroll: true });
  const isOpenAlert = (row: HTMLElement) => row.dataset.alertRow === 'open';

  const remember = (event: FocusEvent) => {
    const target = event.target as HTMLElement;
    held = root.contains(target) && target !== root ? target : undefined;
    if (!held) return;
    rows = listRows();
    heldRow =
      held.closest<HTMLElement>(ROW) ??
      rows
        .filter((row) => held!.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_PRECEDING)
        .pop();
    heldGroup = held.closest(ROW) ? null : held.parentElement;
  };
  // A press on empty space is a choice to leave, not a lost position.
  const forget = () => {
    held = undefined;
  };

  const restore = () => {
    if (!held) return;
    if (document.activeElement !== document.body) {
      if (document.activeElement === held) rows = listRows();
      return;
    }
    const lost = held;
    if (lost.isConnected && !('alertAcknowledge' in lost.dataset)) {
      focus(lost);
      if (document.activeElement === lost) return;
    }
    const sibling =
      heldGroup?.isConnected && heldGroup.querySelector<HTMLElement>('button:not(:disabled)');
    if (sibling) {
      focus(sibling);
      return;
    }
    const at = heldRow ? rows.indexOf(heldRow) : -1;
    const nearest = [...rows.slice(at + 1), ...rows.slice(0, Math.max(at, 0)).reverse()].filter(
      (row) => row.isConnected,
    );
    const row = nearest.find(isOpenAlert) ?? nearest[0] ?? listRows()[0];
    focus(row?.querySelector<HTMLElement>('button') ?? root);
  };

  const observer = new MutationObserver(restore);
  observer.observe(root, { childList: true, subtree: true });
  document.addEventListener('focusin', remember);
  document.addEventListener('pointerdown', forget, true);
  onCleanup(() => {
    observer.disconnect();
    document.removeEventListener('focusin', remember);
    document.removeEventListener('pointerdown', forget, true);
  });
}
