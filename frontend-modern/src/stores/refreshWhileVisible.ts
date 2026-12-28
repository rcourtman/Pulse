/**
 * Refreshes now, and again for as long as somebody can see the page. The delay
 * is read after each refresh, so it can follow what that one found. Returns what
 * ends it.
 */
export function refreshWhileVisible(refresh: () => Promise<void>, delay: () => number): () => void {
  let timer: number | undefined;
  let ended = false;
  let round = 0;
  const run = async () => {
    const current = ++round;
    window.clearTimeout(timer);
    await refresh();
    if (ended || current !== round) return;
    timer = window.setTimeout(() => {
      if (document.visibilityState === 'visible') void run();
    }, delay());
  };
  // A hidden page stops asking, and catches up when someone returns to it.
  const onVisible = () => {
    if (document.visibilityState === 'visible') void run();
  };
  document.addEventListener('visibilitychange', onVisible);
  void run();
  return () => {
    ended = true;
    window.clearTimeout(timer);
    document.removeEventListener('visibilitychange', onVisible);
  };
}
