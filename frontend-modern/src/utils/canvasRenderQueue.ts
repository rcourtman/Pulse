/**
 * Set up a canvas for HiDPI rendering.
 * Handles DPR scaling, resize detection (to avoid flicker), transform reset, and clearing.
 * Returns the logical (CSS) width and height for drawing commands.
 */
export function setupCanvasDPR(
  canvas: HTMLCanvasElement,
  ctx: CanvasRenderingContext2D,
  w: number,
  h: number,
): void {
  const dpr = window.devicePixelRatio || 1;
  const targetWidth = Math.round(w * dpr);
  const targetHeight = Math.round(h * dpr);

  const needsResize = canvas.width !== targetWidth || canvas.height !== targetHeight;

  if (needsResize) {
    canvas.width = targetWidth;
    canvas.height = targetHeight;
    canvas.style.width = `${w}px`;
    canvas.style.height = `${h}px`;
  }

  // Reset transform and apply DPR scale before drawing
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

  // Clear canvas (if not already cleared by resize)
  if (!needsResize) {
    ctx.clearRect(0, 0, w, h);
  }
}
